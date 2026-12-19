package library

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"image"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/archive"
	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
)

var ErrInvalidArchive = errors.New("invalid image archive")

func validatePage(f *zip.File) (pageRow, error) {
	r, err := f.Open()
	if err != nil {
		return pageRow{}, err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, 32<<20+1))
	if err != nil || len(b) > 32<<20 {
		return pageRow{}, ErrInvalidArchive
	}
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || c.Width <= 0 || c.Height <= 0 || c.Width > 16000 || c.Height > 16000 || c.Width*c.Height > 24_000_000 {
		return pageRow{}, ErrInvalidArchive
	}
	if _, _, err = image.Decode(bytes.NewReader(b)); err != nil {
		return pageRow{}, err
	}
	return pageRow{f.Name, c.Width, c.Height}, nil
}

// Publish links a fully checked archive without replacing an existing name.
// The caller reserves publication against scans and owns cleanup of the staging name.
func (s *Store) Publish(ctx context.Context, dir *os.Root, id, part, target string, file *os.File, size int64) error {
	if !directoryAllowed(file, size) {
		return ErrInvalidArchive
	}
	z, err := zip.NewReader(file, size)
	if err != nil || len(z.File) > maxEntries {
		return ErrInvalidArchive
	}
	seen := map[string]bool{}
	var pages []pageRow
	var total uint64
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:\x00") || seen[name] || f.Flags&1 != 0 {
			return ErrInvalidArchive
		}
		seen[name] = true
		if f.Mode().IsDir() && f.UncompressedSize64 == 0 && f.Mode()&os.ModeSymlink == 0 {
			continue
		}
		if !f.Mode().IsRegular() || !archive.IsImage(name) || f.UncompressedSize64 > 32<<20 {
			return ErrInvalidArchive
		}
		total += f.UncompressedSize64
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if total > 1<<30 {
			return ErrInvalidArchive
		}
		p, err := validatePage(f)
		if err != nil {
			return ErrInvalidArchive
		}
		pages = append(pages, p)
	}
	if len(pages) == 0 {
		return ErrInvalidArchive
	}
	slices.SortStableFunc(pages, func(a, b pageRow) int {
		if archive.NaturalLess(a.name, b.name) {
			return -1
		}
		if archive.NaturalLess(b.name, a.name) {
			return 1
		}
		return 0
	})
	st, err := file.Stat()
	if err != nil || st.Size() != size {
		return ErrInvalidArchive
	}
	current, err := dir.Lstat(part)
	if err != nil || !os.SameFile(st, current) || !fsid.SingleLink(file) {
		return ErrInvalidArchive
	}
	m, ok := s.Mount(id)
	if !ok || !m.Writable || ctx.Err() != nil {
		return ErrUnavailable
	}
	pinned, err := dir.Stat(".")
	if err != nil {
		return ErrUnavailable
	}
	currentRoot, err := os.Stat(m.Path)
	if err != nil || !os.SameFile(pinned, currentRoot) {
		return ErrUnavailable
	}
	if err = dir.Link(part, target); err != nil {
		return err
	}
	if err = indexBook(ctx, s.DB, id, target, size, st.ModTime().UnixNano(), pages); err != nil {
		if final, e := dir.Lstat(target); e == nil && os.SameFile(st, final) {
			_ = dir.Remove(target)
		}
		return err
	}
	return nil
}
