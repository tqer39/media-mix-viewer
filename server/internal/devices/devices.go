// Package devices keeps the list of devices that have a token of their own, so
// that one of them can be cut off without connecting all others again.
//
// The list lives in a folder of its own, apart from the library's database: going
// back to an earlier library must not bring a revoked device back. Whenever the
// list cannot be trusted, only these tokens stop working. The shared tokens of the
// environment never depend on this package.
package devices

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/tqer39/media-mix-viewer/server/internal/dblock"

	_ "modernc.org/sqlite" // database/sql driver
)

const (
	// Prefix tells these tokens from the shared ones.
	Prefix = "mmvd_"
	// Limit is how many devices may be connected at once.
	Limit = 50
	// Unused is how long a new token waits for its first use.
	Unused = 10 * time.Minute
	// MaxName is the longest name, in characters.
	MaxName = 40

	fileName = "devices.db"
	// format changes only with the shape of the table. A server that does not know
	// the number leaves the file alone.
	format      = 1
	application = 0x6d6d7664 // "mmvd"
	schema      = `CREATE TABLE devices (
	id TEXT PRIMARY KEY,
	hash TEXT NOT NULL,
	name TEXT NOT NULL,
	role TEXT NOT NULL,
	parent TEXT NOT NULL,
	created INTEGER NOT NULL,
	first_used INTEGER NOT NULL,
	last_used INTEGER NOT NULL,
	retired INTEGER NOT NULL
)`
)

// Role is what a device may do.
type Role string

// The roles. There is no way to change the role of a device.
const (
	Viewer Role = "viewer"
	Admin  Role = "admin"
)

var (
	// ErrStopped means that the list cannot be used, see Store.Stopped.
	ErrStopped = errors.New("device connections are stopped")
	// ErrUnknown means that the device, or the one that asks, is not connected.
	ErrUnknown = errors.New("unknown device")
	// ErrFull means that Limit devices are connected.
	ErrFull = errors.New("too many devices")
	// ErrWrite means that the list could not be written and is as it was before.
	ErrWrite = errors.New("the list of devices cannot be written")
)

// Device is one row. Times are Unix seconds, 0 for never.
type Device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role Role   `json:"role"`
	// Parent is the device that let this one in, or empty for the shared
	// administrator token. It never changes, also when the parent is retired.
	Parent    string `json:"parent,omitempty"`
	Created   int64  `json:"created"`
	FirstUsed int64  `json:"firstUsed,omitempty"`
	LastUsed  int64  `json:"lastUsed,omitempty"`
	// Retired marks a device that is no longer used. Its token is gone; the row stays
	// while devices it let in are connected, so that they can still be cut off with it.
	Retired int64 `json:"retired,omitempty"`

	hash string
}

// Shared is the caller that holds the shared administrator token.
const Shared = ""

type rows map[string]Device

// Store is the list. Everything that depends on who is connected happens under its
// one lock, so nothing can be handed out by a device that is just being cut off.
type Store struct {
	path string
	now  func() time.Time
	log  *slog.Logger
	// cut is told, under the lock, which devices have just lost their access. Any change
	// may call it, also adding a device: it tidies up, and may find the file gone.
	cut func(ids map[string]bool)

	mu      sync.Mutex
	lock    *dblock.Lock
	db      *sql.DB
	file    os.FileInfo
	rows    rows
	byHash  map[string]string
	noted   map[string]int64 // the day of the last attempt to write last_used
	stopped string
}

// Open never fails: a list that cannot be used leaves the server running with the
// shared tokens alone. It creates nothing, as a missing list may be a disk that is
// not there. Reset makes a new one.
func Open(dir string, wait time.Duration, now func() time.Time, log *slog.Logger) *Store {
	s := &Store{path: filepath.Join(dir, fileName), now: now, log: log, cut: func(map[string]bool) {}, noted: map[string]int64{}}
	if err := s.open(wait); err != nil {
		s.stop(err.Error())
	}
	return s
}

// OnCut sets what happens when devices lose their access. Call it before serving.
func (s *Store) OnCut(cut func(ids map[string]bool)) { s.cut = cut }

func (s *Store) open(wait time.Duration) error {
	// First, as the lock would make the folder.
	if _, err := os.Stat(filepath.Dir(s.path)); err != nil {
		return errors.New("端末の一覧のフォルダーを開けません。MMV_DEVICES_DIR と権限を確かめてください")
	}
	lock, err := dblock.Acquire(s.path, wait, nil)
	if errors.Is(err, dblock.ErrBusy) {
		return errors.New("端末の一覧を、別のサーバーか devices-reset が使っています")
	} else if err != nil {
		// Without a lock two servers could each believe in a list of their own.
		return errors.New("端末の一覧のロックを取れません。サーバーの機械のディスクに置き、権限を確かめてください")
	}
	s.lock = lock
	if _, err := os.Stat(s.path); errors.Is(err, os.ErrNotExist) {
		return errors.New("端末の一覧がありません。初めて使うときと、なくしたときは、サーバーを止めて devices-reset で作ります")
	}
	db, got, err := load(s.path)
	if err != nil {
		return err
	}
	s.db = db
	if s.file, err = os.Stat(s.path); err != nil {
		return errGone
	}
	s.use(got)
	return nil
}

var errGone = errors.New("端末の一覧のファイルが、動いている間になくなったか、別のものに替わりました")

func dsn(path string) string {
	return "file:" + strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(filepath.ToSlash(path)) +
		// EXTRA also syncs the folder: with FULL a power cut right after a commit may
		// undo it, and a device that was reported as cut off would be back.
		"?mode=rw&_pragma=journal_mode(DELETE)&_pragma=synchronous(EXTRA)&_pragma=busy_timeout(2000)&_pragma=temp_store(MEMORY)"
}

func load(path string) (*sql.DB, rows, error) {
	broken := errors.New("端末の一覧が壊れています")
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, nil, broken
	}
	db.SetMaxOpenConns(1)
	fail := func(err error) (*sql.DB, rows, error) {
		_ = db.Close()
		return nil, nil, err
	}
	var app, version int
	if db.QueryRow("PRAGMA application_id").Scan(&app) != nil || app != application {
		return fail(broken)
	}
	if db.QueryRow("PRAGMA user_version").Scan(&version) != nil {
		return fail(broken)
	}
	if version != format {
		return fail(errors.New("端末の一覧の形を、この版は知りません。変えずに置いてあります"))
	}
	var state, made string
	if db.QueryRow("PRAGMA integrity_check").Scan(&state) != nil || state != "ok" ||
		db.QueryRow("SELECT group_concat(sql, ';') FROM sqlite_schema WHERE sql IS NOT NULL").Scan(&made) != nil || made != schema {
		return fail(broken)
	}
	got, err := read(db)
	if err != nil || !got.sound() {
		return fail(broken)
	}
	return db, got, nil
}

func read(db *sql.DB) (rows, error) {
	q, err := db.Query("SELECT id, hash, name, role, parent, created, first_used, last_used, retired FROM devices")
	if err != nil {
		return nil, err
	}
	defer q.Close()
	got := rows{}
	for q.Next() {
		var d Device
		if err := q.Scan(&d.ID, &d.hash, &d.Name, &d.Role, &d.Parent, &d.Created, &d.FirstUsed, &d.LastUsed, &d.Retired); err != nil {
			return nil, err
		}
		got[d.ID] = d
	}
	return got, q.Err()
}

// sound refuses rows this package never writes, rather than guess what they allow.
func (r rows) sound() bool {
	hashes := map[string]bool{}
	for id, d := range r {
		if id == "" || (d.Role != Viewer && d.Role != Admin) || (d.hash == "") != (d.Retired != 0) || d.Created <= 0 {
			return false
		}
		if d.hash != "" {
			if raw, err := hex.DecodeString(d.hash); err != nil || len(raw) != sha256.Size || hashes[d.hash] {
				return false
			}
			hashes[d.hash] = true
		}
		// Up to the shared token, without a gap or a circle.
		steps := 0
		for p := d.Parent; p != Shared; p = r[p].Parent {
			if _, there := r[p]; !there || steps > len(r) {
				return false
			}
			steps++
		}
	}
	return true
}

func (s *Store) use(next rows) {
	s.rows, s.byHash = next, map[string]string{}
	for id, d := range next {
		if d.Retired == 0 && d.hash != "" {
			s.byHash[d.hash] = id
		}
	}
}

// stop ends the use of every device token until the next start.
func (s *Store) stop(reason string) {
	s.stopped = reason
	s.log.Error("device connections stopped, shared tokens still work", "reason", reason)
	gone := map[string]bool{}
	for id := range s.rows {
		gone[id] = true
	}
	s.use(nil)
	if s.db != nil {
		_ = s.db.Close()
		s.db = nil
	}
	s.cut(gone)
}

// Stopped is the reason why no device token works, or empty.
func (s *Store) Stopped() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopped
}

// Close lets another server use the list.
func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = "サーバーを止めています"
	s.use(nil)
	if s.db != nil {
		_ = s.db.Close()
		s.db = nil
	}
	s.lock.Release()
	s.lock = nil
}

func (d Device) expired(now int64) bool {
	return d.Retired == 0 && d.FirstUsed == 0 && now >= d.Created+int64(Unused/time.Second)
}

// tidy returns a copy without the tokens nobody used in time, and without retired
// rows that no longer lead to any device.
func (r rows) tidy(now int64) rows {
	next := maps.Clone(r)
	maps.DeleteFunc(next, func(_ string, d Device) bool { return d.expired(now) })
	needed := map[string]bool{}
	for _, d := range next {
		if d.Retired != 0 {
			continue
		}
		for p := d.Parent; p != Shared && !needed[p]; p = next[p].Parent {
			needed[p] = true
		}
	}
	maps.DeleteFunc(next, func(id string, d Device) bool { return d.Retired != 0 && !needed[id] })
	return next
}

// commit makes next the list: on disk first, and only then for everybody.
func (s *Store) commit(next rows) error {
	// Writes to a file that was moved away or replaced would be lost at the next start.
	if st, err := os.Stat(s.path); err != nil || !os.SameFile(st, s.file) {
		s.stop(errGone.Error())
		return ErrStopped
	}
	if err := s.write(next); err != nil {
		// The error may have come after the commit. The file knows.
		got, readErr := read(s.db)
		if readErr != nil || !got.sound() {
			s.stop("端末の一覧に書けたかどうかを確かめられません")
			return ErrStopped
		}
		if !maps.Equal(got, next) {
			s.log.Error("list of devices not written", "err", err)
			return ErrWrite
		}
	}
	gone := map[string]bool{}
	for id, d := range s.rows {
		if n, there := next[id]; d.Retired == 0 && (!there || n.Retired != 0) {
			gone[id] = true
		}
	}
	s.use(next)
	if len(gone) > 0 {
		s.cut(gone)
	}
	return nil
}

func (s *Store) write(next rows) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for id := range s.rows {
		if _, there := next[id]; !there {
			if _, err := tx.Exec("DELETE FROM devices WHERE id = ?", id); err != nil {
				return err
			}
		}
	}
	for id, d := range next {
		if s.rows[id] == d {
			continue
		}
		if _, err := tx.Exec("INSERT OR REPLACE INTO devices (id, hash, name, role, parent, created, first_used, last_used, retired) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
			d.ID, d.hash, d.Name, d.Role, d.Parent, d.Created, d.FirstUsed, d.LastUsed, d.Retired); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Hash is what the list keeps of a token.
func Hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// NewToken makes the token of a device. It opens nothing until Tx.Add.
func NewToken() string { return Prefix + rand.Text() }

// Authenticate returns the device a token belongs to. The first call for a new
// token confirms it, which must be on disk before the device is let in.
func (s *Store) Authenticate(token string) (Device, error) {
	hash := Hash(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped != "" {
		return Device{}, ErrStopped
	}
	now := s.now().Unix()
	d, there := s.rows[s.byHash[hash]]
	if !there || d.expired(now) {
		return Device{}, ErrUnknown
	}
	day := now / (24 * 60 * 60)
	first := d.FirstUsed == 0
	if !first && (d.LastUsed/(24*60*60) == day || s.noted[d.ID] == day) {
		return d, nil
	}
	s.noted[d.ID] = day
	next := s.rows.tidy(now)
	used := d
	used.LastUsed = now
	if first {
		used.FirstUsed = now
	}
	next[d.ID] = used
	if err := s.commit(next); err != nil {
		if first || errors.Is(err, ErrStopped) {
			return Device{}, err
		}
		return d, nil // the date is only for people to read
	}
	return used, nil
}

// Connected looks up a token by its hash without using it: a new one stays unconfirmed.
func (s *Store) Connected(hash string) (Role, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped != "" {
		return "", ErrStopped
	}
	d, there := s.rows[s.byHash[hash]]
	if !there || d.expired(s.now().Unix()) {
		return "", ErrUnknown
	}
	return d.Role, nil
}

// Locked runs f under the lock, also when the list is stopped. f must not call the Store.
func (s *Store) Locked(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

// Tx is the list while its lock is held.
type Tx struct {
	s  *Store
	by string
}

// With runs f under the lock, after looking again whether the caller (a device ID
// or Shared) is still an administrator: it may have been cut off since its request
// was let in. What f hands out is therefore either seen by a later cut, or not
// handed out at all. f must not call the Store itself.
func (s *Store) With(by string, f func(*Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped != "" {
		return ErrStopped
	}
	if by != Shared {
		if d := s.rows[by]; d.Role != Admin || d.Retired != 0 || d.expired(s.now().Unix()) {
			return ErrUnknown
		}
	}
	return f(&Tx{s, by})
}

// Add connects a device. The caller of With becomes its parent.
func (t *Tx) Add(name string, role Role, hash string) (Device, error) {
	if role != Viewer && role != Admin {
		return Device{}, errors.New("unknown role")
	}
	now := t.s.now().Unix()
	next := t.s.rows.tidy(now)
	active := 0
	for _, d := range next {
		if d.Retired == 0 {
			active++
		}
		if d.hash == hash {
			return Device{}, errors.New("this token is already in use")
		}
	}
	if active >= Limit {
		return Device{}, ErrFull
	}
	d := Device{ID: rand.Text(), Name: CleanName(name), Role: role, Parent: t.by, Created: now, hash: hash}
	next[d.ID] = d
	if err := t.s.commit(next); err != nil {
		return Device{}, err
	}
	t.s.log.Info("device added", "id", d.ID, "role", d.Role, "by", cmp.Or(t.by, "shared"))
	return d, nil
}

// Lose cuts off a device that is lost, with every device it let in, and those they
// let in. The devices are looked for here and now, not when a screen showed them.
// It also takes a retired row, for a device found to be lost after all.
func (t *Tx) Lose(id string) (cut, kept []Device, err error) {
	next := t.s.rows.tidy(t.s.now().Unix())
	if _, there := next[id]; !there {
		return nil, nil, ErrUnknown
	}
	for _, d := range next.under(id) {
		if d.Retired == 0 {
			cut = append(cut, d)
		}
		delete(next, d.ID)
	}
	// A retired parent may have been kept for these alone.
	if err := t.s.commit(next.tidy(t.s.now().Unix())); err != nil {
		return nil, nil, err
	}
	t.s.log.Info("lost device cut off", "id", id, "devices", len(cut))
	return cut, nil, nil
}

// Retire cuts off one device that is no longer used and leaves those it let in.
func (t *Tx) Retire(id string) (cut, kept []Device, err error) { return t.s.retire(id) }

// Leave is Retire for the device itself, whatever its role.
func (s *Store) Leave(id string) (cut, kept []Device, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped != "" {
		return nil, nil, ErrStopped
	}
	return s.retire(id)
}

func (s *Store) retire(id string) (cut, kept []Device, err error) {
	now := s.now().Unix()
	next := s.rows.tidy(now)
	d, there := next[id]
	if !there || d.Retired != 0 {
		return nil, nil, ErrUnknown
	}
	for _, other := range next.under(id) {
		if other.ID != id && other.Retired == 0 {
			kept = append(kept, other)
		}
	}
	gone := d
	gone.hash, gone.Retired = "", now
	next[id] = gone
	if err := s.commit(next.tidy(now)); err != nil {
		return nil, nil, err
	}
	s.log.Info("device retired", "id", id, "kept", len(kept))
	return []Device{d}, kept, nil
}

// under returns the device and all below it.
func (r rows) under(id string) []Device {
	var out []Device
	for _, d := range r.sorted() {
		for p := d.ID; p != Shared; p = r[p].Parent {
			if p == id {
				out = append(out, d)
				break
			}
		}
	}
	return out
}

func (r rows) sorted() []Device {
	return slices.SortedFunc(maps.Values(r), func(a, b Device) int {
		return cmp.Or(cmp.Compare(a.Created, b.Created), cmp.Compare(a.ID, b.ID))
	})
}

// List returns the devices, with the retired ones that others still depend on.
func (s *Store) List() ([]Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped != "" {
		return nil, ErrStopped
	}
	return s.rows.tidy(s.now().Unix()).sorted(), nil
}

// CleanName keeps a name that a device gave itself from passing for something else
// on the screen where it is approved.
func CleanName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, ""))
	name = strings.Join(strings.Fields(name), " ")
	if r := []rune(name); len(r) > MaxName {
		name = strings.TrimSpace(string(r[:MaxName]))
	}
	return cmp.Or(name, "名前のない端末")
}

// Reset puts an empty list in place of whatever is there. Every device token stops
// working. The server must not be running. confirm gets how many devices are
// connected, or -1 for a list that cannot be read, and is not asked when there is none.
//
// At every moment the file is the old one, missing or empty: once it is given up,
// a crash cannot bring it back.
func Reset(dir string, confirm func(devices int) error) error {
	return reset(dir, confirm, syncDir)
}

func reset(dir string, confirm func(devices int) error, sync func(dir string) error) error {
	path := filepath.Join(dir, fileName)
	if st, err := os.Stat(dir); err != nil {
		return err
	} else if !st.IsDir() {
		return fmt.Errorf("%s is not a folder", dir)
	}
	lock, err := dblock.Acquire(path, 0, nil)
	if errors.Is(err, dblock.ErrBusy) {
		return fmt.Errorf("端末の一覧をサーバーが使っています。先にサーバーを止めてください: %w", dblock.ErrBusy)
	} else if err != nil {
		return err
	}
	defer lock.Release()
	if _, err := os.Lstat(path); err == nil {
		count := -1
		if db, got, err := load(path); err == nil {
			count = 0
			for _, d := range got.tidy(time.Now().Unix()) {
				if d.Retired == 0 {
					count++
				}
			}
			_ = db.Close()
		}
		if err := confirm(count); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	old, fresh := path+".discard", path+".new"
	if err := os.Rename(path, old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Without this a power cut could bring the old list back after success was reported.
	if err := sync(dir); err != nil {
		return err
	}
	// A journal of the old file must never meet the new one.
	for _, name := range []string{path + "-journal", path + "-wal", path + "-shm", fresh, fresh + "-journal"} {
		if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	f, err := os.OpenFile(fresh, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // the configured folder
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", dsn(fresh))
	if err != nil {
		return err
	}
	_, err = db.Exec(fmt.Sprintf("BEGIN; %s; PRAGMA application_id = %d; PRAGMA user_version = %d; COMMIT", schema, application, format))
	if err := errors.Join(err, db.Close()); err != nil {
		return err
	}
	if err := os.Rename(fresh, path); err != nil {
		return err
	}
	if err := sync(dir); err != nil {
		return err
	}
	if err := os.Remove(old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// syncDir makes renames last. Windows has no such call for folders.
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := os.Open(dir) //nolint:gosec // the configured folder
	if err == nil {
		err = errors.Join(f.Sync(), f.Close())
	}
	if err != nil {
		return fmt.Errorf("端末の一覧のフォルダーをディスクに書き切れません。空にできたとは限りません。ディスクを確かめて、もう一度打ってください: %w", err)
	}
	return nil
}
