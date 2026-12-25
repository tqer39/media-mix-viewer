// Package dblock keeps a database, and the books it records, to one server at a
// time. SQLite only orders single writes, but a server also moves files between
// them and treats what another one is still doing as left over from a crash.
package dblock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

var (
	// ErrBusy means that another process has the lock.
	ErrBusy = errors.New("このDBは、別のサーバーが使っています。DBにも本にも触れずに終わります。先に動いているサーバーが止まってから、起動してください")
	// ErrUnsupported means that this place cannot lock files, so nobody can say
	// whether another server is running.
	ErrUnsupported = errors.New("file locks are not available here")
)

// Lock is held until Release or the end of the process, however it ends. The
// file stays behind and says nothing by itself: only the system's lock counts.
type Lock struct{ file *os.File }

// Acquire locks the database at path without opening it. While another process
// has the lock it calls waiting once and tries again until wait has passed.
func Acquire(path string, wait time.Duration, waiting func()) (*Lock, error) {
	name, err := lockName(path)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o644) //nolint:gosec // empty, beside a database of the same mode
	if errors.Is(err, os.ErrPermission) {
		// Left by another user, such as root running a command once.
		f, err = os.Open(name) //nolint:gosec // the configured place
	}
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(wait); ; time.Sleep(50 * time.Millisecond) {
		err = tryLock(f)
		if err == nil {
			return &Lock{f}, nil
		}
		if !errors.Is(err, ErrBusy) {
			_ = f.Close()
			return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
		}
		if !time.Now().Before(end) {
			_ = f.Close()
			return nil, ErrBusy
		}
		if waiting != nil {
			waiting()
			waiting = nil
		}
	}
}

// Release lets the next server start. A nil Lock has nothing to release.
func (l *Lock) Release() {
	if l != nil {
		_ = l.file.Close()
	}
}

// lockName is the same for every spelling of the database's path and for a link
// to it, so that two servers cannot miss each other.
func lockName(path string) (string, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // as library.Open does
		return "", err
	}
	target, err := filepath.EvalSymlinks(path)
	if errors.Is(err, os.ErrNotExist) { // the first start
		if dir, err = filepath.EvalSymlinks(dir); err == nil {
			target = filepath.Join(dir, filepath.Base(path))
		}
	}
	if err != nil {
		return "", err
	}
	return target + ".lock", nil
}
