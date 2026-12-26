package library

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestSlice(t *testing.T) {
	t.Parallel()
	list := []int{1, 2, 3, 4, 5}
	for _, c := range []struct {
		w    Window
		want []int
	}{
		{Window{}, list},
		{Window{Offset: 1, Limit: 2}, []int{2, 3}},
		{Window{Offset: 4, Limit: 9}, []int{5}},
		{Window{Offset: 9, Limit: 1}, []int{}},
	} {
		if got := Slice(list, c.w); !slices.Equal(got, c.want) || got == nil {
			t.Errorf("%+v: %v", c.w, got)
		}
	}
}

// A database from before paging gains the list indexes on the next start, and
// opening it again changes nothing.
func TestListIndexesMigrateExistingDatabase(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP INDEX series_title; DROP INDEX books_series_path"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	for range 2 {
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name IN ('series_title','books_series_path')`).Scan(&n); err != nil || n != 2 {
			t.Fatalf("indexes: %d %v", n, err)
		}
		db.Close()
	}
}
