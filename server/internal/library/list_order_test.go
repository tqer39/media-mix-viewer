package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/archive"
	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/testdb"
)

// orderTitles contradict each other when full width digits are not numbers,
// and some are the same in half and full width.
var orderTitles = []string{"9%", "１０％", "２０％", "５０％", "100%", "第１巻", "第2巻", "第２巻", "第9巻", "第１０巻", "20240101000000000001", "20240101000000000002", "A", "a"}

// orderStore holds each title in three series, and once more in the last,
// registered in a random order. Two of the series have the same public name.
func orderStore(t *testing.T, seed int64) *Store {
	t.Helper()
	db := empty.New(t, filepath.Join(t.TempDir(), "test.db"))
	type row struct{ id, series, rel, title string }
	var books []row
	for i, title := range orderTitles {
		for k, series := range []string{"s１0", "s2", "s02", "s2"} {
			books = append(books, row{fmt.Sprintf("%02x%d", 200-i, k), fmt.Sprintf("s%d", min(k, 2)), fmt.Sprintf("%d/%s/%s.%d", k, series, title, k), title})
			if k == 3 {
				books[len(books)-1].series = "s1"
			}
		}
	}
	rand.New(rand.NewSource(seed)).Shuffle(len(books), func(i, j int) { books[i], books[j] = books[j], books[i] }) //nolint:gosec // G404: test data
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(q, err)
		}
	}
	for i, title := range orderTitles {
		exec(`INSERT INTO series(id,root,rel_path,title) VALUES(?,'library',?,?)`, fmt.Sprintf("x%02d", 50-i), "p/"+title, "p/"+title)
	}
	exec(`INSERT INTO series(id,root,rel_path,title) VALUES('s0','library','a/s１0','a/s１0'),('s1','library','a/s2','a/s2'),('s2','library','b/s2','b/s2')`)
	for i, b := range books {
		exec(`INSERT INTO books(id,series_id,root,rel_path,title,size,mtime_ns,page_count) VALUES(?,?,'library',?,?,1,1,1)`, b.id, b.series, b.rel, b.title)
		exec(`INSERT INTO work_people(work_id,role,position,name,source,manual) VALUES(?,'author',0,?,'filename',0)`, b.id, orderTitles[i%len(orderTitles)])
	}
	for i := range orderTitles { // the other series need a volume to be listed
		exec(`INSERT INTO books(id,series_id,root,rel_path,title,size,mtime_ns,page_count) VALUES(?,?,'library',?,'v',1,1,1)`, fmt.Sprintf("y%02d", i), fmt.Sprintf("x%02d", 50-i), fmt.Sprintf("y/%d", i))
	}
	exec(`INSERT INTO library_groups(id,kind,name) VALUES('g','tag','g')`)
	exec(`INSERT INTO group_members(group_id,book_id) SELECT 'g',id FROM books`)
	return &Store{DB: db}
}

// pagesJoin reads both lists whole, and page by page.
func pagesJoin(t *testing.T, s *Store, f Filter) {
	t.Helper()
	ctx := context.Background()
	lists := map[string]func(Window) ([]string, int, error){
		"books": func(w Window) (ids []string, total int, err error) {
			list, total, err := s.SearchBooks(ctx, f, w)
			for _, b := range list {
				ids = append(ids, b.ID)
			}
			return ids, total, err
		},
		"series": func(w Window) (ids []string, total int, err error) {
			list, total, err := s.SearchSeries(ctx, f, w)
			for _, x := range list {
				ids = append(ids, x.ID)
			}
			return ids, total, err
		},
	}
	for kind, list := range lists {
		whole, total, err := list(Window{})
		if err != nil || len(whole) != total {
			t.Fatal(kind, f, len(whole), total, err)
		}
		for _, size := range []int{1, 7} {
			var joined []string
			for at := 0; at < total; at += size {
				page, _, err := list(Window{Limit: size, Offset: at})
				if err != nil {
					t.Fatal(err)
				}
				joined = append(joined, page...)
			}
			if !slices.Equal(joined, whole) {
				t.Errorf("%s %+v by %d:\n got %v\nwant %v", kind, f, size, joined, whole)
			}
		}
	}
}

func TestListPagesJoinToTheWholeList(t *testing.T) {
	t.Parallel()
	s := orderStore(t, 1)
	ctx := context.Background()
	// Each part asks about a hundred times, so all have a copy and go side by side.
	filled := testdb.Template{Reuse: true, Open: func(path string) (*sql.DB, error) {
		if _, err := s.DB.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
			return nil, err
		}
		return Open(path)
	}}
	for _, f := range []Filter{{}, {Sort: "author"}, {Sort: "circle"}, {Sort: "path"}, {Q: "巻"}, {Group: "g"}} {
		for _, desc := range []bool{false, true} {
			f := f // the parts run after the loop
			f.Desc = desc
			db := filled.New(t, filepath.Join(t.TempDir(), "test.db"))
			t.Run(fmt.Sprintf("%s%s%s desc=%v", f.Sort, f.Q, f.Group, desc), func(t *testing.T) {
				t.Parallel()
				pagesJoin(t, &Store{DB: db}, f)
			})
		}
	}
	// Equal titles in series of the same name end with the ID.
	for _, desc := range []bool{false, true} {
		books, _, err := s.SearchBooks(ctx, Filter{Desc: desc}, Window{})
		if err != nil {
			t.Fatal(err)
		}
		if desc {
			slices.Reverse(books)
		}
		ties := 0
		for i := 1; i < len(books); i++ {
			a, b := books[i-1], books[i]
			c := archive.NaturalCompare(a.Title, b.Title)
			if c == 0 && a.SeriesTitle == b.SeriesTitle {
				ties++
				c = strings.Compare(a.ID, b.ID)
			}
			if c > 0 {
				t.Errorf("desc=%v: %+v before %+v", desc, a, b)
			}
		}
		if ties == 0 {
			t.Error("no equal titles to order")
		}
	}
}

// A volume without pages has no cover and cannot be opened.
func TestCoverHasPages(t *testing.T) {
	t.Parallel()
	s := orderStore(t, 1)
	ctx := context.Background()
	d, err := s.GetSeries(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ empty, want string }{
		{d.Books[0].ID, d.Books[1].ID},
		{d.Books[1].ID, d.Books[2].ID},
		{"%", d.Books[0].ID}, // no volume has pages
	} {
		if _, err := s.DB.Exec(`UPDATE books SET page_count=0 WHERE id LIKE ?`, c.empty); err != nil {
			t.Fatal(err)
		}
		series, _, err := s.SearchSeries(ctx, Filter{}, Window{})
		if err != nil {
			t.Fatal(err)
		}
		if i := slices.IndexFunc(series, func(x SeriesSummary) bool { return x.ID == "s1" }); i < 0 || series[i].CoverBookID != c.want {
			t.Errorf("%s without pages: want cover %s: %+v", c.empty, c.want, series)
		}
	}
}

func TestPlaybackAndLinkOrder(t *testing.T) {
	t.Parallel()
	s := orderStore(t, 1)
	root := t.TempDir()
	s.Extra = []config.Mount{{ID: "mix", Name: "Mix", Path: root, Kind: "audio"}}
	if err := s.ConfigureMounts(); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(t.Context(), "mix", true); err != nil {
		t.Fatal(err)
	}
	want := []string{"声1", "声１", "声2", "声９", "声１０"}
	for _, name := range want {
		if err := errors.Join(os.Mkdir(filepath.Join(root, name), 0o700), os.WriteFile(filepath.Join(root, name, "1.wav"), nil, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ScanRoots(t.Context(), "mix", quiet, nil, false); err != nil {
		t.Fatal(err)
	}
	for _, name := range want {
		if err := s.EditLink(t.Context(), "y00", playbackID("mix", name), true); err != nil {
			t.Fatal(err)
		}
	}
	works, err := s.Playback(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	links, err := s.Links(t.Context(), "y00", false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	var played, linked []string
	for _, w := range works {
		played = append(played, w.Title)
	}
	for _, w := range links {
		linked = append(linked, w.Title)
	}
	if !slices.Equal(played, want) || !slices.Equal(linked, want) {
		t.Errorf("playback %q, links %q", played, linked)
	}
}

// Lists do not depend on the order in which books were registered, and the
// series screen, bulk choices and the cover agree on the first volume.
func TestVolumeOrder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var first []string
	for seed := range int64(5) {
		s := orderStore(t, seed)
		d, err := s.GetSeries(ctx, "s1")
		if err != nil {
			t.Fatal(err)
		}
		var ids, titles []string
		for _, b := range d.Books {
			ids = append(ids, b.ID)
			if len(titles) == 0 || titles[len(titles)-1] != b.Title {
				titles = append(titles, b.Title)
			}
		}
		want := []string{"9%", "１０％", "２０％", "５０％", "100%", "20240101000000000001", "20240101000000000002", "A", "a", "第１巻", "第2巻", "第２巻", "第9巻", "第１０巻"}
		if !slices.Equal(titles, want) || len(ids) != 2*len(want) {
			t.Fatalf("got %q\nwant %q", titles, want)
		}
		if first == nil {
			first = ids
		} else if !slices.Equal(ids, first) {
			t.Errorf("seed %d: %v, was %v", seed, ids, first)
		}
		tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		bulk, _, _, err := expandSelection(ctx, tx, []SelectedWork{{Kind: "series", ID: "s1"}})
		_ = tx.Rollback()
		if err != nil || !slices.Equal(bulk, ids) {
			t.Errorf("bulk %v %v, series %v", bulk, err, ids)
		}
		series, _, err := s.SearchSeries(ctx, Filter{}, Window{})
		if err != nil {
			t.Fatal(err)
		}
		if i := slices.IndexFunc(series, func(x SeriesSummary) bool { return x.ID == "s1" }); i < 0 || series[i].CoverBookID != ids[0] {
			t.Errorf("cover is not the first volume %s: %+v", ids[0], series)
		}
	}
}

func TestNamesInNaturalOrder(t *testing.T) {
	t.Parallel()
	s := orderStore(t, 1)
	ctx := context.Background()
	if _, err := s.DB.Exec(`DELETE FROM group_members; DELETE FROM library_groups; DELETE FROM work_people`); err != nil {
		t.Fatal(err)
	}
	want := []string{"話1", "話１", "話2", "話９", "話１０", "話１１"}
	for i, k := range []int{3, 5, 1, 0, 4, 2} {
		id := fmt.Sprint("g", i)
		if _, err := s.DB.Exec(`INSERT INTO library_groups(id,kind,name) VALUES(?1,'tag',?2); INSERT INTO group_members(group_id,book_id) VALUES(?1,'y00'); INSERT INTO work_people(work_id,role,position,name,source,manual) VALUES('y00','author',?3,?2,'filename',0)`, id, want[k], i); err != nil {
			t.Fatal(err)
		}
	}
	groups, err := s.Groups(ctx, "", true)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, g := range groups {
		got = append(got, g.Name)
	}
	if !slices.Equal(got, want) {
		t.Errorf("tags %q", got)
	}
	want = []string{"話１", "話９", "話１０"} // three of a kind at most
	if _, err := s.DB.Exec(`DELETE FROM library_groups WHERE name IN ('話1','話2'); DELETE FROM work_people WHERE name IN ('話1','話2')`); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"tag", "author"} {
		list, err := s.SearchSuggestions(ctx, "話", target, 0, suggestNow)
		if err != nil {
			t.Fatal(err)
		}
		got = nil
		for _, x := range list {
			got = append(got, x.Name)
		}
		if !slices.Equal(got, want) {
			t.Errorf("suggestions for %s: %q", target, got)
		}
	}
}
