package httpapi

import (
	"bytes"
	"context"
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
	t.Parallel()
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
	if _, err := h.srv.Store.DB.Exec(`INSERT INTO imported_fields(source,work_id,role,name,field,run,position) VALUES ('komga',?,'genre','demo','genre','r',0)`, id); err != nil {
		t.Fatal(err)
	}
	if m := decodeJSON[library.WorkMeta](t, h.do("GET", "/api/v1/works/"+id+"/metadata", nil)); len(m.Genres) != 1 || len(m.FromKomga) != 1 || m.FromKomga[0] != "genre" {
		t.Fatalf("imported genre: %+v", m)
	}
	members := decodeJSON[[]library.Membership](t, h.do("GET", "/api/v1/works/"+id+"/groups", nil))
	if len(members) != 1 || !members[0].Auto || len(books[0].Meta.Originals) != 0 {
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
	deadline := time.Now().Add(hang)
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
	t.Parallel()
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

// A chosen tag combines with search, sort and paging in one query, a
// collection keeps its order, and viewers cannot probe hidden groups. All
// names are invented.
func TestGroupWithSearchSortAndPaging(t *testing.T) {
	t.Parallel()
	extra := t.TempDir()
	testcbz.Write(t, filepath.Join(extra, "隠し", "Hidden [Secret].cbz"), testcbz.Mixed()[:1])
	admin := strings.Repeat("g", 24)
	h := newHarnessWithLog(t, func(s *config.Settings) {
		s.AdminToken = admin
		s.Mounts = []config.Mount{{ID: "extra", Name: "Extra", Path: extra}}
	}, io.Discard, func(root string) {
		for _, name := range []string{"[作者A] 本1 [Common]", "[作者B] 本2 [Common]", "[作者A] 本3 [Common]", "[作者A] 本4"} {
			testcbz.Write(t, filepath.Join(root, "棚", name+".cbz"), testcbz.Mixed()[:1])
		}
	})
	ctx := t.Context()
	if err := h.srv.Store.Register(ctx, "extra", true); err != nil {
		t.Fatal(err)
	}
	h.srv.Scan(ctx)
	h.auth = admin
	ids := map[string]string{}
	for _, g := range decodeJSON[[]library.Group](t, h.do("GET", "/api/v1/groups", nil)) {
		ids[g.Name] = g.ID
	}
	titles := func(path string) (string, string) {
		t.Helper()
		rec := h.do("GET", path, nil)
		var out []string
		for _, b := range decodeJSON[[]library.BookSummary](t, rec) {
			out = append(out, b.Meta.Title)
		}
		return strings.Join(out, ","), rec.Header().Get("X-Total-Count")
	}
	base := "/api/v1/groups/" + ids["Common"] + "/books"
	a, b := url.QueryEscape("作者A"), url.QueryEscape("作者B")
	for path, want := range map[string]string{
		"/api/v1/books?tag=" + ids["Common"] + "&author=" + a + "&series=" + url.QueryEscape("棚"): "本1,本3",
		base + "?author=" + a + "&author=" + b:                                                    "",
		"/api/v1/books?author=" + a + "&author=" + b:                                              "",
	} {
		if got, _ := titles(path); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
	for offset, want := range []string{"作者A", "作者B"} {
		rec := h.do("GET", fmt.Sprintf("/api/v1/facets?field=author&q=%s&offset=%d&limit=1", url.QueryEscape("作者"), offset), nil)
		page := decodeJSON[[]library.Person](t, rec)
		if len(page) != 1 || page[0].Name != want {
			t.Fatalf("author page: %+v", page)
		}
	}

	if got, n := titles(base + "?sort=title&order=desc&limit=2"); got != "本3,本2" || n != "3" {
		t.Fatalf("sorted page: %s %s", got, n)
	}
	if got, n := titles(base + "?sort=title&order=desc&limit=2&offset=2"); got != "本1" || n != "3" {
		t.Fatalf("second page: %s %s", got, n)
	}
	// Searching inside the tag: the intersection only, counted as such.
	if got, n := titles(base + "?author=" + url.QueryEscape("作者A") + "&sort=title"); got != "本1,本3" || n != "2" {
		t.Fatalf("author in tag: %s %s", got, n)
	}
	if got, n := titles(base + "?q=" + url.QueryEscape("本4")); got != "" || n != "0" {
		t.Fatalf("search outside the tag leaked: %s %s", got, n)
	}
	// A collection keeps the administrator's order whatever the sort.
	col := decodeJSON[map[string]any](t, h.do("POST", "/api/v1/groups", map[string]string{"name": "棚順", "kind": "collection"}))["id"].(string)
	all := decodeJSON[[]library.BookSummary](t, h.do("GET", "/api/v1/books?sort=title", nil))
	for _, i := range []int{2, 0, 1} {
		if h.do("PUT", "/api/v1/groups/"+col+"/books", map[string]string{"action": "add", "bookId": all[i].ID}).Code != 204 {
			t.Fatal("add")
		}
	}
	want := all[2].Meta.Title + "," + all[0].Meta.Title + "," + all[1].Meta.Title
	if got, _ := titles("/api/v1/groups/" + col + "/books?sort=title&order=desc"); got != want {
		t.Fatalf("collection order: %s want %s", got, want)
	}
	// Viewers get 404 for a group only hidden works carry, like an unknown ID.
	if err := h.srv.Store.Register(ctx, "extra", false); err != nil {
		t.Fatal(err)
	}
	h.auth = token
	for _, id := range []string{ids["Secret"], "unknown"} {
		if code := h.do("GET", "/api/v1/groups/"+id+"/books", nil).Code; code != http.StatusNotFound {
			t.Fatalf("%s: %d", id, code)
		}
	}
	h.auth = admin
	if h.do("GET", "/api/v1/groups/"+ids["Secret"]+"/books", nil).Code != 200 {
		t.Fatal("administrators still open hidden groups")
	}
}

func TestComicInfoLimit(t *testing.T) {
	t.Parallel()
	const job = "/api/v1/admin/metadata/comicinfo"
	const admin = "admin-fixture-0123456789"
	h := newHarnessWithLog(t, func(s *config.Settings) { s.AdminToken = admin }, io.Discard, func(root string) {
		// The harness already supplies two books.
		for i := range 49 {
			testcbz.Write(t, filepath.Join(root, fmt.Sprintf("%d.cbz", i)), testcbz.Mixed()[:1])
		}
	})
	h.auth = admin
	if _, err := h.srv.Store.DB.Exec("UPDATE work_meta SET comic_stamp=''"); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"", "0", "-1", "51", "1.5", "5&limit=2", "%xx"} {
		req := httptest.NewRequest("POST", job+"?limit="+value, nil)
		req.Header.Set("Authorization", "Bearer "+admin)
		rec := httptest.NewRecorder()
		h.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("limit %q: status %d", value, rec.Code)
		}
	}
	run := func(query string, done, pending int) {
		t.Helper()
		if h.do("POST", job+query, nil).Code != http.StatusAccepted {
			t.Fatal("start")
		}
		deadline := time.Now().Add(hang)
		for {
			state := decodeJSON[ComicInfoJob](t, h.do("GET", job, nil))
			if !state.Running {
				if state.Done != done || state.Pending != pending || state.Failed != 0 || state.Error != nil {
					t.Fatalf("unexpected state: %+v", state)
				}
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("job did not finish")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	run("?limit=5", 5, 46)
	run("?limit=1", 1, 45)
	run("", 45, 0)
	if _, err := h.srv.Store.DB.Exec("UPDATE work_meta SET comic_stamp=''"); err != nil {
		t.Fatal(err)
	}
	run("?limit=50", 50, 1)
	run("", 1, 0)
}

// Books that cannot be read do not keep a limited run from the rest, stay
// counted, and are tried again.
func TestComicInfoLimitPassesUnreadableBooks(t *testing.T) {
	t.Parallel()
	const job = "/api/v1/admin/metadata/comicinfo"
	const admin = "admin-fixture-0123456789"
	h := newHarnessWithLog(t, func(s *config.Settings) { s.AdminToken = admin }, io.Discard, func(root string) {
		for i := range 10 {
			testcbz.Write(t, filepath.Join(root, fmt.Sprintf("%d.cbz", i)), testcbz.Mixed()[:1])
		}
	})
	h.auth = admin
	db := h.srv.Store.DB
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	// The first six of the twelve books changed since the last scan.
	const first = " WHERE id IN (SELECT id FROM books ORDER BY id LIMIT 6)"
	exec("UPDATE work_meta SET comic_stamp=''")
	exec("UPDATE books SET size=size+1" + first)
	run := func(query string, want ComicInfoJob) {
		t.Helper()
		if h.do("POST", job+query, nil).Code != http.StatusAccepted {
			t.Fatal("start")
		}
		deadline := time.Now().Add(hang)
		for {
			got := decodeJSON[ComicInfoJob](t, h.do("GET", job, nil))
			if !got.Running {
				if got.Error != nil || got.Done != want.Done || got.Failed != want.Failed || got.Pending != want.Pending || got.Unreadable != want.Unreadable {
					t.Fatalf("%s: %+v, want %+v", query, got, want)
				}
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("job did not finish")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	run("?limit=5", ComicInfoJob{Failed: 5, Pending: 12, Unreadable: 5})
	run("?limit=5", ComicInfoJob{Done: 4, Failed: 1, Pending: 8, Unreadable: 6})
	// Past the last book it starts over with the unreadable ones.
	run("?limit=5", ComicInfoJob{Done: 2, Failed: 3, Pending: 6, Unreadable: 6})
	run("?limit=50", ComicInfoJob{Failed: 6, Pending: 6, Unreadable: 6})
	exec("UPDATE books SET size=size-1" + first)
	run("?limit=5", ComicInfoJob{Done: 5, Pending: 1, Unreadable: 1})
	run("", ComicInfoJob{Done: 1})
}

// A server that stops during the refresh of its start did not fail.
func TestStoppedRefreshIsNoError(t *testing.T) {
	t.Parallel()
	var log bytes.Buffer
	h := newHarnessWithLog(t, func(*config.Settings) {}, &log, func(string) {})
	log.Reset()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	h.srv.RefreshMetadata(ctx)
	if got := log.String(); strings.Contains(got, "level=ERROR") || !strings.Contains(got, "metadata refresh stopped") {
		t.Errorf("stopped: %s", got)
	}
	_ = h.srv.Store.DB.Close()
	h.srv.RefreshMetadata(t.Context())
	if !strings.Contains(log.String(), "level=ERROR") {
		t.Errorf("a broken database is an error: %s", log.String())
	}
}
