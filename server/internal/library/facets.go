package library

import (
	"context"
	"database/sql"
	"slices"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

// Only the explicitly typed arrays can supply metadata. Legacy Tags mixed
// Genre, Tags and LanguageISO, so they cannot be split without a fresh read.
func syncFacets(ctx context.Context, tx *sql.Tx, work string) error {
	query := `INSERT OR IGNORE INTO work_facets(work_id,role,name,position)
 SELECT w.work_id,f.role,j.value,j.key FROM work_meta w
 CROSS JOIN (SELECT 'genre' role,'$.genres' field UNION ALL SELECT 'character','$.characters') f
 JOIN json_each(CASE WHEN json_valid(w.comicinfo) THEN w.comicinfo END,f.field) j
 WHERE w.kind='book' AND j.type='text' AND typeof(j.key)='integer' AND length(j.value) BETWEEN 1 AND 200`
	if work == "" {
		_, err := tx.ExecContext(ctx, query)
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM work_facets WHERE work_id=?", work); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, query+" AND w.work_id=?", work)
	return err
}

func (e *tagEvidence) classifyLink(l fieldLink) (string, string, string) {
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
	if (field != "genre" && field != "character") || len([]rune(q)) > 200 {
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
