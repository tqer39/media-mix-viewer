package httpapi

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

func TestFrequencyIsolation(t *testing.T) {
	t.Parallel()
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
		if r := h.do("PUT", "/api/v1/books/"+id+"/progress", map[string]any{"page": 0, "completed": false}); r.Code != 200 {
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
	if r := h.do("PUT", nextPath+"/progress", map[string]any{"page": 0, "completed": false, "guide": true}); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	for _, path := range []string{nextPath, nextPath + "/pages/0", nextPath + "/thumbnail", nextPath + "/pages/0/thumbnail", "/api/v1/continue"} {
		if r := h.do("GET", path, nil); r.Code != 200 {
			t.Fatalf("preview %s: %d", path, r.Code)
		}
	}
	checkSeries(1)
	if r := h.do("PUT", nextPath+"/progress", map[string]any{"page": 0, "completed": false}); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	checkSeries(2)
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Authorization", "Bearer "+admin)
	owner := h.srv.reader(req)
	for _, field := range []string{"label", "original"} {
		if _, err := h.srv.Store.DB.Exec("INSERT INTO reading_frequency VALUES(?,?,?,2,7,27,?)", owner, field, "Demo", h.srv.Now().Unix()); err != nil {
			t.Fatal(err)
		}
	}
	for _, field := range []string{"label", "original"} {
		if r := h.do("POST", "/api/v1/reading-frequency/forget", map[string]string{"field": field, "value": "Demo"}); r.Code != 204 {
			t.Fatal(r.Body.String())
		}
		m, err := h.srv.Store.Frequencies(t.Context(), owner, field, h.srv.Now())
		if err != nil || len(m) != 0 {
			t.Fatalf("failed to forget %s: %v %v", field, m, err)
		}
		if field == "label" {
			other, e := h.srv.Store.Frequencies(t.Context(), owner, "original", h.srv.Now())
			if e != nil || other["Demo"].Pages != 7 {
				t.Fatalf("unrelated original lost: %v %v", other, e)
			}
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
	if r := h.do("PUT", "/api/v1/books/"+id+"/progress", map[string]any{"page": 1, "completed": false}); r.Code != 200 || groups()[0].Frequency == nil {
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

func TestGuidePreservesSharedProgress(t *testing.T) {
	t.Parallel()
	const admin = "admin-fixture"
	h := newHarness(t, func(s *config.Settings) { s.AdminToken = admin })
	series := decodeJSON[[]library.SeriesSummary](t, h.do("GET", "/api/v1/series", nil))
	books := decodeJSON[library.SeriesDetail](t, h.do("GET", "/api/v1/series/"+series[0].ID, nil)).Books
	path := "/api/v1/books/" + books[0].ID
	read := func() library.Progress {
		t.Helper()
		p := decodeJSON[library.BookDetail](t, h.do("GET", path, nil)).Progress
		if p == nil {
			t.Fatal("missing progress")
		}
		return *p
	}
	guide := func() {
		t.Helper()
		h.auth = token
		if r := h.do("PUT", path+"/progress", map[string]any{"page": 0, "completed": false, "guide": true}); r.Code != 200 {
			t.Fatal(r.Body.String())
		}
	}
	guide()
	if got := read(); got.Page != 0 || got.Completed {
		t.Fatalf("initial guide: %+v", got)
	}
	for _, completed := range []bool{false, true} {
		h.auth = admin
		if r := h.do("PUT", path+"/progress", map[string]any{"page": 1, "completed": completed}); r.Code != 200 {
			t.Fatal(r.Body.String())
		}
		before := read()
		later := h.srv.Now().Add(time.Hour)
		h.srv.Now = func() time.Time { return later }
		guide()
		if got := read(); got != before {
			t.Fatalf("guide changed shared progress from %+v to %+v", before, got)
		}
	}
}

// The answer to a save is the record every later read shows, so a device can tell a save
// of another one from its own.
func TestSaveAnswersWithTheRecord(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	series := decodeJSON[[]library.SeriesSummary](t, h.do("GET", "/api/v1/series", nil))
	path := "/api/v1/books/" + series[0].CoverBookID
	now := time.Date(2026, 1, 2, 3, 4, 5, 678, time.FixedZone("", 9*3600))
	h.srv.Now = func() time.Time { return now }
	save := func(in map[string]any) library.Progress {
		t.Helper()
		r := h.do("PUT", path+"/progress", in)
		if r.Code != 200 || r.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(r.Code, r.Header(), r.Body)
		}
		p := decodeJSON[library.Progress](t, r)
		if read := decodeJSON[library.BookDetail](t, h.do("GET", path, nil)).Progress; read == nil || *read != p {
			t.Fatalf("answered %+v, read %+v", p, read)
		}
		return p
	}
	guide := map[string]any{"page": 0, "completed": false, "guide": true}
	if p := save(guide); p != (library.Progress{UpdatedAt: "2026-01-01T18:04:05Z"}) {
		t.Fatalf("%+v", p)
	}
	now = now.Add(time.Minute)
	last := save(map[string]any{"page": 1, "completed": true})
	if last != (library.Progress{Page: 1, Completed: true, UpdatedAt: "2026-01-01T18:05:05Z"}) {
		t.Fatalf("%+v", last)
	}
	now = now.Add(time.Minute)
	if p := save(guide); p != last { // what was there stays, and is what is answered
		t.Fatalf("%+v", p)
	}
	if p := save(map[string]any{"page": 1, "completed": true}); p.UpdatedAt != "2026-01-01T18:06:05Z" {
		t.Fatalf("%+v", p)
	}
}
