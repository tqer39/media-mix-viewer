//go:build unix

package dblock

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func mode(t *testing.T, name string) fs.FileMode {
	t.Helper()
	st, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

// Not parallel: the umask is of the whole process.
func TestNewFileIsReadableForOthers(t *testing.T) {
	db := filepath.Join(t.TempDir(), "library.db")
	old := syscall.Umask(0o077)
	l, err := Acquire(db, 0, nil)
	syscall.Umask(old)
	if err != nil {
		t.Fatal(err)
	}
	l.Release()
	if m := mode(t, db+".lock"); m != 0o644 {
		t.Fatalf("mode %o", m)
	}
	// One that is already there is the operator's.
	if err := os.Chmod(db+".lock", 0o600); err != nil {
		t.Fatal(err)
	}
	if l, err = Acquire(db, 0, nil); err != nil {
		t.Fatal(err)
	}
	l.Release()
	if m := mode(t, db+".lock"); m != 0o600 {
		t.Fatalf("changed to %o", m)
	}
}

func TestErrorsNameTheCause(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may do everything")
	}
	dir := t.TempDir()
	db := filepath.Join(dir, "library.db")
	if err := os.WriteFile(db+".lock", nil, 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(db, 0, nil); !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), "持ち主か権限") || !strings.Contains(err.Error(), db+".lock") {
		t.Fatal("unreadable file:", err)
	}
	closed := filepath.Join(dir, "closed")
	if err := os.Mkdir(closed, 0o500); err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(filepath.Join(closed, "library.db"), 0, nil); !errors.Is(err, os.ErrPermission) {
		t.Fatal("folder without write access:", err)
	}
}

// Before the first start the link leads nowhere yet. The next server, for which
// the database is there, must look for the same lock.
func TestLinkToNewDatabase(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"links", "real"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, to := range map[string]string{
		"absolute.db": filepath.Join(dir, "real", "a.db"),
		"relative.db": "../real/r.db",
		"twice.db":    "relative.db",
	} {
		link := filepath.Join(dir, "links", name)
		if err := os.Symlink(to, link); err != nil {
			t.Fatal(err)
		}
	}
	for name, file := range map[string]string{"absolute.db": "a.db", "relative.db": "r.db", "twice.db": "r.db"} {
		link, db := filepath.Join(dir, "links", name), filepath.Join(dir, "real", file)
		_ = os.Remove(db)
		first, err := Acquire(link, 0, nil)
		if err != nil {
			t.Fatal(name, err)
		}
		if err := os.WriteFile(db, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		for _, again := range []string{link, db} {
			if l, err := Acquire(again, 0, nil); !errors.Is(err, ErrBusy) {
				l.Release()
				t.Errorf("%s: a second holder by %s: %v", name, again, err)
			}
		}
		first.Release()
	}
}
