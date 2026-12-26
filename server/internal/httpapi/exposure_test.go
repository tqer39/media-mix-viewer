package httpapi

import (
	"io"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// Viewers see the same public names as linked works (PR #11): never a mount
// name, a parent folder or a tag that only works in a disabled mount carry.
// All names are invented.
func TestViewersSeeOnlyPublicNames(t *testing.T) {
	t.Parallel()
	extra := t.TempDir()
	testcbz.Write(t, filepath.Join(extra, "Category", "PrivateParent", "Series", "Title [TagExample].cbz"), testcbz.Mixed()[:1])
	admin := strings.Repeat("a", 24)
	h := newHarnessWithLog(t, func(s *config.Settings) {
		s.Mounts = []config.Mount{{ID: "extra", Name: "PrivateMount", Path: extra}}
		s.AdminToken = admin
	}, io.Discard, nil)
	ctx := t.Context()
	if err := h.srv.Store.Register(ctx, "extra", true); err != nil {
		t.Fatal(err)
	}
	h.srv.Scan(ctx)
	get := func(path string) string {
		t.Helper()
		return h.do("GET", path, nil).Body.String()
	}
	h.auth = token
	for _, path := range []string{
		"/api/v1/series", "/api/v1/series?q=" + url.QueryEscape("Category"), "/api/v1/series?sort=path&order=desc",
		"/api/v1/books?q=" + url.QueryEscape("Title"), "/api/v1/people?role=author", "/api/v1/people?role=circle",
	} {
		body := get(path)
		for _, secret := range []string{"PrivateMount", "Category", "PrivateParent", extra} {
			if strings.Contains(body, secret) {
				t.Fatalf("%s shows %q: %s", path, secret, body)
			}
		}
	}
	if body := get("/api/v1/books?q=PrivateParent"); body != "[]\n" {
		t.Fatalf("searching a parent folder found %s", body)
	}
	series := decodeJSON[[]library.SeriesSummary](t, h.do("GET", "/api/v1/series", nil))
	var id string
	for _, s := range series {
		if s.Title == "Series" {
			id = s.ID
		}
	}
	if id == "" {
		t.Fatalf("public series name: %+v", series)
	}
	for _, path := range []string{"/api/v1/series/" + id, "/api/v1/works/" + id + "/metadata", "/api/v1/groups"} {
		if body := get(path); strings.Contains(body, "PrivateParent") || strings.Contains(body, "Category") {
			t.Fatalf("%s: %s", path, body)
		}
	}
	h.auth = admin
	if !strings.Contains(get("/api/v1/series"), "PrivateMount") {
		t.Fatal("administrators see mount names")
	}

	// Disabling the mount hides its tags from viewers, also after the tag was
	// saved under the same name and for a tag created by hand.
	groups := decodeJSON[[]library.Group](t, h.do("GET", "/api/v1/groups", nil))
	var tag string
	for _, g := range groups {
		if g.Name == "TagExample" {
			tag = g.ID
		}
	}
	if tag == "" {
		t.Fatal("automatic tag missing")
	}
	if h.do("PUT", "/api/v1/groups/"+tag, map[string]string{"name": "TagExample"}).Code != 204 {
		t.Fatal("same-name save")
	}
	manual := decodeJSON[map[string]any](t, h.do("POST", "/api/v1/groups", map[string]string{"name": "ManualOnHidden", "kind": "tag"}))["id"].(string)
	book := decodeJSON[[]library.BookSummary](t, h.do("GET", "/api/v1/books?q=Title", nil))[0].ID
	if h.do("PUT", "/api/v1/groups/"+manual+"/books", map[string]string{"action": "add", "bookId": book}).Code != 204 {
		t.Fatal("manual tag")
	}
	if err := h.srv.Store.Register(ctx, "extra", false); err != nil {
		t.Fatal(err)
	}
	h.auth = token
	if body := get("/api/v1/groups"); strings.Contains(body, "TagExample") || strings.Contains(body, "ManualOnHidden") {
		t.Fatalf("hidden mount's tag shown: %s", body)
	}
	h.auth = admin
	if !strings.Contains(get("/api/v1/groups"), "TagExample") {
		t.Fatal("administrators still manage hidden tags")
	}
}
