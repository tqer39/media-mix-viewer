package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/fsid"

	"github.com/tqer39/media-mix-viewer/server/internal/archive"
	"github.com/tqer39/media-mix-viewer/server/internal/imaging"
	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

var (
	ErrUnavailable = errors.New("mount unavailable")
	ErrReplacement = errors.New("mount or catalogue changed")
	ErrIncomplete  = errors.New("incomplete mount scan")
	// Only a verified, unchanged root may recover visibility on partial scans.
	errIncompleteOnline = fmt.Errorf("%w: verified root", ErrIncomplete)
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
	// editing: an unfinished page edit still decides which file is the book.
	editing bool
}

// Scan walks root for .cbz files and brings the catalogue in line with it. Archives
// whose size and mtime are unchanged are skipped; the archives are only read.
func Scan(ctx context.Context, db *sql.DB, root string, log *slog.Logger) (ScanResult, error) {
	return scanRoot(ctx, db, RootLibrary, root, log, nil, ScanResult{}, false)
}

func scanRoot(ctx context.Context, db *sql.DB, id, root string, log *slog.Logger, onProgress func(ScanResult), res ScanResult, rebaseline bool) (ScanResult, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return res, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() { _ = dir.Close() }()
	before, err := dir.Stat(".")
	if err != nil {
		return res, err
	}
	identity, err := fsid.RootID(dir)
	if err != nil {
		return res, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	var previous string
	err = db.QueryRowContext(ctx, `SELECT identity FROM mount_identity WHERE id=?`, id).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return res, err
	}
	changed := previous != "" && identity != previous
	if changed && !rebaseline {
		return res, ErrReplacement
	}
	known := map[string]existing{}
	rows, err := db.QueryContext(ctx, `SELECT id, rel_path, size, mtime_ns, id IN (SELECT book FROM page_swap) FROM books WHERE root = ?`, id)
	if err != nil {
		return res, err
	}
	for rows.Next() {
		var e existing
		var rel string
		if err := rows.Scan(&e.id, &rel, &e.size, &e.mtimeNs, &e.editing); err != nil {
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
		if onProgress != nil {
			onProgress(res)
		}
		if rel == "." {
			if walkErr != nil {
				return fmt.Errorf("%w: %w", ErrUnavailable, walkErr)
			}
			return nil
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
		if !changed && prev.editing {
			res.Unchanged++
			return nil
		}
		if !changed && d.Type()&os.ModeSymlink == 0 && ok && prev.size == info.Size() && prev.mtimeNs == info.ModTime().UnixNano() {
			file, openErr := dir.Open(filepath.FromSlash(rel))
			if openErr != nil {
				log.Warn("scan: cannot open archive", "path", rel, "err", openErr)
				res.Failed++
				return nil
			}
			file.Close()
			res.Unchanged++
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
		return res, ErrUnavailable
	}
	if (changed || !overlap) && (!rebaseline || len(seen) == 0 || incomplete || res.Failed != initialFailures) {
		return res, ErrReplacement
	}
	// Keep replacement metadata out of the live catalogue until every
	// archive has been read. Never hold a SQLite transaction over filesystem I/O.
	type stagedBook struct {
		candidate
		book bookRead
	}
	var staged []stagedBook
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
		book, err := readBook(dir, c.rel)
		if err == nil && rebaseline {
			staged = append(staged, stagedBook{c, book})
			continue
		}
		if err == nil {
			err = indexBook(ctx, db, id, c.rel, c.size, c.mtime, book.pages, true, book.comic)
		}
		if err != nil {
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
	if !sameRoot() {
		return res, ErrUnavailable
	}
	if incomplete || res.Failed != initialFailures {
		if previous != "" && !changed && overlap {
			return res, errIncompleteOnline
		}
		return res, ErrIncomplete
	}
	// On migration, missing paths without a recorded identity require
	// confirmation before any destructive reconciliation.
	if previous == "" && !rebaseline {
		for rel := range known {
			if !seen[rel] {
				return res, ErrReplacement
			}
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback() }()
	final := res
	for _, b := range staged {
		if err := saveBook(ctx, tx, id, b.rel, b.size, b.mtime, b.book.pages, true, b.book.comic); err != nil {
			return res, err
		}
		if _, ok := known[b.rel]; ok {
			final.Updated++
		} else {
			final.Added++
		}
	}
	for rel, e := range known {
		if seen[rel] || e.editing {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM books WHERE id = ?`, e.id); err != nil {
			return res, err
		}
		if err := afterRemoval(ctx, tx, e.id, ID("series", id, seriesPath(rel))); err != nil {
			return res, err
		}
		final.Removed++
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM series WHERE root=? AND id NOT IN (SELECT DISTINCT series_id FROM books WHERE root=?)`, id, id)
	if err != nil {
		return res, err
	}
	if len(seen) > 0 {
		if _, err = tx.ExecContext(ctx, `INSERT INTO mount_identity VALUES (?,?) ON CONFLICT(id) DO UPDATE SET identity=excluded.identity`, id, identity); err != nil {
			return res, err
		}
	}
	if err = tx.Commit(); err != nil {
		return res, err
	}
	return final, nil
}

// afterRemoval follows the removal of the row of a book.
func afterRemoval(ctx context.Context, tx *sql.Tx, book, series string) error {
	if err := forgetPlainPages(ctx, tx, book); err != nil {
		return err
	}
	return markStale(ctx, tx, series, "series") // it lists its books' people
}

type pageRow struct {
	name          string
	width, height int
}

// bookRead is what one archive read yields. comic is nil when the archive has
// no usable ComicInfo.xml.
type bookRead struct {
	pages []pageRow
	comic *metadata.Extract
}

func readBook(dir *os.Root, rel string) (bookRead, error) {
	var pages []pageRow
	file, err := dir.Open(filepath.FromSlash(rel))
	if err != nil {
		return bookRead{}, err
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
		return bookRead{}, err
	}
	comic, err := readComicInfo(file)
	if err != nil {
		// The pages are fine; leave ComicInfo.xml for the batch job to retry.
		comic = unreadComic
	}
	return bookRead{pages, comic}, nil
}

// unreadComic marks a book whose ComicInfo.xml could not be read (an I/O
// error, not a missing or broken file). It stays pending for a retry.
var unreadComic = &metadata.Extract{}

// An invalid document is not evidence that a field was deliberately cleared.
// Unlike transient I/O errors, retry it only after the archive changes.
var invalidComic = &metadata.Extract{}

// readComicInfo reads only ComicInfo.xml through the archive's directory.
// A missing file is a successful empty result. Read errors are retriable.
func readComicInfo(file *os.File) (*metadata.Extract, error) {
	data, err := archive.ReadComicInfo(file, metadata.MaxComicInfo)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, nil
	}
	e, err := metadata.ParseComicInfo(data)
	if err != nil {
		return invalidComic, nil
	}
	return &e, nil
}

func indexBook(ctx context.Context, db *sql.DB, id, rel string, size, mtimeNs int64, pages []pageRow, allowUpdate bool, comic *metadata.Extract) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := saveBook(ctx, tx, id, rel, size, mtimeNs, pages, allowUpdate, comic); err != nil {
		return err
	}
	if !allowUpdate {
		if _, err := tx.ExecContext(ctx, "DELETE FROM pending_publications WHERE root=? AND target=?", id, rel); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func seriesPath(rel string) string {
	if dir := path.Dir(rel); dir != "." {
		return dir
	}
	return ""
}

func saveBook(ctx context.Context, tx *sql.Tx, id, rel string, size, mtimeNs int64, pages []pageRow, allowUpdate bool, comic *metadata.Extract) error {
	seriesRel := seriesPath(rel)
	seriesTitle := seriesRel
	if seriesTitle == "" {
		seriesTitle = "/"
	}
	seriesID := ID("series", id, seriesRel)
	bookID := ID("book", id, rel)
	// An adopted book keeps its original ID. Never let its former path
	// overwrite the new volume if an old copy reappears.
	var adopted string
	err := tx.QueryRowContext(ctx, "SELECT book FROM adopted_books WHERE root=? AND rel=?", id, rel).Scan(&adopted)
	switch {
	case err == nil:
		if !allowUpdate {
			return ErrPageConflict
		}
		bookID = adopted
	case errors.Is(err, sql.ErrNoRows):
		var reserved bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM adopted_books WHERE book=?)", bookID).Scan(&reserved); err != nil {
			return err
		}
		if reserved {
			return ErrPageConflict
		}
	default:
		return err
	}
	title := strings.TrimSuffix(path.Base(rel), path.Ext(rel))

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO series (id, root, rel_path, title) VALUES (?, ?, ?, ?) ON CONFLICT(id) DO NOTHING`,
		seriesID, id, seriesRel, seriesTitle); err != nil {
		return err
	}
	if err := orderPages(ctx, tx, bookID, pages); err != nil {
		return err
	}
	// Scans refresh existing metadata. Imports must never inherit a book's
	// pages or reading state if a competing transaction registered its path.
	query := `INSERT INTO books (id, series_id, root, rel_path, title, size, mtime_ns, page_count)
 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`
	if allowUpdate {
		query += ` ON CONFLICT(id) DO UPDATE SET size = excluded.size, mtime_ns = excluded.mtime_ns,
 page_count = excluded.page_count, title = excluded.title`
	}
	if _, err := tx.ExecContext(ctx, query,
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
	return storeComicInfo(ctx, tx, bookID, seriesID, size, mtimeNs, comic)
}

// ErrNotFound is returned when a series, book or page does not exist.
var ErrNotFound = errors.New("not found")
