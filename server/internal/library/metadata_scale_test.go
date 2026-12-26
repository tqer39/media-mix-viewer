package library

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// TestMetadataScale measures automatic metadata on a generated library of
// MMV_META_SCALE books (for example 7500). All names are generated. It is
// skipped unless the variable is set:
//
//	MMV_META_SCALE=7500 go test -tags nodynamic -run MetadataScale -v ./internal/library/
func TestMetadataScale(t *testing.T) {
	t.Parallel()
	n, _ := strconv.Atoi(os.Getenv("MMV_META_SCALE"))
	if n <= 0 {
		t.Skip("set MMV_META_SCALE to run")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "lib")
	page := []testcbz.Entry{{Name: "1.png", Data: testcbz.Image(t, "1.png", 8, 12)}}
	for i := range n {
		var rel string
		entries := page
		switch i % 3 {
		case 0: // Category/Author/Title/Volume
			rel = fmt.Sprintf("商業/作者%03d/題名%04d/第%d巻.cbz", i%300, i/10, i%10+1)
		case 1: // flat doujin folder
			rel = fmt.Sprintf("同人/(催し%d) [サークル%03d (作者%03d)] 作品%05d [DL版].cbz", i%50, i%200, i%300, i)
		default: // ComicInfo.xml
			rel = fmt.Sprintf("雑多/本%05d.cbz", i)
			entries = append(entries[:1:1], testcbz.Entry{Name: "ComicInfo.xml", Data: []byte(fmt.Sprintf(
				`<ComicInfo><Title>情報%05d</Title><Writer>作者%03d</Writer><Tags>分類%d</Tags></ComicInfo>`, i, i%300, i%40))})
		}
		testcbz.WriteEntries(t, filepath.Join(root, filepath.FromSlash(rel)), entries)
	}
	db, err := Open(filepath.Join(dir, "state", "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	layouts, _ := metadata.ParseLayouts("-/author/title")
	s := &Store{DB: db, Root: root, Layouts: layouts}
	ctx := context.Background()
	start := time.Now()
	scan(t, s)
	t.Logf("initial scan of %d books: %v", n, time.Since(start))

	// Simulate a database from before this feature.
	if _, err := db.Exec(`DELETE FROM work_meta; DELETE FROM work_people; DELETE FROM group_members`); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	works, err := s.RefreshMetadata(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("names and folders for %d works (database only): %v", works, time.Since(start))

	start = time.Now()
	r := s.NewComicInfoReader()
	defer r.Close()
	read := 0
	for more := true; more; {
		var done int
		if done, _, more, err = r.Next(ctx, 50); err != nil {
			t.Fatal(err)
		}
		read += done
	}
	t.Logf("ComicInfo.xml of %d books in batches of 50: %v", read, time.Since(start))
	start = time.Now()
	if works, err = s.RefreshMetadata(ctx); err != nil {
		t.Fatal(works, err)
	}
	t.Logf("applying them to %d works (the job refreshes after each batch): %v", works, time.Since(start))

	start = time.Now()
	if works, err = s.RefreshMetadata(ctx); err != nil || works != 0 {
		t.Fatal(works, err)
	}
	t.Logf("refresh with nothing stale: %v", time.Since(start))

	for _, f := range []Filter{{}, {Q: "作品01"}, {Q: "作者00", Target: "author"}, {Author: "作者007"}, {Sort: "author", Desc: true}} {
		start = time.Now()
		series, err := s.searchSeriesAll(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		mid := time.Since(start)
		start = time.Now()
		books, err := s.searchBooksAll(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("filter %+v: %d series in %v, %d books in %v", f, len(series), mid, len(books), time.Since(start))
	}
	for _, q := range []string{"作", "作", "第1", "ない"} { // the first builds the list
		start = time.Now()
		list, err := s.SearchSuggestions(ctx, q, "", 0, start)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%d search suggestions from %d names in %v", len(list), len(s.suggestions.entries), time.Since(start))
	}
	start = time.Now()
	people, err := s.People(ctx, "author", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d authors with counts: %v", len(people), time.Since(start))

	// Suggested tags: 1000 more tags, each book carrying a few of them.
	rows, err := db.Query(`SELECT id FROM books ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var books []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		books = append(books, id)
	}
	rows.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := range 1000 {
		if _, err := tx.Exec(`INSERT INTO library_groups(id,kind,name,tag_kind) VALUES (?,'tag',?,?)`,
			fmt.Sprintf("x%04d", i), fmt.Sprintf("話題%04d", i), []string{"content", "character", "original"}[i%3]); err != nil {
			t.Fatal(err)
		}
	}
	for i, b := range books {
		for k := range 4 {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO group_members(group_id,book_id,position,origin) VALUES (?,?,0,'manual')`,
				fmt.Sprintf("x%04d", (i*7+k*131)%1000), b); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var worst time.Duration
	for _, b := range []string{books[0], books[len(books)/3], books[len(books)/2], books[len(books)-1]} {
		start = time.Now()
		got, err := s.SuggestTags(ctx, b, "")
		if err != nil {
			t.Fatal(err)
		}
		if d := time.Since(start); d > worst {
			worst = d
		}
		t.Logf("suggestions for one book: %d candidates in %v", len(got.Open), time.Since(start))
	}
	t.Logf("slowest suggestion request: %v", worst)
}
