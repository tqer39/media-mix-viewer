// Package testdb gives tests an empty database without building it anew each time:
// under the race detector the schema alone takes a third of a second.
package testdb

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// dsn has the settings of library.Open. TestCopiedDatabase in library compares the two.
const dsn = "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=busy_timeout(5000)&_pragma=temp_store(MEMORY)"

// Template is an empty database made by Open, once for a test program.
type Template struct {
	Open func(path string) (*sql.DB, error) // library.Open, which this package cannot import
	// Reuse keeps each query prepared, for tests that repeat the same ones hundreds of
	// times: preparing them is most of their time.
	Reuse bool

	once sync.Once
	raw  []byte
	err  error
}

func (m *Template) make() {
	dir, err := os.MkdirTemp("", "testdb")
	if err != nil {
		m.err = err
		return
	}
	path := filepath.Join(dir, "empty.db")
	db, err := m.Open(path)
	if err == nil {
		err = db.Close() // moves all of the log into the file
	}
	if err == nil {
		if _, e := os.Stat(path + "-wal"); !errors.Is(e, os.ErrNotExist) {
			err = errors.New("the empty database still has a log")
		}
	}
	if err == nil {
		m.raw, err = os.ReadFile(path) //nolint:gosec // G304: made above
	}
	m.err = errors.Join(err, os.RemoveAll(dir))
}

// New makes an empty database at path, as Open does for a file that is not there, and
// closes it after the test. A file that is there needs Open itself: it is what migrates.
func (m *Template) New(t testing.TB, path string) *sql.DB {
	t.Helper()
	if m.once.Do(m.make); m.err != nil {
		t.Fatal(m.err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644) //nolint:gosec // G302, G304: as SQLite makes it, where a test says
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Write(m.raw)
	if err := errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
	name := "sqlite"
	if m.Reuse {
		if name = "sqlite-reusing"; registerReusing() != nil {
			t.Fatal(registerReusing())
		}
	}
	db, err := sql.Open(name, "file:"+filepath.ToSlash(path)+dsn)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}
