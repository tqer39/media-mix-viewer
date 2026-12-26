package library

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/tqer39/media-mix-viewer/server/internal/archive"
	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

// Suggestions while typing in the search box.
//
// Asking the database for every keystroke would queue up on its one
// connection, so the names of the visible works are kept in memory in the
// folded form they are compared in. The list only ever holds names that a
// visible work carries now, for viewers and administrators alike, and every
// answer after a change first compares the visible books (see suggestState).
//
// What people type is private: it is never logged or put in an error.

// MaxSearchSuggestions is the longest answer; maxSuggestionsPerKind keeps one
// kind from filling it.
const (
	MaxSearchSuggestions  = 12
	maxSuggestionsPerKind = 3
	// suggestMaxAge is how long an added work or a changed name may take to
	// show up. Saving a reading position also counts as a change, so a list
	// without any delay would be built again all the time while someone reads.
	suggestMaxAge = 5 * time.Second
)

// SearchSuggestion is one name to choose. A series or title leads to its page.
// A name with TagID narrows by that tag, any other by the exact name.
type SearchSuggestion struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Books counts the visible books behind the name.
	Books    int    `json:"books"`
	SeriesID string `json:"seriesId,omitempty"`
	BookID   string `json:"bookId,omitempty"`
	TagID    string `json:"tagId,omitempty"`
}

// suggestKinds in the order they are offered. Tag kinds without an entry of
// their own, such as content, are offered as "tag".
var suggestKinds = []string{"series", "title", "author", "circle", "tag", "character", "original", "genre", "label", "publisher", "language"}

type suggestEntry struct {
	SearchSuggestion
	tagKind string
	order   int // of Kind in suggestKinds
	// tagOnly entries stand behind a plain name (see joinTwins).
	tagOnly bool
	// keys are the folded names that find the entry: its name, then aliases.
	keys []string
}

// wanted reports whether the entry belongs to a search target (Filter.Target).
func (e *suggestEntry) wanted(target string) bool {
	if e.tagOnly {
		return target == "tag"
	}
	switch target {
	case "", "all":
		return true
	case "title":
		return e.Kind == "series" || e.Kind == "title"
	case "tag":
		return e.TagID != ""
	default:
		return e.Kind == target || e.tagKind == target
	}
}

type suggestIndex struct {
	mu sync.Mutex
	// entries has the most books first. It is replaced, never changed.
	entries []suggestEntry
	built   time.Time
	// state and maxRow describe the visible books, change every write.
	state  string
	maxRow int64
	change suggestChange
}

// suggestChange is equal as long as nobody wrote to the database. The counters
// belong to one connection, which database/sql replaces now and then.
type suggestChange struct {
	conn         any
	own, foreign int64
}

// soundMarks joins the free-standing marks to the letter before them. NFKC
// would turn them into a space and a mark.
var soundMarks = strings.NewReplacer("゛", "\u3099", "゜", "\u309a")

// foldName removes the differences that searching ignores: full and half
// width, letter case, hiragana and katakana, and the way a voiced sound mark is
// written. An unvoiced letter still differs from the voiced one.
func foldName(s string) string {
	if !plainName(s) {
		s = strings.ToLower(norm.NFKC.String(soundMarks.Replace(s)))
	}
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'A' && r <= 'Z':
			return r + ('a' - 'A')
		case r >= 'ァ' && r <= 'ヶ', r == 'ヽ', r == 'ヾ':
			return r - ('ァ' - 'ぁ')
		}
		return r
	}, s)
}

// plainName reports whether s only has ASCII, kana and common kanji, which
// NFKC leaves alone. Most names are like that, and a search folds every name.
func plainName(s string) bool {
	for _, r := range s {
		switch {
		case r < 0x80, r >= 'ぁ' && r <= 'ゖ', r >= 'ァ' && r <= 'ヾ', r >= 0x4e00 && r <= 0x9fff:
		default:
			return false
		}
	}
	return true
}

// withoutRomaji drops the letters that an unfinished conversion leaves behind
// kana, as in "ごb" on the way to "ごぶ".
func withoutRomaji(folded string) string {
	base := strings.TrimRight(folded, "abcdefghijklmnopqrstuvwxyz")
	r := []rune(base)
	if n := len(folded) - len(base); n < 1 || n > 3 || len(r) == 0 {
		return ""
	}
	if last := r[len(r)-1]; last != 'ー' && (last < 'ぁ' || last > 'ゟ') {
		return ""
	}
	return base
}

// SearchSuggestions returns series, titles and then the other kinds of names,
// each kind together. A limit of 0 is the maximum.
func (s *Store) SearchSuggestions(ctx context.Context, q, target string, limit int, now time.Time) ([]SearchSuggestion, error) {
	q = strings.TrimSpace(q)
	if q == "" || len([]rune(q)) > 200 || limit < 0 || limit > MaxSearchSuggestions || !targetPattern.MatchString(target) {
		return nil, ErrFilter
	}
	if limit == 0 {
		limit = MaxSearchSuggestions
	}
	entries, err := s.suggestEntries(ctx, now)
	if err != nil {
		return nil, err
	}
	folded := foldName(q)
	return pickSuggestions(entries, folded, withoutRomaji(folded), target, limit), nil
}

// pickSuggestions chooses at most three names of a kind. Within a kind it
// prefers what was typed over the text without its romaji ending, then a
// beginning over a match further in, then more books. Series and titles have
// their places first; the other kinds share the rest by turns.
func pickSuggestions(entries []suggestEntry, q, kana, target string, limit int) []SearchSuggestion {
	const ranks = 4
	found := make([][ranks][]*suggestEntry, len(suggestKinds))
	for i := range entries {
		e := &entries[i]
		if !e.wanted(target) {
			continue
		}
		rank := ranks
		for _, key := range e.keys {
			if at := strings.Index(key, q); at >= 0 {
				rank = min(rank, min(at, 1))
			} else if kana != "" {
				if at := strings.Index(key, kana); at >= 0 {
					rank = min(rank, 2+min(at, 1))
				}
			}
		}
		if rank < ranks {
			found[e.order][rank] = append(found[e.order][rank], e)
		}
	}
	type match struct {
		*suggestEntry
		rank int
	}
	best := make([][]match, len(suggestKinds))
	series := map[string]string{}
	for kind := range found {
		for rank, matches := range found[kind] {
			for _, e := range matches {
				if len(best[kind]) == maxSuggestionsPerKind {
					break
				}
				// "Name 1", "Name 2" say nothing beside the series "Name".
				if name := series[e.SeriesID]; e.Kind == "title" && name != "" && strings.HasPrefix(e.keys[0], name) {
					continue
				}
				if e.Kind == "series" {
					series[e.SeriesID] = e.keys[0]
				}
				best[kind] = append(best[kind], match{e, rank})
			}
		}
	}
	places := make([]int, len(suggestKinds))
	const pages = 2 // series and title
	for kind := range pages {
		places[kind] = min(limit, len(best[kind]))
		limit -= places[kind]
	}
	for n := range maxSuggestionsPerKind {
		for rank := range ranks {
			for kind := pages; kind < len(best); kind++ {
				if limit > 0 && n < len(best[kind]) && best[kind][n].rank == rank {
					places[kind]++
					limit--
				}
			}
		}
	}
	out := []SearchSuggestion{}
	for kind, n := range places {
		for _, e := range best[kind][:n] {
			out = append(out, e.SearchSuggestion)
		}
	}
	return out
}

// suggestEntries returns the current list. If anything was written since, it is
// built again once it is old, or at once if a mount or a book went away or was hidden.
func (s *Store) suggestEntries(ctx context.Context, now time.Time) ([]suggestEntry, error) {
	conn, err := s.DB.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	// A browser drops the request when the next key is pressed. Cancelling a
	// query would close the connection and throw a nearly finished list away.
	ctx = context.WithoutCancel(ctx)
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	x := &s.suggestions
	x.mu.Lock()
	defer x.mu.Unlock()
	var change suggestChange
	if err := tx.QueryRowContext(ctx, `SELECT total_changes(),data_version FROM pragma_data_version`).Scan(&change.own, &change.foreign); err != nil {
		return nil, err
	}
	if err := conn.Raw(func(c any) error { change.conn = c; return nil }); err != nil {
		return nil, err
	}
	if x.entries != nil && change == x.change {
		return x.entries, nil
	}
	if age := now.Sub(x.built); x.entries != nil && age >= 0 && age < suggestMaxAge {
		state, err := suggestState(ctx, tx, x.maxRow)
		if err != nil {
			return nil, err
		}
		if state == x.state {
			return x.entries, nil
		}
	}
	entries, err := buildSuggestions(ctx, tx)
	if err != nil {
		return nil, err
	}
	var maxRow int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(max(rowid),0) FROM books`).Scan(&maxRow); err != nil {
		return nil, err
	}
	state, err := suggestState(ctx, tx, maxRow)
	if err != nil {
		return nil, err
	}
	x.entries, x.built, x.state, x.maxRow, x.change = entries, now, state, maxRow, change
	return entries, nil
}

// suggestState names the books that may be offered, of those known at the last
// build. New books get higher row numbers, so a scan that only adds does not
// change it. After a removal the last row number may be given out again, so
// counting rows would not be enough.
func suggestState(ctx context.Context, tx *sql.Tx, maxRow int64) (string, error) {
	var state string
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(group_concat(id),'') FROM (
 SELECT id FROM books b WHERE rowid<=? AND root IN (SELECT id FROM mounts WHERE configured AND enabled)`+notHidden+`
 AND root NOT IN (SELECT root FROM unavailable_roots) ORDER BY rowid)`, maxRow).Scan(&state)
	return state, err
}

// The first column refines the kind. Books only: a search lists books, so a name that only audio or video works
// carry would lead to an empty list. Books of a mount whose last scan failed
// are left out, as in the name lists.
const (
	suggestSeries = `SELECT '',COALESCE(m.manual_title,NULLIF(m.auto_title,''),public_name(s.title)),count(*),s.id,'',''
 FROM visible_series s JOIN visible_books b ON b.series_id=s.id LEFT JOIN work_meta m ON m.work_id=s.id
 WHERE b.root NOT IN (SELECT root FROM unavailable_roots) GROUP BY s.id`
	suggestTitles = `SELECT '',COALESCE(m.manual_title,NULLIF(m.auto_title,''),b.title),1,b.series_id,b.id,''
 FROM visible_books b LEFT JOIN work_meta m ON m.work_id=b.id
 WHERE b.root NOT IN (SELECT root FROM unavailable_roots)`
	// The same people as facetSource, both roles at once: a quarter of the time.
	suggestPeople = `SELECT role,name,count(DISTINCT id),'','','' FROM (
 SELECT e.role,e.name,b.id FROM effective_people e JOIN visible_books b ON b.id=e.work_id
 WHERE b.root NOT IN (SELECT root FROM unavailable_roots)
 UNION ALL SELECT e.role,e.name,b.id FROM effective_people e JOIN visible_series s ON s.id=e.work_id
 JOIN visible_books b ON b.series_id=s.id
 WHERE e.source='manual' AND b.root NOT IN (SELECT root FROM unavailable_roots)) GROUP BY role,name`
	suggestTags = `SELECT g.tag_kind,g.name,count(DISTINCT m.book_id),'','',g.id
 FROM library_groups g JOIN group_members m ON m.group_id=g.id JOIN visible_books b ON b.id=m.book_id
 WHERE g.kind='tag' AND b.root NOT IN (SELECT root FROM unavailable_roots) GROUP BY g.id`
)

func buildSuggestions(ctx context.Context, tx *sql.Tx) ([]suggestEntry, error) {
	entries := []suggestEntry{}
	add := func(kind, query string) error {
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			e := suggestEntry{SearchSuggestion: SearchSuggestion{Kind: kind}}
			if err := rows.Scan(&e.tagKind, &e.Name, &e.Books, &e.SeriesID, &e.BookID, &e.TagID); err != nil {
				return err
			}
			if e.Name == "" || e.Name == "/" {
				continue
			}
			if e.tagKind != metadata.KindContent && slices.Contains(suggestKinds, e.tagKind) {
				e.Kind = e.tagKind
			}
			e.keys = []string{foldName(e.Name)}
			entries = append(entries, e)
		}
		return rows.Err()
	}
	queries := [][2]string{{"series", suggestSeries}, {"title", suggestTitles}, {"tag", suggestTags}, {"author", suggestPeople}}
	for _, field := range []string{"character", "original", "genre", "label", "publisher"} {
		queries = append(queries, [2]string{field, `SELECT '',name,count(DISTINCT work_id),'','','' FROM (` + facetSource(field) + `) GROUP BY name`})
	}
	for _, q := range queries {
		if err := add(q[0], q[1]); err != nil {
			return nil, err
		}
	}
	if err := addAliases(ctx, tx, entries); err != nil {
		return nil, err
	}
	entries = joinTwins(entries)
	for i := range entries {
		entries[i].order = slices.Index(suggestKinds, entries[i].Kind)
	}
	slices.SortStableFunc(entries, func(a, b suggestEntry) int {
		if a.Books != b.Books {
			return b.Books - a.Books
		}
		if a.Kind != b.Kind {
			return a.order - b.order
		}
		return cmp.Or(archive.NaturalCompare(a.Name, b.Name),
			strings.Compare(a.SeriesID+a.BookID+a.TagID, b.SeriesID+b.BookID+b.TagID))
	})
	return slices.Clip(entries), nil
}

// joinTwins offers a character or original that is both a tag and a name read
// from the books once: as the one with more books, or the tag. Such a name is
// also found by the aliases of the tag, which itself is still offered where
// only tags are wanted.
func joinTwins(entries []suggestEntry) []suggestEntry {
	type name struct{ kind, name string }
	tags := map[name]int{}
	for i, e := range entries {
		if e.TagID != "" {
			tags[name{e.Kind, e.Name}] = i
		}
	}
	drop := map[int]bool{}
	for i, e := range entries {
		if tag, ok := tags[name{e.Kind, e.Name}]; ok && e.TagID == "" {
			if e.Books > entries[tag].Books {
				entries[tag].tagOnly = true
				entries[i].keys = entries[tag].keys
			} else {
				drop[i] = true
			}
		}
	}
	kept := entries[:0]
	for i, e := range entries {
		if !drop[i] {
			kept = append(kept, e)
		}
	}
	return kept
}

// addAliases lets a tag be found by its aliases, like the search does.
func addAliases(ctx context.Context, tx *sql.Tx, entries []suggestEntry) error {
	tags := map[string]*suggestEntry{}
	for i := range entries {
		if entries[i].TagID != "" {
			tags[entries[i].TagID] = &entries[i]
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT group_id,alias FROM tag_aliases ORDER BY group_id,alias`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, alias string
		if err := rows.Scan(&id, &alias); err != nil {
			return err
		}
		if e := tags[id]; e != nil {
			if key := foldName(alias); !slices.Contains(e.keys, key) {
				e.keys = append(e.keys, key)
			}
		}
	}
	return rows.Err()
}
