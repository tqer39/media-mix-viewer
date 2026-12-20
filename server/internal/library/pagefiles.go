package library

import (
	"archive/zip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/tqer39/media-mix-viewer/server/internal/archive"
	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
)

var ErrPageConflict = errors.New("page edit conflict")

// Never follow a configured symlink, including one in a parent directory.
func pageRoot(path string, private bool) (*os.Root, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || !filepath.IsAbs(path) || resolved != filepath.Clean(path) {
		return nil, ErrPageConflict
	}
	st, err := os.Stat(path)
	if err != nil || !st.IsDir() || (private && runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0) {
		return nil, ErrPageConflict
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	actual, err := root.Stat(".")
	if err != nil || !os.SameFile(st, actual) {
		_ = root.Close()
		return nil, ErrPageConflict
	}
	return root, nil
}

func pageFile(dir *os.Root, name string) (*os.File, string, error) {
	st, err := dir.Lstat(name)
	if err != nil {
		return nil, "", err
	}
	if !st.Mode().IsRegular() {
		return nil, "", ErrPageConflict
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, "", err
	}
	actual, err := f.Stat()
	id, idErr := fsid.ID(f)
	if err != nil || idErr != nil || !os.SameFile(st, actual) || !fsid.SingleLink(f) {
		_ = f.Close()
		return nil, "", ErrPageConflict
	}
	return f, id, nil
}

func fileDigest(f *os.File) (string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

// Flush and verify the persisted bytes before publishing a replacement.
func stageFile(dir *os.Root, name string, write func(*os.File) error) (string, string, error) {
	f, err := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return "", "", err
	}
	err = write(f)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err == nil {
		err = syncPublication(dir, name)
	}
	if err != nil {
		_ = dir.Remove(name)
		return "", "", err
	}
	check, id, err := pageFile(dir, name)
	if err != nil {
		return "", "", err
	}
	defer check.Close()
	sum, err := fileDigest(check)
	return sum, id, err
}

func duplicate(f *os.File) func(*os.File) error {
	return func(out *os.File) error {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		_, err := io.Copy(out, f)
		return err
	}
}

// Copy compressed records verbatim, including all non-image entries. Refuse
// duplicate image names because the catalogue addresses entries by name.
func omitPages(src, dst *os.File, names []string, first, last int) error {
	st, err := src.Stat()
	if err != nil || !directoryAllowed(src, st.Size()) {
		return ErrPageConflict
	}
	zr, err := zip.NewReader(src, st.Size())
	if err != nil {
		return err
	}
	order := make(map[string]int, len(names))
	for i, name := range names {
		if _, duplicate := order[name]; duplicate {
			return ErrPageConflict
		}
		order[name] = i
	}
	zw := zip.NewWriter(dst)
	if err := zw.SetComment(zr.Comment); err != nil {
		return err
	}
	for _, entry := range zr.File {
		if !entry.FileInfo().IsDir() && archive.IsImage(entry.Name) {
			i, ok := order[entry.Name]
			if !ok {
				return ErrPageConflict
			}
			delete(order, entry.Name)
			if first <= i && i <= last {
				continue
			}
		}
		if err := zw.Copy(entry); err != nil {
			return err
		}
	}
	if len(order) != 0 {
		return ErrPageConflict
	}
	return zw.Close()
}
