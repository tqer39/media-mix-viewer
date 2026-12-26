package library

import (
	"database/sql"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/testdb"
)

var empty = testdb.Template{Open: Open}

// Most tests begin with a copy of an empty database. It must be the one Open makes.
func TestCopiedDatabase(t *testing.T) {
	t.Parallel()
	all := func(db *sql.DB) map[string][]string {
		t.Helper()
		rows := func(q string) (out []string) {
			t.Helper()
			r, err := db.Query(q)
			if err != nil {
				t.Fatal(q, err)
			}
			defer r.Close()
			names, err := r.Columns()
			if err != nil {
				t.Fatal(err)
			}
			for r.Next() {
				row, to := make([]any, len(names)), make([]any, len(names))
				for i := range row {
					to[i] = &row[i]
				}
				if err := r.Scan(to...); err != nil {
					t.Fatal(err)
				}
				out = append(out, fmt.Sprintf("%q", row))
			}
			if err := r.Err(); err != nil {
				t.Fatal(err)
			}
			return out
		}
		found := map[string][]string{"connections": {fmt.Sprint(db.Stats().MaxOpenConnections)}}
		for _, p := range []string{"foreign_keys", "journal_mode", "synchronous", "busy_timeout", "temp_store", "user_version", "application_id", "page_size", "auto_vacuum", "encoding",
			"recursive_triggers", "defer_foreign_keys", "wal_autocheckpoint", "journal_size_limit", "locking_mode"} {
			found[p] = rows("PRAGMA " + p)
		}
		found["schema"] = rows("SELECT type,name,tbl_name,sql FROM sqlite_master ORDER BY type,name")
		found["temporary"] = rows("SELECT type,name,sql FROM sqlite_temp_master ORDER BY type,name")
		var tables []string
		r, err := db.Query("SELECT name FROM sqlite_master WHERE type='table'")
		if err != nil {
			t.Fatal(err)
		}
		for r.Next() {
			var name string
			if err := r.Scan(&name); err != nil {
				t.Fatal(err)
			}
			tables = append(tables, name)
		}
		_ = r.Close()
		for _, name := range tables {
			found["rows of "+name] = rows(`SELECT * FROM "` + name + `"`)
		}
		return found
	}
	db, err := Open(filepath.Join(t.TempDir(), "opened.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	path := filepath.Join(t.TempDir(), "copied.db")
	fresh := empty.New(t, path)
	want, got := all(db), all(fresh)
	if len(want["schema"]) < 50 || len(want["rows of tag_kinds"]) == 0 {
		t.Fatal("nothing to compare", want)
	}
	for _, what := range slices.Sorted(maps.Keys(want)) {
		if !slices.Equal(got[what], want[what]) {
			t.Errorf("%s: a copy has %q, a new one %q", what, got[what], want[what])
		}
	}
	// Opening the copy again finds nothing to change.
	_ = fresh.Close()
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if got := all(again); !maps.EqualFunc(got, want, slices.Equal) {
		t.Error("the copy was changed by the next start")
	}
}
