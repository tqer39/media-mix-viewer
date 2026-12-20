package library

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

// Only the explicitly typed arrays can supply metadata. Legacy Tags mixed
// Genre, Tags and LanguageISO, so they cannot be split without a fresh read.
func syncFacets(ctx context.Context, tx *sql.Tx, work string) error {
	query := `INSERT OR IGNORE INTO work_facets(work_id,role,name,position)
 SELECT w.work_id,f.role,j.value,j.key FROM work_meta w
 CROSS JOIN (SELECT 'genre' role,'$.genres' field UNION ALL SELECT 'character','$.characters' UNION ALL SELECT 'label','$.labels') f
 JOIN json_each(CASE WHEN json_valid(w.comicinfo) THEN w.comicinfo END,f.field) j
 WHERE w.kind='book' AND j.type='text' AND typeof(j.key)='integer' AND length(j.value) BETWEEN 1 AND 200`
	if work == "" {
		_, err := tx.ExecContext(ctx, query)
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM publisher_review WHERE work_id=?", work); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM work_facets WHERE work_id=? AND role!='original'", work); err != nil {
		return err
	}
	// Restore the reviewed value before reading the replacement ComicInfo.
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO work_facets(work_id,role,name,position)
 SELECT work_id,field,value,0 FROM metadata_proposals WHERE work_id=? AND status='accepted'
 AND field IN ('genre','character')`, work); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, query+" AND w.work_id=?", work)
	return err
}

func (e *tagEvidence) classifyLink(l fieldLink) (string, string, string) {
	if l.kind == metadata.KindOriginal || (l.kind == metadata.KindContent && e.originalSource(l.name) != "") {
		return "original", e.originalSource(l.name), e.originalReason(l.name)
	}
	role, source, reason := e.classify(l.name)
	character := l.kind == metadata.KindCharacter
	genre := slices.Contains(e.comic.Genres, l.name)
	named := slices.Contains(e.comic.Characters, l.name)
	if !character && (genre || named) && slices.Contains(e.comic.Tags, l.name) {
		if genre {
			return "genre", "", "content_conflict"
		}
		return "character", "", "content_conflict"
	}
	if !character && !genre {
		if named {
			return "unknown", "", "character_homonym"
		}
		if reason == "no_evidence" && slices.Contains(e.comic.Tags, l.name) {
			return "unknown", "", "tags_or_genre"
		}
		return role, source, reason
	}
	field := "genre"
	if character {
		field = "character"
	}
	switch {
	case e.missing:
		reason = "missing_meta"
	case e.invalid:
		reason = "invalid_cache"
	case character && !named:
		reason = "no_evidence"
	case role != "unknown" || reason == "multiple_roles" || genre && named:
		reason = "multiple_roles"
	case slices.Contains(e.comic.Tags, l.name) || slices.Contains(e.comic.Originals, l.name):
		reason = "content_conflict"
	default:
		reason = ""
	}
	return field, "comicinfo", reason
}

// Build the reverse lookup once for existing ComicInfo. Both triggers run in
// the metadata writer's transaction, including corrections and removals.
// Migrated values stay in tag_field_fallback so supersession remains immediate.
func ensurePublisherIndex(ctx context.Context, tx *sql.Tx) error {
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='book_publishers')`).Scan(&exists); err != nil || exists {
		return err
	}
	const insert = `INSERT OR IGNORE INTO book_publishers(name,work_id)
 SELECT DISTINCT j.value,w.work_id FROM work_meta w
 JOIN json_each(CASE WHEN json_valid(w.comicinfo) THEN w.comicinfo END,'$.publishers') j
 WHERE w.kind='book' AND j.type='text' AND typeof(j.key)='integer' AND j.value<>''`
	const schema = `CREATE TABLE book_publishers(
 name TEXT NOT NULL,work_id TEXT NOT NULL REFERENCES work_meta(work_id) ON DELETE CASCADE,
 PRIMARY KEY(name,work_id));
 CREATE INDEX book_publishers_by_work ON book_publishers(work_id);
 CREATE INDEX IF NOT EXISTS tag_moves_by_field ON work_tag_moves(role,name,work_id);
 CREATE TRIGGER publisher_insert AFTER INSERT ON work_meta WHEN NEW.kind='book' BEGIN
 ` + insert + ` AND w.work_id=NEW.work_id;
 END;
 CREATE TRIGGER publisher_update AFTER UPDATE OF comicinfo ON work_meta WHEN OLD.comicinfo IS NOT NEW.comicinfo BEGIN
 DELETE FROM book_publishers WHERE work_id=NEW.work_id;
 ` + insert + ` AND w.work_id=NEW.work_id;
 END;
 ` + insert
	_, err := tx.ExecContext(ctx, schema)
	return err
}

// facetSource returns only fixed SQL. Publication fields follow the same
// precedence as the detail view, including ComicInfo for unfiled books.
func facetSource(field string) string {
	const books = `WITH available AS (
 SELECT b.id AS work_id,b.series_id,CASE WHEN json_valid(m.comicinfo) THEN m.comicinfo END AS info
 FROM visible_books b JOIN work_meta m ON m.work_id=b.id
 WHERE b.root NOT IN (SELECT root FROM unavailable_roots)) `
	switch field {
	case "author", "circle":
		return `SELECT e.work_id,e.name FROM effective_people e JOIN visible_books b ON b.id=e.work_id
 WHERE b.root NOT IN (SELECT root FROM unavailable_roots) AND e.role='` + field + `'
 UNION ALL SELECT b.id,e.name FROM effective_people e JOIN visible_series s ON s.id=e.work_id
 JOIN visible_books b ON b.series_id=s.id WHERE b.root NOT IN (SELECT root FROM unavailable_roots)
 AND e.source='manual' AND e.role='` + field + `'`
	case "genre", "character", "label", "original":
		return "SELECT work_id,name FROM visible_facets WHERE role='" + field + "'"
	case "publisher":
		return `SELECT p.work_id,p.name FROM (
 SELECT work_id,name FROM book_publishers
 UNION ALL SELECT work_id,name FROM tag_field_fallback WHERE role='publisher'
 ) p JOIN visible_books b ON b.id=p.work_id WHERE b.root NOT IN (SELECT root FROM unavailable_roots)`
	case "series":
		return books + `SELECT a.work_id,COALESCE(NULLIF(NULLIF(COALESCE(NULLIF(sm.manual_title,''),NULLIF(sm.auto_title,''),public_name(s.title)),'/'),''),
 CASE WHEN f.source='proposal' THEN f.name END,NULLIF(json_extract(a.info,'$.series'),''),f.name) AS name
 FROM available a JOIN visible_series s ON s.id=a.series_id LEFT JOIN work_meta sm ON sm.work_id=s.id
 LEFT JOIN tag_field_fallback f ON f.work_id=a.work_id AND f.role='series' AND f.source IN ('comicinfo','proposal')`
	case "fanza":
		return books + `SELECT work_id,number AS name FROM available JOIN work_fanza USING(work_id)`
	default:
		return ""
	}
}

// Facets only counts books accessible to the requesting catalogue. Tag
// definitions, review records and unavailable mounts never feed this list.
func (s *Store) Facets(ctx context.Context, field, q string) ([]Person, error) {
	return s.FacetPage(ctx, field, q, Window{})
}

// FacetPage applies the requested window after counting distinct visible books.
func (s *Store) FacetPage(ctx context.Context, field, q string, win Window) ([]Person, error) {
	return s.ReaderFacets(ctx, field, q, win, "", "", 0)
}

func (s *Store) ReaderFacets(ctx context.Context, field, q string, win Window, owner, rank string, now int64) ([]Person, error) {
	if rank != "" && rank != "recent" && rank != "total" {
		return nil, ErrFilter
	}
	limit, offset := win.sql()
	source := facetSource(field)
	if source == "" || len([]rune(q)) > 200 {
		return nil, ErrFilter
	}
	//nolint:gosec // G202: facetSource selects fixed SQL from an allowlist, and q is bound.
	rows, err := s.DB.QueryContext(ctx, `SELECT c.name,c.books,COALESCE(r.opens,0),COALESCE(r.pages,0),
 COALESCE(r.recent*reading_decay(?-r.updated)/10.0,0) AS score
 FROM (SELECT f.name,count(DISTINCT work_id) AS books FROM (`+source+`) f
 WHERE f.name NOT IN ('','/') AND f.name LIKE ? ESCAPE '\' GROUP BY f.name
 ) c LEFT JOIN reading_frequency r ON r.owner=? AND r.field=? AND r.value=c.name
 ORDER BY CASE ? WHEN 'recent' THEN score WHEN 'total' THEN COALESCE(r.opens*10+r.pages,0) ELSE 0 END DESC,
 c.books DESC,c.name COLLATE NATSORT,c.name LIMIT ? OFFSET ?`, now, likePattern(q), owner, field, rank, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Person{}
	for rows.Next() {
		var p Person
		var usage Frequency
		if err := rows.Scan(&p.Name, &p.Books, &usage.Opens, &usage.Pages, &usage.Recent); err != nil {
			return nil, err
		}
		if usage.Pages > 0 {
			p.Frequency = &usage
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

// Reconcile before replacing the cache. A restart between collection and
// recomputation must not turn a withdrawn Tags entry into a new homonym.
func reconcileFacetConflicts(ctx context.Context, tx *sql.Tx, book string, next *metadata.Extract) error {
	rows, err := tx.QueryContext(ctx, `SELECT g.id,g.name,r.role,b.rel_path,COALESCE((SELECT value FROM meta_state WHERE key='layouts'),'')
 FROM group_members JOIN tag_field_review r USING(group_id,book_id,segment_id)
 JOIN library_groups g ON g.id=r.group_id JOIN books b ON b.id=r.book_id
 JOIN work_meta w ON w.work_id=r.book_id
 JOIN work_facets f ON f.work_id=r.book_id AND f.role=r.role AND f.name=g.name
 WHERE r.book_id=? AND r.segment_id='' AND origin='auto' AND g.tag_kind='content'
 AND r.reason='content_conflict' AND NOT EXISTS (SELECT 1 FROM tag_aliases WHERE group_id=g.id)
 AND CASE WHEN json_valid(w.comicinfo) THEN json_extract(w.comicinfo,'$.separateGenres') END=1
 AND EXISTS (SELECT 1 FROM json_each(CASE WHEN json_valid(w.comicinfo) THEN w.comicinfo END,'$.tags') WHERE value=g.name)
 AND NOT (1`+acceptedMembership+`)`, book)
	if err != nil {
		return err
	}
	defer rows.Close()
	type conflict struct{ group, name, role string }
	var conflicts []conflict
	var rel, layouts string
	for rows.Next() {
		var c conflict
		if err := rows.Scan(&c.group, &c.name, &c.role, &rel, &layouts); err != nil {
			return err
		}
		conflicts = append(conflicts, c)
	}
	if err := rows.Err(); err != nil || len(conflicts) == 0 {
		return err
	}
	levels, err := metadata.ParseLayouts(layouts)
	if err != nil {
		return err
	}
	sources := (&Store{Layouts: levels}).resolveBook(rel, next).Tags
	for _, c := range conflicts {
		if next != nil && slices.Contains(next.Tags, c.name) && ((c.role == "label" && slices.Contains(next.Labels, c.name)) || (c.role == "genre" && slices.Contains(next.Genres, c.name)) || (c.role == "character" && slices.Contains(next.Characters, c.name))) {
			continue
		}
		// A second origin still supplies content. Release only the outdated review.
		query := "DELETE FROM group_members WHERE book_id=? AND group_id=? AND segment_id='' AND origin='auto'"
		if slices.ContainsFunc(sources, func(v metadata.TagValue) bool {
			return v.Kind == metadata.KindContent && strings.EqualFold(v.Name, c.name)
		}) {
			query = "DELETE FROM tag_field_review WHERE book_id=? AND group_id=? AND segment_id=''"
		}
		if _, err := tx.ExecContext(ctx, query, book, c.group); err != nil {
			return err
		}
	}
	return nil
}
