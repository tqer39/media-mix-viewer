package httpapi

import (
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// All names are invented.
func TestTagKindsAPI(t *testing.T) {
	audio := t.TempDir()
	if err := os.MkdirAll(filepath.Join(audio, "朗読集"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(audio, "朗読集", "1.mp3"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	admin := strings.Repeat("k", 24)
	h := newHarnessWithLog(t, func(s *config.Settings) {
		s.AdminToken = admin
		s.Mounts = []config.Mount{{ID: "voice", Name: "Voice", Kind: "audio", Path: audio}}
	}, io.Discard, func(root string) {
		testcbz.Write(t, filepath.Join(root, "[架空サークル (山田花子)] 夜の庭 (架空原作).cbz"), testcbz.Mixed()[:1])
	})
	ctx := t.Context()
	if err := h.srv.Store.Register(ctx, "voice", true); err != nil {
		t.Fatal(err)
	}
	h.srv.Scan(ctx)
	kinds := decodeJSON[[]library.TagKind](t, h.do("GET", "/api/v1/tag-kinds", nil))
	if len(kinds) != 3 || kinds[1].ID != "character" || kinds[1].Weight <= kinds[0].Weight {
		t.Fatalf("kinds: %+v", kinds)
	}
	originals := decodeJSON[[]library.Group](t, h.do("GET", "/api/v1/groups?tagKind=original", nil))
	if len(originals) != 1 || originals[0].Name != "架空原作" || originals[0].Count != 1 {
		t.Fatalf("originals: %+v", originals)
	}
	orig := originals[0].ID

	// Viewers cannot edit.
	h.auth = token
	for _, req := range []struct{ method, path string }{
		{"PUT", "/api/v1/groups/" + orig + "/aliases"}, {"POST", "/api/v1/groups/" + orig + "/merge"},
	} {
		if h.do(req.method, req.path, map[string]any{"aliases": []string{"x"}, "into": orig}).Code != 403 {
			t.Fatal(req)
		}
	}
	h.auth = admin
	created := decodeJSON[map[string]any](t, h.do("POST", "/api/v1/groups", map[string]string{"name": "架空の主人公", "kind": "tag", "tagKind": "character"}))
	char := created["id"].(string)
	if created["tagKind"] != "character" {
		t.Fatal(created)
	}
	if h.do("PUT", "/api/v1/groups/"+char+"/originals", map[string]any{"originals": []string{orig}}).Code != 204 {
		t.Fatal("link")
	}
	if h.do("PUT", "/api/v1/groups/"+orig+"/aliases", map[string]any{"aliases": []string{"かくうげんさく"}}).Code != 204 {
		t.Fatal("aliases")
	}
	books := decodeJSON[[]library.BookSummary](t, h.do("GET", "/api/v1/books?target=original&q="+url.QueryEscape("かくう"), nil))
	if len(books) != 1 {
		t.Fatalf("alias search: %+v", books)
	}
	if len(decodeJSON[[]library.BookSummary](t, h.do("GET", "/api/v1/books?tag="+orig, nil))) != 1 {
		t.Fatal("tag filter")
	}
	// Audio works take tags and are listed by tag.
	work := decodeJSON[[]library.Work](t, h.do("GET", "/api/v1/playback", nil))[0]
	if h.do("PUT", "/api/v1/groups/"+char+"/books", map[string]string{"action": "add", "bookId": work.ID}).Code != 204 {
		t.Fatal("tag audio")
	}
	if got := decodeJSON[[]library.Work](t, h.do("GET", "/api/v1/groups/"+char+"/playback", nil)); len(got) != 1 {
		t.Fatalf("group playback: %+v", got)
	}
	// Merging keeps the merged name as an alias.
	other := decodeJSON[map[string]any](t, h.do("POST", "/api/v1/groups", map[string]string{"name": "架空原作 別表記", "kind": "tag", "tagKind": "original"}))["id"].(string)
	if h.do("POST", "/api/v1/groups/"+other+"/merge", map[string]string{"into": orig}).Code != 204 {
		t.Fatal("merge")
	}
	groups := decodeJSON[[]library.Group](t, h.do("GET", "/api/v1/groups?tagKind=original", nil))
	if len(groups) != 1 || !strings.Contains(strings.Join(groups[0].Aliases, ","), "架空原作 別表記") {
		t.Fatalf("merged: %+v", groups)
	}
	if h.do("POST", "/api/v1/groups/"+orig+"/merge", map[string]string{"into": orig}).Code != 400 {
		t.Fatal("self merge")
	}
}
