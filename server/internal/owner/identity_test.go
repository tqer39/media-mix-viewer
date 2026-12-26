package owner

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestCompare(t *testing.T) {
	for _, c := range []struct {
		name           string
		a, b           ID
		linux, windows Match
	}{
		{"same", ID{"7", "1.5"}, ID{"7", "1.5"}, Own, Own},
		{"copy", ID{"7", "1.5"}, ID{"8", "2.5"}, Other, Other},
		{"number used again", ID{"7", "1.5"}, ID{"7", "2.5"}, Other, Other},
		{"time copied, or files numbered anew", ID{"7", "1.5"}, ID{"8", "1.5"}, Unsure, Other},
		{"no time, same number", ID{"7", ""}, ID{"7", ""}, Unsure, Unsure},
		{"no time, other number", ID{"7", ""}, ID{"8", ""}, Other, Other},
		{"time no longer known", ID{"7", "1.5"}, ID{"7", ""}, Other, Other},
		{"nothing known", ID{}, ID{}, Other, Other},
	} {
		for _, swap := range []bool{false, true} {
			a, b := c.a, c.b
			if swap {
				a, b = b, a
			}
			if got := compare(a, b, true); got != c.linux {
				t.Errorf("%s on Linux: %d", c.name, got)
			}
			if got := compare(a, b, false); got != c.windows {
				t.Errorf("%s elsewhere: %d", c.name, got)
			}
		}
	}
}

func identify(t *testing.T, path string) ID {
	t.Helper()
	id, err := Identify(path)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestIdentityOfRealFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "library.db")
	db, err := sql.Open("sqlite", path)
	must(t, err)
	_, err = db.Exec("CREATE TABLE t(x); INSERT INTO t VALUES(1)")
	must(t, err)
	first := identify(t, path)
	same := Own
	if first.Born == "" {
		// Without it no copy that got the number of a deleted file is noticed.
		if runtime.GOOS == "linux" || runtime.GOOS == "windows" {
			t.Fatal("no time of creation: a fault, or a disk not fit for this test")
		}
		t.Log("no time of creation here")
		same = Unsure
	}
	check := func(what string, id ID, want Match) {
		t.Helper()
		if got := Compare(first, id); got != want {
			t.Errorf("%s: %d, want %d (%v, %v)", what, got, want, first, id)
		}
	}
	_, err = db.Exec("DELETE FROM t; VACUUM")
	must(t, err)
	check("after VACUUM", identify(t, path), same)
	must(t, db.Close())
	raw, err := os.ReadFile(path)
	must(t, err)
	copied := filepath.Join(dir, "copy.db")
	must(t, os.WriteFile(copied, raw, 0o600)) //nolint:gosec // in the folder of this test
	check("a copy", identify(t, copied), Other)

	link := filepath.Join(dir, "link.db")
	if err := os.Symlink(path, link); err != nil {
		t.Log("no links here:", err)
	} else {
		check("a link to it", identify(t, link), same)
	}
	moved := filepath.Join(dir, "moved.db")
	must(t, os.Rename(path, moved))
	check("moved", identify(t, moved), same)
	if _, err := Identify(path); !errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), "library.db") {
		t.Errorf("a missing file: %v", err)
	}
	// A backup put back in its place may get the number of the deleted file.
	must(t, os.Remove(moved))
	must(t, os.WriteFile(moved, raw, 0o600)) //nolint:gosec // in the folder of this test
	if first.Born != "" {
		check("deleted and put back", identify(t, moved), Other)
	}
}
