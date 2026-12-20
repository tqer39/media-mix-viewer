package library

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

func TestPageEdit(t *testing.T) {
	s, _ := setup(t)
	ctx := t.Context()
	root := t.TempDir()
	trash, err := os.MkdirTemp(t.TempDir(), "private")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "test.cbz")
	testcbz.Write(t, path, testcbz.Mixed())
	original, err := os.ReadFile(path)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(err)
	s.Extra = []config.Mount{{ID: "extra", Name: "test", Path: root, PageEdit: true}}
	check(s.ConfigureMounts())
	check(s.Register(ctx, "extra", true))
	_, err = s.ScanRoots(ctx, "extra", quiet, nil, false)
	check(err)
	var id string
	check(s.DB.QueryRow("SELECT id FROM books WHERE root='extra'").Scan(&id))
	check(s.SaveProgress(ctx, id, 3, false, time.Now()))
	check(s.SaveSettings(ctx, id, BookSettings{SinglePages: []int{1, 4}}))
	seg, err := s.CreateSegment(ctx, id, SegmentInput{Title: "chapter", StartPage: 1, EndPage: 2}, time.Now())
	check(err)
	_, err = s.DB.Exec("INSERT INTO library_groups(id,kind,name) VALUES('g','tag','test');")
	check(err)
	_, err = s.DB.Exec("INSERT INTO group_members(group_id,book_id,segment_id) VALUES('g',?,?)", id, seg.ID)
	check(err)
	state := func() EditState { v, e := s.PageEditState(ctx, id); check(e); return v }
	action := func(op string, a, b int) PageAction {
		return PageAction{Action: op, Version: state().Version, First: a, Last: b}
	}
	run := func(in PageAction) error { return s.EditPages(ctx, id, trash, in) }
	selected := action("deleteSelected", 0, 4)
	for _, pages := range [][]int{nil, {}, {0, 0, 4}, {0, 1, 2, 3, 4}, {0, 3, 2, 4}, {0, 5}} {
		selected.Pages = pages
		if run(selected) == nil {
			t.Fatalf("accepted invalid selection %v", pages)
		}
	}
	selected.Pages = []int{0, 2, 4}
	check(run(selected))
	sparse, err := s.GetBook(ctx, id)
	check(err)
	if sparse.PageCount != 2 || sparse.Progress.Page != 1 || len(sparse.Segments) != 1 || sparse.Segments[0].StartPage != 0 || sparse.Segments[0].EndPage != 0 || len(sparse.Settings.SinglePages) != 1 || sparse.Settings.SinglePages[0] != 0 {
		t.Fatalf("sparse deletion %+v", sparse)
	}
	check(s.SaveProgress(ctx, id, 0, false, time.Now()))
	check(run(action("restore", 0, 0)))
	undone, err := s.GetBook(ctx, id)
	check(err)
	if undone.PageCount != 5 || undone.Progress.Page != 1 || state().Depth != 0 {
		t.Fatalf("sparse restore %+v", undone)
	}
	check(s.SaveProgress(ctx, id, 3, false, time.Now()))
	stale := action("delete", 1, 2)
	if run(action("delete", 0, 4)) == nil {
		t.Fatal("removed every page")
	}
	check(run(stale))
	if run(stale) == nil {
		t.Fatal("stale version accepted")
	}
	d, err := s.GetBook(ctx, id)
	check(err)
	if d.PageCount != 3 || len(d.Segments) != 0 || d.Progress.Page != 1 || len(d.Settings.SinglePages) != 1 || d.Settings.SinglePages[0] != 2 {
		t.Fatalf("after delete %+v", d)
	}
	check(run(action("delete", 0, 0)))
	check(run(action("restore", 0, 0)))
	check(run(action("restore", 0, 0)))
	restored, err := os.ReadFile(path)
	check(err)
	if !bytes.Equal(original, restored) {
		t.Fatal("archive differs")
	}
	d, err = s.GetBook(ctx, id)
	check(err)
	if len(d.Segments) != 1 || d.Segments[0].ID != seg.ID || d.Progress.Page != 3 || len(d.Settings.SinglePages) != 2 {
		t.Fatalf("after restore %+v", d)
	}
	var n int
	check(s.DB.QueryRow("SELECT count(*) FROM group_members WHERE segment_id=?", seg.ID).Scan(&n))
	if n != 1 {
		t.Fatal("lost tag")
	}
	check(run(action("delete", 4, 4)))
	if runtime.GOOS == "windows" {
		item, err := s.latestEdit(id)
		check(err)
		src := filepath.Join(trash, item.token+".original")
		discard := src + ".discard"
		req := action("empty", 0, 0)
		lock, err := os.Open(src)
		check(err)
		if run(req) == nil {
			t.Fatal("expected sharing violation")
		}
		check(lock.Close())
		if state().Depth != 1 {
			t.Error("lost pending purge")
		}
		check(os.Rename(src, discard))
		lock, err = os.Open(discard)
		check(err)
		if run(req) == nil {
			t.Fatal("locked discard reported success")
		}
		check(lock.Close())
		check(run(req))
		check(s.RecoverPageSwaps(ctx))
		check(run(req))
		if _, err = os.Stat(discard); !os.IsNotExist(err) {
			t.Error("discard left after restart")
		}
	} else {
		check(run(action("empty", 0, 0)))
	}
	if state().Depth != 0 || run(action("restore", 0, 0)) == nil {
		t.Fatal("empty")
	}
	s.Extra[0].PageEdit = false
	if run(stale) == nil {
		t.Fatal("readonly")
	}
}
