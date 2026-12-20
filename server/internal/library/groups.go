package library

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"
)

// Keep book references across unmounts, like progress. Segment deletion is explicit.
const groupSchema = `
CREATE TABLE IF NOT EXISTS library_groups (
 id TEXT PRIMARY KEY, kind TEXT NOT NULL CHECK(kind IN ('tag','collection')),
 name TEXT NOT NULL, UNIQUE(kind,name)
);
CREATE TABLE IF NOT EXISTS group_members (
 group_id TEXT NOT NULL REFERENCES library_groups(id) ON DELETE CASCADE,
 book_id TEXT NOT NULL, segment_id TEXT NOT NULL DEFAULT '', position INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(group_id,book_id,segment_id)
);
CREATE INDEX IF NOT EXISTS members_book ON group_members(book_id);
CREATE TRIGGER IF NOT EXISTS clear_segment_tags AFTER DELETE ON segments
BEGIN DELETE FROM group_members WHERE segment_id=OLD.id AND book_id=OLD.book_id; END;
`

type Group struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Name string `json:"name"`
}
type Membership struct {
	GroupID   string `json:"groupId"`
	SegmentID string `json:"segmentId"`
	// Auto is set for tags attached by automatic metadata.
	Auto bool `json:"auto"`
}
type MemberEdit struct {
	Action    string `json:"action"`
	BookID    string `json:"bookId"`
	SegmentID string `json:"segmentId"`
}

var ErrGroup = errors.New("invalid group, duplicate name or invalid membership")

func (s *Store) Groups(ctx context.Context) ([]Group, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT id,kind,name FROM library_groups ORDER BY kind,name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.Kind, &g.Name); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// Memberships lists the groups of a book or of an audio or video work.
func (s *Store) Memberships(ctx context.Context, id string) ([]Membership, error) {
	var ok bool
	if err := s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM visible_works WHERE id=?)", id).Scan(&ok); err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNotFound
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT group_id,segment_id,origin='auto' FROM group_members WHERE book_id=?", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Membership{}
	for rows.Next() {
		var m Membership
		if err := rows.Scan(&m.GroupID, &m.SegmentID, &m.Auto); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) GroupBooks(ctx context.Context, id string) ([]BookSummary, error) {
	var kind string
	err := s.DB.QueryRowContext(ctx, "SELECT kind FROM library_groups WHERE id=?", id).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, bookSummarySelect+`
 JOIN (SELECT book_id,MIN(position) AS pos FROM group_members WHERE group_id=? GROUP BY book_id) m ON m.book_id=b.id
 ORDER BY m.pos,s.title,b.rel_path,b.id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BookSummary{}
	for rows.Next() {
		b, err := scanBookSummary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.withMeta(ctx, out)
}

func (s *Store) SaveGroup(ctx context.Context, g Group) (Group, error) {
	g.Name = strings.TrimSpace(g.Name)
	if g.Name == "" || utf8.RuneCountInString(g.Name) > 200 {
		return g, ErrGroup
	}
	var res sql.Result
	var err error
	if g.ID == "" {
		if g.Kind != "tag" && g.Kind != "collection" {
			return g, ErrGroup
		}
		g.ID = newSegmentID()
		res, err = s.DB.ExecContext(ctx, "INSERT OR IGNORE INTO library_groups(id,kind,name) VALUES (?,?,?)", g.ID, g.Kind, g.Name)
	} else {
		res, err = s.DB.ExecContext(ctx, "UPDATE OR IGNORE library_groups SET name=? WHERE id=?", g.Name, g.ID)
	}
	if err != nil {
		return g, err
	}
	n, err := res.RowsAffected()
	if n == 0 {
		return g, ErrGroup
	}
	return g, err
}

func (s *Store) DeleteGroup(ctx context.Context, id string) error {
	res, err := s.DB.ExecContext(ctx, "DELETE FROM library_groups WHERE id=?", id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) EditMember(ctx context.Context, id string, m MemberEdit) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Acquire the writer lock before reading the current order. Tags also
	// apply to audio and video works; collections only hold books.
	var kind, name string
	err = tx.QueryRowContext(ctx, `UPDATE library_groups SET name=name WHERE id=?1
 AND (EXISTS(SELECT 1 FROM visible_books WHERE id=?2)
  OR kind='tag' AND ?3='' AND EXISTS(SELECT 1 FROM visible_works WHERE id=?2)) RETURNING kind,name`, id, m.BookID, m.SegmentID).Scan(&kind, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if m.SegmentID != "" {
		if kind != "tag" {
			return ErrGroup
		}
		var ok bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM segments WHERE id=? AND book_id=?)", m.SegmentID, m.BookID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
	}
	// Automatic tags removed by hand stay removed on later rescans; adding
	// the tag by hand makes it manual.
	whole := kind == "tag" && m.SegmentID == ""
	switch m.Action {
	case "add":
		_, err = tx.ExecContext(ctx, `INSERT INTO group_members(group_id,book_id,segment_id,position,origin)
 SELECT ?1,?2,?3,COALESCE(MAX(position),0)+1,'manual' FROM group_members WHERE group_id=?1
 ON CONFLICT(group_id,book_id,segment_id) DO UPDATE SET origin='manual'`, id, m.BookID, m.SegmentID)
		if err == nil && whole {
			_, err = tx.ExecContext(ctx, "DELETE FROM auto_tag_suppressions WHERE work_id=? AND name=?", m.BookID, name)
		}
	case "remove":
		_, err = tx.ExecContext(ctx, "DELETE FROM group_members WHERE group_id=? AND book_id=? AND segment_id=?", id, m.BookID, m.SegmentID)
		if err == nil && whole {
			_, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO auto_tag_suppressions(work_id,name) VALUES (?,?)", m.BookID, name)
		}
	case "up", "down":
		if kind != "collection" {
			return ErrGroup
		}
		err = moveMember(ctx, tx, id, m.BookID, m.Action)
	default:
		return ErrGroup
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func moveMember(ctx context.Context, tx *sql.Tx, id, book, action string) error {
	var neighbor sql.NullString
	var pos int
	err := tx.QueryRowContext(ctx, `SELECT position,CASE WHEN ?='up' THEN prev ELSE following END FROM (
 SELECT book_id,position,lag(book_id) OVER w AS prev,lead(book_id) OVER w AS following
 FROM group_members JOIN visible_books ON visible_books.id=book_id WHERE group_id=?
 WINDOW w AS (ORDER BY position)) WHERE book_id=?`, action, id, book).Scan(&pos, &neighbor)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil || !neighbor.Valid {
		return err
	}
	var other int
	err = tx.QueryRowContext(ctx, "SELECT position FROM group_members WHERE group_id=? AND book_id=?", id, neighbor.String).Scan(&other)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE group_members SET position=CASE WHEN book_id=? THEN ? ELSE ? END WHERE group_id=? AND book_id IN (?,?)`, book, other, pos, id, book, neighbor.String)
	return err
}
