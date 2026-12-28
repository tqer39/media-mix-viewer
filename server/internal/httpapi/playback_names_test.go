package httpapi

import (
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

// The list, a single work and the linking screen show one name. It is worked
// out for the answer: the catalogue, the IDs, the position, the tags and the
// links stay as they are. All names and numbers are invented.
func TestVideoNames(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, name := range []string{
		"PrivateParent/ABC123/ABC-123 架空の題名 前編.mp4",
		"PrivateParent/ABC123/ABC-123 架空の題名 後編.mp4",
		"DEF-456/def456.mp4",
		"DEF-456/def456 1080p.mkv",
		"GHI-789 架空の旅/GHI-789.wmv",
		"架空の全集/JKL-012.mp4",
		"架空の全集/MNO-034.mp4",
		"abc00987/abc00987.mp4",
		"架空の音/01 ABC-555.mp3",
		"架空の棚/PQR-123-1.mp4",
		"架空の棚/PQR-0123-2.mp4",
		"STU-222/前編.mp4",
		"YZA-444/星の旅 1080p.mp4",
		"BCD-555 月の海/BCD-555 UC.mp4",
		"EFG-666 月の海/Full HD.mp4",
		"架空の箱/1abc00123-cd1.mp4",
		"架空の箱/2abc00123-cd2.mp4",
		"VWX-333/1 音.mp3",
		"VWX-333/後編.mp4",
		"VWX-333/前編.mp4",
	} {
		file := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	admin := strings.Repeat("x", 24)
	h := newHarness(t, func(s *config.Settings) {
		s.AdminToken = admin
		s.Mounts = []config.Mount{{ID: "clips", Name: "PrivateMount", Kind: "video", Path: root}}
	})
	store := h.srv.Store
	if err := store.Register(t.Context(), "clips", true); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ScanRoots(t.Context(), "clips", h.srv.Log, nil, false); err != nil {
		t.Fatal(err)
	}
	stored := func() string {
		t.Helper()
		var all string
		if err := store.DB.QueryRow(`SELECT (SELECT group_concat(id||folder||title||tracks,'|') FROM (SELECT * FROM playback ORDER BY id))
 ||(SELECT coalesce(group_concat(work||track||seconds||revision,'|'),'') FROM playback_position)
 ||(SELECT coalesce(group_concat(group_id||book_id,'|'),'') FROM group_members)
 ||(SELECT coalesce(group_concat(a||b,'|'),'') FROM work_links)`).Scan(&all); err != nil {
			t.Fatal(err)
		}
		return all
	}
	list := func() map[string]library.Work {
		t.Helper()
		out := map[string]library.Work{}
		for _, w := range decodeJSON[[]library.Work](t, h.do("GET", mediaPath, nil)) {
			one := decodeJSON[library.Work](t, h.do("GET", mediaPath+"/"+w.ID, nil))
			if one.DisplayTitle != w.DisplayTitle || one.Code != w.Code || len(one.Tags) != len(w.Tags) {
				t.Fatalf("one work differs from the list: %+v, %+v", one, w)
			}
			out[w.Title] = w
		}
		return out
	}

	h.auth = admin
	works := list()
	first := works["ABC123"]
	tag := decodeJSON[map[string]any](t, h.do("POST", "/api/v1/groups", map[string]string{"name": "架空の札", "kind": "tag"}))["id"].(string)
	if h.do("PUT", "/api/v1/groups/"+tag+"/books", map[string]string{"action": "add", "bookId": first.ID}).Code != 204 {
		t.Fatal("tag")
	}
	book := library.ID("book", library.RootLibrary, "series-a/vol 1.cbz")
	if h.do("PUT", "/api/v1/works/"+book+"/links/"+first.ID, nil).Code != 204 {
		t.Fatal("link")
	}
	h.do("PUT", mediaPath+"/"+first.ID+"/position", map[string]any{"trackId": first.Tracks[1].ID, "seconds": 7, "base": "", "revision": strings.Repeat("a", 32) + ":000000000001"})
	before := stored()

	h.auth = token
	works = list()
	for folder, want := range map[string]struct {
		title, source, code, parts string
		tracks                     []string
	}{
		"ABC123":       {"架空の題名", "filename", "ABC-123", "split", []string{"ABC-123 架空の題名 前編.mp4", "ABC-123 架空の題名 後編.mp4"}},
		"DEF-456":      {"DEF-456", "filename", "DEF-456", "editions", []string{"def456.mp4", "def456 1080p.mkv"}},
		"GHI-789 架空の旅": {"架空の旅", "folder", "GHI-789", "", []string{"GHI-789.wmv"}},
		"架空の全集":        {"架空の全集", "path", "", "", []string{"JKL-012.mp4", "MNO-034.mp4"}},
		"abc00987":     {"abc00987", "path", "", "", []string{"abc00987.mp4"}},
		"架空の音":         {"架空の音", "path", "", "", []string{"01 ABC-555.mp3"}},
		"架空の棚":         {"架空の棚", "path", "", "", []string{"PQR-123-1.mp4", "PQR-0123-2.mp4"}},
		"STU-222":      {"STU-222", "filename", "STU-222", "gap", []string{"前編.mp4"}},
		"YZA-444":      {"星の旅", "filename", "YZA-444", "", []string{"星の旅 1080p.mp4"}},
		"BCD-555 月の海":  {"月の海", "folder", "BCD-555", "", []string{"BCD-555 UC.mp4"}},
		"EFG-666 月の海":  {"月の海", "folder", "EFG-666", "", []string{"Full HD.mp4"}},
		"架空の箱":         {"架空の箱", "path", "", "", []string{"1abc00123-cd1.mp4", "2abc00123-cd2.mp4"}},
		// With sound in the folder the files stay in the order of their names.
		"VWX-333": {"VWX-333", "filename", "VWX-333", "split", []string{"1 音.mp3", "前編.mp4", "後編.mp4"}},
	} {
		w := works[folder]
		state := ""
		if w.Parts != nil {
			state = w.Parts.State
			if w.Parts.Count != len(slices.DeleteFunc(slices.Clone(want.tracks), func(n string) bool { return strings.HasSuffix(n, ".mp3") })) {
				t.Errorf("%s: %+v", folder, w.Parts)
			}
		}
		var tracks []string
		for _, track := range w.Tracks {
			tracks = append(tracks, track.Name)
		}
		if w.DisplayTitle != want.title || string(w.DisplaySource) != want.source || w.Code != want.code || state != want.parts || !slices.Equal(tracks, want.tracks) {
			t.Errorf("%s: %+v %v", folder, w, state)
		}
	}
	if several := works["架空の全集"].Tracks; several[0].Code != "JKL-012" || several[1].Code != "MNO-034" {
		t.Errorf("numbers in one folder: %+v", several)
	}
	if two := works["架空の棚"].Tracks; two[0].Code != "PQR-123" || two[1].Code != "PQR-0123" {
		t.Errorf("zeros are part of a number: %+v", two)
	}
	if tags := works["ABC123"].Tags; len(tags) != 1 || tags[0].Name != "架空の札" || tags[0].ID != tag {
		t.Errorf("tags: %+v", tags)
	}

	// The linking screen finds and shows the same names.
	other := library.ID("book", library.RootLibrary, "series-a/vol 2.cbz")
	for q, want := range map[string]string{"abc123": "架空の題名", "ABC-123": "架空の題名", "架空の題名": "架空の題名", "架空の題名 後編": "架空の題名", "ghi 789": "架空の旅", "mno034": "架空の全集", "ABC-555": "", "Parent": "", "-": ""} {
		got := decodeJSON[[]library.LinkedWork](t, h.do("GET", "/api/v1/works/"+other+"/candidates?kind=video&q="+url.QueryEscape(q), nil))
		if want == "" && q != "-" && len(got) != 0 || want != "" && (len(got) != 1 || got[0].DisplayTitle != want) {
			t.Errorf("%q: %+v", q, got)
		}
	}
	links := decodeJSON[struct{ Works []library.LinkedWork }](t, h.do("GET", "/api/v1/works/"+book+"/links", nil)).Works
	if len(links) != 1 || links[0].DisplayTitle != "架空の題名" || links[0].Code != "ABC-123" || links[0].Title != "ABC123" {
		t.Errorf("links: %+v", links)
	}
	for _, path := range []string{mediaPath, "/api/v1/works/" + other + "/candidates"} {
		if body := h.do("GET", path, nil).Body.String(); strings.Contains(body, "Private") {
			t.Errorf("%s shows a parent folder or the mount", path)
		}
	}
	if after := stored(); after != before {
		t.Errorf("reading changed the catalogue:\n%s\n%s", before, after)
	}

	// A title written by hand wins everywhere, survives a scan and can be dropped.
	h.auth = admin
	edit := "/api/v1/admin/works/" + first.ID + "/metadata"
	if h.do("PUT", edit, map[string]any{"title": "手で直した題名"}).Code != 200 {
		t.Fatal("edit")
	}
	if _, err := store.ScanRoots(t.Context(), "clips", h.srv.Log, nil, false); err != nil {
		t.Fatal(err)
	}
	if after := stored(); after != before {
		t.Errorf("a title or a scan changed the catalogue:\n%s\n%s", before, after)
	}
	h.auth = token
	w := list()["ABC123"]
	links = decodeJSON[struct{ Works []library.LinkedWork }](t, h.do("GET", "/api/v1/works/"+book+"/links", nil)).Works
	if w.ID != first.ID || w.DisplayTitle != "手で直した題名" || w.DisplaySource != "manual" || w.Code != "ABC-123" || links[0].DisplayTitle != "手で直した題名" {
		t.Errorf("by hand: %+v %+v", w, links)
	}
	h.auth = admin
	if h.do("PUT", edit, map[string]any{"title": nil}).Code != 200 {
		t.Fatal("reset")
	}
	if w := list()["ABC123"]; w.DisplayTitle != "架空の題名" {
		t.Errorf("after the reset: %+v", w)
	}
}
