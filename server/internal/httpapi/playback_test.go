package httpapi

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

func TestPlaybackRange(t *testing.T) {
	t.Parallel()
	root, books := t.TempDir(), t.TempDir()
	silence := []byte("RIFF\xa4\x3e\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x40\x1f\x00\x00\x01\x00\x08\x00data\x80\x3e\x00\x00" + strings.Repeat("\x80", 16000))
	if err := os.WriteFile(filepath.Join(root, "sample.wav"), silence, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "second.wav"), silence, 0600); err != nil {
		t.Fatal(err)
	}
	admin := strings.Repeat("a", 24)
	h := newHarness(t, func(s *config.Settings) {
		s.AdminToken = admin
		s.Mounts = []config.Mount{{ID: "test", Kind: "audio", Name: "Test", Path: root}, {ID: "extra", Kind: "manga", Writable: true, Name: "Books", Path: books}}
	})
	h.auth = admin
	mount := "/api/v1/admin/mounts/test"
	if h.do("PUT", mount, map[string]bool{"enabled": true}).Code != 204 || h.do("POST", mount+"/scan", nil).Code != 202 {
		t.Fatal("scan")
	}
	for deadline := time.Now().Add(hang); decodeJSON[ScanStatus](t, h.do("GET", "/api/v1/scan", nil)).Running; {
		if time.Now().After(deadline) {
			t.Fatal("timeout")
		}
		time.Sleep(time.Millisecond)
	}
	if h.srv.mountSpace(t.Context(), "test", root) == nil {
		t.Fatal("missing media capacity")
	}
	h.auth = token
	works := decodeJSON[[]library.Work](t, h.do("GET", mediaPath, nil))
	if len(works) != 1 {
		t.Fatal(works)
	}
	if rec := h.do("GET", mediaPath+"?offset=1&limit=1", nil); rec.Body.String() != "[]\n" || rec.Header().Get("X-Total-Count") != "1" {
		t.Fatalf("paged playback: %s %v", rec.Body, rec.Header())
	}
	work := works[0]
	base := mediaPath + "/" + work.ID
	track := work.Tracks[0].ID
	h.do("GET", base, nil)
	a, b := strings.Repeat("a", 32)+":", strings.Repeat("b", 32)+":"
	put := func(trackID string, seconds float64, observed, revision, want string) {
		t.Helper()
		response := h.do("PUT", base+"/position", map[string]any{"trackId": trackID, "seconds": seconds, "base": observed, "revision": revision})
		got := decodeJSON[map[string]any](t, response)
		if got["revision"] != want {
			t.Fatalf("unexpected position %v", got)
		}
	}
	first, latest, other := a+"000000000001", a+"000000000002", b+"000000000001"
	put(track, 30, "", first, first)
	put(track, 1.25, "", latest, latest)
	put(track, 1.25, "", latest, latest)
	put(track, 30, "", first, latest)
	if !strings.Contains(h.do("GET", base+"/position", nil).Body.String(), "1.25") {
		t.Fatal("position")
	}
	put(work.Tracks[1].ID, 9, latest, other, other)
	put(track, 45, "", a+"000000000003", other)
	got := decodeJSON[map[string]any](t, h.do("GET", base+"/position", nil))
	if got["trackId"] != work.Tracks[1].ID || got["seconds"] != float64(9) {
		t.Fatal(got)
	}
	url := decodeJSON[map[string]string](t, h.do("POST", base+"/"+track+"/ticket", nil))["url"]
	// Register and import manga while a playback ticket is outstanding.
	h.auth = admin
	if r := h.do("PUT", recoveryMount, map[string]bool{"enabled": true}); r.Code != 204 {
		t.Fatal(r.Code)
	}
	f := recoveryFixture{h, books}
	src := filepath.Join(t.TempDir(), "demo.zip")
	testcbz.WriteEntries(t, src, []testcbz.Entry{{Name: "1.png", Data: testcbz.Image(t, "1.png", 20, 30)}})
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	u := f.begin("demo.zip", data, 200)
	done := f.put(u.ID, data, 200)
	h.auth = token
	if h.do("GET", "/api/v1/books/"+done.BookID, nil).Code != 200 || len(decodeJSON[[]library.Work](t, h.do("GET", mediaPath, nil))) != 1 {
		t.Fatal("mixed catalogue")
	}
	now := h.srv.Now()
	for i, u := range []string{url, url + "x", strings.Replace(url, track, "other", 1), url} {
		if i == 3 {
			h.srv.Now = func() time.Time { return now.Add(10 * time.Minute) }
		}
		r := httptest.NewRequest("GET", u, nil)
		r.Header.Set("Range", "bytes=8-11")
		w := httptest.NewRecorder()
		h.h.ServeHTTP(w, r)
		if i == 0 {
			if w.Code != 206 || w.Body.String() != "WAVE" {
				t.Fatal(w.Code, w.Body)
			}
		} else if w.Code != 401 {
			t.Fatal(w.Code)
		}
	}
	if err := os.Remove(filepath.Join(root, "sample.wav")); err != nil {
		t.Fatal(err)
	}
	if h.srv.mountSpace(t.Context(), "test", root) != nil {
		t.Fatal("unverified capacity")
	}
}
