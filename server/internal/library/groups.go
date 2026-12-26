package library

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

// Keep book references across unmounts, like progress. Segment deletion is explicit.
const groupSchema = `
CREATE TABLE IF NOT EXISTS library_groups (
 id TEXT PRIMARY KEY, kind TEXT NOT NULL CHECK(kind IN ('tag','collection')),
 name TEXT NOT NULL, tag_kind TEXT NOT NULL DEFAULT 'content', UNIQUE(kind,tag_kind,name)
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
	Frequency *Frequency `json:"frequency,omitempty"`
	ID        string     `json:"id"`
	Kind      string     `json:"kind"`
	Name      string     `json:"name"`
	// TagKind, Aliases and Originals only apply to tags; Originals only to
	// character tags. Count is the number of visible works with the group.
	TagKind   string   `json:"tagKind,omitempty"`
	Aliases   []string `json:"aliases,omitempty"`
	Originals []string `json:"originals,omitempty"`
	Count     int      `json:"count"`
	// HiddenCount is the number of hidden books with it, for administrators:
	// deleting the group takes it from those as well.
	HiddenCount int `json:"hiddenCount,omitempty"`
	// TrashCount is the same for books in the trash.
	TrashCount int `json:"trashCount,omitempty"`
}
type Membership struct {
	GroupID   string `json:"groupId"`
	SegmentID string `json:"segmentId"`
	// Auto is set for tags attached by automatic metadata.
	Auto bool `json:"auto"`
	// Suggested is set for tags added from a suggestion. They are kept like
	// manual tags.
	Suggested bool `json:"suggested"`
}
type MemberEdit struct {
	Action    string `json:"action"`
	BookID    string `json:"bookId"`
	SegmentID string `json:"segmentId"`
}

var ErrGroup = errors.New("invalid group, duplicate name or invalid membership")

// Groups lists collections and tags, optionally only the tags of one kind.
// Viewers see a group only while a work they can see carries it: this one
// rule covers names taken from folders, ComicInfo.xml or disabled mounts,
// however the group was created or edited. Administrators see every group.
func (s *Store) Groups(ctx context.Context, tagKind string, admin bool) ([]Group, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT g.id,g.kind,g.name,g.tag_kind,
 (SELECT COUNT(DISTINCT m.book_id) FROM group_members m JOIN visible_works w ON w.id=m.book_id WHERE m.group_id=g.id) AS n,
 CASE WHEN ?2 THEN (SELECT COUNT(DISTINCT m.book_id) FROM group_members m JOIN hidden_books h ON h.book_id=m.book_id JOIN books b ON b.id=m.book_id WHERE m.group_id=g.id) ELSE 0 END,
 CASE WHEN ?2 THEN (SELECT COUNT(DISTINCT m.book_id) FROM group_members m WHERE m.group_id=g.id AND m.book_id IN (SELECT book_id FROM trash_items) AND m.book_id NOT IN (SELECT id FROM books)) ELSE 0 END
 FROM library_groups g WHERE (?1='' OR (g.kind='tag' AND g.tag_kind=?1)) AND (?2 OR n>0)
 ORDER BY g.kind, g.tag_kind, g.name COLLATE NATSORT`, tagKind, admin)
	if err != nil {
		return nil, err
	}
	out := []Group{}
	index := map[string]int{}
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.Kind, &g.Name, &g.TagKind, &g.Count, &g.HiddenCount, &g.TrashCount); err != nil {
			rows.Close()
			return nil, err
		}
		if g.Kind != "tag" {
			g.TagKind = ""
		}
		index[g.ID] = len(out)
		out = append(out, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Viewers only see links to originals they can see themselves, by the same
	// rule as the list (whatever kind this request lists).
	rows, err = s.DB.QueryContext(ctx, `SELECT a.group_id, a.alias, 'alias' FROM tag_aliases a
 JOIN library_groups g ON g.id=a.group_id AND g.tag_kind=a.tag_kind
 UNION ALL SELECT character_id, original_id, 'original' FROM tag_links
 WHERE ?1 OR original_id IN (SELECT m.group_id FROM group_members m JOIN visible_works w ON w.id=m.book_id)
 ORDER BY 2`, admin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, value, what string
		if err := rows.Scan(&id, &value, &what); err != nil {
			return nil, err
		}
		i, ok := index[id]
		if !ok {
			continue
		}
		if what == "alias" {
			out[i].Aliases = append(out[i].Aliases, value)
		} else {
			out[i].Originals = append(out[i].Originals, value)
		}
	}
	return out, rows.Err()
}

func (s *Store) Memberships(ctx context.Context, id string) ([]Membership, error) {
	var ok bool
	// Books of a mount whose last scan failed are still listed and readable.
	if err := s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM visible_books WHERE id=?1) OR EXISTS(SELECT 1 FROM visible_works WHERE id=?1)", id).Scan(&ok); err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNotFound
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT group_id,segment_id,origin='auto',origin='suggestion' FROM group_members WHERE book_id=?", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Membership{}
	for rows.Next() {
		var m Membership
		if err := rows.Scan(&m.GroupID, &m.SegmentID, &m.Auto, &m.Suggested); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SaveGroup creates a group or renames a group and changes a tag's kind.
// A renamed tag keeps its old name as an alias, so automatic collection
// keeps attaching it instead of creating the old name again.
func (s *Store) SaveGroup(ctx context.Context, g Group) (Group, error) {
	name, err := cleanTagName(g.Name)
	if err != nil {
		return g, err
	}
	g.Name = name
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if g.ID == "" {
			if g.Kind != "tag" && g.Kind != "collection" {
				return ErrGroup
			}
			if g.Kind == "collection" {
				g.TagKind = ""
			} else if g.TagKind == "" {
				g.TagKind = metadata.KindContent
			}
			if g.Kind == "tag" {
				if err := s.validKind(ctx, tx, g.TagKind); err != nil {
					return err
				}
				if taken, err := nameTaken(ctx, tx, g.TagKind, g.Name, ""); err != nil || taken {
					return errors.Join(err, ErrGroup)
				}
				// Creating a tag by hand lifts an earlier deletion.
				if _, err := tx.ExecContext(ctx, `DELETE FROM deleted_tags WHERE tag_kind=? AND name=?`, g.TagKind, g.Name); err != nil {
					return err
				}
			}
			g.ID = newSegmentID()
			stored := g.TagKind
			if stored == "" {
				stored = metadata.KindContent
			}
			res, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO library_groups(id,kind,name,tag_kind) VALUES (?,?,?,?)", g.ID, g.Kind, g.Name, stored)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrGroup
			}
			return nil
		}
		var kind, oldName, oldKind string
		err := tx.QueryRowContext(ctx, `SELECT kind,name,tag_kind FROM library_groups WHERE id=?`, g.ID).Scan(&kind, &oldName, &oldKind)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrGroup
		}
		if err != nil {
			return err
		}
		g.Kind = kind
		if kind != "tag" {
			g.TagKind = ""
			res, err := tx.ExecContext(ctx, "UPDATE OR IGNORE library_groups SET name=? WHERE id=?", g.Name, g.ID)
			if err == nil {
				if n, _ := res.RowsAffected(); n == 0 {
					return ErrGroup
				}
			}
			return err
		}
		if g.TagKind == "" {
			g.TagKind = oldKind
		}
		if err := s.validKind(ctx, tx, g.TagKind); err != nil {
			return err
		}
		if g.TagKind != oldKind {
			// Every alias must stay unambiguous in the new kind: reject the
			// change if another tag there already uses one as a name or alias.
			rows, err := tx.QueryContext(ctx, `SELECT alias FROM tag_aliases WHERE group_id=? AND tag_kind=?`, g.ID, oldKind)
			if err != nil {
				return err
			}
			var aliases []string
			for rows.Next() {
				var a string
				if err := rows.Scan(&a); err != nil {
					rows.Close()
					return err
				}
				aliases = append(aliases, a)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			for _, a := range aliases {
				if taken, err := nameTaken(ctx, tx, g.TagKind, a, g.ID); err != nil || taken {
					return errors.Join(err, ErrGroup)
				}
			}
			// The old kind's names keep pointing here, so automatic collection
			// that still finds this name as the old kind lands on this tag
			// instead of recreating it. The aliases also apply in the new kind.
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tag_aliases(group_id,tag_kind,alias)
 SELECT group_id,?,alias FROM tag_aliases WHERE group_id=? AND tag_kind=?`, g.TagKind, g.ID, oldKind); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tag_aliases(group_id,tag_kind,alias) VALUES (?,?,?)`, g.ID, oldKind, oldName); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM tag_links WHERE ?1 IN (character_id, original_id)`, g.ID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM character_confirmed WHERE character_id=?`, g.ID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tag_aliases WHERE group_id=? AND tag_kind=? AND alias=?`, g.ID, g.TagKind, g.Name); err != nil {
			return err
		}
		if taken, err := nameTaken(ctx, tx, g.TagKind, g.Name, g.ID); err != nil || taken {
			return errors.Join(err, ErrGroup)
		}
		res, err := tx.ExecContext(ctx, "UPDATE OR IGNORE library_groups SET name=?, tag_kind=? WHERE id=?", g.Name, g.TagKind, g.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrGroup
		}
		if !strings.EqualFold(oldName, g.Name) {
			_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO tag_aliases(group_id,tag_kind,alias) VALUES (?,?,?)`, g.ID, g.TagKind, oldName)
		}
		return err
	})
	return g, err
}

// DeleteGroup deletes a group and its memberships. A deleted tag's names
// are remembered so that automatic collection does not create it again.
func (s *Store) DeleteGroup(ctx context.Context, id string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO deleted_tags(tag_kind,name)
 SELECT tag_kind,name FROM library_groups WHERE id=?1 AND kind='tag'
 UNION ALL SELECT tag_kind,alias FROM tag_aliases WHERE group_id=?1`, id); err != nil {
			return err
		}
		// A shelf that used the group can still say which one is gone.
		if _, err := tx.ExecContext(ctx, `UPDATE shelves SET tag_name=(SELECT name FROM library_groups WHERE id=?1)
 WHERE tag_id=?1 AND EXISTS(SELECT 1 FROM library_groups WHERE id=?1)`, id); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, "DELETE FROM library_groups WHERE id=?", id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) EditMember(ctx context.Context, id string, m MemberEdit) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Acquire the writer lock before reading the current order. Tags also
	// apply to audio and video works; collections only hold books.
	var kind string
	err = tx.QueryRowContext(ctx, `UPDATE library_groups SET name=name WHERE id=?1
 AND (EXISTS(SELECT 1 FROM visible_books WHERE id=?2)
  OR kind='tag' AND ?3='' AND EXISTS(SELECT 1 FROM visible_works WHERE id=?2)) RETURNING kind`, id, m.BookID, m.SegmentID).Scan(&kind)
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
			_, err = tx.ExecContext(ctx, "DELETE FROM tag_suppressions WHERE work_id=? AND group_id=?", m.BookID, id)
		}
	case "remove":
		if kind == "tag" {
			if err := s.reopenRemovedTag(ctx, tx, m.BookID, m.SegmentID, id); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM group_members WHERE group_id=? AND book_id=? AND segment_id=?", id, m.BookID, m.SegmentID)
		if err == nil && whole {
			_, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO tag_suppressions(work_id,group_id) VALUES (?,?)", m.BookID, id)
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
