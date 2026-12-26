package library

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/owner"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// ownerLab has an original database, one place for page edits and one for
// imports, and can make a copy of the database.
type ownerLab struct {
	*editLab
	imports string
}

func newOwnerLab(t *testing.T, books ...string) *ownerLab {
	t.Helper()
	l := &ownerLab{editLab: newEditLab(t, books...), imports: t.TempDir()}
	l.s.Extra = append(l.s.Extra, config.Mount{ID: "extra", Name: "Imports", Path: l.imports, Writable: true})
	l.ck(l.s.ConfigureMounts())
	l.ck(l.s.Register(t.Context(), "extra", true))
	l.ck(l.s.CheckOwner(t.Context()))
	return l
}

// copied is a server on a copy of the database that has just been opened.
func (l *ownerLab) copied() *ownerLab {
	l.Helper()
	path := filepath.Join(l.TempDir(), "copy.db")
	_, err := l.s.DB.Exec("VACUUM INTO ?", path)
	l.ck(err)
	db, err := Open(path)
	l.ck(err)
	l.Cleanup(func() { _ = db.Close() })
	other := *l.editLab
	other.s = &Store{DB: db, Root: l.s.Root, Extra: l.s.Extra, PageTrash: l.trash}
	l.ck(other.s.ConfigureMounts())
	return &ownerLab{&other, l.imports}
}

// files are the names and bytes in the places and the trash.
func (l *ownerLab) files() map[string]string {
	l.Helper()
	found := map[string]string{}
	for _, dir := range []string{l.root, l.imports, l.trash} {
		l.ck(filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
			if err == nil && !e.IsDir() {
				found[path] = l.read(path)
			}
			return err
		}))
	}
	return found
}

func takeOver(s *Store, token string) error {
	_, err := s.TakeOver(context.Background(), token, nil)
	return err
}

func (l *ownerLab) tagOf(place string) owner.Tag {
	l.Helper()
	dir, err := os.OpenRoot(place)
	l.ck(err)
	defer func() { _ = dir.Close() }()
	tag, _, err := owner.Read(dir)
	l.ck(err)
	return tag
}

func (l *ownerLab) noTag(place string) {
	l.Helper()
	if _, err := os.Lstat(filepath.Join(place, owner.Name)); !errors.Is(err, os.ErrNotExist) {
		l.Fatalf("a tag was made: %v", err)
	}
}

func (l *ownerLab) report() OwnerReport {
	l.Helper()
	r, err := l.s.OwnerReport(l.Context())
	l.ck(err)
	return r
}

func (l *ownerLab) states() (list []string) {
	l.Helper()
	for _, p := range l.report().Places {
		list = append(list, string(p.State))
	}
	return list
}

func (l *ownerLab) is(want ...PlaceState) {
	l.Helper()
	for i, got := range l.states() {
		if got != string(want[i]) {
			l.Fatalf("places are %v, want %v", l.states(), want)
		}
	}
}

// staged puts a whole archive in the import place, as an upload does.
func (l *ownerLab) staged(part string) {
	l.Helper()
	testcbz.WriteEntries(l, filepath.Join(l.imports, part), []testcbz.Entry{{Name: "p.png", Data: testcbz.Image(l, "p.png", 5, 5)}})
}

func (l *ownerLab) publish(part, target string) error {
	l.Helper()
	dir, err := os.OpenRoot(l.imports)
	l.ck(err)
	defer func() { _ = dir.Close() }()
	file, err := dir.OpenFile(part, os.O_RDWR, 0)
	l.ck(err)
	defer file.Close()
	st, err := file.Stat()
	l.ck(err)
	return l.s.Publish(l.Context(), dir, "extra", part, target, file, st.Size())
}

// interrupted leaves a published link that was never catalogued.
func (l *ownerLab) interrupted() {
	l.Helper()
	const part, target = ".mmv-x.part", "interrupted.cbz"
	l.staged(part)
	dir, err := os.OpenRoot(l.imports)
	l.ck(err)
	defer func() { _ = dir.Close() }()
	file, err := dir.Open(part)
	l.ck(err)
	defer file.Close()
	l.ck(l.s.recordPublication(l.Context(), dir, "extra", part, target, file))
	l.ck(dir.Link(part, target))
}

func (l *ownerLab) extra() config.Mount {
	m, _ := l.s.Mount("extra")
	return m
}

// swapping leaves an edit that stopped after the original was set aside.
func (l *ownerLab) swapping(name string) {
	l.Helper()
	id := l.fileID(name)
	l.ck(l.dir.Rename(name, "w.old"))
	l.record(name, "w.old", id, "none", false)
}

// emptying leaves backups that the user chose to delete.
func (l *ownerLab) emptying(name string) {
	l.Helper()
	l.ck(l.edit(name, "delete"))
	_, err := l.s.DB.Exec(`INSERT INTO page_discard(token,book,digest,directory_id)
 SELECT t.token,t.book,t.before_hash,b.directory_id FROM page_trash t JOIN page_backup b USING(token)`)
	l.ck(err)
}

type entry struct {
	name    string
	prepare func(*ownerLab)
	run     func(*ownerLab) error
}

// entries are all ways to change a book or the trash. fileChanges says which
// functions each goes through.
var entries = []entry{
	{"edit", nil, func(l *ownerLab) error { return l.edit("a.cbz", "delete") }},
	{"restore", func(l *ownerLab) { l.ck(l.edit("a.cbz", "delete")) }, func(l *ownerLab) error { return l.edit("a.cbz", "restore") }},
	{"empty", func(l *ownerLab) { l.ck(l.edit("a.cbz", "delete")) }, func(l *ownerLab) error { return l.edit("a.cbz", "empty") }},
	{"recover-edit", func(l *ownerLab) { l.swapping("a.cbz") }, func(l *ownerLab) error { return l.s.RecoverPageSwaps(l.Context()) }},
	{"recover-trash", func(l *ownerLab) { l.emptying("a.cbz") }, func(l *ownerLab) error { return l.s.RecoverPageSwaps(l.Context()) }},
	{"recover-restore", func(l *ownerLab) { l.restoring("a.cbz"); l.ck(l.dir.Remove("old.tmp")) }, func(l *ownerLab) error { return l.s.RecoverPageSwaps(l.Context()) }},
	{"recover-import", (*ownerLab).interrupted, func(l *ownerLab) error { return l.s.RecoverPublication(l.Context(), l.extra()) }},
	{"import", func(l *ownerLab) { l.staged(".mmv-y.part") }, func(l *ownerLab) error { return l.publish(".mmv-y.part", "new.cbz") }},
}

// A copy has every record the original has, and must follow none of them.
func TestCopyChangesNothing(t *testing.T) {
	t.Parallel()
	for _, e := range entries {
		t.Run(e.name, func(t *testing.T) {
			l := newOwnerLab(t, "a.cbz")
			if e.prepare != nil {
				e.prepare(l)
			}
			before := l.files()
			c := l.copied()
			l.ck(c.s.CheckOwner(t.Context()))
			var issue EditIssue
			var blocked BlockedEdits
			err := e.run(c)
			if errors.As(err, &blocked) {
				issue = blocked[l.id("a.cbz")]
			} else {
				errors.As(err, &issue)
			}
			if issue != issueOwner {
				t.Errorf("the copy was not told why: %v", err)
			}
			if got := l.files(); !maps.Equal(got, before) {
				t.Fatalf("the copy changed files: %v", changedFiles(before, got))
			}
			// The original does, or this shows nothing.
			l.ck(e.run(l))
			if maps.Equal(l.files(), before) {
				t.Fatal("nothing to change")
			}
		})
	}
}

func changedFiles(a, b map[string]string) (names []string) {
	for name := range maps.All(b) {
		if a[name] != b[name] {
			names = append(names, filepath.Base(name))
		}
	}
	for name := range maps.All(a) {
		if _, ok := b[name]; !ok {
			names = append(names, "-"+filepath.Base(name))
		}
	}
	return names
}

// onTag runs once this server has made a tag, that is after the first comparison
// of an edit has passed and before its files move.
type onTag struct {
	slog.Handler
	run func()
}

func (h *onTag) Handle(_ context.Context, r slog.Record) error {
	if strings.Contains(r.Message, "made one for this database") && h.run != nil {
		run := h.run
		h.run = nil
		run()
	}
	return nil
}

func (h *onTag) Enabled(context.Context, slog.Level) bool { return true }

// The place may change hands while an edit is being prepared.
func TestSecondComparison(t *testing.T) {
	t.Parallel()
	for _, gone := range []bool{false, true} {
		for _, e := range entries {
			if strings.HasPrefix(e.name, "recover-edit") || e.name == "recover-import" || e.name == "empty" {
				continue // compared once, or the same as recover-trash
			}
			t.Run(fmt.Sprintf("%s/%v", e.name, gone), func(t *testing.T) {
				l := newOwnerLab(t, "a.cbz")
				if e.prepare != nil {
					e.prepare(l)
				}
				place := l.root
				if e.name == "import" {
					place = l.imports
				}
				tag := filepath.Join(place, owner.Name)
				l.ck(os.Remove(tag))
				before := l.files()
				moved := false
				l.s.OwnerLog = slog.New(&onTag{slog.DiscardHandler, func() {
					moved = true
					l.ck(os.Remove(tag))
					if !gone {
						dir, err := os.OpenRoot(place)
						l.ck(err)
						l.ck(errors.Join(owner.Create(dir, owner.Tag{ID: owner.ID{File: "1", Born: "1.1"}, Since: time.Now()}), dir.Close()))
					}
				}})
				err := e.run(l)
				if !moved || err == nil {
					t.Fatalf("not refused (tag moved: %v): %v", moved, err)
				}
				after := l.files()
				if _, made := after[tag]; gone && made {
					t.Error("the second comparison made a tag")
				}
				delete(before, tag)
				delete(after, tag)
				if !maps.Equal(after, before) {
					t.Fatalf("changed %v", changedFiles(before, after))
				}
			})
		}
	}
}

// A copy that finds one free place must not take it before it has seen that the
// other belongs to someone: the original would then be the one that stops.
func TestCopyMakesNoTag(t *testing.T) {
	t.Parallel()
	l := newOwnerLab(t, "a.cbz")
	l.ck(os.Remove(filepath.Join(l.imports, owner.Name)))
	c := l.copied()
	l.ck(c.s.CheckOwner(t.Context()))
	c.is(PlaceOther, PlaceWaiting)
	_, err := c.s.ScanRoots(t.Context(), "", quiet, nil, false)
	l.ck(err)
	_ = c.edit("a.cbz", "delete")
	l.noTag(l.imports)
	l.is(PlaceOwn, PlaceOwn)
	l.ck(l.edit("a.cbz", "delete"))
}

// Without all places nobody can say whether another database is in use.
func TestUnclearPlaceMakesNoTag(t *testing.T) {
	t.Parallel()
	replaced := func(l *ownerLab) {
		l.ck(os.Rename(l.imports, l.imports+"-away"))
		l.ck(os.Mkdir(l.imports, 0o700)) // the disk is out, its mount point is there
	}
	for name, sc := range map[string]struct {
		spoil func(*ownerLab)
		state PlaceState
	}{
		"missing":  {func(l *ownerLab) { l.ck(os.Rename(l.imports, l.imports+"-away")) }, PlaceUnreachable},
		"replaced": {replaced, PlaceChanged},
		"broken":   {func(l *ownerLab) { l.ck(os.WriteFile(filepath.Join(l.imports, owner.Name), []byte("{"), 0o600)) }, PlaceBroken},
		"newer": {func(l *ownerLab) {
			l.ck(os.WriteFile(filepath.Join(l.imports, owner.Name), []byte(`{"v":99}`), 0o600))
		}, PlaceNewer},
	} {
		t.Run(name, func(t *testing.T) {
			l := newOwnerLab(t, "a.cbz")
			l.ck(os.Remove(filepath.Join(l.root, owner.Name)))
			sc.spoil(l)
			l.is(PlaceWaiting, sc.state)
			l.noTag(l.root)
			if name == "replaced" {
				l.noTag(l.imports)
			}
			// Only the place in doubt stops.
			l.ck(l.edit("a.cbz", "delete"))
			l.noTag(l.root)
			if err := l.s.AllowUpload(t.Context(), "extra"); err == nil {
				t.Error("allowed an import")
			}
			if sc.state == PlaceNewer && l.report().Token != "" {
				t.Error("offered to replace the tag of a newer version")
			}
		})
	}
}

// The scan brings a copy's records in line with the files, so the number must be
// from before it, or a copy would look like the database in use.
func TestMismatchIsCountedBeforeTheScan(t *testing.T) {
	t.Parallel()
	l := newOwnerLab(t, "a.cbz", "b.cbz", "c.cbz")
	c := l.copied()
	l.ck(l.edit("a.cbz", "delete"))
	l.ck(os.Remove(filepath.Join(l.root, "b.cbz")))
	_, err := c.s.ScanRoots(t.Context(), "", quiet, nil, false)
	l.ck(err)
	r := c.report()
	if r.State != "stopped" || r.Mismatched == nil || *r.Mismatched != 2 {
		t.Fatalf("%+v", r)
	}
	if n, err := c.s.countMismatched(t.Context(), OwnerPlace{ID: "page-edit", path: l.root}); err != nil || n != 0 {
		t.Fatal("the scan no longer hides the difference, so this test shows nothing", n, err)
	}
	if r.UnknownTrash == nil || *r.UnknownTrash != 1 || r.LastChanged == nil || r.LastRead != nil {
		t.Fatalf("%+v", r)
	}
}

func TestReportOfAnExactCopy(t *testing.T) {
	t.Parallel()
	l := newOwnerLab(t, "a.cbz")
	l.ck(l.edit("a.cbz", "delete"))
	_, err := l.s.DB.Exec("INSERT INTO progress(book_id,page,completed,updated_at) VALUES(?,1,0,'2026-01-02T03:04:05Z')", l.id("a.cbz"))
	l.ck(err)
	r := l.copied().report()
	if r.Mismatched == nil || *r.Mismatched != 0 || r.UnknownTrash == nil || *r.UnknownTrash != 0 || r.LastRead == nil || *r.LastRead != "2026-01-02T03:04:05Z" {
		t.Fatalf("%+v", r)
	}
	if r := l.report(); r.State != "ok" || r.Token != "" || r.Mismatched != nil || !r.Places[0].Placed || r.Places[0].Since == "" {
		t.Fatalf("%+v", r)
	}
	// Not countable is not zero.
	c := l.copied()
	l.ck(os.Rename(l.imports, l.imports+"-away"))
	if r := c.report(); r.State != "stopped" || r.Mismatched != nil {
		t.Fatalf("%+v", r)
	}
}

// The trash has no tag. Its files stay if nothing says whose they are.
func TestTrashStaysWithoutItsPlace(t *testing.T) {
	t.Parallel()
	for name, lose := range map[string]func(*ownerLab){
		"row":        func(l *ownerLab) { _, err := l.s.DB.Exec("DELETE FROM books"); l.ck(err) },
		"mount":      func(l *ownerLab) { l.s.Extra = l.s.Extra[1:] },
		"identity":   func(l *ownerLab) { _, err := l.s.DB.Exec("DELETE FROM mount_identity"); l.ck(err) },
		"other-disk": func(l *ownerLab) { _, err := l.s.DB.Exec("UPDATE mount_identity SET identity='x'"); l.ck(err) },
		"tag": func(l *ownerLab) {
			l.ck(os.WriteFile(filepath.Join(l.root, owner.Name), []byte("{"), 0o600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newOwnerLab(t, "a.cbz")
			l.emptying("a.cbz")
			lose(l)
			before := l.files()
			var blocked BlockedEdits
			if err := l.s.RecoverPageSwaps(t.Context()); !errors.As(err, &blocked) {
				t.Fatal("not blocked", err)
			}
			if issue := blocked[l.id("a.cbz")]; name == "row" && issue != issueRow {
				t.Error("reason", issue)
			}
			if got := l.files(); !maps.Equal(got, before) {
				t.Fatal("deleted", changedFiles(before, got))
			}
		})
	}
}

func TestTakeOver(t *testing.T) {
	t.Parallel()
	l := newOwnerLab(t, "a.cbz", "b.cbz")
	original := l.read(filepath.Join(l.root, "a.cbz"))
	l.emptying("b.cbz")
	l.swapping("a.cbz") // last: an edit repairs what waits
	l.interrupted()
	c := l.copied()
	r := c.report()
	if r.Token == "" || r.Unfinished != 2 {
		t.Fatalf("%+v", r)
	}
	before := l.files()
	if err := takeOver(c.s, "x"); !errors.Is(err, ErrOwnerChanged) || !maps.Equal(l.files(), before) {
		t.Fatal("took over without the token", err)
	}
	if err := takeOver(l.s, r.Token); !errors.Is(err, ErrOwnerChanged) {
		t.Fatal("the owner has nothing to take over", err)
	}
	l.ck(takeOver(c.s, r.Token))
	if l.read(filepath.Join(l.root, "a.cbz")) != original {
		t.Error("the waiting edit was not finished")
	}
	if entries, err := os.ReadDir(l.trash); err != nil || len(entries) != 0 {
		t.Error("the trash was not emptied", entries, err)
	}
	if since := l.tagOf(l.root).Since; time.Since(since) > time.Minute {
		t.Error("since when", since)
	}
	c.is(PlaceOwn, PlaceOwn)
	l.ck(c.edit("a.cbz", "delete"))

	// Now the original is the one that stops, and can take the books back.
	before = l.files()
	if err := l.s.EditPages(t.Context(), l.id("b.cbz"), l.trash, PageAction{Action: "delete", Version: "x"}); !errors.Is(err, issueOwner) {
		t.Fatal(err)
	}
	if !maps.Equal(l.files(), before) {
		t.Fatal("the original changed files")
	}
	r = l.report()
	if r.State != "stopped" || *r.Mismatched == 0 {
		t.Fatalf("%+v", r)
	}
	l.ck(takeOver(l.s, r.Token))
	l.is(PlaceOwn, PlaceOwn)
	c.is(PlaceOther, PlaceOther)
	if err := c.edit("b.cbz", "delete"); !errors.Is(err, issueOwner) {
		t.Fatal(err)
	}
}

// The person decided about what the screen showed, not about what came later.
func TestTakeOverNeedsWhatWasShown(t *testing.T) {
	t.Parallel()
	l := newOwnerLab(t, "a.cbz")
	c := l.copied()
	r := c.report()
	third := l.copied()
	l.ck(takeOver(third.s, third.report().Token))
	before := l.files()
	if err := takeOver(c.s, r.Token); !errors.Is(err, ErrOwnerChanged) || !maps.Equal(l.files(), before) {
		t.Fatal("took over from another owner", err)
	}
	// One of the two tags done, then a stop: the rest still asks.
	l.ck(os.Remove(filepath.Join(l.root, owner.Name)))
	dir, err := os.OpenRoot(l.root)
	l.ck(err)
	l.ck(errors.Join(owner.Create(dir, owner.Tag{ID: c.s.owner.self, Since: time.Now()}), dir.Close()))
	c.is(PlaceOwn, PlaceOther)
	if err := c.edit("a.cbz", "delete"); !errors.Is(err, issueOwner) {
		t.Fatal(err)
	}
	l.ck(takeOver(c.s, c.report().Token))
	c.is(PlaceOwn, PlaceOwn)
}

// What a newer version wrote is not for this one to judge, nor is the rest then.
func TestNewerTagIsNotTakenOver(t *testing.T) {
	t.Parallel()
	l := newOwnerLab(t, "a.cbz")
	c := l.copied()
	l.ck(os.WriteFile(filepath.Join(l.imports, owner.Name), []byte(`{"v":99}`), 0o600))
	c.is(PlaceOther, PlaceNewer)
	if r := c.report(); r.State != "stopped" || r.Token != "" {
		t.Fatalf("%+v", r)
	}
	before := l.files()
	c.s.owner.mu.Lock()
	v, err := c.s.survey(t.Context(), false)
	c.s.owner.mu.Unlock()
	l.ck(err)
	if err := takeOver(c.s, v.token(c.s.owner.self, nil)); !errors.Is(err, ErrOwnerChanged) || !maps.Equal(l.files(), before) {
		t.Fatal(err)
	}
}

// A folder in place of the tag, or a tag nobody can read, cannot be rewritten: no
// button that would do nothing, and the books come back once it is removed.
func TestTagThatOnlyAPersonCanRemove(t *testing.T) {
	t.Parallel()
	for name, block := range map[string]func(*ownerLab, string){
		"folder": func(l *ownerLab, path string) { l.ck(os.Mkdir(path, 0o700)) },
		"unreadable": func(l *ownerLab, path string) {
			if runtime.GOOS == "windows" || os.Getuid() == 0 {
				l.Skip("every file can be read here")
			}
			l.ck(os.WriteFile(path, []byte("x"), 0o200))
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newOwnerLab(t, "a.cbz")
			path := filepath.Join(l.root, owner.Name)
			l.ck(os.Remove(path))
			block(l, path)
			l.is(PlaceUnreadable, PlaceOwn)
			if r := l.report(); r.Token != "" || r.State != "ok" {
				t.Fatalf("%+v", r)
			}
			if err := l.edit("a.cbz", "delete"); !errors.Is(err, issueTag) {
				t.Fatal(err)
			}
			l.ck(os.Remove(path))
			l.ck(l.edit("a.cbz", "delete"))
			l.is(PlaceOwn, PlaceOwn)
		})
	}
}

// What the place does not allow is told with what to do about it.
func TestTagThatCannotBeRewritten(t *testing.T) {
	t.Parallel()
	l := newOwnerLab(t, "a.cbz")
	c := l.copied()
	token := c.report().Token
	path := filepath.Join(l.root, owner.Name)
	if runtime.GOOS == "windows" {
		l.ck(os.Chmod(path, 0o400)) // read-only files keep their name there
		defer func() { _ = os.Chmod(path, 0o600) }()
	} else {
		if os.Getuid() == 0 {
			t.Skip("root may write anywhere")
		}
		l.ck(os.Chmod(l.root, 0o500))                  //nolint:gosec // a folder
		defer func() { _ = os.Chmod(l.root, 0o700) }() //nolint:gosec // a folder
	}
	err := takeOver(c.s, token)
	if !errors.Is(err, issueKept) || strings.Contains(err.Error(), l.root) {
		t.Fatal(err)
	}
	if err := c.edit("a.cbz", "delete"); !errors.Is(err, issueOwner) {
		t.Fatal(err)
	}
}

// Whoever looks first after a tag is gone owns the place without being asked, so
// what people are told must never lead a copy's administrator there.
func TestNoTextSuggestsRemovingTheTag(t *testing.T) {
	t.Parallel()
	for _, issue := range []EditIssue{issueOwner, issueSwapped, issueTag, issueTop, issueKept, issueLeft} {
		if strings.Contains(issue.Text, "消") {
			t.Error(issue.Text)
		}
	}
}

// Folders that take edits below a top folder that takes no tag: edits stop, the
// reason says what to do, and it goes away without a restart once that is done.
func TestUnwritableTopFolder(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("every folder can be written to here")
	}
	name := "sub/a.cbz"
	l := newOwnerLab(t, name)
	l.ck(l.edit(name, "delete"))
	l.ck(os.Remove(filepath.Join(l.root, owner.Name)))
	l.ck(os.Chmod(l.root, 0o500))                  //nolint:gosec // a folder
	defer func() { _ = os.Chmod(l.root, 0o700) }() //nolint:gosec // a folder
	before := l.files()
	if err := l.edit(name, "restore"); !errors.Is(err, issueTop) || !maps.Equal(l.files(), before) {
		t.Fatal(err)
	}
	l.is(PlaceUnwritable, PlaceOwn)
	if r := l.report(); r.State != "ok" || r.Token != "" {
		t.Fatalf("%+v", r)
	}
	if text, err := l.s.EditStopped(t.Context(), l.id(name)); err != nil || text != issueTop.Text {
		t.Fatal(text, err)
	}
	l.ck(l.s.AllowUpload(t.Context(), "extra")) // the other place goes on
	l.ck(os.Chmod(l.root, 0o700))               //nolint:gosec // a folder
	if text, err := l.s.EditStopped(t.Context(), l.id(name)); err != nil || text != "" {
		t.Fatal(text, err)
	}
	l.is(PlaceOwn, PlaceOwn)
	l.ck(l.edit(name, "restore"))
}

// The page of a book follows what a person repaired by hand. An edit that waited
// for it does not go on by itself, and says so.
func TestRepairedTagIsNoticed(t *testing.T) {
	t.Parallel()
	l := newOwnerLab(t, "a.cbz", "b.cbz")
	l.swapping("a.cbz")
	path := filepath.Join(l.root, owner.Name)
	l.ck(os.WriteFile(path, []byte(`{"v":99}`), 0o600))
	var blocked BlockedEdits
	if err := l.s.RecoverPageSwaps(t.Context()); !errors.As(err, &blocked) {
		t.Fatal(err)
	}
	seen := func(text, kind string) {
		t.Helper()
		got, err := l.s.EditStopped(t.Context(), l.id("a.cbz"))
		l.ck(err)
		list, err := l.s.UnfinishedEdits(t.Context())
		l.ck(err)
		if got != text || len(list) != 1 || list[0].Kind != kind {
			t.Fatalf("%q %+v", got, list)
		}
	}
	seen(issueTag.Text, issueTag.Kind)
	l.ck(os.Remove(path))
	seen("", issueLeft.Kind)
	l.ck(l.s.RecoverPageSwaps(t.Context()))
	if list, err := l.s.UnfinishedEdits(t.Context()); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
}

func TestBrokenTag(t *testing.T) {
	t.Parallel()
	l := newOwnerLab(t, "a.cbz")
	path := filepath.Join(l.root, owner.Name)
	l.ck(os.WriteFile(path, []byte("{"), 0o600))
	if err := l.edit("a.cbz", "delete"); !errors.Is(err, issueTag) || l.read(path) != "{" {
		t.Fatal(err)
	}
	l.ck(l.s.AllowUpload(t.Context(), "extra")) // the other place goes on
	r := l.report()
	if r.State != "ok" || r.Token == "" || r.Mismatched == nil {
		t.Fatalf("%+v", r)
	}
	l.ck(takeOver(l.s, r.Token))
	l.is(PlaceOwn, PlaceOwn)
	l.ck(l.edit("a.cbz", "delete"))
}

// A tag that vanished comes back by itself, and starts the days anew.
func TestVanishedTag(t *testing.T) {
	t.Parallel()
	l := newOwnerLab(t, "a.cbz")
	l.ck(os.Remove(filepath.Join(l.root, owner.Name)))
	l.ck(l.edit("a.cbz", "delete"))
	l.is(PlaceOwn, PlaceOwn)
	if time.Since(l.tagOf(l.root).Since) > time.Minute {
		t.Fatal("old time")
	}
}

// Where copies cannot be told apart, people go on working.
func TestUnsurePlaceAllowsEdits(t *testing.T) {
	t.Parallel()
	l := newOwnerLab(t, "a.cbz")
	l.s.owner.blind = true
	l.is(PlaceUnsure, PlaceUnsure)
	if p := l.report(); p.State != "ok" || p.Token != "" {
		t.Fatalf("%+v", p)
	}
	l.ck(l.edit("a.cbz", "delete"))
	l.ck(l.edit("a.cbz", "restore"))
	l.ck(l.s.AllowUpload(t.Context(), "extra"))
}

// The connection may be opened again by name at any time, so the name must keep
// leading to the file it did at the start.
func TestDatabaseReplacedWhileRunning(t *testing.T) {
	t.Parallel()
	l := newOwnerLab(t, "a.cbz")
	other := l.copied()
	l.s.owner.path = other.s.owner.path
	l.ck(other.s.CheckOwner(t.Context()))
	l.s.owner.path = other.s.owner.path
	before := l.files()
	for _, path := range []string{other.s.owner.path, filepath.Join(t.TempDir(), "none.db")} {
		l.s.owner.path = path
		if err := l.edit("a.cbz", "delete"); !errors.Is(err, issueSwapped) {
			t.Fatal(err)
		}
		if err := l.s.AllowUpload(t.Context(), "extra"); !errors.Is(err, issueSwapped) {
			t.Fatal(err)
		}
		if r := l.report(); r.State != "replaced" || r.Token != "" {
			t.Fatalf("%+v", r)
		}
		if err := takeOver(l.s, "x"); !errors.Is(err, issueSwapped) {
			t.Fatal(err)
		}
	}
	if !maps.Equal(l.files(), before) {
		t.Fatal("changed files")
	}
}

// A place that is only read gets no tag, and one that is there is not looked at.
func TestReadOnlyPlacesAreLeftAlone(t *testing.T) {
	t.Parallel()
	l := newOwnerLab(t, "a.cbz")
	c := l.copied()
	c.s.Extra = []config.Mount{{ID: "page-edit", Name: "Dummy", Path: l.root}, {ID: "extra", Name: "Imports", Path: l.imports}}
	l.ck(os.Remove(filepath.Join(l.imports, owner.Name)))
	before := l.files()
	_, err := c.s.ScanRoots(t.Context(), "", quiet, nil, false)
	l.ck(err)
	if r := c.report(); r.State != "ok" || len(r.Places) != 0 || !maps.Equal(l.files(), before) {
		t.Fatalf("%+v", r)
	}
	// Made writable later, it is compared.
	c.s.Extra = l.s.Extra
	c.is(PlaceOther, PlaceWaiting)
}

// Turning a place off on the screen does not stop the repair of its books.
func TestDisabledPlaceIsCompared(t *testing.T) {
	t.Parallel()
	l := newOwnerLab(t, "a.cbz")
	l.swapping("a.cbz")
	l.ck(l.s.Register(t.Context(), "page-edit", false))
	before := l.files()
	c := l.copied()
	if issue := c.blocked("a.cbz"); issue != issueOwner || !maps.Equal(l.files(), before) {
		t.Fatal(issue)
	}
	l.ck(l.s.RecoverPageSwaps(t.Context()))
}

func TestCopyStillReads(t *testing.T) {
	t.Parallel()
	l := newOwnerLab(t, "a.cbz")
	l.interrupted()
	c := l.copied()
	testcbz.Write(t, filepath.Join(l.root, "new.cbz"), testcbz.Mixed())
	r, err := c.s.ScanRoots(t.Context(), "", quiet, nil, false)
	if err != nil || r.Added == 0 {
		t.Fatal(r, err)
	}
	if text, err := c.s.EditStopped(t.Context(), l.id("new.cbz")); err != nil || text != issueOwner.Text {
		t.Fatal(text, err)
	}
	f, _, _, err := c.s.OpenPage(t.Context(), l.id("new.cbz"), 0)
	l.ck(err)
	raw := new(bytes.Buffer)
	_, err = raw.ReadFrom(f)
	l.ck(errors.Join(err, f.Close()))
	if _, err := zip.NewReader(bytes.NewReader(raw.Bytes()), int64(raw.Len())); err != nil {
		t.Fatal(err)
	}
}

// fileChanges lists every call that can change a file, by function, and why that
// cannot reach a book of another database. A new call or another function fails
// here: say which of the entries it belongs to, and compare the tag there.
var fileChanges = map[string]struct {
	calls  int
	reason string
}{
	"library.Open":                     {1, "the folder of the database"},
	"library.Store.EditPages":          {6, "entry edit, restore, empty; its own staging files otherwise"},
	"library.stageFile":                {2, "called by EditPages after the first comparison"},
	"library.Store.settleSwap":         {4, "entry recover-edit, or the end of an edit that was allowed"},
	"library.Store.removeDiscard":      {2, "entry recover-trash, recover-restore, empty"},
	"library.UndoPublication":          {1, "takes back what this server just linked"},
	"library.Store.Publish":            {1, "entry import"},
	"library.Store.RecoverPublication": {2, "entry recover-import"},
	"library.syncPublication":          {1, "opens a file of its caller to flush it"},
	"httpapi.transfer.reopenWriter":    {1, "every request of an upload compares first"},
	"httpapi.transfer.removePart":      {1, "removes what this server staged"},
	"httpapi.Server.processUpload":     {2, "every request of an upload compares first"},
}

func TestEveryFileChangeHasAnEntry(t *testing.T) {
	t.Parallel()
	changing := strings.Fields("Remove RemoveAll Rename Link Symlink OpenFile Create CreateTemp Mkdir MkdirAll MkdirTemp WriteFile Chtimes Chmod Chown Lchown Truncate WriteAt CopyFS")
	found := map[string]int{}
	for _, pkg := range []string{"library", "httpapi"} {
		files, err := filepath.Glob(filepath.Join("..", pkg, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatal(files, err)
		}
		for _, path := range files {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range file.Decls {
				name := pkg + ".(package level)"
				if f, ok := d.(*ast.FuncDecl); ok {
					name = pkg + "." + receiver(f) + f.Name.Name
				}
				ast.Inspect(d, func(n ast.Node) bool {
					// Also without a call: a method may be handed on.
					if sel, ok := n.(*ast.SelectorExpr); ok && slices.Contains(changing, sel.Sel.Name) {
						if on, ok := sel.X.(*ast.Ident); !ok || on.Name != "owner" { // tags, not books
							found[name]++
						}
					}
					return true
				})
			}
		}
	}
	for name, n := range found {
		if want := fileChanges[name]; want.calls != n {
			t.Errorf("%s changes files in %d places, known are %d: compare the tag before it, add it to entries, then here", name, n, want.calls)
		}
	}
	for name := range fileChanges {
		if found[name] == 0 {
			t.Errorf("%s no longer changes files", name)
		}
	}
}

func receiver(f *ast.FuncDecl) string {
	if f.Recv == nil {
		return ""
	}
	of := f.Recv.List[0].Type
	if star, ok := of.(*ast.StarExpr); ok {
		of = star.X
	}
	return of.(*ast.Ident).Name + "."
}
