package library

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
)

func TestAdoptBook(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, root := setup(t)
	scan(t, s)
	target := t.TempDir()
	s.Extra = []config.Mount{{ID: "edit", Name: "Edit", Path: target, PageEdit: true}}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(s.ConfigureMounts())
	check(s.Register(ctx, "edit", true))
	rel := "series-a/vol 10.cbz"
	id := ID("book", RootLibrary, rel)
	check(s.SaveProgress(ctx, id, 2, false, time.Now()))
	seg, err := s.CreateSegment(ctx, id, SegmentInput{Title: "Test", StartPage: 0, EndPage: 2}, time.Now())
	check(err)
	check(s.EditLink(ctx, id, ID("book", RootLibrary, "loose.cbz"), true))
	_, err = s.DB.Exec("INSERT INTO library_groups(id,kind,name) VALUES('tag','tag','tag')")
	check(err)
	_, err = s.DB.Exec("INSERT INTO group_members(group_id,book_id,segment_id) VALUES('tag',?,?)", id, seg.ID)
	check(err)
	src := filepath.Join(root, rel)
	dst := filepath.Join(target, rel)
	private, err := os.MkdirTemp(t.TempDir(), "private")
	check(err)
	backup := filepath.Join(private, "before.db")
	check(os.MkdirAll(filepath.Dir(dst), 0700))
	raw, err := os.ReadFile(src)
	check(err)
	check(os.WriteFile(dst, make([]byte, len(raw)), 0600))
	if s.AdoptBook(ctx, id, "edit", backup) == nil {
		t.Fatal("different content accepted")
	}
	copyRoot, err := os.OpenRoot(target)
	check(err)
	check(copyRoot.WriteFile(filepath.FromSlash(rel), raw, 0600))
	check(copyRoot.Close())
	check(s.AdoptBook(ctx, id, "edit", backup))
	check(os.Rename(src, filepath.Join(t.TempDir(), "offline.cbz")))
	future := time.Now().Add(time.Minute)
	check(os.Chtimes(dst, future, future))
	_, err = s.ScanRoots(ctx, "edit", quiet, nil, false)
	check(err)
	_, err = s.ScanRoots(ctx, RootLibrary, quiet, nil, false)
	check(err)
	verify := func(s *Store, expected string) {
		t.Helper()
		d, e := s.GetBook(ctx, id)
		check(e)
		if d.Progress == nil || d.Progress.Page != 2 || len(d.Segments) != 1 || d.Segments[0].ID != seg.ID {
			t.Fatalf("lost state: %+v", d)
		}
		var n int
		check(s.DB.QueryRow(`SELECT count(*) FROM books b JOIN group_members g ON b.id=g.book_id JOIN work_links l ON (l.a=b.id OR l.b=b.id) WHERE b.id=? AND b.root=? AND g.segment_id=?`, id, expected, seg.ID).Scan(&n))
		if n != 1 {
			t.Fatal("links or tags lost")
		}
		check(s.DB.QueryRow("SELECT count(*) FROM books WHERE rel_path=?", rel).Scan(&n))
		if n != 1 {
			t.Fatal("duplicate book")
		}
	}
	verify(s, "edit")
	old, err := Open(backup)
	check(err)
	defer old.Close()
	verify(&Store{DB: old, Root: root}, RootLibrary)
}
