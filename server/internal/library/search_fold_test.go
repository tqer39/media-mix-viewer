package library

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// The search finds the same spellings as the suggestions. All names are invented.
func TestSearchIgnoresSpelling(t *testing.T) {
	t.Parallel()
	s, root := searchSuggestSetup(t)
	ctx := context.Background()
	if err := s.SetAliases(ctx, groupID(t, s, "ゴハン"), []string{"ショクジ"}); err != nil {
		t.Fatal(err)
	}
	count := func(f Filter) (int, int) {
		t.Helper()
		books, err := s.searchBooksAll(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		series, err := s.searchSeriesAll(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		return len(books), len(series)
	}
	// Every field: display title, series title, people, facets, tags, aliases.
	for _, tc := range []struct {
		target        string
		spellings     []string
		books, series int
	}{
		{"", []string{"ゴブリン", "ごぶりん", "ｺﾞﾌﾞﾘﾝ", "コ゛フ゛リン"}, 2, 1},
		{"title", []string{"ゴブリン", "ごぶりん", "ｺﾞﾌﾞﾘﾝ"}, 2, 1},
		{"title", []string{"五月のゴ", "五月のご"}, 1, 1},
		{"author", []string{"ゴトウ", "ごとう", "ｺﾞﾄｳ"}, 2, 1},
		{"circle", []string{"ゴマ", "ごま"}, 2, 1},
		{"genre", []string{"ゴシック", "ごしっく"}, 2, 1},
		{"label", []string{"ゴシック文庫", "ごしっく文庫"}, 2, 1},
		{"character", []string{"ゴンタ", "ごんた"}, 2, 1},
		{"original", []string{"ゴング", "ごんぐ"}, 2, 1},
		{"publisher", []string{"ゴム出版", "ごむ"}, 2, 1},
		{"", []string{"ゴム出版", "ごむ出"}, 2, 1},
		{"title", []string{"ゴム出版"}, 0, 0},
		{"tag", []string{"ゴム出版"}, 0, 0},
		{"tag", []string{"ゴハン", "ごはん", "ショクジ", "しょくじ"}, 2, 1},
		{"", []string{"コブリン", "%", "_", "コ_リン"}, 0, 0},
	} {
		for _, q := range tc.spellings {
			if b, n := count(Filter{Q: q, Target: tc.target}); b != tc.books || n != tc.series {
				t.Errorf("%q in %q: %d books and %d series, want %d and %d", q, tc.target, b, n, tc.books, tc.series)
			}
		}
	}
	// People set by hand on the series reach its books.
	id := bookByPath(t, s, "ゴブリン食堂/a.cbz").SeriesID
	if _, err := s.EditMetadata(ctx, id, MetaEdit{Authors: &[]string{"シリーズ作者"}}); err != nil {
		t.Fatal(err)
	}
	if b, n := count(Filter{Q: "しりーず作者"}); b != 2 || n != 1 {
		t.Error("series author:", b, n)
	}
	// Whatever was found before still is: here the mark is a character of its own.
	testcbz.Write(t, filepath.Join(root, "コ\u3099ースト ABC", "1.cbz"), testcbz.Mixed()[:1])
	scan(t, s)
	refresh(t, s)
	for _, q := range []string{"コ", "コ\u3099ース", "abc", "ゴースト", "ごーすと ａｂｃ"} {
		if b, n := count(Filter{Q: q, Target: "title"}); b > 1 || n != 1 {
			t.Errorf("%q: %d books and %d series", q, b, n)
		}
	}
}

// Everything offered as a name is found by searching for that name.
func TestSuggestionsAreFoundBySearch(t *testing.T) {
	t.Parallel()
	s, _ := searchSuggestSetup(t)
	for _, v := range suggested(t, s, "ご", "", suggestNow) {
		books, err := s.searchBooksAll(context.Background(), Filter{Q: foldName(v.Name)})
		if err != nil || len(books) < v.Books {
			t.Error(v, len(books), err)
		}
	}
}
