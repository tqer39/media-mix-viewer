package library

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

func TestPageSwapFailures(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	ctx := t.Context()
	root := t.TempDir()
	trash, err := os.MkdirTemp(t.TempDir(), "private")
	if err != nil {
		t.Fatal(err)
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	name := "dummy.cbz"
	path := filepath.Join(root, name)
	testcbz.Write(t, path, testcbz.Mixed())
	raw, err := os.ReadFile(path)
	check(err)
	s.Extra = []config.Mount{{ID: "page-edit", Name: "Dummy", Path: root, PageEdit: true}}
	check(s.ConfigureMounts())
	check(s.Register(ctx, "page-edit", true))
	_, err = s.ScanRoots(ctx, "page-edit", quiet, nil, false)
	check(err)
	id := ID("book", "page-edit", name)
	dir, err := os.OpenRoot(root)
	check(err)
	defer func() { _ = dir.Close() }()
	oldID, err := entryID(dir, name)
	check(err)
	// Interrupt after the file swap but before the SQLite commit.
	check(dir.Rename(name, "witness.old"))
	check(dir.WriteFile(name, []byte("replacement"), 0600))
	newID, err := entryID(dir, name)
	check(err)
	_, err = s.DB.Exec("INSERT INTO page_swap VALUES(?,?,?,?,0)", id, "witness.old", oldID, newID)
	check(err)
	check(s.RecoverPageSwaps(ctx))
	check(s.RecoverPageSwaps(ctx))
	_, _, err = stageFile(dir, "partial", func(f *os.File) error {
		if _, e := f.Write([]byte("partial")); e != nil {
			return e
		}
		return syscall.ENOSPC
	})
	if !errors.Is(err, syscall.ENOSPC) {
		t.Fatal(err)
	}
	if _, err = dir.Stat("partial"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial remained")
	}
	state, err := s.PageEditState(ctx, id)
	check(err)
	in := PageAction{Action: "delete", Version: state.Version, First: 0, Last: 1}
	if s.EditPages(ctx, id, filepath.Join(trash, "missing"), in) == nil {
		t.Fatal("missing trash")
	}
	if err = dir.Link(name, "other"); err == nil {
		if s.EditPages(ctx, id, trash, in) == nil {
			t.Fatal("hardlink")
		}
		check(dir.Remove("other"))
	}
	got, err := os.ReadFile(path)
	check(err)
	if !bytes.Equal(raw, got) {
		t.Fatal("lost original")
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Go(func() { results <- s.EditPages(ctx, id, trash, in) })
	}
	wg.Wait()
	first, second := <-results, <-results
	if (first == nil) == (second == nil) {
		t.Fatal("expected exactly one commit")
	}
	top, err := s.latestEdit(id)
	check(err)
	tr, err := os.OpenRoot(trash)
	check(err)
	defer func() { _ = tr.Close() }()
	check(tr.WriteFile(top.token+".original", []byte("corrupt"), 0600))
	state, err = s.PageEditState(ctx, id)
	check(err)
	if s.EditPages(ctx, id, trash, PageAction{Action: "restore", Version: state.Version}) == nil {
		t.Fatal("corrupt backup accepted")
	}
	d, err := s.GetBook(ctx, id)
	check(err)
	if d.PageCount != 3 || state.Depth != 1 {
		t.Fatal("corrupt restore changed book")
	}
}
