package httpapi

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

// TrashOperation is one deletion or restoration. It goes on after the browser is gone,
// and is not taken up again after a restart: what is left then stays where it is.
type TrashOperation struct {
	Batch   string `json:"batch"`
	Restore bool   `json:"restore"`
	Running bool   `json:"running"`
	// Total is 0 if the server does not remember it any more.
	Total  int             `json:"total"`
	Done   int             `json:"done"`
	Failed []TrashedFailed `json:"failed"`
	// Stopped is why the rest was not tried, or empty.
	Stopped string `json:"stopped"`
}

// TrashedFailed is a book that is not where it was asked to be.
type TrashedFailed struct {
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

type trashState struct {
	mu sync.Mutex
	// recent has the latest operations, the last one at the end. A browser may ask how one
	// ended after another has begun.
	recent []*TrashOperation
	// work is held by an operation, or while the records are settled. Scans are kept
	// away meanwhile.
	work sync.Mutex
	// settling is set while the records are settled, which takes only a moment.
	settling atomic.Bool
	wake     chan struct{}
	once     sync.Once
}

// begin tries to begin something, again and again as long as only the settling is in the way.
func (t *trashState) begin(ctx context.Context, try func() bool) bool {
	for end := time.Now().Add(settleWait); ; {
		before := t.settling.Load() // it may end just after the try
		if try() {
			return true
		}
		if !before && !t.settling.Load() || time.Now().After(end) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (t *trashState) signal() chan struct{} {
	t.once.Do(func() { t.wake = make(chan struct{}, 1) })
	return t.wake
}

var (
	errTrashBusy = library.TrashError{Code: "busy", Text: "ほかの削除か復元が動いています。終わってから、もう一度試してください"}
	errTrashScan = library.TrashError{Code: "scan", Text: "走査か取り込みが動いています。終わってから、もう一度試してください"}
)

func (s *Server) trashRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/v1/admin/trash", s.withTrash(s.listTrash))
	api.HandleFunc("GET /api/v1/admin/trash/operations/{batchId}", s.withTrash(s.trashOperation))
	api.HandleFunc("POST /api/v1/admin/trash/preview", s.withTrash(bulk(s, func(ctx context.Context, in struct {
		Items []library.SelectedWork `json:"items"`
	}) (library.TrashPreview, error) {
		return s.Store.PreviewTrash(ctx, in.Items, s.trashLimit())
	})))
	api.HandleFunc("POST /api/v1/admin/trash", s.withTrash(bulk(s, func(ctx context.Context, in struct {
		Items    []library.SelectedWork `json:"items"`
		Revision string                 `json:"revision"`
		Batch    string                 `json:"batch"`
	}) (TrashOperation, error) {
		if raw, err := hex.DecodeString(in.Batch); err != nil || len(raw) != 16 {
			return TrashOperation{}, library.ErrGroup
		}
		return s.startTrash(ctx, TrashOperation{Batch: in.Batch}, func(ctx context.Context) ([]trashStep, error) {
			books, err := s.Store.PlanTrash(ctx, in.Items, in.Revision, in.Batch, s.trashLimit())
			steps := make([]trashStep, len(books))
			for i, b := range books {
				steps[i] = trashStep{b.Title, func(ctx context.Context) (library.TrashOutcome, error) {
					return s.Store.TrashBook(ctx, b, in.Batch, s.Now())
				}}
			}
			return steps, err
		})
	})))
	api.HandleFunc("POST /api/v1/admin/trash/restore", s.withTrash(bulk(s, func(ctx context.Context, in struct {
		Batch   string   `json:"batch"`
		Numbers []string `json:"numbers"`
	}) (TrashOperation, error) {
		if (in.Batch == "") == (len(in.Numbers) == 0) || len(in.Numbers) > library.MaxTrashBatch {
			return TrashOperation{}, library.ErrGroup
		}
		return s.startTrash(ctx, TrashOperation{Batch: library.NewTrashNumber(), Restore: true}, func(ctx context.Context) ([]trashStep, error) {
			items, err := s.Store.PlanRestore(ctx, in.Batch, in.Numbers)
			steps := make([]trashStep, len(items))
			for i, t := range items {
				steps[i] = trashStep{t.Title, func(ctx context.Context) (library.TrashOutcome, error) {
					return s.Store.RestoreBook(ctx, t.Number)
				}}
			}
			return steps, err
		})
	})))
}

// withTrash answers as if there were no such address where no mover is connected.
func (s *Server) withTrash(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.Store.Mover == nil {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		next(w, r)
	}
}

func (s *Server) trashLimit() int {
	if n := s.Settings.TrashBatch; n > 0 {
		return min(n, library.MaxTrashBatch)
	}
	return library.MaxTrashBatch
}

type trashStep struct {
	title string
	do    func(context.Context) (library.TrashOutcome, error)
}

// startTrash checks the whole of an operation, and goes on with it after the answer if it
// takes long. The same batch sent twice, such as after a lost answer, tells how far the
// first one is, or is refused if that is forgotten.
func (s *Server) startTrash(ctx context.Context, op TrashOperation, plan func(context.Context) ([]trashStep, error)) (TrashOperation, error) {
	t := &s.trash
	if known, err := s.findTrashOperation(ctx, op.Batch); err == nil {
		return known, nil
	} else if !errors.Is(err, library.ErrNotFound) {
		return op, err
	}
	if !t.begin(ctx, t.work.TryLock) {
		return op, errTrashBusy
	}
	if !s.scan.reservePublish() {
		t.work.Unlock()
		return op, errTrashScan
	}
	release := func() {
		s.scan.releasePublish()
		t.work.Unlock()
	}
	// Between the first look and the lock an equal request may have come and gone.
	if known, err := s.findTrashOperation(ctx, op.Batch); err == nil {
		release()
		return known, nil
	}
	steps, err := plan(ctx)
	if err != nil {
		release()
		return op, err
	}
	op.Running, op.Total, op.Failed = true, len(steps), []TrashedFailed{}
	t.set(func() { t.recent = append(t.recent[max(0, len(t.recent)-trashRecent+1):], &op) })
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runTrash(context.WithoutCancel(ctx), &op, steps)
		release()
		t.set(func() { op.Running = false })
	}()
	select {
	case <-done:
	case <-time.After(refreshWait):
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return op.copied(), nil
}

func (s *Server) runTrash(ctx context.Context, op *TrashOperation, steps []trashStep) {
	t := &s.trash
	changed := false
	for _, step := range steps {
		if s.Store.Mover.Stopping() {
			t.set(func() { op.Stopped = "サーバーが止まるところです" })
			break
		}
		out, err := step.do(ctx)
		if err != nil {
			s.Log.Error("trash operation stopped", "err", err)
			out.Stop, out.Reason = true, "サーバーで問題が起きました。ゴミ箱の画面で、どこまで進んだか確かめてください"
		}
		changed = changed || out.Changed
		t.set(func() {
			if out.Reason == "" {
				op.Done++
				return
			}
			op.Failed = append(op.Failed, TrashedFailed{step.title, out.Reason})
			if out.Stop {
				op.Stopped = out.Reason
			}
		})
		if out.Stop {
			break
		}
	}
	// Numbers only: no title or path.
	s.Log.Info("trash operation ended", "restore", op.Restore, "books", op.Total, "done", op.Done, "failed", len(op.Failed))
	if changed {
		s.refreshSoon(ctx)
	}
	t.ask() // the rest is compared too
}

// ask makes KeepTrash compare soon.
func (t *trashState) ask() {
	select {
	case t.signal() <- struct{}{}:
	default:
	}
}

func (t *trashState) set(change func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	change()
}

// snapshot is the operation with this name as it is now, or an empty one.
func (t *trashState) snapshot(batch string) TrashOperation {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, op := range t.recent {
		if op.Batch == batch {
			return op.copied()
		}
	}
	return TrashOperation{}
}

func (op *TrashOperation) copied() TrashOperation {
	c := *op
	c.Failed = append([]TrashedFailed{}, op.Failed...)
	return c
}

func (s *Server) findTrashOperation(ctx context.Context, batch string) (TrashOperation, error) {
	if op := s.trash.snapshot(batch); op.Batch != "" {
		return op, nil
	}
	n, err := s.Store.CountTrashed(ctx, batch)
	if err == nil && n == 0 {
		err = library.ErrNotFound
	}
	return TrashOperation{Batch: batch, Done: n, Failed: []TrashedFailed{}, Stopped: "この操作の途中経過は残っていません。どこまで進んだかは、ゴミ箱の画面で確かめてください"}, err
}

func (s *Server) trashOperation(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	op, err := s.findTrashOperation(r.Context(), r.PathValue("batchId"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, op)
}

func (s *Server) listTrash(w http.ResponseWriter, r *http.Request) {
	if !s.admin(r) {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	win, ok := window(w, r)
	if !ok {
		return
	}
	v, err := s.Store.TrashList(r.Context(), r.URL.Query().Get("q"), win)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, v)
}

// How often the records are compared with the mover while nothing happens, and how soon
// again when a scan or an operation is in the way or the mover does not answer. settleWait
// is how long an operation waits for that.
const (
	settleEvery = 10 * time.Minute
	settleAgain = 5 * time.Second
	settleWait  = 10 * time.Second

	// trashRecent is how many operations are remembered.
	trashRecent = 20
)

// KeepTrash blocks until ctx ends. GreetMover wakes it when the mover answers again.
func (s *Server) KeepTrash(ctx context.Context) {
	wake := s.trash.signal()
	next, retry := settleEvery, false
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
			retry = true
		case <-time.After(next):
		}
		if next = settleAgain; s.SettleTrash(ctx, retry) {
			next, retry = settleEvery, false
		}
	}
}

// SettleTrash brings the catalogue in line with the trash, unless something else is at
// work. It takes no longer than an answer of the mover if there is nothing to do, and is
// false if it has to be tried again soon.
func (s *Server) SettleTrash(ctx context.Context, retry bool) bool {
	if s.Store.Mover == nil {
		return true
	}
	// A mover that is silent must not keep scans away while it is waited for.
	if !s.Store.TrashAnswers(ctx) {
		return false
	}
	s.trash.settling.Store(true)
	defer s.trash.settling.Store(false) // after the lock is free, so that nobody gives up in between
	if !s.trash.work.TryLock() {
		return false
	}
	defer s.trash.work.Unlock()
	if !s.scan.reservePublish() {
		return false
	}
	defer s.scan.releasePublish()
	changed, all, err := s.Store.SettleTrash(ctx, retry, s.Now())
	if err != nil && ctx.Err() == nil {
		s.Log.Warn("trash not compared, trying again later", "err", err)
	}
	if changed {
		s.Log.Info("catalogue brought in line with the trash")
		s.refreshSoon(ctx)
	}
	return all
}

// CloseTrash waits for the book that is being moved. The mover is not waited for: the
// next start asks it how that ended.
func (s *Server) CloseTrash(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		s.trash.work.Lock()
		close(done) // and never unlocked: nothing may begin any more
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// writeTrashConflict tells why nothing was begun.
func writeTrashConflict(w http.ResponseWriter, err error) bool {
	var e library.TrashError
	if !errors.As(err, &e) {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusConflict)
	writeJSONBody(w, map[string]string{"error": e.Text, "code": e.Code})
	return true
}
