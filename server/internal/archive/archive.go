// Package archive gives read-only access to CBZ archives.
//
// Ported to Go from tqer39/media-server (komga_packager/webui/archive.py:
// list_pages, read_page, resolve_within). Pages are ordered by natural filename
// order so that 2.jpg comes before 10.jpg. Archives are only ever opened for reading.
package archive

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// ErrOutsideRoot is returned when a relative path escapes the library root.
var ErrOutsideRoot = errors.New("path escapes the library root")

// ErrNoEntry is returned when an archive has no entry with the requested name.
var ErrNoEntry = errors.New("no such entry in archive")

var imageExtensions = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true,
	".webp": true, ".bmp": true, ".avif": true,
}

// PageEntry is one page image inside a CBZ, in reading order.
type PageEntry struct {
	Name  string
	Size  int64 // stored (compressed) size
	Index int
}

// IsImage reports whether an archive entry counts as a page image, by extension.
func IsImage(name string) bool {
	return imageExtensions[strings.ToLower(path.Ext(name))]
}

// ComparePages orders the page files of a book. Stored reading positions,
// chapters, single pages and the page trash count pages in this order, so it
// must not change for a book that has any, even where it is wrong: full width
// numbers of two or more digits, and numbers of 19 or more, are out of order.
// Lists use NaturalCompare.
func ComparePages(a, b string) int {
	ca, cb := chunks(a), chunks(b)
	for i := 0; i < len(ca) && i < len(cb); i++ {
		x, y := ca[i], cb[i]
		xd, yd := isDigits(x), isDigits(y)
		switch {
		case xd && yd:
			xn, _ := strconv.ParseUint(strings.TrimLeft(x, "0")+"0", 10, 64)
			yn, _ := strconv.ParseUint(strings.TrimLeft(y, "0")+"0", 10, 64)
			if xn != yn {
				if xn < yn {
					return -1
				}
				return 1
			}
			if len(x) != len(y) {
				return len(x) - len(y)
			}
		default:
			if c := strings.Compare(strings.ToLower(x), strings.ToLower(y)); c != 0 {
				return c
			}
		}
	}
	return len(ca) - len(cb)
}

func chunks(s string) []string {
	var out []string
	start := 0
	for i, r := range s {
		if i > 0 && unicode.IsDigit(r) != unicode.IsDigit(rune(s[i-1])) {
			out = append(out, s[start:i])
			start = i
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

func isDigits(s string) bool {
	return s != "" && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsDigit(r) }) < 0
}

// ListPages returns the page images of a CBZ in natural filename order. Non-image
// entries (ComicInfo.xml and the like) and directories are skipped.
func ListPages(cbzPath string) ([]PageEntry, error) {
	zr, err := zip.OpenReader(cbzPath)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return listPages(&zr.Reader), nil
}

func listPages(zr *zip.Reader) []PageEntry {
	var pages []PageEntry
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || !IsImage(f.Name) {
			continue
		}
		pages = append(pages, PageEntry{Name: f.Name, Size: int64(f.CompressedSize64)})
	}
	slices.SortStableFunc(pages, func(a, b PageEntry) int { return ComparePages(a.Name, b.Name) })
	for i := range pages {
		pages[i].Index = i
	}
	return pages
}

// ReadPage returns the raw bytes of one entry.
func ReadPage(cbzPath, name string) ([]byte, error) {
	f, err := os.Open(cbzPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ReadPageFile(f, name)
}

func ReadPageFile(file *os.File, name string) ([]byte, error) {
	st, err := file.Stat()
	if err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(file, st.Size())
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return io.ReadAll(rc)
	}
	return nil, fmt.Errorf("%w: %s", ErrNoEntry, name)
}

// Walk opens a CBZ once and calls fn for every page in reading order with a reader
// over that entry. fn must not retain the reader.
func Walk(cbzPath string, fn func(p PageEntry, r io.Reader) error) error {
	f, err := os.Open(cbzPath)
	if err != nil {
		return err
	}
	defer f.Close()
	return WalkFile(f, fn)
}

func WalkFile(file *os.File, fn func(p PageEntry, r io.Reader) error) error {
	st, err := file.Stat()
	if err != nil {
		return err
	}
	zr, err := zip.NewReader(file, st.Size())
	if err != nil {
		return err
	}
	byName := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		byName[f.Name] = f
	}
	for _, p := range listPages(zr) {
		rc, err := byName[p.Name].Open()
		if err != nil {
			return err
		}
		err = fn(p, rc)
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// ResolveWithin resolves rel under root and refuses anything that escapes it.
// Symlinks are resolved before the check, so a link inside the library pointing
// outside of it is rejected too.
func ResolveWithin(root, rel string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if r, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = r
	}
	candidate := filepath.Join(absRoot, filepath.FromSlash(rel))
	if r, err := filepath.EvalSymlinks(candidate); err == nil {
		candidate = r
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if candidate != absRoot && !strings.HasPrefix(candidate, absRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %s", ErrOutsideRoot, rel)
	}
	return candidate, nil
}

// ReadComicInfo returns the ComicInfo.xml at the top of a CBZ, or nil if
// there is none. Only the archive's directory and that one entry are read.
func ReadComicInfo(file *os.File, maxSize int64) ([]byte, error) {
	st, err := file.Stat()
	if err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(file, st.Size())
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if !strings.EqualFold(f.Name, "ComicInfo.xml") {
			continue
		}
		if f.UncompressedSize64 > uint64(maxSize) {
			return nil, fmt.Errorf("ComicInfo.xml is larger than %d bytes", maxSize)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return io.ReadAll(io.LimitReader(rc, maxSize+1))
	}
	return nil, nil
}
