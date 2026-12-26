package library

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// Regression tests for the independent review of the metadata change. All
// names are invented.

func touch(t *testing.T, path string, d time.Duration) {
	t.Helper()
	at := time.Now().Add(d)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func refresh(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.RefreshMetadata(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// Dropping a published folder level hides its values before the refresh.
func TestLayoutChangeHidesOldValuesAtOnce(t *testing.T) {
	t.Parallel()
	s, _ := metaSetup(t)
	ctx := context.Background()
	if p, _ := s.People(ctx, "author", "山田花子"); len(p) != 1 || p[0].Books != 3 {
		t.Fatalf("published level: %+v", p)
	}
	s.Layouts, _ = metadata.ParseLayouts("")
	if err := s.PrepareMetadata(ctx); err != nil {
		t.Fatal(err)
	}
	// Before any refresh every automatic value is withheld; manual ones would stay.
	if p, _ := s.People(ctx, "author", "山田花子"); len(p) != 0 {
		t.Fatalf("old layout still visible: %+v", p)
	}
	if m := bookByPath(t, s, "商業/山田花子/星の庭/第1巻.cbz").Meta; len(m.Authors) != 0 || m.Title != "第1巻" {
		t.Fatalf("book: %+v", m)
	}
	refresh(t, s)
	if p, _ := s.People(ctx, "author", "山田花子"); len(p) != 1 || p[0].Books != 1 {
		t.Fatalf("after refresh: %+v", p)
	}
}

func groupID(t *testing.T, s *Store, name string) string {
	t.Helper()
	groups, err := s.Groups(context.Background(), "", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range groups {
		if g.Name == name {
			return g.ID
		}
	}
	return ""
}

// Renaming or deleting an automatic tag survives a rescan of a changed file.
func TestRenamedAndDeletedTagsStay(t *testing.T) {
	t.Parallel()
	s, root := metaSetup(t)
	ctx := context.Background()
	id := ID("book", RootLibrary, doujin)
	if _, err := s.SaveGroup(ctx, Group{ID: groupID(t, s, "DL版"), Name: "ダウンロード版"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteGroup(ctx, groupID(t, s, "架空イベント5")); err != nil {
		t.Fatal(err)
	}
	touch(t, filepath.Join(root, filepath.FromSlash(doujin)), time.Hour)
	if res := scan(t, s); res.Updated != 1 {
		t.Fatal(res)
	}
	refresh(t, s)
	tags := tagsOf(t, s, id)
	// The old name is now an alias, so collection keeps landing on the renamed tag.
	if _, ok := tags["ダウンロード版"]; !ok {
		t.Fatalf("renamed tag lost: %v", tags)
	}
	if _, ok := tags["DL版"]; ok {
		t.Fatalf("old name came back: %v", tags)
	}
	if _, ok := tags["架空イベント5"]; ok || groupID(t, s, "架空イベント5") != "" {
		t.Fatalf("deleted tag came back: %v", tags)
	}
}

// Corrections belong to a path, like reading progress: a renamed file, or a
// different file with the same size and time, does not take them over, and a
// file renamed back finds its own again.
func TestRenamedFileDoesNotTakeOverCorrections(t *testing.T) {
	t.Parallel()
	s, root := metaSetup(t)
	ctx := context.Background()
	old := ID("book", RootLibrary, doujin)
	title := "直した題"
	if _, err := s.EditMetadata(ctx, old, MetaEdit{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if err := s.EditMember(ctx, groupID(t, s, "DL版"), MemberEdit{Action: "remove", BookID: old}); err != nil {
		t.Fatal(err)
	}
	renamed := "同人/(架空イベント5) [架空サークル (山田花子、鈴木一郎)] 夜の庭 改 [DL版].cbz"
	from, to := filepath.Join(root, filepath.FromSlash(doujin)), filepath.Join(root, filepath.FromSlash(renamed))
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	if res := scan(t, s); res.Added != 1 || res.Removed != 1 {
		t.Fatal(res)
	}
	refresh(t, s)
	m := bookByPath(t, s, renamed).Meta
	if m.TitleSource == metadata.Manual {
		t.Fatalf("correction moved to another path: %+v", m)
	}
	if tags := tagsOf(t, s, ID("book", RootLibrary, renamed)); !slices.Contains(keys(tags), "DL版") {
		t.Fatalf("removal moved to another path: %v", tags)
	}
	// Renamed back: the path's own corrections return.
	if err := os.Rename(to, from); err != nil {
		t.Fatal(err)
	}
	scan(t, s)
	refresh(t, s)
	if m := bookByPath(t, s, doujin).Meta; m.Title != title {
		t.Fatalf("own correction lost: %+v", m)
	}
}

func keys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// Authors set by hand on a series lead to its books.
func TestSeriesCorrectionsReachBooks(t *testing.T) {
	t.Parallel()
	s, _ := metaSetup(t)
	ctx := context.Background()
	series := ID("series", RootLibrary, "商業/山田花子/星の庭")
	authors := []string{"手直しだけの作者"}
	if _, err := s.EditMetadata(ctx, series, MetaEdit{Authors: &authors}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []Filter{{Author: authors[0]}, {Q: "手直しだけ"}, {Q: "手直しだけ", Target: "author"}} {
		if books, err := s.searchBooksAll(ctx, f); err != nil || len(books) != 2 {
			t.Fatalf("%+v: %d %v", f, len(books), err)
		}
	}
	if p, _ := s.People(ctx, "author", authors[0]); len(p) != 1 || p[0].Books != 2 {
		t.Fatalf("people: %+v", p)
	}
	// Automatic series people come from the books and do not spread to siblings.
	if books, _ := s.searchBooksAll(ctx, Filter{Author: "佐藤次郎"}); len(books) != 1 {
		t.Fatalf("sibling matched: %d", len(books))
	}
}

// Every key follows the direction and ties end with the ID.
func TestSortDirectionAndTies(t *testing.T) {
	t.Parallel()
	s, root := metaSetup(t)
	ctx := context.Background()
	testcbz.Write(t, filepath.Join(root, "a", "同名.cbz"), testcbz.Mixed()[:1])
	testcbz.Write(t, filepath.Join(root, "b", "同名.cbz"), testcbz.Mixed()[:1])
	scan(t, s)
	refresh(t, s)
	asc, _ := s.searchBooksAll(ctx, Filter{Sort: "path"})
	desc, _ := s.searchBooksAll(ctx, Filter{Sort: "path", Desc: true})
	if len(asc) != len(desc) {
		t.Fatal(len(asc), len(desc))
	}
	for i := range asc {
		if asc[i].ID != desc[len(desc)-1-i].ID {
			t.Fatalf("descending is not the reverse at %d", i)
		}
	}
	same, _ := s.searchBooksAll(ctx, Filter{Q: "同名"})
	again, _ := s.searchBooksAll(ctx, Filter{Q: "同名"})
	if len(same) != 2 || same[0].ID != again[0].ID || same[0].SeriesTitle != "a" {
		t.Fatalf("ties: %+v", same)
	}
}

// Opening a database whose earlier migration stopped half way completes it.
func TestInterruptedMetaMigration(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE library_groups (id TEXT PRIMARY KEY, kind TEXT NOT NULL, name TEXT NOT NULL, UNIQUE(kind,name));
CREATE TABLE group_members (group_id TEXT NOT NULL, book_id TEXT NOT NULL, segment_id TEXT NOT NULL DEFAULT '', position INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(group_id,book_id,segment_id));`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if has, err := hasColumn(db, "group_members", "origin"); err != nil || !has {
			t.Fatal(has, err)
		}
		db.Close()
	}
}

// Edits during a refresh and a scan are neither lost nor block each other.
func TestConcurrentEditsAndRefresh(t *testing.T) {
	t.Parallel()
	s, _ := metaSetup(t)
	ctx := context.Background()
	id := ID("book", RootLibrary, doujin)
	s.Layouts, _ = metadata.ParseLayouts("")
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	wg.Add(3)
	go func() { defer wg.Done(); _, err := s.RefreshMetadata(ctx); errs <- err }()
	go func() { defer wg.Done(); _, err := Scan(ctx, s.DB, s.Root, quiet); errs <- err }()
	go func() {
		defer wg.Done()
		title := "同時に直した題"
		_, err := s.EditMetadata(ctx, id, MetaEdit{Title: &title})
		errs <- err
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	refresh(t, s)
	if m := bookByPath(t, s, doujin).Meta; m.Title != "同時に直した題" {
		t.Fatalf("edit lost: %+v", m)
	}
}

// Review comments on PR #18 (second round).

// A read error leaves the book pending; a missing file does not.
func TestComicInfoReadErrorsStayPending(t *testing.T) {
	t.Parallel()
	s, root := metaSetup(t)
	ctx := context.Background()
	if _, err := s.DB.Exec(`UPDATE work_meta SET comic_stamp='' WHERE kind='book'`); err != nil {
		t.Fatal(err)
	}
	// A truncated archive whose size and time still match the catalogue.
	path := filepath.Join(root, "同人", "info.cbz")
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	broken := make([]byte, len(data)) // zeros: no zip directory
	if err := os.WriteFile(path, broken, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	r := s.NewComicInfoReader()
	defer r.Close()
	done, failed, _, err := r.Next(ctx, 10)
	if err != nil || done != 3 || failed != 1 {
		t.Fatal(done, failed, err)
	}
	if pending, _, _ := s.PendingComicInfo(ctx); pending != 1 {
		t.Fatal("unreadable book must stay pending", pending)
	}
}

// Emptying every book's authors by hand does not bring back folder names.
func TestSeriesWithoutPeopleHasNoFolderFallback(t *testing.T) {
	t.Parallel()
	s, _ := metaSetup(t)
	ctx := context.Background()
	empty := []string{}
	for _, rel := range []string{"商業/山田花子/星の庭/第1巻.cbz", "商業/山田花子/星の庭/第2巻.cbz"} {
		if _, err := s.EditMetadata(ctx, ID("book", RootLibrary, rel), MetaEdit{Authors: &empty}); err != nil {
			t.Fatal(err)
		}
	}
	m, err := s.WorkMetadata(ctx, ID("series", RootLibrary, "商業/山田花子/星の庭"))
	if err != nil || len(m.Authors) != 0 {
		t.Fatalf("%+v %v", m, err)
	}
}

// Tags of a book stay readable while its mount's last scan failed.
func TestMembershipsOfUnavailableRoot(t *testing.T) {
	t.Parallel()
	s, _ := metaSetup(t)
	ctx := context.Background()
	if err := s.setLinkAvailability(ctx, RootLibrary, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Memberships(ctx, ID("book", RootLibrary, doujin)); err != nil {
		t.Fatal(err)
	}
}

// Book results match the series title shown on Home.
func TestBooksMatchSeriesTitle(t *testing.T) {
	t.Parallel()
	s, _ := metaSetup(t)
	books, err := s.searchBooksAll(context.Background(), Filter{Q: "星の庭"})
	if err != nil || len(books) != 2 {
		t.Fatalf("%d %v", len(books), err)
	}
}

// Tags list their books by public names; the scan order (private parent
// folders) does not show. All names are invented.
func TestTagOrderIgnoresParentFolders(t *testing.T) {
	t.Parallel()
	for _, parents := range [][2]string{{"AAA", "ZZZ"}, {"ZZZ", "AAA"}} {
		s, root := metaSetup(t)
		testcbz.Write(t, filepath.Join(root, parents[0], "Zulu", "Zulu [Common].cbz"), testcbz.Mixed()[:1])
		testcbz.Write(t, filepath.Join(root, parents[1], "Alpha", "Alpha [Common].cbz"), testcbz.Mixed()[:1])
		scan(t, s)
		refresh(t, s)
		books, _, err := s.GroupBooks(context.Background(), groupID(t, s, "Common"), Filter{Admin: true}, Window{})
		if err != nil || len(books) != 2 || books[0].Title != "Alpha [Common]" {
			t.Fatalf("%v: %+v %v", parents, books, err)
		}
	}
}

// Up and down always work on the whole collection: a request made from a
// narrowed list swaps with the neighbour in the full order, never with a
// book chosen by a filter the server does not know about.
func TestCollectionMovesUseTheWholeOrder(t *testing.T) {
	t.Parallel()
	s, _ := metaSetup(t)
	ctx := context.Background()
	col, err := s.SaveGroup(ctx, Group{Kind: "collection", Name: "棚"})
	if err != nil {
		t.Fatal(err)
	}
	a1, b, a2 := ID("book", RootLibrary, "商業/山田花子/星の庭/第1巻.cbz"), ID("book", RootLibrary, "同人/info.cbz"), ID("book", RootLibrary, "商業/山田花子/星の庭/第2巻.cbz")
	for _, id := range []string{a1, b, a2} {
		if err := s.EditMember(ctx, col.ID, MemberEdit{Action: "add", BookID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.EditMember(ctx, col.ID, MemberEdit{Action: "up", BookID: a2}); err != nil {
		t.Fatal(err)
	}
	books, _, err := s.GroupBooks(ctx, col.ID, Filter{Admin: true}, Window{})
	if err != nil || len(books) != 3 || books[0].ID != a1 || books[1].ID != a2 || books[2].ID != b {
		t.Fatalf("%+v %v", books, err)
	}
	// Narrowed to one author, the list still follows the collection order.
	books, _, _ = s.GroupBooks(ctx, col.ID, Filter{Admin: true, Author: "山田花子"}, Window{})
	if len(books) != 2 || books[0].ID != a1 || books[1].ID != a2 {
		t.Fatalf("narrowed: %+v", books)
	}
}
