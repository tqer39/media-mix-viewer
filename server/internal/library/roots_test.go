package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

func TestAddRootAndDisconnect(t *testing.T) {
	t.Parallel()
	s, root := setup(t)
	scan(t, s)
	ctx := context.Background()
	id := ID("book", RootLibrary, "loose.cbz")
	if err := s.SaveProgress(ctx, id, 0, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSettings(ctx, id, SettingsChange{Shift: new(true), SinglePages: &[]int{0}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateSegment(ctx, id, SegmentInput{Title: "Chapter"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	// Reopen the pre-mount schema with real progress, segments and settings.
	if _, err := s.DB.Exec(`DROP TRIGGER clear_segment_tags;
 DROP TABLE group_members; DROP TABLE library_groups;
 DROP VIEW visible_books; DROP VIEW visible_series; DROP TABLE mounts; DROP TABLE mount_identity`); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(filepath.Join(filepath.Dir(root), "state", "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s.DB = db
	tag, err := s.SaveGroup(ctx, Group{Kind: "tag", Name: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditMember(ctx, tag.ID, MemberEdit{Action: "add", BookID: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(groupSchema); err != nil {
		t.Fatal(err)
	}
	if books, _, err := s.GroupBooks(ctx, tag.ID, Filter{Admin: true}, Window{}); err != nil || len(books) != 1 || books[0].ID != id {
		t.Fatal(books, err)
	}
	other := t.TempDir()
	testcbz.Write(t, filepath.Join(other, "loose.cbz"), testcbz.Mixed())
	s.Extra = []config.Mount{{ID: "second", Name: "Second", Path: other}}
	if err := s.ConfigureMounts(); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(ctx, "second", true); err != nil {
		t.Fatal(err)
	}
	if err := s.ConfigureMounts(); err != nil {
		t.Fatal(err)
	}
	res, err := s.ScanRoots(ctx, "", quiet, nil, false)
	if err != nil || res.Added != 1 || res.Unchanged != 3 {
		t.Fatal(res, err)
	}
	second := ID("book", "second", "loose.cbz")
	abs, _, _, err := s.OpenPage(ctx, second, 2)
	if err != nil || abs.Name() != filepath.Join(other, "loose.cbz") {
		t.Fatal(abs, err)
	}
	abs.Close()
	if err := os.Rename(root, root+"-away"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		res, err = s.ScanRoots(ctx, "", quiet, nil, false)
		if err == nil || res.Removed != 0 || res.Unchanged != 1 {
			t.Fatal(res, err)
		}
		b, err := s.GetBook(ctx, id)
		if err != nil || b.Progress == nil || !b.Progress.Completed || len(b.Segments) != 1 || !b.Settings.Shift || len(b.Settings.SinglePages) != 1 {
			t.Fatal(b, err)
		}
		if i == 0 {
			if err := os.Mkdir(root, 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.Register(ctx, "second", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetBook(ctx, second); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	s.Extra = nil
	if _, _, _, err := s.OpenPage(ctx, second, 0); err == nil {
		t.Fatal("unregistered root accepted")
	}
}

func TestArchiveEscape(t *testing.T) {
	t.Parallel()
	s, root := setup(t)
	scan(t, s)
	outside := filepath.Join(t.TempDir(), "outside.cbz")
	testcbz.Write(t, outside, testcbz.Mixed())
	id := ID("book", RootLibrary, "loose.cbz")
	if _, err := s.DB.Exec(`UPDATE books SET rel_path='../outside.cbz' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.OpenPage(t.Context(), id, 0); err == nil {
		t.Fatal("escaped root")
	}
	link := filepath.Join(root, "link.cbz")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip(err)
	}
	if _, err := s.DB.Exec(`UPDATE books SET rel_path='link.cbz' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.OpenPage(t.Context(), id, 0); err == nil {
		t.Fatal("escaped via link")
	}
	if res, err := Scan(t.Context(), s.DB, root, quiet); err == nil || res.Failed != 1 || res.Removed != 0 || res.Added != 1 {
		t.Fatal(res)
	}
}

func TestScanIncompleteDoesNotPrune(t *testing.T) {
	t.Parallel()
	s, root := setup(t)
	scan(t, s)
	if err := os.Remove(filepath.Join(root, "loose.cbz")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bad.cbz"), []byte("bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	testcbz.Write(t, filepath.Join(root, "z", "later.cbz"), testcbz.Mixed())
	res, err := s.ScanRoots(t.Context(), "", quiet, nil, false)
	if err == nil || !strings.Contains(err.Error(), RootLibrary) || res.Removed != 0 || res.Failed != 1 || res.Added != 1 {
		t.Fatal(res, err)
	}
}

func TestRebaselineRequiresApproval(t *testing.T) {
	t.Parallel()
	s, root := setup(t)
	scan(t, s)
	if err := os.Rename(root, root+"-old"); err != nil {
		t.Fatal(err)
	}
	testcbz.Write(t, filepath.Join(root, "new.cbz"), testcbz.Mixed())
	for range 2 {
		res, err := s.ScanRoots(t.Context(), "", quiet, nil, false)
		if err == nil || res.Added != 0 || res.Removed != 0 {
			t.Fatal(res, err)
		}
	}
	res, err := s.ScanRoots(t.Context(), RootLibrary, quiet, nil, true)
	if err != nil || res.Added != 1 || res.Removed != 3 {
		t.Fatal(res, err)
	}
}

func TestLinkOnlyMount(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	s.Root = t.TempDir()
	testcbz.Write(t, filepath.Join(s.Root, "archive.zip"), testcbz.Mixed())
	if err := os.Symlink("archive.zip", filepath.Join(s.Root, "linked.cbz")); err != nil {
		t.Skip(err)
	}
	if res := scan(t, s); res.Added != 1 {
		t.Fatal(res)
	}
	if res := scan(t, s); res.Updated != 1 {
		t.Fatal(res)
	}
}

func TestFailedMountDoesNotBlockPruningHealthyMount(t *testing.T) {
	t.Parallel()
	s, root := setup(t)
	other := t.TempDir()
	s.Extra = []config.Mount{{ID: "extra", Name: "Extra", Path: other}}
	if err := s.ConfigureMounts(); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(t.Context(), "extra", true); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.cbz", "b.cbz"} {
		testcbz.Write(t, filepath.Join(other, name), testcbz.Mixed())
	}
	if _, err := s.ScanRoots(t.Context(), "", quiet, nil, false); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(other, "b.cbz")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bad.cbz"), []byte("bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := s.ScanRoots(t.Context(), "", quiet, nil, false)
	if err == nil || res.Failed != 1 || res.Removed != 1 {
		t.Fatal(res, err)
	}
}

func TestReplacedVolumeAndFailedConfirmation(t *testing.T) {
	t.Parallel()
	s, root := setup(t)
	scan(t, s)
	if err := os.Rename(root, root+"-away"); err != nil {
		t.Fatal(err)
	}
	testcbz.Write(t, filepath.Join(root, "loose.cbz"), testcbz.Mixed())
	if res, err := s.ScanRoots(t.Context(), RootLibrary, quiet, nil, false); !errors.Is(err, ErrReplacement) || res.Removed != 0 {
		t.Fatal(res, err)
	}
	if _, _, _, err := s.OpenPage(t.Context(), ID("book", RootLibrary, "loose.cbz"), 0); !errors.Is(err, ErrNotFound) {
		t.Fatal("read from replaced volume", err)
	}
	if err := os.Remove(filepath.Join(root, "loose.cbz")); err != nil {
		t.Fatal(err)
	}
	testcbz.Write(t, filepath.Join(root, "a.cbz"), testcbz.Mixed())
	if err := os.WriteFile(filepath.Join(root, "z.cbz"), []byte("invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := s.ScanRoots(t.Context(), RootLibrary, quiet, nil, true)
	if !errors.Is(err, ErrIncomplete) || res.Removed != 0 || res.Added != 0 {
		t.Fatal(res, err)
	}
	if _, err := s.GetBook(t.Context(), ID("book", RootLibrary, "a.cbz")); !errors.Is(err, ErrNotFound) {
		t.Fatal("partial replacement persisted", err)
	}
	if _, err := s.GetBook(t.Context(), ID("book", RootLibrary, "loose.cbz")); err != nil {
		t.Fatal(err)
	}
}

func TestWritableRegistrationBaseline(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	ctx := context.Background()
	root := t.TempDir()
	s.Extra = []config.Mount{{ID: "extra", Path: root, Name: "Books", Writable: true}}
	if err := s.ConfigureMounts(); err != nil {
		t.Fatal(err)
	}
	register := func() {
		t.Helper()
		if err := s.Register(ctx, "extra", true); err != nil {
			t.Fatal(err)
		}
	}
	register()
	if _, err := s.DB.Exec("UPDATE mount_identity SET identity='old' WHERE id='extra'"); err != nil {
		t.Fatal(err)
	}
	register()
	var current string
	if err := s.DB.QueryRow("SELECT identity FROM mount_identity WHERE id='extra'").Scan(&current); err != nil || current == "old" {
		t.Fatal("empty mount not refreshed", err)
	}
	testcbz.Write(t, filepath.Join(root, "a.cbz"), testcbz.Mixed()[:1])
	if _, err := s.ScanRoots(ctx, "extra", quiet, nil, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec("DELETE FROM mount_identity WHERE id='extra'"); err != nil {
		t.Fatal(err)
	}
	register()
	var n int
	if err := s.DB.QueryRow("SELECT count(*) FROM mount_identity WHERE id='extra'").Scan(&n); err != nil || n != 0 {
		t.Fatal("registration bypassed migration check", err)
	}
}

func TestPublishChecksConfiguredRoot(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	old := t.TempDir()
	s.Extra = []config.Mount{{ID: "extra", Name: "Books", Path: t.TempDir(), Writable: true}}
	if err := errors.Join(s.ConfigureMounts(), s.Register(t.Context(), "extra", true)); err != nil {
		t.Fatal(err)
	}
	dir, err := os.OpenRoot(old)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	testcbz.WriteEntries(t, filepath.Join(old, "book.part"), []testcbz.Entry{{Name: "p.png", Data: testcbz.Image(t, "p.png", 5, 5)}})
	file, err := dir.Open("book.part")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Publish(context.Background(), dir, "extra", "book.part", "book.cbz", file, st.Size()); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err = dir.Stat("book.cbz"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("published on old root")
	}
}

func TestInterruptedPublicationBeforeScan(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"linked", "beforeLink", "replacement", "replacementAfterCleanup", "readonly", "committed"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := setup(t)
			root := t.TempDir()
			s.Extra = []config.Mount{{ID: "extra", Name: "Books", Path: root, Writable: true}}
			if err := s.ConfigureMounts(); err != nil {
				t.Fatal(err)
			}
			if err := s.Register(t.Context(), "extra", true); err != nil {
				t.Fatal(err)
			}
			dir, err := os.OpenRoot(root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = dir.Close() }()
			const part = ".mmv-test.part"
			const target = "upload.cbz"
			testcbz.WriteEntries(t, filepath.Join(root, part), []testcbz.Entry{{Name: "1.png", Data: testcbz.Image(t, "1.png", 2, 3)}})
			file, err := dir.Open(part)
			if err != nil {
				t.Fatal(err)
			}
			if err = s.recordPublication(t.Context(), dir, "extra", part, target, file); err != nil {
				t.Fatal(err)
			}
			if err = file.Close(); err != nil {
				t.Fatal(err)
			}
			if mode == "replacement" || mode == "replacementAfterCleanup" {
				testcbz.Write(t, filepath.Join(root, target), testcbz.Mixed()[:1])
				if mode == "replacementAfterCleanup" {
					if err := dir.Remove(part); err != nil {
						t.Fatal(err)
					}
				}
			} else if mode != "beforeLink" {
				if err = dir.Link(part, target); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "readonly" {
				s.Extra[0].Writable = false
			}
			if mode == "committed" {
				st, err := dir.Stat(target)
				if err != nil {
					t.Fatal(err)
				}
				if err = indexBook(t.Context(), s.DB, "extra", target, st.Size(), st.ModTime().UnixNano(), []pageRow{{"1.png", 2, 3}}, true, nil); err != nil {
					t.Fatal(err)
				}
			}
			// Drop all in-memory state before the startup scan.
			if err := s.DB.Close(); err != nil {
				t.Fatal(err)
			}
			db, err := Open(filepath.Join(filepath.Dir(s.Root), "state", "test.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			s = &Store{Root: s.Root, DB: db, Extra: s.Extra}
			if err = s.ConfigureMounts(); err != nil {
				t.Fatal(err)
			}
			_, err = s.ScanRoots(t.Context(), "extra", quiet, nil, false)
			if mode == "readonly" {
				if !errors.Is(err, ErrUnavailable) {
					t.Fatal("read-only mount allowed orphan", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var books, pending int
			if err = s.DB.QueryRow("SELECT (SELECT count(*) FROM books WHERE root='extra'),(SELECT count(*) FROM pending_publications)").Scan(&books, &pending); err != nil {
				t.Fatal(err)
			}
			if pending != 0 {
				t.Fatal("pending record retained")
			}
			want := mode == "replacement" || mode == "replacementAfterCleanup" || mode == "committed"
			if _, err = dir.Stat(target); (err == nil) != want || (books == 1) != want {
				t.Fatal("wrong recovery", books, err)
			}
			if _, err = dir.Stat(part); !os.IsNotExist(err) {
				t.Fatal("part remains", err)
			}
		})
	}
}

func TestSyncFailureKeepsRecoveryIntent(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	var syncMode int
	if err := s.DB.QueryRow("PRAGMA synchronous").Scan(&syncMode); err != nil || syncMode != 2 {
		t.Fatal(syncMode, err)
	}
	if _, err := s.DB.Exec("INSERT INTO pending_publications VALUES ('extra','dir','file','.mmv-test.part','a.cbz')"); err != nil {
		t.Fatal(err)
	}
	dir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearPublication(t.Context(), dir, "extra", ".mmv-test.part"); err == nil {
		t.Fatal("acknowledged unsynced cleanup")
	}
	var pending int
	if err := s.DB.QueryRow("SELECT count(*) FROM pending_publications").Scan(&pending); err != nil || pending != 1 {
		t.Fatal(pending, err)
	}
}
