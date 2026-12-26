package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

// Authors, circles and display titles of books, series and playback works.
//
// Automatic values are recomputed from the stored ComicInfo.xml extract and
// the work's relative path whenever the extractor version or folder layout
// changes, so this needs no archive reads. Reading ComicInfo.xml happens on
// scans (new and changed archives) and in the administrator's batch job.
// Manual values live in separate columns and rows and are never touched by
// automatic updates. Rows are keyed by work ID without a foreign key so that
// edits survive a temporarily missing mount, like progress.
const metaSchema = `
CREATE TABLE IF NOT EXISTS work_meta (
 work_id TEXT PRIMARY KEY,
 kind TEXT NOT NULL CHECK(kind IN ('book','series','playback')),
 version TEXT NOT NULL DEFAULT '',
 comicinfo TEXT,
 comic_stamp TEXT NOT NULL DEFAULT '',
 auto_title TEXT NOT NULL DEFAULT '',
 auto_title_source TEXT NOT NULL DEFAULT '',
 manual_title TEXT,
 manual_authors INTEGER NOT NULL DEFAULT 0,
 manual_circles INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS work_fanza (
 work_id TEXT NOT NULL,
 number TEXT NOT NULL,
 migrated INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(work_id, number)
);
CREATE TABLE IF NOT EXISTS work_people (
 work_id TEXT NOT NULL,
 role TEXT NOT NULL CHECK(role IN ('author','circle')),
 manual INTEGER NOT NULL,
 name TEXT NOT NULL,
 source TEXT NOT NULL,
 position INTEGER NOT NULL,
 PRIMARY KEY(work_id, role, manual, name)
);
CREATE INDEX IF NOT EXISTS work_people_name ON work_people(role, name);
CREATE TABLE IF NOT EXISTS meta_state (key TEXT PRIMARY KEY, value TEXT NOT NULL);
DROP VIEW IF EXISTS effective_people;
CREATE VIEW effective_people AS
 SELECT p.work_id, p.role, p.name, p.source, p.position FROM work_people p
 LEFT JOIN work_meta m ON m.work_id = p.work_id
 WHERE p.manual = CASE p.role WHEN 'author' THEN COALESCE(m.manual_authors, 0) ELSE COALESCE(m.manual_circles, 0) END;
`

// extractorVersion changes whenever the parsing rules change, so that every
// work is recomputed by the next refresh.
const extractorVersion = "3"

// migrateMeta marks tag memberships as automatic or manual. (Databases
// from an earlier build of this change may also have an unused origin column
// on library_groups; visibility never depends on it.)
func migrateMeta(db *sql.DB) error {
	has, err := hasColumn(db, "group_members", "origin")
	if err != nil || has {
		return err
	}
	_, err = db.Exec(`ALTER TABLE group_members ADD COLUMN origin TEXT NOT NULL DEFAULT 'manual'`)
	return err
}

func (s *Store) metaVersion() string {
	return extractorVersion + "|" + s.Layouts.String()
}

// WorkMeta follows the WorkMeta schema in api/openapi.yaml.
type WorkMeta struct {
	Genres            []string         `json:"genres,omitempty"`
	Characters        []string         `json:"characters,omitempty"`
	PublicationSeries string           `json:"publicationSeries,omitempty"`
	Originals         []string         `json:"originals,omitempty"`
	Labels            []string         `json:"labels,omitempty"`
	Publishers        []string         `json:"publishers,omitempty"`
	FanzaNumbers      []string         `json:"fanzaNumbers,omitempty"`
	Title             string           `json:"title"`
	TitleSource       metadata.Source  `json:"titleSource"`
	Authors           []metadata.Value `json:"authors"`
	Circles           []metadata.Value `json:"circles"`
	// Overrides lists the fields an administrator set by hand.
	Overrides []string `json:"overrides"`
	// FromKomga lists the fields whose values were imported from Komga.
	FromKomga []string `json:"fromKomga,omitempty"`
}

// comicFormat is raised when ParseComicInfo keeps more of the file than
// before, so that every archive is read once more. A change of the rules that
// only read the stored extract raises extractorVersion instead.
const comicFormat = "2"

// bookStamp matches json_array(size, mtime_ns, comicFormat) in SQL.
func bookStamp(size, mtimeNs int64) string {
	return fmt.Sprintf("[%d,%d,%s]", size, mtimeNs, comicFormat)
}

// A successful read, including confirmed absence, supersedes migration
// fallbacks. Failed reads keep the last known extract and its provenance.
func storeComicInfo(ctx context.Context, tx *sql.Tx, bookID, seriesID string, size, mtimeNs int64, e *metadata.Extract) error {
	if err := keepProposals(ctx, tx, bookID, func() error {
		return saveComicInfo(ctx, tx, bookID, size, mtimeNs, e)
	}); err != nil {
		return err
	}
	return markStale(ctx, tx, seriesID, "series")
}

func saveComicInfo(ctx context.Context, tx *sql.Tx, bookID string, size, mtimeNs int64, e *metadata.Extract) error {
	var raw sql.NullString
	stamp := bookStamp(size, mtimeNs)
	if e == unreadComic {
		stamp = "" // still pending
	} else if e != nil && e != invalidComic {
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		raw = sql.NullString{String: string(b), Valid: true}
	}
	failed := e == unreadComic || e == invalidComic
	if !failed {
		if err := reconcileFacetConflicts(ctx, tx, bookID, e); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO superseded_tag_fields(work_id,role,name)
 SELECT work_id,role,name FROM work_tag_moves WHERE work_id=? AND source IN ('comicinfo','filename')`, bookID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO work_meta(work_id,kind,comicinfo,comic_stamp) VALUES (?,'book',?,?)
 ON CONFLICT(work_id) DO UPDATE SET comicinfo=CASE WHEN ? THEN work_meta.comicinfo ELSE excluded.comicinfo END, comic_stamp=excluded.comic_stamp, version=''`,
		bookID, raw, stamp, failed); err != nil {
		return err
	}
	if !failed {
		if err := syncFacets(ctx, tx, bookID); err != nil {
			return err
		}
		if e != nil && (len(e.Originals) > 0 || len(e.Labels) > 0 || len(e.Genres) > 0 || len(e.Characters) > 0) {
			if err := migrateTagLinks(ctx, tx, bookID, map[string]fieldCounts{}); err != nil {
				return err
			}
		}
	}
	return nil
}

func markStale(ctx context.Context, tx *sql.Tx, id, kind string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO work_meta(work_id,kind) VALUES (?,?) ON CONFLICT(work_id) DO UPDATE SET version=''`, id, kind)
	return err
}

func comicFromJSON(raw sql.NullString) *metadata.Extract {
	if !raw.Valid {
		return nil
	}
	var e metadata.Extract
	if json.Unmarshal([]byte(raw.String), &e) != nil {
		return nil
	}
	e = e.WithCircles()
	return &e
}

// resolveBook combines ComicInfo.xml, the file name and the folder path.
// The folder's own title describes the series, not this book, so only its
// people and tags are used.
func (s *Store) resolveBook(rel string, comic *metadata.Extract) metadata.Resolved {
	var c []metadata.Candidate
	if comic != nil {
		c = append(c, metadata.Candidate{Source: metadata.ComicInfo, Extract: *comic})
	}
	name := metadata.ParseName(strings.TrimSuffix(path.Base(rel), path.Ext(rel)))
	folder := metadata.FromFolder(path.Dir(rel), s.Layouts)
	folder.Title = ""
	c = append(c, metadata.Candidate{Source: metadata.FileName, Extract: name}, metadata.Candidate{Source: metadata.Folder, Extract: folder})
	return metadata.Resolve(c...)
}

// resolvePlayback only reads the work folder's own name. Parent folders of
// audio and video works are never shown to viewers.
func resolvePlayback(folder string) metadata.Resolved {
	name := publicPlaybackTitle(folder)
	if name == publicPlaybackTitle(".") {
		return metadata.Resolved{}
	}
	return metadata.Resolve(metadata.Candidate{Source: metadata.Folder, Extract: metadata.ParseName(name)})
}

// applyAuto replaces the automatic values of one work. Manual values stay.
func (s *Store) applyAuto(ctx context.Context, tx *sql.Tx, id, kind string, r metadata.Resolved) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO work_meta(work_id,kind,version,auto_title,auto_title_source) VALUES (?,?,?,?,?)
 ON CONFLICT(work_id) DO UPDATE SET kind=excluded.kind, version=excluded.version, auto_title=excluded.auto_title, auto_title_source=excluded.auto_title_source`,
		id, kind, s.metaVersion(), r.Title, string(r.TitleSource)); err != nil {
		return err
	}
	if err := writePeople(ctx, tx, id, false, r.Authors, r.Circles); err != nil {
		return err
	}
	if kind == "series" {
		return nil
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM work_fanza WHERE work_id=? AND migrated=0", id); err != nil {
		return err
	}
	for _, number := range r.FanzaNumbers {
		if _, err := tx.ExecContext(ctx, "INSERT INTO work_fanza(work_id,number) VALUES (?,?) ON CONFLICT DO NOTHING", id, number); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, restoreTagPeople, id); err != nil {
		return err
	}
	if err := applyAutoTags(ctx, tx, id, r.Tags); err != nil {
		return err
	}
	return writeTagSuggestions(ctx, tx, id, r.Suggested, s.metaVersion())
}

func writePeople(ctx context.Context, tx *sql.Tx, id string, manual bool, authors, circles []metadata.Value) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM work_people WHERE work_id=? AND manual=?`, id, manual); err != nil {
		return err
	}
	for role, list := range map[string][]metadata.Value{"author": authors, "circle": circles} {
		for i, v := range list {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO work_people(work_id,role,manual,name,source,position) VALUES (?,?,?,?,?,?)`,
				id, role, manual, v.Name, string(v.Source), i); err != nil {
				return err
			}
		}
	}
	return nil
}

// applyAutoTags attaches automatic tags to a whole work. Names resolve
// through aliases within their kind. A tag the administrator removed from
// this work, or deleted, is not attached again, and manual memberships are
// never changed. Characters found together with an original work are linked
// to it.
func applyAutoTags(ctx context.Context, tx *sql.Tx, id string, tags []metadata.TagValue) error {
	keep := []string{}
	var evidence *tagEvidence
	reviewFacets := false
	var characters, originals []string
	if _, err := tx.ExecContext(ctx, "DELETE FROM work_facets WHERE work_id=? AND role='original'", id); err != nil {
		return err
	}
	for i, t := range tags {
		if evidence == nil && (t.Kind == metadata.KindContent || t.Kind == metadata.KindOriginal) {
			var err error
			evidence, err = loadTagEvidence(ctx, tx, id)
			if err != nil {
				return err
			}
		}
		if t.Kind == metadata.KindOriginal {
			if evidence.originalReason(t.Name) == "" {
				if err := saveOriginal(ctx, tx, id, t.Name, i); err != nil {
					return err
				}
				continue
			}
			reviewFacets = true
		}
		if t.Kind == metadata.KindContent {
			if slices.Contains(evidence.comic.Tags, t.Name) && (slices.Contains(evidence.comic.Labels, t.Name) || slices.Contains(evidence.comic.Genres, t.Name) || slices.Contains(evidence.comic.Characters, t.Name)) {
				reviewFacets = true
			}
			if evidence.confirmed(t.Name) {
				continue
			}
		}
		// A name removed, renamed or deleted on this work before tag kinds.
		var legacy bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM auto_tag_suppressions WHERE work_id=? AND name=?)`, id, t.Name).Scan(&legacy); err != nil {
			return err
		}
		if legacy {
			continue
		}
		var group string
		var err error
		if t.Kind == metadata.KindLanguage {
			var skip bool
			group, skip, err = languageTag(ctx, tx, id, t.Name)
			if err == nil && skip {
				continue
			}
		} else {
			group, err = findTag(ctx, tx, t.Kind, t.Name)
		}
		if err != nil {
			return err
		}
		kind := t.Kind
		if group != "" {
			// An unrelated alias can resolve to an old product tag.
			var canonical string
			if err := tx.QueryRowContext(ctx, "SELECT name,tag_kind FROM library_groups WHERE id=?", group).Scan(&canonical, &kind); err != nil {
				return err
			}
			if (kind == metadata.KindContent || kind == metadata.KindOriginal) && metadata.FanzaNumber(canonical) != "" {
				continue
			}
			if kind == metadata.KindContent && evidence != nil && evidence.confirmed(canonical) {
				continue
			}
		} else {
			var deleted bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM deleted_tags WHERE tag_kind=? AND name=?)`, t.Kind, t.Name).Scan(&deleted); err != nil {
				return err
			}
			if deleted {
				continue
			}
			group = newSegmentID()
			if _, err := tx.ExecContext(ctx, `INSERT INTO library_groups(id,kind,name,tag_kind) VALUES (?,'tag',?,?)`, group, t.Name, t.Kind); err != nil {
				return err
			}
			if t.Kind == metadata.KindLanguage {
				if err := keepLanguageAliases(ctx, tx, group, t.Name); err != nil {
					return err
				}
			}
		}
		var suppressed bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tag_suppressions WHERE work_id=? AND group_id=?)`, id, group).Scan(&suppressed); err != nil {
			return err
		}
		if suppressed {
			continue
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO group_members(group_id,book_id,segment_id,position,origin)
 SELECT ?1,?2,'',COALESCE(MAX(position),0)+1,'auto' FROM group_members WHERE group_id=?1
 ON CONFLICT(group_id,book_id,segment_id) DO UPDATE SET origin='auto' WHERE group_members.origin='suggestion'`, group, id); err != nil {
			return err
		}
		keep = append(keep, group)
		switch kind {
		case metadata.KindCharacter:
			characters = append(characters, group)
		case metadata.KindOriginal:
			originals = append(originals, group)
		}
	}
	// Newly inserted memberships did not exist during storeComicInfo.
	if reviewFacets {
		if err := migrateTagLinks(ctx, tx, id, map[string]fieldCounts{}); err != nil {
			return err
		}
	}
	for _, c := range characters {
		var confirmed bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM character_confirmed WHERE character_id=?)`, c).Scan(&confirmed); err != nil {
			return err
		}
		if confirmed {
			continue
		}
		for _, o := range originals {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tag_links(character_id,original_id,origin) VALUES (?,?,'auto')`, c, o); err != nil {
				return err
			}
		}
	}
	// A merged automatic tag can also have independent acceptances.
	// Retain those if the automatic source disappears.
	kept, err := json.Marshal(keep)
	if err != nil {
		return err
	}
	const obsolete = ` WHERE book_id=? AND segment_id='' AND origin='auto'
 AND group_id NOT IN (SELECT value FROM json_each(?))` + excludeFanza + excludeTagReview
	if _, err := tx.ExecContext(ctx, `UPDATE group_members SET origin='suggestion'`+obsolete+acceptedMembership, id, string(kept)); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM group_members"+obsolete, id, string(kept))
	return err
}

const acceptedMembership = ` AND EXISTS (SELECT 1 FROM suggestions WHERE target=group_members.book_id
 AND segment_id=group_members.segment_id AND kind='add_tag' AND source='decision' AND state='accepted'
 AND json_extract(value,'$.groupId')=group_members.group_id)`

// PrepareMetadata must run before serving. If the folder layout changed,
// automatic values taken with the old one are dropped at once, so folder
// levels the operator no longer publishes never show while the refresh
// recomputes them. Manual values stay.
func (s *Store) PrepareMetadata(ctx context.Context) error {
	s.metaMu.Lock()
	defer s.metaMu.Unlock()
	return s.prepareLayouts(ctx)
}

func (s *Store) prepareLayouts(ctx context.Context) error {
	var stored string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM meta_state WHERE key='layouts'`).Scan(&stored)
	if err == nil && stored == s.Layouts.String() {
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := withdrawLayoutTags(ctx, tx, stored, s.Layouts); err != nil {
			return err
		}
		for _, q := range []string{
			`DELETE FROM work_facets WHERE role='original'`,
			`DELETE FROM work_people WHERE manual=0`,
			`DELETE FROM work_fanza WHERE migrated=0`,
			`UPDATE work_meta SET auto_title='', auto_title_source='', version=''`,
			`UPDATE group_members SET origin='suggestion' WHERE origin='auto'` + excludeFanza + excludeTagReview + acceptedMembership,
			`DELETE FROM group_members WHERE origin='auto'` + excludeFanza + excludeTagReview,
		} {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO meta_state VALUES ('layouts',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, s.Layouts.String())
		return err
	})
}

// refreshBatch is how many works one transaction updates, so that readers
// are never blocked for long.
const refreshBatch = 200

// RefreshMetadata recomputes the automatic values of every work whose values
// are missing or out of date. It reads only the database.
func (s *Store) RefreshMetadata(ctx context.Context) (int, error) {
	s.metaMu.Lock()
	defer s.metaMu.Unlock()
	if err := s.prepareLayouts(ctx); err != nil {
		return 0, err
	}
	total := 0
	for _, step := range []func(context.Context) (int, error){s.refreshBooks, s.refreshSeries, s.refreshPlayback} {
		for {
			n, err := step(ctx)
			total += n
			if err != nil {
				return total, err
			}
			if n < refreshBatch {
				break
			}
		}
	}
	return total, nil
}

type staleRow struct {
	id, rel, extra string
	comic          sql.NullString
}

// refreshStep reads one batch of stale works and applies it in the same
// transaction, so that a scan or the ComicInfo.xml job cannot store newer
// data in between and have it marked as current.
func (s *Store) refreshStep(ctx context.Context, query string, apply func(*sql.Tx, []staleRow) error) (int, error) {
	n := 0
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, query, s.metaVersion(), refreshBatch)
		if err != nil {
			return err
		}
		var batch []staleRow
		for rows.Next() {
			var r staleRow
			if err := rows.Scan(&r.id, &r.rel, &r.extra, &r.comic); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil || len(batch) == 0 {
			return err
		}
		n = len(batch)
		return apply(tx, batch)
	})
	return n, err
}

func (s *Store) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) refreshBooks(ctx context.Context) (int, error) {
	return s.refreshStep(ctx, `SELECT b.id, b.rel_path, b.series_id, m.comicinfo FROM books b
 LEFT JOIN work_meta m ON m.work_id=b.id WHERE COALESCE(m.version,'')<>? LIMIT ?`, func(tx *sql.Tx, rows []staleRow) error {
		for _, r := range rows {
			if err := keepProposals(ctx, tx, r.id, func() error {
				return s.applyAuto(ctx, tx, r.id, "book", s.resolveBook(r.rel, comicFromJSON(r.comic)))
			}); err != nil {
				return err
			}
			if err := markStale(ctx, tx, r.extra, "series"); err != nil {
				return err
			}
		}
		return nil
	})
}

// maxSeriesPeople limits the people shown for a folder holding many works.
const maxSeriesPeople = 30

// refreshSeries derives a series from its folder and its books: the
// ComicInfo.xml series name most of them share, else the folder name, for the
// title; the books' authors and circles, most frequent first.
func (s *Store) refreshSeries(ctx context.Context) (int, error) {
	return s.refreshStep(ctx, `SELECT s.id, s.rel_path, '', NULL FROM series s
 LEFT JOIN work_meta m ON m.work_id=s.id WHERE COALESCE(m.version,'')<>? LIMIT ?`, func(tx *sql.Tx, rows []staleRow) error {
		for _, r := range rows {
			res, err := s.resolveSeries(ctx, tx, r.id, r.rel)
			if err != nil {
				return err
			}
			if err := s.applyAuto(ctx, tx, r.id, "series", res); err != nil {
				return err
			}
			if err := numberVolumes(ctx, tx, r.id); err != nil {
				return err
			}
		}
		return nil
	})
}

// numberVolumes tells apart the books of a folder whose ComicInfo.xml gives
// them the same title, as it does when it only names the series. The number
// follows the title; without a usable one, the file name does.
func numberVolumes(ctx context.Context, tx *sql.Tx, series string) error {
	rows, err := tx.QueryContext(ctx, `SELECT id,rel_path,auto_title,title,number,shared,same FROM (
 SELECT *,COUNT(*) OVER (PARTITION BY title) AS shared,COUNT(*) OVER (PARTITION BY title,number) AS same FROM (
 SELECT b.id,b.rel_path,m.auto_title,json_extract(m.comicinfo,'$.title') AS title,COALESCE(json_extract(m.comicinfo,'$.raw.Number'),'') AS number
 FROM books b JOIN work_meta m ON m.work_id=b.id
 WHERE b.series_id=? AND m.auto_title_source='comicinfo' AND json_valid(m.comicinfo)))
 WHERE title<>'' AND (shared>1 OR auto_title<>title)`, series)
	if err != nil {
		return err
	}
	titles := map[string]string{}
	for rows.Next() {
		var id, rel, current, title, number string
		var shared, same int
		if err := rows.Scan(&id, &rel, &current, &title, &number, &shared, &same); err != nil {
			rows.Close()
			return err
		}
		if shared > 1 {
			title = metadata.VolumeTitle(title, number, strings.TrimSuffix(path.Base(rel), path.Ext(rel)), same == 1)
		}
		if title != current {
			titles[id] = title
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for id, title := range titles {
		if err := keepProposals(ctx, tx, id, func() error {
			_, err := tx.ExecContext(ctx, `UPDATE work_meta SET auto_title=? WHERE work_id=?`, title, id)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) resolveSeries(ctx context.Context, tx *sql.Tx, id, rel string) (metadata.Resolved, error) {
	var r metadata.Resolved
	// A name that only some of the books carry does not describe a folder of
	// different works. Books not read yet count as not carrying it. Hidden books
	// count nowhere, also not in the total. Those of a mount that is off do: it
	// may be off for a moment, so visible_books would not do here.
	var series string
	err := tx.QueryRowContext(ctx, `SELECT json_extract(m.comicinfo,'$.series') AS name FROM books b JOIN work_meta m ON m.work_id=b.id
 WHERE b.series_id=?1`+notHidden+` AND name<>'' GROUP BY name HAVING COUNT(*)*2 > (SELECT COUNT(*) FROM books b WHERE b.series_id=?1`+notHidden+`)`, id).Scan(&series)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return r, err
	}
	folder := metadata.FromFolder(rel, s.Layouts)
	switch {
	case series != "":
		r.Title, r.TitleSource = series, metadata.ComicInfo
	case folder.Title != "":
		r.Title, r.TitleSource = folder.Title, metadata.Folder
	}
	rows, err := tx.QueryContext(ctx, `SELECT e.role, e.name, e.source, COUNT(*) AS n FROM effective_people e JOIN books b ON b.id=e.work_id
 WHERE b.series_id=?`+notHidden+` GROUP BY e.role, e.name, e.source ORDER BY n DESC, MIN(b.rel_path), MIN(e.position)`, id)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	type agg struct {
		v     metadata.Value
		count int
		order int
	}
	people := map[[2]string]*agg{}
	for i := 0; rows.Next(); i++ {
		var role, name, source string
		var n int
		if err := rows.Scan(&role, &name, &source, &n); err != nil {
			return r, err
		}
		key := [2]string{role, name}
		a := people[key]
		if a == nil {
			a = &agg{v: metadata.Value{Name: name, Source: metadata.Source(source)}, order: i}
			people[key] = a
		} else if sourceRank(metadata.Source(source)) < sourceRank(a.v.Source) {
			a.v.Source = metadata.Source(source)
		}
		a.count += n
	}
	if err := rows.Err(); err != nil {
		return r, err
	}
	list := make([]*agg, 0, len(people))
	keys := make(map[*agg]string, len(people))
	for k, a := range people {
		list = append(list, a)
		keys[a] = k[0]
	}
	slices.SortFunc(list, func(a, b *agg) int {
		if a.count != b.count {
			return b.count - a.count
		}
		return a.order - b.order
	})
	for _, a := range list {
		switch {
		case keys[a] == "author" && len(r.Authors) < maxSeriesPeople:
			r.Authors = append(r.Authors, a.v)
		case keys[a] == "circle" && len(r.Circles) < maxSeriesPeople:
			r.Circles = append(r.Circles, a.v)
		}
	}
	return r, nil
}

func sourceRank(src metadata.Source) int {
	if src == metadata.Manual {
		return -1
	}
	if i := slices.Index(metadata.Priority, src); i >= 0 {
		return i
	}
	return len(metadata.Priority)
}

func (s *Store) refreshPlayback(ctx context.Context) (int, error) {
	return s.refreshStep(ctx, `SELECT p.id, p.folder, '', NULL FROM playback p
 LEFT JOIN work_meta m ON m.work_id=p.id WHERE COALESCE(m.version,'')<>? LIMIT ?`, func(tx *sql.Tx, rows []staleRow) error {
		for _, r := range rows {
			if err := s.applyAuto(ctx, tx, r.id, "playback", resolvePlayback(r.rel)); err != nil {
				return err
			}
		}
		return nil
	})
}

// loadMeta returns the effective metadata of the given works. fallback names
// a work whose values have not been computed yet.
func (s *Store) loadMeta(ctx context.Context, fallback map[string]string) (map[string]*WorkMeta, error) {
	out := make(map[string]*WorkMeta, len(fallback))
	ids := make([]any, 0, len(fallback))
	for id, title := range fallback {
		out[id] = &WorkMeta{Title: title, TitleSource: metadata.Path, Authors: []metadata.Value{}, Circles: []metadata.Value{}, Overrides: []string{}}
		ids = append(ids, id)
	}
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[min(start, len(ids)):min(start+500, len(ids))]
		in := "?" + strings.Repeat(",?", len(chunk)-1)
		if err := s.scanMetaRows(ctx, out, in, chunk); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) scanMetaRows(ctx context.Context, out map[string]*WorkMeta, in string, ids []any) error {
	//nolint:gosec // G202: in holds only placeholders
	query := `SELECT work_id, auto_title, auto_title_source, manual_title, manual_authors, manual_circles
 FROM work_meta WHERE work_id IN (` + in + `)`
	rows, err := s.DB.QueryContext(ctx, query, ids...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, title, source string
		var manual sql.NullString
		var ma, mc bool
		if err := rows.Scan(&id, &title, &source, &manual, &ma, &mc); err != nil {
			rows.Close()
			return err
		}
		m := out[id]
		switch {
		case manual.Valid:
			m.Title, m.TitleSource = manual.String, metadata.Manual
			m.Overrides = append(m.Overrides, "title")
		case title != "":
			m.Title, m.TitleSource = title, metadata.Source(source)
		}
		if ma {
			m.Overrides = append(m.Overrides, "authors")
		}
		if mc {
			m.Overrides = append(m.Overrides, "circles")
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	query = `WITH requested AS (SELECT work_id,CASE WHEN json_valid(comicinfo) THEN comicinfo END AS comicinfo FROM work_meta WHERE work_id IN (` + in + `))
 SELECT work_id, number, 'fanza' FROM work_fanza JOIN requested USING(work_id)
 UNION SELECT work_id, name, role FROM tag_field_fallback JOIN requested USING(work_id) WHERE role='publisher'
 UNION SELECT requested.work_id, COALESCE(CASE WHEN fallback.source='proposal' THEN fallback.name END,
 NULLIF(json_extract(comicinfo,'$.series'),''),fallback.name), 'series'
 FROM requested LEFT JOIN tag_field_fallback fallback ON fallback.work_id=requested.work_id
 AND fallback.role='series' AND fallback.source IN ('comicinfo','proposal')
 WHERE COALESCE(NULLIF(json_extract(comicinfo,'$.series'),''),fallback.name) IS NOT NULL AND NOT EXISTS (
 SELECT 1 FROM books b JOIN series s ON b.series_id=s.id LEFT JOIN work_meta sm ON sm.work_id=s.id
 WHERE b.id=requested.work_id AND COALESCE(NULLIF(sm.manual_title,''),NULLIF(sm.auto_title,''),public_name(s.title)) NOT IN ('','/'))
 UNION SELECT work_id, value, 'publisher' FROM requested r,json_each(comicinfo,'$.publishers') j WHERE json_extract(comicinfo,'$.separateLabels')=1 OR NOT EXISTS (SELECT 1 FROM work_facets f WHERE f.role='label' AND f.work_id=r.work_id AND f.name=j.value) ORDER BY 2`
	rows, err = s.DB.QueryContext(ctx, query, ids...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, number, field string
		if err := rows.Scan(&id, &number, &field); err != nil {
			rows.Close()
			return err
		}
		switch field {
		case "series":
			out[id].PublicationSeries = number
		case "publisher":
			out[id].Publishers = append(out[id].Publishers, number)
		default:
			out[id].FanzaNumbers = append(out[id].FanzaNumbers, number)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	query = `WITH requested AS (SELECT work_id FROM work_meta WHERE work_id IN (` + in + `))
 SELECT work_id, role, name, source, position FROM effective_people JOIN requested USING(work_id)
 UNION ALL SELECT work_id, role, name, source, position FROM visible_facets WHERE work_id IN (` + in + `)
 ORDER BY position`
	// The list itself reaches both halves of the view; a join would build all of it.
	rows, err = s.DB.QueryContext(ctx, query, slices.Concat(ids, ids)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, role, name, source string
		var position int64
		if err := rows.Scan(&id, &role, &name, &source, &position); err != nil {
			return err
		}
		v := metadata.Value{Name: name, Source: metadata.Source(source)}
		// A field has one source: imported values only fill an empty one.
		if m := out[id]; source == sourceKomga && !slices.Contains(m.FromKomga, role) {
			m.FromKomga = append(m.FromKomga, role)
		}
		switch role {
		case "original":
			out[id].Originals = append(out[id].Originals, name)
		case "label":
			out[id].Labels = append(out[id].Labels, name)
		case "genre":
			out[id].Genres = append(out[id].Genres, name)
		case "character":
			out[id].Characters = append(out[id].Characters, name)
		case "author":
			out[id].Authors = append(out[id].Authors, v)
		case "circle":
			out[id].Circles = append(out[id].Circles, v)
		}
	}
	return rows.Err()
}

// withMeta fills Meta of each book summary.
func (s *Store) withMeta(ctx context.Context, books []BookSummary) error {
	fallback := make(map[string]string, len(books))
	for _, b := range books {
		fallback[b.ID] = b.Title
	}
	meta, err := s.loadMeta(ctx, fallback)
	if err != nil {
		return err
	}
	for i := range books {
		books[i].Meta = meta[books[i].ID]
	}
	return nil
}

// MetaEdit changes manual values. A nil pointer leaves the field alone;
// Reset* returns the field to its automatic value.
type MetaEdit struct {
	Title                                  *string
	Authors, Circles                       *[]string
	ResetTitle, ResetAuthors, ResetCircles bool
}

var ErrInvalidMeta = errors.New("invalid metadata")

// workKind finds a visible work and returns its kind and fallback title.
func (s *Store) workKind(ctx context.Context, id string) (kind, title string, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT 'book', title FROM visible_books WHERE id=?1
 UNION ALL SELECT 'series', public_name(title) FROM visible_series WHERE id=?1 AND EXISTS(SELECT 1 FROM visible_books WHERE series_id=?1)
 UNION ALL SELECT 'playback', name_source FROM visible_works WHERE id=?1 AND kind<>'manga' LIMIT 1`, id).Scan(&kind, &title)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if kind == "playback" {
		title = publicPlaybackTitle(title)
	}
	return kind, title, err
}

// WorkMetadata returns the effective metadata of any visible work.
func (s *Store) WorkMetadata(ctx context.Context, id string) (WorkMeta, error) {
	_, title, err := s.workKind(ctx, id)
	if err != nil {
		return WorkMeta{}, err
	}
	m, err := s.loadMeta(ctx, map[string]string{id: title})
	if err != nil {
		return WorkMeta{}, err
	}
	return *m[id], nil
}

func cleanNames(list []string) ([]metadata.Value, error) {
	out := []metadata.Value{}
	seen := map[string]bool{}
	for _, n := range list {
		n = metadata.Clean(n)
		if n == "" || len([]rune(n)) > metadata.MaxName || len(out) >= 30 {
			return nil, ErrInvalidMeta
		}
		if key := strings.ToLower(n); !seen[key] {
			seen[key] = true
			out = append(out, metadata.Value{Name: n, Source: metadata.Manual})
		}
	}
	return out, nil
}

// EditMetadata stores manual values. They win over every automatic source
// and survive rescans until reset.
func (s *Store) EditMetadata(ctx context.Context, id string, e MetaEdit) (WorkMeta, error) {
	kind, _, err := s.workKind(ctx, id)
	if err != nil {
		return WorkMeta{}, err
	}
	var title sql.NullString
	if e.Title != nil {
		t := metadata.Clean(*e.Title)
		if t == "" || len([]rune(t)) > metadata.MaxName {
			return WorkMeta{}, ErrInvalidMeta
		}
		title = sql.NullString{String: t, Valid: true}
	}
	var authors, circles []metadata.Value
	if e.Authors != nil {
		if authors, err = cleanNames(*e.Authors); err != nil {
			return WorkMeta{}, err
		}
	}
	if e.Circles != nil {
		if circles, err = cleanNames(*e.Circles); err != nil {
			return WorkMeta{}, err
		}
	}
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO work_meta(work_id,kind) VALUES (?,?)`, id, kind); err != nil {
			return err
		}
		set := func(q string, args ...any) error {
			_, err := tx.ExecContext(ctx, q, append(args, id)...)
			return err
		}
		if e.ResetTitle {
			err = set(`UPDATE work_meta SET manual_title=NULL WHERE work_id=?`)
		} else if title.Valid {
			err = set(`UPDATE work_meta SET manual_title=? WHERE work_id=?`, title)
		}
		if err != nil {
			return err
		}
		for _, f := range []struct {
			reset  bool
			list   []metadata.Value
			given  bool
			role   string
			column string
		}{
			{e.ResetAuthors, authors, e.Authors != nil, "author", "manual_authors"},
			{e.ResetCircles, circles, e.Circles != nil, "circle", "manual_circles"},
		} {
			if !f.reset && !f.given {
				continue
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM work_people WHERE work_id=? AND role=? AND manual=1`, id, f.role); err != nil {
				return err
			}
			if err := set(`UPDATE work_meta SET `+f.column+`=? WHERE work_id=?`, !f.reset); err != nil {
				return err
			}
			if f.reset {
				continue
			}
			for i, v := range f.list {
				if _, err := tx.ExecContext(ctx, `INSERT INTO work_people(work_id,role,manual,name,source,position) VALUES (?,?,1,?,'manual',?)`, id, f.role, v.Name, i); err != nil {
					return err
				}
			}
		}
		if kind == "book" {
			// The series lists its books' people.
			var series string
			if err := tx.QueryRowContext(ctx, `SELECT series_id FROM books WHERE id=?`, id).Scan(&series); err != nil {
				return err
			}
			return markStale(ctx, tx, series, "series")
		}
		return nil
	})
	if err != nil {
		return WorkMeta{}, err
	}
	if kind == "book" {
		if _, err := s.RefreshMetadata(ctx); err != nil {
			return WorkMeta{}, err
		}
	}
	return s.WorkMetadata(ctx, id)
}
