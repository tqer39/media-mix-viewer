//go:build darwin || freebsd || netbsd

package owner

import (
	"os"

	"golang.org/x/sys/unix"
)

// Identify must not open the file: closing any handle of it would drop the locks
// that SQLite holds in this process.
func Identify(path string) (ID, error) {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return ID{}, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	return newID(st.Ino, int64(st.Btim.Sec), int64(st.Btim.Nsec)), nil //nolint:unconvert // narrower on some systems
}
