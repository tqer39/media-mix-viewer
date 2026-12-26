package httpapi

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// The page modes are written with the same rights as the shift: by any reader who may see
// the book, also where an administrator token exists.
func TestPageModeRights(t *testing.T) {
	t.Parallel()
	extra := t.TempDir()
	testcbz.Write(t, filepath.Join(extra, "Series", "Dummy.cbz"), testcbz.Mixed())
	admin := strings.Repeat("a", 24)
	h := newHarness(t, func(s *config.Settings) {
		s.Mounts = []config.Mount{{ID: "extra", Name: "Extra", Path: extra}}
		s.AdminToken = admin
	})
	if err := h.srv.Store.Register(t.Context(), "extra", true); err != nil {
		t.Fatal(err)
	}
	h.srv.Scan(t.Context())
	url := "/api/v1/books/" + library.ID("book", "extra", "Series/Dummy.cbz")
	put := func(body string) int { // also bodies that openapi.yaml rules out
		req := httptest.NewRequest("PUT", url+"/settings", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+h.auth)
		rec := httptest.NewRecorder()
		h.h.ServeHTTP(rec, req)
		return rec.Code
	}
	get := func() library.BookSettings {
		t.Helper()
		return decodeJSON[library.BookDetail](t, h.do("GET", url, nil)).Settings
	}

	h.auth = token
	if code := put(`{"landscapeMode":"single"}`); code != http.StatusNoContent {
		t.Fatalf("reader: %d", code)
	}
	h.auth = admin
	if got := get(); got.LandscapeMode != "single" || got.PortraitMode != "auto" {
		t.Fatalf("another device: %+v", got)
	}
	if code := put(`{"portraitMode":"double"}`); code != http.StatusNoContent {
		t.Fatalf("administrator: %d", code)
	}
	for _, body := range []string{`{}`, `{"landscapeMode":"wide"}`, `{"landscapeMode":""}`, `{"mode":"single"}`} {
		if code := put(body); code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, code)
		}
	}
	h.auth = "wrong-token-0123456789"
	if code := put(`{"landscapeMode":"double"}`); code != http.StatusUnauthorized {
		t.Fatalf("no rights: %d", code)
	}
	h.auth = token
	if got := get(); got.LandscapeMode != "single" || got.PortraitMode != "double" {
		t.Fatalf("after refused writes: %+v", got)
	}
	// Hidden with its mount, like the shift.
	if err := h.srv.Store.Register(t.Context(), "extra", false); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{"landscapeMode":"double"}`, `{"shift":true}`} {
		if code := put(body); code != http.StatusNotFound && code != http.StatusConflict {
			t.Errorf("hidden book, %s: %d", body, code)
		}
	}
	if err := h.srv.Store.Register(t.Context(), "extra", true); err != nil {
		t.Fatal(err)
	}
	if got := get(); got.LandscapeMode != "single" || got.PortraitMode != "double" || got.Shift {
		t.Fatalf("shown again: %+v", got)
	}
}
