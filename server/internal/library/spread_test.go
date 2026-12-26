package library

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

func spreadPages(kinds string) []spreadPage {
	size := map[rune]spreadPage{'T': {60, 90}, 'W': {120, 90}, 'U': {}}
	var out []spreadPage
	for _, k := range kinds {
		out = append(out, size[k])
	}
	return out
}

func TestBuildSpreadsLikeTheReader(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../../api/spread-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Pages string
		Shift       bool
		SinglePages []int
		Spreads     [][]int
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) == 0 {
		t.Fatal(err, len(cases))
	}
	for _, c := range cases {
		if got := buildSpreads(spreadPages(c.Pages), c.Shift, c.SinglePages); !slices.EqualFunc(got, c.Spreads, slices.Equal) {
			t.Errorf("%s: got %v, want %v", c.Name, got, c.Spreads)
		}
	}
}

func TestShiftAfterDelete(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, pages     string
		singles, remove []int
		want            bool
	}{
		{"page set apart removed", "TTTTTT", nil, []int{1}, false},
		{"page set apart and one of the next pair removed", "TTTTTTT", nil, []int{1, 2}, true},
		{"cover removed", "TTTTTT", nil, []int{0}, false},
		{"cover and page set apart removed", "TTTTTT", nil, []int{0, 1}, true},
		{"later page removed", "TTTTTT", nil, []int{4}, true},
		{"page beside the one set apart removed", "TTTTTT", nil, []int{2}, true},
		{"short run before a wide page loses its second page", "TTTWTTT", nil, []int{2}, false},
		{"single page before the shift removed", "TTTTTT", []int{1}, []int{1}, true},
		{"nothing left to pair", "TTT", nil, []int{1}, true},
	} {
		pages := spreadPages(c.pages)
		removes := func(p int) bool { return slices.Contains(c.remove, p) }
		boundary := make([]int, len(pages)+1)
		for i := range pages {
			boundary[i+1] = boundary[i]
			if !removes(i) {
				boundary[i+1]++
			}
		}
		var kept []int
		for _, p := range c.singles {
			if !removes(p) {
				kept = append(kept, boundary[p])
			}
		}
		if got := shiftAfterDelete(pages, c.singles, kept, boundary, removes); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

// Deleting the page set apart by the shift keeps the other pairs, and restoring it brings
// the shift back unless it was changed by hand in between.
func TestShiftSurvivesPageEdits(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	trash, err := os.MkdirTemp(t.TempDir(), "private")
	check(err)
	var pages []testcbz.Page
	for _, name := range []string{"1.png", "2.png", "3.png", "4.png", "5.png", "6.png"} {
		pages = append(pages, testcbz.Page{Name: name, Width: testcbz.PortraitW, Height: testcbz.PortraitH})
	}
	testcbz.Write(t, root+"/test.cbz", pages)
	s.Extra = []config.Mount{{ID: "extra", Name: "test", Path: root, PageEdit: true}}
	check(s.ConfigureMounts())
	check(s.Register(ctx, "extra", true))
	_, err = s.ScanRoots(ctx, "extra", quiet, nil, false)
	check(err)
	var id string
	check(s.DB.QueryRow("SELECT id FROM books WHERE root='extra'").Scan(&id))
	check(s.SaveProgress(ctx, id, 0, false, time.Now()))
	run := func(action string, page int) {
		t.Helper()
		st, err := s.PageEditState(ctx, id)
		check(err)
		check(s.EditPages(ctx, id, trash, PageAction{Action: action, Version: st.Version, First: page, Last: page}))
	}
	want := func(shift bool) {
		t.Helper()
		b, err := s.GetBook(ctx, id)
		check(err)
		if b.Settings.Shift != shift {
			t.Fatalf("shift is %v", b.Settings.Shift)
		}
	}
	set := func(shift bool) {
		t.Helper()
		check(s.SaveSettings(ctx, id, SettingsChange{Shift: &shift, SinglePages: &[]int{}}))
	}

	set(true)
	run("delete", 1)
	want(false)
	run("restore", 0)
	want(true)
	run("delete", 4)
	want(true)
	set(false) // changed by hand after the deletion
	run("restore", 0)
	want(false)

	// A deletion recorded before the shift was tracked leaves it alone.
	set(true)
	run("delete", 1)
	_, err = s.DB.Exec("UPDATE page_trash SET snapshot=json_remove(snapshot,'$.Shift'),edited=json_remove(edited,'$.Shift')")
	check(err)
	run("restore", 0)
	want(false)
}
