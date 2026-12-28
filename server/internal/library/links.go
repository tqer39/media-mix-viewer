package library

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/archive"
)

const linkSchema = `
CREATE TABLE IF NOT EXISTS work_sources (
 id INTEGER PRIMARY KEY AUTOINCREMENT, work_id TEXT NOT NULL, url TEXT NOT NULL,
 UNIQUE(work_id,url)
);
CREATE TABLE IF NOT EXISTS work_links (
 a TEXT NOT NULL,b TEXT NOT NULL,CHECK(a<b),PRIMARY KEY(a,b)
);
CREATE INDEX IF NOT EXISTS links_reverse ON work_links(b,a);
-- A successful scan can still miss individual works. Preserve links by
-- ID like reading history and tags, including on databases from earlier builds.
DROP TRIGGER IF EXISTS unlink_book;
DROP TRIGGER IF EXISTS unlink_playback;
CREATE TABLE IF NOT EXISTS media_kinds(root TEXT PRIMARY KEY,kind TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS unavailable_roots(root TEXT PRIMARY KEY);
DROP VIEW IF EXISTS visible_links;
DROP VIEW IF EXISTS visible_works;
CREATE VIEW visible_works AS
 SELECT id,title AS name_source,'manga' AS kind,NULL AS tracks FROM visible_books WHERE root NOT IN (SELECT root FROM unavailable_roots)
 UNION ALL SELECT p.id,p.folder,k.kind,p.tracks FROM playback p JOIN media_kinds k ON k.root=p.root
 JOIN mounts m ON m.id=p.root JOIN mount_identity i ON i.id=p.root WHERE m.enabled AND m.configured AND p.root NOT IN (SELECT root FROM unavailable_roots);
CREATE VIEW visible_links AS
 SELECT source,target FROM (
   SELECT a AS source,b AS target FROM work_links
   UNION ALL SELECT b,a FROM work_links
 ) WHERE EXISTS(SELECT 1 FROM visible_works WHERE id=source)
     AND EXISTS(SELECT 1 FROM visible_works WHERE id=target);
`

// Retain edges during failed scans. A successful rescan restores visibility.
func (s *Store) setLinkAvailability(ctx context.Context, root string, available bool) error {
	query := "INSERT OR IGNORE INTO unavailable_roots VALUES(?)"
	if available {
		query = "DELETE FROM unavailable_roots WHERE root=?"
	}
	_, err := s.DB.ExecContext(ctx, query, root)
	return err
}

type LinkedWork struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// The same name as in the list of audio and video; empty for manga.
	workName
	Kind        string `json:"kind"`
	SeriesTitle string `json:"seriesTitle,omitempty"`
	MountName   string `json:"mountName,omitempty"`
	Root        string `json:"-"`
	score       int
}

var ErrLink = errors.New("invalid work link or kind")

func (s *Store) EditLink(ctx context.Context, a, b string, add bool) error {
	if a == b {
		return ErrLink
	}
	if a > b {
		a, b = b, a
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM visible_works WHERE id IN (?,?)", a, b).Scan(&n); err != nil {
		return err
	}
	if n != 2 {
		return ErrNotFound
	}
	q := "DELETE FROM work_links WHERE a=? AND b=?"
	if add {
		q = "INSERT OR IGNORE INTO work_links VALUES(?,?)"
	}
	if _, err = tx.ExecContext(ctx, q, a, b); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Links(ctx context.Context, id string, search bool, q, kind string) ([]LinkedWork, error) {
	if kind != "" && kind != "audio" && kind != "video" && kind != "manga" {
		return nil, ErrLink
	}
	var title, sourceKind string
	err := s.DB.QueryRowContext(ctx, "SELECT name_source,kind FROM visible_works WHERE id=?", id).Scan(&title, &sourceKind)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if sourceKind != "manga" {
		title = publicPlaybackTitle(title)
	}
	title = strings.ToLower(title)
	q = strings.ToLower(strings.TrimSpace(q))
	// Mixed works match both filters. Prefer video for the unfiltered label.
	// Fall back to the mount kind only if no track has a supported MIME type.
	const trackKind = `COALESCE((SELECT max(CASE
 WHEN value->>'mime' LIKE 'video/%' THEN 'video'
 WHEN value->>'mime' LIKE 'audio/%' THEN 'audio' END)
 FROM json_each(w.tracks) WHERE ?2='' OR value->>'mime' LIKE ?2||'/%'),
 CASE WHEN NOT EXISTS(SELECT 1 FROM json_each(w.tracks) WHERE value->>'mime' <> '') THEN w.kind ELSE '' END)`
	const fields = `SELECT w.id,w.name_source,` + trackKind + `,coalesce(s.title,''),coalesce(b.root,p.root),
 coalesce(w.tracks,'[]'),coalesce((SELECT manual_title FROM work_meta WHERE work_id=w.id),''),
 coalesce((SELECT i.payload->>'title' FROM video_info i JOIN video_works x USING(work_id) WHERE i.work_id=w.id AND i.state='accepted' AND i.mark=x.mark),'')`
	const sources = ` FROM visible_works w
 LEFT JOIN visible_books b ON b.id=w.id
 LEFT JOIN visible_series s ON s.id=b.series_id
 LEFT JOIN playback p ON p.id=w.id `
	query := fields + `, '',0` + sources + `WHERE w.id IN (SELECT target FROM visible_links WHERE source=?1)`
	if search {
		query = `WITH tags AS (SELECT book_id,name FROM group_members JOIN library_groups g ON group_id=g.id WHERE g.kind='tag')
 ` + fields + `,coalesce(group_concat(t.name,char(10)),''),EXISTS(
 SELECT 1 FROM tags x JOIN tags y USING(name) WHERE x.book_id=?1 AND y.book_id=w.id)
 ` + sources + `LEFT JOIN tags t ON t.book_id=w.id
 WHERE w.id<>?1 AND w.id NOT IN (SELECT target FROM visible_links WHERE source=?1)
 GROUP BY w.id`
	}
	rows, err := s.DB.QueryContext(ctx, query, id, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LinkedWork{}
	for rows.Next() {
		var v LinkedWork
		var raw, manual, informed, tags string
		if err = rows.Scan(&v.ID, &v.Title, &v.Kind, &v.SeriesTitle, &v.Root, &raw, &manual, &informed, &tags, &v.score); err != nil {
			return nil, err
		}
		var tracks []Track
		if v.Kind != "manga" {
			if err = json.Unmarshal([]byte(raw), &tracks); err != nil {
				return nil, err
			}
			v.workName, _ = nameWork(v.Title, tracks)
			if slices.ContainsFunc(tracks, isVideo) {
				v.inform(informed)
			}
			if manual != "" {
				v.correct(manual)
			}
			v.Title = publicPlaybackTitle(v.Title)
		}
		// The catalogue title may contain parent directories. Only use the final display component.
		if v.SeriesTitle == "/" {
			v.SeriesTitle = ""
		} else if v.SeriesTitle != "" {
			v.SeriesTitle = path.Base(strings.ReplaceAll(v.SeriesTitle, "\\", "/"))
		}
		name := strings.ToLower(v.Title)
		if kind != "" && v.Kind != kind || !strings.Contains(name, q) &&
			!strings.Contains(strings.ToLower(v.SeriesTitle), q) && !strings.Contains(strings.ToLower(tags), q) &&
			!v.matches(q, tracks) {
			continue
		}
		if search {
			v.score *= 8
			if strings.Contains(name, title) || strings.Contains(title, name) {
				v.score += 10
			}
			for i, r := range title {
				if i >= len(name) || !strings.HasPrefix(name[i:], string(r)) {
					break
				}
				v.score++
			}
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b LinkedWork) int {
		return cmp.Or(cmp.Compare(b.score, a.score), archive.NaturalCompare(a.Title, b.Title), strings.Compare(a.ID, b.ID))
	})
	if search && len(out) > 50 {
		out = out[:50]
	}
	return out, rows.Err()
}
