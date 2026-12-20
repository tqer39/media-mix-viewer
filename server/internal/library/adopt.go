package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
)

// AdoptBook runs offline. Both archives must exist at the same relative path.
// It never modifies the source, scans a mount or copies a second book.
func (s *Store) AdoptBook(ctx context.Context, id, target, backup string) error {
	m, ok := s.Mount(target)
	if !ok || !m.PageEdit || target == RootLibrary {
		return ErrPageConflict
	}
	var source, rel, previousSeries, expected, sourceIdentity string
	var size, mtime int64
	err := s.DB.QueryRowContext(ctx, `SELECT b.root,b.rel_path,b.series_id,b.size,b.mtime_ns,m.identity,n.identity
 FROM visible_books b JOIN mount_identity m ON b.root=m.id
 JOIN mount_identity n ON n.id=? JOIN mounts t ON t.id=n.id AND t.enabled AND t.configured
 WHERE b.id=?`, target, id).Scan(&source, &rel, &previousSeries, &size, &mtime, &sourceIdentity, &expected)
	if err != nil {
		return err
	}
	old, ok := s.Mount(source)
	if !ok || old.PageEdit || !filepath.IsLocal(rel) || source == target {
		return ErrPageConflict
	}
	var digest string
	var copyTime int64
	for _, v := range []struct{ path, identity string }{{old.Path, sourceIdentity}, {m.Path, expected}} {
		dir, err := pageRoot(v.path, false)
		if err != nil {
			return err
		}
		defer func() { _ = dir.Close() }()
		identity, err := fsid.RootID(dir)
		if err != nil || identity != v.identity {
			return ErrPageConflict
		}
		st, err := dir.Stat(filepath.FromSlash(rel))
		if err != nil || !matchesBook(dir, rel, size, st.ModTime().UnixNano()) {
			return ErrPageConflict
		}
		f, _, err := pageFile(dir, filepath.FromSlash(rel))
		if err != nil {
			return err
		}
		sum, err := fileDigest(f)
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
		if digest == "" {
			if st.ModTime().UnixNano() != mtime {
				return ErrPageConflict
			}
			digest = sum
		} else if digest != sum {
			return ErrPageConflict
		}
		copyTime = st.ModTime().UnixNano()
	}
	// VACUUM INTO includes committed WAL frames. Require a new, private path.
	if !filepath.IsAbs(backup) {
		return ErrPageConflict
	}
	parent, err := pageRoot(filepath.Dir(backup), true)
	if err != nil {
		return err
	}
	defer func() { _ = parent.Close() }()
	if _, err = os.Lstat(backup); !errors.Is(err, os.ErrNotExist) {
		return ErrPageConflict
	}
	if _, err = s.DB.ExecContext(ctx, "VACUUM INTO ?", backup); err != nil {
		return err
	}
	if err = syncPublication(parent, filepath.Base(backup)); err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	series := seriesPath(rel)
	title := series
	if strings.TrimSpace(title) == "" {
		title = "/"
	}
	sid := ID("series", target, series)
	if _, err = tx.Exec("INSERT INTO adopted_books VALUES(?,?,?)", id, target, rel); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT OR IGNORE INTO series(id,root,rel_path,title) VALUES(?,?,?,?)", sid, target, series, title); err != nil {
		return err
	}
	result, err := tx.Exec("UPDATE books SET root=?,series_id=?,mtime_ns=? WHERE id=? AND root=? AND rel_path=?", target, sid, copyTime, id, source, rel)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return ErrPageConflict
	}
	if _, err = tx.Exec("DELETE FROM series WHERE id=? AND NOT EXISTS(SELECT 1 FROM books WHERE series_id=?)", previousSeries, previousSeries); err != nil {
		return err
	}
	return tx.Commit()
}
