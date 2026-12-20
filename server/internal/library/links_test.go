package library

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
)

func TestLinkCandidates(t *testing.T) {
	s, _ := setup(t)
	scan(t, s)
	ctx := t.Context()
	a := ID("book", RootLibrary, "loose.cbz")
	b := ID("book", RootLibrary, "series-a/vol 2.cbz")
	tag, err := s.SaveGroup(ctx, Group{Kind: "tag", Name: "Sample"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{a, b} {
		if err := s.EditMember(ctx, tag.ID, MemberEdit{BookID: id, Action: "add"}); err != nil {
			t.Fatal(err)
		}
	}
	for q, n := range map[string]int{"": 2, "SAMP": 1} {
		candidates, err := s.Links(ctx, a, true, q, "manga")
		if err != nil || len(candidates) != n || candidates[0].ID != b {
			t.Fatal(candidates, err)
		}
	}
	if err := s.EditLink(ctx, a, b, true); err != nil {
		t.Fatal(err)
	}
	if candidates, err := s.Links(ctx, a, true, "sample", ""); err != nil || len(candidates) != 0 {
		t.Fatal(candidates, err)
	}
}

func TestLinkVisibility(t *testing.T) {
	s, _ := setup(t)
	scan(t, s)
	ctx := t.Context()
	root := filepath.Join(t.TempDir(), "audio")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "example.wav"), []byte{1}, 0600); err != nil {
		t.Fatal(err)
	}
	s.Extra = []config.Mount{{ID: "test", Name: "Sample", Kind: "audio", Path: root}}
	if err := s.ConfigureMounts(); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(ctx, "test", true); err != nil {
		t.Fatal(err)
	}
	refresh := func() error { _, err := s.ScanRoots(ctx, "test", quiet, func(ScanResult) {}, false); return err }
	if err := refresh(); err != nil {
		t.Fatal(err)
	}
	book := ID("book", RootLibrary, "loose.cbz")
	candidates, err := s.Links(ctx, book, true, "amp", "audio")
	if err != nil || len(candidates) != 1 {
		t.Fatal(candidates, err)
	}
	media := candidates[0].ID
	if err := s.EditLink(ctx, book, media, true); err != nil {
		t.Fatal(err)
	}
	check := func(want int) {
		t.Helper()
		works, err := s.Links(ctx, book, false, "", "")
		if err != nil || len(works) != want {
			t.Fatal(works, err)
		}
		b, err := s.GetBook(ctx, book)
		if err != nil || b.Linked != (want > 0) {
			t.Fatal("marker", err)
		}
	}
	check(1)
	if err := os.Rename(root, root+"-away"); err != nil {
		t.Fatal(err)
	}
	if refresh() == nil {
		t.Fatal("missing root")
	}
	check(0)
	if err := os.Rename(root+"-away", root); err != nil {
		t.Fatal(err)
	}
	if err := refresh(); err != nil {
		t.Fatal(err)
	}
	check(1)
	if _, err := s.DB.Exec("DELETE FROM playback WHERE id=?", media); err != nil {
		t.Fatal(err)
	}
	if err := refresh(); err != nil {
		t.Fatal(err)
	}
	check(0)
}
