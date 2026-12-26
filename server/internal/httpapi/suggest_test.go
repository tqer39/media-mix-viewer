package httpapi

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// All names are invented.
func TestSuggestionsAPI(t *testing.T) {
	t.Parallel()
	audio := t.TempDir()
	for _, f := range []string{"[架空サークル (山田花子)] 朗読集A", "[架空サークル (山田花子)] 朗読集B"} {
		if err := os.MkdirAll(filepath.Join(audio, f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(audio, f, "1.mp3"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	admin := strings.Repeat("s", 24)
	h := newHarnessWithLog(t, func(s *config.Settings) {
		s.AdminToken = admin
		s.Mounts = []config.Mount{{ID: "voice", Name: "Voice", Kind: "audio", Path: audio}}
	}, io.Discard, func(root string) {
		testcbz.Write(t, filepath.Join(root, "[架空サークル (山田花子)] 星の庭.cbz"), testcbz.Mixed()[:1])
	})
	ctx := t.Context()
	if err := h.srv.Store.Register(ctx, "voice", true); err != nil {
		t.Fatal(err)
	}
	h.srv.Scan(ctx)
	works := decodeJSON[[]library.Work](t, h.do("GET", "/api/v1/playback", nil))
	if len(works) != 2 {
		t.Fatal(works)
	}
	path := "/api/v1/admin/works/" + works[1].ID + "/suggestions"
	if h.do("GET", path, nil).Code != 403 {
		t.Fatal("viewer saw suggestions")
	}
	h.auth = admin
	tag := decodeJSON[map[string]any](t, h.do("POST", "/api/v1/groups", map[string]string{"name": "朗読", "kind": "tag"}))["id"].(string)
	if h.do("PUT", "/api/v1/groups/"+tag+"/books", map[string]string{"action": "add", "bookId": works[0].ID}).Code != 204 {
		t.Fatal("tag")
	}
	got := decodeJSON[library.Suggestions](t, h.do("GET", path, nil))
	if len(got.Open) == 0 || got.Open[0].Name != "朗読" {
		t.Fatalf("audio suggestions: %+v", got)
	}
	body := map[string]any{"action": "accept", "items": []map[string]string{{"key": got.Open[0].Key}}}
	if h.do("POST", path, body).Code != 204 {
		t.Fatal("accept")
	}
	members := decodeJSON[[]library.Membership](t, h.do("GET", "/api/v1/works/"+works[1].ID+"/groups", nil))
	if len(members) == 0 || !members[0].Suggested {
		t.Fatalf("membership: %+v", members)
	}
	for _, action := range []string{"undo", "hide", "show"} {
		if code := h.do("POST", path, map[string]any{"action": action, "items": []map[string]string{{"key": got.Open[0].Key}}}).Code; code != 204 {
			t.Fatal(action, code)
		}
	}
	h.auth = token
	if h.do("POST", path, body).Code != 403 {
		t.Fatal("viewer decided")
	}
}
