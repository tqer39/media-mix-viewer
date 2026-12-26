package httpapi

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// Run explicitly to measure a cold cache, a warm cache and cancellation.
func TestChapterLoad(t *testing.T) {
	t.Parallel()
	if os.Getenv("MMV_TEST_CHAPTER_LOAD") != "1" {
		t.Skip("opt-in full-size fixture")
	}
	h := newHarnessWithLog(t, nil, io.Discard, func(root string) {
		im := image.NewGray(image.Rect(0, 0, 1600, 2400))
		for i := range im.Pix {
			x, y := i%1600, i/1600
			im.Pix[i] = uint8((x/7 + y/15 + x*y/700) % 256)
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, im, &jpeg.Options{Quality: 85}); err != nil {
			t.Fatal(err)
		}
		var entries []testcbz.Entry
		for i := range 33 {
			entries = append(entries, testcbz.Entry{Name: fmt.Sprintf("%02d.jpg", i), Data: buf.Bytes()})
		}
		testcbz.WriteEntries(t, filepath.Join(root, "load", "large.cbz"), entries)
	})
	var id string
	if err := h.srv.Store.DB.QueryRow("SELECT id FROM visible_books WHERE rel_path LIKE '%large.cbz'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"cold", "warm", "cancel"} {
		if mode == "cancel" {
			h.srv.Renderer.CacheDir = t.TempDir()
		}
		ctx, cancel := context.WithCancel(t.Context())
		req := httptest.NewRequestWithContext(ctx, "GET", "/api/v1/books/"+id+"/chapter-suggestion/16", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		fmt.Println("begin", mode)
		start := time.Now()
		if mode == "cancel" {
			time.AfterFunc(100*time.Millisecond, cancel)
		}
		h.h.ServeHTTP(rec, req)
		elapsed := time.Since(start)
		cancel()
		cached, _ := filepath.Glob(filepath.Join(h.srv.Renderer.CacheDir, "*", "*"))
		fmt.Println("end", mode, elapsed, "cached", len(cached), "response", rec.Body.Len())
		if mode == "cancel" {
			if rec.Body.Len() != 0 || len(cached) >= 33 {
				t.Fatal("cancellation ignored")
			}
		} else if rec.Code != 200 || rec.Body.Len() == 0 {
			t.Fatal("missing response")
		}
	}
}
