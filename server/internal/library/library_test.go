package library

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

func setup(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "lib")
	testcbz.Write(t, filepath.Join(root, "series-a", "vol 10.cbz"), testcbz.Mixed())
	testcbz.Write(t, filepath.Join(root, "series-a", "vol 2.cbz"), testcbz.Mixed()[:2])
	testcbz.Write(t, filepath.Join(root, "loose.cbz"), testcbz.Mixed()[:1])
	if err := os.WriteFile(filepath.Join(root, "series-a", "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := Open(filepath.Join(dir, "state", "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &Store{DB: db, Root: root}, root
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func scan(t *testing.T, s *Store) ScanResult {
	t.Helper()
	res, err := Scan(context.Background(), s.DB, s.Root, quiet)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestScanAndQuery(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()
	if res := scan(t, s); res.Added != 3 || res.Failed != 0 {
		t.Fatalf("first scan: %+v", res)
	}
	if res := scan(t, s); res.Unchanged != 3 || res.Added != 0 {
		t.Fatalf("second scan should skip unchanged: %+v", res)
	}

	series, _, err := s.ListSeries(ctx, Window{})
	if err != nil || len(series) != 2 {
		t.Fatalf("series: %v %+v", err, series)
	}
	var a SeriesSummary
	for _, x := range series {
		if x.Title == "series-a" {
			a = x
		}
	}
	if a.BookCount != 2 {
		t.Fatalf("series-a: %+v", a)
	}
	detail, err := s.GetSeries(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Books[0].Title != "vol 2" || detail.Books[1].Title != "vol 10" {
		t.Fatalf("books not in natural order: %+v", detail.Books)
	}

	book, err := s.GetBook(ctx, detail.Books[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	if book.PageCount != 5 || len(book.Pages) != 5 {
		t.Fatalf("pages: %+v", book)
	}
	// Natural order: 1, 2, 3 (landscape), 4, 10.
	if p := book.Pages[2]; p.Width != testcbz.LandscapeW || p.Height != testcbz.LandscapeH {
		t.Fatalf("landscape page dims: %+v", p)
	}
	if p := book.Pages[0]; p.Width != testcbz.PortraitW || p.Height != testcbz.PortraitH {
		t.Fatalf("portrait page dims: %+v", p)
	}
	abs, rel, name, err := s.OpenPage(ctx, book.ID, 4)
	if err == nil {
		defer abs.Close()
	}
	if err != nil || name != "10.jpg" || filepath.Base(abs.Name()) != "vol 10.cbz" || rel != "series-a/vol 10.cbz" {
		t.Fatalf("page path: %v %s %v", abs, name, err)
	}
	if _, _, _, err := s.OpenPage(ctx, book.ID, 5); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestProgressSettingsAndContinue(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()
	scan(t, s)
	series, _, _ := s.ListSeries(ctx, Window{})
	id := series[len(series)-1].CoverBookID

	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := s.SaveProgress(ctx, id, 1, false, t0); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveProgress(ctx, id, 99, false, t0); !errors.Is(err, ErrPageOutOfRange) {
		t.Fatalf("want out of range, got %v", err)
	}
	if err := s.SaveProgress(ctx, "nope", 0, false, t0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want not found, got %v", err)
	}
	items, err := s.ListContinue(ctx, 10)
	if err != nil || len(items) != 1 || items[0].Progress.Page != 1 || items[0].Book.ID != id {
		t.Fatalf("continue: %v %+v", err, items)
	}
	if err := s.SaveProgress(ctx, id, 1, true, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if items, _ := s.ListContinue(ctx, 10); len(items) != 0 {
		t.Fatalf("completed book should leave continue list: %+v", items)
	}

	if err := s.SaveSettings(ctx, id, SettingsChange{Shift: new(true)}); err != nil {
		t.Fatal(err)
	}
	b, err := s.GetBook(ctx, id)
	if err != nil || !b.Settings.Shift || b.Progress == nil || !b.Progress.Completed {
		t.Fatalf("book: %v %+v", err, b)
	}
}

func TestRemovedBooksAndKeptProgress(t *testing.T) {
	s, root := setup(t)
	ctx := context.Background()
	scan(t, s)
	loose := ID("book", RootLibrary, "loose.cbz")
	if err := s.SaveProgress(ctx, loose, 0, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "loose.cbz")); err != nil {
		t.Fatal(err)
	}
	if res := scan(t, s); res.Removed != 1 {
		t.Fatalf("removed: %+v", res)
	}
	if series, _, _ := s.ListSeries(ctx, Window{}); len(series) != 1 {
		t.Fatalf("empty series should go: %+v", series)
	}
	if _, err := s.GetBook(ctx, loose); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want not found, got %v", err)
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM progress WHERE book_id = ?`, loose).Scan(&n); err != nil || n != 1 {
		t.Fatalf("progress should survive removal: %d %v", n, err)
	}
	// Coming back restores the same ID.
	testcbz.Write(t, filepath.Join(root, "loose.cbz"), testcbz.Mixed()[:1])
	scan(t, s)
	b, err := s.GetBook(ctx, loose)
	if err != nil || b.Progress == nil {
		t.Fatalf("book back with progress: %v %+v", err, b)
	}
}

func TestSeriesReadingBeyondContinueLimit(t *testing.T) {
	s, root := setup(t)
	ctx := context.Background()
	if err := os.Remove(filepath.Join(root, "loose.cbz")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 21; i++ {
		testcbz.Write(t, filepath.Join(root, fmt.Sprintf("Demo%02d", i), "vol.cbz"), testcbz.Mixed()[:2])
	}
	scan(t, s)
	page, _, err := s.ListSeries(ctx, Window{Limit: 21})
	if err != nil || len(page) != 21 {
		t.Fatalf("page: %v %d", err, len(page))
	}
	for i, x := range page {
		if err := s.SaveProgress(ctx, x.CoverBookID, 1, false, time.Unix(int64(i), 0)); err != nil {
			t.Fatal(err)
		}
	}
	shelf, err := s.ListContinue(ctx, 20)
	if err != nil || len(shelf) != 20 || shelf[19].Book.ID != page[1].CoverBookID {
		t.Fatalf("shelf: %v %d", err, len(shelf))
	}
	first, _, err := s.ListSeries(ctx, Window{Limit: 1})
	if err != nil || len(first) != 1 {
		t.Fatalf("first: %v", err)
	}
	got := first[0].Reading
	if got == nil || got.ID != page[0].CoverBookID || got.Progress.Page != 1 || got.PageCount != 2 {
		t.Fatalf("reading: %+v", got)
	}
	if err := s.SaveProgress(ctx, got.ID, 1, true, time.Unix(25, 0)); err != nil {
		t.Fatal(err)
	}
	first, _, err = s.ListSeries(ctx, Window{Limit: 1})
	if err != nil || len(first) != 1 || first[0].Reading != nil {
		t.Fatalf("completed: %v %+v", err, first)
	}
}
