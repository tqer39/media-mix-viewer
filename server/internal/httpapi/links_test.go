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

func TestWorkLinks(t *testing.T) {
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
	check("/candidates", false)
	for _, w := range check("/candidates", true) {
		if h.do("PUT", base+"/links/"+w["id"], nil).Code != 204 {
			t.Fatal("link")
		}
	}
	check("/links", false)
	check("/links", true)
}
