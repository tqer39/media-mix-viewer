package imaging

import (
	"bytes"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/gen2brain/avif"
	"github.com/gen2brain/webp"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

func TestDownscaleKeepsAspectAndNeverUpscales(t *testing.T) {
	tall := image.NewRGBA(image.Rect(0, 0, 600, 900))
	got := Downscale(tall, 300).Bounds()
	if got.Dx() != 200 || got.Dy() != 300 {
		t.Fatalf("tall: got %v", got)
	}
	wide := image.NewRGBA(image.Rect(0, 0, 900, 600))
	got = Downscale(wide, 300).Bounds()
	if got.Dx() != 300 || got.Dy() != 200 {
		t.Fatalf("wide: got %v", got)
	}
	small := image.NewRGBA(image.Rect(0, 0, 10, 20))
	if Downscale(small, 300) != image.Image(small) {
		t.Fatal("small image should be returned as is")
	}
}

func TestSize(t *testing.T) {
	for _, name := range []string{"a.jpg", "a.png"} {
		w, h, err := Size(bytes.NewReader(testcbz.Image(t, name, 30, 70)))
		if err != nil || w != 30 || h != 70 {
			t.Fatalf("%s: %d x %d, %v", name, w, h, err)
		}
	}
}

func TestRenderBothFormatsAndCache(t *testing.T) {
	dir := t.TempDir()
	cbz := filepath.Join(dir, "book.cbz")
	testcbz.Write(t, cbz, testcbz.Mixed())

	for _, f := range []config.ImageFormat{config.FormatWebP, config.FormatAVIF} {
		cache := filepath.Join(dir, "cache-"+string(f))
		r := NewRenderer(cache, f, 60)
		data, key, err := r.Render(cbz, "3.jpg", 64)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		var cfg image.Config
		if f == config.FormatAVIF {
			cfg, err = avif.DecodeConfig(bytes.NewReader(data))
		} else {
			cfg, err = webp.DecodeConfig(bytes.NewReader(data))
		}
		if err != nil {
			t.Fatalf("%s decode: %v", f, err)
		}
		if cfg.Width != 64 || cfg.Height != 48 {
			t.Fatalf("%s: got %dx%d", f, cfg.Width, cfg.Height)
		}
		cached := filepath.Join(cache, key[:2], key+"."+string(f))
		if _, err := os.Stat(cached); err != nil {
			t.Fatalf("%s: not cached: %v", f, err)
		}
		again, _, err := r.Render(cbz, "3.jpg", 64)
		if err != nil || !bytes.Equal(again, data) {
			t.Fatalf("%s: cache read mismatch: %v", f, err)
		}
	}
}

func TestRenderMissingEntry(t *testing.T) {
	dir := t.TempDir()
	cbz := filepath.Join(dir, "book.cbz")
	testcbz.Write(t, cbz, testcbz.Mixed())
	r := NewRenderer(filepath.Join(dir, "cache"), config.FormatWebP, 60)
	if _, _, err := r.Render(cbz, "nope.jpg", 64); err == nil {
		t.Fatal("expected error")
	}
}
