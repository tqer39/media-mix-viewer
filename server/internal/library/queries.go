package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/archive"
	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
)

// The JSON shapes below follow api/openapi.yaml.

type SeriesSummary struct {
	MountName   string `json:"mountName,omitempty"`
	ID          string `json:"id"`
	Title       string `json:"title"`
	BookCount   int    `json:"bookCount"`
	CoverBookID string `json:"coverBookId"`
}

type Progress struct {
	Page      int    `json:"page"`
	Completed bool   `json:"completed"`
	UpdatedAt string `json:"updatedAt"`
}

type BookSummary struct {
	Linked      bool      `json:"linked"`
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	SeriesID    string    `json:"seriesId"`
	SeriesTitle string    `json:"seriesTitle"`
	PageCount   int       `json:"pageCount"`
	Progress    *Progress `json:"progress"`
}

type SeriesDetail struct {
	ID    string        `json:"id"`
	Title string        `json:"title"`
	Books []BookSummary `json:"books"`
}

type Page struct {
	Index  int `json:"index"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

type BookSettings struct {
	Shift       bool  `json:"shift"`
	SinglePages []int `json:"singlePages"`
}

type BookDetail struct {
	BookSummary
	Pages    []Page       `json:"pages"`
	Settings BookSettings `json:"settings"`
	Segments []Segment    `json:"segments"`
}

type ContinueItem struct {
	Book     BookSummary `json:"book"`
	Progress Progress    `json:"progress"`
}

// Store answers catalogue queries.
type Store struct {
	DB    *sql.DB
	Extra []config.Mount
	Root  string // filesystem path of RootLibrary
}

// visible_series covers exactly the configured, enabled mounts (ConfigureMounts).
const seriesWithBooks = ` FROM visible_series s
	WHERE EXISTS(SELECT 1 FROM visible_books b WHERE b.series_id = s.id)`

// ListSeries returns one window of the series that have visible books, ordered by
// title and then ID so that pages of an unchanged library never overlap, and the
// number of such series.
func (s *Store) ListSeries(ctx context.Context, w Window) ([]SeriesSummary, int, error) {
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var total int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*)`+seriesWithBooks).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := w.sql()
	// Window first, so the per-series count and cover run only for the rows returned.
	rows, err := tx.QueryContext(ctx, `
		SELECT v.root, v.id, v.title,
		  (SELECT COUNT(*) FROM visible_books b WHERE b.series_id = v.id),
		  (SELECT b2.id FROM visible_books b2 WHERE b2.series_id = v.id ORDER BY b2.rel_path LIMIT 1)
		FROM (SELECT s.root, s.id, s.title`+seriesWithBooks+` ORDER BY s.title, s.id LIMIT ? OFFSET ?) v
		ORDER BY v.title, v.id`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []SeriesSummary{}
	for rows.Next() {
		var x SeriesSummary
		var root string
		if err := rows.Scan(&root, &x.ID, &x.Title, &x.BookCount, &x.CoverBookID); err != nil {
			return nil, 0, err
		}
		if m, ok := s.Mount(root); ok && len(s.Extra) > 0 {
			x.MountName = m.Name
		}
		out = append(out, x)
	}
	return out, total, rows.Err()
}

const bookSummarySelect = `
	SELECT b.id, b.title, s.id, s.title, b.page_count, p.page, p.completed, p.updated_at, EXISTS(SELECT 1 FROM visible_links WHERE source=b.id)
	FROM visible_books b JOIN visible_series s ON s.id = b.series_id
	LEFT JOIN progress p ON p.book_id = b.id`

func scanBookSummary(sc interface{ Scan(...any) error }) (BookSummary, error) {
	var b BookSummary
	var page sql.NullInt64
	var completed sql.NullBool
	var updated sql.NullString
	if err := sc.Scan(&b.ID, &b.Title, &b.SeriesID, &b.SeriesTitle, &b.PageCount, &page, &completed, &updated, &b.Linked); err != nil {
		return b, err
	}
	if page.Valid {
		b.Progress = &Progress{Page: int(page.Int64), Completed: completed.Bool, UpdatedAt: updated.String}
	}
	return b, nil
}

func (s *Store) GetSeries(ctx context.Context, id string) (SeriesDetail, error) {
	d := SeriesDetail{Books: []BookSummary{}}
	err := s.DB.QueryRowContext(ctx, `SELECT id, title FROM visible_series WHERE id = ?`, id).Scan(&d.ID, &d.Title)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	} else if err != nil {
		return d, err
	}
	rows, err := s.DB.QueryContext(ctx, bookSummarySelect+` WHERE b.series_id = ?`, id)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	for rows.Next() {
		b, err := scanBookSummary(rows)
		if err != nil {
			return d, err
		}
		d.Books = append(d.Books, b)
	}
	if err := rows.Err(); err != nil {
		return d, err
	}
	sortBooks(d.Books)
	return d, nil
}

func sortBooks(books []BookSummary) {
	// Natural order, so "Vol 2" precedes "Vol 10".
	for i := 1; i < len(books); i++ {
		for j := i; j > 0 && archive.NaturalLess(books[j].Title, books[j-1].Title); j-- {
			books[j], books[j-1] = books[j-1], books[j]
		}
	}
}

func (s *Store) GetBook(ctx context.Context, id string) (BookDetail, error) {
	var d BookDetail
	b, err := scanBookSummary(s.DB.QueryRowContext(ctx, bookSummarySelect+` WHERE b.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	} else if err != nil {
		return d, err
	}
	d.BookSummary = b
	d.Pages = make([]Page, 0, b.PageCount)
	rows, err := s.DB.QueryContext(ctx, `SELECT idx, width, height FROM pages WHERE book_id = ? ORDER BY idx`, id)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	for rows.Next() {
		var p Page
		if err := rows.Scan(&p.Index, &p.Width, &p.Height); err != nil {
			return d, err
		}
		d.Pages = append(d.Pages, p)
	}
	if err := rows.Err(); err != nil {
		return d, err
	}
	d.Settings, err = s.settings(ctx, id)
	if err != nil {
		return d, err
	}
	d.Segments, err = s.segments(ctx, id)
	return d, err
}

// OpenPage pins the archive under the registered mount, including during symlink changes.
func (s *Store) OpenPage(ctx context.Context, bookID string, index int) (file *os.File, rel, name string, err error) {
	var id, expected string
	err = s.DB.QueryRowContext(ctx, `
 SELECT b.root,b.rel_path,p.name,COALESCE(m.identity,'')
 FROM pages p JOIN visible_books b ON b.id=p.book_id
 LEFT JOIN mount_identity m ON m.id=b.root
 WHERE p.book_id=? AND p.idx=?`, bookID, index).Scan(&id, &rel, &name, &expected)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", "", ErrNotFound
	}
	if err != nil {
		return nil, "", "", err
	}
	m, ok := s.Mount(id)
	if !ok || !filepath.IsLocal(rel) {
		return nil, "", "", ErrNotFound
	}
	dir, err := os.OpenRoot(m.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", "", ErrNotFound
	}
	if err != nil {
		return nil, "", "", err
	}
	defer func() { _ = dir.Close() }()
	if expected != "" {
		actual, err := fsid.RootID(dir)
		if err != nil {
			return nil, "", "", err
		}
		if actual != expected {
			return nil, "", "", ErrNotFound
		}
	}
	file, err = dir.Open(filepath.FromSlash(rel))
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", "", ErrNotFound
	}
	if err != nil {
		return nil, "", "", err
	}
	return file, rel, name, nil
}

func (s *Store) bookExists(ctx context.Context, id string) error {
	var one int
	err := s.DB.QueryRowContext(ctx, `SELECT 1 FROM visible_books WHERE id = ?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// ErrPageOutOfRange is returned when progress points past the last page.
var ErrPageOutOfRange = errors.New("page out of range")

func (s *Store) SaveProgress(ctx context.Context, id string, page int, completed bool, now time.Time) error {
	var count int
	err := s.DB.QueryRowContext(ctx, `SELECT page_count FROM visible_books WHERE id = ?`, id).Scan(&count)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if page < 0 || (count > 0 && page >= count) {
		return ErrPageOutOfRange
	}
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO progress (book_id, page, completed, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(book_id) DO UPDATE SET page = excluded.page, completed = excluded.completed,
		  updated_at = excluded.updated_at`,
		id, page, completed, now.UTC().Format(time.RFC3339))
	return err
}

func (s *Store) settings(ctx context.Context, id string) (BookSettings, error) {
	st := BookSettings{SinglePages: []int{}}
	var raw string
	err := s.DB.QueryRowContext(ctx, `SELECT shift, single_pages FROM book_settings WHERE book_id = ?`, id).
		Scan(&st.Shift, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	} else if err != nil {
		return st, err
	}
	if err := json.Unmarshal([]byte(raw), &st.SinglePages); err != nil || st.SinglePages == nil {
		st.SinglePages = []int{}
	}
	return st, nil
}

// ErrInvalidSettings is returned when singlePages names a page outside the book.
var ErrInvalidSettings = errors.New("invalid book settings")

// SaveSettings stores the reader settings of a book. singlePages is sorted and
// de-duplicated; every index must be a page of the book.
func (s *Store) SaveSettings(ctx context.Context, id string, st BookSettings) error {
	var count int
	err := s.DB.QueryRowContext(ctx, `SELECT page_count FROM visible_books WHERE id = ?`, id).Scan(&count)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	pages := slices.Clone(st.SinglePages)
	slices.Sort(pages)
	pages = slices.Compact(pages)
	for _, p := range pages {
		if p < 0 || p >= count {
			return ErrInvalidSettings
		}
	}
	if pages == nil {
		pages = []int{}
	}
	raw, err := json.Marshal(pages)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO book_settings (book_id, shift, single_pages) VALUES (?, ?, ?)
		ON CONFLICT(book_id) DO UPDATE SET shift = excluded.shift, single_pages = excluded.single_pages`,
		id, st.Shift, string(raw))
	return err
}

// ListContinue returns started, unfinished books, most recently read first.
func (s *Store) ListContinue(ctx context.Context, limit int) ([]ContinueItem, error) {
	rows, err := s.DB.QueryContext(ctx,
		bookSummarySelect+` WHERE p.book_id IS NOT NULL AND p.completed = 0 ORDER BY p.updated_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ContinueItem{}
	for rows.Next() {
		b, err := scanBookSummary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ContinueItem{Book: b, Progress: *b.Progress})
	}
	return out, rows.Err()
}
