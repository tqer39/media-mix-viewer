package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"path"
	"slices"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

// A review row belongs to one membership, never to every use of a name.
// Only the local database exposes the aggregate view. No names enter logs.
const tagFieldSchema = `
CREATE TABLE IF NOT EXISTS work_facets (
 work_id TEXT NOT NULL, role TEXT NOT NULL CHECK(role IN ('genre','character','label','original')),
 name TEXT NOT NULL, position INTEGER NOT NULL, PRIMARY KEY(work_id,role,name)
);
CREATE INDEX IF NOT EXISTS work_facets_by_name ON work_facets(role,name,work_id);
CREATE VIEW IF NOT EXISTS visible_facets AS
 SELECT f.* FROM work_facets f JOIN visible_books b ON b.id=f.work_id
 WHERE b.root NOT IN (SELECT root FROM unavailable_roots);
CREATE TABLE IF NOT EXISTS work_tag_moves (
 work_id TEXT NOT NULL, role TEXT NOT NULL, name TEXT NOT NULL, source TEXT NOT NULL, added INTEGER NOT NULL,
 PRIMARY KEY(work_id,role,name)
);
-- Moves are an audit record, not a higher priority source than a new read.
CREATE TABLE IF NOT EXISTS superseded_tag_fields (
 work_id TEXT NOT NULL, role TEXT NOT NULL, name TEXT NOT NULL,
 PRIMARY KEY(work_id,role,name)
);
CREATE TABLE IF NOT EXISTS metadata_publication (
 work_id TEXT NOT NULL,role TEXT NOT NULL CHECK(role IN ('publisher','series')),name TEXT NOT NULL,
 PRIMARY KEY(work_id,role)
);
DROP VIEW IF EXISTS tag_field_fallback;
CREATE VIEW tag_field_fallback AS
 SELECT m.rowid AS position,m.* FROM work_tag_moves m
 WHERE NOT EXISTS (SELECT 1 FROM superseded_tag_fields x
 WHERE x.work_id=m.work_id AND x.role=m.role AND x.name=m.name)
 UNION ALL SELECT rowid,work_id,role,name,'proposal',1 FROM metadata_publication;
CREATE TABLE IF NOT EXISTS tag_field_review (
 group_id TEXT NOT NULL, book_id TEXT NOT NULL, segment_id TEXT NOT NULL DEFAULT '',
 role TEXT NOT NULL, reason TEXT NOT NULL, PRIMARY KEY(group_id,book_id,segment_id),
 FOREIGN KEY(group_id,book_id,segment_id) REFERENCES group_members(group_id,book_id,segment_id) ON DELETE CASCADE
);
` + proposalSchema + `
CREATE TABLE IF NOT EXISTS withdrawn_tag_review (
 group_id TEXT NOT NULL, book_id TEXT NOT NULL, name TEXT NOT NULL,
 role TEXT NOT NULL, reason TEXT NOT NULL, PRIMARY KEY(group_id,book_id)
);
CREATE TABLE IF NOT EXISTS publisher_review (
 work_id TEXT NOT NULL, name TEXT NOT NULL, PRIMARY KEY(work_id,name)
);
DROP VIEW IF EXISTS private_tag_review;
CREATE VIEW private_tag_review AS
 SELECT name,role,reason,count(*) AS links FROM (
 SELECT g.name,r.role,r.reason FROM tag_field_review r
 JOIN group_members m USING(group_id,book_id,segment_id)
 JOIN library_groups g ON g.id=r.group_id WHERE m.origin='auto'
 UNION ALL SELECT p.name,'label','legacy_publisher_or_label' FROM publisher_review p
 WHERE NOT EXISTS (SELECT 1 FROM tag_field_review r JOIN library_groups g ON g.id=r.group_id
 WHERE r.book_id=p.work_id AND g.name=p.name)
 UNION ALL SELECT name,role,reason FROM withdrawn_tag_review w
 WHERE NOT EXISTS (SELECT 1 FROM group_members m WHERE m.group_id=w.group_id
 AND m.book_id=w.book_id AND m.segment_id=''))
 GROUP BY name,role,reason;
DROP VIEW IF EXISTS private_tag_counts;
CREATE VIEW private_tag_counts AS
 WITH roles(role) AS (VALUES ('author'),('circle'),('publisher'),('label'),('original'),('series'),('genre'),('character'),('unknown')),
 moved AS (SELECT role,SUM(added) AS added,COUNT(*) AS detached FROM work_tag_moves GROUP BY role),
 held AS (SELECT role,SUM(links) AS held FROM private_tag_review GROUP BY role)
 SELECT role,COALESCE(added,0) AS added,COALESCE(detached-added,0) AS matched,
 COALESCE(detached,0) AS detached,COALESCE(held,0) AS held
 FROM roles LEFT JOIN moved USING(role) LEFT JOIN held USING(role);`

const excludeTagReview = ` AND NOT EXISTS (SELECT 1 FROM tag_field_review r
 WHERE r.group_id=group_members.group_id AND r.book_id=group_members.book_id
 AND r.segment_id=group_members.segment_id)`

// Effective manual overrides still win. Never restore an unpublished folder
// level, or turn a manual value into an automatic one after a reset.
const restoreTagPeople = `INSERT INTO work_people(work_id,role,manual,name,source,position)
 SELECT work_id,role,0,name,source,1000+position FROM tag_field_fallback f
 WHERE work_id=? AND role IN ('author','circle') AND source IN ('comicinfo','filename')
 AND NOT EXISTS (SELECT 1 FROM work_people p WHERE p.work_id=f.work_id AND p.role=f.role AND p.manual=0)
 ON CONFLICT DO NOTHING`

type fieldCounts struct{ Added, Matched, Detached, Held int }

func layoutTagNames(rel string, layouts metadata.Layouts) []string {
	return layoutNames(rel, layouts, metadata.RoleTag)
}
func layoutNames(rel string, layouts metadata.Layouts, want metadata.Role) []string {
	parts := strings.Split(path.Dir(rel), "/")
	var tags []string
	for i, role := range layouts[len(parts)] {
		if role == want {
			tags = append(tags, metadata.Clean(parts[i]))
		}
	}
	return tags
}

// Move withdrawn folder evidence out of public membership storage before
// resetting a layout. Neither work_meta nor an accessible mount is required.
// The ordinary reset below still preserves manual and accepted memberships.
func withdrawLayoutTags(ctx context.Context, tx *sql.Tx, stored string, next metadata.Layouts) error {
	if !strings.Contains(stored, "tag") && !strings.Contains(stored, "original") {
		return nil
	}
	old, err := metadata.ParseLayouts(stored)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT m.group_id,m.book_id,b.rel_path,g.name,COALESCE(a.alias,''),
 COALESCE(r.role,'unknown'),COALESCE(r.reason,'layout_withdrawn')
 FROM group_members m JOIN books b ON b.id=m.book_id JOIN library_groups g ON g.id=m.group_id
 LEFT JOIN tag_aliases a ON a.group_id=g.id AND a.tag_kind=g.tag_kind
 LEFT JOIN tag_field_review r USING(group_id,book_id,segment_id)
 WHERE m.origin='auto' AND m.segment_id='' AND g.kind='tag'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type item struct{ group, book, name, role, reason string }
	var withdrawn []item
	for rows.Next() {
		var l item
		var rel, alias string
		if err := rows.Scan(&l.group, &l.book, &rel, &l.name, &alias, &l.role, &l.reason); err != nil {
			return err
		}
		for _, name := range append(layoutTagNames(rel, old), layoutNames(rel, old, metadata.RoleOriginal)...) {
			if (strings.EqualFold(l.name, name) || strings.EqualFold(alias, name)) && !slices.Contains(append(layoutTagNames(rel, next), layoutNames(rel, next, metadata.RoleOriginal)...), name) {
				withdrawn = append(withdrawn, l)
				break
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, l := range withdrawn {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO withdrawn_tag_review(group_id,book_id,name,role,reason)
 VALUES(?,?,?,?,?)`, l.group, l.book, l.name, l.role, l.reason); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tag_field_review WHERE group_id=? AND book_id=? AND segment_id=''`, l.group, l.book); err != nil {
			return err
		}
	}
	return nil
}

type tagEvidence struct {
	title, fileTitle                             string
	missing, invalid, manualAuthor, manualCircle bool
	comic                                        metadata.Extract
	series                                       string
	layoutTags                                   []string
	people                                       map[string]map[string]string
	moved                                        map[string]string
}

func loadTagEvidence(ctx context.Context, tx *sql.Tx, work string) (*tagEvidence, error) {
	e := &tagEvidence{people: map[string]map[string]string{"author": {}, "circle": {}}, moved: map[string]string{}}
	var raw sql.NullString
	var rel, layouts string
	err := tx.QueryRowContext(ctx, `SELECT w.work_id IS NULL,COALESCE(w.manual_authors,0),COALESCE(w.manual_circles,0),w.comicinfo,
 COALESCE(NULLIF(sm.manual_title,''),NULLIF(sm.auto_title,''),public_name(s.title),''),
 COALESCE(w.manual_title,NULLIF(w.auto_title,''),b.title,''),COALESCE(b.rel_path,''),COALESCE((SELECT value FROM meta_state WHERE key='layouts'),'')
 FROM (SELECT ? AS id) x LEFT JOIN work_meta w ON w.work_id=x.id AND w.kind IN ('book','playback')
 LEFT JOIN books b ON b.id=x.id LEFT JOIN series s ON s.id=b.series_id
 LEFT JOIN work_meta sm ON sm.work_id=s.id`, work).Scan(&e.missing, &e.manualAuthor, &e.manualCircle, &raw, &e.series, &e.title, &rel, &layouts)
	if err != nil {
		return nil, err
	}
	if e.series == "/" {
		e.series = ""
	}
	// A published tag level is explicit content. Its visibility must still
	// follow the operator's layout, including immediate withdrawal.
	if rel != "" && strings.Contains(layouts, "tag") {
		levels, _ := metadata.ParseLayouts(layouts)
		e.layoutTags = layoutTagNames(rel, levels)
	}
	if e.missing {
		return e, nil
	}
	if v := comicFromJSON(raw); v != nil {
		e.comic = *v
	} else if raw.Valid {
		e.invalid = true
	}
	if rel != "" {
		e.fileTitle = metadata.ParseName(strings.TrimSuffix(path.Base(rel), path.Ext(rel))).Title
	}
	rows, err := tx.QueryContext(ctx, `SELECT role,name,source,0 FROM effective_people WHERE work_id=?1
 UNION ALL SELECT role,name,source,1 FROM work_tag_moves WHERE work_id=?1`, work)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var role, name, source string
		var moved bool
		if err := rows.Scan(&role, &name, &source, &moved); err != nil {
			return nil, err
		}
		if moved {
			e.moved[name] = role
		} else {
			e.people[role][name] = source
		}
	}
	return e, rows.Err()
}

// No cross-work inference, partial matches or guessed suffixes. A cached
// pre-split Circles field alone cannot distinguish Teams from Publisher.
func (e *tagEvidence) classify(name string) (role, source, reason string) {
	if e.missing {
		return "unknown", "", "missing_meta"
	}
	if e.invalid {
		return "unknown", "", "invalid_cache"
	}
	roles := map[string]string{}
	for key, people := range e.people {
		if src, ok := people[name]; ok {
			roles[key] = src
		}
	}
	for key, list := range map[string][]string{"author": e.comic.Authors, "circle": e.comic.Circles, "label": e.comic.Labels, "publisher": e.comic.Publishers} {
		if slices.Contains(list, name) && roles[key] == "" {
			roles[key] = "comicinfo"
		}
	}
	if name == e.series || name == e.comic.Series {
		roles["series"] = "series"
	}
	if len(roles) == 0 {
		return "unknown", "", "no_evidence"
	}
	if len(roles) != 1 {
		return "unknown", "", "multiple_roles"
	}
	for key, src := range roles {
		role, source = key, src
	}
	if slices.Contains(e.comic.Tags, name) || slices.Contains(e.comic.Characters, name) || slices.Contains(e.comic.Originals, name) {
		return role, source, "content_conflict"
	}
	if role == "publisher" && !e.comic.SeparateLabels {
		return role, source, "legacy_publisher_or_label"
	}
	if role == "circle" && source == "comicinfo" && !e.comic.PublisherFields {
		return role, source, "legacy_team_or_publisher"
	}
	if role == "series" {
		if e.series == "" && e.comic.Series == name {
			return role, "comicinfo", ""
		}
		if e.series != name || (e.comic.Series != "" && e.comic.Series != name) {
			return role, source, "series_conflict"
		}
	}
	if role == "author" && e.manualAuthor && source != "manual" || role == "circle" && e.manualCircle && source != "manual" {
		return role, source, "manual_override"
	}
	return role, source, ""
}

func (e *tagEvidence) confirmed(name string) bool {
	if e.originalSource(name) != "" && e.originalReason(name) == "" {
		return true
	}
	if slices.Contains(e.layoutTags, name) {
		return false
	}
	if slices.Contains(e.comic.Genres, name) && !slices.Contains(e.comic.Tags, name) {
		return true
	}
	role, _, reason := e.classify(name)
	if reason == "no_evidence" {
		return e.moved[name] != "" && !slices.Contains(e.comic.Tags, name)
	}
	if reason != "" {
		return false
	}
	// Only suppress tags for names already persisted in the effective fields.
	return role == "label" || role == "publisher" || role == "series" || e.people[role][name] != ""
}

type fieldLink struct {
	work, group, name, kind string
	aliases                 []string
	accepted                bool
}

// explicitContent reports whether this book's ComicInfo.xml lists the tag, by
// its name or an alias, among Tags and nowhere else. The current extractor
// keeps those apart from Genre, so there is no field the tag could belong to
// instead, and no reason to hold it: an alias or an acceptance only guards a
// tag against being moved to a field.
func (e *tagEvidence) explicitContent(l fieldLink) bool {
	if l.kind != metadata.KindContent || !e.comic.SeparateGenres {
		return false
	}
	reason := func(name string) string {
		l.name = name
		role, _, reason := e.classifyLink(l)
		if role != "unknown" {
			return role
		}
		return reason
	}
	listed := false
	for _, name := range append([]string{l.name}, l.aliases...) {
		if r := reason(name); r != "no_evidence" && r != "tags_or_genre" {
			return false
		}
		for _, tag := range e.comic.Tags {
			if strings.EqualFold(tag, name) {
				if reason(tag) != "tags_or_genre" {
					return false
				}
				listed = true
			}
		}
	}
	return listed
}

func migrateTagFields(db *sql.DB) (map[string]fieldCounts, error) {
	ctx := context.Background()
	stats := map[string]fieldCounts{}
	s := Store{DB: db}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if err := upgradeFacets(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, tagFieldSchema+publicationSchema); err != nil {
			return err
		}
		if err := ensurePublisherIndex(ctx, tx); err != nil {
			return err
		}
		if err := syncFacets(ctx, tx, ""); err != nil {
			return err
		}
		if err := migrateLabels(ctx, tx, stats); err != nil {
			return err
		}
		if err := migrateTagLinks(ctx, tx, "", stats); err != nil {
			return err
		}
		for _, role := range []string{"label", "original"} {
			c, ok := stats[role]
			if err := tx.QueryRowContext(ctx, "SELECT held FROM private_tag_counts WHERE role=?", role).Scan(&c.Held); err != nil {
				return err
			}
			if ok || c.Held > 0 {
				stats[role] = c
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for role, c := range stats {
		log.Printf("tag metadata: role=%s added=%d matched=%d detached=%d held=%d", role, c.Added, c.Matched, c.Detached, c.Held)
	}
	return stats, nil
}

func migrateTagLinks(ctx context.Context, tx *sql.Tx, only string, stats map[string]fieldCounts) error {
	query := `SELECT book_id,group_id,g.name,g.tag_kind,
 (SELECT json_group_array(alias) FROM tag_aliases WHERE group_id=g.id), (1` + acceptedMembership + `)
 FROM group_members JOIN library_groups g ON g.id=group_id
 WHERE g.kind='tag' AND g.tag_kind IN ('content','character','original') AND origin='auto' AND segment_id=''
 AND NOT (` + fanzaGroup + `)`
	var args []any
	if only != "" {
		query += " AND book_id=?"
		args = append(args, only)
	}
	// A held membership waits for a person. Neither a later read nor a restart
	// may detach it or change its reason, which confirming it depends on.
	query += ` AND NOT EXISTS (SELECT 1 FROM tag_field_review r WHERE r.book_id=group_members.book_id AND r.group_id=g.id AND r.segment_id='')`
	rows, err := tx.QueryContext(ctx, query+" ORDER BY book_id,group_id", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var links []fieldLink
	for rows.Next() {
		var l fieldLink
		var aliases string
		if err := rows.Scan(&l.work, &l.group, &l.name, &l.kind, &aliases, &l.accepted); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(aliases), &l.aliases); err != nil {
			return err
		}
		links = append(links, l)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var work string
	var e *tagEvidence
	for _, l := range links {
		if work != l.work || e == nil {
			work = l.work
			e, err = loadTagEvidence(ctx, tx, work)
			if err != nil {
				return err
			}
		}
		if l.kind == "content" && slices.Contains(e.layoutTags, l.name) {
			continue
		}
		role, source, reason := e.classifyLink(l)
		if only != "" && role != "original" && role != "label" && role != "genre" && role != "character" && reason != "character_homonym" {
			continue
		}
		if e.explicitContent(l) {
			continue
		}
		if l.kind == metadata.KindContent && reason == "no_evidence" && metadata.IsLanguage(l.name) && !l.accepted {
			// The name says what it is; the next refresh gives it its own kind.
			continue
		}
		if len(l.aliases) > 0 {
			reason = "alias"
		}
		if l.accepted {
			reason = "accepted"
		}
		c := stats[role]
		if reason != "" {
			_, err := tx.ExecContext(ctx, `INSERT INTO tag_field_review(group_id,book_id,role,reason) VALUES (?,?,?,?)
 ON CONFLICT DO UPDATE SET role=excluded.role,reason=excluded.reason WHERE role<>excluded.role OR reason<>excluded.reason`, l.group, work, role, reason)
			if err != nil {
				return err
			}
			c.Held++
		} else {
			added, err := moveTagField(ctx, tx, l, role, source)
			if err != nil {
				return err
			}
			if added {
				c.Added++
			} else {
				c.Matched++
			}
			c.Detached++
		}
		stats[role] = c
	}
	return nil
}

func moveTagField(ctx context.Context, tx *sql.Tx, l fieldLink, role, source string) (bool, error) {
	added := false
	if role == "author" || role == "circle" {
		res, err := tx.ExecContext(ctx, `INSERT INTO work_people(work_id,role,manual,name,source,position)
 SELECT ?1,?2,0,?3,'comicinfo',COALESCE(MAX(position),-1)+1 FROM work_people
 WHERE work_id=?1 AND role=?2 HAVING NOT EXISTS (SELECT 1 FROM effective_people WHERE work_id=?1 AND role=?2 AND name=?3)
 ON CONFLICT DO NOTHING`, l.work, role, l.name)
		if err != nil {
			return false, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return false, err
		}
		added = n == 1
		if err := tx.QueryRowContext(ctx, `SELECT source FROM effective_people WHERE work_id=? AND role=? AND name=?`, l.work, role, l.name).Scan(&source); err != nil {
			return false, err
		}
	}
	if role == "original" {
		if err := saveOriginal(ctx, tx, l.work, l.name, 0); err != nil {
			return false, err
		}
	}
	facet := role == "original" || role == "label" || role == "genre" || role == "character"
	if facet {
		var saved bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM work_facets WHERE work_id=? AND role=? AND name=?)`, l.work, role, l.name).Scan(&saved); err != nil {
			return false, err
		}
		if !saved {
			return false, errors.New("facet was not saved")
		}
	}
	newField := facet || role == "publisher" || (role == "series" && source == "comicinfo")
	res, err := tx.ExecContext(ctx, `INSERT INTO work_tag_moves(work_id,role,name,source,added) VALUES (?,?,?,?,?) ON CONFLICT DO NOTHING`, l.work, role, l.name, source, added || newField)
	if err != nil {
		return false, err
	}
	if newField {
		n, err := res.RowsAffected()
		if err != nil {
			return false, err
		}
		added = n == 1
	}
	res, err = tx.ExecContext(ctx, `DELETE FROM group_members WHERE book_id=?1 AND group_id=?2 AND segment_id='' AND origin='auto'
 AND EXISTS (SELECT 1 FROM work_tag_moves WHERE work_id=?1 AND role=?3 AND name=?4)`, l.work, l.group, role, l.name)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n != 1 {
		return false, errors.New("tag field not saved or membership not detached")
	}
	return added, nil
}
