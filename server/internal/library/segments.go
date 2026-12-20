package library

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// Segments split one book into named page ranges, such as chapters or the short
// stories of an anthology. Each has its own ID so that later features (tags) can
// point at a segment rather than the whole book. Ranges in a book do not overlap.

const segmentSchema = `
CREATE TABLE IF NOT EXISTS segments (
  id         TEXT PRIMARY KEY,
  book_id    TEXT NOT NULL,
  title      TEXT NOT NULL,
  start_page INTEGER NOT NULL,
  end_page   INTEGER NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS segments_book ON segments(book_id, start_page);
`

// MaxSegmentTitle is the longest title accepted, in characters.
const MaxSegmentTitle = 200

var (
	// ErrInvalidSegment is returned for an empty title or a range outside the book.
	ErrInvalidSegment = errors.New("invalid segment")
	// ErrSegmentOverlap is returned when a range overlaps another segment of the book.
	ErrSegmentOverlap = errors.New("segment overlaps another segment")
)

// Segment follows the Segment schema in api/openapi.yaml. Pages are zero-based and
// inclusive.
type Segment struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	StartPage int    `json:"startPage"`
	EndPage   int    `json:"endPage"`
}

// SegmentInput is the editable part of a segment.
type SegmentInput struct {
	Title     string `json:"title"`
	StartPage int    `json:"startPage"`
	EndPage   int    `json:"endPage"`
}

func newSegmentID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // crypto/rand does not fail on supported platforms
	}
	return hex.EncodeToString(b[:])
}

// ListSegments returns the segments of a book ordered by start page.
func (s *Store) ListSegments(ctx context.Context, bookID string) ([]Segment, error) {
	if err := s.bookExists(ctx, bookID); err != nil {
		return nil, err
	}
	return s.segments(ctx, bookID)
}

func (s *Store) segments(ctx context.Context, bookID string) ([]Segment, error) {
	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, title, start_page, end_page FROM segments WHERE book_id = ? ORDER BY start_page, id`, bookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Segment{}
	for rows.Next() {
		var g Segment
		if err := rows.Scan(&g.ID, &g.Title, &g.StartPage, &g.EndPage); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// validate checks in against the book and its other segments (excluding exceptID).
func (s *Store) validateSegment(ctx context.Context, bookID, exceptID string, in *SegmentInput) error {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" || utf8.RuneCountInString(in.Title) > MaxSegmentTitle {
		return ErrInvalidSegment
	}
	var count int
	err := s.DB.QueryRowContext(ctx, `SELECT page_count FROM visible_books WHERE id = ?`, bookID).Scan(&count)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if in.StartPage < 0 || in.EndPage < in.StartPage || in.EndPage >= count {
		return ErrInvalidSegment
	}
	var clash int
	err = s.DB.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM segments
		WHERE book_id = ? AND id != ? AND start_page <= ? AND end_page >= ?`,
		bookID, exceptID, in.EndPage, in.StartPage).Scan(&clash)
	if err != nil {
		return err
	}
	if clash > 0 {
		return ErrSegmentOverlap
	}
	return nil
}

// CreateSegment adds a segment to a book.
func (s *Store) CreateSegment(ctx context.Context, bookID string, in SegmentInput, now time.Time) (Segment, error) {
	if err := s.validateSegment(ctx, bookID, "", &in); err != nil {
		return Segment{}, err
	}
	g := Segment{ID: newSegmentID(), Title: in.Title, StartPage: in.StartPage, EndPage: in.EndPage}
	ts := now.UTC().Format(time.RFC3339)
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO segments (id, book_id, title, start_page, end_page, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, g.ID, bookID, g.Title, g.StartPage, g.EndPage, ts, ts)
	return g, err
}

// UpdateSegment replaces the title and range of one segment.
func (s *Store) UpdateSegment(ctx context.Context, bookID, segmentID string, in SegmentInput, now time.Time) (Segment, error) {
	if err := s.segmentExists(ctx, bookID, segmentID); err != nil {
		return Segment{}, err
	}
	if err := s.validateSegment(ctx, bookID, segmentID, &in); err != nil {
		return Segment{}, err
	}
	_, err := s.DB.ExecContext(ctx, `
		UPDATE segments SET title = ?, start_page = ?, end_page = ?, updated_at = ?
		WHERE id = ? AND book_id = ?`,
		in.Title, in.StartPage, in.EndPage, now.UTC().Format(time.RFC3339), segmentID, bookID)
	return Segment{ID: segmentID, Title: in.Title, StartPage: in.StartPage, EndPage: in.EndPage}, err
}

// DeleteSegment removes one segment.
func (s *Store) DeleteSegment(ctx context.Context, bookID, segmentID string) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM segments WHERE id = ? AND book_id = ? AND book_id IN (SELECT id FROM visible_books)`, segmentID, bookID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) segmentExists(ctx context.Context, bookID, segmentID string) error {
	var one int
	err := s.DB.QueryRowContext(ctx, `SELECT 1 FROM segments WHERE id = ? AND book_id = ?`, segmentID, bookID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// ErrSegmentChanged prevents acting on a preview made before another edit.
var ErrSegmentChanged = errors.New("segment changed")

// SplitSegment shortens the original in place, preserving its ID and all tag
// associations. A reader can create a chapter but cannot assign it any tags.
func (s *Store) SplitSegment(ctx context.Context, bookID, segmentID string, expected SegmentInput, splitPage int, title string, now time.Time) ([]Segment, error) {
	title = strings.TrimSpace(title)
	if title == "" || utf8.RuneCountInString(title) > MaxSegmentTitle || splitPage <= expected.StartPage || splitPage > expected.EndPage {
		return nil, ErrInvalidSegment
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var current SegmentInput
	var count int
	err = tx.QueryRowContext(ctx, `SELECT s.title,s.start_page,s.end_page,b.page_count
 FROM segments s JOIN visible_books b ON b.id=s.book_id WHERE s.book_id=? AND s.id=?`, bookID, segmentID).Scan(&current.Title, &current.StartPage, &current.EndPage, &count)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if current != expected || current.EndPage >= count {
		return nil, ErrSegmentChanged
	}
	left := Segment{ID: segmentID, Title: current.Title, StartPage: current.StartPage, EndPage: splitPage - 1}
	right := Segment{ID: newSegmentID(), Title: title, StartPage: splitPage, EndPage: current.EndPage}
	ts := now.UTC().Format(time.RFC3339)
	if _, err = tx.ExecContext(ctx, `UPDATE segments SET end_page=?,updated_at=? WHERE book_id=? AND id=?`, left.EndPage, ts, bookID, segmentID); err != nil {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO segments (id,book_id,title,start_page,end_page,created_at,updated_at)
 VALUES (?,?,?,?,?,?,?)`, right.ID, bookID, right.Title, right.StartPage, right.EndPage, ts, ts); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return []Segment{left, right}, nil
}
