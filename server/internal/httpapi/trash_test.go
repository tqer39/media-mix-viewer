package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/moverclient"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

const trashURL = "/api/v1/admin/trash"

// bin answers as the mover does and really moves the files of a library. The lab of the
// mover tries this server with the real one, which runs on Linux only.
type bin struct {
	t          *testing.T
	root, away string

	mu         sync.Mutex
	marker     string
	relation   string
	notReady   bool
	day, total int
	moved      int
	items      map[string]*binItem
	refuse     map[string]string           // by title of the file: why it is not moved or put back
	lose       map[string]bool             // paths whose answer gets lost after the work
	silent     map[string]bool             // paths without any answer and any work
	before     map[string]func(rel string) // runs before the work
	after      map[string]func()           // runs after the work and before the answer
	asked      []string
}

type binItem struct {
	moverclient.Item
	size, mtime int64
}

func (b *bin) full(rel string) string   { return filepath.Join(b.root, filepath.FromSlash(rel)) }
func (b *bin) bin(number string) string { return filepath.Join(b.away, number) }

func (b *bin) result(i *binItem) moverclient.Result {
	r := i.Result
	if r.State == "trashed" {
		if _, err := os.Stat(b.bin(r.Number)); err != nil {
			r.Reason = "check_missing"
		}
	}
	return r
}

func (b *bin) inTrash() (n int) {
	for _, i := range b.items {
		if i.State == "trashed" {
			n++
		}
	}
	return n
}

func (b *bin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Items []struct {
			ID   string `json:"id"`
			Path []byte `json:"path"`
		} `json:"items"`
		Numbers []string `json:"numbers"`
		Number  string   `json:"number"`
		ID      string   `json:"id"`
		Path    []byte   `json:"path"`
		Size    int64    `json:"size"`
		Mtime   int64    `json:"mtimeNs"`
	}
	raw, _ := io.ReadAll(r.Body)
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &q); err != nil {
			b.t.Error(r.URL.Path, err)
		}
	}
	name := strings.TrimPrefix(r.URL.Path, "/v1/")
	b.mu.Lock()
	defer b.mu.Unlock()
	if name != "hello" {
		b.asked = append(b.asked, name)
	}
	if b.silent[name] {
		panic(http.ErrAbortHandler)
	}
	answer := map[string]any{"marker": b.marker}
	if name == "hello" {
		answer = map[string]any{"marker": b.marker, "ready": !b.notReady, "inTrash": b.inTrash(), "lastDay": b.moved, "dayLimit": b.day, "totalLimit": b.total, "relation": b.relation, "seen": "x", "wait": 0}
		if b.notReady {
			answer["relation"] = "unknown"
		}
		_ = json.NewEncoder(w).Encode(answer)
		return
	}
	if b.notReady {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	rel := string(q.Path)
	if i := b.items[q.Number]; i != nil {
		rel = string(i.Path)
	}
	if do := b.before[name]; do != nil {
		do(rel)
		answer["marker"] = b.marker
	}
	switch name {
	case "inspect":
		list := []any{}
		for _, i := range q.Items {
			st, err := os.Stat(b.full(string(i.Path)))
			if err != nil {
				list = append(list, map[string]any{"id": i.ID, "reason": "not_found"})
				continue
			}
			list = append(list, map[string]any{"id": i.ID, "size": st.Size(), "mtimeNs": st.ModTime().UnixNano(), "inode": 1})
		}
		answer["items"] = list
	case "lookup":
		list := []moverclient.Result{}
		for _, n := range q.Numbers {
			if i := b.items[n]; i != nil {
				list = append(list, b.result(i))
			} else {
				list = append(list, moverclient.Result{Number: n, State: "none"})
			}
		}
		answer["items"] = list
	case "items":
		list := []moverclient.Item{}
		for _, i := range b.items {
			if i.State != "restored" {
				i := *i
				i.Result = b.result(&i)
				list = append(list, i.Item)
			}
		}
		answer["items"] = list
	case "trash":
		answer["item"] = b.trash(q.Number, q.ID, rel, q.Size, q.Mtime)
	case "restore":
		answer["item"] = b.restore(q.Number)
	default:
		b.t.Error("asked for", name)
	}
	if do := b.after[name]; do != nil {
		do()
	}
	if b.lose[name] {
		panic(http.ErrAbortHandler)
	}
	_ = json.NewEncoder(w).Encode(answer)
}

func (b *bin) trash(number, id, rel string, size, mtime int64) moverclient.Result {
	if i := b.items[number]; i != nil {
		return b.result(i)
	}
	no := moverclient.Result{Number: number, ID: id, State: "none"}
	st, err := os.Stat(b.full(rel))
	switch why := b.refuse[filepath.Base(rel)]; {
	case b.relation != "own":
		no.Reason = "owner_" + b.relation
	case why != "":
		no.Reason = why
	case b.inTrash() >= b.total:
		no.Reason = "limit_total"
	case b.moved >= b.day:
		no.Reason = "limit_day"
	case err != nil:
		no.Reason = "not_found"
	case st.Size() != size || st.ModTime().UnixNano() != mtime:
		no.Reason = "changed"
	}
	if no.Reason != "" {
		return no
	}
	if err := os.Rename(b.full(rel), b.bin(number)); err != nil {
		b.t.Error(err)
	}
	b.moved++
	i := &binItem{size: size, mtime: mtime}
	i.Number, i.ID, i.State, i.Path, i.Size, i.Moved.At = number, id, "trashed", []byte(rel), size, 1767323045
	b.items[number] = i
	return i.Result
}

func (b *bin) restore(number string) moverclient.Result {
	i := b.items[number]
	if i == nil {
		return moverclient.Result{Number: number, State: "none", Reason: "unknown_number"}
	}
	r := b.result(i)
	if r.State != "trashed" || r.Reason != "" {
		return r
	}
	rel := string(i.Path)
	if r.Reason = b.refuse[filepath.Base(rel)]; r.Reason != "" {
		return r
	}
	if _, err := os.Stat(b.full(rel)); err == nil {
		r.Reason = "place_occupied"
		return r
	}
	_ = os.MkdirAll(filepath.Dir(b.full(rel)), 0o750)
	if err := os.Rename(b.bin(number), b.full(rel)); err != nil {
		b.t.Error(err)
	}
	i.State = "restored"
	return i.Result
}

func (b *bin) set(change func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	change()
}

// sent forgets what it tells.
func (b *bin) sent() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	all := b.asked
	b.asked = nil
	return all
}

type trashLab struct {
	*hiddenLab
	b      *bin
	socket string
	stop   func()
}

func newTrashLab(t *testing.T, logTo io.Writer) *trashLab {
	t.Helper()
	return withBin(newHiddenLab(t, logTo))
}

func withBin(h *hiddenLab) *trashLab {
	t := h.t
	t.Helper()
	l := &trashLab{hiddenLab: h}
	l.b = &bin{t: t, root: l.srv.Store.Root, away: t.TempDir(), marker: "m", relation: "own", day: 300, total: 1000, items: map[string]*binItem{},
		refuse: map[string]string{}, lose: map[string]bool{}, silent: map[string]bool{}, before: map[string]func(string){}, after: map[string]func(){}}
	dir, err := os.MkdirTemp("", "m") // the name of a socket must be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	l.socket = filepath.Join(dir, "s")
	ln, err := net.Listen("unix", l.socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: l.b, ReadHeaderTimeout: time.Second}}
	srv.Start()
	l.stop = sync.OnceFunc(srv.Close)
	t.Cleanup(l.stop)
	l.srv.Store.Mover = moverclient.New(context.Background(), l.socket)
	l.auth = l.admin
	return l
}

func (l *trashLab) restart() {
	l.t.Helper()
	old := l.srv
	store := &library.Store{DB: old.Store.DB, Root: old.Store.Root, Extra: old.Store.Extra, Layouts: old.Store.Layouts, Mover: old.Store.Mover}
	l.srv = &Server{Settings: old.Settings, Store: store, Renderer: old.Renderer, UI: old.UI, Log: old.Log, Now: old.Now}
	if err := store.CheckOwner(l.t.Context()); err != nil {
		l.t.Fatal(err)
	}
	l.h = l.srv.Handler()
	l.srv.SettleTrash(l.t.Context(), true)
}

func book(ids ...string) (items []library.SelectedWork) {
	for _, id := range ids {
		items = append(items, library.SelectedWork{Kind: "book", ID: id})
	}
	return items
}

func (l *trashLab) preview(items []library.SelectedWork) library.TrashPreview {
	l.t.Helper()
	rec := l.do("POST", trashURL+"/preview", map[string]any{"items": items})
	if rec.Code != 200 {
		l.t.Fatal(rec.Code, rec.Body)
	}
	return decodeJSON[library.TrashPreview](l.t, rec)
}

func (l *trashLab) send(items []library.SelectedWork, p library.TrashPreview) *httptest.ResponseRecorder {
	l.t.Helper()
	return l.do("POST", trashURL, map[string]any{"items": items, "revision": p.Revision, "batch": p.Batch})
}

// ended waits for the end of an operation.
func (l *trashLab) ended(rec *httptest.ResponseRecorder) TrashOperation {
	l.t.Helper()
	if rec.Code != 200 {
		l.t.Fatal(rec.Code, rec.Body)
	}
	op := decodeJSON[TrashOperation](l.t, rec)
	for end := time.Now().Add(20 * time.Second); op.Running; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			l.t.Fatalf("%+v", op)
		}
		op = decodeJSON[TrashOperation](l.t, l.do("GET", trashURL+"/operations/"+op.Batch, nil))
	}
	return op
}

func (l *trashLab) trash(items ...library.SelectedWork) TrashOperation {
	l.t.Helper()
	return l.ended(l.send(items, l.preview(items)))
}

// trashed expects that all of it goes well.
func (l *trashLab) trashed(items ...library.SelectedWork) TrashOperation {
	l.t.Helper()
	op := l.trash(items...)
	if op.Done == 0 || op.Done != op.Total || len(op.Failed) > 0 || op.Stopped != "" {
		l.t.Fatalf("%+v", op)
	}
	return op
}

func (l *trashLab) restore(body map[string]any) TrashOperation {
	l.t.Helper()
	return l.ended(l.do("POST", trashURL+"/restore", body))
}

func (l *trashLab) list() library.TrashList {
	l.t.Helper()
	return decodeJSON[library.TrashList](l.t, l.do("GET", trashURL, nil))
}

// refused expects that nothing was begun and nothing written.
func (l *trashLab) refused(rec *httptest.ResponseRecorder, code, text string) {
	l.t.Helper()
	got := decodeJSON[map[string]string](l.t, rec)
	if rec.Code != 409 || got["code"] != code || !strings.Contains(got["error"], text) {
		l.t.Fatal(rec.Code, rec.Body)
	}
	if n := l.count("trash_items"); n != 0 {
		l.t.Fatal(n, "records")
	}
	if asked := l.b.sent(); slices.Contains(asked, "trash") {
		l.t.Fatal(asked)
	}
}

func (l *trashLab) count(table string) (n int) {
	l.t.Helper()
	if err := l.srv.Store.DB.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		l.t.Fatal(err)
	}
	return n
}

func (l *trashLab) known(id string) bool {
	l.t.Helper()
	var is bool
	if err := l.srv.Store.DB.QueryRow("SELECT EXISTS(SELECT 1 FROM books WHERE id=?)", id).Scan(&is); err != nil {
		l.t.Fatal(err)
	}
	return is
}

// kept lists every row that people made, table by table.
func (l *trashLab) kept() map[string][]string {
	l.t.Helper()
	all := map[string][]string{}
	for _, table := range []string{"progress", "book_settings", "group_members", "library_groups", "work_links", "segments", "shelves", "tag_suppressions",
		"tag_aliases", "tag_links", "suggestions", "work_sources", "hidden_books", "reading_frequency", "page_revisions", "adopted_books", "book_page_order",
		"work_people WHERE manual", "work_meta WHERE manual_title IS NOT NULL OR manual_authors OR manual_circles"} {
		what := "*"
		if strings.HasPrefix(table, "work_meta") { // the rest is computed
			what = "work_id,manual_title,manual_authors,manual_circles"
		}
		rows, err := l.srv.Store.DB.Query("SELECT " + what + " FROM " + table) //nolint:gosec // G202: the names are above
		if err != nil {
			l.t.Fatal(err)
		}
		names, _ := rows.Columns()
		all[table] = []string{}
		for rows.Next() {
			row, to := make([]any, len(names)), make([]any, len(names))
			for i := range row {
				to[i] = &row[i]
			}
			if err := rows.Scan(to...); err != nil {
				l.t.Fatal(err)
			}
			all[table] = append(all[table], fmt.Sprintf("%q", row))
		}
		_ = rows.Close()
		slices.Sort(all[table])
	}
	return all
}

func (l *trashLab) sameRows(what string, before map[string][]string) {
	l.t.Helper()
	for table, rows := range l.kept() {
		if !slices.Equal(rows, before[table]) {
			l.t.Errorf("%s: %s was %q, is %q", what, table, before[table], rows)
		}
	}
}

// files lists the names in the library, and how many files the trash has.
func (l *trashLab) files() (names []string, away int) {
	l.t.Helper()
	if err := filepath.WalkDir(l.srv.Store.Root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(l.srv.Store.Root, p)
			names = append(names, filepath.ToSlash(rel))
		}
		return err
	}); err != nil {
		l.t.Fatal(err)
	}
	all, err := os.ReadDir(l.b.away)
	if err != nil {
		l.t.Fatal(err)
	}
	return names, len(all)
}

func sameAnswers(t *testing.T, before, after map[string]*httptest.ResponseRecorder) {
	t.Helper()
	for u, rec := range before {
		if strings.HasPrefix(u, trashURL) || strings.HasPrefix(u, "/api/v1/scan") || strings.HasPrefix(u, "/api/v1/admin/mounts") {
			continue // free space, times and the trash itself
		}
		got := after[u]
		if got == nil || got.Code != rec.Code || got.Body.String() != rec.Body.String() || got.Header().Get("X-Total-Count") != rec.Header().Get("X-Total-Count") {
			t.Errorf("%s was\n%s and is\n%v", u, rec.Body, got.Body)
		}
	}
}

// What a person sees and what is on the disk go together, and all of it comes back.
func TestTrashAndBack(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	l := newTrashLab(t, &logs)
	before, rows := l.reads(), l.kept()
	for table := range rows {
		if slices.Contains([]string{"progress", "group_members", "work_links", "segments"}, table) && len(rows[table]) == 0 {
			t.Fatal("nothing to lose in", table)
		}
	}
	items := append(book(l.books[0]), library.SelectedWork{Kind: "series", ID: l.lonely}, library.SelectedWork{Kind: "book", ID: "nope"})
	p := l.preview(items)
	if p.Books != 2 || p.Series != 2 || len(p.Missing) != 1 || p.Size == 0 || p.Reading != 2 || p.Elsewhere != 0 || p.Folderless || p.Limit != 100 || p.Left != 300 ||
		p.TotalLimit != 1000 || p.Blocked != "" || !slices.Equal(p.Titles, []string{"秘密題", "秘密題"}) {
		t.Fatalf("%+v", p)
	}
	l.b.sent()
	l.refusedPlain(l.send(items, p)) // one of them is missing
	items = items[:2]
	logs.Reset()
	op := l.trashed(items...)
	if names, away := l.files(); away != 2 || slices.ContainsFunc(names, func(n string) bool { return strings.Contains(n, "秘密") }) {
		t.Fatal(names, away)
	}
	for _, id := range l.books {
		if rec := l.do("GET", "/api/v1/books/"+id, nil); rec.Code != 404 {
			t.Fatal(rec.Code)
		}
	}
	if rec := l.do("GET", "/api/v1/series/"+l.lonely, nil); rec.Code != 404 {
		t.Fatal("the empty series is still there")
	}
	l.sameRows("in the trash", rows)
	list := l.list()
	if list.State != library.TrashOwn || !list.CanRestore || list.Total != 2 || list.InTrash != 2 || list.Items[0].Title != "秘密題" || list.Items[0].Batch != op.Batch ||
		list.Items[0].BatchBooks != 2 || list.Items[0].MovedAt != "2026-01-02T03:04:05Z" || list.Items[0].Size == 0 || list.Items[0].Reason != "" {
		t.Fatalf("%+v", list)
	}
	if got := decodeJSON[library.TrashList](t, l.do("GET", trashURL+"?q=series-a&limit=1", nil)); got.Total != 1 || got.Items[0].ID != l.books[0] {
		t.Fatalf("%+v", got)
	}
	l.srv.Scan(t.Context()) // knows nothing of it
	l.sameRows("after a scan", rows)
	if n := l.list().Total; n != 2 {
		t.Fatal(n)
	}
	if out := logs.String(); strings.Contains(out, "秘密") || strings.Contains(out, l.books[0]) {
		t.Fatal(out)
	}
	if op := l.restore(map[string]any{"batch": op.Batch}); op.Done != 2 || !op.Restore || len(op.Failed) > 0 {
		t.Fatalf("%+v", op)
	}
	l.refusedPlainCode(l.do("POST", trashURL+"/restore", map[string]any{"batch": op.Batch}), "gone")
	if n := l.count("trash_items"); n != 0 {
		t.Fatal(n)
	}
	l.sameRows("put back", rows)
	after := l.reads()
	sameAnswers(t, before, after)
}

func (l *trashLab) refusedPlain(rec *httptest.ResponseRecorder) {
	l.t.Helper()
	l.refusedPlainCode(rec, "")
}

func (l *trashLab) refusedPlainCode(rec *httptest.ResponseRecorder, code string) {
	l.t.Helper()
	if rec.Code != 409 || decodeJSON[map[string]string](l.t, rec)["code"] != code {
		l.t.Fatal(rec.Code, rec.Body)
	}
}

// A viewer learns no title, author or number of what is in the trash: every read
// answers as if the books had never been.
func TestViewersCannotTellTrashedBooks(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	l.auth = l.viewer
	before := l.reads()
	everything := append(slices.Clone(secrets), l.books...)
	for _, s := range everything {
		if len(shown(before, s)) == 0 {
			t.Errorf("no read shows %s before", s)
		}
	}
	l.auth = l.admin
	l.trashed(append(book(l.books[0]), library.SelectedWork{Kind: "series", ID: l.lonely})...)
	l.auth = l.viewer
	at := l.reads() // at once
	l.srv.Scan(t.Context())
	trashed := l.reads()
	t.Logf("%d reads", len(trashed))
	for _, reads := range []map[string]*httptest.ResponseRecorder{at, trashed} {
		for _, s := range append(slices.Clone(everything), l.lonely) {
			if urls := shown(reads, s); len(urls) > 0 {
				t.Errorf("%s is still shown by %d reads: %v", s, len(urls), urls[:min(len(urls), 5)])
			}
		}
	}
	for u, rec := range trashed {
		if strings.HasPrefix(u, trashURL) && rec.Code != 403 {
			t.Error(u, rec.Code)
		}
	}
	if st := l.do("GET", "/api/v1/scan", nil).Body.String(); strings.Contains(st, "seen") || strings.Contains(st, "canDelete") {
		t.Error(st)
	}
	// The same library without the books, without a mover, and without what is only theirs.
	l.srv.Store.Mover = nil
	for _, q := range []string{`DELETE FROM trash_items`, `DELETE FROM library_groups WHERE name LIKE '秘密%'`} {
		if _, err := l.srv.Store.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	l.srv.Scan(t.Context())
	never := l.reads()
	sameAnswers(t, never, trashed)
	for _, id := range append(slices.Clone(l.books), l.lonely) {
		for u, rec := range trashed {
			if strings.Contains(u, "/"+id) {
				req := httptest.NewRequest("GET", strings.ReplaceAll(u, "/"+id, "/0123456789abcdef"), nil)
				req.Header.Set("Authorization", "Bearer "+l.auth)
				unknown := httptest.NewRecorder()
				l.h.ServeHTTP(unknown, req)
				if rec.Code != unknown.Code || rec.Body.String() != unknown.Body.String() {
					t.Errorf("%s: %d %s, but %d %s for an unknown one", u, rec.Code, rec.Body, unknown.Code, unknown.Body)
				}
			}
		}
	}
}

func TestTrashIsForAdministrators(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	for auth, code := range map[string]int{l.viewer: 403, "": 401} {
		l.auth = auth
		if got := l.do("POST", trashURL, map[string]any{"items": book(l.books[0]), "revision": "x", "batch": "x"}).Code; got != code {
			t.Error(got)
		}
		if got := l.do("POST", trashURL+"/preview", map[string]any{"items": book(l.books[0])}).Code; got != code {
			t.Error(got)
		}
		for _, path := range []string{"", "/operations/x"} {
			if got := l.do("GET", trashURL+path, nil).Code; got != code {
				t.Error(path, got)
			}
		}
		if got := l.do("POST", trashURL+"/restore", map[string]any{"batch": "x"}).Code; got != code {
			t.Error(got)
		}
	}
}

// Without a mover, as it runs today, nothing of this is there.
func TestNoTrashWithoutAMover(t *testing.T) {
	t.Parallel()
	l := newHiddenLab(t, io.Discard)
	l.auth = l.admin
	for _, path := range []string{"", "/operations/x"} {
		if got := l.do("GET", trashURL+path, nil).Code; got != 404 {
			t.Error(path, got)
		}
	}
	if got := l.do("POST", trashURL, map[string]any{"items": book(l.books[0]), "revision": "x", "batch": library.NewTrashNumber()}).Code; got != 404 {
		t.Error(got)
	}
	if st := l.do("GET", "/api/v1/scan", nil).Body.String(); strings.Contains(st, "canDelete") {
		t.Error(st)
	}
	if !l.srv.SettleTrash(t.Context(), true) {
		t.Error("something to settle")
	}
}

func TestTrashIsRefusedAsAWhole(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change     func(l *trashLab)
		code, text string
	}{
		"another database": {func(l *trashLab) { l.b.relation = "other" }, "blocked", "別の DB"},
		"nobody's":         {func(l *trashLab) { l.b.relation = "unset" }, "blocked", "まだ決まっていません"},
		"unsure":           {func(l *trashLab) { l.b.relation = "unsure" }, "blocked", "見分けられません"},
		"unheard of":       {func(l *trashLab) { l.b.relation = "later" }, "blocked", "版が合いません"},
		"not ready":        {func(l *trashLab) { l.b.notReady = true }, "blocked", "準備ができていません"},
		"stopped":          {func(l *trashLab) { l.stop() }, "blocked", "削除の係が止まっています。今は隠すことだけできます"},
		"full":             {func(l *trashLab) { l.b.total = 0 }, "limit", "ゴミ箱がいっぱいです（0冊）"},
		"enough today":     {func(l *trashLab) { l.b.day = 0 }, "limit", "24時間"},
		"almost full":      {func(l *trashLab) { l.b.total = 1 }, "limit", "あと1冊"},
		"one at a time":    {func(l *trashLab) { l.srv.Settings.TrashBatch = 1 }, "limit", "一度に削除できるのは1冊まで"},
		"scan":             {func(l *trashLab) { l.srv.scan.begin(l.srv.Now()) }, "scan", "走査"},
		"other work":       {func(l *trashLab) { l.srv.trash.work.Lock() }, "busy", "動いています"},
	} {
		t.Run(name, func(t *testing.T) {
			l := newTrashLab(t, io.Discard)
			items := book(l.books...)
			p := l.preview(items)
			c.change(l)
			names, _ := l.files()
			l.refused(l.send(items, p), c.code, c.text)
			if now, away := l.files(); away != 0 || !slices.Equal(names, now) {
				t.Fatal(now, away)
			}
			if c.code == "blocked" {
				if p := l.preview(items); p.Blocked == "" || !strings.Contains(p.Blocked, c.text) {
					t.Fatalf("%+v", p)
				}
			}
		})
	}
}

// C1, C2 and C3 from the side of the viewer: it does not even ask.
func TestTrashOfACopy(t *testing.T) {
	t.Parallel()
	t.Run("tags of another database", func(t *testing.T) {
		f := newMoverFixture(t)
		l := withBin(&hiddenLab{harness: f.harness, admin: ownerAdmin})
		l.b.root = f.srv.Store.Root
		f.takenBy("1")
		items := book(library.ID("book", library.RootLibrary, "series-a/vol 1.cbz"))
		p := l.preview(items)
		if !strings.Contains(p.Blocked, "別の DB") {
			t.Fatalf("%+v", p)
		}
		l.refused(l.send(items, p), "blocked", "別の DB")
	})
	t.Run("database replaced", func(t *testing.T) {
		f := newMoverFixture(t)
		l := withBin(&hiddenLab{harness: f.harness, admin: ownerAdmin})
		l.b.root = f.srv.Store.Root
		items := book(library.ID("book", library.RootLibrary, "series-a/vol 1.cbz"))
		p := l.preview(items)
		if p.Blocked != "" {
			t.Fatalf("%+v", p)
		}
		l.b.before["inspect"] = func(string) { f.replaceDatabase() } // at the last moment
		if op := l.ended(l.send(items, p)); op.Done != 0 || !strings.Contains(op.Stopped, "入れ替わりました") {
			t.Fatalf("%+v", op)
		}
		l.b.before = nil
		if l.count("trash_items") != 0 || slices.Contains(l.b.sent(), "trash") {
			t.Fatal("asked all the same")
		}
		l.refused(l.send(items, l.preview(items)), "blocked", "入れ替わりました")
		l.srv.SettleTrash(t.Context(), true)
		if asked := l.b.sent(); len(asked) != 0 {
			t.Fatal(asked)
		}
	})
	t.Run("the place is taken over in the middle", func(t *testing.T) {
		f := newMoverFixture(t)
		l := withBin(&hiddenLab{harness: f.harness, admin: ownerAdmin})
		l.b.root = f.srv.Store.Root
		var items []library.SelectedWork
		for range 2 {
			var id string
			if err := f.srv.Store.DB.QueryRow("SELECT id FROM books WHERE root=? ORDER BY rel_path LIMIT 1 OFFSET ?", library.RootLibrary, len(items)).Scan(&id); err != nil {
				t.Fatal(err)
			}
			items = append(items, book(id)...)
		}
		var once sync.Once
		l.b.before["trash"] = func(string) { once.Do(func() { f.takenBy("1") }) }
		op := l.trash(items...)
		if op.Total != 2 || op.Done != 1 || !strings.Contains(op.Stopped, "別の DB") || len(l.b.items) != 1 {
			t.Fatalf("%+v", op)
		}
	})
	t.Run("another trash at the last moment", func(t *testing.T) {
		l := newTrashLab(t, io.Discard)
		l.b.before["inspect"] = func(string) { l.b.marker = "another" }
		if op := l.trash(book(l.books[0])...); op.Done != 0 || op.Stopped == "" || l.count("trash_items") != 0 || slices.Contains(l.b.sent(), "trash") {
			t.Fatalf("%+v", op)
		}
	})
	t.Run("page edit places have no trash", func(t *testing.T) {
		f := newMoverFixture(t)
		l := withBin(&hiddenLab{harness: f.harness, admin: ownerAdmin})
		items := book(f.book)
		p := l.preview(items)
		if p.Elsewhere != 1 {
			t.Fatalf("%+v", p)
		}
		l.refused(l.send(items, p), "elsewhere", "この置き場の本はまだ削除できません。隠すことはできます")
	})
}

// Some books of an operation may stay, and the text says which and why.
func TestTrashGoesOnAfterARefusal(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	rows := l.kept()
	seen := library.ID("book", library.RootLibrary, "series-a/vol 1.cbz")
	l.b.refuse["秘密の巻.cbz"] = "folder_not_writable"
	op := l.trash(book(l.books[0], seen)...)
	if op.Total != 2 || op.Done != 1 || len(op.Failed) != 1 || op.Failed[0] != (TrashedFailed{"秘密題", "このフォルダーの本は移せません"}) || op.Stopped != "" {
		t.Fatalf("%+v", op)
	}
	if !l.known(l.books[0]) || l.known(seen) || l.count("trash_items") != 1 {
		t.Fatal("the wrong one")
	}
	l.b.refuse["秘密の巻.cbz"] = "limit_day"
	if op := l.trash(book(l.books...)...); op.Done != 0 || len(op.Failed) != 1 || !strings.Contains(op.Stopped, "24時間") {
		t.Fatalf("%+v", op)
	}
	if l.count("trash_items") != 1 {
		t.Fatal("a record of a book that never moved")
	}
	l.sameRows("refused", rows)
}

// The latest operation is first, and within one the volumes are as on a shelf.
func TestTrashOrder(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	for i, b := range [][4]string{ // batch, series, title, time
		{"new", "b", "vol 10", "2026-01-02T00:00:05Z"}, {"old", "a", "vol 1", "2026-01-01T00:00:00Z"}, {"new", "b", "vol 2", "2026-01-02T00:00:09Z"},
		{"new", "a", "vol 3", "2026-01-02T00:00:07Z"}, {"old", "a", "vol 0", "2026-01-01T00:00:01Z"},
	} {
		if _, err := l.srv.Store.DB.Exec(`INSERT INTO trash_items(number,marker,book_id,rel_path,title,series_title,size,batch,state,moved_at) VALUES (?,'m',?,'x',?,?,1,?,'trashed',?)`,
			fmt.Sprint(i), fmt.Sprint(i), b[2], b[1], b[0], b[3]); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	for _, i := range l.list().Items {
		got = append(got, i.Batch+" "+i.SeriesTitle+" "+i.Title)
	}
	if want := []string{"new a vol 3", "new b vol 2", "new b vol 10", "old a vol 0", "old a vol 1"}; !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

// The choice was confirmed for these very files.
func TestTrashOnlyWhatWasConfirmed(t *testing.T) {
	t.Parallel()
	replace := func(l *trashLab) {
		testcbz.Write(l.t, l.b.full("series-a/秘密の巻.cbz"), testcbz.Mixed()[:2])
	}
	t.Run("file replaced", func(t *testing.T) {
		l := newTrashLab(t, io.Discard)
		items := book(l.books[0])
		p := l.preview(items)
		replace(l)
		op := l.ended(l.send(items, p))
		if op.Done != 0 || len(op.Failed) != 1 || op.Failed[0].Reason != "ファイルが変わっています。走査し直してください" || l.count("trash_items") != 0 || slices.Contains(l.b.sent(), "trash") {
			t.Fatalf("%+v", op)
		}
		l.srv.Scan(t.Context()) // now it is another book under the same name
		l.refusedPlain(l.send(items, library.TrashPreview{Revision: p.Revision, Batch: library.NewTrashNumber()}))
	})
	t.Run("hidden meanwhile", func(t *testing.T) {
		l := newTrashLab(t, io.Discard)
		items := book(l.books...)
		p := l.preview(items)
		l.hide(book(l.books[0])...)
		l.refusedPlain(l.send(items, p))
	})
	t.Run("hidden between two books", func(t *testing.T) {
		l := newTrashLab(t, io.Discard)
		items := book(l.books...)
		p := l.preview(items)
		var once sync.Once
		l.b.before["trash"] = func(string) { once.Do(func() { l.hide(book(l.books[1])...) }) }
		// hide asks for no mover, so that it can run in between.
		op := l.ended(l.send(items, p))
		if op.Done != 1 || len(op.Failed) != 1 || !l.known(l.books[1]) {
			t.Fatalf("%+v", op)
		}
	})
}

// Whatever breaks off, the next start has the catalogue right and lost no row.
// deafAfterInspect: once a book is about to move, the mover tells no states any more.
func (l *trashLab) deafAfterInspect() {
	l.b.before["inspect"] = func(string) { l.b.silent["lookup"] = true }
}

func TestTrashAfterACrash(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		breaks func(l *trashLab)
		away   bool // the book is in the trash in the end
		after  func(l *trashLab)
	}{
		"before the mover hears": {func(l *trashLab) { l.b.silent["trash"] = true; l.deafAfterInspect() }, false, nil},
		"after the move":         {func(l *trashLab) { l.b.lose["trash"] = true; l.deafAfterInspect() }, true, nil},
		"after the move, with a scan first": {func(l *trashLab) { l.b.lose["trash"] = true; l.deafAfterInspect() }, true,
			func(l *trashLab) { l.srv.Scan(l.t.Context()) }},
		"after the move, put back by return-all": {func(l *trashLab) { l.b.lose["trash"] = true; l.deafAfterInspect() }, false,
			func(l *trashLab) {
				for n := range l.b.items {
					l.b.set(func() { l.b.restore(n) })
				}
			}},
	} {
		t.Run(name, func(t *testing.T) {
			l := newTrashLab(t, io.Discard)
			before, rows := l.reads(), l.kept()
			c.breaks(l)
			items := book(l.books[0])
			op := l.trash(items...)
			if op.Done != 0 || !strings.Contains(op.Stopped, "途切れました") || l.count("trash_items") != 1 {
				t.Fatalf("%+v", op)
			}
			l.sameRows("broken off", rows)
			l.b.set(func() { clear(l.b.silent); clear(l.b.lose); clear(l.b.before) })
			if c.after != nil {
				c.after(l)
			}
			for range 2 {
				l.restart()
				if l.known(l.books[0]) == c.away || l.count("trash_items") != map[bool]int{true: 1}[c.away] {
					t.Fatal("not settled", l.known(l.books[0]), l.count("trash_items"))
				}
				l.sameRows("after a start", rows)
			}
			if c.away {
				got := decodeJSON[TrashOperation](t, l.do("GET", trashURL+"/operations/"+op.Batch, nil))
				if got.Running || got.Done != 1 || got.Total != 0 || got.Stopped == "" {
					t.Fatalf("%+v", got)
				}
				if op := l.restore(map[string]any{"batch": op.Batch}); op.Done != 1 {
					t.Fatalf("%+v", op)
				}
			} else if rec := l.do("GET", trashURL+"/operations/"+op.Batch, nil); rec.Code != 404 {
				t.Fatal(rec.Code, rec.Body)
			}
			after := l.reads()
			sameAnswers(t, before, after)
		})
	}
}

// One lost answer is made up for at once.
func TestTrashAnswerLost(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	l.b.lose["trash"], l.b.lose["restore"] = true, true
	op := l.trashed(book(l.books...)...)
	if op := l.restore(map[string]any{"batch": op.Batch}); op.Done != 2 {
		t.Fatalf("%+v", op)
	}
	if !l.known(l.books[0]) || !l.known(l.books[1]) {
		t.Fatal("not registered")
	}
}

func TestTrashSentTwice(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	items := book(l.books...)
	p := l.preview(items)
	hold, reached := make(chan struct{}), make(chan struct{}, 9)
	release := sync.OnceFunc(func() { close(hold) })
	t.Cleanup(release)
	l.b.before["trash"] = func(string) { reached <- struct{}{}; <-hold }
	first := make(chan *httptest.ResponseRecorder, 1)
	send := func() *httptest.ResponseRecorder {
		raw, _ := json.Marshal(map[string]any{"items": items, "revision": p.Revision, "batch": p.Batch})
		req := httptest.NewRequest("POST", trashURL, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+l.admin)
		rec := httptest.NewRecorder()
		l.h.ServeHTTP(rec, req)
		return rec
	}
	go func() { first <- send() }()
	<-reached
	second := decodeJSON[TrashOperation](t, send())
	if !second.Running || second.Total != 2 || second.Batch != p.Batch {
		t.Fatalf("%+v", second)
	}
	// Meanwhile nothing else that changes the library may begin.
	if l.srv.scan.begin(l.srv.Now()) {
		t.Fatal("a scan began")
	}
	if l.srv.SettleTrash(t.Context(), true) {
		t.Fatal("settled in the middle")
	}
	l.refusedPlainCode(l.do("POST", trashURL+"/restore", map[string]any{"batch": p.Batch}), "busy")
	release()
	op := l.ended(<-first)
	if op.Done != 2 || len(l.b.items) != 2 {
		t.Fatalf("%+v", op)
	}
	if again := decodeJSON[TrashOperation](t, send()); again.Running || again.Done != 2 || len(l.b.items) != 2 {
		t.Fatalf("%+v", again)
	}
}

// The records are compared after every operation. Whoever restores the next book or starts a
// scan meanwhile waits for that, and is not sent away.
func TestTrashWhileSettling(t *testing.T) {
	t.Parallel()
	for _, scan := range []bool{false, true} {
		t.Run(fmt.Sprint("scan ", scan), func(t *testing.T) { trashWhileSettling(t, scan) })
	}
}

func trashWhileSettling(t *testing.T, scan bool) {
	l := newTrashLab(t, io.Discard)
	op := l.trashed(book(l.books...)...)
	reached, hold := make(chan struct{}), make(chan struct{})
	var once sync.Once
	l.b.set(func() {
		l.b.before["lookup"] = func(string) { once.Do(func() { close(reached); <-hold }) }
	})
	settled := make(chan bool, 1)
	go func() { settled <- l.srv.SettleTrash(context.Background(), true) }()
	<-reached
	time.AfterFunc(300*time.Millisecond, func() { close(hold) })
	if scan {
		if rec := l.do("POST", "/api/v1/scan", nil); rec.Code != http.StatusAccepted {
			t.Fatal(rec.Code, rec.Body)
		}
		for l.srv.scan.isRunning() {
			time.Sleep(5 * time.Millisecond)
		}
	} else if op := l.restore(map[string]any{"batch": op.Batch}); op.Done != 2 {
		t.Fatalf("%+v", op)
	}
	if !<-settled {
		t.Fatal("not settled")
	}
}

// What could not be compared is compared again soon, not after the long break.
func TestTrashNotComparedYet(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	l.trashed(book(l.books[0])...)
	settle := func(what string, want bool) {
		t.Helper()
		if got := l.srv.SettleTrash(t.Context(), true); got != want {
			t.Errorf("%s: %v", what, got)
		}
	}
	settle("all well", true)
	l.b.set(func() { l.b.silent["hello"] = true })
	settle("no answer", false)
	l.b.set(func() { l.b.silent["hello"], l.b.notReady = false, true })
	settle("not ready", false)
	l.b.set(func() { l.b.notReady, l.b.silent["lookup"] = false, true })
	settle("the answer is lost", false)
	state := func(to string) {
		l.b.set(func() {
			l.b.silent["lookup"] = false
			for _, i := range l.b.items {
				i.State = to
			}
		})
	}
	for _, s := range []string{"moving", "restoring"} {
		state(s)
		settle(s, false)
	}
	state("trashed")
	settle("well again", true)
}

// What others do to a book just while it moves is not lost.
func TestTrashBesideOtherWork(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	id := l.books[0]
	var once sync.Once
	l.b.before["trash"] = func(string) {
		once.Do(func() {
			if rec := l.do("PUT", "/api/v1/books/"+id+"/progress", map[string]any{"page": 0, "completed": true}); rec.Code >= 300 {
				t.Error(rec.Code)
			}
			st := decodeJSON[library.BulkState](t, l.do("POST", "/api/v1/group-selection", map[string]any{"items": book(id)}))
			if rec := l.do("POST", "/api/v1/group-selection/edit", map[string]any{"items": book(id), "revision": st.Revision, "action": "add", "new": map[string]string{"kind": "tag", "tagKind": "content", "name": "途中のタグ"}}); rec.Code != 200 {
				t.Error(rec.Code, rec.Body)
			}
			if rec := l.do("POST", "/api/v1/scan", nil); rec.Code != 409 {
				t.Error("a scan began", rec.Code)
			}
		})
	}
	op := l.trashed(book(id)...)
	rows := l.kept()
	if !strings.Contains(fmt.Sprint(rows["library_groups"]), "途中のタグ") {
		t.Fatal("no tag")
	}
	// A write to a book that is gone changes nothing.
	if rec := l.do("PUT", "/api/v1/books/"+id+"/progress", map[string]any{"page": 0, "completed": false}); rec.Code != 404 {
		t.Error(rec.Code)
	}
	l.restore(map[string]any{"batch": op.Batch})
	l.sameRows("put back", rows)
	var done bool
	if err := l.srv.Store.DB.QueryRow("SELECT completed FROM progress WHERE book_id=?", id).Scan(&done); err != nil || !done {
		t.Fatal(done, err)
	}
	groups := decodeJSON[[]library.Group](t, l.do("GET", "/api/v1/groups", nil))
	if i := slices.IndexFunc(groups, func(g library.Group) bool { return g.Name == "途中のタグ" }); i < 0 || groups[i].Count != 1 {
		t.Fatalf("%+v", groups)
	}
}

func TestTrashStopsWithTheServer(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	life, end := context.WithCancel(t.Context())
	l.srv.Store.Mover = moverclient.New(life, l.socket)
	l.b.before["trash"] = func(string) { end(); time.Sleep(50 * time.Millisecond) }
	op := l.trash(book(l.books...)...)
	if op.Done != 0 || op.Stopped == "" || len(op.Failed) != 1 {
		t.Fatalf("%+v", op)
	}
	within, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := l.srv.CloseTrash(within); err != nil {
		t.Fatal(err)
	}
	l.srv.Store.Mover = moverclient.New(context.Background(), l.socket)
	l.restart()
	if l.known(l.books[0]) || !l.known(l.books[1]) || l.count("trash_items") != 1 {
		t.Fatal("not settled")
	}
}

// settled runs the comparison and tells the reason of the only record, or "none".
func (l *trashLab) settled(retry bool) string {
	l.t.Helper()
	l.srv.SettleTrash(l.t.Context(), retry)
	var reason string
	if l.count("trash_items") == 0 {
		return "none"
	}
	if err := l.srv.Store.DB.QueryRow("SELECT state||' '||reason FROM trash_items").Scan(&reason); err != nil {
		l.t.Fatal(err)
	}
	return strings.TrimSpace(reason)
}

// L14: every row of the table by which the catalogue follows the mover.
func TestL14Settle(t *testing.T) {
	t.Parallel()
	const rel = "series-a/秘密の巻.cbz"
	var archive []byte // the same content, so that what is read from it stays the same
	copied := func(l *trashLab) {
		if err := os.WriteFile(l.b.full(rel), archive, 0o600); err != nil {
			l.t.Fatal(err)
		}
	}
	put := func(l *trashLab, state string) *binItem { // changes only what the mover says
		for _, i := range l.b.items {
			i.State = state
			return i
		}
		l.t.Fatal("no item")
		return nil
	}
	back := func(l *trashLab) {
		for n := range l.b.items {
			l.b.restore(n)
		}
	}
	for _, c := range []struct {
		name   string
		change func(l *trashLab)
		want   string // of the record
		known  bool   // the book is in the catalogue
		after  func(t *testing.T, l *trashLab)
	}{
		{"trashed", func(*trashLab) {}, "trashed", false, nil},
		{"trashed, another file there", func(l *trashLab) {
			copied(l)
			l.srv.Scan(l.t.Context())
		}, "trashed", true, func(t *testing.T, l *trashLab) {
			op := l.restore(map[string]any{"numbers": []string{l.list().Items[0].Number}})
			if op.Done != 0 || op.Failed[0].Reason != "同じ場所に別の本があります" || l.list().Total != 1 {
				t.Fatalf("%+v", op)
			}
		}},
		{"moving", func(l *trashLab) { put(l, "moving") }, "trashed", false, nil},
		{"restoring", func(l *trashLab) { put(l, "restoring") }, "trashed", false, nil},
		{"purging", func(l *trashLab) { put(l, "purging") }, "trashed", false, nil},
		{"purged is for a later version", func(l *trashLab) { put(l, "purged") }, "trashed viewer_purged", false, nil},
		{"restored", back, "none", true, nil},
		{"restored and moved away", func(l *trashLab) {
			back(l)
			if err := os.Rename(l.b.full(rel), filepath.Join(l.b.away, "elsewhere")); err != nil {
				l.t.Fatal(err)
			}
		}, "none", false, nil},
		{"restored and broken", func(l *trashLab) {
			back(l)
			if err := os.WriteFile(l.b.full(rel), []byte("no archive"), 0o600); err != nil {
				l.t.Fatal(err)
			}
		}, "trashed viewer_cannot_register", false, func(t *testing.T, l *trashLab) {
			if got := l.list().Items[0].Reason; !strings.Contains(got, "読み込めません") {
				t.Fatal(got)
			}
			copied(l)
			if got := l.settled(false); got != "trashed viewer_cannot_register" {
				t.Fatal("read again without a reason to", got)
			}
			if got := l.settled(true); got != "none" || !l.known(l.books[0]) {
				t.Fatal(got)
			}
		}},
		{"the mover forgot it", func(l *trashLab) { clear(l.b.items) }, "trashed viewer_record_lost", false, nil},
		{"lost in both places", func(l *trashLab) {
			for n := range l.b.items {
				if err := os.Remove(l.b.bin(n)); err != nil {
					l.t.Fatal(err)
				}
			}
		}, "trashed check_missing", false, nil},
		{"not ready", func(l *trashLab) { back(l); l.b.notReady = true }, "trashed", false, nil},
		{"another trash", func(l *trashLab) { back(l); l.b.marker = "other" }, "trashed", false, nil},
		{"stopped", func(l *trashLab) { back(l); l.stop() }, "trashed", false, func(t *testing.T, l *trashLab) {
			list := l.list()
			if list.CanRestore || list.Total != 1 || list.State != library.TrashStopped || list.CheckedAt != "2026-01-02T03:04:05Z" || !strings.Contains(list.Blocked, "止まっています") {
				t.Fatalf("%+v", list)
			}
			l.refusedPlainCode(l.do("POST", trashURL+"/restore", map[string]any{"numbers": []string{list.Items[0].Number}}), "blocked")
		}},
		{"no record here", func(l *trashLab) {
			if _, err := l.srv.Store.DB.Exec("DELETE FROM trash_items"); err != nil {
				l.t.Fatal(err)
			}
		}, "trashed", false, func(t *testing.T, l *trashLab) {
			if list := l.list(); list.Total != 1 || list.Items[0].Title != "秘密題" || list.Items[0].SeriesTitle != "series-a" {
				t.Fatalf("%+v", list)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := newTrashLab(t, io.Discard)
			rows := l.kept()
			var err error
			if archive, err = os.ReadFile(l.b.full(rel)); err != nil {
				t.Fatal(err)
			}
			l.trashed(book(l.books[0])...)
			l.settled(false)
			c.change(l)
			for range 2 {
				if got := l.settled(false); got != c.want || l.known(l.books[0]) != c.known {
					t.Fatalf("the record is %q, want %q; known %v", got, c.want, l.known(l.books[0]))
				}
				l.sameRows(c.name, rows)
			}
			if c.after != nil {
				c.after(t, l)
				l.sameRows(c.name, rows)
			}
		})
	}
}

// The viewer may not be able to look, which says nothing about the file.
func TestL14FolderNotReadable(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs permissions that hold")
	}
	for _, back := range []bool{false, true} {
		l := newTrashLab(t, io.Discard)
		rows := l.kept()
		l.trashed(book(l.books[0])...)
		if back {
			for n := range l.b.items {
				l.b.restore(n)
			}
		}
		folder := l.b.full("series-a")
		if err := os.Chmod(folder, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(folder, 0o750) }) //nolint:gosec // G302: a folder
		if got := l.settled(true); got != "trashed viewer_cannot_look" {
			t.Fatal(got)
		}
		l.sameRows("not readable", rows)
		if err := os.Chmod(folder, 0o750); err != nil { //nolint:gosec // G302: a folder
			t.Fatal(err)
		}
		want := map[bool]string{false: "trashed", true: "none"}[back]
		if got := l.settled(false); got != want || l.known(l.books[0]) != back {
			t.Fatal(got)
		}
	}
}

// L15 from the side of the viewer: a library that is gone, empty or another one says
// nothing about its books.
func TestL15LibraryAway(t *testing.T) {
	t.Parallel()
	for _, empty := range []bool{false, true} {
		l := newTrashLab(t, io.Discard)
		rows := l.kept()
		op := l.trashed(book(l.books[0])...)
		for n := range l.b.items {
			l.b.restore(n)
		}
		root := l.srv.Store.Root
		if err := os.Rename(root, root+" aside"); err != nil {
			t.Fatal(err)
		}
		if empty {
			if err := os.Mkdir(root, 0o750); err != nil {
				t.Fatal(err)
			}
		}
		for range 2 {
			if got := l.settled(true); got != "trashed" {
				t.Fatal(got)
			}
			l.srv.Scan(t.Context())
		}
		if got := l.count("books"); got == 0 {
			t.Fatal("the books are forgotten")
		}
		// The mover may still see the disk that this side has lost.
		if op := l.trash(book(l.books[1])...); op.Done != 0 || !strings.Contains(op.Stopped, "つながっていません") || l.b.inTrash() != 0 || l.count("trash_items") != 1 {
			t.Fatalf("%+v", op)
		}
		l.sameRows("away", rows)
		if empty {
			if err := os.Remove(root); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Rename(root+" aside", root); err != nil {
			t.Fatal(err)
		}
		if got := l.settled(false); got != "none" || !l.known(l.books[0]) {
			t.Fatal(got, op)
		}
	}
}

// C5 and C6: a copy shows all that is in the trash, can put it back, and makes no
// records. The original finds the book with everything.
func TestTrashOfAnotherDatabase(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	rows := l.kept()
	l.trashed(book(l.books...)...)
	first := l.list().Items[0]
	if _, err := l.srv.Store.DB.Exec("DELETE FROM trash_items WHERE number<>?", first.Number); err != nil {
		t.Fatal(err)
	}
	l.b.relation = "other"
	for range 2 {
		l.restart()
		if n := l.count("trash_items"); n != 1 {
			t.Fatal(n, "records")
		}
		owner := decodeJSON[library.OwnerReport](t, l.do("GET", ownerURL, nil))
		if owner.UnknownBooks == nil || *owner.UnknownBooks != 1 || owner.Token == "" {
			t.Fatalf("%+v", owner)
		}
	}
	list := l.list()
	if list.State != library.TrashOther || !list.CanRestore || list.Total != 2 || !strings.Contains(list.Blocked, "別の DB") {
		t.Fatalf("%+v", list)
	}
	other := list.Items[slices.IndexFunc(list.Items, func(i library.TrashItem) bool { return i.Number != first.Number })]
	if other.Title != "秘密題" {
		t.Fatalf("%+v", other)
	}
	if op := l.restore(map[string]any{"numbers": []string{other.Number}}); op.Done != 1 {
		t.Fatalf("%+v", op)
	}
	if !l.known(other.ID) || l.count("trash_items") != 1 {
		t.Fatal("not registered")
	}
	l.sameRows("put back by a copy", rows)
}
