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
	// Queue a continuation without opening the next book. It must not consume
	// the first page of a later real session or inflate the shared series.
	next := books[1].ID
	save()
	checkSeries := func(opens int) {
		t.Helper()
		values := decodeJSON[[]library.Person](t, h.do("GET", "/api/v1/facets?field=series", nil))
		if len(values) != 1 || values[0].Frequency == nil || values[0].Frequency.Opens != opens || values[0].Frequency.Pages != opens {
			t.Fatalf("series after guide: %+v", values)
		}
	}
	checkSeries(1)
	nextPath := "/api/v1/books/" + next
	if r := h.do("PUT", nextPath+"/progress", map[string]any{"page": 0, "completed": false, "guide": true}); r.Code != 204 {
		t.Fatal(r.Body.String())
	}
	for _, path := range []string{nextPath, nextPath + "/pages/0", nextPath + "/thumbnail", nextPath + "/pages/0/thumbnail", "/api/v1/continue"} {
		if r := h.do("GET", path, nil); r.Code != 200 {
			t.Fatalf("preview %s: %d", path, r.Code)
		}
	}
	checkSeries(1)
	if r := h.do("PUT", nextPath+"/progress", map[string]any{"page": 0, "completed": false}); r.Code != 204 {
		t.Fatal(r.Body.String())
	}
	checkSeries(2)
	for _, field := range []string{"label", "original"} {
		if r := h.do("POST", "/api/v1/reading-frequency/forget", map[string]string{"field": field, "value": "Demo"}); r.Code != 204 {
			t.Fatal(r.Body.String())
		}
	}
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
