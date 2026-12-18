package library

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"log/slog"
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
	return ScanWithProgress(ctx, db, root, log, nil)
}

// ScanWithProgress is Scan, calling onProgress (when not nil) with the running
// totals before each archive is looked at.
func ScanWithProgress(ctx context.Context, db *sql.DB, root string, log *slog.Logger, onProgress func(ScanResult)) (ScanResult, error) {
	var res ScanResult
	known := map[string]existing{}
	rows, err := db.QueryContext(ctx, `SELECT id, rel_path, size, mtime_ns FROM books WHERE root = ?`, RootLibrary)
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

	seen := map[string]bool{}
	start := time.Now()
	lastReport := start
	walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			rel, _ := filepath.Rel(root, p)
			log.Warn("scan: cannot read", "path", filepath.ToSlash(rel), "err", err)
			if d != nil && d.IsDir() && p != root {
				return fs.SkipDir
			}
			return nil
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if d.IsDir() {
			if p != root && strings.HasPrefix(d.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.EqualFold(filepath.Ext(d.Name()), ".cbz") || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		relOS, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		rel := filepath.ToSlash(relOS)
		seen[rel] = true
		if onProgress != nil {
			onProgress(res)
		}
		if now := time.Now(); now.Sub(lastReport) >= progressEvery {
			lastReport = now
			log.Info("scan progress", "seen", res.Seen(), "added", res.Added, "updated", res.Updated,
				"failed", res.Failed, "elapsed", now.Sub(start).Round(time.Second))
		}
		info, err := d.Info()
		if err != nil {
			log.Warn("scan: cannot stat archive", "path", rel, "err", err)
			res.Failed++
			return nil
		}
		prev, ok := known[rel]
		if ok && prev.size == info.Size() && prev.mtimeNs == info.ModTime().UnixNano() {
			res.Unchanged++
			return nil
		}
		if err := indexBook(ctx, db, p, rel, info.Size(), info.ModTime().UnixNano()); err != nil {
			log.Warn("scan: cannot index archive", "path", rel, "err", err)
			res.Failed++
			return nil
		}
		if ok {
			res.Updated++
		} else {
			res.Added++
		}
		return nil
	})
	if walkErr != nil {
		return res, walkErr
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
	_, err = db.ExecContext(ctx, `DELETE FROM series WHERE id NOT IN (SELECT DISTINCT series_id FROM books)`)
	return res, err
}

type pageRow struct {
	name          string
	width, height int
}

func indexBook(ctx context.Context, db *sql.DB, absPath, rel string, size, mtimeNs int64) error {
	var pages []pageRow
	err := archive.Walk(absPath, func(p archive.PageEntry, r io.Reader) error {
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
	seriesID := ID("series", RootLibrary, seriesRel)
	bookID := ID("book", RootLibrary, rel)
	title := strings.TrimSuffix(path.Base(rel), path.Ext(rel))

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO series (id, root, rel_path, title) VALUES (?, ?, ?, ?) ON CONFLICT(id) DO NOTHING`,
		seriesID, RootLibrary, seriesRel, seriesTitle); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO books (id, series_id, root, rel_path, title, size, mtime_ns, page_count)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET size = excluded.size, mtime_ns = excluded.mtime_ns,
		  page_count = excluded.page_count, title = excluded.title`,
		bookID, seriesID, RootLibrary, rel, title, size, mtimeNs, len(pages)); err != nil {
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
