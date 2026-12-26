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

// settings are what Open sets for its connection rather than in the file. A copy gets
// what Open gave the template; TestCopiedDatabase in library compares more of them.
var settings = []string{"foreign_keys", "journal_mode", "synchronous", "busy_timeout", "temp_store"}

// Template is an empty database made by Open, once for a test program.
type Template struct {
	Open func(path string) (*sql.DB, error) // library.Open, which this package cannot import
	// Reuse keeps each query prepared, for tests that repeat the same ones hundreds of
	// times: preparing them is most of their time.
	Reuse bool

	once  sync.Once
	raw   []byte
	dsn   string
	conns int
	err   error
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
		err = m.look(db)
		err = errors.Join(err, db.Close()) // moves all of the log into the file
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

func (m *Template) look(db *sql.DB) error {
	m.conns = db.Stats().MaxOpenConnections
	sep := "?"
	for _, name := range settings {
		var value string
		if err := db.QueryRow("PRAGMA " + name).Scan(&value); err != nil {
			return err
		}
		m.dsn += sep + "_pragma=" + name + "(" + value + ")"
		sep = "&"
	}
	return nil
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
	db, err := sql.Open(name, "file:"+filepath.ToSlash(path)+m.dsn)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(m.conns)
	t.Cleanup(func() { _ = db.Close() })
	return db
}
