// Package testcbz builds throwaway CBZ archives with generated images for tests.
// No real artwork is ever used.
package testcbz

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// Page describes one generated page.
type Page struct {
	Name   string
	Width  int
	Height int
}

// Portrait and Landscape are convenient page sizes.
const (
	PortraitW, PortraitH   = 60, 90
	LandscapeW, LandscapeH = 120, 90
)

// Image returns encoded bytes of a solid-colour image; .png names get PNG, others JPEG.
func Image(t testing.TB, name string, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x * 3), uint8(y * 2), 128, 255})
		}
	}
	var buf bytes.Buffer
	var err error
	if filepath.Ext(name) == ".png" {
		err = png.Encode(&buf, img)
	} else {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80})
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Write creates a CBZ at path holding the given pages plus a ComicInfo.xml, which
// readers must ignore. Entries are written in the given order.
func Write(t testing.TB, path string, pages []Page) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for _, p := range pages {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: p.Name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(Image(t, p.Name, p.Width, p.Height)); err != nil {
			t.Fatal(err)
		}
	}
	w, err := zw.Create("ComicInfo.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("<ComicInfo/>")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

// Mixed returns a page list with portrait and landscape pages, named so that
// natural ordering differs from lexical ordering (2 before 10).
func Mixed() []Page {
	return []Page{
		{Name: "10.jpg", Width: PortraitW, Height: PortraitH},
		{Name: "1.jpg", Width: PortraitW, Height: PortraitH},
		{Name: "2.png", Width: PortraitW, Height: PortraitH},
		{Name: "3.jpg", Width: LandscapeW, Height: LandscapeH},
		{Name: "4.jpg", Width: PortraitW, Height: PortraitH},
	}
}

// Entry is a raw archive entry for WriteEntries.
type Entry struct {
	Name string
	Data []byte
}

// WriteEntries creates a CBZ holding exactly the given entries.
func WriteEntries(t testing.TB, path string, entries []Entry) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for _, e := range entries {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: e.Name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(e.Data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

// BadCRCPNG returns a PNG of w x h whose every chunk checksum is wrong. The pixel
// data is intact, as in files written by tools that skip the CRC.
func BadCRCPNG(t testing.TB, w, h int) []byte {
	t.Helper()
	b := Image(t, "x.png", w, h)
	pos := 8
	for pos+8 <= len(b) {
		n := int(b[pos])<<24 | int(b[pos+1])<<16 | int(b[pos+2])<<8 | int(b[pos+3])
		end := pos + 8 + n
		b[end] ^= 0xFF // flip the first CRC byte
		pos = end + 4
	}
	return b
}
