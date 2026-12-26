package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

// aside takes the library away from this side, and gives back what returns it.
func (l *trashLab) aside() (back func()) {
	l.t.Helper()
	root := l.srv.Store.Root
	if err := os.Rename(root, root+" aside"); err != nil {
		l.t.Error(err)
	}
	return func() {
		l.t.Helper()
		if err := os.Rename(root+" aside", root); err != nil {
			l.t.Fatal(err)
		}
	}
}

// moves counts how often the mover was asked to move a book away.
func (l *trashLab) moves() (n int) {
	for _, what := range l.b.sent() {
		if what == "trash" {
			n++
		}
	}
	return n
}

// A deletion that arrives once more after its books were put back, moves none of them,
// also after a start, and with a database from before the deletion.
func TestTrashSentAgainAfterRestore(t *testing.T) {
	t.Parallel()
	for name, meanwhile := range map[string]func(l *trashLab){
		"at once":       func(*trashLab) {},
		"after a start": func(l *trashLab) { l.restart() },
		"with an earlier database": func(l *trashLab) {
			if _, err := l.srv.Store.DB.Exec("DELETE FROM trash_items"); err != nil {
				l.t.Fatal(err)
			}
			l.restart()
		},
		"with a record that is left": func(l *trashLab) {
			if _, err := l.srv.Store.DB.Exec(`INSERT INTO trash_items SELECT number,'m',id,'series-a/秘密の巻.cbz','t','s',1,'x','requested','','','' FROM (SELECT ? number, ? id)`,
				strings.Repeat("0", 32), l.books[0]); err != nil {
				l.t.Fatal(err)
			}
			l.restart()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newTrashLab(t, io.Discard)
			items := book(l.books...)
			p := l.preview(items)
			first := l.ended(l.send(items, p))
			if first.Done != 2 {
				t.Fatalf("%+v", first)
			}
			if op := l.restore(map[string]any{"batch": p.Batch}); op.Done != 2 {
				t.Fatalf("%+v", op)
			}
			rows := l.kept()
			meanwhile(l)
			l.moves()
			rec := l.send(items, p)
			if name == "at once" { // still remembered
				if op := l.ended(rec); op.Done != 2 || op.Total != 2 {
					t.Fatalf("%+v", op)
				}
			} else if got := decodeJSON[map[string]string](t, rec); rec.Code != 409 || got["code"] != "used" || !strings.Contains(got["error"], "前に") {
				t.Fatal(rec.Code, rec.Body)
			}
			if n := l.moves(); n != 0 || l.b.inTrash() != 0 || !l.known(l.books[0]) || !l.known(l.books[1]) || l.count("trash_items") != 0 {
				t.Fatal("moved again", n, l.b.inTrash(), l.count("trash_items"))
			}
			l.sameRows("sent again", rows)
			// Whoever chooses them anew deletes them.
			l.trashed(items...)
		})
	}
}

// The rest of an operation that ended early is not made up for by the same request later.
func TestTrashSentAgainMovesNoRest(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	items := book(library.ID("book", library.RootLibrary, "series-a/vol 1.cbz"), l.books[0])
	p := l.preview(items)
	l.b.refuse["秘密の巻.cbz"] = "read_only"
	if op := l.ended(l.send(items, p)); op.Done != 1 || op.Stopped == "" {
		t.Fatalf("%+v", op)
	}
	if op := l.restore(map[string]any{"batch": p.Batch}); op.Done != 1 {
		t.Fatalf("%+v", op)
	}
	l.b.set(func() { clear(l.b.refuse) })
	l.restart()
	l.refusedPlainCode(l.send(items, p), "used")
	if l.b.inTrash() != 0 {
		t.Fatal("moved")
	}
}

// The mover is the last to refuse: the record of an earlier look may be older.
func TestTrashNumbersAreOfTheBatch(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	items := book(l.books[0])
	p := l.preview(items)
	l.ended(l.send(items, p))
	plan, err := l.srv.Store.PlanTrash(t.Context(), book(l.books[1]), l.preview(book(l.books[1])).Revision, library.NewTrashNumber(), 100)
	if err != nil || len(plan) != 1 {
		t.Fatal(plan, err)
	}
	other := library.NewTrashNumber()
	if out, err := l.srv.Store.TrashBook(t.Context(), plan[0], other, l.srv.Now()); err != nil || out.Reason != "" {
		t.Fatal(out, err)
	}
	for n := range l.b.items {
		if op := l.restore(map[string]any{"numbers": []string{n}}); op.Done != 1 {
			t.Fatalf("%+v", op)
		}
	}
	out, err := l.srv.Store.TrashBook(t.Context(), plan[0], other, l.srv.Now())
	if err != nil || !strings.Contains(out.Reason, "戻した本") || l.b.inTrash() != 0 || l.count("trash_items") != 0 {
		t.Fatal(out, err)
	}
}

// Two equal requests that wait for the same moment move the books once.
func TestTrashSentTwiceAtTheSameTime(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	items := book(l.books...)
	p := l.preview(items)
	l.moves()
	l.srv.trash.settling.Store(true) // both have looked for the operation, and wait
	l.srv.trash.work.Lock()
	answers := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() {
			raw, _ := json.Marshal(map[string]any{"items": items, "revision": p.Revision, "batch": p.Batch})
			req := httptest.NewRequest("POST", trashURL, bytes.NewReader(raw))
			req.Header.Set("Authorization", "Bearer "+l.admin)
			rec := httptest.NewRecorder()
			l.h.ServeHTTP(rec, req)
			answers <- rec
		}()
	}
	time.Sleep(200 * time.Millisecond)
	l.srv.trash.work.Unlock()
	for range 2 {
		if op := l.ended(<-answers); op.Done != 2 || op.Total != 2 || op.Stopped != "" || len(op.Failed) > 0 {
			t.Errorf("%+v", op)
		}
	}
	l.srv.trash.settling.Store(false)
	if n := l.moves(); n != 2 {
		t.Error(n, "moves")
	}
}

// Administrators see how many books in the trash carry a tag before they remove it.
func TestGroupsCountTrashedBooks(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	seen := library.ID("book", library.RootLibrary, "series-a/vol 1.cbz")
	if rec := l.do("PUT", "/api/v1/groups/"+l.hiddenLab.list+"/books", map[string]string{"action": "add", "bookId": seen}); rec.Code >= 300 {
		t.Fatal(rec.Code, rec.Body)
	}
	counts := func(id string) (n [3]int) {
		t.Helper()
		groups := decodeJSON[[]library.Group](t, l.do("GET", "/api/v1/groups", nil))
		i := slices.IndexFunc(groups, func(g library.Group) bool { return g.ID == id })
		if i < 0 {
			return [3]int{-1}
		}
		return [3]int{groups[i].Count, groups[i].HiddenCount, groups[i].TrashCount}
	}
	is := func(what, id string, want [3]int) {
		t.Helper()
		if got := counts(id); got != want {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}
	is("before", l.tag, [3]int{2, 0, 0})
	op := l.trashed(book(l.books...)...)
	is("in the trash", l.tag, [3]int{0, 0, 2})
	is("beside a visible one", l.hiddenLab.list, [3]int{1, 0, 2})
	l.auth = l.viewer
	is("a viewer", l.tag, [3]int{-1})
	is("a viewer, beside a visible one", l.hiddenLab.list, [3]int{1, 0, 0})
	if body := l.do("GET", "/api/v1/groups", nil).Body.String(); strings.Contains(body, "trashCount") {
		t.Error(body)
	}
	l.auth = l.admin
	l.restore(map[string]any{"batch": op.Batch})
	is("back", l.tag, [3]int{2, 0, 0})
}

// The number on "put all of it back" is what comes back, also while the list is searched.
func TestTrashBatchBooksWhileSearching(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	seen := library.ID("book", library.RootLibrary, "series-a/vol 1.cbz")
	op := l.trashed(book(seen, l.books[0], l.books[1])...)
	list := decodeJSON[library.TrashList](t, l.do("GET", trashURL+"?q=vol", nil))
	if list.Total != 1 || list.Items[0].BatchBooks != 3 {
		t.Fatalf("%+v", list)
	}
	if got := l.restore(map[string]any{"batch": op.Batch}); got.Done != list.Items[0].BatchBooks {
		t.Fatalf("%+v", got)
	}
}

// The library can go away from this side just after the mover moved the book.
func TestTrashLibraryAwayAfterTheMove(t *testing.T) {
	t.Parallel()
	for _, restore := range []bool{false, true} {
		l := newTrashLab(t, io.Discard)
		rows := l.kept()
		var back func()
		gone := func() {
			if back == nil {
				back = l.aside()
			}
		}
		var op TrashOperation
		if restore {
			batch := l.trashed(book(l.books[0])...).Batch
			l.b.set(func() { l.b.after["restore"] = gone })
			op = l.restore(map[string]any{"batch": batch})
		} else {
			l.b.set(func() { l.b.after["trash"] = gone })
			op = l.trash(book(l.books[0])...)
		}
		if op.Done != 0 || len(op.Failed) != 1 || !strings.Contains(op.Failed[0].Reason, "自動") || strings.Contains(op.Failed[0].Reason, "走査し直して") {
			t.Fatalf("%+v", op)
		}
		if l.srv.SettleTrash(t.Context(), true) {
			t.Fatal("taken for compared")
		}
		back()
		if !l.srv.SettleTrash(t.Context(), false) || l.known(l.books[0]) != restore || l.count("trash_items") != map[bool]int{false: 1}[restore] {
			t.Fatal("not settled", l.known(l.books[0]))
		}
		l.sameRows("away", rows)
	}
}

// A database from before a deletion lists all that is in the trash, also while the library
// cannot be compared with it, whether or not it knows a part of the books.
func TestTrashListedWhileTheLibraryIsAway(t *testing.T) {
	t.Parallel()
	seen := library.ID("book", library.RootLibrary, "series-a/vol 1.cbz")
	for _, c := range []struct {
		knows     int
		unscanned bool
	}{{0, false}, {0, true}, {1, false}, {1, true}} {
		t.Run(fmt.Sprintf("%d known, never scanned: %v", c.knows, c.unscanned), func(t *testing.T) {
			t.Parallel()
			l := newTrashLab(t, io.Discard)
			rows := l.kept()
			if op := l.trashed(book(append(slices.Clone(l.books), seen)...)...); op.Done != 3 {
				t.Fatalf("%+v", op)
			}
			if _, err := l.srv.Store.DB.Exec("DELETE FROM trash_items WHERE number NOT IN (SELECT number FROM trash_items ORDER BY number LIMIT ?)", c.knows); err != nil {
				t.Fatal(err)
			}
			if n := l.count("trash_items"); n != c.knows {
				t.Fatal(n, "records")
			}
			back := l.aside()
			if c.unscanned {
				back()
				if _, err := l.srv.Store.DB.Exec("DELETE FROM mount_identity"); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if l.srv.SettleTrash(t.Context(), true) {
					t.Fatal("taken for compared")
				}
				if got := l.list(); got.InTrash != 3 || got.Total != 3 || len(got.Items) != 3 {
					t.Fatalf("%+v", got)
				}
			}
			if c.unscanned {
				l.srv.Scan(t.Context())
			} else {
				back()
			}
			if !l.srv.SettleTrash(t.Context(), false) || l.list().Total != 3 {
				t.Fatalf("%+v", l.list())
			}
			l.sameRows("listed", rows)
		})
	}
}

// Nothing counts as compared when the library is away and the trash becomes another one.
func TestTrashReplacedWhileTheLibraryIsAway(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	l.trashed(book(l.books[0])...)
	back := l.aside()
	defer back()
	l.b.set(func() { l.b.after["lookup"] = func() { l.b.marker = "another" } })
	if l.srv.SettleTrash(t.Context(), true) || l.b.marker != "another" {
		t.Fatal("taken for compared")
	}
}

// A scan that went well may have changed what the comparison sees.
func TestScanMakesTheTrashCompare(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	woken := func() bool {
		select {
		case <-l.srv.trash.signal():
			return true
		default:
			return false
		}
	}
	woken()
	l.srv.Scan(t.Context())
	if !woken() {
		t.Error("not compared after a scan")
	}
	back := l.aside()
	l.srv.Scan(t.Context())
	if woken() {
		t.Error("compared after a scan that failed")
	}
	back()
}

// What a person can do depends on the reason.
func TestTrashReasons(t *testing.T) {
	t.Parallel()
	t.Run("never scanned to the end", func(t *testing.T) {
		t.Parallel()
		l := newTrashLab(t, io.Discard)
		if _, err := l.srv.Store.DB.Exec("DELETE FROM mount_identity"); err != nil {
			t.Fatal(err)
		}
		if op := l.trash(book(l.books[0])...); op.Done != 0 || !strings.Contains(op.Stopped, "走査が最後まで終わっていません") || l.moves() != 0 {
			t.Fatalf("%+v", op)
		}
	})
	t.Run("half way", func(t *testing.T) {
		t.Parallel()
		l := newTrashLab(t, io.Discard)
		l.b.lose["trash"] = true
		l.b.after["trash"] = func() {
			for _, i := range l.b.items {
				i.State = "moving"
			}
		}
		if op := l.trash(book(l.books[0])...); op.Done != 0 || op.Failed[0].Reason != "途中で止まりました。自動で確かめ直します" {
			t.Fatalf("%+v", op)
		}
		l.b.set(func() {
			clear(l.b.after)
			for _, i := range l.b.items {
				i.State = "trashed"
			}
		})
		l.srv.SettleTrash(t.Context(), true)
		l.b.set(func() {
			l.b.lose["restore"] = true
			l.b.after["restore"] = func() {
				for _, i := range l.b.items {
					i.State = "restoring"
				}
			}
		})
		if op := l.restore(map[string]any{"numbers": []string{l.list().Items[0].Number}}); op.Done != 0 || op.Failed[0].Reason != "途中で止まりました。自動で確かめ直します" {
			t.Fatalf("%+v", op)
		}
	})
	t.Run("no permission", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("needs permissions that hold")
		}
		l := newTrashLab(t, io.Discard)
		folder := l.b.full("series-a")
		if err := os.Chmod(folder, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(folder, 0o750) }) //nolint:gosec // G302: a folder
		if op := l.trash(book(l.books[0])...); op.Done != 0 || !strings.Contains(op.Failed[0].Reason, "権限") || slices.Contains(l.b.sent(), "inspect") {
			t.Fatalf("%+v", op)
		}
	})
}

// Whoever asks late still hears how an operation ended, and nothing is made up about one
// that is forgotten.
func TestTrashOperationsAreRemembered(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	l.b.refuse["秘密の巻.cbz"] = "folder_not_writable"
	seen := library.ID("book", library.RootLibrary, "series-a/vol 1.cbz")
	first := l.trash(book(seen, l.books[0])...)
	l.b.set(func() { clear(l.b.refuse) })
	second := l.trashed(book(l.books[0])...)
	ask := func(batch string) TrashOperation {
		t.Helper()
		return l.ended(l.do("GET", trashURL+"/operations/"+batch, nil))
	}
	for _, want := range []TrashOperation{first, second} {
		if got := ask(want.Batch); got.Total != want.Total || got.Done != want.Done || got.Stopped != "" || !slices.Equal(got.Failed, want.Failed) {
			t.Errorf("%+v, want %+v", got, want)
		}
	}
	l.restart()
	if got := ask(first.Batch); got.Total != 0 || got.Done != 1 || strings.Contains(got.Stopped, "止まり") || !strings.Contains(got.Stopped, "途中経過は残っていません") {
		t.Fatalf("%+v", got)
	}
}

// The series keeps no author of a book that went, even if the volume beside it cannot be
// read for new ones.
func TestTrashBesideBrokenMetadata(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	if _, err := l.srv.Store.DB.Exec(`UPDATE work_meta SET comicinfo='{"series":' WHERE work_id=?`, library.ID("book", library.RootLibrary, "series-a/vol 1.cbz")); err != nil {
		t.Fatal(err)
	}
	const search = "/api/v1/series?q=%E7%A7%98%E5%AF%86%E4%BD%9C%E8%80%85"
	l.auth = l.viewer
	if body := l.do("GET", search, nil).Body.String(); !strings.Contains(body, l.series) {
		t.Fatal("not found before", body)
	}
	l.auth = l.admin
	l.trashed(book(l.books[0], l.books[1])...)
	l.auth = l.viewer
	for _, u := range []string{"/api/v1/series/" + l.series, search} {
		if body := l.do("GET", u, nil).Body.String(); strings.Contains(body, "秘密") || strings.Contains(body, l.books[0]) || u == search && strings.Contains(body, l.series) {
			t.Error(u, body)
		}
	}
}

// Without an administrator the numbers of a scan would tell how many books are in the trash.
func TestScanCountsWithTrashAndNoAdministrator(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	if st := h.do("GET", "/api/v1/scan", nil).Body.String(); !strings.Contains(st, `"seen":2`) {
		t.Fatal(st)
	}
	if _, err := h.srv.Store.DB.Exec(`INSERT INTO trash_items(number,marker,book_id,rel_path,title,series_title,size,batch,state,moved_at) VALUES ('n','m','b','r','t','s',1,'b','trashed','')`); err != nil {
		t.Fatal(err)
	}
	h.srv.Scan(t.Context())
	if st := h.do("GET", "/api/v1/scan", nil).Body.String(); strings.Contains(st, "seen") || strings.Contains(st, "unchanged") || !strings.Contains(st, `"canScan":true`) {
		t.Fatal(st)
	}
}

// Another trash that answers in the middle of a comparison knows none of the numbers.
// Its answers say nothing about these books.
func TestTrashReplacedWhileComparing(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	rows := l.kept()
	l.trashed(book(l.books[0])...)
	l.srv.SettleTrash(t.Context(), true)
	mine := l.b.items
	l.b.set(func() {
		l.b.before["lookup"] = func(string) { l.b.marker, l.b.items = "another", map[string]*binItem{} }
	})
	if l.srv.SettleTrash(t.Context(), true) {
		t.Error("taken for compared")
	}
	var state string
	if err := l.srv.Store.DB.QueryRow("SELECT state||reason FROM trash_items").Scan(&state); err != nil || state != "trashed" {
		t.Error(state, err)
	}
	l.b.set(func() { clear(l.b.before); l.b.marker, l.b.items = "m", mine })
	if !l.srv.SettleTrash(t.Context(), true) || l.known(l.books[0]) {
		t.Error("not settled")
	}
	l.sameRows("another trash", rows)
}

func TestTrashPreviewCountsHiddenVolumes(t *testing.T) {
	t.Parallel()
	l := newTrashLab(t, io.Discard)
	series := []library.SelectedWork{{Kind: "series", ID: l.series}}
	seen := book(library.ID("book", library.RootLibrary, "series-a/vol 1.cbz"))
	if p := l.preview(series); p.Hidden != 0 || p.Books != 3 {
		t.Fatalf("%+v", p)
	}
	l.hide(book(l.books...)...) // the other one is of a series that is not chosen
	if p := l.preview(append(series, series...)); p.Hidden != 1 || p.Books != 2 {
		t.Errorf("%+v", p)
	}
	if p := l.preview(seen); p.Hidden != 0 || p.Books != 1 {
		t.Errorf("only one volume of the series: %+v", p)
	}
	l.trashed(series...)
	if !l.known(l.books[0]) {
		t.Error("the hidden volume was moved")
	}
}

// Books in the trash keep their tags like hidden ones, so an undo is for them as well.
func TestUndoBulkOfTrashedBooks(t *testing.T) {
	t.Parallel()
	const url = "/api/v1/group-selection"
	l := newTrashLab(t, io.Discard)
	seen := library.ID("book", library.RootLibrary, "series-a/vol 1.cbz")
	items := book(append(slices.Clone(l.books), seen)...)
	groups := decodeJSON[[]library.Group](t, l.do("GET", "/api/v1/groups", nil))
	auto := groups[slices.IndexFunc(groups, func(g library.Group) bool { return g.Name == "秘密タグ" })].ID
	for name, change := range map[string]map[string]any{
		"new tag":            {"action": "add", "new": map[string]string{"kind": "tag", "name": "架空"}},
		"new collection":     {"action": "add", "new": map[string]string{"kind": "collection", "name": "架空"}},
		"tag kept by hand":   {"action": "add", "groupId": auto},
		"tag off":            {"action": "remove", "groupId": l.tag},
		"automatic tag off":  {"action": "remove", "groupId": auto, "includeHeld": true},
		"out of collections": {"action": "remove", "groupId": l.hiddenLab.list},
	} {
		before := l.kept()
		state := decodeJSON[library.BulkState](t, l.do("POST", url, map[string]any{"items": items}))
		change["items"], change["revision"] = items, state.Revision
		for _, g := range state.Groups {
			if g.GroupID == change["groupId"] {
				of := groups[slices.IndexFunc(groups, func(o library.Group) bool { return o.ID == g.GroupID })]
				change["seen"] = library.BulkSeen{Name: of.Name, TagKind: of.TagKind, Revision: g.Revision}
			}
		}
		rec := l.do("POST", url+"/edit", change)
		if rec.Code != 200 {
			t.Fatal(name, rec.Code, rec.Body)
		}
		edit := decodeJSON[library.BulkResult](t, rec)
		op := l.trashed(book(l.books[0])...)
		rec = l.do("POST", url+"/undo", map[string]string{"undo": edit.Undo})
		if rec.Code != 200 {
			t.Fatal(name, rec.Code, rec.Body)
		}
		if r := decodeJSON[library.BulkResult](t, rec); r.Unchanged != 0 || r.Changed != edit.Changed+edit.Confirmed {
			t.Errorf("%s: %+v after %+v", name, r, edit)
		}
		l.sameRows(name+", in the trash", before)
		l.restore(map[string]any{"batch": op.Batch})
		l.sameRows(name+", put back", before)
	}
}
