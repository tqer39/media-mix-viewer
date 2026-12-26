package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/imaging"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
	"github.com/tqer39/media-mix-viewer/server/internal/testdb"
)

const token = "test-token-0123456789"

type harness struct {
	srv    *Server
	t      *testing.T
	h      http.Handler
	router routers.Router
	auth   string
	seen   map[string]bool
}

func newHarness(t *testing.T, mutate func(*config.Settings)) *harness {
	t.Helper()
	return newHarnessWithLog(t, mutate, io.Discard, nil)
}

var empty = testdb.Template{Open: library.Open}

// often is for tests that repeat the same reads hundreds of times.
var often = testdb.Template{Open: library.Open, Reuse: true}

type apiContract struct {
	doc    *openapi3.T
	router routers.Router
}

// contract is api/openapi.yaml, read and checked once. The tests only read it.
var contract = sync.OnceValues(func() (c apiContract, err error) {
	loader := openapi3.NewLoader()
	if c.doc, err = loader.LoadFromFile(filepath.Join("..", "..", "..", "api", "openapi.yaml")); err != nil {
		return c, err
	}
	if err = c.doc.Validate(loader.Context); err != nil {
		return c, fmt.Errorf("openapi.yaml is invalid: %w", err)
	}
	c.router, err = gorillamux.NewRouter(c.doc)
	return c, err
})

// hang is when a test gives up on something that should end by itself. It is long, for
// a busy machine: no test measures it.
const hang = time.Minute

// newHarnessWithLog also lets a test add archives to the library before the scan.
func newHarnessWithLog(t *testing.T, mutate func(*config.Settings), logTo io.Writer, extra func(root string)) *harness {
	t.Helper()
	return newHarnessOn(t, &empty, mutate, logTo, extra)
}

func newHarnessOn(t *testing.T, from *testdb.Template, mutate func(*config.Settings), logTo io.Writer, extra func(root string)) *harness {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "lib")
	testcbz.Write(t, filepath.Join(root, "series-a", "vol 1.cbz"), testcbz.Mixed())
	testcbz.Write(t, filepath.Join(root, "series-a", "vol 2.cbz"), testcbz.Mixed()[:3])
	if extra != nil {
		extra(root)
	}

	settings, err := config.Load(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	settings.LibraryDir = root
	settings.APIToken = token
	settings.DisplayMaxEdge = 64
	settings.ThumbMaxEdge = 32
	if mutate != nil {
		mutate(&settings)
	}
	db := from.New(t, filepath.Join(dir, "test.db"))
	srv := &Server{
		Settings: settings,
		Store:    &library.Store{DB: db, Root: root, Extra: settings.Mounts, Layouts: settings.FolderLayouts},
		Renderer: imaging.NewRenderer(filepath.Join(dir, "cache"), settings.ImageFormat, 60),
		UI: fstest.MapFS{
			"index.html":    {Data: []byte("<!doctype html><title>ui</title>")},
			"assets/app.js": {Data: []byte("console.log(1)")},
		},
		Log: slog.New(slog.NewTextHandler(logTo, nil)),
		Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
	}
	if err := srv.Store.ConfigureMounts(); err != nil {
		t.Fatal(err)
	}
	srv.Scan(context.Background())

	api, err := contract()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := srv.CloseUploads(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return &harness{srv: srv, auth: token, t: t, h: srv.Handler(), router: api.router, seen: map[string]bool{}}
}

// do sends a request with the token and checks both request and response against
// api/openapi.yaml.
func (h *harness) do(method, path string, body any) *httptest.ResponseRecorder {
	h.t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+h.auth)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, req)

	route, params, err := h.router.FindRoute(req)
	if err != nil {
		h.t.Fatalf("%s %s is not in openapi.yaml: %v", method, path, err)
	}
	h.seen[route.Operation.OperationID] = true
	opts := &openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc, IncludeResponseStatus: true}
	in := &openapi3filter.RequestValidationInput{
		Request: httptest.NewRequest(method, path, bytes.NewReader(raw)), PathParams: params, Route: route, Options: opts,
	}
	in.Request.Header = req.Header
	if err := openapi3filter.ValidateRequest(context.Background(), in); err != nil {
		h.t.Fatalf("%s %s request does not match openapi.yaml: %v", method, path, err)
	}
	out := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: in, Status: rec.Code, Header: rec.Header(), Options: opts,
	}
	out.SetBodyBytes(rec.Body.Bytes())
	if err := openapi3filter.ValidateResponse(context.Background(), out); err != nil {
		h.t.Fatalf("%s %s response (%d) does not match openapi.yaml: %v", method, path, rec.Code, err)
	}
	return rec
}

func decodeJSON[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return v
}

func TestAPIConformsToOpenAPI(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)

	series := decodeJSON[[]library.SeriesSummary](t, h.do("GET", "/api/v1/series", nil))
	if len(series) != 1 || series[0].BookCount != 2 {
		t.Fatalf("series: %+v", series)
	}
	detail := decodeJSON[library.SeriesDetail](t, h.do("GET", "/api/v1/series/"+series[0].ID, nil))
	bookID := detail.Books[0].ID
	workURL := "/api/v1/works/" + bookID
	candidates := decodeJSON[[]map[string]any](t, h.do("GET", workURL+"/candidates", nil))
	if len(candidates) != 1 || candidates[0]["seriesTitle"] != "series-a" || candidates[0]["mountName"] != nil {
		t.Fatal(candidates)
	}
	h.do("GET", workURL+"/links", nil)
	if h.do("GET", "/api/v1/series/nope", nil).Code != http.StatusNotFound {
		t.Fatal("unknown series should 404")
	}

	book := decodeJSON[library.BookDetail](t, h.do("GET", "/api/v1/books/"+bookID, nil))
	if book.PageCount != 5 || book.Pages[2].Width <= book.Pages[2].Height || book.Progress != nil {
		t.Fatalf("book: %+v", book)
	}
	if h.do("GET", "/api/v1/books/nope", nil).Code != http.StatusNotFound {
		t.Fatal("unknown book should 404")
	}

	page := h.do("GET", "/api/v1/books/"+bookID+"/pages/2", nil)
	if page.Code != http.StatusOK || page.Header().Get("Content-Type") != "image/webp" || page.Header().Get("ETag") == "" {
		t.Fatalf("page: %d %v", page.Code, page.Header())
	}
	if h.do("GET", "/api/v1/books/"+bookID+"/pages/99", nil).Code != http.StatusNotFound {
		t.Fatal("missing page should 404")
	}
	if pt := h.do("GET", "/api/v1/books/"+bookID+"/pages/2/thumbnail", nil); pt.Code != http.StatusOK || pt.Header().Get("Content-Type") != "image/webp" {
		t.Fatalf("page thumbnail: %d", pt.Code)
	}
	if thumb := h.do("GET", "/api/v1/books/"+bookID+"/thumbnail", nil); thumb.Code != http.StatusOK {
		t.Fatalf("thumbnail: %d", thumb.Code)
	}

	if rec := h.do("PUT", "/api/v1/books/"+bookID+"/progress", map[string]any{"page": 3, "completed": false}); rec.Code != http.StatusOK {
		t.Fatalf("progress: %d %s", rec.Code, rec.Body)
	}
	if rec := h.do("PUT", "/api/v1/books/"+bookID+"/progress", map[string]any{"page": 50, "completed": false}); rec.Code != http.StatusBadRequest {
		t.Fatalf("out of range progress: %d", rec.Code)
	}
	if rec := h.do("PUT", "/api/v1/books/"+bookID+"/settings", map[string]any{"shift": true, "singlePages": []int{3, 1, 3}}); rec.Code != http.StatusNoContent {
		t.Fatalf("settings: %d %s", rec.Code, rec.Body)
	}
	if rec := h.do("PUT", "/api/v1/books/"+bookID+"/settings", map[string]any{"shift": true, "singlePages": []int{9}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("single page outside the book: %d", rec.Code)
	}
	if rec := h.do("PUT", "/api/v1/books/nope/settings", map[string]any{"shift": true, "singlePages": []int{}}); rec.Code != http.StatusNotFound {
		t.Fatalf("settings on unknown book: %d", rec.Code)
	}

	seg := decodeJSON[library.Segment](t, h.do("POST", "/api/v1/books/"+bookID+"/segments",
		map[string]any{"title": "Chapter 1", "startPage": 0, "endPage": 2}))
	if rec := h.do("POST", "/api/v1/books/"+bookID+"/segments",
		map[string]any{"title": "Overlap", "startPage": 2, "endPage": 3}); rec.Code != http.StatusConflict {
		t.Fatalf("overlapping segment: %d", rec.Code)
	}
	if rec := h.do("POST", "/api/v1/books/"+bookID+"/segments",
		map[string]any{"title": "Too far", "startPage": 3, "endPage": 9}); rec.Code != http.StatusBadRequest {
		t.Fatalf("segment past the end: %d", rec.Code)
	}
	if rec := h.do("PUT", "/api/v1/books/"+bookID+"/segments/"+seg.ID,
		map[string]any{"title": "Chapter 1 (fixed)", "startPage": 0, "endPage": 1}); rec.Code != http.StatusOK {
		t.Fatalf("update segment: %d %s", rec.Code, rec.Body)
	}
	segs := decodeJSON[[]library.Segment](t, h.do("GET", "/api/v1/books/"+bookID+"/segments", nil))
	if len(segs) != 1 || segs[0].Title != "Chapter 1 (fixed)" || segs[0].EndPage != 1 {
		t.Fatalf("segments: %+v", segs)
	}
	if rec := h.do("DELETE", "/api/v1/books/"+bookID+"/segments/"+seg.ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete segment: %d", rec.Code)
	}
	if rec := h.do("DELETE", "/api/v1/books/"+bookID+"/segments/"+seg.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("delete twice: %d", rec.Code)
	}
	decodeJSON[library.Segment](t, h.do("POST", "/api/v1/books/"+bookID+"/segments",
		map[string]any{"title": "Kept", "startPage": 3, "endPage": 4}))

	cont := decodeJSON[[]library.ContinueItem](t, h.do("GET", "/api/v1/continue", nil))
	if len(cont) != 1 || cont[0].Book.ID != bookID || cont[0].Progress.Page != 3 {
		t.Fatalf("continue: %+v", cont)
	}
	book = decodeJSON[library.BookDetail](t, h.do("GET", "/api/v1/books/"+bookID, nil))
	if len(book.Segments) != 1 || book.Segments[0].Title != "Kept" {
		t.Fatalf("book segments: %+v", book.Segments)
	}
	if len(book.Settings.SinglePages) != 2 || book.Settings.SinglePages[0] != 1 || book.Settings.SinglePages[1] != 3 {
		t.Fatalf("single pages should be sorted and de-duplicated: %+v", book.Settings)
	}
	if !book.Settings.Shift || book.Progress == nil || book.Progress.UpdatedAt != "2026-01-02T03:04:05Z" {
		t.Fatalf("book after updates: %+v", book)
	}
	// Switching only the shift keeps the single pages, whoever chose them.
	if rec := h.do("PUT", "/api/v1/books/"+bookID+"/settings", map[string]any{"shift": false}); rec.Code != http.StatusNoContent {
		t.Fatalf("shift only: %d %s", rec.Code, rec.Body)
	}
	if rec := h.do("PUT", "/api/v1/books/nope/settings", map[string]any{"shift": true}); rec.Code != http.StatusNotFound {
		t.Fatalf("shift of an unknown book: %d", rec.Code)
	}
	book = decodeJSON[library.BookDetail](t, h.do("GET", "/api/v1/books/"+bookID, nil))
	if book.Settings.Shift || len(book.Settings.SinglePages) != 2 {
		t.Fatalf("after switching only the shift: %+v", book.Settings)
	}
	if rec := h.do("PUT", "/api/v1/books/"+bookID+"/settings", map[string]any{"portraitMode": "double"}); rec.Code != http.StatusNoContent {
		t.Fatalf("page mode only: %d %s", rec.Code, rec.Body)
	}

	parts := decodeJSON[[]library.Segment](t, h.do("POST", "/api/v1/books/"+bookID+"/segments/"+book.Segments[0].ID+"/split",
		map[string]any{"title": "Last", "splitPage": 4, "expected": map[string]any{"title": "Kept", "startPage": 3, "endPage": 4}}))
	if len(parts) != 2 || parts[1].StartPage != 4 || parts[1].EndPage != 4 {
		t.Fatal("last page split")
	}
	st := decodeJSON[ScanStatus](t, h.do("GET", "/api/v1/scan", nil))
	if st.Running || st.Seen != 2 || st.Added != 2 || st.StartedAt == nil || st.FinishedAt == nil || st.DurationMs == nil {
		t.Fatalf("scan status: %+v", st)
	}
	if rec := h.do("POST", "/api/v1/scan", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("scan: %d", rec.Code)
	}
	if rec := h.do("GET", "/healthz", nil); rec.Code != http.StatusOK {
		t.Fatalf("healthz: %d", rec.Code)
	}

	// Every operation in the contract must have been exercised above.
	for _, op := range []string{
		"listLinks", "searchCandidates", "healthz", "listSeries", "getSeries", "getBook", "getPage", "getThumbnail",
		"putProgress", "putBookSettings", "listContinue", "startScan", "getScanStatus",
		"listSegments", "splitSegment", "createSegment", "updateSegment", "deleteSegment", "getPageThumbnail",
	} {
		if !h.seen[op] {
			t.Errorf("operation %s not covered", op)
		}
	}
}

func TestInvalidBodies(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	series := decodeJSON[[]library.SeriesSummary](t, h.do("GET", "/api/v1/series", nil))
	id := series[0].CoverBookID
	for _, body := range []string{`{"page":1}`, `{"page":1,"completed":false,"x":1}`, `nope`} {
		req := httptest.NewRequest("PUT", "/api/v1/books/"+id+"/progress", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d", body, rec.Code)
		}
	}
}

func TestBearerAuth(t *testing.T) {
	t.Parallel()
	h := newHarness(t, nil)
	for _, auth := range []string{"", "Bearer wrong-token", "Basic " + token, "Bearer"} {
		req := httptest.NewRequest("GET", "/api/v1/series", nil)
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		rec := httptest.NewRecorder()
		h.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized || !strings.HasPrefix(rec.Header().Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("auth %q: got %d", auth, rec.Code)
		}
	}
	// The UI shell and health check stay public.
	for _, p := range []string{"/", "/healthz", "/assets/app.js", "/some/client/route"} {
		rec := httptest.NewRecorder()
		h.h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("%s: got %d", p, rec.Code)
		}
	}
}

func TestNoTokenMeansOpen(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(s *config.Settings) { s.APIToken = "" })
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/series", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d", rec.Code)
	}
}

func TestCORS(t *testing.T) {
	t.Parallel()
	const allowed = "https://ui.example.test"
	h := newHarness(t, func(s *config.Settings) { s.CORSOrigins = []string{allowed} })

	pre := httptest.NewRequest("OPTIONS", "/api/v1/series", nil)
	pre.Header.Set("Origin", allowed)
	pre.Header.Set("Access-Control-Request-Method", "GET")
	pre.Header.Set("Access-Control-Request-Headers", "authorization")
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, pre)
	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Origin") != allowed ||
		!strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "Authorization") {
		t.Fatalf("preflight: %d %v", rec.Code, rec.Header())
	}

	other := httptest.NewRequest("GET", "/api/v1/series", nil)
	other.Header.Set("Origin", "https://evil.example.test")
	other.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	h.h.ServeHTTP(rec, other)
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("unlisted origin got CORS headers: %v", rec.Header())
	}

	// Default: no CORS headers at all.
	h = newHarness(t, nil)
	rec = httptest.NewRecorder()
	h.h.ServeHTTP(rec, pre)
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("CORS should be off by default: %v", rec.Header())
	}
}

func TestBrokenPagesAndLogs(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	h := newHarnessWithLog(t, nil, &logs, func(root string) {
		testcbz.WriteEntries(t, filepath.Join(root, "series-b", "mixed.cbz"), []testcbz.Entry{
			{Name: "01.png", Data: testcbz.BadCRCPNG(t, 60, 90)},
			{Name: "02.png", Data: append(testcbz.Image(t, "02.png", 60, 90)[:40:40], "broken"...)},
			{Name: "03.jpg", Data: testcbz.Image(t, "03.jpg", 60, 90)},
		})
	})
	out := logs.String()
	for _, want := range []string{`msg="scan started"`, `msg="scan finished" books=3`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in scan log: %s", want, out)
		}
	}

	id := library.ID("book", library.RootLibrary, "series-b/mixed.cbz")
	if rec := h.do("GET", "/api/v1/books/"+id+"/pages/0", nil); rec.Code != http.StatusOK {
		t.Fatalf("page with bad PNG checksums should render: %d", rec.Code)
	}
	// An undecodable page answers 404 so the reader shows a placeholder for it alone,
	// and the pages after it still render.
	if rec := h.do("GET", "/api/v1/books/"+id+"/pages/1", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("broken page: %d", rec.Code)
	}
	if rec := h.do("GET", "/api/v1/books/"+id+"/pages/2", nil); rec.Code != http.StatusOK {
		t.Fatalf("page after the broken one: %d", rec.Code)
	}
	if out := logs.String(); !strings.Contains(out, `msg="cannot render page" path=series-b/mixed.cbz page=1 entry=02.png`) {
		t.Fatalf("render warning should name the archive and page: %s", out)
	}
}

func TestMountPermissionsAndBrowsing(t *testing.T) {
	t.Parallel()
	const admin = "admin-test-0123456789"
	other := t.TempDir()
	testcbz.Write(t, filepath.Join(other, "series-a", "vol 1.cbz"), testcbz.Mixed()[:1])
	h := newHarness(t, func(s *config.Settings) {
		s.AdminToken = admin
		s.Mounts = []config.Mount{{ID: "extra", Name: "Other", Path: other}, {ID: "offline", Name: "Offline", Path: filepath.Join(t.TempDir(), "missing")}}
	})
	const mounts = "/api/v1/admin/mounts"
	for _, req := range []struct {
		method, path string
		body         any
	}{
		{"GET", mounts, nil}, {"POST", mounts + "/extra/scan", nil}, {"PUT", mounts + "/extra", map[string]bool{"enabled": true}}, {"POST", "/api/v1/scan", nil},
	} {
		r := h.do(req.method, req.path, req.body)
		if r.Code != 403 || strings.Contains(r.Body.String(), "freeBytes") {
			t.Fatal(r.Code, r.Body)
		}
	}
	h.auth = admin
	list := decodeJSON[[]mountStatus](t, h.do("GET", mounts, nil))
	if len(list) != 3 || list[1].Enabled || list[0].FreeBytes == nil || list[1].FreeBytes != nil || list[2].FreeBytes != nil {
		t.Fatal(list)
	}
	enable := map[string]bool{"enabled": true}
	for _, id := range []string{"library", "unknown"} {
		if h.do("PUT", mounts+"/"+id, enable).Code != 404 {
			t.Fatal(id)
		}
	}
	if h.do("PUT", mounts+"/extra", enable).Code != 204 || h.do("POST", mounts+"/extra/scan", nil).Code != 202 {
		t.Fatal("registration or scan failed")
	}
	h.auth = token
	for deadline := time.Now().Add(hang); ; {
		r := h.do("GET", "/api/v1/scan", nil)
		st := decodeJSON[ScanStatus](t, r)
		if st.Admin || st.CanScan || strings.Contains(r.Body.String(), "freeBytes") {
			t.Fatal(r.Body)
		}
		if !st.Running {
			h.auth = admin
			if all := decodeJSON[ScanStatus](t, h.do("GET", "/api/v1/scan", nil)); st.ScanCounts != nil || all.Added != 1 || all.Seen != 1 {
				t.Fatal(st, all)
			}
			h.auth = token
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("scan timeout")
		}
		time.Sleep(time.Millisecond)
	}
	series := h.do("GET", "/api/v1/series", nil)
	if len(decodeJSON[[]library.SeriesSummary](t, series)) != 2 || strings.Contains(series.Body.String(), "freeBytes") || strings.Contains(series.Body.String(), filepath.Base(filepath.Dir(other))) {
		t.Fatal(series.Body)
	}
	book := "/api/v1/books/" + library.ID("book", "extra", "series-a/vol 1.cbz")
	if h.do("GET", book+"/pages/0", nil).Code != 200 {
		t.Fatal("second book unreadable")
	}
	h.auth = admin
	if decodeJSON[[]mountStatus](t, h.do("GET", mounts, nil))[1].FreeBytes == nil {
		t.Fatal("connected mount has no capacity")
	}
	if err := os.Rename(other, other+"-away"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if decodeJSON[[]mountStatus](t, h.do("GET", mounts, nil))[1].FreeBytes != nil {
		t.Fatal("reported parent filesystem capacity")
	}
	if h.do("PUT", mounts+"/extra", map[string]bool{"enabled": false}).Code != 204 {
		t.Fatal("disable")
	}
	h.auth = token
	if h.do("GET", book, nil).Code != 404 || h.do("GET", book+"/pages/0", nil).Code != 404 {
		t.Fatal("disabled book visible")
	}
}

func TestPublicLibraryHasNoAdmin(t *testing.T) {
	t.Parallel()
	h := newHarness(t, func(s *config.Settings) { s.APIToken = "" })
	h.auth = ""
	if h.do("GET", "/api/v1/admin/mounts", nil).Code != 403 {
		t.Fatal("public admin")
	}
}

func TestBusyScanIsNotAccepted(t *testing.T) {
	t.Parallel()
	srv := &Server{Now: time.Now, Store: &library.Store{}, Settings: config.Settings{AdminToken: token}}
	srv.scan.begin(time.Now())
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/scan", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	srv.startScan(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatal(rec.Code)
	}
}
