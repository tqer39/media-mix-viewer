package library

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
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
	return s.EditBulk(context.Background(), in)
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
	if _, err := s.UndoBulk(context.Background(), r.Undo); err != nil {
		t.Fatal(err)
	}
}

func TestBulkSeriesStandsForItsVolumes(t *testing.T) {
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
	same(t, "state", state.Groups, []BulkGroup{{GroupID: "tag", Attached: 4}})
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
	s, _ := bulkSetup(t)
	exec(t, s, `INSERT INTO deleted_tags VALUES ('content','Fresh')`)
	before := tables(t, s)
	add := func(g BulkNewGroup) BulkResult {
		t.Helper()
		return edit(t, s, BulkEdit{Items: []SelectedWork{volume("v1")}, Action: "add", New: &g})
	}
	// The same name or an alias, whatever its case, is the existing group.
	for _, g := range []BulkNewGroup{{Kind: "tag", Name: "example"}, {Kind: "tag", Name: " SAMPLE "}} {
		r := add(g)
		if r.GroupID != "tag" || r.Created {
			t.Fatalf("%+v", r)
		}
		undo(t, s, r)
	}
	if r := add(BulkNewGroup{Kind: "collection", Name: "order"}); r.GroupID != "shelf" || r.Created {
		t.Fatalf("%+v", r)
	} else {
		undo(t, s, r)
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
	same(t, "state", state.Groups, []BulkGroup{{GroupID: "tag", Attached: 3, Auto: 1, Held: 1, Chapters: 1}})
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

func TestBulkUndoConflict(t *testing.T) {
	s, _ := bulkSetup(t)
	ctx := context.Background()
	both := []SelectedWork{volume("v1"), volume("v2")}
	added := edit(t, s, BulkEdit{Items: both, Action: "add", GroupID: "tag"})
	if err := s.EditMember(ctx, "tag", MemberEdit{Action: "remove", BookID: "v2"}); err != nil {
		t.Fatal(err)
	}
	now := tables(t, s)
	if _, err := s.UndoBulk(ctx, added.Undo); !errors.Is(err, ErrBulkChanged) {
		t.Fatal(err)
	}
	same(t, "nothing undone", tables(t, s), now)
	removed := edit(t, s, BulkEdit{Items: both, Action: "remove", GroupID: "tag"})
	if err := s.DeleteGroup(ctx, "tag"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UndoBulk(ctx, removed.Undo); !errors.Is(err, ErrBulkChanged) {
		t.Fatal(err)
	}
}

// Adding by hand must outlast whatever the automatic side does later, and
// must not take a held tag away or into another field.
func TestBulkAddedTagOutlastsAutomatic(t *testing.T) {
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
