package library

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// change edits a shelf from what it holds now, as a device with a fresh list does.
func change(t *testing.T, s *Store, id string, name *string, filter *ShelfFilter) (Shelf, error) {
	t.Helper()
	now := shelf(t, s, id, true)
	return s.SaveShelf(context.Background(), id, ShelfInput{Name: name, Filter: filter, From: now.Name, Revision: now.Revision})
}

func ptr[T any](v T) *T { return &v }

func bookIDs(t *testing.T, s *Store, f Filter) []string {
	t.Helper()
	list, total, err := s.SearchBooks(context.Background(), f, Window{})
	if err != nil {
		t.Fatal(f, err)
	}
	if total != len(list) {
		t.Fatalf("total %d of %d", total, len(list))
	}
	out := []string{}
	for _, b := range list {
		out = append(out, b.ID)
	}
	slices.Sort(out)
	return out
}

func shelf(t *testing.T, s *Store, id string, admin bool) Shelf {
	t.Helper()
	list, err := s.Shelves(context.Background(), admin)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list, func(h Shelf) bool { return h.ID == id })
	if i < 0 {
		t.Fatalf("shelf %s not listed", id)
	}
	return list[i]
}

func TestReadFilter(t *testing.T) {
	t.Parallel()
	s := tagSetup(t)
	ctx := context.Background()
	all := bookIDs(t, s, Filter{})
	a, b := ID("book", RootLibrary, parody), ID("book", RootLibrary, withCIx)
	if err := s.SaveProgress(ctx, a, 0, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveProgress(ctx, b, 0, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := bookIDs(t, s, Filter{Read: "reading"}); !slices.Equal(got, []string{a}) {
		t.Fatal("reading", got)
	}
	if got := bookIDs(t, s, Filter{Read: "finished"}); !slices.Equal(got, []string{b}) {
		t.Fatal("finished", got)
	}
	if got := bookIDs(t, s, Filter{Read: "unread"}); len(got) != len(all)-2 || slices.Contains(got, a) || slices.Contains(got, b) {
		t.Fatal("unread", got)
	}
	// The same volume must satisfy every condition.
	if got := bookIDs(t, s, Filter{Read: "reading", Author: "鈴木一郎"}); len(got) != 0 {
		t.Fatal("combined", got)
	}
	series, n, err := s.SearchSeries(ctx, Filter{Read: "reading"}, Window{})
	if err != nil || n != 1 || series[0].Reading == nil {
		t.Fatal("series", series, err)
	}
	if _, _, err := s.SearchBooks(ctx, Filter{Read: "later"}, Window{}); !errors.Is(err, ErrFilter) {
		t.Fatal(err)
	}
}

// The list filter and the administrator's collection targets must agree on
// what is missing, field by field.
func TestMissingFilterMatchesProposalTargets(t *testing.T) {
	t.Parallel()
	s := tagSetup(t)
	ctx := context.Background()
	a := ID("book", RootLibrary, parody)
	if _, err := s.EditMetadata(ctx, a, MetaEdit{Authors: &[]string{}}); err != nil {
		t.Fatal(err)
	}
	page, err := s.ProposalTargets(ctx, Window{Limit: 100})
	if err != nil || page.More {
		t.Fatal(err)
	}
	want := map[string][]string{}
	for _, v := range page.Items {
		for _, field := range v.Missing {
			want[field] = append(want[field], v.WorkID)
		}
		want["any"] = append(want["any"], v.WorkID)
	}
	if len(want["author"]) == 0 || len(want["author"]) == len(page.Items) || slices.Contains(want["author"], a) {
		t.Fatal("the fixture must mix filled and empty authors", want["author"])
	}
	for _, field := range append(MissingFields(), "any") {
		slices.Sort(want[field])
		if got := bookIDs(t, s, Filter{Missing: []string{field}}); !slices.Equal(got, want[field]) && len(got)+len(want[field]) > 0 {
			t.Errorf("%s: got %v want %v", field, got, want[field])
		}
	}
	both := bookIDs(t, s, Filter{Missing: []string{"author", "circle"}})
	for _, id := range both {
		if !slices.Contains(want["author"], id) || !slices.Contains(want["circle"], id) {
			t.Fatal("not all missing", id)
		}
	}
	if _, _, err := s.SearchBooks(ctx, Filter{Missing: []string{"title"}}, Window{}); !errors.Is(err, ErrFilter) {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO unavailable_roots VALUES('library')`); err != nil {
		t.Fatal(err)
	}
	if got := bookIDs(t, s, Filter{Missing: []string{"any"}}); len(got) != 0 {
		t.Fatal("unavailable mount", got)
	}
}

func TestShelfLifecycle(t *testing.T) {
	t.Parallel()
	s := tagSetup(t)
	ctx := context.Background()
	before := bookIDs(t, s, Filter{})
	reading, err := s.SaveShelf(ctx, "", ShelfInput{Name: ptr(" 読みかけ "), Filter: &ShelfFilter{Read: "reading", Target: "author", Sort: "title", Order: "asc"}})
	if err != nil || reading.Name != "読みかけ" || reading.Filter.Read != "reading" || reading.Filter.Target != "" || reading.Filter.Sort != "" {
		t.Fatalf("%+v %v", reading, err)
	}
	second, err := s.SaveShelf(ctx, "", ShelfInput{Name: ptr("作者"), Filter: &ShelfFilter{Author: []string{"山田花子"}, Sort: "path", Order: "desc"}})
	if err != nil || len(second.Problems) != 0 {
		t.Fatal(second, err)
	}
	for _, bad := range []*ShelfFilter{nil, {}, {Q: "  "}, {Sort: "author"}, {Read: "x"}, {Missing: []string{"x"}}, {Tag: "nope"}, {Q: "a", Sort: "x"}, {Q: "a", Order: "x"}, {Author: []string{""}}} {
		if _, err := s.SaveShelf(ctx, "", ShelfInput{Name: ptr("別"), Filter: bad}); !errors.Is(err, ErrShelf) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	if _, err := s.SaveShelf(ctx, "", ShelfInput{Name: ptr("作者"), Filter: &ShelfFilter{Q: "a"}}); !errors.Is(err, ErrShelfConflict) {
		t.Fatal(err)
	}
	if _, err := change(t, s, reading.ID, ptr("作者"), nil); !errors.Is(err, ErrShelfConflict) {
		t.Fatal(err)
	}
	if _, err := s.SaveShelf(ctx, "nope", ShelfInput{Name: ptr("x")}); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	list, err := s.Shelves(ctx, false)
	if err != nil || len(list) != 2 { // failed creations leave nothing behind
		t.Fatal(list, err)
	}
	renamed, err := change(t, s, reading.ID, ptr("途中"), nil)
	if err != nil || renamed.Filter.Read != "reading" {
		t.Fatal(renamed, err)
	}
	changed, err := change(t, s, reading.ID, nil, &ShelfFilter{Read: "finished"})
	if err != nil || changed.Name != "途中" || changed.Filter.Read != "finished" {
		t.Fatal(changed, err)
	}
	for _, ids := range [][]string{{second.ID}, {second.ID, second.ID}, {second.ID, "nope"}} {
		if err := s.OrderShelves(ctx, []string{reading.ID, second.ID}, ids); !errors.Is(err, ErrShelfConflict) {
			t.Fatal(ids, err)
		}
	}
	if err := s.OrderShelves(ctx, []string{reading.ID, second.ID}, []string{second.ID, reading.ID}); err != nil {
		t.Fatal(err)
	}
	// The old order was already replaced: a second device must reload first.
	if err := s.OrderShelves(ctx, []string{reading.ID, second.ID}, []string{reading.ID, second.ID}); !errors.Is(err, ErrShelfConflict) {
		t.Fatal(err)
	}
	if list, _ = s.Shelves(ctx, true); list[0].ID != second.ID {
		t.Fatal(list)
	}
	if err := s.DeleteShelf(ctx, second.ID, second.Revision); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteShelf(ctx, second.ID, second.Revision); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if !slices.Equal(before, bookIDs(t, s, Filter{})) {
		t.Fatal("deleting a shelf changed the works")
	}
}

// A change made from an old view must not undo what another device saved.
func TestShelfChangesFromAnOldViewAreRefused(t *testing.T) {
	t.Parallel()
	s := tagSetup(t)
	ctx := context.Background()
	old, err := s.SaveShelf(ctx, "", ShelfInput{Name: ptr("途中"), Filter: &ShelfFilter{Read: "reading"}})
	if err != nil || old.Revision == "" {
		t.Fatal(old, err)
	}
	if v := shelf(t, s, old.ID, false); v.Revision != "" {
		t.Fatal("viewers must not get a digest of the conditions", v)
	}
	other, err := s.SaveShelf(ctx, old.ID, ShelfInput{Filter: &ShelfFilter{Read: "reading", Missing: []string{"any"}}, Revision: old.Revision})
	if err != nil || other.Revision == old.Revision {
		t.Fatal(other, err)
	}
	for _, in := range []ShelfInput{
		{Filter: &ShelfFilter{Read: "unread"}, Revision: old.Revision},
		{Filter: &ShelfFilter{Read: "unread"}},
		{Name: ptr("別"), From: "ほか"},
		{Name: ptr("別")},
	} {
		if _, err := s.SaveShelf(ctx, old.ID, in); !errors.Is(err, ErrShelfConflict) {
			t.Fatalf("%+v: %v", in, err)
		}
	}
	if err := s.DeleteShelf(ctx, old.ID, old.Revision); !errors.Is(err, ErrShelfConflict) {
		t.Fatal(err)
	}
	// The name and the conditions are separate: changing one keeps the other valid.
	if _, err := s.SaveShelf(ctx, old.ID, ShelfInput{Name: ptr("別"), From: "途中"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.SaveShelf(ctx, old.ID, ShelfInput{Filter: &ShelfFilter{Read: "unread"}, Revision: other.Revision})
	if err != nil || got.Name != "別" || got.Filter.Read != "unread" || len(got.Filter.Missing) != 0 {
		t.Fatal(got, err)
	}
}

func TestShelfLimits(t *testing.T) {
	t.Parallel()
	s := tagSetup(t)
	ctx := context.Background()
	save := func(name string) error {
		_, err := s.SaveShelf(ctx, "", ShelfInput{Name: &name, Filter: &ShelfFilter{Read: "reading"}})
		return err
	}
	for _, bad := range []string{"", " \u3000", "\u200b", "\u200b \ufeff\u2060", "\u3164", "\u2800", "\u0301", strings.Repeat("あ", 81)} {
		if err := save(bad); !errors.Is(err, ErrShelf) {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	for i := range MaxShelves {
		name := fmt.Sprint(i, strings.Repeat("あ", 80))
		if err := save(string([]rune(name)[:80])); err != nil {
			t.Fatal(i, err)
		}
	}
	if err := save("101個目"); !errors.Is(err, ErrShelf) {
		t.Fatal(err)
	}
	if list, err := s.Shelves(ctx, true); err != nil || len(list) != MaxShelves {
		t.Fatal(len(list), err)
	}
}

// What counts as filled where the rows alone do not tell.
func TestMissingFilterCountsDecisions(t *testing.T) {
	t.Parallel()
	s := tagSetup(t)
	ctx := context.Background()
	book := ID("book", RootLibrary, unsure)
	missing := func(field string) bool {
		return slices.Contains(bookIDs(t, s, Filter{Missing: []string{field}}), book)
	}
	var series string
	if err := s.DB.QueryRow(`SELECT series_id FROM books WHERE id=?`, book).Scan(&series); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`DELETE FROM work_people WHERE work_id IN (?,?)`, book, series); err != nil {
		t.Fatal(err)
	}
	if !missing("author") || !missing("circle") {
		t.Fatal("no people")
	}
	if _, err := s.EditMetadata(ctx, series, MetaEdit{Authors: &[]string{"架空シリーズ作者"}, Circles: &[]string{"架空シリーズの集まり"}}); err != nil {
		t.Fatal(err)
	}
	if missing("author") || missing("circle") {
		t.Fatal("people set by hand on the series count")
	}

	if _, err := s.DB.Exec(`DELETE FROM group_members WHERE book_id=?`, book); err != nil {
		t.Fatal(err)
	}
	if !missing("content") {
		t.Fatal("no content tag")
	}
	add := func(g Group) string {
		id, err := s.SaveGroup(ctx, g)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.EditMember(ctx, id.ID, MemberEdit{Action: "add", BookID: book}); err != nil {
			t.Fatal(err)
		}
		return id.ID
	}
	add(Group{Kind: "tag", Name: "架空の人物", TagKind: "character"})
	add(Group{Kind: "collection", Name: "架空の集まり"})
	if !missing("content") {
		t.Fatal("other kinds of tags and collections are not content tags")
	}
	tag := add(Group{Kind: "tag", Name: "架空の内容", TagKind: "content"})
	if missing("content") {
		t.Fatal("a content tag set by hand counts")
	}
	// An automatic tag waiting for review is still missing.
	if _, err := s.DB.Exec(`UPDATE group_members SET origin='auto' WHERE group_id=?`, tag); err != nil {
		t.Fatal(err)
	}
	if missing("content") {
		t.Fatal("an accepted automatic tag counts")
	}
	if _, err := s.DB.Exec(`INSERT INTO tag_field_review(group_id,book_id,role,reason) VALUES(?,?,'original','unconfirmed')`, tag, book); err != nil {
		t.Fatal(err)
	}
	if !missing("content") {
		t.Fatal("a held tag is still missing")
	}
}

func TestShelfConditionsThatStopMatching(t *testing.T) {
	t.Parallel()
	s := tagSetup(t)
	ctx := context.Background()
	tag := tagByName(t, s, "original", "架空原作")
	hero := manualHero(t, s)
	h, err := s.SaveShelf(ctx, "", ShelfInput{Name: ptr("原作"), Filter: &ShelfFilter{Tag: tag.ID, Circle: []string{"別サークル"}}})
	if err != nil || h.TagName != "架空原作" || len(h.Problems) != 0 {
		t.Fatal(h, err)
	}
	// Renaming keeps the shelf on the same tag; merging moves it.
	if _, err := s.SaveGroup(ctx, Group{ID: tag.ID, Name: "新しい名前"}); err != nil {
		t.Fatal(err)
	}
	if h = shelf(t, s, h.ID, true); h.TagName != "新しい名前" || len(h.Problems) != 0 {
		t.Fatal("rename", h)
	}
	if err := s.MergeTags(ctx, tag.ID, hero.ID); err != nil {
		t.Fatal(err)
	}
	if h = shelf(t, s, h.ID, true); h.Filter.Tag != hero.ID || h.TagName != hero.Name || len(h.Problems) != 0 {
		t.Fatal("merge", h)
	}
	if _, err := s.EditMetadata(ctx, ID("book", RootLibrary, withCIx), MetaEdit{Circles: &[]string{"改名した集まり"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteGroup(ctx, hero.ID); err != nil {
		t.Fatal(err)
	}
	h = shelf(t, s, h.ID, true)
	want := []ShelfProblem{{"tag", hero.Name, "deleted"}, {"circle", "別サークル", "no_match"}}
	if !slices.Equal(h.Problems, want) || h.Filter == nil || h.Filter.Tag != hero.ID {
		t.Fatalf("admin: %+v", h)
	}
	// Viewers learn that it cannot be opened, not which names were involved.
	v := shelf(t, s, h.ID, false)
	if v.Name != "原作" || v.Filter != nil || v.TagName != "" || !slices.Equal(v.Problems, []ShelfProblem{{"tag", "", "unavailable"}, {"circle", "", "unavailable"}}) {
		t.Fatalf("viewer: %+v", v)
	}
	// Renaming does not touch the conditions; saving a gone tag is refused.
	if _, err := change(t, s, h.ID, nil, h.Filter); !errors.Is(err, ErrShelf) {
		t.Fatal(err)
	}
	if fixed, err := change(t, s, h.ID, nil, &ShelfFilter{Circle: []string{"改名した集まり"}}); err != nil || len(fixed.Problems) != 0 {
		t.Fatal(fixed, err)
	}
	// Conditions of a newer build survive a rename and are never run in part.
	const newer = `{"read":"reading","mood":["calm"]}`
	if _, err := s.DB.Exec(`UPDATE shelves SET filter=?`, newer); err != nil {
		t.Fatal(err)
	}
	h, err = change(t, s, h.ID, ptr("新しい版"), nil)
	if err != nil || h.Filter != nil || !slices.Equal(h.Problems, []ShelfProblem{{"filter", "", "unsupported"}}) {
		t.Fatal(h, err)
	}
	var raw string
	if err := s.DB.QueryRow(`SELECT filter FROM shelves`).Scan(&raw); err != nil || raw != newer {
		t.Fatal(raw, err)
	}
}

// Names carried only by works in a hidden mount stay hidden from viewers.
func TestShelfHidesNamesOfHiddenWorks(t *testing.T) {
	t.Parallel()
	s := tagSetup(t)
	ctx := context.Background()
	series, err := s.Facets(ctx, "series", "")
	if err != nil || len(series) == 0 {
		t.Fatal(series, err)
	}
	for i, f := range []ShelfFilter{{Tag: tagByName(t, s, "original", "架空原作").ID}, {Author: []string{"山田花子"}}, {Series: []string{series[0].Name}}} {
		h, err := s.SaveShelf(ctx, "", ShelfInput{Name: ptr(fmt.Sprint("棚", i)), Filter: &f})
		if err != nil || len(h.Problems) != 0 {
			t.Fatal(h, err)
		}
	}
	if _, err := s.DB.Exec(`UPDATE mounts SET enabled=0`); err != nil {
		t.Fatal(err)
	}
	list, err := s.Shelves(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range list {
		if h.Filter != nil || h.TagName != "" || len(h.Problems) != 1 || h.Problems[0].Value != "" {
			t.Fatalf("%+v", h)
		}
	}
	if _, err := s.DB.Exec(`UPDATE mounts SET enabled=1`); err != nil {
		t.Fatal(err)
	}
	if list, err = s.Shelves(ctx, false); err != nil || list[0].Filter == nil || len(list[0].Problems) != 0 {
		t.Fatal("must recover with the mount", list, err)
	}
}

// TestShelfScale measures shelves on a synthetic catalogue without archives:
//
//	MMV_SHELF_SCALE=7500 go test -tags nodynamic -run ShelfScale -v ./internal/library/
func TestShelfScale(t *testing.T) {
	t.Parallel()
	n, _ := strconv.Atoi(os.Getenv("MMV_SHELF_SCALE"))
	if n <= 0 {
		t.Skip("set MMV_SHELF_SCALE to run")
	}
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Store{DB: db}
	for _, q := range []string{
		`CREATE TEMP TABLE n AS WITH RECURSIVE c(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM c WHERE i+1<?1) SELECT i,printf('b%05d',i) AS b FROM c`,
		`INSERT INTO series SELECT printf('s%05d',i),'library',printf('Series %d',i),printf('Series %d',i) FROM n WHERE i<?1*3/4`,
		`INSERT INTO books SELECT b,printf('s%05d',i%(?1*3/4)),'library',printf('Series %d/Vol %d.cbz',i%(?1*3/4),i),printf('Vol %d',i),1,1,20 FROM n`,
		`INSERT INTO work_meta(work_id,kind,auto_title,comicinfo) SELECT b,'book',printf('Work %d',i),
 json_object('series',printf('Set %d',i%900),'publishers',json_array(printf('Press %d',i%60)),'genres',json_array(printf('Genre %d',i%40))) FROM n WHERE ?1`,
		`INSERT INTO work_people SELECT b,'author',0,printf('Author %d',i%1500),'filename',0 FROM n WHERE ?1 AND i%9`,
		`INSERT INTO work_people SELECT b,'circle',0,printf('Circle %d',i%700),'filename',0 FROM n WHERE ?1 AND i%5`,
		`INSERT INTO work_facets SELECT b,'genre',printf('Genre %d',i%40),0 FROM n WHERE ?1 AND i%7`,
		`INSERT INTO work_facets SELECT b,'character',printf('Character %d',i%2000),0 FROM n WHERE ?1 AND i%3`,
		`INSERT INTO work_fanza(work_id,number) SELECT b,printf('d_%06d',i) FROM n WHERE ?1 AND i%2`,
		`INSERT INTO library_groups(id,kind,name) SELECT printf('t%04d',i),'tag',printf('Tag %d',i) FROM n WHERE ?1 AND i<1000`,
		`INSERT INTO group_members(group_id,book_id,origin) SELECT printf('t%04d',(n.i*7+k.i*131)%1000),n.b,'manual' FROM n,(SELECT i FROM n WHERE i<4) k WHERE ?1`,
		`INSERT INTO progress SELECT b,3,i%2,'2026-01-01T00:00:00Z' FROM n WHERE ?1 AND i%4=0`,
	} {
		if _, err := db.Exec(q, n); err != nil {
			t.Fatal(q, err)
		}
	}
	ctx := context.Background()
	for i := range MaxShelves {
		f := ShelfFilter{Author: []string{fmt.Sprintf("Author %d", i+1)}, Circle: []string{fmt.Sprintf("Circle %d", i+1)}, Genre: []string{fmt.Sprintf("Genre %d", i%40)},
			Publisher: []string{fmt.Sprintf("Press %d", i%60)}, Series: []string{fmt.Sprintf("Series %d", i)}, Fanza: []string{fmt.Sprintf("d_%06d", i*2+1)}, Tag: fmt.Sprintf("t%04d", i)}
		if _, err := s.SaveShelf(ctx, "", ShelfInput{Name: ptr(fmt.Sprintf("Shelf %d", i)), Filter: &f}); err != nil {
			t.Fatal(err)
		}
	}
	measure := func(name string, run func() error) {
		var took []time.Duration
		for range 7 {
			start := time.Now()
			if err := run(); err != nil {
				t.Fatal(name, err)
			}
			took = append(took, time.Since(start))
		}
		slices.Sort(took)
		t.Logf("%-28s median %v, slowest %v", name, took[3].Round(100*time.Microsecond), took[6].Round(100*time.Microsecond))
	}
	measure("list 100 shelves", func() error { _, err := s.Shelves(ctx, false); return err })
	filters := []Filter{{}, {Read: "reading"}, {Read: "unread"}, {Group: "t0001"}, {Read: "reading", Group: "t0001"}, {Exact: map[string][]string{"series": {"Series 5"}}}}
	for _, field := range append(MissingFields(), "any") {
		filters = append(filters, Filter{Missing: []string{field}})
	}
	for _, f := range filters {
		var total int
		measure(fmt.Sprintf("%s%v%s%v", f.Read, f.Missing, f.Group, f.Exact), func() error {
			var err error
			_, total, err = s.SearchBooks(ctx, f, Window{Limit: 48})
			return err
		})
		t.Logf("  %d books", total)
	}
}
