package library

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/archive"
	"github.com/tqer39/media-mix-viewer/server/internal/imaging"
)

// ScanResult summarises one scan.
type ScanResult struct {
	Added, Updated, Unchanged, Removed, Failed int
}

// Seen is the number of archives looked at so far.
func (r ScanResult) Seen() int {
	return r.Added + r.Updated + r.Unchanged + r.Failed
}

// progressEvery is how often a long scan reports how far it has got.
const progressEvery = 30 * time.Second

type existing struct {
	id      string
	size    int64
	mtimeNs int64
}

// Scan walks root for .cbz files and brings the catalogue in line with it. Archives
// whose size and mtime are unchanged are skipped; the archives are only read.
func Scan(ctx context.Context, db *sql.DB, root string, log *slog.Logger) (ScanResult, error) {
	return scanRoot(ctx, db, RootLibrary, root, log, nil, ScanResult{}, false)
}

func scanRoot(ctx context.Context, db *sql.DB, id, root string, log *slog.Logger, onProgress func(ScanResult), res ScanResult, rebaseline bool) (ScanResult, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return res, err
	}
	defer func() { _ = dir.Close() }()
	before, err := dir.Stat(".")
	if err != nil {
		return res, err
	}
	known := map[string]existing{}
	rows, err := db.QueryContext(ctx, `SELECT id, rel_path, size, mtime_ns FROM books WHERE root = ?`, id)
	if err != nil {
		return res, err
	}
	for rows.Next() {
		var e existing
		var rel string
		if err := rows.Scan(&e.id, &rel, &e.size, &e.mtimeNs); err != nil {
			rows.Close()
			return res, err
		}
		known[rel] = e
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return res, err
	}

	// Stage metadata until the actual walk establishes overlap. No new row
	// may become evidence of a match on a later scan after a rejected walk.
	type candidate struct {
		rel         string
		size, mtime int64
	}
	var pending []candidate
	seen := map[string]bool{}
	overlap := len(known) == 0
	incomplete := false
	initialFailures := res.Failed
	walkErr := fs.WalkDir(dir.FS(), ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if rel == "." {
			return walkErr
		}
		if walkErr != nil {
			log.Warn("scan: unreadable entry", "path", rel, "err", walkErr)
			incomplete = true
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() || !strings.EqualFold(path.Ext(rel), ".cbz") {
			return nil
		}
		info, err := dir.Stat(filepath.FromSlash(rel))
		if err != nil {
			log.Warn("scan: cannot stat archive", "path", rel, "err", err)
			res.Failed++
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		seen[rel] = true
		prev, ok := known[rel]
		if ok {
			overlap = true
		}
		if ok && prev.size == info.Size() && prev.mtimeNs == info.ModTime().UnixNano() {
			res.Unchanged++
			if onProgress != nil {
				onProgress(res)
			}
			return nil
		}
		pending = append(pending, candidate{rel, info.Size(), info.ModTime().UnixNano()})
		return nil
	})
	if walkErr != nil {
		return res, walkErr
	}
	sameRoot := func() bool {
		after, err := os.Stat(root)
		return err == nil && os.SameFile(before, after)
	}
	if !sameRoot() {
		return res, errors.New("mount changed")
	}
	if !overlap && (!rebaseline || len(seen) == 0 || incomplete || res.Failed != initialFailures) {
		return res, errors.New("no previously indexed archives found")
	}
	start := time.Now()
	lastReport := start
	for _, c := range pending {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if onProgress != nil {
			onProgress(res)
		}
		if now := time.Now(); now.Sub(lastReport) >= progressEvery {
			lastReport = now
			log.Info("scan progress", "seen", res.Seen(), "added", res.Added, "updated", res.Updated, "failed", res.Failed, "elapsed", now.Sub(start).Round(time.Second))
		}
		if err := indexBook(ctx, db, dir, id, c.rel, c.size, c.mtime); err != nil {
			log.Warn("scan: cannot index archive", "path", c.rel, "err", err)
			res.Failed++
			continue
		}
		if _, ok := known[c.rel]; ok {
			res.Updated++
		} else {
			res.Added++
		}
	}
	if incomplete || res.Failed != initialFailures {
		return res, errors.New("incomplete mount scan")
	}
	if !sameRoot() {
		return res, errors.New("mount changed")
	}
	for rel, e := range known {
		if seen[rel] {
			continue
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM books WHERE id = ?`, e.id); err != nil {
			return res, err
		}
		res.Removed++
	}
	_, err = db.ExecContext(ctx, `DELETE FROM series WHERE root=? AND id NOT IN (SELECT DISTINCT series_id FROM books WHERE root=?)`, id, id)
	return res, err
}

type pageRow struct {
	name          string
	width, height int
}

func indexBook(ctx context.Context, db *sql.DB, dir *os.Root, id, rel string, size, mtimeNs int64) error {
	var pages []pageRow
	file, err := dir.Open(filepath.FromSlash(rel))
	if err != nil {
		return err
	}
	defer file.Close()
	err = archive.WalkFile(file, func(p archive.PageEntry, r io.Reader) error {
		w, h, err := imaging.Size(r)
		if err != nil {
			w, h = 0, 0 // unreadable page: keep it, the reader shows it as a single page
		}
		pages = append(pages, pageRow{p.Name, w, h})
		return nil
	})
	if err != nil {
		return err
	}

	seriesRel := path.Dir(rel)
	if seriesRel == "." {
		seriesRel = ""
	}
	seriesTitle := seriesRel
	if seriesTitle == "" {
		seriesTitle = "/"
	}
	seriesID := ID("series", id, seriesRel)
	bookID := ID("book", id, rel)
	title := strings.TrimSuffix(path.Base(rel), path.Ext(rel))

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO series (id, root, rel_path, title) VALUES (?, ?, ?, ?) ON CONFLICT(id) DO NOTHING`,
		seriesID, id, seriesRel, seriesTitle); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO books (id, series_id, root, rel_path, title, size, mtime_ns, page_count)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET size = excluded.size, mtime_ns = excluded.mtime_ns,
		  page_count = excluded.page_count, title = excluded.title`,
		bookID, seriesID, id, rel, title, size, mtimeNs, len(pages)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM pages WHERE book_id = ?`, bookID); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO pages (book_id, idx, name, width, height) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i, p := range pages {
		if _, err := stmt.ExecContext(ctx, bookID, i, p.name, p.width, p.height); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ErrNotFound is returned when a series, book or page does not exist.
var ErrNotFound = errors.New("not found")
