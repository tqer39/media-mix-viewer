package httpapi

import (
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func TestGroups(t *testing.T) {
	t.Parallel()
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

func TestSplitPreservesOriginalTags(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(s *config.Settings) { s.AdminToken = "admin-fixture" })
	series := decodeJSON[[]library.SeriesSummary](t, h.do("GET", "/api/v1/series", nil))
	b := decodeJSON[library.SeriesDetail](t, h.do("GET", "/api/v1/series/"+series[0].ID, nil)).Books[0]
	book := "/api/v1/books/" + b.ID
	original := map[string]any{"title": "A", "startPage": 0, "endPage": 2}
	g := decodeJSON[library.Segment](t, h.do("POST", book+"/segments", original))
	h.auth = "admin-fixture"
	group := decodeJSON[map[string]any](t, h.do("POST", "/api/v1/groups", map[string]string{"name": "Example", "kind": "tag"}))["id"].(string)
	if rec := h.do("PUT", "/api/v1/groups/"+group+"/books", map[string]string{"action": "add", "bookId": b.ID, "segmentId": g.ID}); rec.Code != 204 {
		t.Fatal(rec.Body.String())
	}
	h.auth = token
	path := book + "/segments/" + g.ID + "/split"
	input := map[string]any{"title": "B", "expected": original}
	input["splitPage"] = 3
	if rec := h.do("POST", path, input); rec.Code != 400 {
		t.Fatalf("past end: %d", rec.Code)
	}
	input["splitPage"] = 1
	parts := decodeJSON[[]library.Segment](t, h.do("POST", path, input))
	if len(parts) != 2 || parts[0].ID != g.ID || parts[0].EndPage != 0 || parts[1].StartPage != 1 || parts[1].EndPage != 2 || parts[1].ID == g.ID {
		t.Fatalf("split: %+v", parts)
	}
	if rec := h.do("POST", path, input); rec.Code != 409 {
		t.Fatalf("stale split: %d", rec.Code)
	}
	input["expected"] = map[string]any{"title": "A", "startPage": 0, "endPage": 0}
	if rec := h.do("POST", path, input); rec.Code != 400 {
		t.Fatalf("single page split: %d", rec.Code)
	}
	members := decodeJSON[[]library.Membership](t, h.do("GET", book+"/groups", nil))
	if len(members) != 1 || members[0].GroupID != group || members[0].SegmentID != g.ID {
		t.Fatalf("tags: %+v", members)
	}
	reread := decodeJSON[[]library.Segment](t, h.do("GET", book+"/segments", nil))
	if len(reread) != 2 || reread[0] != parts[0] || reread[1] != parts[1] {
		t.Fatalf("reloaded: %+v", reread)
	}
}

func TestGroupChapterMatches(t *testing.T) {
	t.Parallel()
	const admin = "admin-fixture"
	h := newHarness(t, func(s *config.Settings) { s.AdminToken = admin })
	series := decodeJSON[[]library.SeriesSummary](t, h.do("GET", "/api/v1/series", nil))
	books := decodeJSON[library.SeriesDetail](t, h.do("GET", "/api/v1/series/"+series[0].ID, nil)).Books
	h.auth = admin
	id := decodeJSON[library.Group](t, h.do("POST", "/api/v1/groups", map[string]string{"kind": "tag", "name": "旅"})).ID
	path := "/api/v1/groups/" + id + "/books"
	add := func(book, segment string) {
		t.Helper()
		if r := h.do("PUT", path, map[string]string{"bookId": book, "segmentId": segment, "action": "add"}); r.Code != 204 {
			t.Fatal(r.Code)
		}
	}
	book := books[0].ID
	chapter := func(title string, page int) library.Segment {
		return decodeJSON[library.Segment](t, h.do("POST", "/api/v1/books/"+book+"/segments", map[string]any{"title": title, "startPage": page, "endPage": page}))
	}
	last := chapter("帰り道", 2)
	first := chapter("出発", 0)
	chapter("別の話", 1)
	add(book, last.ID)
	add(book, first.ID)
	type hit struct {
		ID      string            `json:"id"`
		Matches []library.Segment `json:"matchedSegments"`
	}
	check := func() {
		t.Helper()
		got := decodeJSON[[]hit](t, h.do("GET", path+"?limit=1", nil))
		if len(got) != 1 || got[0].ID != book || len(got[0].Matches) != 2 || got[0].Matches[0] != first || got[0].Matches[1] != last {
			t.Fatalf("chapter matches: %+v", got)
		}
	}
	check()
	add(book, "")
	h.auth = token
	check()
	if h.do("PUT", path, map[string]string{"bookId": book, "segmentId": first.ID, "action": "remove"}).Code != 403 {
		t.Fatal("viewer changed chapter tag")
	}
	h.auth = admin
	add(books[1].ID, "")
	h.auth = token
	got := decodeJSON[[]hit](t, h.do("GET", path+"?limit=1&offset=1", nil))
	if len(got) != 1 || got[0].ID != books[1].ID || len(got[0].Matches) != 0 {
		t.Fatalf("other book: %+v", got)
	}
}
