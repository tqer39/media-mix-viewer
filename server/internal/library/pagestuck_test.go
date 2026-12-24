package library

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

type editLab struct {
	*testing.T
	s           *Store
	root, trash string
	dir         *os.Root
}

func (l *editLab) ck(err error) {
	l.Helper()
	if err != nil {
		l.Fatal(err)
	}
}

func newEditLab(t *testing.T, books ...string) *editLab {
	t.Helper()
	l := &editLab{T: t, root: t.TempDir()}
	var err error
	l.trash, err = os.MkdirTemp(t.TempDir(), "private")
	l.ck(err)
	for _, name := range books {
		testcbz.Write(t, filepath.Join(l.root, name), testcbz.Mixed())
	}
	l.s, _ = setup(t)
	l.s.PageTrash = l.trash
	l.s.Extra = []config.Mount{{ID: "page-edit", Name: "Dummy", Path: l.root, PageEdit: true}}
	l.ck(l.s.ConfigureMounts())
	l.ck(l.s.Register(t.Context(), "page-edit", true))
	l.scan()
	l.dir, err = os.OpenRoot(l.root)
	l.ck(err)
	t.Cleanup(func() { _ = l.dir.Close() })
	return l
}

func (l *editLab) scan() ScanResult {
	l.Helper()
	r, err := l.s.ScanRoots(l.Context(), "page-edit", quiet, nil, false)
	l.ck(err)
	return r
}

func (l *editLab) id(name string) string { return ID("book", "page-edit", name) }

func (l *editLab) fileID(name string) string {
	l.Helper()
	id, err := entryID(l.dir, name)
	l.ck(err)
	return id
}

func (l *editLab) record(name, witness, oldID, newID string, committed bool) {
	l.Helper()
	_, err := l.s.DB.Exec("INSERT INTO page_swap VALUES(?,?,?,?,?)", l.id(name), witness, oldID, newID, committed)
	l.ck(err)
}

func (l *editLab) edit(name, action string) error {
	l.Helper()
	state, err := l.s.PageEditState(l.Context(), l.id(name))
	if err != nil {
		return err
	}
	return l.s.EditPages(l.Context(), l.id(name), l.trash, PageAction{Action: action, Version: state.Version})
}

func (l *editLab) count(query string) (n int) {
	l.Helper()
	l.ck(l.s.DB.QueryRow(query).Scan(&n))
	return n
}

func (l *editLab) read(path string) string {
	l.Helper()
	raw, err := os.ReadFile(path)
	l.ck(err)
	return string(raw)
}

// One book that cannot be repaired must not hold back the others.
func TestStuckBookDoesNotBlockOthers(t *testing.T) {
	l := newEditLab(t, "a.cbz", "b.cbz", "c.cbz")
	original := l.read(filepath.Join(l.root, "a.cbz"))
	for _, n := range []string{"a", "b"} {
		l.record(n+".cbz", n+".old", l.fileID(n+".cbz"), "none", false)
		l.ck(l.dir.Rename(n+".cbz", n+".old"))
	}
	l.ck(l.dir.WriteFile("a.cbz", []byte("foreign"), 0o600))
	if l.s.RecoverPageSwaps(t.Context()) == nil {
		t.Fatal("unfinished book not reported")
	}
	if n := l.count("SELECT count(*) FROM page_swap"); n != 1 {
		t.Fatalf("%d records left, want only the stuck book's", n)
	}
	l.ck(l.edit("b.cbz", "delete"))
	l.ck(l.edit("c.cbz", "delete"))
	if l.edit("a.cbz", "delete") == nil {
		t.Fatal("edited an unfinished book")
	}
	if l.read(filepath.Join(l.root, "a.cbz")) != "foreign" || l.read(filepath.Join(l.root, "a.old")) != original {
		t.Fatal("touched the stuck book's files")
	}
}

// A scan must neither drop the row nor take pages from a file that recovery
// may still replace.
func TestScanKeepsUnfinishedBook(t *testing.T) {
	l := newEditLab(t, "a.cbz", "b.cbz")
	book := func() (size, pages int64) {
		t.Helper()
		l.ck(l.s.DB.QueryRow("SELECT size,page_count FROM books WHERE id=?", l.id("a.cbz")).Scan(&size, &pages))
		return
	}
	size, pages := book()
	l.record("a.cbz", "a.old", l.fileID("a.cbz"), "none", false)
	l.ck(l.dir.Rename("a.cbz", "a.old"))
	if r := l.scan(); r.Removed != 0 {
		t.Fatalf("removed %d", r.Removed)
	}
	testcbz.Write(t, filepath.Join(l.root, "a.cbz"), testcbz.Mixed()[:2])
	if r := l.scan(); r.Updated != 0 {
		t.Fatalf("updated %d", r.Updated)
	}
	if s, p := book(); s != size || p != pages {
		t.Fatal("indexed an unfinished edit")
	}
	// Without a record both still follow the files.
	l.ck(l.dir.Remove("b.cbz"))
	if r := l.scan(); r.Removed != 1 {
		t.Fatalf("control removed %d", r.Removed)
	}
}

// The state on disk after each step of a swap that never committed.
func TestRecoverEachUncommittedStep(t *testing.T) {
	for step, name := range []string{"recorded", "set aside", "linked", "published"} {
		t.Run(name, func(t *testing.T) {
			l := newEditLab(t, "a.cbz", "b.cbz")
			original := l.read(filepath.Join(l.root, "a.cbz"))
			l.ck(l.dir.WriteFile("a.part", []byte("new"), 0o600))
			l.record("a.cbz", "a.old", l.fileID("a.cbz"), l.fileID("a.part"), false)
			if step > 0 {
				l.ck(l.dir.Rename("a.cbz", "a.old"))
			}
			if step > 1 {
				l.ck(l.dir.Link("a.part", "a.cbz"))
			}
			if step > 2 {
				l.ck(l.dir.Remove("a.part"))
			}
			// The mount was turned off before the restart.
			l.ck(l.s.Register(t.Context(), "page-edit", false))
			for range 2 {
				l.ck(l.s.RecoverPageSwaps(t.Context()))
			}
			if l.read(filepath.Join(l.root, "a.cbz")) != original {
				t.Fatal("original not restored")
			}
			if l.edit("a.cbz", "delete") == nil {
				t.Fatal("edited a book on a disabled mount")
			}
			l.ck(l.s.Register(t.Context(), "page-edit", true))
			l.ck(l.edit("a.cbz", "delete"))
		})
	}
}

// After the commit the new file is the book. Until it is confirmed, the only
// other copy, in the trash, must stay.
func TestRecoverCommittedRestore(t *testing.T) {
	l := newEditLab(t, "a.cbz", "b.cbz")
	original := l.read(filepath.Join(l.root, "a.cbz"))
	l.ck(l.edit("a.cbz", "delete"))
	item, err := l.s.latestEdit(l.id("a.cbz"))
	l.ck(err)
	edited := l.read(filepath.Join(l.root, "a.cbz"))
	backup := filepath.Join(l.trash, item.token+".original")
	// Stopped after a restore committed but before any cleanup.
	l.ck(l.dir.Rename("a.cbz", "a.old"))
	l.ck(l.dir.WriteFile("a.cbz", []byte(original), 0o600))
	l.record("a.cbz", "a.old", l.fileID("a.old"), l.fileID("a.cbz"), true)
	_, err = l.s.DB.Exec("INSERT INTO page_discard(token,book,digest,directory_id) SELECT token,?,?,directory_id FROM page_backup", l.id("a.cbz"), item.before)
	l.ck(err)
	_, err = l.s.DB.Exec("DELETE FROM page_trash")
	l.ck(err)

	l.ck(l.dir.Rename("a.cbz", "elsewhere"))
	l.ck(l.dir.WriteFile("a.cbz", []byte("foreign"), 0o600))
	if l.s.RecoverPageSwaps(t.Context()) == nil {
		t.Fatal("foreign file accepted")
	}
	l.ck(l.edit("b.cbz", "delete"))
	if l.read(backup) != original || l.read(filepath.Join(l.root, "a.old")) != edited || l.read(filepath.Join(l.root, "a.cbz")) != "foreign" {
		t.Fatal("touched a copy of an unconfirmed book")
	}
	l.ck(l.dir.Remove("a.cbz"))
	l.ck(l.dir.Rename("elsewhere", "a.cbz"))
	for range 2 {
		l.ck(l.s.RecoverPageSwaps(t.Context()))
	}
	for _, gone := range []string{backup, filepath.Join(l.root, "a.old")} {
		if _, err = os.Stat(gone); !os.IsNotExist(err) {
			t.Fatal("cleanup left", err)
		}
	}
	if l.read(filepath.Join(l.root, "a.cbz")) != original {
		t.Fatal("restored file lost")
	}
}

// Trash that cannot be emptied belongs to one book as well.
func TestStuckDiscardDoesNotBlockOthers(t *testing.T) {
	l := newEditLab(t, "a.cbz", "b.cbz", "c.cbz")
	l.ck(l.edit("a.cbz", "delete"))
	l.ck(l.edit("c.cbz", "delete"))
	_, err := l.s.DB.Exec("INSERT INTO page_discard(token,book,digest,directory_id) SELECT t.token,t.book,t.before_hash,b.directory_id FROM page_trash t JOIN page_backup b USING(token)")
	l.ck(err)
	item, err := l.s.latestEdit(l.id("a.cbz"))
	l.ck(err)
	backup := filepath.Join(l.trash, item.token+".original")
	l.ck(os.WriteFile(backup, []byte("changed"), 0o600))
	if l.s.RecoverPageSwaps(t.Context()) == nil {
		t.Fatal("changed backup accepted")
	}
	if n := l.count("SELECT count(*) FROM page_discard"); n != 1 {
		t.Fatalf("%d left, want only the stuck book's", n)
	}
	l.ck(l.edit("b.cbz", "delete"))
	if l.edit("a.cbz", "delete") == nil {
		t.Fatal("edited a book with unfinished cleanup")
	}
	if l.read(backup) != "changed" {
		t.Fatal("touched an unexpected file")
	}
}
