package library

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// All names are invented.

// hideSetup has the series 庭 of four volumes. Each has an author of its own,
// and the first two name another series than the last two.
func hideSetup(t *testing.T) (s *Store, root, garden string) {
	t.Helper()
	s, root = metaSetup(t)
	for i := 1; i <= 4; i++ {
		comicInfoCBZ(t, filepath.Join(root, "庭", fmt.Sprintf("%d.cbz", i)), fmt.Sprintf(
			`<ComicInfo><Title>題</Title><Number>%d</Number><Series>%s</Series><Writer>作者%d</Writer><Teams>サークル%d</Teams></ComicInfo>`,
			i, map[bool]string{true: "前の庭", false: "後の庭"}[i <= 2], i, i))
	}
	scan(t, s)
	refresh(t, s)
	return s, root, ID("series", RootLibrary, "庭")
}

func gardenBook(i int) string { return ID("book", RootLibrary, fmt.Sprintf("庭/%d.cbz", i)) }

func hide(t *testing.T, s *Store, items ...SelectedWork) HideResult {
	t.Helper()
	p, err := s.PreviewHide(t.Context(), items)
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Hide(t.Context(), items, p.Revision, suggestNow)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func unhide(t *testing.T, s *Store, batch string, books ...string) int {
	t.Helper()
	n, err := s.RestoreHidden(t.Context(), batch, books)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// seriesPeople are the people of the series, or nil if it is not there.
func seriesPeople(t *testing.T, s *Store, id string) []string {
	t.Helper()
	d, err := s.GetSeries(t.Context(), id)
	if _, other := s.WorkMetadata(t.Context(), id); errors.Is(err, ErrNotFound) != errors.Is(other, ErrNotFound) {
		t.Fatal("series and metadata disagree", err, other)
	}
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return append(names(d.Meta.Authors), names(d.Meta.Circles)...)
}

func foundBy(t *testing.T, s *Store, q string) (n int) {
	t.Helper()
	series, err := s.searchSeriesAll(t.Context(), Filter{Q: q})
	if err != nil {
		t.Fatal(err)
	}
	books, err := s.searchBooksAll(t.Context(), Filter{Q: q})
	if err != nil {
		t.Fatal(err)
	}
	return len(series) + len(books) + len(suggested(t, s, q, "", suggestNow))
}

func TestHideAndRestoreFollowTheSeries(t *testing.T) {
	t.Parallel()
	s, _, garden := hideSetup(t)
	before, err := s.GetSeries(t.Context(), garden)
	if err != nil {
		t.Fatal(err)
	}
	if people := seriesPeople(t, s, garden); len(people) != 8 || foundBy(t, s, "作者1") == 0 {
		t.Fatal(people)
	}
	// The recomputation in the same transaction is enough: nothing refreshes here.
	one := hide(t, s, volume(gardenBook(1)))
	if one.Books != 1 || one.Batch == "" || one.Unsettled != 0 {
		t.Fatalf("%+v", one)
	}
	if people := seriesPeople(t, s, garden); len(people) != 6 || slices.Contains(people, "作者1:comicinfo") {
		t.Fatal(people)
	}
	if n := foundBy(t, s, "作者1"); n != 0 {
		t.Fatal("the hidden author is found", n)
	}
	if _, err := s.GetBook(t.Context(), gardenBook(1)); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	rest := hide(t, s, series(garden))
	if rest.Books != 3 || rest.Batch == one.Batch || seriesPeople(t, s, garden) != nil {
		t.Fatalf("%+v", rest)
	}
	refresh(t, s)
	if n := foundBy(t, s, "庭") - foundBy(t, s, "夜の庭") - foundBy(t, s, "星の庭"); n != 0 {
		t.Fatal("the hidden series is found", n)
	}
	// Back as it was, whether by operation or one by one.
	if n := unhide(t, s, rest.Batch); n != 3 {
		t.Fatal(n)
	}
	if n := unhide(t, s, "", gardenBook(1), gardenBook(2), "no-such-book"); n != 1 {
		t.Fatal("counts only what was hidden", n)
	}
	if n := unhide(t, s, one.Batch) + unhide(t, s, "", gardenBook(1)); n != 0 {
		t.Fatal("restored twice", n)
	}
	refresh(t, s)
	after, err := s.GetSeries(t.Context(), garden)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "restored series", after, before)
}

// A name most of the books share stays the title when only its books are left:
// hidden ones must not count towards the majority.
func TestHiddenBooksDoNotVoteOnTheTitle(t *testing.T) {
	t.Parallel()
	s, _, garden := hideSetup(t)
	title := func() string {
		t.Helper()
		m, err := s.WorkMetadata(t.Context(), garden)
		if err != nil {
			t.Fatal(err)
		}
		return m.Title
	}
	volumes := func() (out []string) {
		for _, i := range []int{3, 4} {
			out = append(out, bookByPath(t, s, fmt.Sprintf("庭/%d.cbz", i)).Meta.Title)
		}
		return out
	}
	numbered := volumes()
	if title() != "庭" || !slices.Equal(numbered, []string{"題 3", "題 4"}) {
		t.Fatal(title(), numbered)
	}
	r := hide(t, s, volume(gardenBook(1)), volume(gardenBook(2)))
	for range 2 {
		if title() != "後の庭" || !slices.Equal(volumes(), numbered) {
			t.Fatal(title(), volumes())
		}
		refresh(t, s)
	}
	hide(t, s, volume(gardenBook(3)))
	refresh(t, s)
	if got := bookByPath(t, s, "庭/4.cbz").Meta.Title; got != "題 4" {
		t.Fatal("the number follows hidden volumes", got)
	}
	unhide(t, s, r.Batch)
	unhide(t, s, "", gardenBook(3))
	refresh(t, s)
	if title() != "庭" || !slices.Equal(volumes(), numbered) {
		t.Fatal(title(), volumes())
	}
}

// Unreadable stored metadata makes the ordinary recomputation fail for every
// series. What a hidden book left behind must go all the same.
func TestHideWithBrokenMetadata(t *testing.T) {
	t.Parallel()
	broken := func(t *testing.T, s *Store, book string) {
		t.Helper()
		exec(t, s, `UPDATE work_meta SET comicinfo='{"series":' WHERE work_id=?`, book)
	}
	elsewhere := ID("book", RootLibrary, "同人/info.cbz")
	for name, tc := range map[string]struct {
		book      string
		unsettled int
	}{
		"same series": {gardenBook(2), 1}, "another stale series": {elsewhere, 0}, "the hidden book": {gardenBook(1), 0},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, garden := hideSetup(t)
			if _, err := s.EditMetadata(t.Context(), garden, MetaEdit{Circles: &[]string{"手のサークル"}}); err != nil {
				t.Fatal(err)
			}
			broken(t, s, tc.book)
			exec(t, s, `UPDATE work_meta SET version='' WHERE work_id=(SELECT series_id FROM books WHERE id=?)`, tc.book)
			r := hide(t, s, volume(gardenBook(1)))
			if r.Unsettled != tc.unsettled {
				t.Fatalf("%+v", r)
			}
			for range 2 {
				people := seriesPeople(t, s, garden)
				if slices.Contains(people, "作者1:comicinfo") || foundBy(t, s, "作者1") != 0 || !slices.Contains(people, "手のサークル:manual") {
					t.Fatal(people)
				}
				_, err := s.RefreshMetadata(t.Context()) // may fail, and must not bring it back
				if (err != nil) != (name != "the hidden book") {
					t.Fatal(err)
				}
			}
			unhide(t, s, r.Batch)
			if people := seriesPeople(t, s, garden); name == "another stale series" && !slices.Contains(people, "作者1:comicinfo") {
				t.Fatal("restored without the author", people)
			}
		})
	}
}

// An earlier version recomputes a series with its hidden books. The next start
// of this one takes them out before anyone can ask.
func TestSettleHiddenAtStart(t *testing.T) {
	t.Parallel()
	s, _, garden := hideSetup(t)
	other := ID("series", RootLibrary, "同人")
	hide(t, s, volume(gardenBook(1)), volume(ID("book", RootLibrary, "同人/info.cbz")))
	refresh(t, s)
	if _, err := s.EditMetadata(t.Context(), garden, MetaEdit{Circles: &[]string{"手のサークル"}}); err != nil {
		t.Fatal(err)
	}
	leak := func() {
		exec(t, s, `UPDATE work_meta SET auto_title='前の庭',auto_title_source='comicinfo' WHERE work_id=?`, garden)
		for id, name := range map[string]string{garden: "作者1", other: "佐藤次郎"} {
			exec(t, s, `INSERT OR REPLACE INTO work_people(work_id,role,manual,name,source,position) VALUES (?,'author',0,?,'comicinfo',0)`, id, name)
		}
	}
	leak()
	if foundBy(t, s, "作者1") == 0 || foundBy(t, s, "佐藤次郎") == 0 {
		t.Fatal("nothing to clean")
	}
	s.suggestions.entries = nil // a start has none yet
	if n, err := s.SettleHidden(t.Context()); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	if n := foundBy(t, s, "作者1") + foundBy(t, s, "佐藤次郎"); n != 0 {
		t.Fatal("still found", n)
	}
	// Only the series that cannot be computed loses its automatic values.
	leak()
	exec(t, s, `UPDATE work_meta SET comicinfo='{"series":' WHERE work_id=?`, gardenBook(2))
	s.suggestions.entries = nil
	if n, err := s.SettleHidden(t.Context()); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	if n := foundBy(t, s, "作者1") + foundBy(t, s, "佐藤次郎") + foundBy(t, s, "前の庭"); n != 0 {
		t.Fatal("still found", n)
	}
	same(t, "the broken series", seriesPeople(t, s, garden), []string{"手のサークル:manual"})
	if people := seriesPeople(t, s, other); len(people) == 0 {
		t.Fatal("the sound series lost its people")
	}
	// A database that cannot be written is reported, never a panic or a wait.
	exec(t, s, `PRAGMA query_only=1`)
	if n, err := s.SettleHidden(t.Context()); n == 0 && err == nil {
		t.Fatal("no failure reported")
	}
	exec(t, s, `PRAGMA query_only=0`)
}

func TestHideRefusals(t *testing.T) {
	t.Parallel()
	s, _, garden := hideSetup(t)
	try := func(revision string, items ...SelectedWork) error {
		_, err := s.Hide(t.Context(), items, revision, suggestNow)
		return err
	}
	items := []SelectedWork{series(garden), volume(gardenBook(1))}
	p, err := s.PreviewHide(t.Context(), items)
	if err != nil || p.Books != 4 || p.Series != 1 || p.Folderless || p.Editing != 0 || len(p.Missing) != 0 {
		t.Fatalf("%+v %v", p, err)
	}
	if err := try(p.Revision, append(items, volume("nope"))...); !errors.Is(err, ErrBulkChanged) {
		t.Fatal(err)
	}
	if err := try("", items...); !errors.Is(err, ErrBulkChanged) {
		t.Fatal(err)
	}
	if err := try(p.Revision); !errors.Is(err, ErrGroup) {
		t.Fatal(err)
	}
	if err := try("", make([]SelectedWork, MaxBulkItems+1)...); !errors.Is(err, ErrBulkLimit) {
		t.Fatal(err)
	}
	exec(t, s, `INSERT INTO page_swap VALUES (?,'w','o','n',0)`, gardenBook(3))
	if p, err := s.PreviewHide(t.Context(), items); err != nil || p.Editing != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	if err := try(p.Revision, items...); !errors.Is(err, ErrHideEditing) {
		t.Fatal(err)
	}
	if list, n, err := s.HiddenBooks(t.Context(), "", Window{}); err != nil || n != 0 || len(list) != 0 {
		t.Fatal("a refused request hid something", list, err)
	}
	exec(t, s, `DELETE FROM page_swap`)
	if err := try(p.Revision, items...); err != nil {
		t.Fatal(err)
	}
	if err := try(p.Revision, items...); !errors.Is(err, ErrBulkChanged) {
		t.Fatal("sent twice", err)
	}
	for _, in := range []struct {
		batch string
		books []string
	}{{"", nil}, {"x", []string{"y"}}} {
		if _, err := s.RestoreHidden(t.Context(), in.batch, in.books); !errors.Is(err, ErrGroup) {
			t.Fatal(in, err)
		}
	}
	if _, err := s.RestoreHidden(t.Context(), "", make([]string, MaxBulkBooks+1)); !errors.Is(err, ErrBulkLimit) {
		t.Fatal(err)
	}
}

func TestHideFolderless(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	scan(t, s)
	p, err := s.PreviewHide(t.Context(), []SelectedWork{series(ID("series", RootLibrary, ""))})
	if err != nil || !p.Folderless || p.Books != 1 {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestHiddenBooksList(t *testing.T) {
	t.Parallel()
	s, _, garden := hideSetup(t)
	first := hide(t, s, volume(gardenBook(2)), volume(gardenBook(1)))
	second := hide(t, s, volume(ID("book", RootLibrary, "同人/info.cbz")))
	exec(t, s, `UPDATE hidden_books SET hidden_at='2026-01-03T00:00:00Z' WHERE batch=?`, second.Batch)
	refresh(t, s)
	list := func(q string, w Window) (out []string, total int) {
		t.Helper()
		books, total, err := s.HiddenBooks(t.Context(), q, w)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range books {
			if b.Batch == "" || b.HiddenAt == "" || b.ID == "" {
				t.Fatalf("%+v", b)
			}
			out = append(out, fmt.Sprintf("%s/%s:%d", b.SeriesTitle, b.Title, b.BatchBooks))
		}
		return out, total
	}
	all, n := list("", Window{})
	same(t, "latest first, then volume order", all, []string{"同人/架空の本:1", "後の庭/題 1:2", "後の庭/題 2:2"})
	if got, total := list("", Window{Limit: 1, Offset: 1}); n != 3 || total != 3 || !slices.Equal(got, all[1:2]) {
		t.Fatal(got, total)
	}
	for q, want := range map[string]int{"題 2": 1, "庭": 2, "架空": 1, "ない": 0} {
		if _, n := list(q, Window{}); n != want {
			t.Fatal(q, n)
		}
	}
	if _, _, err := s.HiddenBooks(t.Context(), strings.Repeat("あ", 201), Window{}); !errors.Is(err, ErrFilter) {
		t.Fatal(err)
	}
	// Neither a place that is turned off nor a book that is gone is listed.
	exec(t, s, `UPDATE mounts SET enabled=0`)
	if _, n := list("", Window{}); n != 0 {
		t.Fatal(n)
	}
	exec(t, s, `UPDATE mounts SET enabled=1`)
	exec(t, s, `DELETE FROM books WHERE id=?`, gardenBook(2))
	if got, _ := list("", Window{}); !slices.Equal(got, []string{"同人/架空の本:1", "後の庭/題 1:1"}) {
		t.Fatal(got)
	}
	unhide(t, s, first.Batch)
	if _, err := s.GetSeries(t.Context(), garden); err != nil {
		t.Fatal(err)
	}
}

// Scans keep a book hidden, also when its file is replaced or goes and comes
// back. A renamed one is another book.
func TestHiddenThroughScans(t *testing.T) {
	t.Parallel()
	s, root, garden := hideSetup(t)
	hide(t, s, volume(gardenBook(1)))
	if err := s.SaveProgress(t.Context(), gardenBook(1), 0, true, suggestNow); !errors.Is(err, ErrNotFound) {
		t.Fatal("progress of a hidden book", err)
	}
	hidden := func(step string) {
		t.Helper()
		scan(t, s)
		refresh(t, s)
		if people := seriesPeople(t, s, garden); len(people) != 6 || foundBy(t, s, "作者1")+foundBy(t, s, "別の作者") != 0 {
			t.Fatal(step, people)
		}
	}
	file := filepath.Join(root, "庭", "1.cbz")
	hidden("scan")
	comicInfoCBZ(t, file, `<ComicInfo><Title>差し替え</Title><Writer>別の作者</Writer><Tags>差し替えのタグ</Tags></ComicInfo>`)
	touch(t, file, 1e9)
	hidden("replaced")
	if groups, err := s.Groups(t.Context(), "", false); err != nil || slices.ContainsFunc(groups, func(g Group) bool { return g.Name == "差し替えのタグ" }) {
		t.Fatal("a tag of the hidden book", groups, err)
	}
	away := filepath.Join(t.TempDir(), "1.cbz")
	if err := os.Rename(file, away); err != nil {
		t.Fatal(err)
	}
	hidden("gone")
	if err := os.Rename(away, file); err != nil {
		t.Fatal(err)
	}
	hidden("back")
	if err := os.Rename(file, filepath.Join(root, "庭", "改名.cbz")); err != nil {
		t.Fatal(err)
	}
	scan(t, s)
	refresh(t, s)
	if foundBy(t, s, "別の作者") == 0 {
		t.Fatal("a renamed book is a new one")
	}
}

// Tags and collections keep their hidden works, and say so to administrators.
func TestGroupsCountHiddenBooks(t *testing.T) {
	t.Parallel()
	s, _, _ := hideSetup(t)
	exec(t, s, `INSERT INTO library_groups(id,kind,name) VALUES ('tag','tag','Example'),('list','collection','Order')`)
	for _, g := range []string{"tag", "list"} {
		for _, i := range []int{1, 2} {
			if err := s.EditMember(t.Context(), g, MemberEdit{Action: "add", BookID: gardenBook(i)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	seen := func(admin bool) string {
		t.Helper()
		groups, err := s.Groups(t.Context(), "", admin)
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, g := range groups {
			if g.ID == "tag" || g.ID == "list" {
				out += fmt.Sprintf("%s:%d+%d ", g.ID, g.Count, g.HiddenCount)
			}
		}
		return out
	}
	r := hide(t, s, volume(gardenBook(1)))
	if a, v := seen(true), seen(false); a != "list:1+1 tag:1+1 " || v != "list:1+0 tag:1+0 " {
		t.Fatal(a, v)
	}
	hide(t, s, volume(gardenBook(2)))
	if a, v := seen(true), seen(false); a != "list:0+2 tag:0+2 " || v != "" {
		t.Fatal(a, v)
	}
	if got := stateOf(t, s, volume(gardenBook(1))); got.Books != 0 || len(got.Missing) != 1 {
		t.Fatalf("a bulk edit takes hidden books: %+v", got)
	}
	unhide(t, s, r.Batch)
	if a := seen(true); a != "list:1+1 tag:1+1 " {
		t.Fatal(a)
	}
}

// Suggestions of tags count what an administrator can see.
func TestSuggestionReasonsLeaveOutHiddenBooks(t *testing.T) {
	t.Parallel()
	s, _, _ := hideSetup(t)
	exec(t, s, `INSERT INTO library_groups(id,kind,name) VALUES ('a','tag','Alpha'),('b','tag','Bravo')`)
	for i := 1; i <= 3; i++ {
		exec(t, s, `INSERT INTO group_members(group_id,book_id) VALUES ('a',?1),('b',?1)`, gardenBook(i))
	}
	exec(t, s, `INSERT INTO group_members(group_id,book_id) VALUES ('a',?)`, gardenBook(4))
	reason := func() string {
		t.Helper()
		out, err := s.SuggestTags(t.Context(), gardenBook(4), "")
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range out.Open {
			for _, r := range x.Reasons {
				if x.GroupID == "b" && r.Source == sourceCooccurring {
					return r.Text
				}
			}
		}
		return ""
	}
	if got := reason(); !strings.Contains(got, "3/4") {
		t.Fatal(got)
	}
	hide(t, s, volume(gardenBook(1)))
	if got := reason(); !strings.Contains(got, "2/3") {
		t.Fatal(got)
	}
}

// A page edit that a crash left unfinished is cleaned up for a hidden book too,
// so that the server starts.
func TestHiddenBookWithUnfinishedEdit(t *testing.T) {
	t.Parallel()
	l := newEditLab(t, "a.cbz")
	hide(t, l.s, volume(l.id("a.cbz")))
	id := l.fileID("a.cbz")
	before := l.read(filepath.Join(l.root, "a.cbz"))
	l.ck(l.dir.Rename("a.cbz", ".x.old"))
	l.record("a.cbz", ".x.old", id, "none", false)
	l.ck(l.s.RecoverPageSwaps(l.Context()))
	if l.count("SELECT count(*) FROM page_swap") != 0 || l.read(filepath.Join(l.root, "a.cbz")) != before {
		t.Fatal("not cleaned up")
	}
	if l.count("SELECT count(*) FROM hidden_books") != 1 {
		t.Fatal("no longer hidden")
	}
}

// Databases from before have the old view, which CREATE IF NOT EXISTS keeps.
func TestHiddenBooksOnAnEarlierDatabase(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "s.db")
	s := &Store{}
	reopenFieldDB(t, s, file)
	exec(t, s, `DROP VIEW visible_books; DROP TABLE hidden_books;
 CREATE VIEW visible_books AS SELECT * FROM books WHERE root IN (SELECT id FROM mounts WHERE configured AND enabled);
 INSERT INTO series VALUES ('s','library','S','S'); INSERT INTO books VALUES ('v','s','library','S/1.cbz','1',1,1,1),('w','s','library','S/2.cbz','2',1,1,1)`)
	for range 2 {
		reopenFieldDB(t, s, file)
		if state := stateOf(t, s, series("s")); state.Books+len(hiddenIDs(t, s)) != 2 {
			t.Fatalf("%+v", state)
		}
		if len(hiddenIDs(t, s)) == 0 {
			hide(t, s, volume("v"))
		}
	}
	if got := hiddenIDs(t, s); !slices.Equal(got, []string{"v"}) {
		t.Fatal(got)
	}
}

func hiddenIDs(t *testing.T, s *Store) (out []string) {
	t.Helper()
	list, _, err := s.HiddenBooks(context.Background(), "", Window{})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range list {
		out = append(out, b.ID)
	}
	return out
}

// Hiding touches no file, on a copy of the database either (see ownership.go).
func TestHideTouchesNoFile(t *testing.T) {
	t.Parallel()
	l := newOwnerLab(t, "a.cbz")
	c := l.copied()
	if err := c.s.CheckOwner(t.Context()); err != nil {
		t.Fatal(err)
	}
	before := c.files()
	r := hide(t, c.s, volume(c.id("a.cbz")))
	if n := unhide(t, c.s, r.Batch); n != 1 {
		t.Fatal(n)
	}
	if changed := changedFiles(before, c.files()); len(changed) > 0 {
		t.Fatal(changed)
	}
}
