package library

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestPlaybackPositionMigration(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE playback_position(work TEXT PRIMARY KEY,track TEXT NOT NULL,seconds REAL NOT NULL);
 INSERT INTO playback_position VALUES ('mix','one',12.5);`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var revision, track string
		var seconds float64
		err = db.QueryRow("SELECT track,seconds,revision FROM playback_position WHERE work='mix'").Scan(&track, &seconds, &revision)
		db.Close()
		if err != nil || revision != "" || track != "one" || seconds != 12.5 {
			t.Fatal(err, track, seconds, revision)
		}
	}
}

func TestSinglePages(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	ctx := context.Background()
	scan(t, s)
	book := ID("book", RootLibrary, "series-a/vol 10.cbz") // 5 pages

	b, err := s.GetBook(ctx, book)
	if err != nil || b.Settings.SinglePages == nil || len(b.Settings.SinglePages) != 0 {
		t.Fatalf("default should be an empty list, not null: %+v %v", b.Settings, err)
	}
	if err := s.SaveSettings(ctx, book, SettingsChange{Shift: new(true), SinglePages: &[]int{4, 2, 4}}); err != nil {
		t.Fatal(err)
	}
	b, _ = s.GetBook(ctx, book)
	if !b.Settings.Shift || len(b.Settings.SinglePages) != 2 || b.Settings.SinglePages[0] != 2 || b.Settings.SinglePages[1] != 4 {
		t.Fatalf("saved: %+v", b.Settings)
	}
	for _, bad := range [][]int{{5}, {-1}} {
		if err := s.SaveSettings(ctx, book, SettingsChange{SinglePages: &bad}); !errors.Is(err, ErrInvalidSettings) {
			t.Errorf("%v: want invalid, got %v", bad, err)
		}
	}
	// A book without a settings row gets one; the list stays empty.
	other := ID("book", RootLibrary, "series-a/vol 2.cbz")
	if err := s.SaveSettings(ctx, other, SettingsChange{Shift: new(true)}); err != nil {
		t.Fatal(err)
	}
	if b, err = s.GetBook(ctx, other); err != nil || !b.Settings.Shift || b.Settings.SinglePages == nil || len(b.Settings.SinglePages) != 0 {
		t.Fatalf("shift only: %+v %v", b.Settings, err)
	}
	if err := s.SaveSettings(ctx, "nope", SettingsChange{Shift: new(true)}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown book: %v", err)
	}
}

// A database created before single pages and page modes gains the columns and keeps its data.
func TestMigrateAddsSettings(t *testing.T) {
	t.Parallel()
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
		var raw, landscape, portrait string
		if err := db.QueryRow(`SELECT shift, single_pages, landscape_mode, portrait_mode FROM book_settings WHERE book_id = 'b1'`).Scan(&shift, &raw, &landscape, &portrait); err != nil {
			t.Fatal(err)
		}
		if !shift || raw != "[]" || landscape != "auto" || portrait != "auto" {
			t.Fatalf("got %v %q %q %q", shift, raw, landscape, portrait)
		}
		db.Close()
	}
}

func modes(t *testing.T, s *Store, id string) [2]PageMode {
	t.Helper()
	b, err := s.GetBook(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return [2]PageMode{b.Settings.LandscapeMode, b.Settings.PortraitMode}
}

// Each part of the settings is saved on its own, so a choice made on one device never
// undoes what another device changed meanwhile.
func TestPageModesAreKeptPerBookAndShape(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	ctx := context.Background()
	scan(t, s)
	book, other := ID("book", RootLibrary, "series-a/vol 10.cbz"), ID("book", RootLibrary, "series-a/vol 2.cbz")
	save := func(c SettingsChange) {
		t.Helper()
		if err := s.SaveSettings(ctx, book, c); err != nil {
			t.Fatal(err)
		}
	}
	if got := modes(t, s, book); got != [2]PageMode{ModeAuto, ModeAuto} {
		t.Fatalf("default: %v", got)
	}
	save(SettingsChange{LandscapeMode: new(ModeSingle)})
	save(SettingsChange{PortraitMode: new(ModeDouble)})
	save(SettingsChange{Shift: new(true)})
	save(SettingsChange{Shift: new(true), SinglePages: &[]int{2}})
	if got := modes(t, s, book); got != [2]PageMode{ModeSingle, ModeDouble} {
		t.Fatalf("after other changes: %v", got)
	}
	if got := modes(t, s, other); got != [2]PageMode{ModeAuto, ModeAuto} {
		t.Fatalf("another book: %v", got)
	}
	save(SettingsChange{LandscapeMode: new(ModeAuto), PortraitMode: new(ModeAuto)})
	if b, _ := s.GetBook(ctx, book); !b.Settings.Shift || len(b.Settings.SinglePages) != 1 || modes(t, s, book) != [2]PageMode{ModeAuto, ModeAuto} {
		t.Fatalf("back to auto: %+v", b.Settings)
	}
	if err := s.SaveSettings(ctx, book, SettingsChange{Shift: new(false), PortraitMode: new(PageMode("wide"))}); !errors.Is(err, ErrInvalidSettings) {
		t.Fatalf("unknown mode: %v", err)
	}
	if b, _ := s.GetBook(ctx, book); !b.Settings.Shift {
		t.Fatal("a refused change was saved in part")
	}
	// A value written by some later version is read as auto instead of failing.
	if _, err := s.DB.Exec(`UPDATE book_settings SET landscape_mode='later' WHERE book_id=?`, book); err != nil {
		t.Fatal(err)
	}
	if got := modes(t, s, book); got[0] != ModeAuto {
		t.Fatalf("later value: %v", got)
	}
}

// Like the shift: kept while a book is away, and not carried to another path.
func TestPageModesFollowTheShift(t *testing.T) {
	t.Parallel()
	s, root := setup(t)
	ctx := context.Background()
	scan(t, s)
	loose := ID("book", RootLibrary, "loose.cbz")
	if err := s.SaveSettings(ctx, loose, SettingsChange{Shift: new(true), LandscapeMode: new(ModeSingle)}); err != nil {
		t.Fatal(err)
	}
	from, to := filepath.Join(root, "loose.cbz"), filepath.Join(root, "moved.cbz")
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	scan(t, s)
	if err := s.SaveSettings(ctx, loose, SettingsChange{LandscapeMode: new(ModeDouble)}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a book that is away: %v", err)
	}
	b, err := s.GetBook(ctx, ID("book", RootLibrary, "moved.cbz"))
	if err != nil || b.Settings.Shift || b.Settings.LandscapeMode != ModeAuto {
		t.Fatalf("moved: %+v %v", b.Settings, err)
	}
	if err := os.Rename(to, from); err != nil {
		t.Fatal(err)
	}
	scan(t, s)
	b, err = s.GetBook(ctx, loose)
	if err != nil || !b.Settings.Shift || b.Settings.LandscapeMode != ModeSingle {
		t.Fatalf("back: %+v %v", b.Settings, err)
	}
}

// The version before writes and starts on the same database without losing the choice.
func TestPageModesSurviveTheVersionBefore(t *testing.T) {
	t.Parallel()
	s, root := setup(t)
	ctx := context.Background()
	scan(t, s)
	book, other := ID("book", RootLibrary, "loose.cbz"), ID("book", RootLibrary, "series-a/vol 2.cbz")
	if err := s.SaveSettings(ctx, book, SettingsChange{PortraitMode: new(ModeDouble)}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{book, other} { // both statements as the version before has them
		if _, err := s.DB.Exec(`INSERT INTO book_settings (book_id, shift, single_pages) VALUES (?, ?, ?)
		ON CONFLICT(book_id) DO UPDATE SET shift = excluded.shift, single_pages = excluded.single_pages`, id, true, "[0]"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB.Exec(`INSERT INTO book_settings (book_id, shift) SELECT id, ? FROM visible_books WHERE id = ?
		ON CONFLICT(book_id) DO UPDATE SET shift = excluded.shift`, true, id); err != nil {
			t.Fatal(err)
		}
	}
	s.DB.Close()
	db, err := Open(filepath.Join(filepath.Dir(root), "state", "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s.DB = db
	b, err := s.GetBook(ctx, book)
	if err != nil || !b.Settings.Shift || b.Settings.PortraitMode != ModeDouble {
		t.Fatalf("%+v %v", b.Settings, err)
	}
	if got := modes(t, s, other); got != [2]PageMode{ModeAuto, ModeAuto} {
		t.Fatalf("written by the version before: %v", got)
	}
}
