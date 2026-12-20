package httpapi

import (
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func TestGroups(t *testing.T) {
	h := newHarness(t, func(s *config.Settings) { s.AdminToken = "admin-fixture" })
	series := decodeJSON[[]library.SeriesSummary](t, h.do("GET", "/api/v1/series", nil))
	books := decodeJSON[library.SeriesDetail](t, h.do("GET", "/api/v1/series/"+series[0].ID, nil)).Books
	base := "/api/v1/groups"
	book := "/api/v1/books/" + books[0].ID
	seg := decodeJSON[library.Segment](t, h.do("POST", book+"/segments", map[string]any{"title": "Part", "startPage": 0, "endPage": 1}))
	for _, kind := range []string{"tag", "collection"} {
		input := map[string]string{"name": "Sample", "kind": kind}
		h.auth = token
		if h.do("POST", base, input).Code != 403 {
			t.Fatal("reader write")
		}
		h.auth = "admin-fixture"
		id := decodeJSON[map[string]any](t, h.do("POST", base, input))["id"].(string)
		path := base + "/" + id
		if h.do("PUT", path, map[string]string{"name": "New"}).Code != 204 || len(decodeJSON[[]any](t, h.do("GET", base, nil))) != 1 {
			t.Fatal("rename")
		}
		change := func(action string, i int, segment string) {
			if r := h.do("PUT", path+"/books", map[string]string{"action": action, "bookId": books[i].ID, "segmentId": segment}); r.Code != 204 {
				t.Fatal(r.Body.String())
			}
		}
		list := func() []library.BookSummary {
			return decodeJSON[[]library.BookSummary](t, h.do("GET", path+"/books", nil))
		}
		change("add", 0, "")
		if kind == "tag" {
			change("add", 0, seg.ID)
			change("remove", 0, "")
			if len(list()) != 1 || len(decodeJSON[[]any](t, h.do("GET", book+"/groups", nil))) != 1 {
				t.Fatal("segment filter")
			}
			h.do("DELETE", book+"/segments/"+seg.ID, nil)
			if len(list()) != 0 {
				t.Fatal("stale tag")
			}
		} else {
			change("add", 1, "")
			change("up", 1, "")
			if list()[0].ID != books[1].ID {
				t.Fatal("order")
			}
			change("remove", 1, "")
			if len(list()) != 1 {
				t.Fatal("remove")
			}
		}
		if h.do("DELETE", path, nil).Code != 204 {
			t.Fatal("delete")
		}
	}
}
