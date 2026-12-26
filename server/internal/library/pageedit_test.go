package library

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// Freeze the pre-checkbox wire format and ordering from 2d1e305. Do not
// derive these fixtures from the current snapshot encoder or decoder.
type legacyPageSnapshot struct {
	Pages     string
	Chapters  string
	Tags      string
	Singles   string
	Progress  int
	Completed bool
	Updated   string
}

func legacySnapshot(t *testing.T, s *Store, id string) legacyPageSnapshot {
	t.Helper()
	var v legacyPageSnapshot
	err := s.DB.QueryRow(`SELECT
 (SELECT json_group_array(json_array(name,width,height) ORDER BY idx) FROM pages WHERE book_id=?1),
 (SELECT json_group_array(json_array(id,title,start_page,end_page,created_at,updated_at) ORDER BY id) FROM segments WHERE book_id=?1),
 (SELECT json_group_array(json_array(group_id,segment_id,position,origin) ORDER BY group_id,segment_id) FROM group_members WHERE book_id=?1 AND segment_id<>''),
 COALESCE((SELECT single_pages FROM book_settings WHERE book_id=?1),'[]'),
 COALESCE((SELECT page FROM progress WHERE book_id=?1),0),
 COALESCE((SELECT completed FROM progress WHERE book_id=?1),0),
 COALESCE((SELECT updated_at FROM progress WHERE book_id=?1),'')`, id).Scan(&v.Pages, &v.Chapters, &v.Tags, &v.Singles, &v.Progress, &v.Completed, &v.Updated)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestPageEdit(t *testing.T) {
	t.Parallel()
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
	check(s.SaveSettings(ctx, id, SettingsChange{SinglePages: &[]int{1, 4}}))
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
	before := legacySnapshot(t, s, id)
	assertRestored := func(want legacyPageSnapshot) {
		t.Helper()
		restored, err := os.ReadFile(path)
		check(err)
		if !bytes.Equal(original, restored) {
			t.Fatal("restored CBZ differs byte-for-byte")
		}
		got := legacySnapshot(t, s, id)
		// Restore writes a fresh progress timestamp, even when the page is unchanged.
		_, err = time.Parse(time.RFC3339Nano, got.Updated)
		check(err)
		got.Updated = want.Updated
		if current := state(); got != want || current.Depth != 0 || current.Count != 5 {
			t.Fatalf("restored state mismatch: got %+v, want %+v, state %+v", got, want, current)
		}
	}
	// The legacy snapshots have no Removed field. Reading further while the
	// chapter is deleted must map back via the stored first/last indices.
	check(run(action("delete", 1, 2)))
	edited := legacySnapshot(t, s, id)
	encode := func(v legacyPageSnapshot) string {
		b, err := json.Marshal(v)
		check(err)
		return string(b)
	}
	result, err := s.DB.Exec("UPDATE page_trash SET snapshot=?,edited=? WHERE book=? AND first_idx=1 AND last_idx=2", encode(before), encode(edited), id)
	check(err)
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		t.Fatalf("legacy fixture: %d rows, %v", n, err)
	}
	check(s.SaveProgress(ctx, id, 2, true, time.Now()))
	check(run(action("restore", 0, 0)))
	completed := before
	completed.Progress, completed.Completed = 4, true
	assertRestored(completed)
	check(s.SaveProgress(ctx, id, 3, false, time.Now()))

	// Every nonempty proper subset of the five-page fixture must round-trip.
	for mask := 1; mask < (1<<5)-1; mask++ {
		var pages []int
		for p := range 5 {
			if mask&(1<<p) != 0 {
				pages = append(pages, p)
			}
		}
		t.Logf("round-trip pages %v", pages)
		in := action("deleteSelected", pages[0], pages[len(pages)-1])
		in.Pages = pages
		check(run(in))
		if got := state(); got.Count != 5-len(pages) || got.Depth != 1 {
			t.Fatalf("after deleting %v: %+v", pages, got)
		}
		check(run(action("restore", 0, 0)))
		assertRestored(before)
	}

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
	afterReading := before
	afterReading.Progress = 1
	assertRestored(afterReading)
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
	assertRestored(before)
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
