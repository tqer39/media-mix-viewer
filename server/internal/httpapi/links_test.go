package httpapi

import (
	"testing"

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
