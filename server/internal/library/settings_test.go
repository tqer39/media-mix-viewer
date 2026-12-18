package library

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestSinglePages(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()
	scan(t, s)
	book := ID("book", RootLibrary, "series-a/vol 10.cbz") // 5 pages

	b, err := s.GetBook(ctx, book)
	if err != nil || b.Settings.SinglePages == nil || len(b.Settings.SinglePages) != 0 {
		t.Fatalf("default should be an empty list, not null: %+v %v", b.Settings, err)
	}
	if err := s.SaveSettings(ctx, book, BookSettings{Shift: true, SinglePages: []int{4, 2, 4}}); err != nil {
		t.Fatal(err)
	}
	b, _ = s.GetBook(ctx, book)
	if !b.Settings.Shift || len(b.Settings.SinglePages) != 2 || b.Settings.SinglePages[0] != 2 || b.Settings.SinglePages[1] != 4 {
		t.Fatalf("saved: %+v", b.Settings)
	}
	for _, bad := range [][]int{{5}, {-1}} {
		if err := s.SaveSettings(ctx, book, BookSettings{SinglePages: bad}); !errors.Is(err, ErrInvalidSettings) {
			t.Errorf("%v: want invalid, got %v", bad, err)
		}
	}
	if err := s.SaveSettings(ctx, "nope", BookSettings{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown book: %v", err)
	}
}

// A database created before single pages existed gains the column and keeps its data.
func TestMigrateAddsSinglePages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE book_settings (book_id TEXT PRIMARY KEY, shift INTEGER NOT NULL DEFAULT 0);
		INSERT INTO book_settings VALUES ('b1', 1);`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // opening twice must not fail
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var shift bool
		var raw string
		if err := db.QueryRow(`SELECT shift, single_pages FROM book_settings WHERE book_id = 'b1'`).Scan(&shift, &raw); err != nil {
			t.Fatal(err)
		}
		if !shift || raw != "[]" {
			t.Fatalf("got %v %q", shift, raw)
		}
		db.Close()
	}
}
