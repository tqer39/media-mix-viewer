// Package library keeps the catalogue of books in SQLite: what the scanner found,
// page dimensions, per-book reader settings and reading progress.
//
// The original library keeps its stable root ID across configuration changes.
package library

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"

	"database/sql/driver"
	"path"
	"strings"

	"modernc.org/sqlite" // cgo-free SQLite driver

	"github.com/tqer39/media-mix-viewer/server/internal/archive"
)

// public_name(title) is the last component of a series folder, the only part
// of a path that viewers may see (like linked works). The root stays "/".
// NATSORT is archive.NaturalCompare, the order of every list: digits by value
// ("2" before "10"), letters without case, and only identical names are equal.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("public_name", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		s, _ := args[0].(string)
		return PublicName(s), nil
	})
	sqlite.MustRegisterCollationUtf8("NATSORT", archive.NaturalCompare)
}

// PublicName returns the last component of a slash-separated path.
func PublicName(p string) string {
	p = strings.Trim(strings.ReplaceAll(p, "\\", "/"), "/")
	if p == "" {
		return "/"
	}
	return path.Base(p)
}

// RootLibrary is the read-only library folder.
const RootLibrary = "library"

const schema = frequencySchema + `
CREATE TABLE IF NOT EXISTS adopted_books (
 book TEXT PRIMARY KEY, root TEXT NOT NULL, rel TEXT NOT NULL, UNIQUE(root,rel)
);
CREATE TABLE IF NOT EXISTS page_trash (
 seq INTEGER PRIMARY KEY, book TEXT NOT NULL, token TEXT NOT NULL UNIQUE,
 before_hash TEXT NOT NULL, after_hash TEXT NOT NULL, first_idx INTEGER NOT NULL,
 last_idx INTEGER NOT NULL, snapshot TEXT NOT NULL, edited TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS trash_book ON page_trash(book,seq);
CREATE TABLE IF NOT EXISTS page_backup (
 token TEXT PRIMARY KEY, directory_id TEXT NOT NULL, file_id TEXT NOT NULL, unlinking INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS page_empty (
 book TEXT PRIMARY KEY, version TEXT NOT NULL, done INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS page_discard (
 token TEXT PRIMARY KEY, book TEXT NOT NULL, digest TEXT NOT NULL, directory_id TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS page_revisions (book TEXT PRIMARY KEY, revision TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS page_swap (
 book TEXT PRIMARY KEY, witness TEXT NOT NULL, old_id TEXT NOT NULL, new_id TEXT NOT NULL, committed INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS pending_publications (
 root TEXT PRIMARY KEY, directory_id TEXT NOT NULL, file_id TEXT NOT NULL,
 part TEXT NOT NULL, target TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS mount_identity (id TEXT PRIMARY KEY, identity TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS mounts (
  id TEXT PRIMARY KEY,
  configured INTEGER NOT NULL,
  enabled INTEGER NOT NULL
);
INSERT OR IGNORE INTO mounts VALUES ('library',1,1);
CREATE VIEW IF NOT EXISTS visible_books AS
 SELECT * FROM books WHERE root IN (SELECT id FROM mounts WHERE configured AND enabled);
CREATE VIEW IF NOT EXISTS visible_series AS
 SELECT * FROM series WHERE root IN (SELECT id FROM mounts WHERE configured AND enabled);
CREATE TABLE IF NOT EXISTS series (
  id       TEXT PRIMARY KEY,
  root     TEXT NOT NULL,
  rel_path TEXT NOT NULL,
  title    TEXT NOT NULL,
  UNIQUE (root, rel_path)
);
CREATE TABLE IF NOT EXISTS books (
  id         TEXT PRIMARY KEY,
  series_id  TEXT NOT NULL REFERENCES series(id) ON DELETE CASCADE,
  root       TEXT NOT NULL,
  rel_path   TEXT NOT NULL,
  title      TEXT NOT NULL,
  size       INTEGER NOT NULL,
  mtime_ns   INTEGER NOT NULL,
  page_count INTEGER NOT NULL,
  UNIQUE (root, rel_path)
);
CREATE INDEX IF NOT EXISTS books_series ON books(series_id);
CREATE TABLE IF NOT EXISTS pages (
  book_id TEXT NOT NULL REFERENCES books(id) ON DELETE CASCADE,
  idx     INTEGER NOT NULL,
  name    TEXT NOT NULL,
  width   INTEGER NOT NULL,
  height  INTEGER NOT NULL,
  PRIMARY KEY (book_id, idx)
);
-- Settings and progress are keyed by book ID without a foreign key on purpose: a
-- book that disappears for a while (unmounted share, file being replaced) keeps its
-- position when it comes back with the same path.
CREATE TABLE IF NOT EXISTS book_settings (
  book_id TEXT PRIMARY KEY,
  shift   INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS progress (
  book_id    TEXT PRIMARY KEY,
  page       INTEGER NOT NULL,
  completed  INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL
);
`

// listIndexes serve paged lists in their sort order. IF NOT EXISTS lets existing
// databases gain them on the next start.
const listIndexes = `
CREATE INDEX IF NOT EXISTS series_title ON series(title, id);
CREATE INDEX IF NOT EXISTS books_series_path ON books(series_id, rel_path);
`

// tagIndexes find a tag by name and the end of its list, both once per tag of
// every recomputed book. migrateTags rebuilds library_groups, so they come after.
const tagIndexes = `
CREATE INDEX IF NOT EXISTS group_members_order ON group_members(group_id, position);
CREATE INDEX IF NOT EXISTS library_groups_name ON library_groups(kind, tag_kind, name COLLATE NOCASE);
`

// Open opens (creating if needed) the database at path and applies the schema.
func Open(path string) (*sql.DB, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=busy_timeout(5000)" +
		// Keep SQLite's temporary tables in memory so nothing is written to the OS
		// temp folder; all server data stays under the configured folders.
		"&_pragma=temp_store(MEMORY)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite allows one writer; a single connection avoids SQLITE_BUSY between our own
	// goroutines and is plenty for a single-user viewer.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema + pageOrderSchema + segmentSchema + groupSchema + playbackSchema + linkSchema + metaSchema + tagSchema + shelfSchema + listIndexes); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := migrateMeta(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := migrateTags(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate tags: %w", err)
	}
	if _, err := db.Exec(tagIndexes); err != nil {
		db.Close()
		return nil, fmt.Errorf("index tags: %w", err)
	}
	if _, err := migrateFanza(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate FANZA numbers: %w", err)
	}
	if _, err := migrateTagFields(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate tag fields: %w", err)
	}
	// Last: its triggers name columns that the steps above add.
	if _, err := db.Exec(bulkWatch); err != nil {
		db.Close()
		return nil, fmt.Errorf("watch bulk edits: %w", err)
	}
	return db, nil
}

// migrate adds columns introduced after a database was first created. Each step
// checks first, so running it again is harmless.
func migrate(db *sql.DB) error {
	for _, add := range []struct{ table, column, definition string }{
		{"playback_position", "revision", "TEXT NOT NULL DEFAULT ''"},
		// JSON array of zero-based page indices always shown alone.
		{"book_settings", "single_pages", "TEXT NOT NULL DEFAULT '[]'"},
		// A PageMode for each shape of window.
		{"book_settings", "landscape_mode", "TEXT NOT NULL DEFAULT 'auto'"},
		{"book_settings", "portrait_mode", "TEXT NOT NULL DEFAULT 'auto'"},
	} {
		has, err := hasColumn(db, add.table, add.column)
		if err != nil {
			return err
		}
		if has {
			continue
		}
		if _, err := db.Exec("ALTER TABLE " + add.table + " ADD COLUMN " + add.column + " " + add.definition); err != nil {
			return err
		}
	}
	return nil
}

func hasColumn(db *sql.DB, table, column string) (bool, error) {
	rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// ID derives a stable identifier from a root and a slash-separated relative path.
func ID(kind, root, relPath string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + root + "\x00" + relPath))
	return hex.EncodeToString(sum[:8])
}
