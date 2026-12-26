package library

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/owner"
)

// A query cut short makes database/sql open the file again, by its name. Another
// database may be there by then.
func TestReopenedDatabaseIsNoticed(t *testing.T) {
	t.Parallel()
	l := newOwnerLab(t, "a.cbz")
	c := l.copied()
	_, err := c.s.DB.Exec("CREATE TABLE only_in_the_copy(x)")
	l.ck(err)
	copied, path := "", l.s.owner.path
	l.ck(c.s.DB.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&copied))
	l.ck(c.s.DB.Close())
	l.ck(os.Rename(copied, path))
	for _, more := range []string{"-wal", "-shm"} {
		if err := os.Remove(path + more); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
	inCopy := func() (n int) {
		l.ck(l.s.DB.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='only_in_the_copy'").Scan(&n))
		return n
	}
	if inCopy() != 0 {
		t.Fatal("reads the copy before anything was cut short")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	var n int
	if err := l.s.DB.QueryRowContext(ctx, "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c) SELECT count(*) FROM c").Scan(&n); err == nil {
		t.Fatal("not cut short")
	}
	if inCopy() != 1 {
		t.Fatal("still the first database, so this shows nothing")
	}
	before := l.files()
	if err := l.edit("a.cbz", "delete"); !errors.Is(err, issueSwapped) {
		t.Fatal(err)
	}
	if err := takeOver(l.s, "x"); !errors.Is(err, issueSwapped) {
		t.Fatal(err)
	}
	if !maps.Equal(l.files(), before) {
		t.Fatal("changed files")
	}
}

// The disk of the database numbers its files anew with each mount.
func TestRenumberedDatabaseGoesOn(t *testing.T) {
	t.Parallel()
	l := newOwnerLab(t, "a.cbz")
	self := l.s.owner.self
	if self.Born == "" {
		t.Skip("this disk does not tell when a file was made")
	}
	number, err := strconv.ParseUint(self.File, 10, 64)
	l.ck(err)
	for _, place := range []string{l.root, l.imports} {
		l.ck(os.Remove(filepath.Join(place, owner.Name)))
		dir, err := os.OpenRoot(place)
		l.ck(err)
		l.ck(errors.Join(owner.Create(dir, owner.Tag{ID: owner.ID{File: strconv.FormatUint(number+1, 10), Born: self.Born}, Since: time.Now()}), dir.Close()))
	}
	l.is(PlaceUnsure, PlaceUnsure)
	l.ck(l.edit("a.cbz", "delete"))
}
