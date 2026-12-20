package httpapi

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// All names are invented.
func TestMetadataAPI(t *testing.T) {
	h := newHarnessWithLog(t, func(s *config.Settings) { s.AdminToken = "admin-fixture-0123456789" }, io.Discard, func(root string) {
		testcbz.Write(t, filepath.Join(root, "[架空サークル (山田花子)] 星の庭 (架空原作).cbz"), testcbz.Mixed()[:1])
	})
	books := decodeJSON[[]library.BookSummary](t, h.do("GET", "/api/v1/books?author=%E5%B1%B1%E7%94%B0%E8%8A%B1%E5%AD%90&sort=author&order=desc", nil))
	if len(books) != 1 || books[0].Meta == nil || books[0].Meta.Title != "星の庭" {
		t.Fatalf("books: %+v", books)
	}
	id := books[0].ID
	bad := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/v1/books?sort=nope", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	if h.h.ServeHTTP(bad, req); bad.Code != http.StatusBadRequest {
		t.Fatal("bad sort")
	}
	series := decodeJSON[[]library.SeriesSummary](t, h.do("GET", "/api/v1/series?q=%E6%98%9F&sort=title", nil))
	if len(series) != 1 || series[0].Meta.Title != "/" {
		t.Fatalf("series search: %+v", series)
	}
	people := decodeJSON[[]library.Person](t, h.do("GET", "/api/v1/people?role=circle", nil))
	if len(people) != 1 || people[0].Name != "架空サークル" || people[0].Books != 1 {
		t.Fatalf("people: %+v", people)
	}
	h.do("GET", "/api/v1/works/"+id+"/metadata", nil)
	members := decodeJSON[[]library.Membership](t, h.do("GET", "/api/v1/works/"+id+"/groups", nil))
	if len(members) != 1 || !members[0].Auto {
		t.Fatalf("auto tag: %+v", members)
	}

	edit := "/api/v1/admin/works/" + id + "/metadata"
	body := map[string]any{"title": "直した題", "authors": []string{"手直し作者"}}
	if h.do("PUT", edit, body).Code != http.StatusForbidden {
		t.Fatal("viewer edited metadata")
	}
	if h.do("GET", "/api/v1/admin/metadata/comicinfo", nil).Code != http.StatusForbidden || h.do("POST", "/api/v1/admin/metadata/comicinfo", nil).Code != http.StatusForbidden {
		t.Fatal("viewer controlled the job")
	}
	h.auth = "admin-fixture-0123456789"
	m := decodeJSON[library.WorkMeta](t, h.do("PUT", edit, body))
	if m.Title != "直した題" || m.Authors[0].Source != "manual" {
		t.Fatalf("edit: %+v", m)
	}
	if h.do("PUT", edit, map[string]any{"title": "  "}).Code != http.StatusBadRequest {
		t.Fatal("empty title")
	}
	m = decodeJSON[library.WorkMeta](t, h.do("PUT", edit, map[string]any{"title": nil, "authors": nil}))
	if m.Title != "星の庭" || len(m.Overrides) != 0 {
		t.Fatalf("reset: %+v", m)
	}

	job := "/api/v1/admin/metadata/comicinfo"
	if decodeJSON[ComicInfoJob](t, h.do("GET", job, nil)).Pending != 0 {
		t.Fatal("scanned books are read already")
	}
	if h.do("POST", job, nil).Code != http.StatusAccepted {
		t.Fatal("start")
	}
	deadline := time.Now().Add(5 * time.Second)
	for decodeJSON[ComicInfoJob](t, h.do("GET", job, nil)).Running {
		if time.Now().After(deadline) {
			t.Fatal("job did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if h.do("DELETE", job, nil).Code != http.StatusNoContent {
		t.Fatal("stop")
	}
	if strings.Contains(h.do("GET", "/api/v1/works/nope/metadata", nil).Body.String(), "nope") {
		t.Fatal("echoed id")
	}
}

// Search and sort combine with paging: the window applies to the filtered,
// ordered list and the header counts all matches. All names are invented.
func TestSearchWithPaging(t *testing.T) {
	h := newHarnessWithLog(t, nil, io.Discard, func(root string) {
		for _, name := range []string{"[山田花子] 星の庭 1", "[山田花子] 星の庭 2", "[山田花子] 星の庭 3"} {
			testcbz.Write(t, filepath.Join(root, "庭", name+".cbz"), testcbz.Mixed()[:1])
		}
	})
	author := url.QueryEscape("山田花子")
	var ids []string
	for offset := range 3 {
		rec := h.do("GET", fmt.Sprintf("/api/v1/books?author=%s&sort=title&order=desc&limit=1&offset=%d", author, offset), nil)
		if rec.Header().Get("X-Total-Count") != "3" {
			t.Fatalf("total: %q", rec.Header().Get("X-Total-Count"))
		}
		page := decodeJSON[[]library.BookSummary](t, rec)
		if len(page) != 1 {
			t.Fatal(page)
		}
		ids = append(ids, page[0].Meta.Title)
	}
	if strings.Join(ids, ",") != "星の庭 3,星の庭 2,星の庭 1" {
		t.Fatal(ids)
	}
	rec := h.do("GET", "/api/v1/series?q="+url.QueryEscape("星の庭")+"&limit=1", nil)
	if rec.Header().Get("X-Total-Count") != "1" || len(decodeJSON[[]library.SeriesSummary](t, rec)) != 1 {
		t.Fatal(rec.Body.String())
	}
}
