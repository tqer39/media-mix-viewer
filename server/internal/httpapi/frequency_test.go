package httpapi

import (
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func TestFrequencyIsolation(t *testing.T) {
	const admin = "admin-fixture"
	h := newHarness(t, func(s *config.Settings) { s.AdminToken = admin })
	series := decodeJSON[[]library.SeriesSummary](t, h.do("GET", "/api/v1/series", nil))
	books := decodeJSON[library.SeriesDetail](t, h.do("GET", "/api/v1/series/"+series[0].ID, nil)).Books
	id := books[0].ID
	h.auth = admin
	base := "/api/v1/groups"
	tag := decodeJSON[map[string]any](t, h.do("POST", base, map[string]string{"kind": "tag", "name": "Demo"}))["id"].(string)
	change := func(action string) {
		t.Helper()
		if r := h.do("PUT", base+"/"+tag+"/books", map[string]string{"action": action, "bookId": id}); r.Code != 204 {
			t.Fatal(r.Body.String())
		}
	}
	change("add")
	save := func() {
		t.Helper()
		if r := h.do("PUT", "/api/v1/books/"+id+"/progress", map[string]any{"page": 0, "completed": false}); r.Code != 204 {
			t.Fatal(r.Body.String())
		}
	}
	groups := func() []library.Group { return decodeJSON[[]library.Group](t, h.do("GET", base, nil)) }
	save()
	h.auth = token
	if groups()[0].Frequency != nil {
		t.Fatal("admin history exposed")
	}
	save()
	save()
	if f := groups()[0].Frequency; f == nil || f.Opens != 1 || f.Pages != 1 {
		t.Fatalf("duplicate: %+v", f)
	}
	if h.do("POST", "/api/v1/reading-frequency/forget", map[string]string{"field": "tag", "value": tag}).Code != 204 || groups()[0].Frequency != nil {
		t.Fatal("forget failed")
	}
	save()
	if groups()[0].Frequency != nil {
		t.Fatal("flush restored value")
	}
	if r := h.do("PUT", "/api/v1/books/"+id+"/progress", map[string]any{"page": 1, "completed": false}); r.Code != 204 || groups()[0].Frequency == nil {
		t.Fatal("new position missing")
	}
	h.auth = admin
	change("remove")
	h.auth = token
	if len(groups()) != 0 {
		t.Fatal("hidden tag exposed")
	}
	h.auth = admin
	change("add")
	h.auth = token
	if h.do("DELETE", "/api/v1/reading-frequency", nil).Code != 204 || groups()[0].Frequency != nil {
		t.Fatal("clear failed")
	}
	h.auth = admin
	if groups()[0].Frequency == nil {
		t.Fatal("other reader cleared")
	}
}
