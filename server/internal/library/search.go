package library

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
)

// Search and sort for the catalogue lists. Kept apart from the list queries so
// that paging can wrap the same filter: Filter.where and Filter.orderBy return
// SQL fragments that only use the aliases b (book), s (series) and m (the
// work's work_meta row).

// Filter narrows and orders a list. Zero values list everything by title.
type Filter struct {
	// Q matches the display title, the original name, authors and circles.
	Q string
	// Target limits Q to "title", "author", "circle", "tag" (any kind) or one
	// tag kind such as "character"; empty or "all" searches all of them.
	Target string
	// Tag keeps works with this tag (or a segment with it). For series, any
	// of its books.
	Tag string
	// Author and Circle match one name exactly.
	Author, Circle string
	// Sort is "title" (default), "author", "circle" or "path".
	Sort string
	// Desc reverses the order.
	Desc bool
}

var ErrFilter = errors.New("invalid search or sort")

// MaxSearchResults is the page size of a book search without a limit.
const MaxSearchResults = 500

func (f Filter) validate() error {
	switch f.Sort {
	case "", "title", "author", "circle", "path":
	default:
		return ErrFilter
	}
	if !targetPattern.MatchString(f.Target) {
		return ErrFilter
	}
	if len([]rune(f.Q)) > 200 || len([]rune(f.Author)) > 200 || len([]rune(f.Circle)) > 200 {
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
	if q := strings.TrimSpace(f.Q); q != "" {
		p := likePattern(q)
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
			parts = append(parts, displayTitle(original)+` LIKE ? ESCAPE '\'`, original+` LIKE ? ESCAPE '\'`)
			args = append(args, p, p)
			if books {
				parts = append(parts, series(`SELECT x.id FROM visible_books x LEFT JOIN work_meta xm ON xm.work_id=x.id
 WHERE COALESCE(xm.manual_title, NULLIF(xm.auto_title,''), x.title) LIKE ? ESCAPE '\' OR x.title LIKE ? ESCAPE '\'`))
				args = append(args, p, p)
			}
		}
		const people = `SELECT work_id FROM effective_people WHERE name LIKE ? ESCAPE '\' AND ? IN ('', role)`
		const tags = `SELECT m.book_id FROM group_members m JOIN library_groups g ON g.id=m.group_id
 WHERE g.kind='tag' AND ? IN ('', g.tag_kind)
 AND (g.name LIKE ? ESCAPE '\' OR g.id IN (SELECT group_id FROM tag_aliases WHERE alias LIKE ? ESCAPE '\'))`
		parts = append(parts, self+` IN (`+people+`)`, self+` IN (`+tags+`)`)
		args = append(args, p, role, kind, p, p)
		if bookSeries {
			parts = append(parts, `b.series_id IN (`+people+` AND source='manual')`)
			args = append(args, p, role)
			if titles {
				// Books also match through the series title shown on Home.
				parts = append(parts, `b.series_id IN (SELECT x.id FROM visible_series x LEFT JOIN work_meta xm ON xm.work_id=x.id
 WHERE COALESCE(xm.manual_title, NULLIF(xm.auto_title,''), public_name(x.title)) LIKE ? ESCAPE '\')`)
				args = append(args, p)
			}
		}
		if books {
			parts = append(parts, series(people), series(tags))
			args = append(args, p, role, kind, p, p)
		}
		conds = append(conds, `(`+strings.Join(parts, " OR ")+`)`)
	}
	if f.Tag != "" {
		const members = `SELECT book_id FROM group_members WHERE group_id=?`
		cond := self + ` IN (` + members + `)`
		args = append(args, f.Tag)
		if books {
			cond = `(` + cond + ` OR ` + series(members) + `)`
			args = append(args, f.Tag)
		}
		conds = append(conds, cond)
	}
	if f.Author != "" {
		people("author", f.Author)
	}
	if f.Circle != "" {
		people("circle", f.Circle)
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
	paths := strings.Join(keys, ", ")
	title := displayTitle(original) + ` COLLATE NATSORT` + dir
	first := func(role string) string {
		col := `(SELECT e.name FROM effective_people e WHERE e.work_id=` + self + ` AND e.role='` + role + `' ORDER BY e.position LIMIT 1)`
		// Works without the field go last in either direction.
		return col + ` IS NULL, ` + col + ` COLLATE NATSORT` + dir + `, ` + title + `, ` + paths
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

// SearchSeries returns one window of the series matching f, in f's order,
// and the number of matching series.
func (s *Store) SearchSeries(ctx context.Context, f Filter, w Window) ([]SeriesSummary, int, error) {
	if err := f.validate(); err != nil {
		return nil, 0, err
	}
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
		  (SELECT b2.id FROM visible_books b2 WHERE b2.series_id = s.id ORDER BY b2.rel_path LIMIT 1)`+from+`
		ORDER BY `+f.orderBy("s.id", "public_name(s.title)", "public_name(s.title)", "s.id")+` LIMIT ? OFFSET ?`,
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

// SearchBooks returns one window of the books matching f and the number of
// matching books. Without a limit it returns the first MaxSearchResults.
func (s *Store) SearchBooks(ctx context.Context, f Filter, w Window) ([]BookSummary, int, error) {
	if err := f.validate(); err != nil {
		return nil, 0, err
	}
	if w.Limit <= 0 {
		w.Limit = MaxSearchResults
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
		WHERE `+cond+` ORDER BY `+f.orderBy("b.id", "b.title", "public_name(s.title)", "b.title", "b.id")+` LIMIT ? OFFSET ?`,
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
	_ = tx.Rollback()
	return out, total, s.withMeta(ctx, out)
}

// Person is one author or circle with the number of visible works.
type Person struct {
	Name     string `json:"name"`
	Books    int    `json:"books"`
	Playback int    `json:"playback"`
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
 GROUP BY name ORDER BY COUNT(*) DESC, name COLLATE NOCASE`, role, p, role, p)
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
