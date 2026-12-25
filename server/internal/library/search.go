package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
)

// Search and sort for the catalogue lists. Kept apart from the list queries so
// that paging can wrap the same filter: Filter.where and Filter.orderBy return
// SQL fragments that only use the aliases b (book), s (series) and m (the
// work's work_meta row).

// MetadataFields lists the repeatable exact filters shared by all catalogue endpoints.
func MetadataFields() []string {
	return []string{"author", "circle", "genre", "character", "series", "publisher", "label", "original", "fanza"}
}

// Filter narrows and orders a list. Zero values list everything by title.
type Filter struct {
	// Q matches the display title, the original name, authors and circles,
	// ignoring the spelling differences of foldName.
	Q string
	// Target limits Q to "title", "author", "circle", "tag" (any kind) or one
	// tag kind such as "character"; empty or "all" searches all of them.
	Target string
	// Author and Circle match one name exactly.
	Author, Circle   string
	Genre, Character string
	Exact            map[string][]string
	// Group keeps the works in a tag or collection (a series through any of
	// its books). A collection lists its books in the administrator's order;
	// Sort and Desc do not apply to it.
	Group string
	// Read keeps books by reading progress: "unread" (never opened), "reading"
	// (what the continue shelf holds) or "finished".
	Read string
	// Missing keeps books on which every named MissingFields entry is empty;
	// "any" stands for at least one of them.
	Missing []string
	// Sort is "title" (default), "author", "circle" or "path".
	Sort string
	// Desc reverses the order.
	Desc bool
	// Admin sees every group; viewers only groups a visible work carries.
	Admin bool

	collection bool
}

var ErrFilter = errors.New("invalid search or sort")

// MaxSearchResults is the page size of a book search without a limit.
const MaxSearchResults = 500

func (f Filter) validate() error {
	for field, values := range f.Exact {
		if (field != "author" && field != "circle" && facetSource(field) == "") || len(values) > 30 {
			return ErrFilter
		}
		for _, v := range values {
			if len([]rune(v)) > 200 || v == "" {
				return ErrFilter
			}
		}
	}
	switch f.Sort {
	case "", "title", "author", "circle", "path":
	default:
		return ErrFilter
	}
	switch f.Read {
	case "", "unread", "reading", "finished":
	default:
		return ErrFilter
	}
	if len(f.Missing) > len(MissingFields())+1 {
		return ErrFilter
	}
	for _, field := range f.Missing {
		if field != "any" && !slices.Contains(MissingFields(), field) {
			return ErrFilter
		}
	}
	if !targetPattern.MatchString(f.Target) {
		return ErrFilter
	}
	if len([]rune(f.Q)) > 200 || len([]rune(f.Author)) > 200 || len([]rune(f.Circle)) > 200 || len([]rune(f.Genre)) > 200 || len([]rune(f.Character)) > 200 {
		return ErrFilter
	}
	return nil
}

// Targets are the fixed ones or a tag kind ID.
var targetPattern = regexp.MustCompile(`^[a-z]{0,32}$`)

func likePattern(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(strings.TrimSpace(q)) + "%"
}

// displayTitle is the effective title of the row's work. alias names the
// column holding the original name.
func displayTitle(original string) string {
	return `COALESCE(m.manual_title, NULLIF(m.auto_title,''), ` + original + `)`
}

// where returns the condition and its arguments. self is the column holding
// the work ID, original the original name. For series (books=true) a series
// also matches through its books' titles and people, so a folder of many
// works matches any of their authors. Subqueries are uncorrelated so that
// SQLite evaluates each once per query, not once per row.
func (f Filter) where(self, original string, books bool) (string, []any) {
	// A facet belongs to a volume. Apply the complete book predicate before
	// projecting to series, including partial matches and inherited metadata.
	if books && (len(f.Exact) > 0 || f.Genre != "" || f.Character != "" || f.Read != "" || len(f.Missing) > 0) {
		cond, args := f.where("b.id", "b.title", false)
		return self + ` IN (SELECT b.series_id FROM visible_books b LEFT JOIN work_meta m ON m.work_id=b.id WHERE ` + cond + ")", args
	}
	var conds []string
	var args []any
	// A book also has the people set on its series by hand.
	bookSeries := self == "b.id"
	people := func(role, name string) {
		cond := self + ` IN (SELECT work_id FROM effective_people WHERE role=? AND name=?)`
		args = append(args, role, name)
		if bookSeries {
			cond = `(` + cond + ` OR b.series_id IN (SELECT work_id FROM effective_people WHERE source='manual' AND role=? AND name=?))`
			args = append(args, role, name)
		}
		if books {
			cond = `(` + cond + ` OR ` + self + ` IN (SELECT x.series_id FROM visible_books x
 JOIN effective_people e ON e.work_id=x.id WHERE e.role=? AND e.name=?))`
			args = append(args, role, name)
		}
		conds = append(conds, cond)
	}
	// series adds the condition for a series through its books.
	series := func(bookCond string) string {
		return self + ` IN (SELECT x.series_id FROM visible_books x WHERE x.id IN (` + bookCond + `))`
	}
	facet := func(sub string) string {
		if books {
			return series(sub)
		}
		return self + " IN (" + sub + ")"
	}
	for _, field := range MetadataFields() {
		names := f.Exact[field]
		if field == "genre" && f.Genre != "" {
			names = append([]string{f.Genre}, names...)
		}
		if field == "character" && f.Character != "" {
			names = append([]string{f.Character}, names...)
		}
		for _, name := range names {
			if field == "author" || field == "circle" {
				people(field, name)
				continue
			}
			conds = append(conds, facet("SELECT work_id FROM ("+facetSource(field)+") WHERE name=?"))
			args = append(args, name)
		}
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		p := nameMatchKey(q)
		var parts []string
		// role and kind are "" for any; "-" never matches and leaves them out.
		titles, role, kind := true, "", ""
		switch f.Target {
		case "", "all":
		case "title":
			role, kind = "-", "-"
		case "author", "circle":
			titles, role, kind = false, f.Target, "-"
		case "tag":
			titles, role = false, "-"
		default:
			titles, role, kind = false, "-", f.Target
		}
		if titles {
			parts = append(parts, nameMatches(displayTitle(original)), nameMatches(original))
			args = append(args, p, p)
			if books {
				parts = append(parts, series(`SELECT x.id FROM visible_books x LEFT JOIN work_meta xm ON xm.work_id=x.id
 WHERE name_match(COALESCE(xm.manual_title, NULLIF(xm.auto_title,''), x.title), ?) OR name_match(x.title, ?)`))
				args = append(args, p, p)
			}
		}
		const people = `SELECT work_id FROM effective_people WHERE name_match(name, ?) AND ? IN ('', role)`
		const tags = `SELECT m.book_id FROM group_members m JOIN library_groups g ON g.id=m.group_id
 WHERE g.kind='tag' AND ? IN ('', g.tag_kind)
 AND (name_match(g.name, ?) OR g.id IN (SELECT group_id FROM tag_aliases WHERE name_match(alias, ?)))`
		parts = append(parts, self+` IN (`+people+`)`, self+` IN (`+tags+`)`)
		args = append(args, p, role, kind, p, p)
		if f.Target == "" || f.Target == "all" || f.Target == "original" || f.Target == "label" || f.Target == "genre" || f.Target == "character" {
			parts = append(parts, facet(`SELECT work_id FROM visible_facets WHERE name_match(name, ?) AND ? IN ('','all',role)`))
			args = append(args, p, f.Target)
		}
		if f.Target == "" || f.Target == "all" || f.Target == "publisher" {
			parts = append(parts, facet(`SELECT work_id FROM (`+facetSource("publisher")+`) WHERE name_match(name, ?)`))
			args = append(args, p)
		}
		if bookSeries {
			parts = append(parts, `b.series_id IN (`+people+` AND source='manual')`)
			args = append(args, p, role)
			if titles {
				// Books also match through the series title shown on Home.
				parts = append(parts, `b.series_id IN (SELECT x.id FROM visible_series x LEFT JOIN work_meta xm ON xm.work_id=x.id
 WHERE name_match(COALESCE(xm.manual_title, NULLIF(xm.auto_title,''), public_name(x.title)), ?))`)
				args = append(args, p)
			}
		}
		if books {
			parts = append(parts, series(people), series(tags))
			args = append(args, p, role, kind, p, p)
		}
		conds = append(conds, `(`+strings.Join(parts, " OR ")+`)`)
	}
	if f.Group != "" {
		const members = `SELECT book_id FROM group_members WHERE group_id=?`
		cond := self + ` IN (` + members + `)`
		args = append(args, f.Group)
		if books {
			cond = `(` + cond + ` OR ` + self + ` IN (SELECT x.series_id FROM visible_books x WHERE x.id IN (` + members + `)))`
			args = append(args, f.Group)
		}
		conds = append(conds, cond)
	}
	if f.Author != "" {
		people("author", f.Author)
	}
	if f.Circle != "" {
		people("circle", f.Circle)
	}
	switch f.Read {
	case "unread":
		conds = append(conds, self+` NOT IN (SELECT book_id FROM progress)`)
	case "reading":
		conds = append(conds, self+` IN (SELECT book_id FROM progress WHERE NOT completed)`)
	case "finished":
		conds = append(conds, self+` IN (SELECT book_id FROM progress WHERE completed)`)
	}
	for _, field := range f.Missing {
		conds = append(conds, missingCondition(self, field))
	}
	if len(conds) == 0 {
		return "1", nil
	}
	return strings.Join(conds, " AND "), args
}

// orderBy sorts in natural order (2 before 10), like the volume lists. Every
// key follows the direction and ties end with the work ID, so the order is
// total and pages never overlap.
func (f Filter) orderBy(self, original string, path ...string) string {
	dir := " ASC"
	if f.Desc {
		dir = " DESC"
	}
	keys := make([]string, len(path))
	for i, p := range path {
		keys[i] = p + ` COLLATE NATSORT` + dir
	}
	paths := strings.Join(append(keys, self+dir), ", ")
	title := displayTitle(original) + ` COLLATE NATSORT` + dir
	first := func(role string) string {
		col := `(SELECT e.name FROM effective_people e WHERE e.work_id=` + self + ` AND e.role='` + role + `' ORDER BY e.position LIMIT 1)`
		// Works without the field go last in either direction.
		return col + ` IS NULL, ` + col + ` COLLATE NATSORT` + dir + `, ` + title + `, ` + paths
	}
	if f.collection {
		// The administrator's order, then public names.
		return `(SELECT MIN(position) FROM group_members WHERE group_id=` + quoteLiteral(f.Group) + ` AND book_id=` + self + `), ` + title + `, ` + paths
	}
	switch f.Sort {
	case "author":
		return first("author")
	case "circle":
		return first("circle")
	case "path":
		return paths
	default:
		return title + `, ` + paths
	}
}

func quoteLiteral(v string) string {
	return "'" + strings.ReplaceAll(v, "'", "''") + "'"
}

// resolveGroup checks the group of f. Viewers get ErrNotFound for a group no
// visible work carries, the same rule as the group list, so a known ID does
// not reveal that a hidden group exists.
func (s *Store) resolveGroup(ctx context.Context, f *Filter) error {
	if f.Group == "" {
		return nil
	}
	var kind string
	var visible bool
	err := s.DB.QueryRowContext(ctx, `SELECT kind, EXISTS(SELECT 1 FROM group_members m JOIN visible_works w ON w.id=m.book_id WHERE m.group_id=g.id)
 FROM library_groups g WHERE id=?`, f.Group).Scan(&kind, &visible)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !visible && !f.Admin {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	f.collection = kind == "collection"
	return nil
}

// SearchSeries returns one window of the series matching f, in f's order,
// and the number of matching series.
func (s *Store) SearchSeries(ctx context.Context, f Filter, w Window) ([]SeriesSummary, int, error) {
	if err := f.validate(); err != nil {
		return nil, 0, err
	}
	if err := s.resolveGroup(ctx, &f); err != nil {
		return nil, 0, err
	}
	f.collection = false // series follow the chosen sort
	cond, args := f.where("s.id", "public_name(s.title)", true)
	from := ` FROM visible_series s LEFT JOIN work_meta m ON m.work_id = s.id
		WHERE EXISTS(SELECT 1 FROM visible_books b WHERE b.series_id = s.id) AND ` + cond
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var total int
	//nolint:gosec // G202: cond is built from fixed fragments; values are bound
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*)`+from, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := w.sql()
	//nolint:gosec // G202: cond and the order are fixed fragments; values are bound
	rows, err := tx.QueryContext(ctx, `
		SELECT s.root, s.id, public_name(s.title),
		  (SELECT COUNT(*) FROM visible_books b WHERE b.series_id = s.id),
		  (SELECT b2.id FROM visible_books b2 WHERE b2.series_id = s.id ORDER BY page_count=0, `+volumeOrder+` LIMIT 1)`+from+`
		ORDER BY `+f.orderBy("s.id", "public_name(s.title)", "public_name(s.title)")+` LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	out := []SeriesSummary{}
	for rows.Next() {
		var x SeriesSummary
		var root string
		if err := rows.Scan(&root, &x.ID, &x.Title, &x.BookCount, &x.CoverBookID); err != nil {
			rows.Close()
			return nil, 0, err
		}
		// The handler clears it for viewers.
		if m, ok := s.Mount(root); ok && len(s.Extra) > 0 {
			x.MountName = m.Name
		}
		out = append(out, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if err := seriesReading(ctx, tx, out); err != nil {
		return nil, 0, err
	}
	// The database has one connection: finish the read before loading metadata.
	_ = tx.Rollback()
	fallback := make(map[string]string, len(out))
	for _, x := range out {
		fallback[x.ID] = x.Title
	}
	meta, err := s.loadMeta(ctx, fallback)
	if err != nil {
		return nil, 0, err
	}
	for i := range out {
		out[i].Meta = meta[out[i].ID]
	}
	return out, total, nil
}

// Resolve one unfinished volume per series in this window, independent of the
// continue shelf limit. The inner lookup uses books(series_id) and progress(book_id).
func seriesReading(ctx context.Context, tx *sql.Tx, series []SeriesSummary) error {
	if len(series) == 0 {
		return nil
	}
	ids := make([]string, len(series))
	for i := range series {
		ids[i] = series[i].ID
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT page.key,b.id,COALESCE(m.manual_title,NULLIF(m.auto_title,''),b.title),
 b.page_count,p.page,p.updated_at
 FROM json_each(?) AS page
 JOIN visible_books b ON b.id=(
   SELECT v.id FROM visible_books v JOIN progress r ON r.book_id=v.id
   WHERE v.series_id=page.value AND r.completed=0
   ORDER BY r.updated_at DESC,v.id LIMIT 1
 )
 JOIN progress p ON p.book_id=b.id
 LEFT JOIN work_meta m ON m.work_id=b.id`, string(raw))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var index int
		var r SeriesReading
		if err := rows.Scan(&index, &r.ID, &r.Title, &r.PageCount, &r.Progress.Page, &r.Progress.UpdatedAt); err != nil {
			return err
		}
		series[index].Reading = &r
	}
	return rows.Err()
}

// SearchBooks returns one window of the books matching f and the number of
// matching books. Without a limit it returns the first MaxSearchResults.
func (s *Store) SearchBooks(ctx context.Context, f Filter, w Window) ([]BookSummary, int, error) {
	if w.Limit <= 0 {
		w.Limit = MaxSearchResults
	}
	return s.searchBooks(ctx, f, w)
}

// GroupBooks returns one window of a tag or collection, filtered and sorted
// by f like any book search; without a limit it returns every book.
func (s *Store) GroupBooks(ctx context.Context, id string, f Filter, w Window) ([]BookSummary, int, error) {
	f.Group = id
	return s.searchBooks(ctx, f, w)
}

// searchBooks builds every book list: search, author, circle, group, sort
// and window all go through the same query.
func (s *Store) searchBooks(ctx context.Context, f Filter, w Window) ([]BookSummary, int, error) {
	if err := f.validate(); err != nil {
		return nil, 0, err
	}
	if err := s.resolveGroup(ctx, &f); err != nil {
		return nil, 0, err
	}
	cond, args := f.where("b.id", "b.title", false)
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var total int
	//nolint:gosec // G202: cond is built from fixed fragments; values are bound
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM visible_books b JOIN visible_series s ON s.id = b.series_id
		LEFT JOIN work_meta m ON m.work_id = b.id WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := w.sql()
	//nolint:gosec // G202: cond and the order are fixed fragments; values are bound
	rows, err := tx.QueryContext(ctx, bookSummarySelect+`
		LEFT JOIN work_meta m ON m.work_id = b.id
		WHERE `+cond+` ORDER BY `+f.orderBy("b.id", "b.title", "public_name(s.title)", "b.title")+` LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	out := []BookSummary{}
	for rows.Next() {
		b, err := scanBookSummary(rows)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		out = append(out, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if f.Group != "" && !f.collection && len(out) > 0 {
		if err := matchSegments(ctx, tx, f.Group, out); err != nil {
			return nil, 0, err
		}
	}
	_ = tx.Rollback()
	return out, total, s.withMeta(ctx, out)
}

// matchSegments uses only the visible books in this window, in the same
// snapshot as the list. The JSON array index points back to the book so a
// match on several segments never duplicates the book or changes pagination.
func matchSegments(ctx context.Context, tx *sql.Tx, tag string, books []BookSummary) error {
	ids := make([]string, len(books))
	for i := range books {
		ids[i] = books[i].ID
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT page.key,s.id,s.title,s.start_page,s.end_page
 FROM json_each(?) AS page
 JOIN group_members m ON m.book_id=page.value AND m.group_id=?
 JOIN segments s ON s.id=m.segment_id AND s.book_id=m.book_id
 ORDER BY page.key,s.start_page,s.id`, string(raw), tag)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var i int
		var segment Segment
		if err := rows.Scan(&i, &segment.ID, &segment.Title, &segment.StartPage, &segment.EndPage); err != nil {
			return err
		}
		books[i].MatchedSegments = append(books[i].MatchedSegments, segment)
	}
	return rows.Err()
}

// Person is one author or circle with the number of visible works.
type Person struct {
	Frequency *Frequency `json:"frequency,omitempty"`
	Name      string     `json:"name"`
	Books     int        `json:"books"`
	Playback  int        `json:"playback"`
}

// People lists the authors or circles of visible works, most works first.
func (s *Store) People(ctx context.Context, role, q string) ([]Person, error) {
	if (role != "author" && role != "circle") || len([]rune(q)) > 200 {
		return nil, ErrFilter
	}
	// A book counts once whether the person is on the book or set by hand on
	// its series (automatic series people come from the books themselves).
	p := likePattern(q)
	rows, err := s.DB.QueryContext(ctx, `SELECT name, SUM(kind='manga'), SUM(kind<>'manga') FROM (
 SELECT e.name, w.id, w.kind FROM effective_people e JOIN visible_works w ON w.id=e.work_id
 WHERE e.role=? AND e.name LIKE ? ESCAPE '\'
 UNION SELECT e.name, b.id, 'manga' FROM effective_people e JOIN visible_series s ON s.id=e.work_id
 JOIN visible_books b ON b.series_id=s.id
 WHERE e.source='manual' AND e.role=? AND e.name LIKE ? ESCAPE '\' AND b.root NOT IN (SELECT root FROM unavailable_roots))
 GROUP BY name ORDER BY COUNT(*) DESC, name COLLATE NOCASE, name`, role, p, role, p)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Person{}
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.Name, &p.Books, &p.Playback); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
