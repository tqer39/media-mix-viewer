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

// Facets only counts books accessible to the requesting catalogue. Tag
// definitions, review records and unavailable mounts never feed this list.
func (s *Store) Facets(ctx context.Context, field, q string) ([]Person, error) {
	if (field != "original" && field != "label" && field != "genre" && field != "character") || len([]rune(q)) > 200 {
		return nil, ErrFilter
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT f.name,count(*) FROM visible_facets f
 WHERE f.role=? AND f.name LIKE ? ESCAPE '\' GROUP BY f.name
 ORDER BY count(*) DESC,f.name COLLATE NATSORT,f.name`, field, likePattern(q))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Person{}
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.Name, &p.Books); err != nil {
			return nil, err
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
