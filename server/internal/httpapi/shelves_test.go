package httpapi

import (
	"net/http"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func TestShelvesAPI(t *testing.T) {
	t.Parallel()
	const admin = "admin-fixture"
	h := newHarness(t, func(s *config.Settings) { s.AdminToken = admin })
	const base = "/api/v1/shelves"
	input := map[string]any{"name": "読みかけ", "filter": map[string]any{"read": "reading"}}
	for _, r := range [][2]string{{"POST", base}, {"PUT", base + "/x"}} {
		if h.do(r[0], r[1], input).Code != http.StatusForbidden {
			t.Fatal("viewer changed a shelf", r)
		}
	}
	if h.do("DELETE", base+"/x?revision=x", nil).Code != http.StatusForbidden || h.do("PUT", "/api/v1/shelf-order", map[string]any{"from": []string{}, "ids": []string{}}).Code != http.StatusForbidden {
		t.Fatal("viewer changed a shelf")
	}
	h.auth = admin
	first := decodeJSON[library.Shelf](t, h.do("POST", base, input))
	if h.do("POST", base, input).Code != http.StatusConflict {
		t.Fatal("duplicate name")
	}
	input["name"] = "不足"
	input["filter"] = map[string]any{"missing": []string{"author", "fanza"}, "sort": "path", "order": "desc"}
	second := decodeJSON[library.Shelf](t, h.do("POST", base, input))
	if rec := h.do("PUT", base+"/"+first.ID, map[string]any{"name": "途中", "from": "読みかけ"}); rec.Code != 200 || decodeJSON[library.Shelf](t, rec).Filter.Read != "reading" {
		t.Fatal(rec.Body)
	}
	if h.do("PUT", "/api/v1/shelf-order", map[string]any{"from": []string{first.ID, second.ID}, "ids": []string{second.ID, first.ID}}).Code != http.StatusNoContent {
		t.Fatal("order")
	}
	if h.do("PUT", "/api/v1/shelf-order", map[string]any{"from": []string{second.ID, first.ID}, "ids": []string{second.ID}}).Code != http.StatusConflict {
		t.Fatal("partial order")
	}
	if h.do("POST", base, map[string]any{"name": "空", "filter": map[string]any{}}).Code != http.StatusBadRequest {
		t.Fatal("empty filter")
	}
	stale := map[string]any{"filter": map[string]any{"read": "unread"}, "revision": "old"}
	if h.do("PUT", base+"/"+first.ID, stale).Code != http.StatusConflict || h.do("DELETE", base+"/"+first.ID+"?revision=old", nil).Code != http.StatusConflict {
		t.Fatal("a change from an old view must be refused")
	}
	if h.do("PUT", base+"/nope", map[string]any{"name": "x"}).Code != http.StatusNotFound {
		t.Fatal("unknown shelf")
	}

	// Viewers read the same shelves, and opening one uses the ordinary search.
	h.auth = token
	list := decodeJSON[[]library.Shelf](t, h.do("GET", base, nil))
	if len(list) != 2 || list[0].Name != "不足" || list[1].Name != "途中" {
		t.Fatalf("%+v", list)
	}
	books := decodeJSON[[]library.BookSummary](t, h.do("GET", "/api/v1/books", nil))
	h.do("PUT", "/api/v1/books/"+books[0].ID+"/progress", map[string]any{"page": 1, "completed": false})
	open := func(query string) []library.BookSummary {
		return decodeJSON[[]library.BookSummary](t, h.do("GET", "/api/v1/books?"+query, nil))
	}
	if got := open("read=reading"); len(got) != 1 || got[0].ID != books[0].ID {
		t.Fatalf("%+v", got)
	}
	// Shelves hold no works: finishing the book takes it off.
	h.do("PUT", "/api/v1/books/"+books[0].ID+"/progress", map[string]any{"page": 1, "completed": true})
	if len(open("read=reading")) != 0 || len(open("missing=author&missing=fanza")) != len(books) {
		t.Fatal("current conditions")
	}
	if len(decodeJSON[[]library.SeriesSummary](t, h.do("GET", "/api/v1/series?read=finished", nil))) != 1 {
		t.Fatal("series")
	}

	h.auth = admin
	one := base + "/" + first.ID + "?revision=" + first.Revision
	if h.do("DELETE", one, nil).Code != http.StatusNoContent || h.do("DELETE", one, nil).Code != http.StatusNotFound {
		t.Fatal("delete")
	}
	if len(open("")) != len(books) {
		t.Fatal("deleting a shelf removed works")
	}

	// A token for a proposal or chapter agent is not a catalogue token.
	h.auth = "agent-token"
	if h.do("GET", base, nil).Code != http.StatusUnauthorized {
		t.Fatal("other tokens must not read shelves")
	}
}

func TestShelvesNeedAnAdministrator(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	if h.do("GET", "/api/v1/shelves", nil).Code != 200 || h.do("POST", "/api/v1/shelves", map[string]any{"name": "x", "filter": map[string]any{"q": "x"}}).Code != http.StatusForbidden {
		t.Fatal("without an administrator token shelves are read-only")
	}
	if h.do("GET", "/api/v1/books?limit=1", nil).Code != 200 {
		t.Fatal("list")
	}
}
