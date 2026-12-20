package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
CREATE TABLE IF NOT EXISTS auto_tag_suppressions (
 work_id TEXT NOT NULL, name TEXT NOT NULL COLLATE NOCASE, PRIMARY KEY(work_id, name)
);
DROP VIEW IF EXISTS effective_people;
CREATE VIEW effective_people AS
 SELECT p.work_id, p.role, p.name, p.source, p.position FROM work_people p
 LEFT JOIN work_meta m ON m.work_id = p.work_id
 WHERE p.manual = CASE p.role WHEN 'author' THEN COALESCE(m.manual_authors, 0) ELSE COALESCE(m.manual_circles, 0) END;
`

// extractorVersion changes whenever the parsing rules change, so that every
// work is recomputed by the next refresh.
const extractorVersion = "1"

// migrateMeta marks tag memberships as automatic or manual.
// Groups created by automatic collection are marked too: viewers only see
// them while a visible work carries them.
func migrateMeta(db *sql.DB) error {
	for _, table := range []string{"group_members", "library_groups"} {
		has, err := hasColumn(db, table, "origin")
		if err != nil {
			return err
		}
		if !has {
			if _, err := db.Exec(`ALTER TABLE ` + table + ` ADD COLUMN origin TEXT NOT NULL DEFAULT 'manual'`); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) metaVersion() string {
	return extractorVersion + "|" + s.Layouts.String()
}

// WorkMeta follows the WorkMeta schema in api/openapi.yaml.
type WorkMeta struct {
	Title       string           `json:"title"`
	TitleSource metadata.Source  `json:"titleSource"`
	Authors     []metadata.Value `json:"authors"`
	Circles     []metadata.Value `json:"circles"`
	// Overrides lists the fields an administrator set by hand.
	Overrides []string `json:"overrides"`
}

// bookStamp matches json_array(size, mtime_ns) in SQL.
func bookStamp(size, mtimeNs int64) string {
	b, _ := json.Marshal([2]int64{size, mtimeNs})
	return string(b)
}

// storeComicInfo records what a book's archive said. A nil extract means the
// archive has no usable ComicInfo.xml. Automatic values are recomputed by the
// next refresh.
func storeComicInfo(ctx context.Context, tx *sql.Tx, bookID, seriesID string, size, mtimeNs int64, e *metadata.Extract) error {
	var raw sql.NullString
	if e != nil {
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		raw = sql.NullString{String: string(b), Valid: true}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO work_meta(work_id,kind,comicinfo,comic_stamp) VALUES (?,'book',?,?)
 ON CONFLICT(work_id) DO UPDATE SET comicinfo=excluded.comicinfo, comic_stamp=excluded.comic_stamp, version=''`,
		bookID, raw, bookStamp(size, mtimeNs)); err != nil {
		return err
	}
	return markStale(ctx, tx, seriesID, "series")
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
	return applyAutoTags(ctx, tx, id, r.Tags)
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

// applyAutoTags attaches automatic tags to a whole work. A tag the
// administrator removed from this work is not attached again, and manual
// memberships are never changed.
func applyAutoTags(ctx context.Context, tx *sql.Tx, id string, tags []metadata.Value) error {
	keep := []any{id}
	for _, t := range tags {
		var suppressed bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM auto_tag_suppressions WHERE work_id=? AND name=?)`, id, t.Name).Scan(&suppressed); err != nil {
			return err
		}
		if suppressed {
			continue
		}
		var group string
		err := tx.QueryRowContext(ctx, `SELECT id FROM library_groups WHERE kind='tag' AND name=? COLLATE NOCASE ORDER BY name=? DESC LIMIT 1`, t.Name, t.Name).Scan(&group)
		if errors.Is(err, sql.ErrNoRows) {
			group = newSegmentID()
			_, err = tx.ExecContext(ctx, `INSERT INTO library_groups(id,kind,name,origin) VALUES (?,'tag',?,'auto')`, group, t.Name)
		}
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO group_members(group_id,book_id,segment_id,position,origin)
 SELECT ?1,?2,'',COALESCE(MAX(position),0)+1,'auto' FROM group_members WHERE group_id=?1
 ON CONFLICT(group_id,book_id,segment_id) DO NOTHING`, group, id); err != nil {
			return err
		}
		keep = append(keep, group)
	}
	//nolint:gosec // G202: only placeholders are added to the statement
	query := `DELETE FROM group_members WHERE book_id=? AND segment_id='' AND origin='auto'
 AND group_id NOT IN (''` + strings.Repeat(",?", len(keep)-1) + `)`
	_, err := tx.ExecContext(ctx, query, keep...)
	return err
}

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
		for _, q := range []string{
			`DELETE FROM work_people WHERE manual=0`,
			`UPDATE work_meta SET auto_title='', auto_title_source='', version=''`,
			`DELETE FROM group_members WHERE origin='auto'`,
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

func (s *Store) stale(ctx context.Context, query string) ([]staleRow, error) {
	rows, err := s.DB.QueryContext(ctx, query, s.metaVersion(), refreshBatch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []staleRow
	for rows.Next() {
		var r staleRow
		if err := rows.Scan(&r.id, &r.rel, &r.extra, &r.comic); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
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
	rows, err := s.stale(ctx, `SELECT b.id, b.rel_path, b.series_id, m.comicinfo FROM books b
 LEFT JOIN work_meta m ON m.work_id=b.id WHERE COALESCE(m.version,'')<>? LIMIT ?`)
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	return len(rows), s.inTx(ctx, func(tx *sql.Tx) error {
		for _, r := range rows {
			if err := s.applyAuto(ctx, tx, r.id, "book", s.resolveBook(r.rel, comicFromJSON(r.comic))); err != nil {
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

// refreshSeries derives a series from its folder and its books: the most
// common ComicInfo.xml series name, else the folder name, for the title;
// the books' authors and circles, most frequent first.
func (s *Store) refreshSeries(ctx context.Context) (int, error) {
	rows, err := s.stale(ctx, `SELECT s.id, s.rel_path, '', NULL FROM series s
 LEFT JOIN work_meta m ON m.work_id=s.id WHERE COALESCE(m.version,'')<>? LIMIT ?`)
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	return len(rows), s.inTx(ctx, func(tx *sql.Tx) error {
		for _, r := range rows {
			res, err := s.resolveSeries(ctx, tx, r.id, r.rel)
			if err != nil {
				return err
			}
			if err := s.applyAuto(ctx, tx, r.id, "series", res); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) resolveSeries(ctx context.Context, tx *sql.Tx, id, rel string) (metadata.Resolved, error) {
	var r metadata.Resolved
	var series string
	err := tx.QueryRowContext(ctx, `SELECT json_extract(m.comicinfo,'$.series') AS name FROM books b JOIN work_meta m ON m.work_id=b.id
 WHERE b.series_id=? AND name<>'' GROUP BY name ORDER BY COUNT(*) DESC, name LIMIT 1`, id).Scan(&series)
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
 WHERE b.series_id=? GROUP BY e.role, e.name, e.source ORDER BY n DESC, MIN(b.rel_path), MIN(e.position)`, id)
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
	if len(r.Authors) == 0 && len(r.Circles) == 0 {
		// A folder without books of its own still names its people.
		r.Authors = valuesOf(folder.Authors, metadata.Folder)
		r.Circles = valuesOf(folder.Circles, metadata.Folder)
	}
	return r, nil
}

func valuesOf(names []string, src metadata.Source) []metadata.Value {
	out := []metadata.Value{}
	for _, n := range names {
		out = append(out, metadata.Value{Name: n, Source: src})
	}
	return out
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
	rows, err := s.stale(ctx, `SELECT p.id, p.folder, '', NULL FROM playback p
 LEFT JOIN work_meta m ON m.work_id=p.id WHERE COALESCE(m.version,'')<>? LIMIT ?`)
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	return len(rows), s.inTx(ctx, func(tx *sql.Tx) error {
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
	query = `SELECT work_id, role, name, source FROM effective_people WHERE work_id IN (` + in + `) ORDER BY position`
	rows, err = s.DB.QueryContext(ctx, query, ids...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, role, name, source string
		if err := rows.Scan(&id, &role, &name, &source); err != nil {
			return err
		}
		v := metadata.Value{Name: name, Source: metadata.Source(source)}
		if role == "author" {
			out[id].Authors = append(out[id].Authors, v)
		} else {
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
 UNION ALL SELECT 'series', public_name(title) FROM visible_series WHERE id=?1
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

// carryManualMeta gives a renamed book the corrections of its old ID:
// manual title, authors and circles, and automatic tags removed by hand.
// Values already corrected on the new ID win.
func carryManualMeta(ctx context.Context, tx *sql.Tx, from, to string) error {
	for _, q := range []string{
		`INSERT INTO work_meta(work_id,kind,manual_title,manual_authors,manual_circles)
 SELECT ?2,'book',manual_title,manual_authors,manual_circles FROM work_meta WHERE work_id=?1
 ON CONFLICT(work_id) DO UPDATE SET manual_title=excluded.manual_title,
 manual_authors=excluded.manual_authors, manual_circles=excluded.manual_circles
 WHERE work_meta.manual_title IS NULL AND NOT work_meta.manual_authors AND NOT work_meta.manual_circles`,
		`INSERT OR IGNORE INTO work_people(work_id,role,manual,name,source,position)
 SELECT ?2,role,manual,name,source,position FROM work_people WHERE work_id=?1 AND manual=1
 AND NOT EXISTS(SELECT 1 FROM work_people WHERE work_id=?2 AND manual=1)`,
		`INSERT OR IGNORE INTO auto_tag_suppressions(work_id,name) SELECT ?2,name FROM auto_tag_suppressions WHERE work_id=?1`,
	} {
		if _, err := tx.ExecContext(ctx, q, from, to); err != nil {
			return err
		}
	}
	return nil
}
