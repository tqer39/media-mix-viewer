package testdb

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"

	_ "modernc.org/sqlite"
)

// A SELECT kept prepared answers as a new one: with other arguments, after writes and
// changes of the schema, and while rows of the same one are open.
func TestReusedSelects(t *testing.T) {
	t.Parallel()
	m := Template{Reuse: true, Open: func(path string) (*sql.DB, error) {
		db, err := sql.Open("sqlite", path)
		if err == nil {
			_, err = db.Exec("CREATE TABLE a(n)")
		}
		return db, err
	}}
	db := m.New(t, filepath.Join(t.TempDir(), "x.db"))
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	read := func(over int, want ...string) {
		t.Helper()
		rows, err := db.Query("SELECT * FROM v WHERE n>? ORDER BY n", over)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		names, _ := rows.Columns()
		got := names
		for rows.Next() {
			row, to := make([]string, len(names)), make([]any, len(names))
			for i := range row {
				to[i] = &row[i]
			}
			if err := rows.Scan(to...); err != nil {
				t.Fatal(err)
			}
			got = append(got, row...)
		}
		if err := rows.Err(); err != nil || !slices.Equal(got, want) {
			t.Error(got, want, err)
		}
	}
	exec(`INSERT INTO a VALUES(1),(2); CREATE VIEW v AS SELECT n FROM a`)
	read(0, "n", "1", "2")
	read(1, "n", "2")
	exec(`INSERT INTO a VALUES(3)`)
	read(1, "n", "2", "3")
	exec(`DROP VIEW v; CREATE VIEW v AS SELECT n, n*10 AS m FROM a WHERE n<>2`)
	read(0, "n", "m", "1", "10", "3", "30")

	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	const one = "SELECT n FROM a ORDER BY n"
	outer, err := tx.Query(one)
	if err != nil {
		t.Fatal(err)
	}
	defer outer.Close()
	for want := 1; outer.Next(); want++ {
		var n, first int
		if err := outer.Scan(&n); err != nil {
			t.Fatal(err)
		}
		if err := tx.QueryRow(one).Scan(&first); err != nil || first != 1 || n != want {
			t.Fatal(first, n, want, err)
		}
	}
}
