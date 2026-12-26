package library

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/owner"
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

// digest is the content part of a witness name.
func (l *editLab) digest(name string) string {
	l.Helper()
	f, err := l.dir.Open(name)
	l.ck(err)
	defer f.Close()
	sum, err := fileDigest(f)
	l.ck(err)
	return sum
}

func (l *editLab) restoring(name string) (backup, original, edited string) {
	l.Helper()
	path := filepath.Join(l.root, name)
	original = l.read(path)
	l.ck(l.edit(name, "delete"))
	item, err := l.s.latestEdit(l.id(name))
	l.ck(err)
	edited = l.read(path)
	l.ck(l.dir.Rename(name, "old.tmp"))
	l.ck(l.dir.WriteFile(name, []byte(original), 0o600))
	_, err = l.s.DB.Exec("INSERT INTO page_discard(token,book,digest,directory_id) SELECT token,?,?,directory_id FROM page_backup", l.id(name), item.before)
	l.ck(err)
	_, err = l.s.DB.Exec("DELETE FROM page_trash")
	l.ck(err)
	return filepath.Join(l.trash, item.token+".original"), original, edited
}

func (l *editLab) blocked(name string) EditIssue {
	l.Helper()
	var blocked BlockedEdits
	if err := l.s.RecoverPageSwaps(l.Context()); !errors.As(err, &blocked) {
		l.Fatalf("not blocked: %v", err)
	}
	return blocked[l.id(name)]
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	l := newEditLab(t, "a.cbz", "b.cbz")
	original := l.read(filepath.Join(l.root, "a.cbz"))
	l.ck(l.edit("a.cbz", "delete"))
	item, err := l.s.latestEdit(l.id("a.cbz"))
	l.ck(err)
	edited := l.read(filepath.Join(l.root, "a.cbz"))
	backup := filepath.Join(l.trash, item.token+".original")
	// Stopped after a restore committed but before any cleanup.
	witness := swapName("token", item.after, item.before) + ".old"
	l.ck(l.dir.Rename("a.cbz", witness))
	l.ck(l.dir.WriteFile("a.cbz", []byte(original), 0o600))
	l.record("a.cbz", witness, l.fileID(witness), l.fileID("a.cbz"), true)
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
	if l.read(backup) != original || l.read(filepath.Join(l.root, witness)) != edited || l.read(filepath.Join(l.root, "a.cbz")) != "foreign" {
		t.Fatal("touched a copy of an unconfirmed book")
	}
	l.ck(l.dir.Remove("a.cbz"))
	l.ck(l.dir.Rename("elsewhere", "a.cbz"))
	for range 2 {
		l.ck(l.s.RecoverPageSwaps(t.Context()))
	}
	for _, gone := range []string{backup, filepath.Join(l.root, witness)} {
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
	t.Parallel()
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

// Overwriting a file in place keeps its identity, so only the contents tell
// it apart from the one the edit wrote.
func TestOverwrittenFilesAreKept(t *testing.T) {
	t.Parallel()
	const foreign = "written by someone else"
	overwrite := func(l *editLab, name string) {
		l.Helper()
		id := l.fileID(name)
		l.ck(l.dir.WriteFile(name, []byte(foreign), 0o600))
		if l.fileID(name) != id {
			t.Skip("this file system does not overwrite in place")
		}
	}
	for _, target := range []string{"a.cbz", "witness"} {
		for _, committed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/committed=%v", target, committed), func(t *testing.T) {
				l := newEditLab(t, "a.cbz", "b.cbz")
				original := l.read(filepath.Join(l.root, "a.cbz"))
				l.ck(l.dir.WriteFile("new", []byte("new pages"), 0o600))
				witness := swapName("token", l.digest("a.cbz"), l.digest("new")) + ".old"
				l.record("a.cbz", witness, l.fileID("a.cbz"), l.fileID("new"), committed)
				l.ck(l.dir.Rename("a.cbz", witness))
				l.ck(l.dir.Rename("new", "a.cbz"))
				changed := target
				if changed == "witness" {
					changed = witness
				}
				overwrite(l, changed)
				before := map[string]string{"a.cbz": l.read(filepath.Join(l.root, "a.cbz")), witness: l.read(filepath.Join(l.root, witness))}
				for range 2 {
					if got := l.blocked("a.cbz"); got != issueContent {
						t.Fatalf("reason %+v", got)
					}
				}
				for name, want := range before {
					if l.read(filepath.Join(l.root, name)) != want {
						t.Fatalf("changed %s", name)
					}
				}
				l.ck(l.edit("b.cbz", "delete"))
				if target == "witness" {
					return
				}
				if committed {
					// Writing the same pages back into the file repairs it.
					l.ck(l.dir.WriteFile("a.cbz", []byte("new pages"), 0o600))
					l.ck(l.s.RecoverPageSwaps(t.Context()))
					return
				}
				// Moving the unexpected file away is all it takes.
				l.ck(l.dir.Rename("a.cbz", "elsewhere"))
				l.ck(l.s.RecoverPageSwaps(t.Context()))
				if l.read(filepath.Join(l.root, "a.cbz")) != original {
					t.Fatal("original not restored")
				}
			})
		}
	}
	// The swap is done and only the backup is left to delete.
	t.Run("restored", func(t *testing.T) {
		l := newEditLab(t, "a.cbz", "b.cbz")
		backup, original, _ := l.restoring("a.cbz")
		overwrite(l, "a.cbz")
		if got := l.blocked("a.cbz"); got != issueContent {
			t.Fatalf("reason %+v", got)
		}
		list, err := l.s.UnfinishedEdits(t.Context())
		l.ck(err)
		if len(list) != 1 || list[0].Kind != issueContent.Kind || list[0].Reason != issueContent.Text {
			t.Fatalf("list %+v", list)
		}
		if l.read(backup) != original || l.read(filepath.Join(l.root, "a.cbz")) != foreign {
			t.Fatal("lost a copy")
		}
		// Putting the original back by hand, under any identity, is enough.
		l.ck(l.dir.Rename("a.cbz", "elsewhere"))
		l.ck(l.dir.WriteFile("a.cbz", []byte(original), 0o600))
		l.ck(l.s.RecoverPageSwaps(t.Context()))
		if _, err := os.Stat(backup); !os.IsNotExist(err) {
			t.Fatal("backup left", err)
		}
	})
}

// The steps of docs/page-edit.md for files that were copied and so have new
// identities: check the contents, name the right file, drop the one record.
func TestManualRepairOfCopiedFiles(t *testing.T) {
	t.Parallel()
	for _, committed := range []bool{false, true} {
		t.Run(fmt.Sprintf("committed=%v", committed), func(t *testing.T) {
			l := newEditLab(t, "a.cbz", "b.cbz")
			want := l.read(filepath.Join(l.root, "a.cbz"))
			l.ck(l.edit("a.cbz", "delete"))
			// The edited file is the book now. Rebuild the names of the swap.
			current := l.read(filepath.Join(l.root, "a.cbz"))
			witness := swapName("token", l.digest("a.cbz"), l.digest("b.cbz")) + ".old"
			l.record("a.cbz", witness, "copied", "copied", committed)
			if committed {
				l.ck(l.dir.WriteFile(witness, []byte("before"), 0o600))
			} else {
				l.ck(l.dir.Rename("a.cbz", witness))
			}
			if got := l.blocked("a.cbz"); got != issueFiles {
				t.Fatalf("reason %+v", got)
			}
			if committed {
				l.ck(os.Rename(filepath.Join(l.root, witness), filepath.Join(t.TempDir(), "kept")))
			} else {
				l.ck(l.dir.Rename(witness, "a.cbz"))
			}
			_, err := l.s.DB.Exec("DELETE FROM page_swap WHERE book=?", l.id("a.cbz"))
			l.ck(err)
			l.ck(l.s.RecoverPageSwaps(t.Context()))
			l.scan()
			if l.read(filepath.Join(l.root, "a.cbz")) != current {
				t.Fatal("wrong file")
			}
			l.ck(l.edit("a.cbz", "restore"))
			if l.read(filepath.Join(l.root, "a.cbz")) != want {
				t.Fatal("restore lost pages")
			}
		})
	}
}

// Records of older versions carry no digests: repair, but destroy nothing.
func TestRecordWithoutDigestsKeepsBothFiles(t *testing.T) {
	t.Parallel()
	for _, committed := range []bool{false, true} {
		t.Run(fmt.Sprintf("committed=%v", committed), func(t *testing.T) {
			l := newEditLab(t, "a.cbz", "b.cbz")
			original := l.read(filepath.Join(l.root, "a.cbz"))
			l.ck(l.dir.WriteFile("new", []byte("new pages"), 0o600))
			l.record("a.cbz", "token.old", l.fileID("a.cbz"), l.fileID("new"), committed)
			l.ck(l.dir.Rename("a.cbz", "token.old"))
			l.ck(l.dir.Rename("new", "a.cbz"))
			for range 2 {
				l.ck(l.s.RecoverPageSwaps(t.Context()))
			}
			want := map[string]string{"a.cbz": original, "token.part": "new pages"}
			if committed {
				want = map[string]string{"a.cbz": "new pages", "token.old": original}
			}
			for name, content := range want {
				if l.read(filepath.Join(l.root, name)) != content {
					t.Fatalf("wrong %s", name)
				}
			}
		})
	}
}

// A database that cannot be written is not one book's problem.
func TestDatabaseWriteFailureIsNotOneBooks(t *testing.T) {
	t.Parallel()
	for _, on := range []string{"DELETE ON page_swap", "UPDATE ON page_backup", "DELETE ON page_discard", "DELETE ON page_backup"} {
		t.Run(on, func(t *testing.T) {
			l := newEditLab(t, "a.cbz", "b.cbz")
			backup, original, _ := l.restoring("a.cbz")
			witness := swapName("token", l.digest("old.tmp"), l.digest("a.cbz")) + ".old"
			l.ck(l.dir.Rename("old.tmp", witness))
			l.record("a.cbz", witness, l.fileID(witness), l.fileID("a.cbz"), true)
			_, err := l.s.DB.Exec("CREATE TRIGGER broken BEFORE " + on + " BEGIN SELECT RAISE(ABORT,'dummy fault'); END")
			l.ck(err)
			var blocked BlockedEdits
			if err = l.s.RecoverPageSwaps(t.Context()); err == nil || errors.As(err, &blocked) {
				t.Fatalf("hidden database fault: %v", err)
			}
			_, err = l.s.DB.Exec("DROP TRIGGER broken")
			l.ck(err)
			l.ck(l.s.RecoverPageSwaps(t.Context()))
			if _, err = os.Stat(backup); !os.IsNotExist(err) || l.read(filepath.Join(l.root, "a.cbz")) != original {
				t.Fatal("not repaired", err)
			}
		})
	}
}

// Nothing may be left for the next start once a restore has succeeded.
func TestRestoreFinishesItsOwnCleanup(t *testing.T) {
	t.Parallel()
	l := newEditLab(t, "a.cbz")
	l.ck(l.edit("a.cbz", "delete"))
	l.ck(l.edit("a.cbz", "restore"))
	if n := l.count("SELECT (SELECT count(*) FROM page_swap)+(SELECT count(*) FROM page_discard)+(SELECT count(*) FROM page_backup)"); n != 0 {
		t.Fatalf("%d records left", n)
	}
	for _, dir := range []string{l.root, l.trash} {
		entries, err := os.ReadDir(dir)
		l.ck(err)
		for _, e := range entries {
			if e.Name() != "a.cbz" && (dir == l.trash || e.Name() != owner.Name) {
				t.Errorf("left %s", e.Name())
			}
		}
	}
}
