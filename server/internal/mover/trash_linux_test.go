package mover

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// These delete and put back with the viewer of this commit and the real mover. Whatever
// happens on the way, a book is in one place, the viewer knows which, and nothing that a
// person added to it is lost.

// shelf is a viewer that has the trash, with books that carry all that people add.
type shelf struct {
	*station
	m     *running
	books []book
	rows  map[string][]string
}

// personal are the tables that no deletion may take a row from.
var personal = []string{"progress", "group_members", "library_groups", "book_settings", "segments", "work_meta", "work_links", "suggestions"}

func stock(p *place, env ...string) *shelf {
	p.Helper()
	p.setOwner(nil)
	v := &shelf{books: []book{p.comic("series/a.cbz"), p.comic("series/b.cbz"), p.comic("alone/c.cbz")}}
	v.m = p.start(env...)
	v.station = p.station("a", p.writable("w"))
	v.up().register()
	v.pressed()
	group := func(kind string, more map[string]any) string {
		p.Helper()
		var g struct{ ID string }
		more["kind"], more["name"] = kind, "手の"+kind
		ck(p, v.s.call("POST", "/groups", more, &g))
		return url.PathEscape(g.ID)
	}
	tag, list := group("tag", map[string]any{"tagKind": "content"}), group("collection", map[string]any{})
	for i, b := range v.books {
		ck(p, v.s.call("PUT", "/books/"+b.id+"/progress", map[string]any{"page": i%2 + 1, "completed": i == 2}, nil))
		ck(p, v.s.call("PUT", "/books/"+b.id+"/settings", map[string]any{"shift": true, "singlePages": []int{1}}, nil))
		ck(p, v.s.call("POST", "/books/"+b.id+"/segments", map[string]any{"title": "章", "startPage": 0, "endPage": 1}, nil))
		for _, g := range []string{tag, list} {
			ck(p, v.s.call("PUT", "/groups/"+g+"/books", map[string]any{"action": "add", "bookId": b.id, "segmentId": ""}, nil))
		}
	}
	v.down()
	v.rows = v.all()
	for _, name := range []string{"progress", "group_members", "book_settings", "segments", "books"} {
		if len(v.rows[name]) < len(v.books) {
			p.Fatal("nothing to lose in", name, v.rows[name])
		}
	}
	v.up()
	return v
}

// all is what the database has while the viewer is down.
func (v *station) all() map[string][]string {
	v.Helper()
	found := map[string][]string{}
	for _, name := range append([]string{"books", "pages", "series"}, personal...) {
		columns := "*"
		if name == "work_meta" { // without the stamps that say what is to be read or computed again
			columns = "work_id,kind,comicinfo,auto_title,auto_title_source,manual_title,manual_authors,manual_circles"
		}
		found[name] = v.s.rows("SELECT " + columns + " FROM " + name)
	}
	return found
}

// kept stops the viewer, compares what people added, and starts it again.
func (v *shelf) kept(when string, more ...string) {
	v.Helper()
	v.down()
	now := v.all()
	for _, name := range append(more, personal...) {
		if !slices.Equal(now[name], v.rows[name]) {
			v.Fatalf("%s: %s was %q, is %q\n%s", when, name, v.rows[name], now[name], v.s.log)
		}
	}
	v.up()
}

// whole: every book is where it was, and the viewer knows all about it again.
func (v *shelf) whole(when string) {
	v.Helper()
	v.kept(when, "books", "pages", "series")
	for _, b := range v.books {
		v.onlyAt(b, b.rel)
		if now := v.known(b.rel); now != b {
			v.Fatalf("%s: %+v became %+v", when, b, now)
		}
	}
	if l := v.list(); l.Total != 0 {
		v.Fatalf("%s: %+v", when, l)
	}
}

type trashPreview struct {
	Batch, Revision, Blocked string
	Books, Left              int
}

type trashOp struct {
	Batch       string
	Running     bool
	Total, Done int
	Failed      []struct{ Reason string }
	Stopped     string
}

type trashList struct {
	State, Blocked string
	CanRestore     bool
	Total          int
	Items          []struct{ Number, ID, Title, Batch, Reason string }
}

func (v *station) list() (l trashList) {
	v.Helper()
	ck(v, v.s.call("GET", "/admin/trash", nil, &l))
	return l
}

func (v *station) has(b book) bool {
	v.Helper()
	err := v.s.call("GET", "/books/"+b.id, nil, nil)
	if err != nil && !strings.Contains(err.Error(), ": 404 ") {
		v.Fatal(err)
	}
	return err == nil
}

func chosen(books []book) (items []map[string]string) {
	for _, b := range books {
		items = append(items, map[string]string{"kind": "book", "id": b.id})
	}
	return items
}

func (v *station) preview(books ...book) (p trashPreview) {
	v.Helper()
	ck(v, v.s.call("POST", "/admin/trash/preview", map[string]any{"items": chosen(books)}, &p))
	return p
}

func (v *station) confirm(p trashPreview, books ...book) (op trashOp, err error) {
	v.Helper()
	err = v.s.call("POST", "/admin/trash", map[string]any{"items": chosen(books), "batch": p.Batch, "revision": p.Revision}, &op)
	return v.ended(op, err), err
}

func (v *station) ended(op trashOp, err error) trashOp {
	v.Helper()
	for end := time.Now().Add(time.Minute); err == nil && op.Running; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			v.Fatalf("still at it: %+v", op)
		}
		var now trashOp
		ck(v, v.s.call("GET", "/admin/trash/operations/"+op.Batch, nil, &now))
		op = now
	}
	return op
}

// away deletes books, and back puts them back.
func (v *station) away(books ...book) string {
	v.Helper()
	op, err := v.confirm(v.preview(books...), books...)
	if err != nil || op.Done != len(books) || len(op.Failed) > 0 {
		v.Fatalf("%+v %v\n%s", op, err, v.s.log)
	}
	for _, b := range books {
		if at := v.where(b); len(at) != 1 || !strings.HasPrefix(at[0], trashFolder+"/") || v.has(b) {
			v.Fatalf("%q is at %q", b.rel, at)
		}
	}
	return op.Batch
}

func (v *station) restore(body map[string]any) (op trashOp, err error) {
	v.Helper()
	err = v.s.call("POST", "/admin/trash/restore", body, &op)
	return v.ended(op, err), err
}

func (v *station) back(books int, body map[string]any) {
	v.Helper()
	if op, err := v.restore(body); err != nil || op.Done != books || len(op.Failed) > 0 {
		v.Fatalf("%+v %v\n%s", op, err, v.s.log)
	}
}

func (v *station) emptied() {
	v.Helper()
	for _, i := range v.list().Items {
		v.back(1, map[string]any{"numbers": []string{i.Number}})
	}
}

// denied: a viewer that may not delete says so, and moves nothing if it is asked anyway.
func (v *station) denied(text string, books ...book) {
	v.Helper()
	before := v.tree()
	p := v.preview(books...)
	if !strings.Contains(p.Blocked, text) {
		v.Fatalf("%+v, want %q", p, text)
	}
	if op, err := v.confirm(p, books...); err == nil || !strings.Contains(err.Error(), `"blocked"`) {
		v.Fatalf("%+v %v", op, err)
	}
	v.same("asked anyway", before)
}

func (v *station) noRecords() {
	v.Helper()
	v.down()
	if r := v.s.rows("SELECT * FROM trash_items"); len(r) != 0 {
		v.Fatal(r)
	}
	v.up()
}

// C1: a copy beside the original.
func TestLinkC1Copy(t *testing.T) {
	t.Parallel()
	needLab(t)
	v := stock(newPlace(t, "ext4", 64))
	v.down()
	c := v.copied("c", v.places...)
	apart := v.copied("apart")
	v.up()
	for _, copied := range []*station{c, apart} { // one without places to write to, too
		copied.up()
		copied.denied("別の DB", v.books...)
		copied.noRecords()
		copied.down()
	}
	v.whole("a copy asked")
	v.away(v.books[0]) // the original still may
}

// C2: the tags are of one database, and the trash is of another.
func TestLinkC2Split(t *testing.T) {
	t.Parallel()
	needLab(t)
	v := stock(newPlace(t, "ext4", 64))
	v.down()
	b := v.copied("b", v.places...)
	v.m.stop()
	b.up()
	b.pressed()
	v.m = v.start()
	v.up()
	b.is("other", "own")
	v.is("own", "other")
	b.denied("ゴミ箱は、別の DB", v.books[0])
	v.denied("置き場を、別の DB", v.books[0])
	b.noRecords()
	v.noRecords()
	b.down()
	v.kept("neither may")
}

// C3: the file of the database is replaced under a viewer that runs.
func TestLinkC3Replaced(t *testing.T) {
	needLab(t)
	for _, places := range []bool{true, false} {
		t.Run(fmt.Sprint("places ", places), func(t *testing.T) {
			t.Parallel()
			v := stock(newPlace(t, "ext4", 64))
			if !places {
				v.down()
				v.places = nil
				v.up()
			}
			p := v.preview(v.books[0])
			if p.Blocked != "" {
				t.Fatal(p)
			}
			v.down()
			c := v.copied("c")
			v.up()
			ck(t, os.Rename(filepath.Join(c.state, "library.db"), filepath.Join(v.state, "library.db")))
			before := v.tree()
			if op, err := v.confirm(p, v.books[0]); err == nil || !strings.Contains(err.Error(), "入れ替わりました") {
				t.Fatalf("%+v %v", op, err)
			}
			v.denied("入れ替わりました", v.books[0])
			v.same("another database", before)
		})
	}
}

// C4: a mover that knows no owner.
func TestLinkC4MoverBefore(t *testing.T) {
	t.Parallel()
	needLab(t)
	v := stock(newPlace(t, "ext4", 64))
	v.m.stop()
	old := v.program([]string{"mover"}, nil)
	if old.Path = os.Getenv("MMV_LAB_MOVER_BEFORE"); old.Path == "" {
		t.Fatal("MMV_LAB_MOVER_BEFORE must name the program of the version before")
	}
	m := v.follow(old, nil)
	m.wait(true)
	v.denied("版が合いません", v.books...)
	if l := v.list(); l.CanRestore {
		t.Fatalf("%+v", l)
	}
	v.noRecords()
	m.stop()
	v.m = v.start()
	v.whole("a mover of another version")
	v.away(v.books[0])
}

// C5 and C6: a copy sees all that is in the trash, makes no records, and may put it
// back. The original then has the book again with all that belongs to it.
func TestLinkC5C6Records(t *testing.T) {
	t.Parallel()
	needLab(t)
	v := stock(newPlace(t, "ext4", 64))
	v.down()
	c := v.copied("c", v.places...)
	v.up()
	v.away(v.books[:2]...)
	unknown := func() int {
		t.Helper()
		var o struct{ UnknownBooks *int }
		ck(t, c.s.call("GET", "/admin/library-owner", nil, &o))
		if o.UnknownBooks == nil {
			t.Fatal("not shown")
		}
		return *o.UnknownBooks
	}
	c.up()
	for range 2 {
		if n := unknown(); n != 2 {
			t.Fatal(n)
		}
		c.noRecords() // restarts it
	}
	l := c.list()
	if l.State != "other" || !l.CanRestore || l.Total != 2 || l.Items[0].Title == "" {
		t.Fatalf("%+v", l)
	}
	for _, i := range l.Items {
		c.back(1, map[string]any{"numbers": []string{i.Number}})
	}
	for _, b := range v.books {
		if !c.has(b) {
			t.Fatal("the copy does not know", b.rel)
		}
	}
	if n := unknown(); n != 0 {
		t.Fatal(n)
	}
	c.down()
	v.down()
	v.up()
	v.whole("put back by a copy")
}

// C7: to the version before and back, after return-all and without it.
func TestLinkC7VersionBefore(t *testing.T) {
	needLab(t)
	t.Run("return-all", func(t *testing.T) {
		t.Parallel()
		v := stock(newPlace(t, "ext4", 64))
		v.away(v.books...)
		v.down()
		v.m.stop()
		if code, out := v.command("return-all"); code != 0 || !strings.Contains(out, "戻した本: 3 冊、残った本: 0 冊") {
			t.Fatal(code, out)
		}
		v.before()
		now := v.all()
		for _, name := range append([]string{"books"}, personal...) {
			if !slices.Equal(now[name], v.rows[name]) {
				t.Fatalf("the version before: %s was %q, is %q", name, v.rows[name], now[name])
			}
		}
		v.m = v.start()
		v.up()
		v.whole("up again")
	})
	t.Run("return-all and up at once", func(t *testing.T) {
		t.Parallel()
		v := stock(newPlace(t, "ext4", 64))
		v.away(v.books...)
		v.down()
		v.m.stop()
		if code, out := v.command("return-all"); code != 0 {
			t.Fatal(code, out)
		}
		v.m = v.start()
		v.up()
		v.whole("up again")
	})
	t.Run("books left in the trash", func(t *testing.T) {
		t.Parallel()
		v := stock(newPlace(t, "ext4", 64))
		v.away(v.books[0], v.books[2])
		v.down()
		v.before()
		now := v.all()
		for _, name := range personal {
			if !slices.Equal(now[name], v.rows[name]) {
				t.Fatalf("the version before: %s was %q, is %q", name, v.rows[name], now[name])
			}
		}
		if len(now["books"]) != 1 {
			t.Fatal(now["books"])
		}
		v.up()
		if l := v.list(); l.Total != 2 || l.Items[0].Reason != "" {
			t.Fatalf("%+v", l)
		}
		v.emptied()
		v.whole("put back later")
	})
}

// C8: the request of a deletion that arrives again after the books were put back moves
// none of them, also after both sides started anew, and with a database from before it.
func TestLinkC8SentAgain(t *testing.T) {
	t.Parallel()
	needLab(t)
	v := stock(newPlace(t, "ext4", 64))
	books := v.books[:2]
	v.down()
	early := v.copied("early", v.places...)
	v.up()
	p := v.preview(books...)
	if op, err := v.confirm(p, books...); err != nil || op.Done != 2 {
		t.Fatalf("%+v %v", op, err)
	}
	v.back(2, map[string]any{"batch": p.Batch})
	again := func(when string) {
		t.Helper()
		before := v.tree() // a mover that starts writes its own state anew
		if op, err := v.confirm(p, books...); err == nil || !strings.Contains(err.Error(), `"used"`) {
			t.Fatalf("%s: %+v %v", when, op, err)
		}
		v.same(when, before)
		v.whole(when)
	}
	v.down()
	v.m.stop()
	v.m = v.start()
	v.up()
	again("after a start")
	v.down()
	for _, file := range []string{"library.db", "library.db-wal", "library.db-shm"} {
		raw, err := os.ReadFile(filepath.Join(early.state, file))
		if os.IsNotExist(err) {
			err = os.Truncate(filepath.Join(v.state, file), 0)
			if os.IsNotExist(err) {
				continue
			}
			ck(t, err)
			continue
		}
		ck(t, err)
		ck(t, os.WriteFile(filepath.Join(v.state, file), raw, 0o600)) // the same file, so it still owns the trash
	}
	v.up()
	again("with the database from before")
	v.away(books...) // chosen anew
	v.emptied()
	v.whole("chosen anew")
}

// L14: deleting and putting back takes nothing, also with scans and restarts between.
func TestL14Rows(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		v := stock(newPlace(t, fs, 320))
		batch := v.away(v.books...)
		v.s.scan()
		v.kept("in the trash")
		v.s.scan()
		if l := v.list(); l.Total != 3 || l.Items[0].Batch != batch {
			t.Fatalf("%+v", l)
		}
		v.back(3, map[string]any{"batch": batch})
		v.whole("put back")
	})
}

// L14: the file is another one than the one that was confirmed.
func TestL14Changed(t *testing.T) {
	t.Parallel()
	needLab(t)
	v := stock(newPlace(t, "ext4", 64))
	b := v.books[0]
	p := v.preview(b)
	full := filepath.Join(v.lib, b.rel)
	at := time.Unix(1600000000, 1)
	ck(t, os.Chtimes(full, at, at))
	before := v.tree()
	for range 2 {
		op, err := v.confirm(p, b)
		if err != nil || op.Done != 0 || len(op.Failed) != 1 || !strings.Contains(op.Failed[0].Reason, "ファイルが変わっています") {
			t.Fatalf("%+v %v", op, err)
		}
		p = v.preview(b)
	}
	v.same("not what was confirmed", before)
	v.noRecords()
}

// L14: what a person has to look at stays as it is, and so do the records.
func TestL14ByHand(t *testing.T) {
	needLab(t)
	t.Run("the name is taken", func(t *testing.T) {
		t.Parallel()
		v := stock(newPlace(t, "ext4", 64))
		b := v.books[0]
		v.away(b)
		other := v.comic(b.rel)
		v.s.scan()
		n := v.list().Items[0].Number
		if op, err := v.restore(map[string]any{"numbers": []string{n}}); err != nil || op.Done != 0 || !strings.Contains(op.Failed[0].Reason, "別の本があります") {
			t.Fatalf("%+v %v", op, err)
		}
		v.onlyAt(other, b.rel)
		v.onlyAt(b, inTrash(number(n)))
		v.kept("the name is taken")
		if !v.has(b) || v.list().Total != 1 {
			t.Fatal("the other book is not shown")
		}
		ck(t, os.Remove(filepath.Join(v.lib, b.rel)))
		v.emptied()
		v.whole("the name is free again")
	})
	t.Run("taken out of the trash", func(t *testing.T) {
		t.Parallel()
		v := stock(newPlace(t, "ext4", 64))
		b := v.books[0]
		v.away(b)
		n := number(v.list().Items[0].Number)
		apart := filepath.Join(v.dir, "apart")
		sh(t, "mv", filepath.Join(v.lib, inTrash(n)), apart)
		if op, err := v.restore(map[string]any{"numbers": []string{string(n)}}); err != nil || op.Done != 0 || !strings.Contains(op.Failed[0].Reason, "要確認") {
			t.Fatalf("%+v %v", op, err)
		}
		v.kept("taken out")
		if l := v.list(); l.Total != 1 || !strings.Contains(l.Items[0].Reason, "要確認") {
			t.Fatalf("%+v", l)
		}
	})
	t.Run("a folder that the viewer may not enter", func(t *testing.T) {
		t.Parallel()
		v := stock(newPlace(t, "ext4", 64))
		b := v.books[2]
		v.away(b)
		folder := filepath.Dir(filepath.Join(v.lib, b.rel))
		ck(t, os.Chmod(folder, 0o700))
		if op, err := v.restore(map[string]any{"numbers": []string{v.list().Items[0].Number}}); err != nil || op.Done != 0 || !strings.Contains(op.Failed[0].Reason, "要確認") {
			t.Fatalf("%+v %v", op, err)
		}
		v.onlyAt(b, b.rel)
		v.kept("not to be read")
		if l := v.list(); l.Total != 1 || !strings.Contains(l.Items[0].Reason, "要確認") {
			t.Fatalf("%+v", l)
		}
		ck(t, os.Chmod(folder, 0o755))
		v.down()
		v.up()
		v.whole("readable again")
	})
}

// L14: the mover is not asked for a book that the viewer cannot look at, though it could
// move it.
func TestL14NotLookedAt(t *testing.T) {
	t.Parallel()
	needLab(t)
	v := stock(newPlace(t, "ext4", 64))
	b := v.books[2]
	p := v.preview(b)
	folder := filepath.Dir(filepath.Join(v.lib, b.rel))
	ck(t, os.Chmod(folder, 0o700))
	before := v.tree()
	if op, err := v.confirm(p, b); err != nil || op.Done != 0 || len(op.Failed) != 1 || !strings.Contains(op.Failed[0].Reason, "権限") {
		t.Fatalf("%+v %v", op, err)
	}
	v.same("not looked at", before)
	v.whole("not looked at")
	ck(t, os.Chmod(folder, 0o755))
	v.away(b)
	v.emptied()
	v.whole("readable again")
}

// L14: either side is killed at every step. After the next start the screen tells where
// the book is, and the other way still works.
func TestL14Kill(t *testing.T) {
	needLab(t)
	for _, restoring := range []bool{false, true} {
		for _, at := range []string{"checked", "recorded", "moved", "moved for good"} {
			for _, who := range []string{"viewer", "mover", "both"} {
				t.Run(fmt.Sprint(map[bool]string{false: "trash ", true: "restore "}[restoring], at, " ", who), func(t *testing.T) {
					t.Parallel()
					v := stock(newPlace(t, "ext4", 64))
					b := v.books[0]
					path, body := "/admin/trash", map[string]any{}
					if restoring {
						body["batch"] = v.away(b)
						path += "/restore"
					} else {
						p := v.preview(b)
						body["items"], body["batch"], body["revision"] = chosen([]book{b}), p.Batch, p.Revision
					}
					reached, release := make(chan struct{}), make(chan struct{})
					free := sync.OnceFunc(func() { close(release) })
					t.Cleanup(free)
					var once sync.Once
					v.m.at(func(step string) bool {
						on := true
						if step == at {
							once.Do(func() { close(reached); <-release; on = who == "viewer" })
						}
						return on
					})
					s, answered := v.s, make(chan struct{})
					go func() { defer close(answered); _ = s.call("POST", path, body, nil) }()
					select {
					case <-reached:
					case <-time.After(20 * time.Second):
						t.Fatal("the mover was not asked:", s.log)
					}
					if who != "mover" {
						ck(t, s.c.Process.Kill())
						<-s.over
					}
					free()
					if who != "viewer" {
						v.m.dead()
						v.m = v.start()
					}
					<-answered
					if who == "mover" {
						v.down()
					}
					v.up()
					where := v.where(b)
					switch l := v.list(); {
					case len(where) != 1:
						t.Fatal("not in one place:", where)
					case where[0] == b.rel:
						if !v.has(b) || l.Total != 0 {
							t.Fatalf("it is there, and shown as %+v\n%s\n%s", l, v.s.log, v.m.log)
						}
						v.away(b)
					default:
						if v.has(b) || l.Total != 1 || l.Items[0].Reason != "" {
							t.Fatalf("it is in the trash, and shown as %+v\n%s\n%s", l, v.s.log, v.m.log)
						}
					}
					v.kept("after the crash")
					v.emptied()
					v.whole("put back after the crash")
				})
			}
		}
	}
}

// The mover comes back while the viewer goes on: nobody has to restart or press.
func TestL14MoverBack(t *testing.T) {
	t.Parallel()
	needLab(t)
	v := stock(newPlace(t, "ext4", 64))
	b := v.books[0]
	p := v.preview(b)
	v.m.at(func(step string) bool { return step != "moved" })
	op, err := v.confirm(p, b)
	if err != nil || op.Done != 0 || op.Stopped == "" {
		t.Fatalf("%+v %v", op, err)
	}
	v.m.dead()
	if l := v.list(); l.CanRestore || l.State != "stopped" {
		t.Fatalf("%+v", l)
	}
	v.m = v.start()
	for end := time.Now().Add(150 * time.Second); v.has(b) || v.list().Total != 1; time.Sleep(time.Second) {
		if time.Now().After(end) {
			t.Fatalf("%+v\n%s", v.list(), v.s.log)
		}
	}
	v.emptied()
	v.whole("the mover came back")
}

// broken tries everything while the disk is not what it was. Nothing may be forgotten.
func (v *shelf) broken(when string, missing book, there ...book) {
	v.Helper()
	for range 2 {
		v.s.scan()
		if op, err := v.confirm(v.preview(there[0]), there[0]); err == nil && op.Done != 0 {
			v.Fatalf("%s: %+v", when, op)
		}
		v.down()
		now := v.all()
		for _, name := range personal {
			if !slices.Equal(now[name], v.rows[name]) {
				v.Fatalf("%s: %s was %q, is %q", when, name, v.rows[name], now[name])
			}
		}
		for _, b := range there {
			if !slices.ContainsFunc(now["books"], func(r string) bool { return strings.Contains(r, b.id) }) {
				v.Fatalf("%s: %q is forgotten: %q\n%s", when, b.rel, now["books"], v.s.log)
			}
		}
		if r := v.s.rows("SELECT book_id FROM trash_items"); len(r) != 1 || !strings.Contains(r[0], missing.id) {
			v.Fatalf("%s: the record is %q", when, r)
		}
		v.up()
	}
	if op, err := v.restore(map[string]any{"numbers": []string{v.list().Items[0].Number}}); err == nil && op.Done != 0 && v.has(missing) {
		v.Fatalf("%s: %+v", when, op)
	}
}

// mended: the right disk is there again.
func (v *shelf) mended(when string) {
	v.Helper()
	v.down()
	v.up()
	for _, b := range v.books {
		if at := v.where(b); len(at) != 1 {
			v.Fatalf("%s: %q is at %q", when, b.rel, at)
		}
	}
	// The mover looks at its disk again from time to time.
	for end := time.Now().Add(90 * time.Second); !v.list().CanRestore; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			v.Fatalf("%s: %+v\n%s", when, v.list(), v.m.log)
		}
	}
	v.emptied()
	v.whole(when)
}

// L15: the disk goes away or another one comes while the viewer and the mover run.
func TestL15Disk(t *testing.T) {
	needLab(t)
	const marker = "ffeeddccbbaa99887766554433221100"
	// The first is deleted before, and the others are there.
	begin := func(t *testing.T, p *place) *shelf {
		t.Helper()
		v := stock(p)
		v.away(v.books[0])
		return v
	}
	covered := func(v *shelf, by string) {
		v.Helper()
		sh(v, "mount", "--bind", by, v.lib)
	}
	uncover := func(v *shelf) { v.Helper(); sh(v, "umount", "-l", v.lib) }
	t.Run("an empty folder", func(t *testing.T) {
		t.Parallel()
		v := begin(t, newPlace(t, "ext4", 64))
		empty := filepath.Join(v.dir, "empty")
		ck(t, os.Mkdir(empty, 0o755))
		covered(v, empty) // the mover still has the disk
		v.broken("empty", v.books[0], v.books[1:]...)
		v.m.stop()
		if code, out := v.command(""); code != 1 { // and does not start any more
			t.Fatal(code, out)
		}
		if op, err := v.confirm(v.preview(v.books[1]), v.books[1]); err == nil {
			t.Fatalf("%+v", op)
		}
		uncover(v)
		v.m = v.start()
		v.mended("the disk is back")
	})
	t.Run("a disk without a trash", func(t *testing.T) {
		t.Parallel()
		v := begin(t, newPlace(t, "ext4", 64))
		q := newPlace(t, "ext4", 64)
		q.comic("series/other.cbz")
		q.comic("series/b.cbz") // a name that the first disk has too
		ck(t, os.RemoveAll(filepath.Join(q.lib, trashFolder)))
		before := q.tree()
		covered(v, q.lib)
		v.broken("another disk", v.books[0], v.books[1:]...)
		q.same("another disk", before)
		uncover(v)
		v.mended("the disk is back")
		v.m.stop()
	})
	t.Run("a disk with a trash of its own", func(t *testing.T) {
		t.Parallel()
		v := begin(t, newPlace(t, "ext4", 64))
		q := bare(t, "ext4", 64)
		q.lib = filepath.Join(q.disk, "books")
		ck(t, os.Mkdir(q.lib, 0o755))
		ck(t, os.Chown(q.lib, moverUID, moverUID))
		if code, out := q.command("init", "MMV_TEST_INIT="+marker); code != 0 {
			t.Fatal(code, out)
		}
		q.comic("series/b.cbz")
		// It even belongs to this database, and the mover is set up for it.
		q.put(ownerFile, v.owned())
		before := q.tree()
		v.m.stop()
		covered(v, q.lib)
		v.m = v.launch(nil, "MMV_MOVER_MARKER="+marker)
		v.m.wait(true)
		v.broken("another trash", v.books[0], v.books[1:]...)
		v.m.stop()
		after := q.tree()
		for name, was := range before {
			if strings.HasSuffix(name, ".cbz") && after[name] != was {
				t.Fatalf("%s was %s, is %s", name, was, after[name])
			}
		}
		uncover(v)
		v.m = v.start()
		v.mended("the disk is back")
	})
	t.Run("a disk that fails", func(t *testing.T) {
		t.Parallel()
		f := newFlakey(t, "ext4")
		v := begin(t, f.place)
		sh(t, "sync", "-f", f.disk)
		dead := fmt.Sprintf("0 %s error", f.size)
		sh(t, "dmsetup", "suspend", "--nolockfs", f.name)
		sh(t, "dmsetup", "load", f.name, "--table", dead)
		sh(t, "dmsetup", "resume", f.name)
		ck(t, os.WriteFile("/proc/sys/vm/drop_caches", []byte("3"), 0o600))
		v.broken("no answer from the disk", v.books[0], v.books[1:]...)
		v.m.kill()
		f.unmount()
		f.load(works)
		f.mount("/dev/mapper/" + f.name)
		v.m = v.start()
		v.mended("the disk answers again")
	})
	t.Run("full", func(t *testing.T) {
		t.Parallel()
		v := begin(t, newPlace(t, "ext4", 64))
		empty := v.fill()
		v.refusedHere("空き容量", v.books[0], v.books[1])
		empty()
		v.mended("room again")
	})
	t.Run("read-only", func(t *testing.T) {
		t.Parallel()
		v := begin(t, newPlace(t, "ext4", 64))
		sh(t, "mount", "-o", "remount,ro,bind", v.lib)
		v.refusedHere("書き込めません", v.books[0], v.books[1])
		sh(t, "mount", "-o", "remount,rw,bind", v.lib)
		v.mended("writable again")
	})
}

// owned is the file of the owner as it is on the disk.
func (v *shelf) owned() []byte {
	v.Helper()
	raw, err := os.ReadFile(v.ownerPath())
	ck(v, err)
	return raw
}

// refusedHere: neither way works, for a reason that the screen tells.
func (v *shelf) refusedHere(why string, in, out book) {
	v.Helper()
	n := v.list().Items[0].Number
	for range 2 {
		if op, err := v.confirm(v.preview(out), out); err != nil || op.Done != 0 || !strings.Contains(op.Stopped, why) {
			v.Fatalf("%+v %v", op, err)
		}
		if op, err := v.restore(map[string]any{"numbers": []string{n}}); err != nil || op.Done != 0 || !strings.Contains(op.Failed[0].Reason, why) {
			v.Fatalf("%+v %v", op, err)
		}
		v.onlyAt(out, out.rel)
		v.onlyAt(in, inTrash(number(n)))
		v.kept(why)
		if !v.has(out) || v.has(in) || v.list().Total != 1 {
			v.Fatal("not shown as it is")
		}
	}
}

// komga is another reader of the same library, in its own container.
type komga struct {
	*place
	base, id string
}

func (p *place) komga() *komga {
	p.Helper()
	name := os.Getenv("MMV_LAB_KOMGA")
	if name == "" {
		p.Fatal("MMV_LAB_KOMGA must name the image")
	}
	dir := filepath.Join(p.dir, "komga")
	ck(p, os.Mkdir(dir, 0o700))
	ck(p, os.Chown(dir, moverUID, moverUID))
	// As the user of the mover, who may read the trash too: only the name keeps it out.
	id := sh(p, "docker", "run", "-d", "--user", pair(moverUID), "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--memory", "1g",
		"-e", "JAVA_TOOL_OPTIONS=-Xmx512m", "-p", "127.0.0.1::25600",
		"--mount", "type=bind,source="+p.lib+",target=/books,readonly", "--mount", "type=bind,source="+dir+",target=/config", name)
	p.Cleanup(func() {
		if p.Failed() {
			out, _ := exec.Command("docker", "logs", "--tail", "60", id).CombinedOutput()
			p.Log(string(out))
		}
		_ = exec.Command("docker", "rm", "-f", id).Run()
	})
	k := &komga{place: p, base: "http://" + strings.Fields(sh(p, "docker", "port", id, "25600"))[0]}
	k.until("Komga did not start", 3*time.Minute, func() bool { return k.call("GET", "/api/v1/claim", nil, nil) == nil })
	ck(p, k.call("POST", "/api/v1/claim", nil, nil))
	settings := map[string]any{"name": "dummies", "root": "/books", "scanInterval": "DISABLED", "seriesCover": "FIRST", "scanDirectoryExclusions": []string{}, "scanCbx": true, "hashFiles": true}
	for _, off := range []string{"analyzeDimensions", "convertToCbz", "emptyTrashAfterScan", "hashKoreader", "hashPages", "importBarcodeIsbn", "importComicInfoBook",
		"importComicInfoCollection", "importComicInfoReadList", "importComicInfoSeries", "importComicInfoSeriesAppendVolume", "importEpubBook", "importEpubSeries",
		"importLocalArtwork", "importMylarSeries", "repairExtensions", "scanEpub", "scanForceModifiedTime", "scanOnStartup", "scanPdf"} {
		settings[off] = false
	}
	var made struct{ ID string }
	ck(p, k.call("POST", "/api/v1/libraries", settings, &made))
	k.id = made.ID
	return k
}

func (k *komga) call(method, path string, body, to any) error {
	raw := ""
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		raw = string(b)
	}
	req, err := http.NewRequest(method, k.base+path, strings.NewReader(raw))
	if err != nil {
		return err
	}
	const user, word = "lab@example.com", "lab-0123456789"
	if strings.HasSuffix(path, "/claim") {
		req.Header.Set("X-Komga-Email", user)
		req.Header.Set("X-Komga-Password", word)
	} else {
		req.SetBasicAuth(user, word)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %d %s", method, path, res.StatusCode, b)
	}
	if to != nil {
		return json.Unmarshal(b, to)
	}
	return nil
}

func (k *komga) until(what string, limit time.Duration, done func() bool) {
	k.Helper()
	for end := time.Now().Add(limit); !done(); time.Sleep(500 * time.Millisecond) {
		if time.Now().After(end) {
			k.Fatal(what)
		}
	}
}

type komgaBook struct {
	ID, URL, FileHash string
	Deleted           bool
	Media             struct{ Status string }
	ReadProgress      *struct{ Page int }
}

// scan makes Komga look again. A new book tells when it is through: it is listed only
// after a scan that began later than the change before it.
func (k *komga) scan(control string) map[string]komgaBook {
	k.Helper()
	k.comic(control)
	var all map[string]komgaBook
	var asked time.Time
	k.until("Komga did not find "+control, 2*time.Minute, func() bool {
		// It drops the request if it is already scanning, such as after the library was added.
		if time.Since(asked) > 5*time.Second && (all == nil || all[control].ID == "") {
			ck(k, k.call("POST", "/api/v1/libraries/"+k.id+"/scan", nil, nil))
			asked = time.Now()
		}
		var list struct{ Content []komgaBook }
		ck(k, k.call("GET", "/api/v1/books?unpaged=true", nil, &list))
		all = map[string]komgaBook{}
		for _, b := range list.Content {
			rel := strings.TrimPrefix(b.URL, "/books/")
			if strings.Contains(rel, trashFolder) {
				k.Fatal("Komga reads the trash:", b.URL)
			}
			if old, ok := all[rel]; ok && b.Deleted && !old.Deleted {
				continue // it keeps the old one beside the new one
			}
			all[rel] = b
		}
		for _, b := range all {
			if !b.Deleted && (b.Media.Status != "READY" || b.FileHash == "") {
				return false
			}
		}
		b, ok := all[control]
		return ok && !b.Deleted
	})
	return all
}

// Komga loses a deleted book with its next scan, gets it back, and never looks into the trash.
func TestLinkK1Komga(t *testing.T) {
	t.Parallel()
	needLab(t)
	v := stock(newPlace(t, "ext4", 64))
	b := v.books[0]
	k := v.komga()
	all := k.scan("control/1.cbz")
	for _, b := range v.books {
		if o, ok := all[b.rel]; !ok || o.Deleted {
			t.Fatalf("Komga does not have %s: %+v", b.rel, all)
		}
	}
	ck(t, k.call("PATCH", "/api/v1/books/"+all[b.rel].ID+"/read-progress", map[string]any{"page": 2}, nil))

	batch := v.away(b)
	// What a scan would take for a book, if it went in there.
	probe := filepath.Join(v.lib, trashFolder, "probe.cbz")
	raw, err := os.ReadFile(filepath.Join(v.lib, v.books[1].rel))
	ck(t, err)
	ck(t, os.WriteFile(probe, raw, 0o600))
	ck(t, os.Chown(probe, moverUID, moverUID))
	all = k.scan("control/2.cbz")
	if o, ok := all[b.rel]; ok && !o.Deleted {
		t.Fatalf("Komga still has it: %+v", o)
	}
	if o := all[v.books[1].rel]; o.Deleted || o.ID == "" {
		t.Fatalf("Komga lost its neighbour: %+v", o)
	}
	ck(t, os.Remove(probe))

	v.back(1, map[string]any{"batch": batch})
	all = k.scan("control/3.cbz")
	o, ok := all[b.rel]
	if !ok || o.Deleted {
		t.Fatalf("Komga does not have it back: %+v", all)
	}
	// Whether it knows how far it was read is up to Komga. The log tells.
	if o.ReadProgress == nil {
		t.Log("KOMGA: the progress is gone")
	} else {
		t.Log("KOMGA: the progress is at page", o.ReadProgress.Page)
	}
	v.kept("beside Komga")
}
