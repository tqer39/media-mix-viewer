package library

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// All names are invented. Series "s" has volumes 1, 2 and 10; "o" has one.
func bulkSetup(t *testing.T) (*Store, string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "bulk.db")
	s := &Store{}
	reopenFieldDB(t, s, file)
	exec(t, s, `INSERT INTO series VALUES ('s','library','S','S'),('o','library','O','O'),('h','hidden','H','H');
 INSERT INTO books VALUES ('v10','s','library','S/10.cbz','10',1,1,1),('v2','s','library','S/2.cbz','2',1,1,1),
 ('v1','s','library','S/1.cbz','1',1,1,1),('solo','o','library','O/1.cbz','1',1,1,1),('gone','h','hidden','H/1.cbz','1',1,1,1);
 INSERT INTO library_groups(id,kind,name) VALUES ('tag','tag','Example'),('shelf','collection','Order');
 INSERT INTO tag_aliases VALUES ('tag','content','Sample');`)
	return s, file
}

func exec(t *testing.T, s *Store, query string, args ...any) {
	t.Helper()
	if _, err := s.DB.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func series(id string) SelectedWork { return SelectedWork{"series", id} }
func volume(id string) SelectedWork { return SelectedWork{"book", id} }

func edit(t *testing.T, s *Store, in BulkEdit) BulkResult {
	t.Helper()
	out, err := tryEdit(t, s, in)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func tryEdit(t *testing.T, s *Store, in BulkEdit) (BulkResult, error) {
	t.Helper()
	state, err := s.BulkState(context.Background(), in.Items)
	if err != nil {
		t.Fatal(err)
	}
	if in.Revision == "" {
		in.Revision = state.Revision
	}
	if in.Seen == nil && in.GroupID != "" {
		in.Seen = shown(t, s, state, in.GroupID)
	}
	return s.EditBulk(context.Background(), in)
}

// shown is what the confirmation shows of a group.
func shown(t *testing.T, s *Store, state BulkState, group string) *BulkSeen {
	t.Helper()
	var seen BulkSeen
	if err := s.DB.QueryRow(`SELECT name, CASE kind WHEN 'tag' THEN tag_kind ELSE '' END FROM library_groups WHERE id=?`, group).Scan(&seen.Name, &seen.TagKind); err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	for _, g := range state.Groups {
		if g.GroupID == group {
			seen.Revision = g.Revision
		}
	}
	return &seen
}

func stateOf(t *testing.T, s *Store, items ...SelectedWork) BulkState {
	t.Helper()
	state, err := s.BulkState(context.Background(), items)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

// counts leaves out the opaque revisions.
func counts(state BulkState) []BulkGroup {
	out := append([]BulkGroup{}, state.Groups...)
	for i := range out {
		out[i].Revision = ""
	}
	return out
}

// tables lists everything a bulk edit may touch.
func tables(t *testing.T, s *Store) []string {
	t.Helper()
	var out []string
	for _, q := range []string{
		`SELECT 'member',group_id,book_id,segment_id,position,origin FROM group_members`,
		`SELECT 'off',work_id,group_id,'','','' FROM tag_suppressions`,
		`SELECT 'review',group_id,book_id,segment_id,role,reason FROM tag_field_review`,
		`SELECT 'group',id,kind,name,tag_kind,'' FROM library_groups`,
		`SELECT 'deleted',tag_kind,name,'','','' FROM deleted_tags`,
		`SELECT 'suggestion',id,value_key,value,state,COALESCE(decided_at,'') FROM suggestions`,
	} {
		rows, err := s.DB.Query(q + " ORDER BY 1,2,3,4,5,6")
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var v [6]string
			if err := rows.Scan(&v[0], &v[1], &v[2], &v[3], &v[4], &v[5]); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprint(v))
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func order(t *testing.T, s *Store, group string) []string {
	t.Helper()
	rows, err := s.DB.Query(`SELECT book_id FROM group_members WHERE group_id=? ORDER BY position`, group)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s:\n got %v\nwant %v", what, got, want)
	}
}

func undo(t *testing.T, s *Store, r BulkResult) {
	t.Helper()
	undoSome(t, s, r, 0)
}

// undoSome expects that many volumes to stay as they are.
func undoSome(t *testing.T, s *Store, r BulkResult, left int) {
	t.Helper()
	got, err := s.UndoBulk(context.Background(), r.Undo)
	if err != nil {
		t.Fatal(err)
	}
	if n := r.Changed + r.Confirmed; got.Books != n || got.Unchanged != left || got.Changed != n-left {
		t.Fatalf("undo of %d: %+v, want %d left", n, got, left)
	}
}

func TestBulkSeriesStandsForItsVolumes(t *testing.T) {
	t.Parallel()
	s, _ := bulkSetup(t)
	exec(t, s, `INSERT INTO group_members(group_id,book_id,position,origin) VALUES ('tag','v2',1,'auto')`)
	before := tables(t, s)
	// v2 is chosen twice and counts once; its automatic tag becomes a manual one.
	in := BulkEdit{Items: []SelectedWork{volume("v2"), series("s"), volume("solo")}, Action: "add", GroupID: "tag"}
	first := edit(t, s, in)
	if first.Books != 4 || first.Changed != 3 || first.Confirmed != 1 || first.Unchanged != 0 || first.Undo == "" {
		t.Fatalf("%+v", first)
	}
	after := tables(t, s)
	if again := edit(t, s, in); again.Changed != 0 || again.Confirmed != 0 || again.Unchanged != 4 || again.Undo != "" {
		t.Fatalf("repeat: %+v", again)
	}
	same(t, "repeat", tables(t, s), after)
	state, err := s.BulkState(context.Background(), in.Items)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "state", counts(state), []BulkGroup{{GroupID: "tag", Attached: 4}})
	if state.Books != 4 || state.SeriesBooks != 3 {
		t.Fatalf("%+v", state)
	}
	undo(t, s, first)
	same(t, "undo", tables(t, s), before)
	if _, err := s.UndoBulk(context.Background(), first.Undo); !errors.Is(err, ErrNotFound) {
		t.Fatal("undone twice", err)
	}
}

func TestBulkCollectionOrder(t *testing.T) {
	t.Parallel()
	s, _ := bulkSetup(t)
	add := func(items ...SelectedWork) BulkResult {
		t.Helper()
		return edit(t, s, BulkEdit{Items: items, Action: "add", GroupID: "shelf"})
	}
	add(volume("solo"))
	add(volume("v10"), series("s"))
	same(t, "order", order(t, s, "shelf"), []string{"solo", "v10", "v1", "v2"})
	r := edit(t, s, BulkEdit{Items: []SelectedWork{volume("v2"), volume("v10")}, Action: "remove", GroupID: "shelf"})
	var off int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM tag_suppressions`).Scan(&off); err != nil || off != 0 {
		t.Fatal("a collection has no automatic members to keep off", off, err)
	}
	undo(t, s, r)
	same(t, "undone order", order(t, s, "shelf"), []string{"solo", "v10", "v1", "v2"})
	// Another volume takes the freed last place before the undo.
	r = edit(t, s, BulkEdit{Items: []SelectedWork{volume("v2")}, Action: "remove", GroupID: "shelf"})
	exec(t, s, `INSERT INTO books VALUES ('new','o','library','O/2.cbz','2',1,1,1)`)
	add(volume("new"))
	undo(t, s, r)
	same(t, "shifted order", order(t, s, "shelf"), []string{"solo", "v10", "v1", "v2", "new"})
}

func TestBulkAllOrNothing(t *testing.T) {
	t.Parallel()
	s, _ := bulkSetup(t)
	ctx := context.Background()
	before := tables(t, s)
	try := func(name string, want error, in BulkEdit) {
		t.Helper()
		if _, err := tryEdit(t, s, in); !errors.Is(err, want) {
			t.Fatalf("%s: %v", name, err)
		}
		same(t, name, tables(t, s), before)
	}
	one := []SelectedWork{volume("v1")}
	for _, item := range []SelectedWork{volume("nope"), series("nope"), volume("gone"), series("h")} {
		try("missing "+item.ID, ErrNotFound, BulkEdit{Items: append(one, item), Action: "add", New: &BulkNewGroup{Kind: "tag", Name: "Fresh"}})
	}
	state, err := s.BulkState(ctx, append(one, volume("gone")))
	if err != nil || state.Books != 1 {
		t.Fatal(state, err)
	}
	same(t, "missing", state.Missing, []SelectedWork{volume("gone")})
	try("no group", ErrNotFound, BulkEdit{Items: one, Action: "add", GroupID: "nope"})
	try("stale", ErrBulkChanged, BulkEdit{Items: one, Action: "add", GroupID: "tag", Revision: "old"})
	try("both", ErrGroup, BulkEdit{Items: one, Action: "add", GroupID: "tag", New: &BulkNewGroup{Kind: "tag", Name: "x"}})
	try("neither", ErrGroup, BulkEdit{Items: one, Action: "add"})
	try("remove by name", ErrGroup, BulkEdit{Items: one, Action: "remove", New: &BulkNewGroup{Kind: "tag", Name: "Example"}})
	try("action", ErrGroup, BulkEdit{Items: one, Action: "up", GroupID: "shelf"})
	try("kind", ErrTagKind, BulkEdit{Items: one, Action: "add", New: &BulkNewGroup{Kind: "tag", TagKind: "nope", Name: "x"}})
	try("name", ErrGroup, BulkEdit{Items: one, Action: "add", New: &BulkNewGroup{Kind: "tag", Name: "  "}})
	if _, err := s.BulkState(ctx, nil); !errors.Is(err, ErrGroup) {
		t.Fatal(err)
	}
	if _, err := s.BulkState(ctx, []SelectedWork{{"audio", "v1"}}); !errors.Is(err, ErrGroup) {
		t.Fatal(err)
	}
	if _, err := s.BulkState(ctx, make([]SelectedWork, MaxBulkItems+1)); !errors.Is(err, ErrBulkLimit) {
		t.Fatal(err)
	}
	// A failure half way through leaves nothing behind.
	exec(t, s, `CREATE TRIGGER fail BEFORE INSERT ON group_members WHEN NEW.book_id='v10' BEGIN SELECT RAISE(ABORT,'stop'); END`)
	if _, err := tryEdit(t, s, BulkEdit{Items: []SelectedWork{series("s")}, Action: "add", New: &BulkNewGroup{Kind: "tag", Name: "Fresh"}}); err == nil {
		t.Fatal("no failure")
	}
	same(t, "half way", tables(t, s), before)
	exec(t, s, `DROP TRIGGER fail;
 WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<5001)
 INSERT INTO books SELECT 'x'||i,'o','library','O/x'||i,'x',1,1,1 FROM n`)
	if _, err := s.BulkState(ctx, []SelectedWork{series("o")}); !errors.Is(err, ErrBulkLimit) {
		t.Fatal(err)
	}
}

func TestBulkNewGroup(t *testing.T) {
	t.Parallel()
	s, _ := bulkSetup(t)
	exec(t, s, `INSERT INTO deleted_tags VALUES ('content','Fresh')`)
	before := tables(t, s)
	add := func(g BulkNewGroup) BulkResult {
		t.Helper()
		return edit(t, s, BulkEdit{Items: []SelectedWork{volume("v1")}, Action: "add", New: &g})
	}
	// A name or an alias in use by now, whatever its case, is not a new group.
	for _, g := range []BulkNewGroup{{Kind: "tag", Name: "example"}, {Kind: "tag", Name: " SAMPLE "}, {Kind: "collection", Name: "order"}} {
		if _, err := tryEdit(t, s, BulkEdit{Items: []SelectedWork{volume("v1")}, Action: "add", New: &g}); !errors.Is(err, ErrBulkChanged) {
			t.Fatal(g, err)
		}
	}
	same(t, "existing", tables(t, s), before)
	// The same name in another kind is another tag.
	if r := add(BulkNewGroup{Kind: "tag", TagKind: "character", Name: "Example"}); !r.Created {
		t.Fatalf("%+v", r)
	} else {
		undo(t, s, r)
	}
	for _, kind := range []string{"tag", "collection"} {
		r := add(BulkNewGroup{Kind: kind, Name: "Fresh"})
		if !r.Created || r.Changed != 1 {
			t.Fatalf("%+v", r)
		}
		undo(t, s, r)
	}
	// Undo also takes the new group away again.
	same(t, "undo", tables(t, s), before)
	// Unless it is in use elsewhere by now.
	r := add(BulkNewGroup{Kind: "tag", Name: "Fresh"})
	edit(t, s, BulkEdit{Items: []SelectedWork{volume("solo")}, Action: "add", GroupID: r.GroupID})
	undo(t, s, r)
	same(t, "in use", order(t, s, r.GroupID), []string{"solo"})
}

func TestBulkRemoveHeldAndUndo(t *testing.T) {
	t.Parallel()
	s, _ := bulkSetup(t)
	exec(t, s, `INSERT INTO segments(id,book_id,title,start_page,end_page,created_at,updated_at) VALUES ('ch','v10','Part',0,0,'t','t');
 INSERT INTO group_members(group_id,book_id,segment_id,position,origin) VALUES
 ('tag','v1','',4,'auto'),('tag','v2','',5,'manual'),('tag','v10','ch',6,'manual'),('tag','solo','',7,'suggestion');
 INSERT INTO tag_field_review(group_id,book_id,role,reason) VALUES ('tag','v1','unknown','no_evidence');
 INSERT INTO suggestions(id,kind,target,value,value_key,source,created_at,state,decided_at) VALUES
 ('a','add_tag','solo','{"groupId":"tag","name":"Example","tagKind":"content"}','g:tag','decision','t','accepted','t'),
 ('b','add_tag','solo','{"name":"Example","tagKind":"content"}','content/example','filename','t','accepted','t'),
 ('c','add_tag','solo','{"name":"Other","tagKind":"content"}','content/other','filename','t','dismissed','t')`)
	before := tables(t, s)
	all := []SelectedWork{series("s"), volume("solo")}
	state, err := s.BulkState(context.Background(), all)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "state", counts(state), []BulkGroup{{GroupID: "tag", Attached: 3, Auto: 1, Held: 1, Chapters: 1}})
	in := BulkEdit{Items: all, Action: "remove", GroupID: "tag"}
	r := edit(t, s, in)
	if r.Changed != 2 || r.Unchanged != 2 || r.Held != 1 {
		t.Fatalf("%+v", r)
	}
	// The undecided tag and the chapter's own tag are still there.
	same(t, "left", order(t, s, "tag"), []string{"v1", "v10"})
	var open int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM suggestions WHERE state='open' AND id='b'`).Scan(&open); err != nil || open != 1 {
		t.Fatal("suggestion not offered again", open, err)
	}
	undo(t, s, r)
	same(t, "undo", tables(t, s), before)
	in.IncludeHeld = true
	if r = edit(t, s, in); r.Changed != 3 || r.Held != 0 {
		t.Fatalf("%+v", r)
	}
	same(t, "only the chapter", order(t, s, "tag"), []string{"v10"})
	undo(t, s, r)
	same(t, "undo held", tables(t, s), before)
}

// The edit does what the confirmation showed, or nothing.
func TestBulkConfirmedStateMustHold(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	member := func(action, id string) func(*Store) error {
		return func(s *Store) error { return s.EditMember(ctx, "tag", MemberEdit{Action: action, BookID: id}) }
	}
	run := func(query string) func(*Store) error {
		return func(s *Store) error { _, err := s.DB.Exec(query); return err }
	}
	for name, c := range map[string]struct {
		change func(*Store) error
		want   error
	}{
		"added elsewhere":   {member("add", "v2"), ErrBulkChanged},
		"removed elsewhere": {member("remove", "v1"), ErrBulkChanged},
		// The count stays the same, the volumes do not.
		"another volume": {func(s *Store) error {
			return errors.Join(member("remove", "v1")(s), member("add", "v2")(s))
		}, ErrBulkChanged},
		"automatic became manual": {member("add", "v10"), ErrBulkChanged},
		"now undecided":           {run(`INSERT INTO tag_field_review(group_id,book_id,role,reason) VALUES ('tag','v10','unknown','no_evidence')`), ErrBulkChanged},
		"renamed": {func(s *Store) error {
			_, err := s.SaveGroup(ctx, Group{ID: "tag", Kind: "tag", Name: "Renamed", TagKind: "content"})
			return err
		}, ErrBulkChanged},
		"other kind": {func(s *Store) error {
			_, err := s.SaveGroup(ctx, Group{ID: "tag", Kind: "tag", Name: "Example", TagKind: "character"})
			return err
		}, ErrBulkChanged},
		"another tag merged into it": {func(s *Store) error { return s.MergeTags(ctx, "src", "tag") }, ErrBulkChanged},
		"merged away":                {func(s *Store) error { return s.MergeTags(ctx, "tag", "src") }, ErrNotFound},
		"deleted":                    {func(s *Store) error { return s.DeleteGroup(ctx, "tag") }, ErrNotFound},
		// Nothing of this was shown, and none of it changes what is done.
		"new alias":      {func(s *Store) error { return s.SetAliases(ctx, "tag", []string{"Sample", "Second"}) }, nil},
		"reading":        {run(`INSERT INTO progress(book_id,page,completed,updated_at) VALUES ('v1',3,0,'t')`), nil},
		"volume outside": {member("add", "solo"), nil},
		"other tag": {func(s *Store) error {
			return s.EditMember(ctx, "src", MemberEdit{Action: "add", BookID: "v1"})
		}, nil},
	} {
		for _, action := range []string{"add", "remove"} {
			t.Run(name+" "+action, func(t *testing.T) {
				s, _ := bulkSetup(t)
				exec(t, s, `INSERT INTO group_members(group_id,book_id,position,origin) VALUES ('tag','v1',1,'manual'),('tag','v10',2,'auto');
 INSERT INTO library_groups(id,kind,name) VALUES ('src','tag','Source'); INSERT INTO group_members(group_id,book_id) VALUES ('src','v2')`)
				state := stateOf(t, s, series("s"))
				in := BulkEdit{Items: []SelectedWork{series("s")}, Revision: state.Revision, Action: action, GroupID: "tag", Seen: shown(t, s, state, "tag")}
				if err := c.change(s); err != nil {
					t.Fatal(err)
				}
				before := tables(t, s)
				if _, err := s.EditBulk(ctx, in); !errors.Is(err, c.want) {
					t.Fatalf("got %v, want %v", err, c.want)
				}
				if c.want != nil {
					same(t, "nothing changed", tables(t, s), before)
				}
			})
		}
	}
	// An alias taken since is not the new tag that was confirmed.
	s, _ := bulkSetup(t)
	in := BulkEdit{Items: []SelectedWork{volume("v1")}, Revision: stateOf(t, s, volume("v1")).Revision, Action: "add", New: &BulkNewGroup{Kind: "tag", Name: "Fresh"}}
	if err := s.SetAliases(ctx, "tag", []string{"Fresh"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EditBulk(ctx, in); !errors.Is(err, ErrBulkChanged) {
		t.Fatal(err)
	}
	// A tag none of them had is compared as well.
	in = BulkEdit{Items: in.Items, Revision: in.Revision, Action: "add", GroupID: "tag", Seen: &BulkSeen{Name: "Example", TagKind: "content"}}
	if err := member("add", "v1")(s); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EditBulk(ctx, in); !errors.Is(err, ErrBulkChanged) {
		t.Fatal(err)
	}
	in.Seen = nil
	if _, err := s.EditBulk(ctx, in); !errors.Is(err, ErrGroup) {
		t.Fatal("edit without what was shown", err)
	}
}

// Undo takes back only what nobody touched since, even if it looks the same.
func TestBulkUndoKeepsLaterDecisions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	three := []SelectedWork{volume("v1"), volume("v2"), volume("v10")}
	person := func(t *testing.T, s *Store, actions ...string) {
		t.Helper()
		for _, a := range actions {
			if err := s.EditMember(ctx, "tag", MemberEdit{Action: a, BookID: "v2"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, c := range map[string]struct {
		origin, action string
		later          []string
		want           string
	}{
		"added, removed":            {"", "add", []string{"remove"}, ""},
		"added, off and on again":   {"", "add", []string{"remove", "add"}, "manual"},
		"added, set again":          {"", "add", []string{"add"}, "manual"},
		"confirmed, set again":      {"auto", "add", []string{"add"}, "manual"},
		"removed, put back":         {"manual", "remove", []string{"add"}, "manual"},
		"removed, on and off again": {"manual", "remove", []string{"add", "remove"}, ""},
		"removed, removed again":    {"auto", "remove", []string{"remove"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := bulkSetup(t)
			if c.origin != "" {
				exec(t, s, `INSERT INTO group_members(group_id,book_id,origin) SELECT 'tag',id,?1 FROM books WHERE series_id='s'`, c.origin)
			}
			r := edit(t, s, BulkEdit{Items: three, Action: c.action, GroupID: "tag"})
			person(t, s, c.later...)
			undoSome(t, s, r, 1)
			for id, want := range map[string]string{"v1": c.origin, "v2": c.want, "v10": c.origin} {
				var got string
				if err := s.DB.QueryRow(`SELECT COALESCE((SELECT origin FROM group_members WHERE group_id='tag' AND book_id=?),'')`, id).Scan(&got); err != nil || got != want {
					t.Fatalf("%s: %q, want %q %v", id, got, want, err)
				}
			}
			var off bool
			if err := s.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM tag_suppressions WHERE group_id='tag' AND work_id='v2')`).Scan(&off); err != nil || off != (c.want == "") {
				t.Fatal("kept off:", off, err)
			}
		})
	}

	t.Run("suggestion turned down", func(t *testing.T) {
		s, _ := bulkSetup(t)
		exec(t, s, `INSERT INTO suggestions(id,kind,target,value,value_key,source,created_at,state) VALUES
 ('b','add_tag','v1','{"name":"Example","tagKind":"content"}','content/example','filename','t','open')`)
		a := SuggestionAction{Key: "g:tag"}
		if err := s.AcceptSuggestions(ctx, "v1", []SuggestionAction{a}); err != nil {
			t.Fatal(err)
		}
		r := edit(t, s, BulkEdit{Items: three[:1], Action: "remove", GroupID: "tag"})
		if err := s.HideSuggestion(ctx, "v1", a, true); err != nil {
			t.Fatal(err)
		}
		now := tables(t, s)
		undoSome(t, s, r, 1)
		same(t, "the decision stays", tables(t, s), now)
	})
	t.Run("group gone", func(t *testing.T) {
		s, _ := bulkSetup(t)
		exec(t, s, `INSERT INTO library_groups(id,kind,name) VALUES ('dst','tag','Target')`)
		r := edit(t, s, BulkEdit{Items: three, Action: "add", GroupID: "tag"})
		if err := s.MergeTags(ctx, "tag", "dst"); err != nil {
			t.Fatal(err)
		}
		now := tables(t, s)
		undoSome(t, s, r, 3)
		same(t, "merged tag", tables(t, s), now)
	})
	t.Run("volume gone", func(t *testing.T) {
		s, _ := bulkSetup(t)
		exec(t, s, `INSERT INTO group_members(group_id,book_id) VALUES ('tag','v1'),('tag','v2')`)
		r := edit(t, s, BulkEdit{Items: three[:2], Action: "remove", GroupID: "tag"})
		exec(t, s, `DELETE FROM books WHERE id='v1'`)
		undoSome(t, s, r, 1)
		same(t, "no row for a volume that is gone", order(t, s, "tag"), []string{"v2"})
	})
	t.Run("moved in its collection", func(t *testing.T) {
		s, _ := bulkSetup(t)
		r := edit(t, s, BulkEdit{Items: three, Action: "add", GroupID: "shelf"})
		if err := s.EditMember(ctx, "shelf", MemberEdit{Action: "up", BookID: "v10"}); err != nil {
			t.Fatal(err)
		}
		undo(t, s, r)
	})
	t.Run("a refused change does not count", func(t *testing.T) {
		s, _ := bulkSetup(t)
		r := edit(t, s, BulkEdit{Items: three, Action: "add", GroupID: "tag"})
		_ = s.inTx(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`DELETE FROM group_members`)
			return errors.Join(err, ErrGroup)
		})
		undo(t, s, r)
	})
	t.Run("one bulk edit after another", func(t *testing.T) {
		s, _ := bulkSetup(t)
		before := tables(t, s)
		first := edit(t, s, BulkEdit{Items: three, Action: "add", GroupID: "tag"})
		second := edit(t, s, BulkEdit{Items: three[:2], Action: "remove", GroupID: "tag"})
		undo(t, s, second)
		undo(t, s, first)
		same(t, "both undone", tables(t, s), before)
		// Out of turn, what the later edit did stays.
		first = edit(t, s, BulkEdit{Items: three, Action: "add", GroupID: "tag"})
		second = edit(t, s, BulkEdit{Items: three[:1], Action: "remove", GroupID: "tag"})
		undoSome(t, s, first, 1)
		undo(t, s, second)
		same(t, "only the later", order(t, s, "tag"), []string{"v1"})
	})
}

// A created group stays when someone made it theirs.
func TestBulkUndoKeepsUsedGroup(t *testing.T) {
	t.Parallel()
	mine := "Mine"
	ctx := context.Background()
	for name, c := range map[string]struct {
		kind  string
		use   func(*Store, string) error
		stays bool
	}{
		"unused tag":        {"tag", func(*Store, string) error { return nil }, false},
		"unused collection": {"collection", func(*Store, string) error { return nil }, false},
		"shelf": {"tag", func(s *Store, id string) error {
			_, err := s.SaveShelf(ctx, "", ShelfInput{Name: &mine, Filter: &ShelfFilter{Tag: id}})
			return err
		}, true},
		"alias": {"tag", func(s *Store, id string) error { return s.SetAliases(ctx, id, []string{"Other"}) }, true},
		"renamed collection": {"collection", func(s *Store, id string) error {
			_, err := s.SaveGroup(ctx, Group{ID: id, Kind: "collection", Name: "Mine"})
			return err
		}, true},
		"other kind": {"tag", func(s *Store, id string) error {
			_, err := s.SaveGroup(ctx, Group{ID: id, Kind: "tag", Name: "Fresh", TagKind: "character"})
			return err
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := bulkSetup(t)
			r := edit(t, s, BulkEdit{Items: []SelectedWork{volume("v1")}, Action: "add", New: &BulkNewGroup{Kind: c.kind, Name: "Fresh"}})
			if err := c.use(s, r.GroupID); err != nil {
				t.Fatal(err)
			}
			undo(t, s, r)
			var stays bool
			if err := s.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM library_groups WHERE id=?)`, r.GroupID).Scan(&stays); err != nil || stays != c.stays {
				t.Fatal("stays:", stays, err)
			}
			same(t, "volumes", order(t, s, r.GroupID), []string{})
		})
	}
}

// A cancelled request ends the connection to the database. That is no change
// to any tag, and changes made on the next connection are still noticed.
func TestBulkUndoOutlastsTheConnection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	// A temporary table lives exactly as long as the connection.
	mark := func(t *testing.T, s *Store) { t.Helper(); exec(t, s, `CREATE TEMP TABLE same_connection(x)`) }
	replaced := func(t *testing.T, s *Store) bool {
		t.Helper()
		var there bool
		if err := s.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM temp.sqlite_master WHERE name='same_connection')`).Scan(&there); err != nil {
			t.Fatal(err)
		}
		return !there
	}
	for name, replace := range map[string]func(*testing.T, *Store){
		"queries cancelled half way": func(t *testing.T, s *Store) {
			for range 10 {
				short, cancel := context.WithTimeout(ctx, 5*time.Millisecond)
				var n int
				err := s.DB.QueryRowContext(short, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n) SELECT COUNT(*) FROM n`).Scan(&n)
				cancel()
				if err == nil {
					t.Fatal("not cancelled")
				}
			}
		},
		"connection given up": func(t *testing.T, s *Store) {
			c, err := s.DB.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := c.Raw(func(any) error { return driver.ErrBadConn }); !errors.Is(err, driver.ErrBadConn) {
				t.Fatal(err)
			}
			_ = c.Close()
		},
	} {
		for _, action := range []string{"add", "remove"} {
			t.Run(name+", "+action, func(t *testing.T) {
				s, _ := bulkSetup(t)
				exec(t, s, `INSERT INTO group_members(group_id,book_id,position,origin) VALUES ('tag','v1',1,'auto')`)
				if action == "remove" {
					exec(t, s, `INSERT INTO group_members(group_id,book_id,position) VALUES ('tag','v2',2),('tag','v10',3)`)
				}
				before := tables(t, s)
				in := BulkEdit{Items: []SelectedWork{series("s")}, Action: action, GroupID: "tag"}
				lose := func() {
					t.Helper()
					mark(t, s)
					replace(t, s)
					if !replaced(t, s) {
						t.Fatal("still the same connection, so this test shows nothing")
					}
				}
				r := edit(t, s, in)
				lose()
				undo(t, s, r)
				same(t, "untouched", tables(t, s), before)

				// A person's decision counts before and after the connection ends.
				r = edit(t, s, in)
				for _, id := range []string{"v1", "v2"} {
					for _, a := range []string{"remove", "add"} {
						if err := s.EditMember(ctx, "tag", MemberEdit{Action: a, BookID: id}); err != nil {
							t.Fatal(err)
						}
					}
					lose()
				}
				undoSome(t, s, r, 2)
				for _, id := range []string{"v1", "v2"} {
					var origin string
					if err := s.DB.QueryRow(`SELECT origin FROM group_members WHERE group_id='tag' AND book_id=?`, id).Scan(&origin); err != nil || origin != "manual" {
						t.Fatal(id, origin, err)
					}
				}
			})
		}
	}
}

func TestBulkUndoAfterRestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, file := bulkSetup(t)
	in := BulkEdit{Items: []SelectedWork{series("s")}, Action: "add", GroupID: "tag"}
	old := edit(t, s, in)
	now := tables(t, s)
	s.DB.Close()
	s = &Store{}
	reopenFieldDB(t, s, file)
	if _, err := s.UndoBulk(ctx, old.Undo); !errors.Is(err, ErrNotFound) {
		t.Fatal("undo from before the restart:", err)
	}
	same(t, "after the restart", tables(t, s), now)
	// Edits after it are watched as usual, and the old rows are gone.
	in.Action = "remove"
	r := edit(t, s, in)
	var tokens int
	if err := s.DB.QueryRow(`SELECT COUNT(DISTINCT token) FROM bulk_watch`).Scan(&tokens); err != nil || tokens != 1 {
		t.Fatal("rows from before the restart", tokens, err)
	}
	undo(t, s, r)
	same(t, "undone", tables(t, s), now)
}

// Without the record of later changes there is no telling what a person
// decided, so nothing is restored and the reason is not "changed since".
func TestBulkUndoWithoutItsRecord(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, lose := range map[string]string{"all": `DELETE FROM bulk_watch`, "part": `DELETE FROM bulk_watch WHERE book_id='v1'`} {
		s, _ := bulkSetup(t)
		r := edit(t, s, BulkEdit{Items: []SelectedWork{series("s")}, Action: "add", GroupID: "tag"})
		exec(t, s, lose)
		now := tables(t, s)
		for range 2 {
			if _, err := s.UndoBulk(ctx, r.Undo); !errors.Is(err, ErrBulkUnwatched) {
				t.Fatal(name, err)
			}
		}
		same(t, name, tables(t, s), now)
	}
}

func TestBulkUndoRemembersTwentyEdits(t *testing.T) {
	t.Parallel()
	s, _ := bulkSetup(t)
	var all []BulkResult
	for i := range maxBulkUndo + 1 {
		all = append(all, edit(t, s, BulkEdit{Items: []SelectedWork{volume("v1")}, Action: []string{"add", "remove"}[i%2], GroupID: "tag"}))
	}
	if _, err := s.UndoBulk(context.Background(), all[0].Undo); !errors.Is(err, ErrNotFound) {
		t.Fatal("the oldest is still there", err)
	}
	for i := maxBulkUndo; i > 0; i-- {
		undo(t, s, all[i])
	}
	same(t, "after the first", order(t, s, "tag"), []string{"v1"})
}

// Tags on chapters are neither counted as the volume's nor touched, and a
// record of a tag kept off goes and comes back with the tag.
func TestBulkChaptersAndKeptOff(t *testing.T) {
	t.Parallel()
	s, _ := bulkSetup(t)
	exec(t, s, `INSERT INTO segments(id,book_id,title,start_page,end_page,created_at,updated_at) VALUES ('ch','v1','Part',0,0,'t','t'),('c2','v1','Next',0,0,'t','t');
 INSERT INTO group_members(group_id,book_id,segment_id,position,origin) VALUES ('tag','v1','ch',1,'auto'),('tag','v1','c2',2,'manual'),('tag','v1','',3,'manual');
 INSERT INTO tag_suppressions(work_id,group_id) VALUES ('v2','tag')`)
	before := tables(t, s)
	both := []SelectedWork{volume("v1"), volume("v2")}
	same(t, "state", counts(stateOf(t, s, both...)), []BulkGroup{{GroupID: "tag", Attached: 1, Chapters: 1}})
	r := edit(t, s, BulkEdit{Items: both, Action: "remove", GroupID: "tag", IncludeHeld: true})
	same(t, "chapters stay", counts(stateOf(t, s, both...)), []BulkGroup{{GroupID: "tag", Chapters: 1}})
	undo(t, s, r)
	same(t, "undo removal", tables(t, s), before)
	r = edit(t, s, BulkEdit{Items: both, Action: "add", GroupID: "tag"})
	var off int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM tag_suppressions`).Scan(&off); err != nil || off != 0 {
		t.Fatal("still kept off", off, err)
	}
	undo(t, s, r)
	same(t, "undo adding", tables(t, s), before)
}

// Adding by hand must outlast whatever the automatic side does later, and
// must not take a held tag away or into another field.
func TestBulkAddedTagOutlastsAutomatic(t *testing.T) {
	t.Parallel()
	s := tagSetup(t)
	with, held := ID("book", RootLibrary, withCIx), ID("book", RootLibrary, parody)
	tag := kindTag{"original", "架空原作"}
	group := tagByName(t, s, tag.kind, tag.name).ID
	exec(t, s, `DELETE FROM tag_field_review; INSERT INTO tag_field_review(group_id,book_id,role,reason) VALUES (?,?,'unknown','no_evidence')`, group, held)
	before := tables(t, s)
	in := BulkEdit{Items: []SelectedWork{volume(with), volume(held)}, Action: "add", GroupID: group}
	r := edit(t, s, in)
	if r.Changed != 0 || r.Confirmed != 2 || r.Undo == "" {
		t.Fatalf("%+v", r)
	}
	undo(t, s, r)
	same(t, "undo", tables(t, s), before)
	// Control: once its source is gone, an automatic tag goes with it.
	lose := func() {
		t.Helper()
		if _, err := migrateTagFields(s.DB); err != nil {
			t.Fatal(err)
		}
		exec(t, s, `UPDATE books SET rel_path=replace(rel_path,' (架空原作)',''); UPDATE work_meta SET version=''`)
		refresh(t, s)
	}
	edit(t, s, in)
	lose()
	for _, id := range []string{with, held} {
		if auto, ok := kindsOf(t, s, id)[tag]; !ok || auto {
			t.Fatal("tag added by hand is gone or automatic again", id, ok, auto)
		}
	}
	exec(t, s, `UPDATE group_members SET origin='auto'; DELETE FROM tag_field_review; UPDATE work_meta SET version=''`)
	refresh(t, s)
	if _, ok := kindsOf(t, s, with)[tag]; ok {
		t.Fatal("the control kept its automatic tag, so this test shows nothing")
	}
}

// A tag taken off stays off after a rescan and a restart; putting it back lifts that.
func TestBulkRemovedTagStaysOff(t *testing.T) {
	t.Parallel()
	s := tagSetup(t)
	id := ID("book", RootLibrary, parody)
	tag := kindTag{"original", "架空原作"}
	group := tagByName(t, s, tag.kind, tag.name).ID
	other := kindsOf(t, s, ID("book", RootLibrary, withCIx))
	recompute := func() bool {
		t.Helper()
		if _, err := migrateTagFields(s.DB); err != nil {
			t.Fatal(err)
		}
		exec(t, s, `UPDATE work_meta SET version=''`)
		refresh(t, s)
		_, ok := kindsOf(t, s, id)[tag]
		return ok
	}
	in := BulkEdit{Items: []SelectedWork{volume(id)}, Action: "remove", GroupID: group}
	r := edit(t, s, in)
	if r.Held != 0 {
		in.IncludeHeld = true
		r = edit(t, s, in)
	}
	if r.Changed != 1 || recompute() {
		t.Fatal("removed tag came back", r)
	}
	same(t, "other volume", kindsOf(t, s, ID("book", RootLibrary, withCIx)), other)
	in.Action = "add"
	edit(t, s, in)
	if !recompute() {
		t.Fatal("tag added by hand is gone")
	}
}

func TestBulkFullSize(t *testing.T) {
	t.Parallel()
	s, _ := bulkSetup(t)
	exec(t, s, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<4990)
 INSERT INTO books SELECT 'x'||i,'o','library','O/x'||i,'x'||i,1,1,1 FROM n`)
	before := tables(t, s)
	all := []SelectedWork{series("o"), series("s")}
	added := edit(t, s, BulkEdit{Items: all, Action: "add", GroupID: "tag"})
	removed := edit(t, s, BulkEdit{Items: all, Action: "remove", GroupID: "tag"})
	if added.Changed != 4994 || removed.Changed != 4994 {
		t.Fatal(added, removed)
	}
	undo(t, s, removed)
	undo(t, s, added)
	same(t, "undo", tables(t, s), before)
}
