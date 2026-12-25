package library

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"image"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/archive"
	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
)

// ErrRollbackPending means the caller must retain the staged file and
// retry removing the unindexed target before resuming or discarding it.
var ErrRollbackPending = errors.New("published link cleanup pending")

// UndoPublication removes only the link belonging to the failed publication.
// A different object at the same name is never ours to remove.
func UndoPublication(dir *os.Root, target string, source os.FileInfo) error {
	current, err := dir.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !os.SameFile(source, current) {
		return nil
	}
	return dir.Remove(target)
}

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

// New rows must not establish overlap for a later scan when all previously
// indexed books have disappeared. Release SQLite before each filesystem call
// and stop at the first match, without walking or indexing the mount.
func (s *Store) checkCatalogue(ctx context.Context, dir *os.Root, id string) error {
	after := ""
	for {
		var rel string
		var size, mtime int64
		err := s.DB.QueryRowContext(ctx, `SELECT rel_path,size,mtime_ns FROM books
 WHERE root=? AND rel_path>? ORDER BY rel_path LIMIT 1`, id, after).Scan(&rel, &size, &mtime)
		if errors.Is(err, sql.ErrNoRows) {
			if after == "" {
				return nil
			}
			return ErrReplacement
		}
		if err != nil {
			return err
		}
		after = rel
		if matchesBook(dir, rel, size, mtime) {
			return nil
		}
	}
}

// A symlinked directory is not traversed by the scanner, so a book under
// one cannot serve as proof of overlap.
func matchesBook(dir *os.Root, rel string, size, mtime int64) bool {
	if !fs.ValidPath(rel) {
		return false
	}
	name := filepath.FromSlash(rel)
	info, err := dir.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() != size || info.ModTime().UnixNano() != mtime {
		return false
	}
	for parent := filepath.Dir(name); parent != "."; parent = filepath.Dir(parent) {
		st, err := dir.Lstat(parent)
		if err != nil || !st.IsDir() {
			return false
		}
	}
	return true
}

// CheckImportTarget protects temporarily absent catalogue entries. Probe
// the staging name in this directory: a network share may use different
// case semantics from the OS running the server.
func (s *Store) CheckImportTarget(ctx context.Context, id, target string, dir *os.Root, part string) error {
	alt := strings.ToUpper(part)
	if alt == part {
		alt = strings.ToLower(part)
	}
	_, err := dir.Lstat(alt)
	if errors.Is(err, fs.ErrNotExist) {
		var exists bool
		if err := s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM books WHERE root=? AND rel_path=?)", id, target).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return fs.ErrExist
		}
		return nil
	}
	if err != nil {
		return err
	}
	// SQLite NOCASE covers ASCII only. Compare root-level names with
	// Unicode simple folding, without opening or scanning any books.
	rows, err := s.DB.QueryContext(ctx, "SELECT rel_path FROM books WHERE root=? AND instr(rel_path,'/')=0", id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var rel string
		if err := rows.Scan(&rel); err != nil {
			return err
		}
		if strings.EqualFold(rel, target) {
			return fs.ErrExist
		}
	}
	return rows.Err()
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
	slices.SortStableFunc(pages, func(a, b pageRow) int { return archive.ComparePages(a.name, b.name) })
	st, err := file.Stat()
	if err != nil || st.Size() != size {
		return ErrInvalidArchive
	}
	current, err := dir.Lstat(part)
	if err != nil || !os.SameFile(st, current) || !fsid.SingleLink(file) {
		return ErrInvalidArchive
	}
	m, ok := s.Mount(id)
	if !ok || !m.CanImport() || ctx.Err() != nil {
		return ErrUnavailable
	}
	// More than the server needs: each upload request compared, and recheck below
	// does again. It stays so that Publish is safe by itself for any new caller,
	// and refuses before the slower checks. No test fails without its refusal.
	claim, err := s.allowImport(ctx, id)
	if err != nil {
		return err
	}
	if err := s.CheckImportTarget(ctx, id, target, dir, part); err != nil {
		return err
	}
	if err := s.checkCatalogue(ctx, dir, id); err != nil {
		return err
	}
	pinned, err := dir.Stat(".")
	if err != nil {
		return ErrUnavailable
	}
	currentRoot, err := os.Stat(m.Path)
	if err != nil || !os.SameFile(pinned, currentRoot) {
		return ErrUnavailable
	}
	// Persist the staging witness before recording intent and the new link
	// before committing the catalogue transaction.
	if err = syncPublication(dir, part); err != nil {
		return err
	}
	if err = s.recheck(ctx, claim); err != nil {
		return err
	}
	if err = s.recordPublication(ctx, dir, id, part, target, file); err != nil {
		return err
	}
	if err = dir.Link(part, target); err != nil {
		return errors.Join(err, ErrRollbackPending)
	}
	if err = syncPublication(dir, part); err != nil {
		return errors.Join(err, ErrRollbackPending)
	}
	if err = indexBook(ctx, s.DB, id, target, size, st.ModTime().UnixNano(), pages, false, nil); err != nil {
		return errors.Join(err, ErrRollbackPending)
	}
	return nil
}
