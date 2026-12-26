package httpapi

import (
	"bytes"
	"context"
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

const suggestURL = "/api/v1/search-suggestions?q="

// No name of an unregistered or unavailable mount reaches anyone, not even an
// administrator, and what was typed is in no log. All names are invented.
func TestSearchSuggestionsShowOnlyVisibleWorks(t *testing.T) {
	t.Parallel()
	extra := t.TempDir()
	entries := []testcbz.Entry{{Name: "1.png", Data: testcbz.Image(t, "1.png", 8, 12)}, {Name: "ComicInfo.xml", Data: []byte(
		`<ComicInfo><Title>ヒミツ題名</Title><Writer>ヒミツ作者</Writer><Teams>ヒミツ会</Teams><Publisher>ヒミツ出版</Publisher><Imprint>ヒミツ文庫</Imprint>` +
			`<Genre>ヒミツ分野</Genre><Characters>ヒミツ人物</Characters><OriginalWork>ヒミツ原作</OriginalWork><Tags>ヒミツ札</Tags></ComicInfo>`)}}
	testcbz.WriteEntries(t, filepath.Join(extra, "PrivateParent", "ヒミツ棚", "a.cbz"), entries)
	admin := strings.Repeat("a", 24)
	var log bytes.Buffer
	h := newHarnessWithLog(t, func(s *config.Settings) {
		s.Mounts = []config.Mount{{ID: "extra", Name: "PrivateMount", Path: extra}}
		s.AdminToken = admin
	}, &log, nil)
	ctx := t.Context()
	targets := []string{"", "all", "title", "author", "circle", "tag", "content", "character", "original", "genre", "label", "publisher"}
	ask := func(auth, target string) []library.SearchSuggestion {
		t.Helper()
		h.auth = auth
		rec := h.do("GET", suggestURL+url.QueryEscape("ひみつ")+"&target="+target, nil)
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(rec.Code, rec.Header())
		}
		if body := rec.Body.String(); strings.Contains(body, "Private") || strings.Contains(body, extra) {
			t.Fatal(body)
		}
		return decodeJSON[[]library.SearchSuggestion](t, rec)
	}
	expect := func(when string, shown bool) {
		t.Helper()
		for _, auth := range []string{token, admin} {
			for _, target := range targets {
				if list := ask(auth, target); (len(list) > 0) != shown {
					t.Errorf("%s, admin=%v, target %q: %+v", when, auth == admin, target, list)
				}
			}
		}
	}
	expect("never registered", false)
	if err := h.srv.Store.Register(ctx, "extra", true); err != nil {
		t.Fatal(err)
	}
	h.srv.Scan(ctx)
	h.srv.Now = later(h.srv.Now)
	expect("registered", true)
	h.auth = admin
	if rec := h.do("PUT", "/api/v1/admin/mounts/extra", map[string]bool{"enabled": false}); rec.Code >= 300 {
		t.Fatal(rec.Code, rec.Body)
	}
	expect("unregistered", false)
	if err := h.srv.Store.Register(ctx, "extra", true); err != nil {
		t.Fatal(err)
	}
	expect("registered again", true)
	if _, err := h.srv.Store.DB.Exec(`INSERT INTO unavailable_roots VALUES ('extra')`); err != nil {
		t.Fatal(err)
	}
	expect("unavailable", false)
	for _, typed := range []string{"ひみつ", "ヒミツ", url.QueryEscape("ひみつ")} {
		if strings.Contains(log.String(), typed) {
			t.Errorf("the log holds %q", typed)
		}
	}
}

func TestSearchSuggestionRequests(t *testing.T) {
	t.Parallel()
	var log bytes.Buffer
	h := newHarnessWithLog(t, nil, &log, nil)
	if list := decodeJSON[[]library.SearchSuggestion](t, h.do("GET", suggestURL+"SERIES&limit=1", nil)); len(list) != 1 || list[0].Kind != "series" || list[0].Name != "series-a" || list[0].Books != 2 || list[0].SeriesID == "" {
		t.Fatalf("%+v", list)
	}
	if rec := h.do("GET", suggestURL+"nothing-like-this", nil); rec.Body.String() != "[]\n" {
		t.Fatal(rec.Body)
	}
	// Bad requests do not repeat the text; they are also outside the schema.
	raw := func(ctx context.Context, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(ctx, "GET", path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.h.ServeHTTP(rec, req)
		return rec
	}
	for _, query := range []string{"", "q=", "q=+", "q=typed&limit=0", "q=typed&limit=13", "q=typed&limit=", "q=typed&target=Bad", "q=typed%ZZ", "q=" + strings.Repeat("typed", 41)} {
		if rec := raw(t.Context(), "/api/v1/search-suggestions?"+query); rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "typed") {
			t.Errorf("%q: %d %s", query, rec.Code, rec.Body)
		}
	}
	// Neither a dropped request nor a broken database logs what was typed.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	raw(ctx, suggestURL+"typed")
	raw(ctx, "/api/v1/books?q=typed")
	// Dropped while it waits for the only connection, as during fast typing.
	conn, err := h.srv.Store.DB.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithCancel(t.Context())
	time.AfterFunc(20*time.Millisecond, cancel)
	if rec := raw(ctx, suggestURL+"typed"); rec.Code != http.StatusServiceUnavailable {
		t.Error(rec.Code)
	}
	_ = conn.Close()
	if strings.Contains(log.String(), "level=ERROR") {
		t.Errorf("a dropped request is no error: %s", log.String())
	}
	_ = h.srv.Store.DB.Close()
	for _, path := range []string{suggestURL, "/api/v1/books?q=", "/api/v1/series?q="} {
		if rec := raw(t.Context(), path+"typed"); rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "typed") {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	if !strings.Contains(log.String(), "request failed") || strings.Contains(log.String(), "typed") {
		t.Errorf("log: %s", log.String())
	}
	if rec := func() *httptest.ResponseRecorder { h.auth = "wrong"; return h.do("GET", suggestURL+"a", nil) }(); rec.Code != http.StatusUnauthorized {
		t.Error(rec.Code)
	}
}

// later moves the clock past the delay that added works may have.
func later(now func() time.Time) func() time.Time {
	return func() time.Time { return now().Add(time.Minute) }
}
