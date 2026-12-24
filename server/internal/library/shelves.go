package library

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

// A shelf is a named search, not a list of works: opening it runs the search
// again. The tag is kept in its own column so that merging and deleting tags
// can follow it. Older builds ignore this table.
const shelfSchema = `
CREATE TABLE IF NOT EXISTS shelves (
 id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, position INTEGER NOT NULL,
 filter TEXT NOT NULL, tag_id TEXT NOT NULL DEFAULT '', tag_name TEXT NOT NULL DEFAULT ''
);
`

// MaxShelves bounds what every visit to the home screen loads.
const MaxShelves = 100

var (
	ErrShelf         = errors.New("invalid shelf name or conditions")
	ErrShelfConflict = errors.New("shelf name in use or shelves changed; reload")
)

// ShelfFilter holds the query parameters of a book search under their own
// names. Every condition must hold, as in the search itself.
type ShelfFilter struct {
	Q         string   `json:"q,omitempty"`
	Target    string   `json:"target,omitempty"`
	Tag       string   `json:"tag,omitempty"`
	Author    []string `json:"author,omitempty"`
	Circle    []string `json:"circle,omitempty"`
	Genre     []string `json:"genre,omitempty"`
	Character []string `json:"character,omitempty"`
	Series    []string `json:"series,omitempty"`
	Publisher []string `json:"publisher,omitempty"`
	Label     []string `json:"label,omitempty"`
	Original  []string `json:"original,omitempty"`
	Fanza     []string `json:"fanza,omitempty"`
	Read      string   `json:"read,omitempty"`
	Missing   []string `json:"missing,omitempty"`
	Sort      string   `json:"sort,omitempty"`
	Order     string   `json:"order,omitempty"`
}

// ShelfProblem names a condition that cannot match anything now.
type ShelfProblem struct {
	Field string `json:"field"`
	// Value is only given to administrators.
	Value string `json:"value,omitempty"`
	// Reason is "deleted" (the tag is gone), "no_match" (no visible work has
	// the value), "unavailable" (either, for viewers) or "unsupported" (the
	// conditions were saved by a newer build).
	Reason string `json:"reason"`
}

type Shelf struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Filter is absent when it must not be run: see Problems.
	Filter   *ShelfFilter   `json:"filter,omitempty"`
	TagName  string         `json:"tagName,omitempty"`
	Problems []ShelfProblem `json:"problems"`
	// Revision changes with the conditions. Only administrators get it: it is
	// derived from values that viewers may not see.
	Revision string `json:"revision,omitempty"`
}

// ShelfInput creates a shelf or changes the given parts of one. A change says
// what it replaces, so that it never undoes one made on another device.
type ShelfInput struct {
	Name   *string      `json:"name"`
	Filter *ShelfFilter `json:"filter"`
	// From is the name that Name replaces.
	From string `json:"from"`
	// Revision belongs to the conditions that Filter replaces.
	Revision string `json:"revision"`
}

func shelfRevision(raw, tag string) string {
	sum := sha256.Sum256([]byte(raw + "\x00" + tag))
	return hex.EncodeToString(sum[:8])
}

// visibleName reports whether a name shows anything: format characters such as
// a zero width space, combining marks and blank letters do not.
func visibleName(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsGraphic(r) && !unicode.IsSpace(r) && !unicode.Is(unicode.M, r) &&
			!unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) && r != '\u2800'
	})
}

func (f *ShelfFilter) exact() map[string]*[]string {
	return map[string]*[]string{
		"author": &f.Author, "circle": &f.Circle, "genre": &f.Genre, "character": &f.Character, "series": &f.Series,
		"publisher": &f.Publisher, "label": &f.Label, "original": &f.Original, "fanza": &f.Fanza,
	}
}

// normalize drops what does not change the result and checks the rest with
// the rules of the search. A shelf without a condition would list everything.
func (f *ShelfFilter) normalize() error {
	search := Filter{Q: f.Q, Target: f.Target, Sort: f.Sort, Read: f.Read, Missing: f.Missing, Exact: map[string][]string{}}
	narrowed := f.Tag != "" || f.Read != "" || len(f.Missing) > 0
	for field, values := range f.exact() {
		if len(*values) > 0 {
			search.Exact[field] = *values
			narrowed = true
		}
	}
	if err := search.validate(); err != nil || (f.Order != "" && f.Order != "asc" && f.Order != "desc") {
		return ErrShelf
	}
	f.Q = strings.TrimSpace(f.Q)
	if f.Q == "" || f.Target == "all" {
		f.Target = ""
	}
	if f.Sort == "title" {
		f.Sort = ""
	}
	if f.Order == "asc" {
		f.Order = ""
	}
	if f.Q == "" && !narrowed {
		return ErrShelf
	}
	return nil
}

// Shelves lists the shelves in the administrator's order. Conditions that
// match no visible work are reported instead of being dropped. Viewers do not
// get such a value or the conditions around it: like the group list, a name
// that only hidden works carry stays hidden.
func (s *Store) Shelves(ctx context.Context, admin bool) ([]Shelf, error) {
	out := []Shelf{}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = readShelves(ctx, tx, admin)
		return err
	})
	return out, err
}

func readShelves(ctx context.Context, tx *sql.Tx, admin bool) ([]Shelf, error) {
	rows, err := tx.QueryContext(ctx, `SELECT h.id,h.name,h.filter,h.tag_id,COALESCE(g.name,h.tag_name),g.id IS NULL,
 EXISTS(SELECT 1 FROM group_members m JOIN visible_works w ON w.id=m.book_id WHERE m.group_id=h.tag_id)
 FROM shelves h LEFT JOIN library_groups g ON g.id=h.tag_id ORDER BY h.position,h.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Shelf{}
	wanted := map[string][]string{}
	for rows.Next() {
		h := Shelf{Problems: []ShelfProblem{}}
		var raw, tag string
		var deleted, used bool
		if err := rows.Scan(&h.ID, &h.Name, &raw, &tag, &h.TagName, &deleted, &used); err != nil {
			return nil, err
		}
		if admin {
			h.Revision = shelfRevision(raw, tag)
		}
		dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
		dec.DisallowUnknownFields()
		var f ShelfFilter
		if dec.Decode(&f) != nil {
			h.TagName = ""
			h.Problems = append(h.Problems, ShelfProblem{Field: "filter", Reason: "unsupported"})
			out = append(out, h)
			continue
		}
		f.Tag = tag
		if f.normalize() != nil {
			h.TagName = ""
			h.Problems = append(h.Problems, ShelfProblem{Field: "filter", Reason: "unsupported"})
			out = append(out, h)
			continue
		}
		h.Filter = &f
		switch {
		case tag == "":
		case deleted:
			h.Problems = append(h.Problems, ShelfProblem{Field: "tag", Value: h.TagName, Reason: "deleted"})
		case !used:
			h.Problems = append(h.Problems, ShelfProblem{Field: "tag", Value: h.TagName, Reason: "no_match"})
		}
		for field, values := range f.exact() {
			wanted[field] = append(wanted[field], *values...)
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	// One query per field, however many shelves use it.
	found := map[string]map[string]bool{}
	for field, values := range wanted {
		if len(values) == 0 {
			continue
		}
		if found[field], err = visibleValues(ctx, tx, field, values); err != nil {
			return nil, err
		}
	}
	for i := range out {
		h := &out[i]
		if h.Filter == nil {
			continue
		}
		exact := h.Filter.exact()
		for _, field := range MetadataFields() {
			for _, v := range *exact[field] {
				if !found[field][v] {
					h.Problems = append(h.Problems, ShelfProblem{Field: field, Value: v, Reason: "no_match"})
				}
			}
		}
		if admin || len(h.Problems) == 0 {
			continue
		}
		h.Filter, h.TagName = nil, ""
		for j := range h.Problems {
			h.Problems[j].Value, h.Problems[j].Reason = "", "unavailable"
		}
		h.Problems = slices.Compact(h.Problems)
	}
	return out, nil
}

// visibleValues returns which of the values the search would find on a book.
func visibleValues(ctx context.Context, tx *sql.Tx, field string, values []string) (map[string]bool, error) {
	source := facetSource(field)
	if field == "author" || field == "circle" {
		// The search also lists books of a mount whose last scan failed.
		source = `SELECT e.name FROM effective_people e JOIN visible_books b ON b.id=e.work_id WHERE e.role='` + field + `'
 UNION ALL SELECT e.name FROM effective_people e JOIN visible_books b ON b.series_id=e.work_id
 WHERE e.source='manual' AND e.role='` + field + `'`
	}
	slices.Sort(values)
	raw, err := json.Marshal(slices.Compact(values))
	if err != nil {
		return nil, err
	}
	//nolint:gosec // G202: field comes from MetadataFields and selects fixed SQL.
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT name FROM (`+source+`) WHERE name IN (SELECT value FROM json_each(?))`, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out[name] = true
	}
	return out, rows.Err()
}

// SaveShelf creates a shelf (empty id) or changes the given parts of one.
func (s *Store) SaveShelf(ctx context.Context, id string, in ShelfInput) (Shelf, error) {
	var saved Shelf
	name, filter := in.Name, in.Filter
	if name == nil && filter == nil || id == "" && (name == nil || filter == nil) {
		return saved, ErrShelf
	}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if id == "" {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM shelves`).Scan(&n); err != nil {
				return err
			}
			if n >= MaxShelves {
				return ErrShelf
			}
			id = newSegmentID()
			// The name is replaced below; the ID keeps it unique until then.
			if _, err := tx.ExecContext(ctx, `INSERT INTO shelves(id,name,position,filter)
 SELECT ?1,?1,COALESCE(MAX(position),0)+1,'{}' FROM shelves`, id); err != nil {
				return err
			}
		} else {
			current, revision, err := shelfNow(ctx, tx, id)
			if err != nil {
				return err
			}
			if name != nil && in.From != current || filter != nil && in.Revision != revision {
				return ErrShelfConflict
			}
		}
		if name != nil {
			clean := metadata.Clean(*name)
			if !visibleName(clean) || len([]rune(clean)) > 80 {
				return ErrShelf
			}
			res, err := tx.ExecContext(ctx, `UPDATE OR IGNORE shelves SET name=? WHERE id=?`, clean, id)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n == 0 {
				return errors.Join(err, ErrShelfConflict)
			}
		}
		if filter != nil {
			f := *filter
			if err := f.normalize(); err != nil {
				return err
			}
			tag, tagName := f.Tag, ""
			if tag != "" {
				err := tx.QueryRowContext(ctx, `SELECT name FROM library_groups WHERE id=?`, tag).Scan(&tagName)
				if errors.Is(err, sql.ErrNoRows) {
					return ErrShelf
				}
				if err != nil {
					return err
				}
			}
			f.Tag = ""
			raw, err := json.Marshal(f)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE shelves SET filter=?,tag_id=?,tag_name=? WHERE id=?`, string(raw), tag, tagName, id); err != nil {
				return err
			}
		}
		list, err := readShelves(ctx, tx, true)
		if err != nil {
			return err
		}
		saved = list[slices.IndexFunc(list, func(h Shelf) bool { return h.ID == id })]
		return nil
	})
	return saved, err
}

func shelfNow(ctx context.Context, tx *sql.Tx, id string) (name, revision string, err error) {
	var raw, tag string
	err = tx.QueryRowContext(ctx, `SELECT name,filter,tag_id FROM shelves WHERE id=?`, id).Scan(&name, &raw, &tag)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return name, shelfRevision(raw, tag), err
}

// DeleteShelf removes the saved conditions only; works are never touched.
func (s *Store) DeleteShelf(ctx context.Context, id, revision string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		_, now, err := shelfNow(ctx, tx, id)
		if err != nil {
			return err
		}
		if now != revision {
			return ErrShelfConflict
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM shelves WHERE id=?`, id)
		return err
	})
}

// OrderShelves stores the complete order. It is refused unless from is the
// order now and ids holds the same shelves: it was made from an old view.
func (s *Store) OrderShelves(ctx context.Context, from, ids []string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		var now string
		if err := tx.QueryRowContext(ctx, `SELECT json_group_array(id) FROM (SELECT id FROM shelves ORDER BY position,id)`).Scan(&now); err != nil {
			return err
		}
		var current []string
		if err := json.Unmarshal([]byte(now), &current); err != nil {
			return err
		}
		if !slices.Equal(current, from) || !slices.Equal(slices.Sorted(slices.Values(current)), slices.Sorted(slices.Values(ids))) {
			return ErrShelfConflict
		}
		for i, id := range ids {
			if _, err := tx.ExecContext(ctx, `UPDATE shelves SET position=? WHERE id=?`, i+1, id); err != nil {
				return err
			}
		}
		return nil
	})
}
