package library

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// All names below are invented.

var suggestNow = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func suggested(t *testing.T, s *Store, q, target string, now time.Time) []SearchSuggestion {
	t.Helper()
	list, err := s.SearchSuggestions(context.Background(), q, target, 0, now)
	if err != nil {
		t.Fatalf("suggestions: %v", err)
	}
	return list
}

func labelsOf(list []SearchSuggestion) []string {
	out := []string{}
	for _, v := range list {
		out = append(out, fmt.Sprintf("%s:%s:%d", v.Kind, v.Name, v.Books))
	}
	return out
}

func TestFoldName(t *testing.T) {
	t.Parallel()
	for _, tc := range [][2]string{
		{"ゴ", "ご"}, {"ご", "ご"}, {"ｺﾞ", "ご"}, {"コ゛", "ご"}, {"コ\u3099", "ご"},
		{"ハ゜", "ぱ"}, {"ヴ", "ゔ"}, {"ヽ", "ゝ"}, {"ＡＢＣ　１２", "abc 12"}, {"Abc", "abc"},
		{"ネコー", "ねこー"}, {"漢字", "漢字"}, {"", ""},
	} {
		if got := foldName(tc[0]); got != tc[1] {
			t.Errorf("foldName(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
	// The short way for plain names gives the same as the full one.
	for r := rune(1); r < 0x10000; r++ {
		if s := "あ" + string(r) + "B"; plainName(s) && norm.NFKC.String(s) != s {
			t.Fatalf("%q is not plain", s)
		}
	}
	if strings.Contains(foldName("ゴ"), foldName("コ")) {
		t.Error("コ must not match ゴ")
	}
}

// searchSuggestSetup has one series of two volumes with every kind of name, and a
// book on its own.
func searchSuggestSetup(t *testing.T) (*Store, string) {
	t.Helper()
	s, root := metaSetup(t)
	info := `<ComicInfo><Title>%s</Title><Writer>ゴトウ</Writer><Teams>ゴマ工房</Teams><Publisher>ゴム出版</Publisher><Imprint>ゴシック文庫</Imprint>` +
		`<Genre>ゴシック</Genre><Characters>ゴンタ</Characters><OriginalWork>ゴング物語</OriginalWork><Tags>ゴハン</Tags></ComicInfo>`
	comicInfoCBZ(t, filepath.Join(root, "ゴブリン食堂", "a.cbz"), fmt.Sprintf(info, "ゴブリン食堂 1"))
	comicInfoCBZ(t, filepath.Join(root, "ゴブリン食堂", "b.cbz"), fmt.Sprintf(info, "ゴブリン食堂 2"))
	comicInfoCBZ(t, filepath.Join(root, "雑多", "c.cbz"), `<ComicInfo><Title>五月のゴーグル</Title></ComicInfo>`)
	scan(t, s)
	refresh(t, s)
	return s, root
}

func TestSearchSuggestionKinds(t *testing.T) {
	t.Parallel()
	s, _ := searchSuggestSetup(t)
	want := []string{
		// The volumes of the series are left out; this title only contains it.
		"series:ゴブリン食堂:2", "title:五月のゴーグル:1", "author:ゴトウ:2", "circle:ゴマ工房:2", "tag:ゴハン:2",
		"character:ゴンタ:2", "original:ゴング物語:2", "genre:ゴシック:2", "label:ゴシック文庫:2", "publisher:ゴム出版:2",
	}
	for _, q := range []string{"ゴ", "ご", "ｺﾞ", "コ゛", " ゴ ", "ごb", "ごｂｒ"} {
		if got := labelsOf(suggested(t, s, q, "", suggestNow)); !slices.Equal(got, want) {
			t.Errorf("%q:\n got %v\nwant %v", q, got, want)
		}
	}
	for _, v := range suggested(t, s, "ゴ", "all", suggestNow) {
		ids := []bool{v.SeriesID != "", v.BookID != "", v.TagID != ""}
		if want := []bool{v.Kind == "series" || v.Kind == "title", v.Kind == "title", v.Kind == "tag"}; !slices.Equal(ids, want) && v.Kind != "character" && v.Kind != "original" {
			t.Errorf("IDs of %+v", v)
		}
	}
	if got := suggested(t, s, "コ", "", suggestNow); len(got) != 0 {
		t.Errorf("コ found %v", labelsOf(got))
	}
	// A volume is offered once its series no longer matches.
	if got := labelsOf(suggested(t, s, "ごぶりん食堂 2", "", suggestNow)); !slices.Equal(got, []string{"title:ゴブリン食堂 2:1"}) {
		t.Error(got)
	}
	for target, want := range map[string][]string{
		"title": {"series:ゴブリン食堂:2", "title:五月のゴーグル:1"}, "author": {"author:ゴトウ:2"}, "circle": {"circle:ゴマ工房:2"},
		"genre": {"genre:ゴシック:2"}, "label": {"label:ゴシック文庫:2"}, "content": {"tag:ゴハン:2"},
		"character": {"character:ゴンタ:2"}, "original": {"original:ゴング物語:2"}, "nothing": {},
	} {
		if got := labelsOf(suggested(t, s, "ゴ", target, suggestNow)); !slices.Equal(got, want) {
			t.Errorf("target %s: got %v want %v", target, got, want)
		}
	}
}

// The names and counts are those of the filter lists.
func TestSearchSuggestionsAgreeWithFacets(t *testing.T) {
	t.Parallel()
	s, _ := searchSuggestSetup(t)
	ctx := context.Background()
	// Set by hand on a series, a person belongs to each of its books.
	id := bookByPath(t, s, "ゴブリン食堂/a.cbz").SeriesID
	if _, err := s.EditMetadata(ctx, id, MetaEdit{Authors: &[]string{"ゴトウ", "手で足した人"}}); err != nil {
		t.Fatal(err)
	}
	entries, err := s.suggestEntries(ctx, suggestNow)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, e := range entries {
		if !e.tagOnly {
			got[e.Kind+":"+e.Name] = e.Books
		}
	}
	for _, field := range []string{"author", "circle", "character", "original", "genre", "label", "publisher"} {
		list, err := s.Facets(ctx, field, "")
		if err != nil || len(list) == 0 {
			t.Fatal(field, list, err)
		}
		for _, v := range list {
			if got[field+":"+v.Name] != v.Books {
				t.Errorf("%s %s: %d books, want %d", field, v.Name, got[field+":"+v.Name], v.Books)
			}
			delete(got, field+":"+v.Name)
		}
	}
	for name := range got {
		if kind, _, _ := strings.Cut(name, ":"); kind == "author" || kind == "circle" {
			t.Error("not in the lists:", name)
		}
	}
}

func TestSearchSuggestionTags(t *testing.T) {
	t.Parallel()
	s, _ := searchSuggestSetup(t)
	ctx := context.Background()
	tag := groupID(t, s, "ゴハン")
	if err := s.SetAliases(ctx, tag, []string{"食事もの"}); err != nil {
		t.Fatal(err)
	}
	if got := suggested(t, s, "食事", "tag", suggestNow); len(got) != 1 || got[0].TagID != tag || got[0].Name != "ゴハン" {
		t.Errorf("alias: %+v", got)
	}
	// metaSetup has a book in Japanese.
	if got := labelsOf(suggested(t, s, "日本", "language", suggestNow)); !slices.Equal(got, []string{"language:日本語:1"}) {
		t.Errorf("language: %v", got)
	}
	// A character from the books hides the tag of the same name with fewer
	// books, but not where only tags are wanted, and the aliases find both.
	twin, err := s.SaveGroup(ctx, Group{Kind: "tag", TagKind: "character", Name: "ゴンタ"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetAliases(ctx, twin.ID, []string{"ごんちゃん"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO group_members(group_id,book_id) VALUES (?,?)`, twin.ID, bookByPath(t, s, "ゴブリン食堂/a.cbz").ID); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"ゴンタ", "ゴンチャン"} {
		for target, want := range map[string]SearchSuggestion{
			"":          {Kind: "character", Name: "ゴンタ", Books: 2},
			"character": {Kind: "character", Name: "ゴンタ", Books: 2},
			"tag":       {Kind: "character", Name: "ゴンタ", Books: 1, TagID: twin.ID},
		} {
			if got := suggested(t, s, q, target, suggestNow.Add(time.Minute)); !slices.Equal(got, []SearchSuggestion{want}) {
				t.Errorf("%s in %q: %+v", q, target, got)
			}
		}
	}
	// A tag nobody can reach through a visible work is offered to nobody.
	if _, err := s.SaveGroup(ctx, Group{Kind: "tag", Name: "ゴースト"}); err != nil {
		t.Fatal(err)
	}
	if got := suggested(t, s, "ゴースト", "", suggestNow.Add(time.Hour)); len(got) != 0 {
		t.Errorf("unused tag: %+v", got)
	}
}

func TestSearchSuggestionLimits(t *testing.T) {
	t.Parallel()
	s, root := searchSuggestSetup(t)
	for i := range 5 {
		for v := range i + 1 {
			testcbz.Write(t, filepath.Join(root, fmt.Sprintf("ゴリラ%d", i), fmt.Sprintf("%d.cbz", v)), testcbz.Mixed()[:1])
		}
	}
	scan(t, s)
	refresh(t, s)
	list := suggested(t, s, "ゴ", "", suggestNow)
	var series []string
	for _, v := range list {
		if v.Kind == "series" {
			series = append(series, v.Name)
		}
	}
	if !slices.Equal(series, []string{"ゴリラ4", "ゴリラ3", "ゴリラ2"}) {
		t.Errorf("at most three of a kind, most books first: %v", series)
	}
	if len(list) > MaxSearchSuggestions {
		t.Errorf("%d suggestions", len(list))
	}
	ctx := context.Background()
	if two, err := s.SearchSuggestions(ctx, "ゴ", "", 2, suggestNow); err != nil || !slices.Equal(two, list[:2]) {
		t.Error(two, err)
	}
	for _, q := range []string{"", " ", "　", strings.Repeat("ゴ", 201)} {
		if _, err := s.SearchSuggestions(ctx, q, "", 0, suggestNow); !errors.Is(err, ErrFilter) {
			t.Errorf("%d characters: %v", len([]rune(q)), err)
		}
	}
	if _, err := s.SearchSuggestions(ctx, "ゴ", "Bad!", 0, suggestNow); !errors.Is(err, ErrFilter) {
		t.Error(err)
	}
	if _, err := s.SearchSuggestions(ctx, strings.Repeat("ゴ", 200), "", 0, suggestNow); err != nil {
		t.Error(err)
	}
}

// Series and titles come first and are never crowded out by kinds with more
// books; the names of a kind stay together.
func TestSearchSuggestionOrder(t *testing.T) {
	t.Parallel()
	entry := func(kind, name string, books int) suggestEntry {
		return suggestEntry{SearchSuggestion: SearchSuggestion{Kind: kind, Name: name, Books: books}, order: slices.Index(suggestKinds, kind), keys: []string{foldName(name)}}
	}
	var entries []suggestEntry
	for _, kind := range suggestKinds[2:] {
		for i := range 5 {
			entries = append(entries, entry(kind, fmt.Sprintf("ゴ%d", i), 900-i))
		}
	}
	// These only contain the text, and have few books.
	entries = append(entries, entry("series", "朝のゴブリン", 3), entry("series", "夜のゴブリン", 2), entry("title", "昼のゴブリン", 1))
	pick := func(entries []suggestEntry, limit int) []string {
		return labelsOf(pickSuggestions(entries, "ご", "", "", limit))
	}
	// Each other kind gets one place before any gets a second.
	want := []string{"series:朝のゴブリン:3", "series:夜のゴブリン:2", "title:昼のゴブリン:1"}
	for _, kind := range suggestKinds[2:] {
		want = append(want, kind+":ゴ0:900")
	}
	if got := pick(entries, 12); !slices.Equal(got, want) {
		t.Errorf("\n got %v\nwant %v", got, want)
	}
	if got := pick(entries, 2); !slices.Equal(got, want[:2]) {
		t.Error(got)
	}
	// With room left the kinds are still together, a better match first.
	few := []suggestEntry{entry("author", "マゴ", 9), entry("tag", "ゴマ", 8), entry("author", "ゴトウ", 7), entry("tag", "ゴム", 6)}
	if got := pick(few, 12); !slices.Equal(got, []string{"author:ゴトウ:7", "author:マゴ:9", "tag:ゴマ:8", "tag:ゴム:6"}) {
		t.Error(got)
	}
	// The last place goes to a name that begins with the text.
	if got := pick([]suggestEntry{entry("author", "マゴ", 9), entry("tag", "ゴマ", 1)}, 1); !slices.Equal(got, []string{"tag:ゴマ:1"}) {
		t.Error(got)
	}
}

// What a romaji ending matches as typed comes first; the rest fills up.
func TestSearchSuggestionRomajiEnding(t *testing.T) {
	t.Parallel()
	s, root := searchSuggestSetup(t)
	testcbz.Write(t, filepath.Join(root, "朝のゴb", "1.cbz"), testcbz.Mixed()[:1])
	scan(t, s)
	refresh(t, s)
	got := labelsOf(suggested(t, s, "ごb", "title", suggestNow))
	if len(got) < 2 || got[0] != "series:朝のゴb:1" || got[1] != "series:ゴブリン食堂:2" {
		t.Error(got)
	}
	for _, q := range []string{"ごbrrr", "食b"} {
		if got := suggested(t, s, q, "", suggestNow); len(got) != 0 {
			t.Errorf("%s: %v", q, labelsOf(got))
		}
	}
}

// A second mount holds every kind of name; none may be offered once the mount
// is unregistered or unavailable, without waiting for anything.
func TestSearchSuggestionsHideUnreachableMounts(t *testing.T) {
	t.Parallel()
	s, root := searchSuggestSetup(t)
	ctx := context.Background()
	extra := filepath.Join(filepath.Dir(root), "extra")
	comicInfoCBZ(t, filepath.Join(extra, "秘密シリーズ", "x.cbz"), `<ComicInfo><Title>秘密題名</Title><Writer>秘密作者</Writer><Teams>秘密サークル</Teams>`+
		`<Publisher>秘密出版</Publisher><Imprint>秘密レーベル</Imprint><Genre>秘密ジャンル</Genre><Characters>秘密人物</Characters>`+
		`<OriginalWork>秘密原作</OriginalWork><Tags>秘密タグ</Tags></ComicInfo>`)
	comicInfoCBZ(t, filepath.Join(extra, "別", "y.cbz"), `<ComicInfo><Title>別の本</Title></ComicInfo>`)
	rescan := func() {
		if _, err := s.ScanRoots(ctx, "", quiet, func(ScanResult) {}, false); err != nil {
			t.Fatal(err)
		}
	}
	s.Extra = []config.Mount{{ID: "extra", Name: "extra", Path: extra}}
	if err := s.ConfigureMounts(); err != nil {
		t.Fatal(err)
	}
	if err := s.Register(ctx, "extra", true); err != nil {
		t.Fatal(err)
	}
	rescan()
	refresh(t, s)
	kinds := []string{"title", "author", "circle", "tag", "character", "original", "genre", "label"}
	count := func(now time.Time) int {
		n := len(suggested(t, s, "秘密", "", now))
		for _, target := range kinds {
			n += len(suggested(t, s, "秘密", target, now))
		}
		return n
	}
	shown := count(suggestNow)
	if shown < 2*len(kinds) {
		t.Fatalf("only %d suggestions while the mount is registered", shown)
	}
	for name, change := range map[string][2]func() error{
		"unregistered": {func() error { return s.Register(ctx, "extra", false) }, func() error { return s.Register(ctx, "extra", true) }},
		"unavailable":  {func() error { return s.setLinkAvailability(ctx, "extra", false) }, func() error { return s.setLinkAvailability(ctx, "extra", true) }},
	} {
		if err := change[0](); err != nil {
			t.Fatal(err)
		}
		if n := count(suggestNow); n != 0 {
			t.Errorf("%s: %d names shown", name, n)
		}
		if err := change[1](); err != nil {
			t.Fatal(err)
		}
		if n := count(suggestNow); n != shown {
			t.Errorf("%s and back: %d names, want %d", name, n, shown)
		}
	}
	// A book that is gone after a scan goes at once too, even if another came.
	if err := os.Remove(filepath.Join(extra, "秘密シリーズ", "x.cbz")); err != nil {
		t.Fatal(err)
	}
	comicInfoCBZ(t, filepath.Join(extra, "別", "z.cbz"), `<ComicInfo><Title>別の本2</Title></ComicInfo>`)
	rescan()
	if n := count(suggestNow); n != 0 {
		t.Errorf("removed book: %d names shown", n)
	}
}

// SQLite gives the row number of the last book to the next one, so the number of
// books and their rows can be the same as before.
func TestSearchSuggestionsForgetReplacedBook(t *testing.T) {
	t.Parallel()
	s, root := searchSuggestSetup(t)
	add := func(name string) string {
		path := filepath.Join(root, name, "1.cbz")
		testcbz.Write(t, path, testcbz.Mixed()[:1])
		scan(t, s)
		return path
	}
	path := add("秘密の本")
	if got := suggested(t, s, "秘密", "", suggestNow); len(got) == 0 {
		t.Fatal("not offered")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	scan(t, s)
	add("あとの本")
	if got := suggested(t, s, "秘密", "", suggestNow); len(got) != 0 {
		t.Errorf("removed book: %v", labelsOf(got))
	}
}

func TestSearchSuggestionsFollowChanges(t *testing.T) {
	t.Parallel()
	s, _ := searchSuggestSetup(t)
	ctx := context.Background()
	id := bookByPath(t, s, "雑多/c.cbz").ID
	suggested(t, s, "ゴ", "", suggestNow)
	built := &s.suggestions.entries[0]
	title := "改題の本"
	if _, err := s.EditMetadata(ctx, id, MetaEdit{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveProgress(ctx, id, 0, false, suggestNow); err != nil {
		t.Fatal(err)
	}
	// Saving a reading position must not rebuild on every request.
	suggested(t, s, "ゴ", "", suggestNow.Add(suggestMaxAge-time.Second))
	if &s.suggestions.entries[0] != built {
		t.Error("rebuilt too early")
	}
	if got := labelsOf(suggested(t, s, "改題", "", suggestNow.Add(suggestMaxAge))); !slices.Equal(got, []string{"title:改題の本:1"}) {
		t.Error(got)
	}
	// Nothing changed since: the list is kept, however old it is.
	built = &s.suggestions.entries[0]
	suggested(t, s, "ゴ", "", suggestNow.Add(time.Hour))
	if &s.suggestions.entries[0] != built {
		t.Error("rebuilt without a change")
	}
}

// Requests overlap while someone types and a mount goes away; run with -race.
func TestSearchSuggestionsAtOnce(t *testing.T) {
	t.Parallel()
	s, _ := searchSuggestSetup(t)
	ctx := context.Background()
	id := bookByPath(t, s, "雑多/c.cbz").ID
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for n := range 10 {
				now := suggestNow.Add(time.Duration(n) * suggestMaxAge)
				if _, err := s.SearchSuggestions(ctx, "ゴ", "", 0, now); err != nil {
					t.Error(err)
				}
				if err := s.SaveProgress(ctx, id, 0, i%2 == 0, now); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	// A request nobody waits for any more must not cost the finished list.
	built := &s.suggestions.entries[0]
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.SearchSuggestions(gone, "ゴ", "", 0, suggestNow); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	if &s.suggestions.entries[0] != built {
		t.Error("rebuilt for a cancelled request")
	}
}
