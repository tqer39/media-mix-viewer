package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

// Tag kinds, aliases, character-to-original links and the suggestion store.
//
// Every tag has a kind (content, character or original; more can be added to
// tag_kinds). The same name in two kinds is two tags. Aliases make spelling
// variants land on one tag for search, automatic collection and
// suggestions. Renaming a tag keeps its old name as an alias and deleting one
// remembers its names, so automatic collection never brings back a tag an
// administrator renamed, merged or deleted.
const tagSchema = `
CREATE TABLE IF NOT EXISTS tag_kinds (
 id TEXT PRIMARY KEY, label TEXT NOT NULL,
 -- How much a shared tag of this kind counts when matching works.
 weight REAL NOT NULL DEFAULT 1,
 position INTEGER NOT NULL DEFAULT 0
);
INSERT OR IGNORE INTO tag_kinds VALUES ('content','内容',1,0),('character','キャラクター',3,1),('original','原作',3,2),
 -- A language says nothing about what works have in common.
 ('language','言語',0,3);
CREATE TABLE IF NOT EXISTS tag_aliases (
 group_id TEXT NOT NULL REFERENCES library_groups(id) ON DELETE CASCADE,
 tag_kind TEXT NOT NULL,
 alias TEXT NOT NULL COLLATE NOCASE,
 PRIMARY KEY (tag_kind, alias)
);
CREATE INDEX IF NOT EXISTS tag_aliases_group ON tag_aliases(group_id);
CREATE TABLE IF NOT EXISTS tag_links (
 character_id TEXT NOT NULL REFERENCES library_groups(id) ON DELETE CASCADE,
 original_id TEXT NOT NULL REFERENCES library_groups(id) ON DELETE CASCADE,
 origin TEXT NOT NULL DEFAULT 'manual',
 PRIMARY KEY (character_id, original_id)
);
CREATE INDEX IF NOT EXISTS tag_links_original ON tag_links(original_id);
CREATE TABLE IF NOT EXISTS deleted_tags (
 tag_kind TEXT NOT NULL, name TEXT NOT NULL COLLATE NOCASE, PRIMARY KEY (tag_kind, name)
);
-- Removals recorded by name before tag kinds (see migrateTags).
CREATE TABLE IF NOT EXISTS auto_tag_suppressions (
 work_id TEXT NOT NULL, name TEXT NOT NULL COLLATE NOCASE, PRIMARY KEY(work_id, name)
);
-- Characters whose originals an administrator set; collection no longer
-- links them automatically.
CREATE TABLE IF NOT EXISTS character_confirmed (
 character_id TEXT PRIMARY KEY REFERENCES library_groups(id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS tag_suppressions (
 work_id TEXT NOT NULL,
 group_id TEXT NOT NULL REFERENCES library_groups(id) ON DELETE CASCADE,
 PRIMARY KEY (work_id, group_id)
);
-- Suggestions from any source: this server's rules, classifiers or a user's
-- agent. A person accepts, dismisses or hides each one ("never"); decided
-- rows stay so that the same suggestion does not come back.
CREATE TABLE IF NOT EXISTS suggestions (
 id TEXT PRIMARY KEY,
 kind TEXT NOT NULL,
 target TEXT NOT NULL,
 segment_id TEXT NOT NULL DEFAULT '',
 value TEXT NOT NULL,
 value_key TEXT NOT NULL,
 reason TEXT NOT NULL DEFAULT '',
 confidence REAL NOT NULL DEFAULT 0,
 source TEXT NOT NULL,
 source_version TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 state TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open','accepted','dismissed','never')),
 decided_at TEXT,
 UNIQUE (kind, target, segment_id, value_key, source)
);
CREATE INDEX IF NOT EXISTS suggestions_target ON suggestions(target, state);
`

var ErrTagKind = errors.New("unknown tag kind")

// migrateTags gives existing tags the content kind. The name constraint
// changes, so library_groups is rebuilt with foreign keys off, following
// SQLite's documented procedure; memberships keep pointing at the same IDs.
func migrateTags(db *sql.DB) error {
	has, err := hasColumn(db, "library_groups", "tag_kind")
	if err != nil {
		return err
	}
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if !has {
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF"); err != nil {
			return err
		}
		err = func() error {
			tx, err := conn.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			defer func() { _ = tx.Rollback() }()
			for _, q := range []string{
				`CREATE TABLE library_groups_kinds (
 id TEXT PRIMARY KEY, kind TEXT NOT NULL CHECK(kind IN ('tag','collection')),
 name TEXT NOT NULL, tag_kind TEXT NOT NULL DEFAULT 'content', UNIQUE(kind,tag_kind,name))`,
				`INSERT INTO library_groups_kinds(id,kind,name) SELECT id,kind,name FROM library_groups`,
				`DROP TABLE library_groups`,
				`ALTER TABLE library_groups_kinds RENAME TO library_groups`,
			} {
				if _, err := tx.ExecContext(ctx, q); err != nil {
					return err
				}
			}
			rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
			if err != nil {
				return err
			}
			broken := rows.Next()
			rows.Close()
			if broken {
				return errors.New("tag migration broke a reference")
			}
			return tx.Commit()
		}()
		if _, fkErr := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON"); err == nil {
			err = fkErr
		}
		if err != nil {
			return err
		}
	}
	// Suppressions from the first metadata build are keyed by name: removals,
	// and names renamed or deleted on the works that had them. They stay as
	// they are and apply to that name in every kind (applyAutoTags), so a
	// deleted name or a name now read as another kind is not attached again.
	return nil
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// findTag returns the tag of a kind named name or having it as an alias.
func findTag(ctx context.Context, q querier, kind, name string) (string, error) {
	var id string
	err := q.QueryRowContext(ctx, `SELECT id FROM (
 SELECT id, 0 AS rank FROM library_groups WHERE kind='tag' AND tag_kind=?1 AND name=?2 COLLATE NOCASE
 UNION ALL SELECT group_id, 1 FROM tag_aliases WHERE tag_kind=?1 AND alias=?2) ORDER BY rank LIMIT 1`, kind, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

func (s *Store) validKind(ctx context.Context, q querier, kind string) error {
	var ok bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tag_kinds WHERE id=?)`, kind).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrTagKind
	}
	return nil
}

// TagKind follows the TagKind schema in api/openapi.yaml.
type TagKind struct {
	ID     string  `json:"id"`
	Label  string  `json:"label"`
	Weight float64 `json:"weight"`
}

func (s *Store) TagKinds(ctx context.Context) ([]TagKind, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,label,weight FROM tag_kinds ORDER BY position,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TagKind{}
	for rows.Next() {
		var k TagKind
		if err := rows.Scan(&k.ID, &k.Label, &k.Weight); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func cleanTagName(name string) (string, error) {
	name = metadata.Clean(name)
	if name == "" || len([]rune(name)) > 200 {
		return "", ErrGroup
	}
	return name, nil
}

// nameTaken reports whether another tag of the kind already uses name as its
// name or alias.
func nameTaken(ctx context.Context, q querier, kind, name, except string) (bool, error) {
	id, err := findTag(ctx, q, kind, name)
	return id != "" && id != except, err
}

// languageTag finds the tag for a language, applying what an administrator
// decided about it while it was still a content tag: a rename or merge keeps
// leading to that tag, and a removal or deletion keeps the language off. An
// alias of a language is the more recent decision and comes first.
func languageTag(ctx context.Context, tx *sql.Tx, work, name string) (group string, skip bool, err error) {
	var deleted bool
	err = tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT group_id FROM tag_aliases WHERE tag_kind='language' AND alias=?1),
 (SELECT group_id FROM tag_aliases WHERE tag_kind='content' AND alias=?1),
 (SELECT id FROM library_groups WHERE kind='tag' AND tag_kind='language' AND name=?1 COLLATE NOCASE),''),
 EXISTS(SELECT 1 FROM tag_suppressions s JOIN library_groups g ON g.id=s.group_id
 WHERE s.work_id=?2 AND g.kind='tag' AND g.tag_kind='content' AND g.name=?1 COLLATE NOCASE),
 EXISTS(SELECT 1 FROM deleted_tags WHERE tag_kind='content' AND name=?1)`, name, work).Scan(&group, &skip, &deleted)
	if err != nil || group != "" || !metadata.IsLanguage(name) {
		return group, skip || deleted && group == "", err
	}
	// A content tag that only collection ever attached becomes the language
	// tag itself, so that shelves and links to it keep working. One that a
	// person used, or that waits for review, stays as it is.
	err = tx.QueryRowContext(ctx, `UPDATE library_groups SET tag_kind='language' WHERE id=(
 SELECT id FROM library_groups WHERE kind='tag' AND tag_kind='content' AND name=? COLLATE NOCASE LIMIT 1)
 AND EXISTS(SELECT 1 FROM group_members WHERE group_id=library_groups.id)
 AND NOT EXISTS(SELECT 1 FROM group_members WHERE group_id=library_groups.id AND (origin<>'auto' OR segment_id<>''))
 AND NOT EXISTS(SELECT 1 FROM tag_field_review WHERE group_id=library_groups.id) RETURNING id`, name).Scan(&group)
	if errors.Is(err, sql.ErrNoRows) {
		return "", skip || deleted, nil
	}
	if err == nil {
		err = keepLanguageAliases(ctx, tx, group, name)
	}
	return group, skip, err
}

// keepLanguageAliases gives a tag that just became a language, or was just
// created beside a content tag of the same name, the aliases of the content
// tag. Those stay for collection, but lists only show aliases of the tag's
// own kind. A name another language already uses keeps leading there. This
// runs once per tag, so an alias removed later does not come back.
func keepLanguageAliases(ctx context.Context, tx *sql.Tx, group, name string) error {
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tag_aliases(group_id,tag_kind,alias)
 SELECT ?1,'language',a.alias FROM tag_aliases a WHERE a.tag_kind='content'
 AND (a.group_id=?1 OR a.group_id IN (SELECT id FROM library_groups WHERE kind='tag' AND tag_kind='content' AND name=?2 COLLATE NOCASE))
 AND NOT EXISTS(SELECT 1 FROM library_groups WHERE kind='tag' AND tag_kind='language' AND name=a.alias COLLATE NOCASE)`, group, name)
	return err
}

// SetAliases replaces the aliases of a tag.
func (s *Store) SetAliases(ctx context.Context, id string, aliases []string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		var kind, name string
		err := tx.QueryRowContext(ctx, `SELECT tag_kind,name FROM library_groups WHERE id=? AND kind='tag'`, id).Scan(&kind, &name)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		// Names kept for an earlier kind (after a kind change or merge) stay.
		if _, err := tx.ExecContext(ctx, `DELETE FROM tag_aliases WHERE group_id=? AND tag_kind=?`, id, kind); err != nil {
			return err
		}
		if len(aliases) > 50 {
			return ErrGroup
		}
		for _, a := range aliases {
			a, err := cleanTagName(a)
			if err != nil {
				return err
			}
			if strings.EqualFold(a, name) {
				continue
			}
			if taken, err := nameTaken(ctx, tx, kind, a, id); err != nil || taken {
				return errors.Join(err, ErrGroup)
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tag_aliases(group_id,tag_kind,alias) VALUES (?,?,?)`, id, kind, a); err != nil {
				return err
			}
		}
		return nil
	})
}

// SetOriginals links a character tag to its original works.
func (s *Store) SetOriginals(ctx context.Context, id string, originals []string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		var ok bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM library_groups WHERE id=? AND kind='tag' AND tag_kind='character')`, id).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tag_links WHERE character_id=?`, id); err != nil {
			return err
		}
		// The administrator's set, even an empty one, is final for collection.
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO character_confirmed(character_id) VALUES (?)`, id); err != nil {
			return err
		}
		for _, o := range originals {
			res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tag_links(character_id,original_id,origin)
 SELECT ?,id,'manual' FROM library_groups WHERE id=? AND kind='tag' AND tag_kind='original'`, id, o)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrGroup
			}
		}
		return nil
	})
}

// MergeTags moves every membership, alias, link and suppression of src to
// dst, keeps src's name as an alias of dst and deletes src. A membership
// that was manual on either side stays manual.
func (s *Store) MergeTags(ctx context.Context, src, dst string) error {
	if src == dst {
		return ErrGroup
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		var srcName, srcKind, dstName, dstKind sql.NullString
		var n int
		err := tx.QueryRowContext(ctx, `SELECT COUNT(*), MAX(CASE WHEN id=?1 THEN name END), MAX(CASE WHEN id=?1 THEN tag_kind END),
 MAX(CASE WHEN id=?2 THEN name END), MAX(CASE WHEN id=?2 THEN tag_kind END)
 FROM library_groups WHERE id IN (?1,?2) AND kind='tag'`, src, dst).Scan(&n, &srcName, &srcKind, &dstName, &dstKind)
		if err != nil {
			return err
		}
		if n != 2 {
			return ErrNotFound
		}
		for _, step := range []struct {
			q    string
			args []any
		}{
			{`INSERT INTO group_members(group_id,book_id,segment_id,position,origin)
 SELECT ?2,book_id,segment_id,position,origin FROM group_members WHERE group_id=?1 AND true
 ON CONFLICT(group_id,book_id,segment_id) DO UPDATE SET origin=CASE
 WHEN 'manual' IN (excluded.origin,group_members.origin) THEN 'manual'
 WHEN 'auto' IN (excluded.origin,group_members.origin) THEN 'auto'
 ELSE 'suggestion' END`, []any{src, dst}},
			// Keep each original key for undo (both tags may be accepted).
			// Only the membership target changes, not the stored source term.
			{`UPDATE suggestions SET value=json_set(value,'$.groupId',?2)
 WHERE source='decision' AND kind='add_tag' AND state='accepted'
 AND json_extract(value,'$.groupId')=?1`, []any{src, dst}},
			// Aliases keep their kind, so names collected as the merged tag's
			// kind (even another kind) resolve to the target. The key
			// (kind, alias) does not change, so no alias is lost.
			{`UPDATE tag_aliases SET group_id=?2 WHERE group_id=?1`, []any{src, dst}},
			{`INSERT OR IGNORE INTO tag_aliases(group_id,tag_kind,alias) VALUES (?,?,?)`, []any{dst, srcKind.String, srcName.String}},
			{`DELETE FROM tag_aliases WHERE group_id=? AND tag_kind=? AND alias=?`, []any{dst, dstKind.String, dstName.String}},
			{`INSERT OR IGNORE INTO character_confirmed(character_id) SELECT ?2 FROM character_confirmed WHERE character_id=?1`, []any{src, dst}},
			{`INSERT OR IGNORE INTO tag_links(character_id,original_id,origin)
 SELECT CASE WHEN character_id=?1 THEN ?2 ELSE character_id END, CASE WHEN original_id=?1 THEN ?2 ELSE original_id END, origin
 FROM tag_links WHERE ?1 IN (character_id, original_id)`, []any{src, dst}},
			// Links whose ends are no longer a character and an original go.
			{`DELETE FROM tag_links WHERE character_id=original_id
 OR character_id NOT IN (SELECT id FROM library_groups WHERE tag_kind='character')
 OR original_id NOT IN (SELECT id FROM library_groups WHERE tag_kind='original')`, nil},
			{`INSERT OR IGNORE INTO tag_suppressions(work_id,group_id) SELECT work_id,?2 FROM tag_suppressions WHERE group_id=?1`, []any{src, dst}},
			{`UPDATE shelves SET tag_id=?2 WHERE tag_id=?1`, []any{src, dst}},
			{`DELETE FROM library_groups WHERE id=?`, []any{src}},
		} {
			if _, err := tx.ExecContext(ctx, step.q, step.args...); err != nil {
				return fmt.Errorf("merge tags: %w", err)
			}
		}
		return nil
	})
}

// Suggestion values written by automatic collection.
type tagSuggestion struct {
	Name    string `json:"name"`
	TagKind string `json:"tagKind"`
}

// writeTagSuggestions replaces the open suggestions this server derived for
// a work. Decided ones (accepted, dismissed, never) stay, so they are not
// proposed again.
func writeTagSuggestions(ctx context.Context, tx *sql.Tx, work string, tags []metadata.TagValue, version string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM suggestions WHERE target=? AND kind='add_tag' AND state='open'
 AND source IN ('filename','folder','comicinfo')`, work); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, t := range tags {
		value, err := json.Marshal(tagSuggestion{t.Name, t.Kind})
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO suggestions
 (id,kind,target,value,value_key,reason,confidence,source,source_version,created_at)
 VALUES (?,'add_tag',?,?,?,?,0.5,?,?,?)`,
			newSegmentID(), work, string(value), t.Kind+"/"+strings.ToLower(t.Name),
			"名前の末尾の括弧（原作名の可能性）", string(t.Source), version, now); err != nil {
			return err
		}
	}
	return nil
}

// GroupPlayback lists the visible audio and video works with a tag.
// Viewers get ErrNotFound for a group no visible work carries, as for the
// book list of a group.
func (s *Store) GroupPlayback(ctx context.Context, id string, admin bool) ([]Work, error) {
	if err := s.resolveGroup(ctx, &Filter{Group: id, Admin: admin}); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT DISTINCT book_id FROM group_members WHERE group_id=?", id)
	if err != nil {
		return nil, err
	}
	members := map[string]bool{}
	for rows.Next() {
		var w string
		if err := rows.Scan(&w); err != nil {
			rows.Close()
			return nil, err
		}
		members[w] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []Work{}
	if len(members) == 0 {
		return out, nil
	}
	works, err := s.Playback(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, w := range works {
		if members[w.ID] {
			out = append(out, w)
		}
	}
	return out, nil
}
