package httpapi

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func TestSources(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(s *config.Settings) { s.AdminToken = "admin-fixture" })
	series := decodeJSON[[]library.SeriesSummary](t, h.do("GET", "/api/v1/series", nil))
	books := decodeJSON[library.SeriesDetail](t, h.do("GET", "/api/v1/series/"+series[0].ID, nil)).Books
	base := "/api/v1/admin/works/" + books[0].ID + "/sources"
	list := func() []library.Source {
		return decodeJSON[struct{ Sources []library.Source }](t, h.do("GET", "/api/v1/works/"+books[0].ID+"/links", nil)).Sources
	}
	check := func(method, path, value string, status int) {
		t.Helper()
		if got := h.do(method, path, map[string]string{"url": value}); got.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, got.Code, got.Body)
		}
	}
	const valid = "https://example.org/"
	h.auth = "admin-fixture"
	for _, bad := range []string{"", "//example.org", "javascript:alert(1)", "data:text/plain,x", "file:///tmp", "https://user:pw@example.org", "https://@example.org", "https://:80", "https://example.org:65536", "https://example.org\\@evil.example", "https://bad host", "https://256.1.1.1/", "https://example.org</", "https://example.123/", "https://192.168.0.999/", "https://example.org:80:90/"} {
		check("POST", base, bad, 400)
	}
	check("POST", base, valid, 204)
	check("POST", base, "HTTPS://EXAMPLE.ORG:443", 400)
	check("POST", base, "http://example.org/b", 204)
	h.auth = token
	got := list()
	if len(got) != 2 || got[0].URL != valid {
		t.Fatal(got)
	}
	item := base + "/" + got[0].ID
	check("POST", base, valid, 403)
	check("PUT", item, valid, 403)
	check("DELETE", item, "", 403)
	h.auth = "admin-fixture"
	check("DELETE", "/api/v1/admin/works/"+books[1].ID+"/sources/"+got[0].ID, "", 404)
	check("PUT", item, got[1].URL, 400)
	check("PUT", item, valid+"changed", 204)
	if list()[0].URL != valid+"changed" {
		t.Fatal(list())
	}
	check("DELETE", item, "", 204)
	check("PUT", item, valid, 404)
	if len(list()) != 1 {
		t.Fatal(list())
	}
}

func TestWorkLinks(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(s *config.Settings) { s.AdminToken = "admin-fixture" })
	series := decodeJSON[[]library.SeriesSummary](t, h.do("GET", "/api/v1/series", nil))
	books := decodeJSON[library.SeriesDetail](t, h.do("GET", "/api/v1/series/"+series[0].ID, nil)).Books
	a, b := books[0].ID, books[1].ID
	links := func(id string) string { return "/api/v1/works/" + id + "/links" }
	ab, ba := links(a)+"/"+b, links(b)+"/"+a
	h.auth = token
	if h.do("PUT", ab, nil).Code != 403 || h.do("DELETE", ba, nil).Code != 403 {
		t.Fatal("reader edit")
	}
	h.auth = "admin-fixture"
	if h.do("PUT", links(a)+"/"+a, nil).Code != 400 {
		t.Fatal("self")
	}
	if h.do("PUT", ab, nil).Code != 204 || h.do("PUT", ba, nil).Code != 204 {
		t.Fatal("link")
	}
	h.auth = token
	type result struct {
		Admin bool
		Works []struct{ ID string }
	}
	got := decodeJSON[result](t, h.do("GET", links(b), nil))
	if got.Admin || len(got.Works) != 1 || got.Works[0].ID != a {
		t.Fatal(got)
	}
	h.auth = "admin-fixture"
	if h.do("DELETE", ba, nil).Code != 204 || len(decodeJSON[result](t, h.do("GET", links(a), nil)).Works) != 0 {
		t.Fatal("unlink")
	}
}

func TestLinkedWorkDisplayNames(t *testing.T) {
	t.Parallel()
	var mounts []config.Mount
	for _, id := range []string{"one", "two", "three"} {
		root := t.TempDir()
		folder := filepath.Join(root, "Match")
		if err := os.Mkdir(folder, 0700); err != nil {
			t.Fatal(err)
		}
		kind, ext := "audio", ".wav"
		if id == "three" {
			kind, ext = "video", ".webm"
		}
		if err := os.WriteFile(filepath.Join(folder, "clip"+ext), nil, 0600); err != nil {
			t.Fatal(err)
		}
		mounts = append(mounts, config.Mount{ID: "private-" + id, Kind: kind, Name: "Shelf " + id, Path: root})
	}
	admin := strings.Repeat("x", 24)
	h := newHarnessWithLog(t, func(s *config.Settings) { s.Mounts = mounts; s.AdminToken = admin }, io.Discard, func(root string) {
		testcbz.Write(t, filepath.Join(root, "parent", "series-b", "vol 1.cbz"), testcbz.Mixed()[:1])
	})
	for _, m := range mounts {
		if err := h.srv.Store.Register(t.Context(), m.ID, true); err != nil {
			t.Fatal(err)
		}
		if _, err := h.srv.Store.ScanRoots(t.Context(), m.ID, h.srv.Log, nil, false); err != nil {
			t.Fatal(err)
		}
	}
	base := "/api/v1/works/" + library.ID("book", library.RootLibrary, "series-a/vol 2.cbz")
	check := func(path string, adminView bool) []map[string]string {
		t.Helper()
		h.auth = token
		if adminView {
			h.auth = admin
		}
		rec := h.do("GET", base+path, nil)
		for _, bad := range []string{"private-", "parent", "clip.", "tracks", "writable", "freeBytes", "identity", admin, filepath.Base(filepath.Dir(mounts[0].Path))} {
			if strings.Contains(rec.Body.String(), bad) {
				t.Fatalf("unexpected metadata %q", bad)
			}
		}
		var works []map[string]string
		if path == "/links" {
			works = decodeJSON[struct{ Works []map[string]string }](t, rec).Works
		} else {
			works = decodeJSON[[]map[string]string](t, rec)
		}
		counts := map[string]int{}
		for _, w := range works {
			if (w["mountName"] != "") != adminView || (!adminView && strings.Contains(rec.Body.String(), "Shelf ")) {
				t.Fatal(w)
			}
			if w["kind"] == "manga" {
				if w["title"] != "vol 1" {
					t.Fatal(w)
				}
				counts[w["seriesTitle"]]++
			} else {
				if w["title"] != "Match" || w["seriesTitle"] != "" {
					t.Fatal(w)
				}
				counts[w["kind"]]++
			}
		}
		if counts["series-a"] != 1 || counts["series-b"] != 1 || counts["audio"] != 2 || counts["video"] != 1 {
			t.Fatal(counts)
		}
		return works
	}
	for _, auth := range []string{token, admin} {
		h.auth = auth
		for q, n := range map[string]int{"SERIES-B": 1, "parent": 0} {
			matches := decodeJSON[[]library.LinkedWork](t, h.do("GET", base+"/candidates?q="+q, nil))
			if len(matches) != n || n == 1 && matches[0].SeriesTitle != "series-b" {
				t.Fatal(q, matches)
			}
		}
	}
	check("/candidates", false)
	for _, w := range check("/candidates", true) {
		if h.do("PUT", base+"/links/"+w["id"], nil).Code != 204 {
			t.Fatal("link")
		}
	}
	check("/links", false)
	check("/links", true)
}

func TestPublicMediaTitles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, dir := range []string{".", "PrivateParent/vol 1", "OtherParent/vol 1", "AAA"} {
		folder := filepath.Join(root, dir)
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "clip.wav"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	admin := strings.Repeat("x", 24)
	h := newHarness(t, func(s *config.Settings) {
		s.AdminToken = admin
		s.Mounts = []config.Mount{{ID: "one", Name: "Shelf one", Kind: "audio", Path: root}}
	})
	store := h.srv.Store
	if err := store.Register(t.Context(), "one", true); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ScanRoots(t.Context(), "one", h.srv.Log, nil, false); err != nil {
		t.Fatal(err)
	}
	search := "/api/v1/works/" + library.ID("book", library.RootLibrary, "series-a/vol 1.cbz") + "/candidates?kind=audio"
	links := "/api/v1/works/" + library.ID("book", library.RootLibrary, "series-a/vol 2.cbz") + "/links"
	h.auth = admin
	original := decodeJSON[[]library.Work](t, h.do("GET", mediaPath, nil))
	if len(original) != 4 {
		t.Fatal(original)
	}
	for _, w := range original {
		if h.do("PUT", links+"/"+w.ID, nil).Code != 204 {
			t.Fatal("link")
		}
		h.do("PUT", mediaPath+"/"+w.ID+"/position", map[string]any{"trackId": w.Tracks[0].ID, "seconds": 7, "base": "", "revision": strings.Repeat("a", 32) + ":000000000001"})
	}
	check := func() {
		t.Helper()
		for _, auth := range []string{token, admin} {
			h.auth = auth
			works := decodeJSON[[]library.Work](t, h.do("GET", mediaPath, nil))
			candidates := decodeJSON[[]library.LinkedWork](t, h.do("GET", search, nil))
			linked := decodeJSON[struct{ Works []library.LinkedWork }](t, h.do("GET", links, nil)).Works
			if len(works) != 4 || len(linked) != 4 || len(candidates) != 4 || candidates[0].Title != "vol 1" || candidates[1].Title != "vol 1" {
				t.Fatal(works, linked, candidates)
			}
			for i, title := range []string{"AAA", "vol 1", "vol 1", "直下の作品"} {
				id := original[i].ID
				base := mediaPath + "/" + id
				detail := decodeJSON[library.Work](t, h.do("GET", base, nil))
				if works[i].ID != id || works[i].Title != title || detail.ID != id || detail.Title != title || linked[i].ID != id || linked[i].Title != title {
					t.Fatal(works[i], detail, linked[i])
				}
				pos := decodeJSON[map[string]any](t, h.do("GET", base+"/position", nil))
				if pos["trackId"] != original[i].Tracks[0].ID || pos["seconds"] != float64(7) {
					t.Fatal(pos)
				}
			}
			for _, route := range []string{search, links, mediaPath} {
				body := h.do("GET", route, nil).Body.String()
				if strings.Contains(body, "Parent") || strings.Contains(body, "Shelf one") != (auth == admin && route != mediaPath) {
					t.Fatal(body)
				}
			}
			for q, n := range map[string]int{"Shelf": 0, "Parent": 0, "vol": 2, "直下": 1} {
				if got := decodeJSON[[]library.LinkedWork](t, h.do("GET", search+"&q="+q, nil)); len(got) != n {
					t.Fatal(q, got)
				}
			}
		}
	}
	check()
	// Reopen pre-fix data without scanning or rewriting the stored titles.
	var file string
	if err := store.DB.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&file); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DB.Exec("UPDATE playback SET title=CASE WHEN folder='.' THEN 'Shelf one' ELSE folder END"); err != nil {
		t.Fatal(err)
	}
	if err := store.DB.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := library.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h.srv.Store.DB = db
	check()
}
