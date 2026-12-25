//go:build unix && !(linux || darwin || freebsd || netbsd)

package owner

import (
	"os"
	"syscall"
)

// Identify must not open the file: closing any handle of it would drop the locks
// that SQLite holds in this process. The time of creation is not known here.
func Identify(path string) (ID, error) {
	st, err := os.Stat(path)
	if err != nil {
		return ID{}, err
	}
	return newID(uint64(st.Sys().(*syscall.Stat_t).Ino), 0, 0), nil //nolint:unconvert // narrower on some systems
}
