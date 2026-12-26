package httpapi

import (
	"fmt"
	"io"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

func pagedHarness(t *testing.T) *harness {
	return newHarnessWithLog(t, func(s *config.Settings) { s.AdminToken = "admin-fixture-0123" }, io.Discard, func(root string) {
		// Two series share a title, so only the ID can order them.
		for _, dir := range []string{"x/same", "y/same", "c", "d", "e"} {
			testcbz.Write(t, filepath.Join(root, filepath.FromSlash(dir), "vol 1.cbz"), testcbz.Mixed()[:1])
		}
	})
}

func total(t *testing.T, h *harness, path string) ([]library.SeriesSummary, int) {
	t.Helper()
	rec := h.do("GET", path, nil)
	n, err := strconv.Atoi(rec.Header().Get("X-Total-Count"))
	if err != nil {
		t.Fatalf("%s: missing total: %v", path, rec.Header())
	}
	return decodeJSON[[]library.SeriesSummary](t, rec), n
}

func TestSeriesPagesAreStableAndComplete(t *testing.T) {
	t.Parallel()
	h := pagedHarness(t)
	all, n := total(t, h, "/api/v1/series")
	if len(all) != 6 || n != 6 {
		t.Fatalf("legacy call without limit must return everything: %d of %d", len(all), n)
	}
	var paged []library.SeriesSummary
	for offset := 0; offset < n; offset += 4 {
		page, pageTotal := total(t, h, fmt.Sprintf("/api/v1/series?offset=%d&limit=4", offset))
		if pageTotal != n || len(page) > 4 {
			t.Fatalf("page at %d: %d items, total %d", offset, len(page), pageTotal)
		}
		paged = append(paged, page...)
	}
	ids := func(list []library.SeriesSummary) []string {
		out := []string{}
		for _, s := range list {
			out = append(out, s.ID)
		}
		return out
	}
	if !slices.Equal(ids(paged), ids(all)) {
		t.Fatalf("pages differ from the full list:\n%v\n%v", ids(paged), ids(all))
	}
	for i := 1; i < len(all); i++ {
		a, b := all[i-1], all[i]
		if a.Title > b.Title || a.Title == b.Title && a.ID > b.ID {
			t.Fatalf("not ordered by title then ID: %+v %+v", a, b)
		}
	}
	if all[0].BookCount != 1 || all[0].CoverBookID == "" {
		t.Fatalf("summary fields: %+v", all[0])
	}
	if past, n := total(t, h, "/api/v1/series?offset=100&limit=10"); len(past) != 0 || n != 6 {
		t.Fatalf("past the end: %d %d", len(past), n)
	}
	for _, q := range []string{"limit=0", "limit=501", "offset=-1", "limit=x", "offset=1.5", "limit=", "offset=&limit=2", "limit=%ZZ", "offset=%ZZ&limit=2"} {
		if rec := raw(h, "/api/v1/series?"+q); rec.Code != 400 {
			t.Errorf("%s: %d", q, rec.Code)
		}
	}
}

func TestGroupBooksPages(t *testing.T) {
	t.Parallel()
	h := pagedHarness(t)
	all, _ := total(t, h, "/api/v1/series")
	h.auth = "admin-fixture-0123"
	id := decodeJSON[map[string]any](t, h.do("POST", "/api/v1/groups", map[string]string{"name": "Order", "kind": "collection"}))["id"].(string)
	path := "/api/v1/groups/" + id + "/books"
	for _, s := range all[:3] {
		if rec := h.do("PUT", path, map[string]string{"action": "add", "bookId": s.CoverBookID}); rec.Code != 204 {
			t.Fatal(rec.Body.String())
		}
	}
	h.auth = token
	books := func(q string) ([]library.BookSummary, string) {
		rec := h.do("GET", path+q, nil)
		return decodeJSON[[]library.BookSummary](t, rec), rec.Header().Get("X-Total-Count")
	}
	first, n := books("?limit=2")
	rest, m := books("?offset=2&limit=2")
	if n != "3" || m != "3" || len(first) != 2 || len(rest) != 1 {
		t.Fatalf("pages: %d %d totals %s %s", len(first), len(rest), n, m)
	}
	for i, b := range append(first, rest...) {
		if b.ID != all[i].CoverBookID {
			t.Fatalf("collection order lost at %d", i)
		}
	}
	if rec := raw(h, path+"?limit=900"); rec.Code != 400 {
		t.Fatalf("oversized page: %d", rec.Code)
	}
}

// raw skips the contract check, for requests the contract itself rejects.
func raw(h *harness, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set("Authorization", "Bearer "+h.auth)
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, req)
	return rec
}

func TestTotalIsExposedCrossOrigin(t *testing.T) {
	t.Parallel()
	const allowed = "https://ui.example.test"
	h := newHarness(t, func(s *config.Settings) { s.CORSOrigins = []string{allowed} })
	req := httptest.NewRequest("GET", "/api/v1/series?limit=1", nil)
	req.Header.Set("Origin", allowed)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, req)
	if !strings.Contains(rec.Header().Get("Access-Control-Expose-Headers"), "X-Total-Count") {
		t.Fatalf("total header hidden from other origins: %v", rec.Header())
	}
}
