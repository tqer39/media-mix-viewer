package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

// Suggested tags for one work or segment.
//
// Two kinds of sources feed the list. Suggestions derived from what the
// library already knows (tags of works by the same author, circle or series,
// tags that go together, tag names in the title, the originals of attached
// characters) are computed when the list is asked for: they only read this
// work's neighbourhood and always reflect the current tags, so nothing is
// precomputed for the whole library. Suggestions from elsewhere (this
// server's file name rules today; image classifiers and agents later) are
// stored rows in the shared suggestions table with their source, version,
// reason and confidence. A person's decisions (accept, hide) are stored as
// rows of the same table with source "decision", so they apply to every
// source.

// Suggestion is one candidate in the API.
type Suggestion struct {
	// Key identifies the candidate in decisions: "g:<tag ID>" for an existing
	// tag, "n:<kind>/<name>" for a name no tag has yet.
	Key      string   `json:"key"`
	GroupID  string   `json:"groupId,omitempty"`
	Name     string   `json:"name"`
	TagKind  string   `json:"tagKind"`
	New      bool     `json:"new"`
	Strength float64  `json:"strength"`
	Reasons  []Reason `json:"reasons"`
}

// Reason says why a candidate is suggested. Texts only use public values:
// tag names, author and circle names, counts.
type Reason struct {
	Source string  `json:"source"`
	Text   string  `json:"text"`
	Weight float64 `json:"weight"`
}

// Suggestions is the API response.
type Suggestions struct {
	Open     []Suggestion `json:"open"`
	Accepted []Suggestion `json:"accepted"`
	Hidden   []Suggestion `json:"hidden"`
}

// Sources of computed suggestions.
const (
	sourcePeople      = "people"
	sourceSeries      = "series"
	sourceCooccurring = "cooccurrence"
	sourceTitle       = "title"
	sourceCharacter   = "character"
	sourceDecision    = "decision"
	maxSuggestions    = 30
	minStrength       = 0.2
)

var ErrSuggestion = errors.New("invalid suggestion")

type tagInfo struct {
	id, kind, name string
	aliases        []string
}

type suggestCtx struct {
	tags     map[string]*tagInfo
	byKey    map[string]*Suggestion
	attached map[string]bool
}

func (c *suggestCtx) add(key, group, name, kind string, isNew bool, r Reason) {
	s := c.byKey[key]
	if s == nil {
		s = &Suggestion{Key: key, GroupID: group, Name: name, TagKind: kind, New: isNew}
		c.byKey[key] = s
	}
	for _, old := range s.Reasons {
		if old.Source == r.Source && old.Text == r.Text {
			return
		}
	}
	s.Reasons = append(s.Reasons, r)
	// Independent evidence adds up without passing 1.
	s.Strength = 1 - (1-s.Strength)*(1-r.Weight)
}

func (c *suggestCtx) addTag(id string, r Reason) {
	if c.attached[id] {
		return
	}
	if t := c.tags[id]; t != nil {
		c.add("g:"+id, id, t.name, t.kind, false, r)
	}
}

// damp lowers ratios that rest on few works: 1 of 1 counts as 0.5.
func damp(count, of int) float64 {
	if of == 0 {
		return 0
	}
	return float64(count) / float64(of) * float64(of) / float64(of+1)
}

func newKey(kind, name string) string {
	return "n:" + kind + "/" + strings.ToLower(name)
}

// SuggestTags lists suggested tags for a visible book or audio or video work,
// or one segment of a book.
func (s *Store) SuggestTags(ctx context.Context, work, segment string) (Suggestions, error) {
	var out Suggestions
	kind, title, err := s.workKind(ctx, work)
	if err != nil {
		return out, err
	}
	if kind == "series" || (segment != "" && kind != "book") {
		return out, ErrSuggestion
	}
	if segment != "" {
		var ok bool
		if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM segments WHERE id=? AND book_id=?)`, segment, work).Scan(&ok); err != nil || !ok {
			return out, errors.Join(err, ErrNotFound)
		}
	}
	c := &suggestCtx{tags: map[string]*tagInfo{}, byKey: map[string]*Suggestion{}, attached: map[string]bool{}}
	if err := s.loadTags(ctx, c); err != nil {
		return out, err
	}
	// Whole-work tags count as attached for segments too.
	rows, err := s.DB.QueryContext(ctx, `SELECT group_id FROM group_members WHERE book_id=? AND segment_id IN ('',?)`, work, segment)
	if err != nil {
		return out, err
	}
	var attached []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return out, err
		}
		c.attached[id] = true
		attached = append(attached, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	steps := []func(context.Context, *suggestCtx, string, []string) error{s.suggestFromPeople, s.suggestFromCooccurrence, s.suggestCharacterOriginals}
	if kind == "book" {
		steps = append(steps, s.suggestFromSeries)
	}
	for _, step := range steps {
		if err := step(ctx, c, work, attached); err != nil {
			return out, err
		}
	}
	meta, err := s.WorkMetadata(ctx, work)
	if err != nil {
		return out, err
	}
	s.suggestFromTitle(c, meta.Title+"\n"+title)
	if err := s.suggestStored(ctx, c, work, segment); err != nil {
		return out, err
	}
	return s.decide(ctx, c, work, segment)
}

func (s *Store) loadTags(ctx context.Context, c *suggestCtx) error {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, tag_kind, name FROM library_groups WHERE kind='tag' AND tag_kind<>'language'`)
	if err != nil {
		return err
	}
	for rows.Next() {
		t := &tagInfo{}
		if err := rows.Scan(&t.id, &t.kind, &t.name); err != nil {
			rows.Close()
			return err
		}
		c.tags[t.id] = t
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	rows, err = s.DB.QueryContext(ctx, `SELECT group_id, alias FROM tag_aliases`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, alias string
		if err := rows.Scan(&id, &alias); err != nil {
			return err
		}
		if t := c.tags[id]; t != nil {
			t.aliases = append(t.aliases, alias)
		}
	}
	return rows.Err()
}

// countTags counts, per tag, how many of the given works carry it.
func (s *Store) countTags(ctx context.Context, peers string, args ...any) (map[string]int, int, error) {
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM (`+peers+`)`, args...).Scan(&n); err != nil || n == 0 {
		return nil, 0, err
	}
	//nolint:gosec // G202: peers is a fixed subquery; values are bound
	rows, err := s.DB.QueryContext(ctx, `SELECT group_id, COUNT(DISTINCT book_id) FROM group_members
 WHERE segment_id='' AND book_id IN (`+peers+`) GROUP BY group_id`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var id string
		var k int
		if err := rows.Scan(&id, &k); err != nil {
			return nil, 0, err
		}
		counts[id] = k
	}
	return counts, n, rows.Err()
}

func (s *Store) suggestFromPeople(ctx context.Context, c *suggestCtx, work string, _ []string) error {
	for _, role := range []struct{ id, label string }{{"author", "作者"}, {"circle", "サークル"}} {
		counts, n, err := s.countTags(ctx, `SELECT DISTINCT e2.work_id FROM effective_people e1
 JOIN effective_people e2 ON e2.role=e1.role AND e2.name=e1.name AND e2.work_id<>e1.work_id
 JOIN visible_works w ON w.id=e2.work_id WHERE e1.work_id=? AND e1.role=?`, work, role.id)
		if err != nil {
			return err
		}
		for id, k := range counts {
			c.addTag(id, Reason{sourcePeople, fmt.Sprintf("同じ%sの作品に多い（%d/%d 件）", role.label, k, n), damp(k, n)})
		}
	}
	return nil
}

func (s *Store) suggestFromSeries(ctx context.Context, c *suggestCtx, work string, _ []string) error {
	counts, n, err := s.countTags(ctx, `SELECT b.id FROM visible_books b
 WHERE b.series_id=(SELECT series_id FROM books WHERE id=?1) AND b.id<>?1`, work)
	if err != nil {
		return err
	}
	for id, k := range counts {
		c.addTag(id, Reason{sourceSeries, fmt.Sprintf("同じシリーズの作品でよく使う（%d/%d 件）", k, n), damp(k, n)})
	}
	return nil
}

// suggestFromCooccurrence suggests tags that most works with one of this
// work's tags also have. A pair must occur at least twice.
func (s *Store) suggestFromCooccurrence(ctx context.Context, c *suggestCtx, _ string, attached []string) error {
	if len(attached) == 0 {
		return nil
	}
	in := "?" + strings.Repeat(",?", len(attached)-1)
	args := make([]any, len(attached))
	for i, id := range attached {
		args[i] = id
	}
	totals := map[string]int{}
	//nolint:gosec // G202: in holds only placeholders
	rows, err := s.DB.QueryContext(ctx, `SELECT group_id, COUNT(DISTINCT book_id) FROM group_members
 WHERE segment_id='' AND group_id IN (`+in+`) AND book_id NOT IN (SELECT book_id FROM hidden_books) GROUP BY group_id`, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return err
		}
		totals[id] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	//nolint:gosec // G202: in holds only placeholders
	rows, err = s.DB.QueryContext(ctx, `SELECT a.group_id, b.group_id, COUNT(DISTINCT a.book_id) AS n
 FROM group_members a JOIN group_members b ON b.book_id=a.book_id AND b.segment_id='' AND b.group_id<>a.group_id
 WHERE a.segment_id='' AND a.group_id IN (`+in+`) AND a.book_id NOT IN (SELECT book_id FROM hidden_books) GROUP BY a.group_id, b.group_id HAVING n>=2`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var from, to string
		var n int
		if err := rows.Scan(&from, &to, &n); err != nil {
			return err
		}
		if t := c.tags[from]; t != nil {
			c.addTag(to, Reason{sourceCooccurring, fmt.Sprintf("「%s」と一緒によく付く（%d/%d 件）", t.name, n, totals[from]), damp(n, totals[from])})
		}
	}
	return rows.Err()
}

func (s *Store) suggestCharacterOriginals(ctx context.Context, c *suggestCtx, _ string, attached []string) error {
	for _, id := range attached {
		t := c.tags[id]
		if t == nil || t.kind != metadata.KindCharacter {
			continue
		}
		rows, err := s.DB.QueryContext(ctx, `SELECT original_id FROM tag_links WHERE character_id=?`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var o string
			if err := rows.Scan(&o); err != nil {
				rows.Close()
				return err
			}
			c.addTag(o, Reason{sourceCharacter, fmt.Sprintf("キャラクター「%s」の原作", t.name), 0.8})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

// meaningful leaves out names too short to match by chance: one character,
// or fewer than three letters of an alphabetic script.
func meaningful(name string) bool {
	n := utf8.RuneCountInString(name)
	if n < 2 {
		return false
	}
	ascii := strings.IndexFunc(name, func(r rune) bool { return r > unicode.MaxASCII }) < 0
	return !ascii || n >= 3
}

// suggestFromTitle suggests tags whose name or alias appears in the display
// title or the original name of the work.
func (s *Store) suggestFromTitle(c *suggestCtx, text string) {
	text = strings.ToLower(metadata.Clean(text))
	for _, t := range c.tags {
		for _, n := range append([]string{t.name}, t.aliases...) {
			if meaningful(n) && strings.Contains(text, strings.ToLower(metadata.Clean(n))) {
				c.addTag(t.id, Reason{sourceTitle, fmt.Sprintf("タイトル・名前に「%s」", n), 0.5})
				break
			}
		}
	}
}

// suggestStored adds open rows from stored sources. Names that match an
// existing tag or alias of the kind become that tag; others are new terms.
func (s *Store) suggestStored(ctx context.Context, c *suggestCtx, work, segment string) error {
	rows, err := s.DB.QueryContext(ctx, `SELECT value, reason, confidence, source FROM suggestions
 WHERE target=? AND segment_id=? AND kind='add_tag' AND state='open' AND source<>?`, work, segment, sourceDecision)
	if err != nil {
		return err
	}
	type stored struct {
		v      tagSuggestion
		reason string
		weight float64
		source string
	}
	var list []stored
	for rows.Next() {
		var raw string
		var x stored
		if err := rows.Scan(&raw, &x.reason, &x.weight, &x.source); err != nil {
			rows.Close()
			return err
		}
		if json.Unmarshal([]byte(raw), &x.v) == nil && x.v.Name != "" {
			list = append(list, x)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, x := range list {
		r := Reason{x.source, x.reason, x.weight}
		id, err := findTag(ctx, s.DB, x.v.TagKind, x.v.Name)
		if err != nil {
			return err
		}
		if id != "" {
			c.addTag(id, r)
		} else {
			c.add(newKey(x.v.TagKind, x.v.Name), "", x.v.Name, x.v.TagKind, true, r)
		}
	}
	return nil
}

// decision is the value of a "decision" row.
type decision struct {
	GroupID string `json:"groupId,omitempty"`
	Name    string `json:"name"`
	TagKind string `json:"tagKind"`
	New     bool   `json:"new,omitempty"`
}

// decide drops hidden candidates and lists accepted and hidden ones.
func (s *Store) decide(ctx context.Context, c *suggestCtx, work, segment string) (Suggestions, error) {
	out := Suggestions{Open: []Suggestion{}, Accepted: []Suggestion{}, Hidden: []Suggestion{}}
	rows, err := s.DB.QueryContext(ctx, `SELECT value_key, value, state FROM suggestions
 WHERE target=? AND segment_id=? AND kind='add_tag' AND source=?`, work, segment, sourceDecision)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, raw, state string
		if err := rows.Scan(&key, &raw, &state); err != nil {
			return out, err
		}
		var d decision
		_ = json.Unmarshal([]byte(raw), &d)
		item := Suggestion{Key: key, GroupID: d.GroupID, Name: d.Name, TagKind: d.TagKind, New: d.New, Reasons: []Reason{}}
		if found := c.byKey[key]; found != nil {
			item = *found
			delete(c.byKey, key)
		}
		switch state {
		case "never":
			out.Hidden = append(out.Hidden, item)
		case "accepted":
			// Shown with "undo" while the tag is still on the work.
			if d.GroupID != "" && c.attached[d.GroupID] {
				if t := c.tags[d.GroupID]; t != nil {
					item.GroupID, item.Name, item.TagKind = t.id, t.name, t.kind
				}
				out.Accepted = append(out.Accepted, item)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	for _, x := range c.byKey {
		if x.Strength >= minStrength {
			sort.Slice(x.Reasons, func(i, j int) bool { return x.Reasons[i].Weight > x.Reasons[j].Weight })
			out.Open = append(out.Open, *x)
		}
	}
	sort.Slice(out.Open, func(i, j int) bool {
		a, b := out.Open[i], out.Open[j]
		if a.Strength != b.Strength {
			return a.Strength > b.Strength
		}
		return a.Name < b.Name
	})
	if len(out.Open) > maxSuggestions {
		out.Open = out.Open[:maxSuggestions]
	}
	return out, nil
}

// SuggestionAction is one decision on a candidate.
type SuggestionAction struct {
	Key       string `json:"key"`
	SegmentID string `json:"segmentId"`
	// Name and TagKind describe a new term (key "n:...").
	Name    string `json:"name"`
	TagKind string `json:"tagKind"`
	// Into adds a new term to an existing tag instead of creating one; the
	// term becomes an alias when the kinds match.
	Into string `json:"into"`
}

func parseKey(a SuggestionAction) (group string, isNew bool, err error) {
	switch {
	case strings.HasPrefix(a.Key, "g:") && len(a.Key) > 2:
		return a.Key[2:], false, nil
	case strings.HasPrefix(a.Key, "n:") && a.Name != "" && a.Key == newKey(a.TagKind, a.Name):
		return "", true, nil
	}
	return "", false, ErrSuggestion
}

func (s *Store) checkTarget(ctx context.Context, q querier, work, segment string) error {
	var ok bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM visible_works WHERE id=?1)
 AND (?2='' OR EXISTS(SELECT 1 FROM segments WHERE id=?2 AND book_id=?1))`, work, segment).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

func storedKey(kind, name string) string {
	return kind + "/" + strings.ToLower(name)
}

func recordDecision(ctx context.Context, tx *sql.Tx, work, segment, key, state string, d decision) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx, `INSERT INTO suggestions(id,kind,target,segment_id,value,value_key,source,created_at,state,decided_at)
 VALUES (?,'add_tag',?,?,?,?,?,?,?,?)
 ON CONFLICT(kind,target,segment_id,value_key,source) DO UPDATE SET value=excluded.value, state=excluded.state, decided_at=excluded.decided_at`,
		newSegmentID(), work, segment, string(raw), key, sourceDecision, now, state, now); err != nil {
		return err
	}
	// Rows of other sources for the same tag follow the person's decision.
	_, err = tx.ExecContext(ctx, `UPDATE suggestions SET state=?, decided_at=? WHERE target=? AND segment_id=? AND kind='add_tag'
 AND source<>? AND value_key=?`, state, now, work, segment, sourceDecision, storedKey(d.TagKind, d.Name))
	return err
}

// AcceptSuggestions attaches the chosen candidates. Tags added this way
// are kept like manual tags and marked as coming from a suggestion.
func (s *Store) AcceptSuggestions(ctx context.Context, work string, actions []SuggestionAction) error {
	if len(actions) == 0 || len(actions) > 100 {
		return ErrSuggestion
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		for _, a := range actions {
			if err := s.checkTarget(ctx, tx, work, a.SegmentID); err != nil {
				return err
			}
			group, isNew, err := parseKey(a)
			if err != nil {
				return err
			}
			d := decision{GroupID: group, New: isNew}
			if isNew {
				name, err := cleanTagName(a.Name)
				if err != nil {
					return err
				}
				if err := s.validKind(ctx, tx, a.TagKind); err != nil {
					return err
				}
				d.Name, d.TagKind = name, a.TagKind
				if group, err = adoptTerm(ctx, tx, a.TagKind, name, a.Into); err != nil {
					return err
				}
				d.GroupID = group
			} else if err := tx.QueryRowContext(ctx, `SELECT name, tag_kind FROM library_groups WHERE id=? AND kind='tag'`, group).Scan(&d.Name, &d.TagKind); err != nil {
				return errors.Join(err, ErrNotFound)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO group_members(group_id,book_id,segment_id,position,origin)
 SELECT ?1,?2,?3,COALESCE(MAX(position),0)+1,'suggestion' FROM group_members WHERE group_id=?1
 ON CONFLICT(group_id,book_id,segment_id) DO NOTHING`, group, work, a.SegmentID); err != nil {
				return err
			}
			if a.SegmentID == "" {
				if _, err := tx.ExecContext(ctx, `DELETE FROM tag_suppressions WHERE work_id=? AND group_id=?`, work, group); err != nil {
					return err
				}
			}
			if err := recordDecision(ctx, tx, work, a.SegmentID, a.Key, "accepted", d); err != nil {
				return err
			}
		}
		return nil
	})
}

// adoptTerm finds or creates the tag for a new term. With into, the term is
// added to that tag and kept as its alias when the kinds match, so the same
// term from any source lands there next time.
func adoptTerm(ctx context.Context, tx *sql.Tx, kind, name, into string) (string, error) {
	if into == "" {
		if id, err := findTag(ctx, tx, kind, name); err != nil || id != "" {
			return id, err
		}
		id := newSegmentID()
		if _, err := tx.ExecContext(ctx, `DELETE FROM deleted_tags WHERE tag_kind=? AND name=?`, kind, name); err != nil {
			return "", err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO library_groups(id,kind,name,tag_kind) VALUES (?,'tag',?,?)`, id, name, kind)
		return id, err
	}
	var intoKind string
	err := tx.QueryRowContext(ctx, `SELECT tag_kind FROM library_groups WHERE id=? AND kind='tag'`, into).Scan(&intoKind)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if intoKind == kind {
		if taken, err := nameTaken(ctx, tx, kind, name, into); err != nil || taken {
			return "", errors.Join(err, ErrGroup)
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tag_aliases(group_id,tag_kind,alias)
 SELECT ?,?,? WHERE NOT EXISTS(SELECT 1 FROM library_groups WHERE id=? AND name=? COLLATE NOCASE)`, into, kind, name, into, name); err != nil {
			return "", err
		}
	}
	return into, nil
}

// UndoSuggestion takes back an accepted candidate: the tag comes off again if
// it was added by the suggestion, and the candidate is offered again.
func (s *Store) UndoSuggestion(ctx context.Context, work string, a SuggestionAction) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := s.checkTarget(ctx, tx, work, a.SegmentID); err != nil {
			return err
		}
		var raw string
		err := tx.QueryRowContext(ctx, `SELECT value FROM suggestions WHERE target=? AND segment_id=? AND kind='add_tag'
 AND source=? AND value_key=? AND state='accepted'`, work, a.SegmentID, sourceDecision, a.Key).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var d decision
		if err := json.Unmarshal([]byte(raw), &d); err != nil {
			return err
		}
		return s.reopen(ctx, tx, work, a.SegmentID, a.Key, d, true)
	})
}

func (s *Store) reopen(ctx context.Context, tx *sql.Tx, work, segment, key string, d decision, detach bool) error {
	if detach && d.GroupID != "" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM group_members WHERE group_id=? AND book_id=? AND segment_id=? AND origin='suggestion'
 AND NOT EXISTS (SELECT 1 FROM suggestions WHERE target=?2 AND segment_id=?3 AND kind='add_tag'
 AND source='decision' AND state='accepted' AND value_key<>?4 AND json_extract(value,'$.groupId')=?1)`, d.GroupID, work, segment, key); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM suggestions WHERE target=? AND segment_id=? AND kind='add_tag' AND source=? AND value_key=?`,
		work, segment, sourceDecision, key); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE suggestions SET state='open', decided_at=NULL WHERE target=? AND segment_id=? AND kind='add_tag'
 AND source<>? AND value_key=?`, work, segment, sourceDecision, storedKey(d.TagKind, d.Name))
	return err
}

// A normal removal also reverses any acceptance for this membership.
// New terms may have several different keys pointing to the same tag.
func (s *Store) reopenRemovedTag(ctx context.Context, tx *sql.Tx, work, segment, group string) error {
	rows, err := tx.QueryContext(ctx, `SELECT value_key,value FROM suggestions WHERE target=? AND segment_id=? AND kind='add_tag'
 AND source=? AND state='accepted' AND json_extract(value,'$.groupId')=?`, work, segment, sourceDecision, group)
	if err != nil {
		return err
	}
	defer rows.Close()
	decisions := map[string]decision{}
	for rows.Next() {
		var key, raw string
		if err := rows.Scan(&key, &raw); err != nil {
			return err
		}
		var d decision
		if err := json.Unmarshal([]byte(raw), &d); err != nil {
			return err
		}
		decisions[key] = d
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for key, d := range decisions {
		if err := s.reopen(ctx, tx, work, segment, key, d, false); err != nil {
			return err
		}
	}
	return nil
}

// HideSuggestion stops offering a candidate for this work or segment
// ("今後出さない"), or offers it again.
func (s *Store) HideSuggestion(ctx context.Context, work string, a SuggestionAction, hide bool) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := s.checkTarget(ctx, tx, work, a.SegmentID); err != nil {
			return err
		}
		// A stale tab must not replace an acceptance or discard its undo record.
		var state string
		err := tx.QueryRowContext(ctx, `SELECT state FROM suggestions WHERE target=? AND segment_id=? AND kind='add_tag' AND source=? AND value_key=?`, work, a.SegmentID, sourceDecision, a.Key).Scan(&state)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if state == "accepted" || (!hide && state != "never") {
			return ErrSuggestion
		}
		group, isNew, err := parseKey(a)
		if err != nil {
			return err
		}
		d := decision{GroupID: group, Name: a.Name, TagKind: a.TagKind, New: isNew}
		if !isNew {
			if err := tx.QueryRowContext(ctx, `SELECT name, tag_kind FROM library_groups WHERE id=? AND kind='tag'`, group).Scan(&d.Name, &d.TagKind); err != nil {
				return errors.Join(err, ErrNotFound)
			}
		}
		if !hide {
			return s.reopen(ctx, tx, work, a.SegmentID, a.Key, d, false)
		}
		return recordDecision(ctx, tx, work, a.SegmentID, a.Key, "never", d)
	})
}
