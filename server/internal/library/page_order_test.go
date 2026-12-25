package library

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// Reading positions, chapters, single pages and the page trash hold page
// numbers. The names are stored in the order pages have always had, also where
// lists order them differently, however a book gets in.
func TestPageOrderStays(t *testing.T) {
	names := []string{"０１０.png", "００９.png", "10.png", "５.png", "２.png", "１.png", "a.png", "B.png", "20240101000000000002.png", "20240101000000000001.png"}
	want := []string{"０１０.png", "００９.png", "10.png", "20240101000000000002.png", "20240101000000000001.png", "a.png", "B.png", "１.png", "２.png", "５.png"}
	entries := make([]testcbz.Entry, len(names))
	for i, n := range names {
		entries[i] = testcbz.Entry{Name: n, Data: testcbz.Image(t, n, 5, 5)}
	}
	s, root := setup(t)
	mount := t.TempDir()
	s.Extra = []config.Mount{{ID: "extra", Name: "Books", Path: mount, Writable: true}}
	if err := s.ConfigureMounts(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.Register(ctx, "extra", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ScanRoots(ctx, "extra", quiet, nil, false); err != nil {
		t.Fatal(err)
	}
	check := func(how, rel string) {
		t.Helper()
		rows, err := s.DB.Query(`SELECT p.name FROM pages p JOIN books b ON b.id=p.book_id WHERE b.rel_path=? ORDER BY p.idx`, rel)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var got []string
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				t.Fatal(err)
			}
			got = append(got, n)
		}
		if err := rows.Err(); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %v\n got %q\nwant %q", how, err, got, want)
		}
	}

	file := filepath.Join(root, "scanned.cbz")
	testcbz.WriteEntries(t, file, entries)
	scan(t, s)
	check("scan", "scanned.cbz")
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(file, later, later); err != nil {
		t.Fatal(err)
	}
	if res := scan(t, s); res.Updated != 1 {
		t.Fatalf("not read again: %+v", res)
	}
	check("read again", "scanned.cbz")

	testcbz.WriteEntries(t, filepath.Join(mount, "book.part"), entries)
	dir, err := os.OpenRoot(mount)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	part, err := dir.Open("book.part")
	if err != nil {
		t.Fatal(err)
	}
	defer part.Close()
	st, err := part.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Publish(ctx, dir, "extra", "book.part", "added.cbz", part, st.Size()); err != nil {
		t.Fatal(err)
	}
	check("import", "added.cbz")
}
