package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

// Tag and collection changes for several chosen works at once.
//
// Memberships belong to volumes, so a chosen series stands for the volumes it
// has now; later volumes do not inherit anything. One edit changes one group
// and either applies to every chosen volume or to none.

const (
	// MaxBulkItems and MaxBulkBooks bound one request: chosen works, and the
	// volumes they stand for.
	MaxBulkItems = 1000
	MaxBulkBooks = 5000
	// maxBulkUndo is how many recent edits can still be taken back.
	maxBulkUndo = 20
)

var (
	ErrBulkLimit = errors.New("too many works in one request")
	// ErrBulkUnwatched means that nobody can tell any more what was changed
	// after an edit, so its undo could take back someone's decision.
	ErrBulkUnwatched = errors.New("the record of later changes is lost; nothing was restored")
	ErrBulkChanged   = errors.New("the works or the group changed since they were shown; reload and try again")
)

// SelectedWork is one chosen card: a series or a single volume.
type SelectedWork struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// BulkGroup counts the chosen volumes that carry a group.
type BulkGroup struct {
	GroupID string `json:"groupId"`
	// Attached counts whole volumes; Auto and Held are part of it. A held tag
	// is an automatic one whose role is still undecided (tag_field_review).
	Attached int `json:"attached"`
	Auto     int `json:"auto"`
	Held     int `json:"held"`
	// Chapters counts volumes with the tag on a chapter, which bulk edits leave.
	Chapters int `json:"chapters"`
	// Revision names which volumes carry the group and how; see bulkSeen.
	Revision string `json:"revision"`
}

// BulkSeen is the group as it was shown when the edit was confirmed. An edit
// of anything else is refused, because it would not do what was agreed to.
type BulkSeen struct {
	Name    string `json:"name"`
	TagKind string `json:"tagKind"`
	// Revision is BulkGroup.Revision, empty if no chosen volume had the group.
	Revision string `json:"revision"`
}

type BulkState struct {
	// Revision names the exact volumes the choice stands for.
	Revision string `json:"revision"`
	Books    int    `json:"books"`
	// SeriesBooks counts the volumes the chosen series stand for.
	SeriesBooks int            `json:"seriesBooks"`
	Missing     []SelectedWork `json:"missing"`
	Groups      []BulkGroup    `json:"groups"`
}

type BulkNewGroup struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	TagKind string `json:"tagKind"`
}

type BulkEdit struct {
	Items    []SelectedWork `json:"items"`
	Revision string         `json:"revision"`
	Action   string         `json:"action"`
	// GroupID and Seen name an existing group, New one to create for "add".
	GroupID string        `json:"groupId"`
	Seen    *BulkSeen     `json:"seen"`
	New     *BulkNewGroup `json:"new"`
	// IncludeHeld also removes tags whose role is still undecided.
	IncludeHeld bool `json:"includeHeld"`
}

type BulkResult struct {
	GroupID string `json:"groupId"`
	Created bool   `json:"created"`
	Books   int    `json:"books"`
	// Changed volumes gained or lost the group; Confirmed ones had it
	// automatically and now keep it as if added by hand.
	Changed   int `json:"changed"`
	Confirmed int `json:"confirmed"`
	Unchanged int `json:"unchanged"`
	// Unchanged ones were as asked already or, for an undo, are left as they
	// are because someone changed them since.
	// Held counts undecided tags that were left on; part of Unchanged.
	Held int `json:"held"`
	// Undo is empty when nothing changed.
	Undo string `json:"undo,omitempty"`
}

// bulkHistory keeps recent edits in memory: undo is for a slip noticed at
// once, not a history, so what to restore ends with the process.
type bulkHistory struct {
	// one runs a single edit or undo at a time, so that the edits and the
	// rows of bulk_watch belong together.
	one   sync.Mutex
	mu    sync.Mutex
	edits []*bulkUndo
}

type bulkUndo struct {
	token, group, action string
	// name and kind are those of a group the edit created.
	name, kind          string
	created, wasDeleted bool
	books               []bulkBook
}

// bulkWatch notices what others do to the memberships an edit changed, also
// when they end up as the edit left them: an undo must not take back what a
// person decided since. Triggers see every writer. This is an ordinary table
// because a connection, and with it any temporary table, ends whenever a request
// is cancelled in the middle of a query. Rows of edits that bulkHistory no longer
// knows mean nothing: they go when the server starts and with the next edit.
// An older version ignores the table; the triggers only ever write to it.
// Setting an origin again counts, moving a member within its collection does
// not. by_edit names the later bulk edit that made the change, so that undoing
// that one lets this one be undone too.
const bulkWatch = `
CREATE TABLE IF NOT EXISTS bulk_watch(
 token TEXT NOT NULL, group_id TEXT NOT NULL, book_id TEXT NOT NULL,
 changed INTEGER NOT NULL DEFAULT 0, by_edit TEXT NOT NULL DEFAULT '', PRIMARY KEY(token,book_id));
CREATE INDEX IF NOT EXISTS bulk_watch_member ON bulk_watch(book_id,group_id);
CREATE TRIGGER IF NOT EXISTS bulk_member_added AFTER INSERT ON group_members WHEN NEW.segment_id=''
BEGIN UPDATE bulk_watch SET changed=1 WHERE book_id=NEW.book_id AND group_id=NEW.group_id; END;
CREATE TRIGGER IF NOT EXISTS bulk_member_set AFTER UPDATE OF origin,group_id,book_id,segment_id ON group_members
BEGIN UPDATE bulk_watch SET changed=1 WHERE book_id=OLD.book_id AND group_id=OLD.group_id AND OLD.segment_id=''
 OR book_id=NEW.book_id AND group_id=NEW.group_id AND NEW.segment_id=''; END;
CREATE TRIGGER IF NOT EXISTS bulk_member_gone AFTER DELETE ON group_members WHEN OLD.segment_id=''
BEGIN UPDATE bulk_watch SET changed=1 WHERE book_id=OLD.book_id AND group_id=OLD.group_id; END;
-- BEFORE, to see a tag taken off again although it is off already.
CREATE TRIGGER IF NOT EXISTS bulk_kept_off BEFORE INSERT ON tag_suppressions
BEGIN UPDATE bulk_watch SET changed=1 WHERE book_id=NEW.work_id AND group_id=NEW.group_id; END;
-- A decision on a term that has no tag yet names none, so it counts for all.
CREATE TRIGGER IF NOT EXISTS bulk_decided AFTER INSERT ON suggestions
 WHEN NEW.source='decision' AND NEW.kind='add_tag' AND NEW.segment_id=''
BEGIN UPDATE bulk_watch SET changed=1 WHERE book_id=NEW.target
 AND COALESCE(json_extract(NEW.value,'$.groupId'),'') IN ('',group_id); END;
CREATE TRIGGER IF NOT EXISTS bulk_redecided AFTER UPDATE ON suggestions
 WHEN NEW.source='decision' AND NEW.kind='add_tag' AND NEW.segment_id=''
BEGIN UPDATE bulk_watch SET changed=1 WHERE book_id=NEW.target
 AND COALESCE(json_extract(NEW.value,'$.groupId'),'') IN ('',group_id); END;`

// ForgetBulkEdits drops what an earlier run of the server watched: its edits
// can no longer be undone. Only a server that has its port, but takes no
// requests yet, may call this. Open may not: a command run beside a live server
// opens the same database.
func (s *Store) ForgetBulkEdits(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM bulk_watch`)
	return err
}

// watchBulk starts before an edit writes: what the edit changes in the reach
// of earlier ones is marked as its own.
func (s *Store) watchBulk(ctx context.Context, tx *sql.Tx, undo *bulkUndo, books string) error {
	kept, err := json.Marshal(s.bulk.tokens())
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM bulk_watch WHERE token NOT IN (SELECT value FROM json_each(?))`, string(kept)); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE bulk_watch SET by_edit=? WHERE group_id=? AND changed=0 AND book_id IN (SELECT value FROM json_each(?))`, undo.token, undo.group, books)
	return err
}

// watchedBulk follows the writes of an edit and watches its own volumes.
func watchedBulk(ctx context.Context, tx *sql.Tx, undo *bulkUndo) error {
	if _, err := tx.ExecContext(ctx, `UPDATE bulk_watch SET by_edit='' WHERE by_edit=? AND changed=0`, undo.token); err != nil {
		return err
	}
	ids := make([]string, len(undo.books))
	for i, b := range undo.books {
		ids[i] = b.id
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO bulk_watch(token,group_id,book_id) SELECT ?,?,value FROM json_each(?)`, undo.token, undo.group, string(list))
	return err
}

// bulkBook is what one volume had before the edit.
type bulkBook struct {
	id, origin   string
	position     int
	suppressed   bool
	role, reason sql.NullString
	suggestions  []suggestionRow
}

func (b bulkBook) held() bool { return b.origin == "auto" && b.role.Valid }

type suggestionRow struct {
	id, value, key, reason, source, version, created, state string
	confidence                                              float64
	decided                                                 sql.NullString
}

func (h *bulkHistory) add(u *bulkUndo) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.edits = append(h.edits, u)
	if len(h.edits) > maxBulkUndo {
		h.edits = h.edits[len(h.edits)-maxBulkUndo:]
	}
}

func (h *bulkHistory) find(token string) *bulkUndo {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, u := range h.edits {
		if u.token == token {
			return u
		}
	}
	return nil
}

func (h *bulkHistory) tokens() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, len(h.edits))
	for i, u := range h.edits {
		out[i] = u.token
	}
	return out
}

func (h *bulkHistory) drop(token string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, u := range h.edits {
		if u.token == token {
			h.edits = append(h.edits[:i:i], h.edits[i+1:]...)
			return
		}
	}
}

// expandSelection lists the visible volumes of the choice once each, in the
// order chosen and, within a series, in the order of the series screen.
func expandSelection(ctx context.Context, tx *sql.Tx, items []SelectedWork) (books []string, inSeries int, missing []SelectedWork, err error) {
	if len(items) == 0 {
		return nil, 0, nil, ErrGroup
	}
	if len(items) > MaxBulkItems {
		return nil, 0, nil, ErrBulkLimit
	}
	seen := map[string]bool{}
	ofSeries := map[string]bool{}
	missing = []SelectedWork{}
	for _, item := range items {
		var query string
		switch item.Kind {
		case "series":
			query = `SELECT id FROM visible_books WHERE series_id=? ORDER BY ` + volumeOrder
		case "book":
			query = `SELECT id FROM visible_books WHERE id=?`
		default:
			return nil, 0, nil, ErrGroup
		}
		ids, err := column(ctx, tx, query, item.ID)
		if err != nil {
			return nil, 0, nil, err
		}
		if len(ids) == 0 {
			missing = append(missing, item)
		}
		for _, id := range ids {
			if item.Kind == "series" {
				ofSeries[id] = true
			}
			if !seen[id] {
				seen[id] = true
				books = append(books, id)
			}
		}
		if len(books) > MaxBulkBooks {
			return nil, 0, nil, ErrBulkLimit
		}
	}
	return books, len(ofSeries), missing, nil
}

func column(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// bulkRevision names a list, such as the volumes a choice stands for.
func bulkRevision(list []string) string {
	h := sha256.New()
	for _, v := range list {
		h.Write([]byte(v + "\x00"))
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// bulkMember is one entry of BulkGroup.Revision: how a volume carries the
// group, as far as an edit treats it differently.
func bulkMember(id, origin string, held bool) string {
	switch {
	case origin != "auto":
		origin = "manual"
	case held:
		origin = "held"
	}
	return id + "/" + origin
}

// bulkSeen reports whether the group is still what was shown: its name, its
// kind, and which of the volumes carry it how. Anything else about the works
// or the group does not matter to the edit.
func bulkSeen(ctx context.Context, tx *sql.Tx, group string, seen BulkSeen, before []bulkBook) error {
	var kind, name, tagKind string
	err := tx.QueryRowContext(ctx, `SELECT kind,name,tag_kind FROM library_groups WHERE id=?`, group).Scan(&kind, &name, &tagKind)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if kind != "tag" {
		tagKind = ""
	}
	var members []string
	for _, b := range before {
		if b.origin != "" {
			members = append(members, bulkMember(b.id, b.origin, b.held()))
		}
	}
	revision := ""
	if len(members) > 0 {
		revision = bulkRevision(members)
	}
	if seen != (BulkSeen{Name: name, TagKind: tagKind, Revision: revision}) {
		return ErrBulkChanged
	}
	return nil
}

// BulkState reports which groups the chosen works carry.
func (s *Store) BulkState(ctx context.Context, items []SelectedWork) (BulkState, error) {
	out := BulkState{Groups: []BulkGroup{}}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		books, inSeries, missing, err := expandSelection(ctx, tx, items)
		if err != nil {
			return err
		}
		out.Revision, out.Books, out.SeriesBooks, out.Missing = bulkRevision(books), len(books), inSeries, missing
		list, err := json.Marshal(books)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT m.group_id, m.book_id, m.segment_id<>'', m.origin, r.group_id IS NOT NULL
 FROM json_each(?) j JOIN group_members m ON m.book_id=j.value
 LEFT JOIN tag_field_review r ON r.group_id=m.group_id AND r.book_id=m.book_id AND r.segment_id=m.segment_id
 ORDER BY m.group_id, j.key, m.segment_id`, string(list))
		if err != nil {
			return err
		}
		defer rows.Close()
		var g BulkGroup
		var members []string
		var lastChapter string
		done := func() {
			if len(members) > 0 {
				g.Revision = bulkRevision(members)
			}
			if g.GroupID != "" {
				out.Groups = append(out.Groups, g)
			}
		}
		for rows.Next() {
			var id, book, origin string
			var chapter, held bool
			if err := rows.Scan(&id, &book, &chapter, &origin, &held); err != nil {
				return err
			}
			if id != g.GroupID {
				done()
				g, members, lastChapter = BulkGroup{GroupID: id}, nil, ""
			}
			if chapter {
				if book != lastChapter {
					g.Chapters++
				}
				lastChapter = book
				continue
			}
			g.Attached++
			if origin == "auto" {
				g.Auto++
				if held {
					g.Held++
				}
			}
			members = append(members, bulkMember(book, origin, held))
		}
		done()
		return rows.Err()
	})
	return out, err
}

// EditBulk adds a group to every chosen volume or removes it from them.
// Volumes already as asked are not touched, so repeating an edit changes
// nothing. Adding also turns an automatic membership, held ones included, into
// a manual one: a later read or cleanup must not take away what was asked for.
// The volumes and the group are compared with what was confirmed in the same
// transaction as the change; if either differs, nothing changes.
func (s *Store) EditBulk(ctx context.Context, in BulkEdit) (BulkResult, error) {
	var out BulkResult
	undo := &bulkUndo{token: newSegmentID(), action: in.Action}
	if in.Action != "add" && in.Action != "remove" || (in.GroupID == "") == (in.New == nil) || (in.New == nil) == (in.Seen == nil) || in.New != nil && in.Action != "add" {
		return out, ErrGroup
	}
	s.bulk.one.Lock()
	defer s.bulk.one.Unlock()
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		books, _, missing, err := expandSelection(ctx, tx, in.Items)
		if err != nil {
			return err
		}
		if len(missing) > 0 {
			return ErrNotFound
		}
		if bulkRevision(books) != in.Revision {
			return ErrBulkChanged
		}
		group := in.GroupID
		if in.New != nil {
			if group, err = s.bulkGroup(ctx, tx, *in.New, undo); err != nil {
				return err
			}
		}
		undo.group = group
		out = BulkResult{GroupID: group, Created: undo.created, Books: len(books)}
		before, err := bulkBefore(ctx, tx, group, books)
		if err != nil {
			return err
		}
		if in.Seen != nil {
			if err := bulkSeen(ctx, tx, group, *in.Seen, before); err != nil {
				return err
			}
		}
		list, err := json.Marshal(books)
		if err != nil {
			return err
		}
		if err := s.watchBulk(ctx, tx, undo, string(list)); err != nil {
			return err
		}
		if in.Action == "add" {
			err = bulkAdd(ctx, tx, undo, before)
		} else {
			out.Held, err = s.bulkRemove(ctx, tx, undo, before, in.IncludeHeld)
		}
		if err != nil {
			return err
		}
		for _, b := range undo.books {
			if in.Action == "add" && b.origin != "" {
				out.Confirmed++
			} else {
				out.Changed++
			}
		}
		out.Unchanged = len(books) - len(undo.books)
		return watchedBulk(ctx, tx, undo)
	})
	if err != nil {
		return BulkResult{}, err
	}
	if len(undo.books) > 0 {
		out.Undo = undo.token
		s.bulk.add(undo)
	}
	return out, nil
}

// bulkGroup creates the group a new name means. If the name or alias is in
// use by now, that is not the new group that was confirmed.
func (s *Store) bulkGroup(ctx context.Context, tx *sql.Tx, g BulkNewGroup, undo *bulkUndo) (string, error) {
	name, err := cleanTagName(g.Name)
	if err != nil {
		return "", err
	}
	undo.created, undo.name = true, name
	if g.Kind == "collection" {
		var taken bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM library_groups WHERE kind='collection' AND name=? COLLATE NOCASE)`, name).Scan(&taken); err != nil {
			return "", err
		}
		if taken {
			return "", ErrBulkChanged
		}
		id := newSegmentID()
		_, err = tx.ExecContext(ctx, `INSERT INTO library_groups(id,kind,name) VALUES (?,'collection',?)`, id, name)
		return id, err
	}
	if g.Kind != "tag" {
		return "", ErrGroup
	}
	if g.TagKind == "" {
		g.TagKind = metadata.KindContent
	}
	if err := s.validKind(ctx, tx, g.TagKind); err != nil {
		return "", err
	}
	if taken, err := nameTaken(ctx, tx, g.TagKind, name, ""); err != nil {
		return "", err
	} else if taken {
		return "", ErrBulkChanged
	}
	undo.kind = g.TagKind
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM deleted_tags WHERE tag_kind=? AND name=?)`, g.TagKind, name).Scan(&undo.wasDeleted); err != nil {
		return "", err
	}
	return adoptTerm(ctx, tx, g.TagKind, name, "")
}

// bulkBefore reads each volume's own membership, in the given order. An
// empty origin means the group is not attached.
func bulkBefore(ctx context.Context, tx *sql.Tx, group string, books []string) ([]bulkBook, error) {
	list, err := json.Marshal(books)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT j.value, COALESCE(m.origin,''), COALESCE(m.position,0),
 EXISTS(SELECT 1 FROM tag_suppressions x WHERE x.work_id=j.value AND x.group_id=?1), r.role, r.reason
 FROM json_each(?2) j LEFT JOIN group_members m ON m.group_id=?1 AND m.book_id=j.value AND m.segment_id=''
 LEFT JOIN tag_field_review r ON r.group_id=?1 AND r.book_id=m.book_id AND r.segment_id=''
 ORDER BY j.key`, group, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]bulkBook, 0, len(books))
	for rows.Next() {
		var b bulkBook
		if err := rows.Scan(&b.id, &b.origin, &b.position, &b.suppressed, &b.role, &b.reason); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// bulkAdd puts new members after the existing ones, in the given order.
func bulkAdd(ctx context.Context, tx *sql.Tx, undo *bulkUndo, before []bulkBook) error {
	var last int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(position),0) FROM group_members WHERE group_id=?`, undo.group).Scan(&last); err != nil {
		return err
	}
	for _, b := range before {
		if b.origin == "auto" {
			if _, err := tx.ExecContext(ctx, `UPDATE group_members SET origin='manual' WHERE group_id=? AND book_id=? AND segment_id=''`, undo.group, b.id); err != nil {
				return err
			}
			undo.books = append(undo.books, b)
		}
		if b.origin != "" {
			continue
		}
		last++
		if _, err := tx.ExecContext(ctx, `INSERT INTO group_members(group_id,book_id,position,origin) VALUES (?,?,?,'manual')`, undo.group, b.id, last); err != nil {
			return err
		}
		if b.suppressed {
			if _, err := tx.ExecContext(ctx, `DELETE FROM tag_suppressions WHERE work_id=? AND group_id=?`, b.id, undo.group); err != nil {
				return err
			}
		}
		undo.books = append(undo.books, b)
	}
	return nil
}

// bulkRemove detaches the group like a removal by hand: a tag stays off on
// later rescans, and an accepted suggestion is offered again.
func (s *Store) bulkRemove(ctx context.Context, tx *sql.Tx, undo *bulkUndo, before []bulkBook, includeHeld bool) (held int, err error) {
	var tag bool
	if err := tx.QueryRowContext(ctx, `SELECT kind='tag' FROM library_groups WHERE id=?`, undo.group).Scan(&tag); err != nil {
		return 0, err
	}
	for _, b := range before {
		if b.origin == "" {
			continue
		}
		if b.held() && !includeHeld {
			held++
			continue
		}
		if tag {
			if b.suggestions, err = acceptedRows(ctx, tx, b.id, undo.group); err != nil {
				return held, err
			}
			if len(b.suggestions) > 0 {
				if err := s.reopenRemovedTag(ctx, tx, b.id, "", undo.group); err != nil {
					return held, err
				}
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tag_suppressions(work_id,group_id) VALUES (?,?)`, b.id, undo.group); err != nil {
				return held, err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM group_members WHERE group_id=? AND book_id=? AND segment_id=''`, undo.group, b.id); err != nil {
			return held, err
		}
		undo.books = append(undo.books, b)
	}
	return held, nil
}

// acceptedRows returns the suggestions reopenRemovedTag is about to change:
// the accepted decisions for the group and the rows that followed them.
func acceptedRows(ctx context.Context, tx *sql.Tx, work, group string) ([]suggestionRow, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,value,value_key,reason,confidence,source,source_version,created_at,state,decided_at
 FROM suggestions WHERE target=? AND segment_id='' AND kind='add_tag'`, work)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all, out []suggestionRow
	followed := map[string]bool{}
	for rows.Next() {
		var r suggestionRow
		if err := rows.Scan(&r.id, &r.value, &r.key, &r.reason, &r.confidence, &r.source, &r.version, &r.created, &r.state, &r.decided); err != nil {
			return nil, err
		}
		if r.source != sourceDecision {
			all = append(all, r)
			continue
		}
		if r.state != "accepted" {
			continue
		}
		var d decision
		if err := json.Unmarshal([]byte(r.value), &d); err != nil {
			return nil, err
		}
		if d.GroupID == group {
			followed[storedKey(d.TagKind, d.Name)] = true
			out = append(out, r)
		}
	}
	for _, r := range all {
		if followed[r.key] {
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

// UndoBulk takes back a recent edit where nothing happened to it since. What
// a person decided later stays, as do volumes and groups that are gone;
// Unchanged counts them. Books in the trash are not gone: like hidden ones they
// keep what belongs to them, and have it when they are back.
func (s *Store) UndoBulk(ctx context.Context, token string) (BulkResult, error) {
	s.bulk.one.Lock()
	defer s.bulk.one.Unlock()
	undo := s.bulk.find(token)
	if undo == nil {
		return BulkResult{}, ErrNotFound
	}
	var restored []string
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var watched int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM bulk_watch WHERE token=?`, token).Scan(&watched); err != nil {
			return err
		}
		if watched != len(undo.books) {
			return ErrBulkUnwatched
		}
		still, err := column(ctx, tx, `SELECT w.book_id FROM bulk_watch w JOIN library_groups g ON g.id=w.group_id
 WHERE w.token=? AND w.changed=0 AND (w.book_id IN (SELECT id FROM books) OR w.book_id IN (SELECT book_id FROM trash_items))`, token)
		if err != nil {
			return err
		}
		free := make(map[string]bool, len(still))
		for _, id := range still {
			free[id] = true
		}
		for _, b := range undo.books {
			if !free[b.id] {
				continue
			}
			if undo.action == "add" {
				err = undoAdd(ctx, tx, undo.group, b)
			} else {
				err = undoRemove(ctx, tx, undo.group, b)
			}
			if err != nil {
				return err
			}
			restored = append(restored, b.id)
		}
		if undo.created && len(restored) == len(undo.books) {
			if err := dropCreated(ctx, tx, undo); err != nil {
				return err
			}
		}
		// These are again as the edit before this one left them.
		list, err := json.Marshal(restored)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE bulk_watch SET changed=0, by_edit='' WHERE by_edit=? AND book_id IN (SELECT value FROM json_each(?))`, token, string(list)); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM bulk_watch WHERE token=?`, token)
		return err
	})
	if err != nil {
		return BulkResult{}, err
	}
	s.bulk.drop(token)
	n := len(undo.books)
	return BulkResult{GroupID: undo.group, Books: n, Changed: len(restored), Unchanged: n - len(restored)}, nil
}

// changedOne turns a statement that did not find its row into a conflict.
func changedOne(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.Join(err, ErrBulkChanged)
	}
	return nil
}

func undoAdd(ctx context.Context, tx *sql.Tx, group string, b bulkBook) error {
	if b.origin != "" {
		return changedOne(tx.ExecContext(ctx, `UPDATE group_members SET origin=? WHERE group_id=? AND book_id=? AND segment_id='' AND origin='manual'`, b.origin, group, b.id))
	}
	if err := changedOne(tx.ExecContext(ctx, `DELETE FROM group_members WHERE group_id=? AND book_id=? AND segment_id='' AND origin='manual'`, group, b.id)); err != nil {
		return err
	}
	if !b.suppressed {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tag_suppressions(work_id,group_id) VALUES (?,?)`, b.id, group)
	return err
}

func undoRemove(ctx context.Context, tx *sql.Tx, group string, b bulkBook) error {
	// A book added to a collection since may have taken the place at the end.
	if _, err := tx.ExecContext(ctx, `UPDATE group_members SET position=position+1 WHERE group_id=?1 AND position>=?2
 AND EXISTS(SELECT 1 FROM library_groups WHERE id=?1 AND kind='collection')
 AND EXISTS(SELECT 1 FROM group_members WHERE group_id=?1 AND position=?2)`, group, b.position); err != nil {
		return err
	}
	if err := changedOne(tx.ExecContext(ctx, `INSERT INTO group_members(group_id,book_id,position,origin) VALUES (?,?,?,?)
 ON CONFLICT DO NOTHING`, group, b.id, b.position, b.origin)); err != nil {
		return err
	}
	if !b.suppressed {
		if _, err := tx.ExecContext(ctx, `DELETE FROM tag_suppressions WHERE work_id=? AND group_id=?`, b.id, group); err != nil {
			return err
		}
	}
	if b.role.Valid {
		if _, err := tx.ExecContext(ctx, `INSERT INTO tag_field_review(group_id,book_id,role,reason) VALUES (?,?,?,?)`, group, b.id, b.role, b.reason); err != nil {
			return err
		}
	}
	for _, r := range b.suggestions {
		// A refresh may have rewritten the row under another ID.
		if _, err := tx.ExecContext(ctx, `DELETE FROM suggestions WHERE id=?1 OR target=?2 AND segment_id='' AND kind='add_tag' AND value_key=?3 AND source=?4`, r.id, b.id, r.key, r.source); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO suggestions(id,kind,target,value,value_key,reason,confidence,source,source_version,created_at,state,decided_at)
 VALUES (?,'add_tag',?,?,?,?,?,?,?,?,?,?)`, r.id, b.id, r.value, r.key, r.reason, r.confidence, r.source, r.version, r.created, r.state, r.decided); err != nil {
			return err
		}
	}
	return nil
}

// dropCreated removes a group the edit created, unless it is in use by now or
// someone gave it another name or kind.
func dropCreated(ctx context.Context, tx *sql.Tx, undo *bulkUndo) error {
	if undo.wasDeleted {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO deleted_tags(tag_kind,name) SELECT tag_kind,name FROM library_groups
 WHERE id=?1`+unusedGroup, undo.group, undo.name, undo.kind); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM library_groups WHERE id=?1`+unusedGroup, undo.group, undo.name, undo.kind)
	return err
}

const unusedGroup = ` AND name=?2 AND (kind='collection' OR tag_kind=?3)
 AND NOT EXISTS(SELECT 1 FROM shelves WHERE tag_id=?1)
 AND NOT EXISTS(SELECT 1 FROM group_members WHERE group_id=?1)
 AND NOT EXISTS(SELECT 1 FROM tag_aliases WHERE group_id=?1)
 AND NOT EXISTS(SELECT 1 FROM tag_links WHERE ?1 IN (character_id,original_id))
 AND NOT EXISTS(SELECT 1 FROM tag_suppressions WHERE group_id=?1)`
