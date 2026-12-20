package library

import (
	"context"
	"database/sql"
	"path"
	"slices"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

// The old CHECK accepts only genre and character. Retain the old rows even
// if their archive is offline or its cached XML is no longer readable.
func upgradeFacets(ctx context.Context, tx *sql.Tx) error {
	var old bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='work_facets' AND instr(sql,'''label''')=0)`).Scan(&old); err != nil || !old {
		return err
	}
	_, err := tx.ExecContext(ctx, `DROP VIEW IF EXISTS visible_facets;
 DROP INDEX IF EXISTS work_facets_by_name;
 ALTER TABLE work_facets RENAME TO old_facets;`+tagFieldSchema+`
 INSERT INTO work_facets SELECT * FROM old_facets;
 DROP TABLE old_facets;`)
	return err
}

// A publisher is a parent only when there is exactly one explicit publisher.
// Never pick the first name from a merged or multi-publisher list.
const publicationSchema = `
CREATE VIEW IF NOT EXISTS work_labels AS
 SELECT f.work_id,f.name,CASE WHEN json_extract(j,'$.separateLabels')=1
 AND json_array_length(j,'$.publishers')=1 THEN json_extract(j,'$.publishers[0]') END AS publisher
 FROM work_facets f JOIN (SELECT work_id,CASE WHEN json_valid(comicinfo) THEN comicinfo END j FROM work_meta) USING(work_id)
 WHERE role='label';`

func migrateLabels(ctx context.Context, tx *sql.Tx, stats map[string]fieldCounts) error {
	var done bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM meta_state WHERE key='publication_v1')").Scan(&done); err != nil || done {
		return err
	}
	// Older caches merged Publisher and Imprint. Preserve both until a
	// subsequent successful collection supplies typed fields.
	_, err := tx.ExecContext(ctx, `WITH cached AS (SELECT work_id,CASE WHEN json_valid(comicinfo) THEN comicinfo END j FROM work_meta WHERE kind='book')
 INSERT OR IGNORE INTO publisher_review
 SELECT work_id,value FROM cached,json_each(j,'$.publishers')
 WHERE type='text' AND json_extract(j,'$.separateLabels') IS NOT 1
 UNION SELECT work_id,name FROM tag_field_fallback m WHERE role='publisher'
 AND NOT EXISTS(SELECT 1 FROM cached c WHERE c.work_id=m.work_id AND json_extract(j,'$.separateLabels')=1);
 INSERT INTO meta_state VALUES ('publication_v1','1');`)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT b.id,b.rel_path FROM books b JOIN publisher_review p ON p.work_id=b.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, rel string
		if err := rows.Scan(&id, &rel); err != nil {
			return err
		}
		var e tagEvidence
		e.readPublication(rel, "")
		for _, v := range e.labels {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO work_facets SELECT work_id,'label',name,0 FROM publisher_review WHERE work_id=? AND name=?`, id, v.Name); err != nil {
				return err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM publisher_review AS p WHERE EXISTS(SELECT 1 FROM work_facets f WHERE f.work_id=p.work_id AND f.role='label' AND f.name=p.name)`); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE work_tag_moves AS m SET role='label'
 WHERE role='publisher' AND source='comicinfo'
 AND EXISTS(SELECT 1 FROM work_labels l WHERE l.work_id=m.work_id AND l.name=m.name)
 AND NOT EXISTS(SELECT 1 FROM work_meta w,json_each(CASE WHEN json_valid(w.comicinfo) THEN w.comicinfo END,'$.publishers') j WHERE w.work_id=m.work_id AND CASE WHEN json_valid(w.comicinfo) THEN json_extract(w.comicinfo,'$.separateLabels') END=1 AND j.value=m.name)
 AND NOT EXISTS(SELECT 1 FROM work_tag_moves x WHERE x.work_id=m.work_id AND x.role='label' AND x.name=m.name)
 AND NOT EXISTS(SELECT 1 FROM superseded_tag_fields x WHERE x.work_id=m.work_id AND x.role=m.role AND x.name=m.name)`)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	stats["label"] = fieldCounts{Added: int(n)}
	stats["original"] = fieldCounts{}
	return nil
}

func (e *tagEvidence) originalSource(name string) string {
	for _, t := range e.originals {
		if t.Name == name {
			return string(t.Source)
		}
	}
	return ""
}

func (e *tagEvidence) originalReason(name string) string {
	switch {
	case e.missing:
		return "missing_meta"
	case e.invalid:
		return "invalid_cache"
	case e.originalSource(name) == "":
		return "no_evidence"
	case name == e.title || name == e.comic.Title || name == e.series || name == e.comic.Series || name == e.fileTitle:
		return "title_or_series"
	case slices.Contains(e.comic.Tags, name) || slices.Contains(e.comic.Characters, name) || slices.Contains(e.comic.Genres, name) || slices.Contains(e.layoutTags, name):
		return "content_conflict"
	}
	if role, _, reason := e.classify(name); role != "unknown" || reason == "multiple_roles" {
		return "multiple_roles"
	}
	return ""
}

func (e *tagEvidence) readPublication(rel, layouts string) {
	levels, _ := metadata.ParseLayouts(layouts)
	file := metadata.ParseName(strings.TrimSuffix(path.Base(rel), path.Ext(rel)))
	e.fileTitle = file.Title
	folder := metadata.FromFolder(path.Dir(rel), levels)
	r := metadata.Resolve(metadata.Candidate{Source: metadata.ComicInfo, Extract: e.comic}, metadata.Candidate{Source: metadata.FileName, Extract: file}, metadata.Candidate{Source: metadata.Folder, Extract: folder})
	e.labels = r.Labels
	for _, v := range r.Tags {
		if v.Kind == metadata.KindOriginal {
			e.originals = append(e.originals, v)
		}
	}
}

func saveOriginal(ctx context.Context, tx *sql.Tx, id, name string, pos int) error {
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO work_facets VALUES (?,'original',?,?)`, id, name, pos)
	return err
}
