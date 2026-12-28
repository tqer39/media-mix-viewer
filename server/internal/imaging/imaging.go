// Package imaging produces downscaled page images and caches them on disk.
//
// The caching scheme follows thumbnail_bytes from tqer39/media-server
// (komga_packager/webui/thumbs.py): the key covers the archive identity (path, size,
// mtime) plus the entry and encoder settings, so replacing an archive retires its old
// renditions without an explicit purge. Encoding uses libwebp and libavif compiled to
// WebAssembly (github.com/gen2brain/webp, github.com/gen2brain/avif), so the binary
// needs neither cgo nor system libraries.
package imaging

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif" // register decoders for page formats found in CBZ files
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/gen2brain/avif"
	"github.com/gen2brain/webp"
	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"

	"github.com/tqer39/media-mix-viewer/server/internal/archive"
	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
)

// Bump when encoder settings change so stale cache entries are not reused.
const cacheVersion = 1

// Downscale shrinks img so that neither edge exceeds maxEdge. It never upscales.
func Downscale(img image.Image, maxEdge int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxEdge && h <= maxEdge {
		return img
	}
	if w >= h {
		h = max(1, h*maxEdge/w)
		w = maxEdge
	} else {
		w = max(1, w*maxEdge/h)
		h = maxEdge
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}

// Encode writes img in the requested format.
func Encode(w io.Writer, img image.Image, format config.ImageFormat, quality int) error {
	switch format {
	case config.FormatAVIF:
		return avif.Encode(w, img, avif.Options{Quality: quality, Speed: 8, ChromaSubsampling: image.YCbCrSubsampleRatio420})
	case config.FormatWebP:
		return webp.Encode(w, img, webp.Options{Quality: quality, Method: 4})
	default:
		return fmt.Errorf("unsupported format %q", format)
	}
}

// Renderer turns archive pages into cached, downscaled images.
type Renderer struct {
	CacheDir string
	Format   config.ImageFormat
	Quality  int
	sem      chan struct{}
}

// NewRenderer returns a Renderer that encodes at most GOMAXPROCS images at once;
// encoding is CPU bound and memory hungry, so unbounded parallelism only hurts.
func NewRenderer(cacheDir string, format config.ImageFormat, quality int) *Renderer {
	return &Renderer{
		CacheDir: cacheDir, Format: format, Quality: quality,
		sem: make(chan struct{}, runtime.GOMAXPROCS(0)),
	}
}

// Key identifies one rendition. It changes whenever the archive is replaced.
func (r *Renderer) Key(cbzPath, name string, maxEdge int) (string, error) {
	file, err := os.Open(cbzPath)
	if err != nil {
		return "", err
	}
	defer file.Close()
	return r.fileKey(file, name, maxEdge)
}
func (r *Renderer) fileKey(file *os.File, name string, maxEdge int) (string, error) {
	st, err := file.Stat()
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(file.Name())
	if err != nil {
		return "", err
	}
	identity, err := fsid.ID(file)
	if err != nil {
		return "", err
	}
	raw := fmt.Sprintf("%d|%s|%d|%d|%s|%d|%s|%d|%s",
		cacheVersion, abs, st.ModTime().UnixNano(), st.Size(), name, maxEdge, r.Format, r.Quality, identity)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:]), nil
}

// Render returns the page shrunk to maxEdge and encoded in the configured format,
// using the disk cache when possible. The archive is only read.
func (r *Renderer) Render(cbzPath, name string, maxEdge int) ([]byte, string, error) {
	file, err := os.Open(cbzPath)
	if err != nil {
		return nil, "", err
	}
	defer file.Close()
	return r.RenderFile(file, name, maxEdge)
}

// Shrink encodes an image that is already read, and keeps nothing on the disk.
func (r *Renderer) Shrink(raw []byte, maxEdge int) ([]byte, error) {
	r.sem <- struct{}{}
	defer func() { <-r.sem }()
	img, err := Decode(raw)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	err = Encode(&buf, Downscale(img, maxEdge), r.Format, r.Quality)
	return buf.Bytes(), err
}

func (r *Renderer) RenderFile(file *os.File, name string, maxEdge int) ([]byte, string, error) {
	key, err := r.fileKey(file, name, maxEdge)
	if err != nil {
		return nil, "", err
	}
	// Two-level fan-out keeps directory listings small for large libraries.
	cached := filepath.Join(r.CacheDir, key[:2], key+"."+string(r.Format))
	if b, err := os.ReadFile(cached); err == nil {
		return b, key, nil
	}

	raw, err := archive.ReadPageFile(file, name)
	if err != nil {
		return nil, "", err
	}

	r.sem <- struct{}{}
	defer func() { <-r.sem }()

	img, err := Decode(raw)
	if err != nil {
		return nil, "", fmt.Errorf("decode %s: %w", name, err)
	}
	var buf bytes.Buffer
	if err := Encode(&buf, Downscale(img, maxEdge), r.Format, r.Quality); err != nil {
		return nil, "", err
	}
	data := buf.Bytes()

	if err := os.MkdirAll(filepath.Dir(cached), 0o755); err == nil {
		tmp, err := os.CreateTemp(filepath.Dir(cached), ".tmp-*")
		if err == nil {
			_, werr := tmp.Write(data)
			cerr := tmp.Close()
			if werr == nil && cerr == nil {
				_ = os.Rename(tmp.Name(), cached)
			} else {
				_ = os.Remove(tmp.Name())
			}
		}
	}
	return data, key, nil
}
