package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

const chunkSize = 4 << 20

type manifest struct {
	Name   string   `json:"name"`
	Size   int64    `json:"size"`
	Hashes []string `json:"hashes"`
}
type uploadResult struct {
	ID     string `json:"id"`
	Offset int64  `json:"offset"`
	BookID string `json:"bookId,omitempty"`
}
type uploadState struct {
	mounts    sync.Map
	closing   atomic.Bool
	closeOnce sync.Once
	done      chan struct{}
	closeErr  error
}
type mountUploads struct {
	mu        sync.Mutex
	active    *transfer
	completed map[string]receipt
}
type receipt struct {
	manifest
	uploadResult
	info    os.FileInfo
	expires time.Time
}

func (a *uploadState) mount(id string) *mountUploads {
	v, _ := a.mounts.LoadOrStore(id, &mountUploads{})
	return v.(*mountUploads)
}

func (m manifest) matches(other manifest) bool {
	return m.Name == other.Name && m.Size == other.Size && slices.Equal(m.Hashes, other.Hashes)
}

func (a *mountUploads) remember(u *transfer, info os.FileInfo) {
	if a.completed == nil {
		a.completed = map[string]receipt{}
	}
	key := u.target
	expires := time.Now().Add(24 * time.Hour)
	a.completed[key] = receipt{u.manifest, u.uploadResult, info, expires}
	time.AfterFunc(24*time.Hour, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.completed[key].expires.Equal(expires) {
			delete(a.completed, key)
		}
	})
}

type transfer struct {
	manifest
	uploadResult
	dir          *os.Root
	file         *os.File
	part, target string
	cleanup      bool
	rollback     *scanState
	store        *library.Store
	mountID      string
	original     os.FileInfo
	timer        *time.Timer
	expires      time.Time
}

func (m manifest) target() string {
	ext := filepath.Ext(m.Name)
	stem := strings.TrimSuffix(m.Name, ext)
	if !strings.EqualFold(ext, ".cbz") && !strings.EqualFold(ext, ".zip") {
		return ""
	}
	if len(m.Name) > 200 || strings.Trim(stem, " .") == "" || strings.HasPrefix(stem, ".") || !filepath.IsLocal(m.Name) ||
		strings.ContainsAny(m.Name, "/\\:<>\"|?*") || strings.IndexFunc(m.Name, func(r rune) bool { return r < 32 }) >= 0 {
		return ""
	}
	if m.Size <= 0 {
		return ""
	}
	if m.Size > 224<<20 || int64(len(m.Hashes)) != (m.Size+chunkSize-1)/chunkSize {
		return ""
	}
	for _, h := range m.Hashes {
		if b, err := hex.DecodeString(h); err != nil || len(b) != 32 || strings.ToLower(h) != h {
			return ""
		}
	}
	return stem + ".cbz"
}

// CloseUploads joins detached filesystem workers through their mount locks.
// A timeout is a failed shutdown, never a claim that staging was cleaned.
func (s *Server) CloseUploads(ctx context.Context) error {
	state := &s.uploads
	state.closeOnce.Do(func() {
		state.closing.Store(true)
		state.done = make(chan struct{})
		go func() {
			defer close(state.done)
			state.mounts.Range(func(_, v any) bool {
				a := v.(*mountUploads)
				a.mu.Lock()
				defer a.mu.Unlock()
				if a.active != nil {
					state.closeErr = errors.Join(state.closeErr, a.discard())
				}
				return true
			})
		}()
	})
	select {
	case <-state.done:
		return state.closeErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (u *transfer) verified() bool {
	buf := make([]byte, chunkSize)
	for i, want := range u.Hashes {
		offset := int64(i) * chunkSize
		data := buf[:min(chunkSize, u.Size-offset)]
		if _, err := u.file.ReadAt(data, offset); err != nil {
			return false
		}
		h := sha256.Sum256(data)
		if hex.EncodeToString(h[:]) != want {
			return false
		}
	}
	return true
}

func (u *transfer) intact() bool {
	a, err := u.file.Stat()
	if err != nil {
		return false
	}
	b, err := u.dir.Lstat(u.part)
	return err == nil && b.Mode().IsRegular() && os.SameFile(a, b)
}

// Keep the publication reservation while an unindexed link could be
// mistaken for a new book by a scan. Close the writer before unlinking on Windows.
func (u *transfer) retryRollback() error {
	if u.rollback == nil {
		return nil
	}
	if err := u.closeWriter(); err != nil {
		return err
	}
	if err := library.UndoPublication(u.dir, u.target, u.original); err != nil {
		return err
	}
	if err := u.store.ClearPublication(context.Background(), u.dir, u.mountID, u.part); err != nil {
		return err
	}
	u.rollback.releasePublish()
	u.rollback = nil
	return nil
}

// discard quarantines the transfer until removal succeeds. Windows requires
// closing the writer before removal, so retain its identity across retries.
func (a *mountUploads) discard() error {
	u := a.active
	u.cleanup = true
	if u.timer != nil {
		u.timer.Stop()
	}
	if err := u.retryRollback(); err != nil {
		a.schedule(u, time.Minute)
		return err
	}
	if err := u.removePart(); err != nil {
		a.schedule(u, time.Minute)
		return err
	}
	a.active = nil
	return u.dir.Close()
}

func (u *transfer) closeWriter() error {
	if u.file != nil {
		info, err := u.file.Stat()
		if err != nil {
			return err
		}
		u.original = info
		err = u.file.Close()
		u.file = nil
		if err != nil {
			return err
		}
	}
	return nil
}

func (u *transfer) reopenWriter() error {
	if u.file != nil {
		return nil
	}
	st, err := u.dir.Lstat(u.part)
	if err != nil || !st.Mode().IsRegular() || !os.SameFile(st, u.original) {
		return library.ErrUnavailable
	}
	f, err := u.dir.OpenFile(u.part, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil || !os.SameFile(info, u.original) || !fsid.SingleLink(f) {
		_ = f.Close()
		return library.ErrUnavailable
	}
	u.file = f
	return nil
}

func (u *transfer) removePart() error {
	if err := u.closeWriter(); err != nil {
		return err
	}
	current, err := u.dir.Lstat(u.part)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !current.Mode().IsRegular() || !os.SameFile(u.original, current) {
		return errors.New("staging file changed")
	}
	return u.dir.Remove(u.part)
}

func (a *mountUploads) touch(u *transfer) {
	u.expires = time.Now().Add(24 * time.Hour)
	a.schedule(u, 24*time.Hour)
}
func (a *mountUploads) schedule(u *transfer, delay time.Duration) {
	if u.timer != nil {
		u.timer.Stop()
	}
	u.timer = time.AfterFunc(delay, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.active != u {
			return
		}
		if u.cleanup || !time.Now().Before(u.expires) {
			// discard schedules another attempt on failure.
			_ = a.discard()
		} else if err := u.retryRollback(); err != nil {
			a.schedule(u, min(time.Minute, time.Until(u.expires)))
		} else {
			a.schedule(u, time.Until(u.expires))
		}
	})
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("mountId")
	m, ok := s.Store.Mount(id)
	if !s.admin(r) || !ok || !m.CanImport() {
		writeError(w, 403, "forbidden")
		return
	}
	var in manifest
	var data []byte
	var offset int64
	var err error
	switch r.Method {
	case "POST":
		data, err = io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
		if err != nil || json.Unmarshal(data, &in) != nil || in.target() == "" {
			writeError(w, 400, "invalid manifest")
			return
		}
	case "PUT":
		offset, err = strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
		if err != nil || offset < 0 {
			writeError(w, 400, "invalid offset")
			return
		}
		data, err = io.ReadAll(http.MaxBytesReader(w, r.Body, chunkSize))
		if err != nil {
			writeError(w, 400, "invalid chunk")
			return
		}
	}
	method, key := r.Method, r.PathValue("uploadId")
	result, err := fsid.Bounded(r.Context(), "upload:"+m.Path, 2*time.Minute, nil, func(ctx context.Context, _ func(struct{})) (uploadResponse, error) {
		return s.processUpload(ctx, m, method, key, in, data, offset), nil
	})
	if err != nil {
		writeError(w, 503, "mount busy or unavailable")
		return
	}
	if result.message != "" {
		writeError(w, result.status, result.message)
		return
	}
	if result.status == 204 {
		w.WriteHeader(204)
		return
	}
	if result.status == http.StatusConflict {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(result.status)
		writeJSONBody(w, result.value)
		return
	}
	writeJSON(w, result.value)
}

type uploadResponse struct {
	status  int
	message string
	value   uploadResult
}

func uploadFailure(status int, message string) uploadResponse {
	return uploadResponse{status: status, message: message}
}

// uploadRefused says why if the tags of the places do not allow the import.
func uploadRefused(err error, status int, message string) uploadResponse {
	var issue library.EditIssue
	if errors.As(err, &issue) {
		return uploadFailure(409, issue.Text)
	}
	return uploadFailure(status, message)
}

func (s *Server) processUpload(ctx context.Context, m config.Mount, method, key string, in manifest, data []byte, offset int64) uploadResponse {
	id := m.ID
	a := s.uploads.mount(id)
	if !a.mu.TryLock() {
		return uploadFailure(503, "mount busy")
	}
	defer a.mu.Unlock()
	if s.uploads.closing.Load() {
		return uploadFailure(503, "shutting down")
	}
	if enabled, err := s.Store.Enabled(ctx, id); err != nil || !enabled {
		return uploadFailure(403, "not registered")
	}
	u := a.active
	// A DELETE on a completed ID can retry part cleanup, but cannot
	// cancel the book or an unrelated transfer currently using this mount.
	var done receipt
	switch method {
	case "POST":
		done = a.completed[in.target()]
	case "DELETE":
		if u != nil && u.ID == key {
			if u.BookID == "" {
				if err := a.discard(); err != nil {
					return uploadFailure(503, "cleanup pending")
				}
				return uploadResponse{status: 204}
			}
			_ = a.discard() // failure retains the cleanup timer
		}
		for _, candidate := range a.completed {
			if candidate.ID == key {
				done = candidate
				break
			}
		}
		if done.ID == "" {
			return uploadFailure(404, "unknown upload")
		}
	default:
		if u == nil || u.ID != key || u.BookID != "" {
			return uploadFailure(404, "unknown upload")
		}
	}
	path, err := filepath.EvalSymlinks(m.Path)
	if err != nil {
		return uploadFailure(503, "invalid mount")
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		return uploadFailure(503, "offline")
	}
	keep := false
	defer func() {
		if !keep {
			_ = dir.Close()
		}
	}()
	actual, err := fsid.RootID(dir)
	var expected string
	if err != nil || s.Store.DB.QueryRowContext(ctx, "SELECT identity FROM mount_identity WHERE id=?", id).Scan(&expected) != nil || actual != expected {
		if method == "DELETE" {
			return uploadFailure(503, "mount changed")
		}
		return uploadFailure(409, "mount changed")
	}
	// Cancelling only removes what this server staged.
	if method != "DELETE" {
		if err := s.Store.AllowUpload(ctx, id); err != nil {
			return uploadRefused(err, 503, "mount unavailable")
		}
	}
	if done.ID != "" && (method == "DELETE" || in.matches(done.manifest)) {
		target := done.target()
		var registered bool
		if err := s.Store.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM visible_books WHERE root=? AND rel_path=? AND id=?)", id, target, done.BookID).Scan(&registered); err != nil {
			return uploadFailure(503, "catalogue unavailable")
		}
		if !registered || !time.Now().Before(done.expires) {
			delete(a.completed, target)
		} else {
			info, e := dir.Lstat(target)
			if e == nil && os.SameFile(info, done.info) && info.Size() == done.Size && info.ModTime().Equal(done.info.ModTime()) {
				if method == "DELETE" {
					return uploadResponse{status: http.StatusConflict, value: done.uploadResult}
				}
				return uploadResponse{value: done.uploadResult}
			}
		}
	}
	if method == "DELETE" {
		return uploadFailure(404, "unknown upload")
	}
	if u != nil && (u.cleanup || !time.Now().Before(u.expires)) {
		if err := a.discard(); err != nil {
			return uploadFailure(503, "cleanup pending")
		}
		if method != "POST" {
			return uploadFailure(404, "upload expired")
		}
		u = nil
	}
	if u != nil && u.retryRollback() != nil {
		return uploadFailure(503, "rollback pending")
	}
	if u != nil {
		if err := u.reopenWriter(); err != nil {
			return uploadFailure(409, "staging changed")
		}
		original, err := fsid.RootID(u.dir)
		if err != nil || original != actual || !u.intact() || !fsid.SingleLink(u.file) {
			return uploadFailure(409, "staging changed")
		}
		if method == "POST" && !in.matches(u.manifest) {
			return uploadFailure(409, "another upload active")
		}
	}
	remaining := in.Size
	if u != nil {
		remaining = u.Size - u.Offset
	}
	// A timed-out scan can still be removing an orphan. Share its worker
	// slot for recovery and final publication even after scan status clears.
	if u == nil || (method == "PUT" && int64(len(data)) == remaining) {
		release, ok := fsid.TryReserve("scan:" + m.Path)
		if !ok {
			return uploadFailure(409, "scan busy")
		}
		defer release()
	}
	needed := remaining
	if u != nil {
		st, e := u.file.Stat()
		if e != nil || st.Size() < u.Offset || st.Size() > u.Size {
			return uploadFailure(409, "invalid stage")
		}
		needed = u.Size - st.Size()
	}
	if u == nil {
		if !s.scan.reservePublish() {
			return uploadFailure(409, "scan busy")
		}
		defer s.scan.releasePublish()
		if err := s.Store.RecoverPublication(ctx, m); err != nil {
			return uploadRefused(err, 503, "publication recovery pending")
		}
	}
	if free := freeBytes(path); free == nil || *free < uint64(needed)+(16<<20) {
		return uploadFailure(507, "insufficient storage")
	}
	if u == nil {
		if _, err := dir.Lstat(in.target()); !errors.Is(err, os.ErrNotExist) {
			return uploadFailure(409, "name exists")
		}
		key := rand.Text()
		part := ".mmv-" + key + ".part"
		file, err := dir.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err != nil {
			return uploadFailure(507, "cannot stage")
		}
		keep = true
		u = &transfer{store: s.Store, mountID: id, manifest: in, uploadResult: uploadResult{ID: key}, part: part, target: in.target(), dir: dir, file: file}

		a.active = u
		if err := s.Store.CheckImportTarget(ctx, id, u.target, dir, part); err != nil {
			if cleanupErr := a.discard(); cleanupErr != nil {
				return uploadFailure(503, "cleanup pending")
			}
			if errors.Is(err, os.ErrExist) {
				return uploadFailure(409, "catalogue path reserved")
			}
			return uploadFailure(503, "catalogue unavailable")
		}
	}
	if method == "POST" {
		a.touch(u)
		return uploadResponse{value: u.uploadResult}
	}
	if offset != u.Offset {
		return uploadFailure(409, "offset mismatch")
	}
	hash := sha256.Sum256(data)
	if int64(len(data)) != min(remaining, chunkSize) || hex.EncodeToString(hash[:]) != u.Hashes[offset/chunkSize] {
		return uploadFailure(400, "chunk mismatch")
	}
	a.touch(u)
	var info os.FileInfo
	reservationTransferred := false
	final := int64(len(data)) == remaining
	if final {
		if !s.scan.reservePublish() {
			return uploadFailure(409, "scan busy")
		}
		defer func() {
			if !reservationTransferred {
				s.scan.releasePublish()
			}
		}()
	}
	if ctx.Err() != nil {
		return uploadFailure(503, "request cancelled")
	}
	if _, err = u.file.WriteAt(data, offset); err != nil {
		return uploadFailure(507, "write failed")
	}
	if final {
		if u.file.Sync() != nil || !u.intact() || !fsid.SingleLink(u.file) || !u.verified() {
			return uploadFailure(507, "staging failed")
		}
		info, err = u.file.Stat()
		if err != nil {
			return uploadFailure(507, "staging failed")
		}
		if err = s.Store.Publish(ctx, dir, id, u.part, u.target, u.file, u.Size); err != nil {
			if errors.Is(err, library.ErrRollbackPending) {
				reservationTransferred = true
				u.rollback = &s.scan
				if err := u.retryRollback(); err == nil {
					return uploadFailure(409, "cannot publish")
				}
				a.schedule(u, time.Minute)
				return uploadFailure(503, "rollback pending")
			}
			if errors.Is(err, library.ErrReplacement) {
				return uploadFailure(412, "verify the existing catalogue before importing")
			}
			if errors.Is(err, library.ErrInvalidArchive) {
				_ = a.discard()
				return uploadFailure(422, "invalid archive")
			}
			return uploadRefused(err, 409, "cannot publish")
		}
		u.BookID = library.ID("book", id, u.target)
		// Give the new book its title, people and tags before reporting it.
		s.RefreshMetadata(context.WithoutCancel(ctx))
	}
	u.Offset += int64(len(data))
	if final {
		a.remember(u, info)
		_ = a.discard()
	}
	return uploadResponse{value: u.uploadResult}
}
