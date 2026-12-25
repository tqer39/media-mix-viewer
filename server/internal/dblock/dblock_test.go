package dblock

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOneHolder(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "state", "library.db")
	first, err := Acquire(db, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(db); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("touched the database:", err)
	}
	if err := os.WriteFile(db, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	spellings := []string{db, filepath.Join("state", "library.db"), filepath.Join("state", "..", "state", "library.db")}
	for from, to := range map[string]string{"folder": "state", "link.db": db} {
		if err := os.Symlink(to, from); err != nil {
			t.Log("no links here:", err)
			continue
		}
		if from == "folder" {
			from = filepath.Join(from, "library.db")
		}
		spellings = append(spellings, from)
	}
	for _, name := range spellings {
		if l, err := Acquire(name, 0, nil); !errors.Is(err, ErrBusy) {
			l.Release()
			t.Errorf("a second holder by %s: %v", name, err)
		}
	}
	// A copy elsewhere is another database.
	other, err := Acquire(filepath.Join(dir, "copy", "library.db"), 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	other.Release()

	calls := 0
	next, err := Acquire(db, time.Minute, func() { calls++; time.AfterFunc(200*time.Millisecond, first.Release) })
	if err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	next.Release()
}

func TestFileLeftBehind(t *testing.T) {
	db := filepath.Join(t.TempDir(), "library.db")
	// Of another user: it can be read but not written.
	if err := os.WriteFile(db+".lock", nil, 0o400); err != nil {
		t.Fatal(err)
	}
	l, err := Acquire(db, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	if _, err := Acquire(db, 0, nil); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
}
