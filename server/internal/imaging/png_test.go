package imaging

import (
	"bytes"
	"image/png"
	"path/filepath"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

func TestBadCRCPNG(t *testing.T) {
	raw := testcbz.BadCRCPNG(t, 40, 70)
	if _, err := png.Decode(bytes.NewReader(raw)); err == nil {
		t.Fatal("fixture should be rejected by the standard decoder")
	}

	w, h, err := Size(bytes.NewReader(raw))
	if err != nil || w != 40 || h != 70 {
		t.Fatalf("size: %dx%d %v", w, h, err)
	}
	img, err := Decode(raw)
	if err != nil || img.Bounds().Dx() != 40 || img.Bounds().Dy() != 70 {
		t.Fatalf("decode: %v", err)
	}

	dir := t.TempDir()
	cbz := filepath.Join(dir, "book.cbz")
	testcbz.WriteEntries(t, cbz, []testcbz.Entry{{Name: "01.png", Data: raw}})
	r := NewRenderer(filepath.Join(dir, "cache"), config.FormatWebP, 60)
	if _, _, err := r.Render(cbz, "01.png", 32); err != nil {
		t.Fatalf("render: %v", err)
	}
}

func TestBrokenImagesStillFail(t *testing.T) {
	good := testcbz.Image(t, "x.png", 20, 20)
	for name, raw := range map[string][]byte{
		"truncated png": good[:len(good)/2],
		"not an image":  []byte("hello"),
	} {
		if _, err := Decode(raw); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if _, _, err := Size(bytes.NewReader([]byte("hello"))); err == nil {
		t.Error("size of garbage should fail")
	}
}
