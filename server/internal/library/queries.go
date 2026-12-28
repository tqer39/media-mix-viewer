package library

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/archive"
	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
	"github.com/tqer39/media-mix-viewer/server/internal/moverclient"
)

// The JSON shapes below follow api/openapi.yaml.

type SeriesReading struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	PageCount int      `json:"pageCount"`
	Progress  Progress `json:"progress"`
}

type SeriesSummary struct {
	Reading     *SeriesReading `json:"reading,omitempty"`
	MountName   string         `json:"mountName,omitempty"`
	ID          string         `json:"id"`
	Title       string         `json:"title"`
	BookCount   int            `json:"bookCount"`
	CoverBookID string         `json:"coverBookId"`
	Meta        *WorkMeta      `json:"meta,omitempty"`
}

type Progress struct {
	Page      int    `json:"page"`
	Completed bool   `json:"completed"`
	UpdatedAt string `json:"updatedAt"`
}

type BookSummary struct {
	MatchedSegments []Segment `json:"matchedSegments,omitempty"`
	Linked          bool      `json:"linked"`
	ID              string    `json:"id"`
	Title           string    `json:"title"`
	SeriesID        string    `json:"seriesId"`
	SeriesTitle     string    `json:"seriesTitle"`
	PageCount       int       `json:"pageCount"`
	Progress        *Progress `json:"progress"`
	Meta            *WorkMeta `json:"meta,omitempty"`
}

type SeriesDetail struct {
	ID    string        `json:"id"`
	Title string        `json:"title"`
	Books []BookSummary `json:"books"`
	Meta  *WorkMeta     `json:"meta,omitempty"`
}

type Page struct {
	Index  int `json:"index"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// PageMode is how many pages the reader shows side by side in one shape of window.
type PageMode string

const (
	// ModeAuto follows the window: two pages in landscape, one in portrait.
	ModeAuto   PageMode = "auto"
	ModeDouble PageMode = "double"
	ModeSingle PageMode = "single"
)

func (m PageMode) valid() bool {
	return m == ModeAuto || m == ModeDouble || m == ModeSingle
}

type BookSettings struct {
	Shift         bool     `json:"shift"`
	SinglePages   []int    `json:"singlePages"`
	LandscapeMode PageMode `json:"landscapeMode"`
	PortraitMode  PageMode `json:"portraitMode"`
}

// SettingsChange names the settings to store. Those left nil keep their saved value,
// which may have been chosen on another device.
type SettingsChange struct {
	Shift         *bool     `json:"shift"`
	SinglePages   *[]int    `json:"singlePages"`
	LandscapeMode *PageMode `json:"landscapeMode"`
	PortraitMode  *PageMode `json:"portraitMode"`
}

type BookDetail struct {
	PageEdit *EditState `json:"pageEdit,omitempty"`
	// PageEditBlocked is the kind of reason why page edits are off, and
	// PageEditReason its explanation if any. For administrators only.
	PageEditBlocked string `json:"pageEditBlocked,omitempty"`
	PageEditReason  string `json:"pageEditReason,omitempty"`
	PageRevision    string `json:"pageRevision,omitempty"`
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
	PageTrash string
	DB        *sql.DB
	Extra     []config.Mount
	Root      string // filesystem path of RootLibrary
	// Layouts gives folder levels a meaning for automatic metadata.
	Layouts metadata.Layouts
	// DBPath is the name the database was opened by. Empty asks SQLite.
	DBPath string
	// OwnerLog takes what CheckOwner and later comparisons find. Nil drops it.
	OwnerLog *slog.Logger
	// Mover keeps the trash for books of the read-only library. Nil: there is none.
	Mover *moverclient.Client

	owner  ownership
	editMu sync.Mutex
	// editIssues keeps the last EditIssue of each book in BlockedEdits.
	editIssues sync.Map
	metaMu     sync.Mutex
	bulk       bulkHistory
	// suggestions is the list behind SearchSuggestions.
	suggestions suggestIndex
	videoGate   sync.Mutex
	// videoFailed holds the works whose information the last reading could not read.
	videoFailed sync.Map
}

// ListSeries returns one window of the series that have visible books, by
// display title and then ID, and the number of such series.
func (s *Store) ListSeries(ctx context.Context, w Window) ([]SeriesSummary, int, error) {
	return s.SearchSeries(ctx, Filter{}, w)
}

const bookSummarySelect = `
	SELECT b.id, b.title, s.id, public_name(s.title), b.page_count, p.page, p.completed, p.updated_at, EXISTS(SELECT 1 FROM visible_links WHERE source=b.id)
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
	err := s.DB.QueryRowContext(ctx, `SELECT id, public_name(title) FROM visible_series WHERE id=?1
 AND EXISTS(SELECT 1 FROM visible_books WHERE series_id=?1)`, id).Scan(&d.ID, &d.Title)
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
	meta, err := s.loadMeta(ctx, map[string]string{d.ID: d.Title})
	if err != nil {
		return d, err
	}
	d.Meta = meta[d.ID]
	return d, s.withMeta(ctx, d.Books)
}

// volumeOrder is the order of sortBooks in SQL.
const volumeOrder = `title COLLATE NATSORT, id`

// sortBooks puts the volumes of a series in order: "Vol 2" before "Vol 10".
func sortBooks(books []BookSummary) {
	slices.SortFunc(books, func(a, b BookSummary) int {
		return cmp.Or(archive.NaturalCompare(a.Title, b.Title), strings.Compare(a.ID, b.ID))
	})
}

func (s *Store) GetBook(ctx context.Context, id string) (BookDetail, error) {
	var d BookDetail
	b, err := scanBookSummary(s.DB.QueryRowContext(ctx, bookSummarySelect+` WHERE b.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	} else if err != nil {
		return d, err
	}
	one := []BookSummary{b}
	if err := s.withMeta(ctx, one); err != nil {
		return d, err
	}
	d.BookSummary = one[0]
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
	_, err := s.SaveReading(ctx, id, page, completed, now, "")
	return err
}

// SaveReading returns the record it made, as every later read shows it until the next save.
func (s *Store) SaveReading(ctx context.Context, id string, page int, completed bool, now time.Time, owner string) (Progress, error) {
	return s.savePosition(ctx, id, page, completed, now, owner, false)
}

// QueueGuide may race a real read on another device. Let SQLite resolve
// the conflict in the insert itself so the real position always wins. It returns the
// record that is there afterwards.
func (s *Store) QueueGuide(ctx context.Context, id string, now time.Time) (Progress, error) {
	return s.savePosition(ctx, id, 0, false, now, "", true)
}

func (s *Store) savePosition(ctx context.Context, id string, page int, completed bool, now time.Time, owner string, guide bool) (Progress, error) {
	var count int
	var saved Progress
	err := s.DB.QueryRowContext(ctx, `SELECT page_count FROM visible_books WHERE id = ?`, id).Scan(&count)
	if errors.Is(err, sql.ErrNoRows) {
		return saved, ErrNotFound
	} else if err != nil {
		return saved, err
	}
	if page < 0 || (count > 0 && page >= count) {
		return saved, ErrPageOutOfRange
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return saved, err
	}
	defer func() { _ = tx.Rollback() }()
	at := now.UTC().Format(time.RFC3339)
	if guide {
		if _, err = tx.ExecContext(ctx, `INSERT INTO progress(book_id,page,completed,updated_at)
 VALUES (?,0,0,?) ON CONFLICT(book_id) DO NOTHING`, id, at); err != nil {
			return saved, err
		}
		if err = tx.QueryRowContext(ctx, `SELECT page, completed, updated_at FROM progress WHERE book_id = ?`, id).
			Scan(&saved.Page, &saved.Completed, &saved.UpdatedAt); err != nil {
			return saved, err
		}
		return saved, tx.Commit()
	}
	err = tx.QueryRowContext(ctx, `
  INSERT INTO progress (book_id, page, completed, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(book_id) DO UPDATE SET page = excluded.page, completed = excluded.completed,
		  updated_at = excluded.updated_at
		RETURNING page, completed, updated_at`,
		id, page, completed, at).Scan(&saved.Page, &saved.Completed, &saved.UpdatedAt)
	if err != nil {
		return saved, err
	}
	if owner != "" && count > 0 {
		if err = recordReading(ctx, tx, owner, id, page, now.Unix()); err != nil {
			return saved, err
		}
	}
	return saved, tx.Commit()
}

func (s *Store) settings(ctx context.Context, id string) (BookSettings, error) {
	st := BookSettings{SinglePages: []int{}, LandscapeMode: ModeAuto, PortraitMode: ModeAuto}
	var raw string
	err := s.DB.QueryRowContext(ctx, `SELECT shift, single_pages, landscape_mode, portrait_mode FROM book_settings WHERE book_id = ?`, id).
		Scan(&st.Shift, &raw, &st.LandscapeMode, &st.PortraitMode)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	} else if err != nil {
		return st, err
	}
	if err := json.Unmarshal([]byte(raw), &st.SinglePages); err != nil || st.SinglePages == nil {
		st.SinglePages = []int{}
	}
	for _, m := range []*PageMode{&st.LandscapeMode, &st.PortraitMode} {
		if !m.valid() {
			*m = ModeAuto
		}
	}
	return st, nil
}

// ErrInvalidSettings is returned when singlePages names a page outside the book, for an
// unknown page mode and for a change without any setting.
var ErrInvalidSettings = errors.New("invalid book settings")

// SaveSettings stores the given reader settings of a book and leaves the others as they
// are. singlePages is sorted and de-duplicated; every index must be a page of the book.
func (s *Store) SaveSettings(ctx context.Context, id string, c SettingsChange) error {
	var count int
	err := s.DB.QueryRowContext(ctx, `SELECT page_count FROM visible_books WHERE id = ?`, id).Scan(&count)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if c == (SettingsChange{}) {
		return ErrInvalidSettings
	}
	for _, m := range []*PageMode{c.LandscapeMode, c.PortraitMode} {
		if m != nil && !m.valid() {
			return ErrInvalidSettings
		}
	}
	var singles *string
	if c.SinglePages != nil {
		pages := append([]int{}, *c.SinglePages...)
		slices.Sort(pages)
		pages = slices.Compact(pages)
		for _, p := range pages {
			if p < 0 || p >= count {
				return ErrInvalidSettings
			}
		}
		raw, err := json.Marshal(pages)
		if err != nil {
			return err
		}
		singles = new(string(raw))
	}
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO book_settings (book_id, shift, single_pages, landscape_mode, portrait_mode)
		VALUES (?1, COALESCE(?2, 0), COALESCE(?3, '[]'), COALESCE(?4, 'auto'), COALESCE(?5, 'auto'))
		ON CONFLICT(book_id) DO UPDATE SET shift = COALESCE(?2, shift), single_pages = COALESCE(?3, single_pages),
		  landscape_mode = COALESCE(?4, landscape_mode), portrait_mode = COALESCE(?5, portrait_mode)`,
		id, c.Shift, singles, c.LandscapeMode, c.PortraitMode)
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	books := make([]BookSummary, len(out))
	for i := range out {
		books[i] = out[i].Book
	}
	if err := s.withMeta(ctx, books); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Book = books[i]
	}
	return out, nil
}
