package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
)

// Reading ComicInfo.xml for books catalogued before automatic metadata
// existed. Each batch opens only the archives it needs, reads their
// directory and the one entry, and records the result together with the
// archive's size and modification time. Books whose file changed since the
// last scan are left for the scan. Progress is kept in the database, so a
// stopped run resumes where it stopped.

var currentStamp = fmt.Sprintf(`json_array(b.size, b.mtime_ns, %d)`, comicFormat)

// pendingComic selects visible books whose ComicInfo.xml has not been read
// for their current file.
var pendingComic = ` FROM visible_books b LEFT JOIN work_meta m ON m.work_id=b.id
 WHERE COALESCE(m.comic_stamp,'') <> ` + currentStamp + `
 AND b.root NOT IN (SELECT root FROM unavailable_roots)`

// PendingComicInfo counts books still waiting for ComicInfo.xml and all
// visible books.
func (s *Store) PendingComicInfo(ctx context.Context) (pending, total int, err error) {
	if err = s.DB.QueryRowContext(ctx, `SELECT COUNT(*)`+pendingComic).Scan(&pending); err != nil {
		return 0, 0, err
	}
	err = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM visible_books WHERE root NOT IN (SELECT root FROM unavailable_roots)`).Scan(&total)
	return pending, total, err
}

type pendingBook struct {
	id, root, rel, series string
	size, mtime           int64
}

// ComicInfoReader works through pending books in ID order. Failed books are
// skipped for the rest of the run and retried by the next one.
type ComicInfoReader struct {
	s      *Store
	after  string
	unread []string
	roots  map[string]*os.Root
	broken map[string]bool
}

func (s *Store) NewComicInfoReader() *ComicInfoReader {
	return &ComicInfoReader{s: s, roots: map[string]*os.Root{}, broken: map[string]bool{}}
}

// Resume starts after the given book instead of at the first one. A run that
// ends early, as limited ones do, passes Position to the next, so that books
// that cannot be read do not keep the ones behind them from their turn.
func (r *ComicInfoReader) Resume(after string) { r.after = after }

// Position is the last book tried.
func (r *ComicInfoReader) Position() string { return r.after }

// Unread lists the books this run could not read.
func (r *ComicInfoReader) Unread() []string { return r.unread }

// StillPending returns those of the given books that still wait for
// ComicInfo.xml: neither read since, nor removed, nor on a missing mount.
func (s *Store) StillPending(ctx context.Context, ids []string) ([]string, error) {
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT b.id`+pendingComic+` AND b.id IN (SELECT value FROM json_each(?))`, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Close releases the mount handles.
func (r *ComicInfoReader) Close() {
	for _, d := range r.roots {
		_ = d.Close()
	}
}

// root opens a mount once per run and checks that it is still the
// catalogued one.
func (r *ComicInfoReader) root(ctx context.Context, id string) *os.Root {
	if d, ok := r.roots[id]; ok || r.broken[id] {
		return d
	}
	m, ok := r.s.Mount(id)
	d, err := os.OpenRoot(m.Path)
	if !ok || err != nil {
		r.broken[id] = true
		return nil
	}
	var expected string
	err = r.s.DB.QueryRowContext(ctx, `SELECT identity FROM mount_identity WHERE id=?`, id).Scan(&expected)
	if actual, idErr := fsid.RootID(d); err != nil && !errors.Is(err, sql.ErrNoRows) || idErr != nil || expected != "" && actual != expected {
		_ = d.Close()
		r.broken[id] = true
		return nil
	}
	r.roots[id] = d
	return d
}

// Next reads up to n pending books. done counts books recorded, failed books
// that could not be read; more is false once no pending book is left.
func (r *ComicInfoReader) Next(ctx context.Context, n int) (done, failed int, more bool, err error) {
	rows, err := r.s.DB.QueryContext(ctx, `SELECT b.id, b.root, b.rel_path, b.series_id, b.size, b.mtime_ns`+pendingComic+
		` AND b.id > ? ORDER BY b.id LIMIT ?`, r.after, n)
	if err != nil {
		return 0, 0, false, err
	}
	var batch []pendingBook
	for rows.Next() {
		var p pendingBook
		if err := rows.Scan(&p.id, &p.root, &p.rel, &p.series, &p.size, &p.mtime); err != nil {
			rows.Close()
			return 0, 0, false, err
		}
		batch = append(batch, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(batch) == 0 {
		return 0, 0, false, err
	}
	r.after = batch[len(batch)-1].id
	type result struct {
		pendingBook
		read bookRead
	}
	var results []result
	fail := func(p pendingBook) {
		failed++
		r.unread = append(r.unread, p.id)
	}
	// No transaction is held while archives are read.
	for _, p := range batch {
		if err := ctx.Err(); err != nil {
			return done, failed, true, err
		}
		dir := r.root(ctx, p.root)
		if dir == nil || !filepath.IsLocal(p.rel) {
			fail(p)
			continue
		}
		file, err := dir.Open(filepath.FromSlash(p.rel))
		if err != nil {
			fail(p)
			continue
		}
		st, err := file.Stat()
		if err != nil || st.Size() != p.size || st.ModTime().UnixNano() != p.mtime {
			// Changed since the scan: the next scan reads it.
			file.Close()
			fail(p)
			continue
		}
		comic, err := readComicInfo(file)
		file.Close()
		if err != nil {
			// A read error is retried by a later run.
			fail(p)
			continue
		}
		results = append(results, result{p, bookRead{comic: comic}})
	}
	err = r.s.inTx(ctx, func(tx *sql.Tx) error {
		for _, x := range results {
			var same bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM books WHERE id=? AND size=? AND mtime_ns=?)`, x.id, x.size, x.mtime).Scan(&same); err != nil {
				return err
			}
			if !same {
				fail(x.pendingBook)
				continue
			}
			if err := storeComicInfo(ctx, tx, x.id, x.series, x.size, x.mtime, x.read.comic); err != nil {
				return err
			}
			done++
		}
		return nil
	})
	if err != nil {
		return 0, failed, true, err
	}
	return done, failed, true, nil
}
