package library

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// All names are invented.
const (
	parody  = "同人/[架空サークル (山田花子)] 夜の庭 (架空原作).cbz"
	unsure  = "雑多/星の便り (架空の何か).cbz"
	withCIx = "同人/[別サークル (鈴木一郎)] 朝の庭 (架空原作).cbz"
)

// Exercise manual tag operations independently of metadata extraction.
func addManualOriginal(t *testing.T, s *Store, ids ...string) Group {
	t.Helper()
	g, err := s.SaveGroup(t.Context(), Group{Kind: "tag", TagKind: "original", Name: "架空原作"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if err := s.EditMember(t.Context(), g.ID, MemberEdit{Action: "add", BookID: id}); err != nil {
			t.Fatal(err)
		}
	}
	return g
}
func tagSetup(t *testing.T) *Store {
	s := sourceSetup(t)
	addManualOriginal(t, s, ID("book", RootLibrary, parody), ID("book", RootLibrary, withCIx))
	return s
}
func sourceSetup(t *testing.T) *Store {
	t.Helper()
	s, root := metaSetup(t)
	testcbz.Write(t, filepath.Join(root, filepath.FromSlash(parody)), testcbz.Mixed()[:1])
	testcbz.Write(t, filepath.Join(root, filepath.FromSlash(unsure)), testcbz.Mixed()[:1])
	comicInfoCBZ(t, filepath.Join(root, filepath.FromSlash(withCIx)), `<ComicInfo><Characters>架空の主人公, 架空の相棒</Characters></ComicInfo>`)
	scan(t, s)
	refresh(t, s)
	return s
}

type kindTag struct{ kind, name string }

func kindsOf(t *testing.T, s *Store, id string) map[kindTag]bool {
	t.Helper()
	ctx := context.Background()
	members, err := s.Memberships(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	groups, err := s.Groups(ctx, "", true)
	if err != nil {
		t.Fatal(err)
	}
	out := map[kindTag]bool{}
	for _, m := range members {
		for _, g := range groups {
			if g.ID == m.GroupID {
				out[kindTag{g.TagKind, g.Name}] = m.Auto
			}
		}
	}
	return out
}

func tagByName(t *testing.T, s *Store, kind, name string) Group {
	t.Helper()
	groups, err := s.Groups(context.Background(), kind, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range groups {
		if g.Name == name {
			return g
		}
	}
	return Group{}
}

func TestTagKindsFromNamesAndComicInfo(t *testing.T) {
	s := sourceSetup(t)
	ctx := context.Background()
	tags := kindsOf(t, s, ID("book", RootLibrary, parody))
	if len(tags) != 0 || !slices.Equal(bookByPath(t, s, parody).Meta.Originals, []string{"架空原作"}) {
		t.Fatalf("original from a doujin name: %v", tags)
	}
	both := kindsOf(t, s, ID("book", RootLibrary, withCIx))
	if len(both) != 0 || !slices.Equal(bookByPath(t, s, withCIx).Meta.Originals, []string{"架空原作"}) {
		t.Fatalf("unexpected automatic tags: %v", both)
	}
	if got := bookByPath(t, s, withCIx).Meta.Characters; !slices.Equal(got, []string{"架空の主人公", "架空の相棒"}) {
		t.Fatalf("character metadata: %v", got)
	}
	// Unsure brackets are only suggested.
	if tags := kindsOf(t, s, ID("book", RootLibrary, unsure)); len(tags) != 0 {
		t.Fatalf("unsure bracket attached: %v", tags)
	}
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM suggestions WHERE target=? AND kind='add_tag' AND state='open'
 AND json_extract(value,'$.tagKind')='original' AND json_extract(value,'$.name')='架空の何か'`, ID("book", RootLibrary, unsure)).Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	// Recomputing does not duplicate suggestions.
	if _, err := s.DB.Exec(`UPDATE work_meta SET version=''`); err != nil {
		t.Fatal(err)
	}
	refresh(t, s)
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM suggestions`).Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

func TestSameNameInTwoKinds(t *testing.T) {
	s := tagSetup(t)
	ctx := context.Background()
	content, err := s.SaveGroup(ctx, Group{Kind: "tag", Name: "架空原作"})
	if err != nil || content.TagKind != "content" {
		t.Fatal(content, err)
	}
	if _, err := s.SaveGroup(ctx, Group{Kind: "tag", TagKind: "original", Name: "架空原作"}); !errors.Is(err, ErrGroup) {
		t.Fatal("duplicate within a kind", err)
	}
	if _, err := s.SaveGroup(ctx, Group{Kind: "tag", TagKind: "nope", Name: "x"}); !errors.Is(err, ErrTagKind) {
		t.Fatal(err)
	}
	if g := tagByName(t, s, "original", "架空原作"); g.ID == "" || g.ID == content.ID {
		t.Fatal(g)
	}
}

func TestAliasesRenameMergeAndDelete(t *testing.T) {
	s := tagSetup(t)
	ctx := context.Background()
	orig := tagByName(t, s, "original", "架空原作")
	// A spelling variant created by hand, then merged into the original.
	variant, err := s.SaveGroup(ctx, Group{Kind: "tag", TagKind: "original", Name: "かくうげんさく"})
	if err != nil {
		t.Fatal(err)
	}
	unsureID := ID("book", RootLibrary, unsure)
	if err := s.EditMember(ctx, variant.ID, MemberEdit{Action: "add", BookID: unsureID}); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeTags(ctx, variant.ID, orig.ID); err != nil {
		t.Fatal(err)
	}
	orig = tagByName(t, s, "original", "架空原作")
	if !slices.Contains(orig.Aliases, "かくうげんさく") || orig.Count != 3 {
		t.Fatalf("merge: %+v", orig)
	}
	if tags := kindsOf(t, s, unsureID); tags[kindTag{"original", "架空原作"}] {
		t.Fatalf("manual membership must stay manual: %v", tags)
	}
	// Search finds works through an alias, limited to the kind.
	if books, _ := s.searchBooksAll(ctx, Filter{Q: "かくう", Target: "original"}); len(books) != 3 {
		t.Fatalf("alias search: %d", len(books))
	}
	if books, _ := s.searchBooksAll(ctx, Filter{Q: "かくう", Target: "character"}); len(books) != 0 {
		t.Fatalf("kind target: %d", len(books))
	}
	if books, _ := s.searchBooksAll(ctx, Filter{Group: orig.ID, Admin: true}); len(books) != 3 {
		t.Fatalf("tag filter: %d", len(books))
	}
	if series, _ := s.searchSeriesAll(ctx, Filter{Group: orig.ID, Admin: true}); len(series) != 2 {
		t.Fatalf("series tag filter: %d", len(series))
	}

	// Renaming keeps the old name as an alias; collection keeps landing on it.
	if _, err := s.SaveGroup(ctx, Group{ID: orig.ID, Name: "架空原作 正式名"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE work_meta SET version=''`); err != nil {
		t.Fatal(err)
	}
	refresh(t, s)
	if g := tagByName(t, s, "original", "架空原作"); g.ID != "" {
		t.Fatal("old name recreated")
	}
	if g := tagByName(t, s, "original", "架空原作 正式名"); g.Count != 3 || !slices.Contains(g.Aliases, "架空原作") {
		t.Fatalf("renamed: %+v", g)
	}
	// Aliases cannot take another tag's name.
	renamed := tagByName(t, s, "original", "架空原作 正式名")
	if err := s.SetAliases(ctx, orig.ID, append(renamed.Aliases, "架空の主人公")); err != nil {
		t.Fatal("other kinds may share names", err)
	}
	other, _ := s.SaveGroup(ctx, Group{Kind: "tag", TagKind: "original", Name: "別の原作"})
	if err := s.SetAliases(ctx, other.ID, []string{"架空原作"}); !errors.Is(err, ErrGroup) {
		t.Fatal("alias collision", err)
	}

	// Deleting remembers the names; creating by hand lifts that.
	if err := s.DeleteGroup(ctx, orig.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE work_meta SET version=''`); err != nil {
		t.Fatal(err)
	}
	refresh(t, s)
	for _, name := range []string{"架空原作", "架空原作 正式名", "かくうげんさく"} {
		if g := tagByName(t, s, "original", name); g.ID != "" {
			t.Fatalf("%s recreated", name)
		}
	}
	if _, err := s.SaveGroup(ctx, Group{Kind: "tag", TagKind: "original", Name: "架空原作"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE work_meta SET version=''`); err != nil {
		t.Fatal(err)
	}
	refresh(t, s)
	if g := tagByName(t, s, "original", "架空原作"); g.Count != 0 {
		t.Fatalf("recreated by hand: %+v", g)
	}
}

func manualHero(t *testing.T, s *Store) Group {
	t.Helper()
	ctx := context.Background()
	g, err := s.SaveGroup(ctx, Group{Kind: "tag", TagKind: "character", Name: "架空の主人公"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditMember(ctx, g.ID, MemberEdit{Action: "add", BookID: ID("book", RootLibrary, withCIx)}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetOriginals(ctx, g.ID, []string{tagByName(t, s, "original", "架空原作").ID}); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestCharacterOriginals(t *testing.T) {
	s := tagSetup(t)
	ctx := context.Background()
	hero := manualHero(t, s)
	other, _ := s.SaveGroup(ctx, Group{Kind: "tag", TagKind: "original", Name: "別の原作"})
	content := tagByName(t, s, "content", "DL版")
	if err := s.SetOriginals(ctx, hero.ID, []string{other.ID}); err != nil {
		t.Fatal(err)
	}
	if g := tagByName(t, s, "character", "架空の主人公"); !slices.Equal(g.Originals, []string{other.ID}) {
		t.Fatal(g)
	}
	if err := s.SetOriginals(ctx, hero.ID, []string{content.ID}); !errors.Is(err, ErrGroup) {
		t.Fatal("content tag as original", err)
	}
	if err := s.SetOriginals(ctx, content.ID, nil); !errors.Is(err, ErrNotFound) {
		t.Fatal("content tag as character", err)
	}
}

func TestNaturalOrder(t *testing.T) {
	s, root := metaSetup(t)
	ctx := context.Background()
	for _, name := range []string{"巻10", "巻2", "巻1"} {
		testcbz.Write(t, filepath.Join(root, "自然順", name+".cbz"), testcbz.Mixed()[:1])
	}
	scan(t, s)
	refresh(t, s)
	books, err := s.searchBooksAll(ctx, Filter{Q: "自然順"})
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, b := range books {
		titles = append(titles, b.Meta.Title)
	}
	if !slices.Equal(titles, []string{"巻1", "巻2", "巻10"}) {
		t.Fatal(titles)
	}
}

// A database from before tag kinds keeps its tags as content, including
// memberships, automatic marks and suppressions keyed by name.
func TestTagKindMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE library_groups (id TEXT PRIMARY KEY, kind TEXT NOT NULL CHECK(kind IN ('tag','collection')), name TEXT NOT NULL,
 origin TEXT NOT NULL DEFAULT 'manual', UNIQUE(kind,name));
CREATE TABLE group_members (group_id TEXT NOT NULL REFERENCES library_groups(id) ON DELETE CASCADE, book_id TEXT NOT NULL,
 segment_id TEXT NOT NULL DEFAULT '', position INTEGER NOT NULL DEFAULT 0, origin TEXT NOT NULL DEFAULT 'manual', PRIMARY KEY(group_id,book_id,segment_id));
CREATE TABLE auto_tag_suppressions (work_id TEXT NOT NULL, name TEXT NOT NULL COLLATE NOCASE, PRIMARY KEY(work_id, name));
INSERT INTO library_groups VALUES ('t','tag','既存','auto'),('c','collection','棚','manual');
INSERT INTO group_members VALUES ('t','b','',1,'auto'),('c','b','',1,'manual');
INSERT INTO auto_tag_suppressions VALUES ('w','既存');`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var kind, origin string
		var members, suppressed int
		if err := db.QueryRow(`SELECT tag_kind, (SELECT origin FROM group_members WHERE group_id='t'), (SELECT COUNT(*) FROM group_members),
 (SELECT COUNT(*) FROM auto_tag_suppressions WHERE name='既存') FROM library_groups WHERE id='t'`).Scan(&kind, &origin, &members, &suppressed); err != nil {
			db.Close()
			t.Fatal(err)
		}
		if kind != metadata.KindContent || origin != "auto" || members != 2 || suppressed != 1 {
			db.Close()
			t.Fatal(kind, origin, members, suppressed)
		}
		var fk bool
		if err := db.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || !fk {
			t.Fatal("foreign keys left off", err)
		}
		db.Close()
	}
}

// Review of the tag kinds change. All names are invented.

func recompute(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.DB.Exec(`UPDATE work_meta SET version=''`); err != nil {
		t.Fatal(err)
	}
	refresh(t, s)
}

// Merging into a tag of another kind keeps its works there after
// recalculation, keeps every alias and drops links that no longer fit.
func TestCrossKindMergeStays(t *testing.T) {
	s := tagSetup(t)
	ctx := context.Background()
	orig := tagByName(t, s, "original", "架空原作")
	hero := manualHero(t, s)
	if err := s.SetAliases(ctx, orig.ID, []string{"共通の別名"}); err != nil {
		t.Fatal(err)
	}
	content, _ := s.SaveGroup(ctx, Group{Kind: "tag", TagKind: "content", Name: "まとめ先"})
	if err := s.SetAliases(ctx, content.ID, []string{"まとめ先の別名"}); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeTags(ctx, orig.ID, content.ID); err != nil {
		t.Fatal(err)
	}
	recompute(t, s)
	if g := tagByName(t, s, "original", "架空原作"); g.ID != "" {
		t.Fatalf("merged tag recreated: %+v", g)
	}
	if g := tagByName(t, s, "content", "まとめ先"); g.Count != 2 || !slices.Contains(g.Aliases, "まとめ先の別名") {
		t.Fatalf("merge target: %+v", g)
	}
	if g := tagByName(t, s, "character", "架空の主人公"); len(g.Originals) != 0 {
		t.Fatalf("link to a content tag kept: %+v %v", g, hero)
	}
	// The merged tag's alias still finds the target.
	if id, _ := findTag(ctx, s.DB, "original", "共通の別名"); id != content.ID {
		t.Fatalf("alias lost: %q", id)
	}
}

// Originals set by hand, even none, are not linked again by collection.
func TestCharacterOriginalsSetByHandStay(t *testing.T) {
	s := tagSetup(t)
	ctx := context.Background()
	hero := manualHero(t, s)
	other, _ := s.SaveGroup(ctx, Group{Kind: "tag", TagKind: "original", Name: "別の原作"})
	if err := s.SetOriginals(ctx, hero.ID, []string{other.ID}); err != nil {
		t.Fatal(err)
	}
	recompute(t, s)
	if g := tagByName(t, s, "character", "架空の主人公"); !slices.Equal(g.Originals, []string{other.ID}) {
		t.Fatalf("manual originals changed: %v", g.Originals)
	}
	if err := s.SetOriginals(ctx, hero.ID, nil); err != nil {
		t.Fatal(err)
	}
	recompute(t, s)
	if g := tagByName(t, s, "character", "架空の主人公"); len(g.Originals) != 0 {
		t.Fatalf("emptied originals came back: %v", g.Originals)
	}
}

// Viewers only see links to originals they can see, in every list.
func TestViewersSeeOnlyVisibleOriginals(t *testing.T) {
	s := tagSetup(t)
	ctx := context.Background()
	hero := manualHero(t, s)
	orig := tagByName(t, s, "original", "架空原作")
	hidden, _ := s.SaveGroup(ctx, Group{Kind: "tag", TagKind: "original", Name: "非公開の原作"})
	if err := s.SetOriginals(ctx, hero.ID, []string{orig.ID, hidden.ID}); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"", "character"} {
		groups, err := s.Groups(ctx, kind, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range groups {
			if g.ID == hidden.ID || slices.Contains(g.Originals, hidden.ID) {
				t.Fatalf("%q: hidden original shown: %+v", kind, g)
			}
			if g.ID == hero.ID && !slices.Equal(g.Originals, []string{orig.ID}) {
				t.Fatalf("%q: visible original missing: %+v", kind, g)
			}
		}
	}
	// Hidden and unknown groups answer the same.
	for _, id := range []string{hidden.ID, "unknown"} {
		if _, err := s.GroupPlayback(ctx, id, false); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s: %v", id, err)
		}
	}
	if _, err := s.GroupPlayback(ctx, hidden.ID, true); err != nil {
		t.Fatal(err)
	}
}

// A kind change whose alias is another tag's name or alias in the new kind
// is refused, so the screen and collection never pick different tags.
func TestKindChangeRefusesAliasCollision(t *testing.T) {
	s := tagSetup(t)
	ctx := context.Background()
	first, _ := s.SaveGroup(ctx, Group{Kind: "tag", TagKind: "original", Name: "A-first"})
	if err := s.SetAliases(ctx, first.ID, []string{"Z-last"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveGroup(ctx, Group{Kind: "tag", TagKind: "content", Name: "Z-last"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveGroup(ctx, Group{ID: first.ID, Name: "A-first", TagKind: "content"}); !errors.Is(err, ErrGroup) {
		t.Fatal("collision accepted", err)
	}
	other, _ := s.SaveGroup(ctx, Group{Kind: "tag", TagKind: "content", Name: "別のタグ"})
	if err := s.SetAliases(ctx, other.ID, []string{"Y-alias"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAliases(ctx, first.ID, []string{"Y-alias"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveGroup(ctx, Group{ID: first.ID, Name: "A-first", TagKind: "content"}); !errors.Is(err, ErrGroup) {
		t.Fatal("alias collision accepted", err)
	}
	// Without a collision the change goes through and the names resolve to it.
	if err := s.SetAliases(ctx, first.ID, []string{"固有の別名"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveGroup(ctx, Group{ID: first.ID, Name: "A-first", TagKind: "content"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"A-first", "固有の別名"} {
		if id, _ := findTag(ctx, s.DB, "content", name); id != first.ID {
			t.Fatalf("%s: %q", name, id)
		}
	}
	if id, _ := findTag(ctx, s.DB, "content", "Z-last"); id == first.ID {
		t.Fatal("collision resolved to the changed tag")
	}
}
