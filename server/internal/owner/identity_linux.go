package owner

import (
	"os"

	"golang.org/x/sys/unix"
)

// Identify must not open the file: closing any handle of it would drop the locks
// that SQLite holds in this process.
func Identify(path string) (ID, error) {
	var st unix.Statx_t
	err := unix.Statx(unix.AT_FDCWD, path, 0, unix.STATX_INO|unix.STATX_BTIME, &st)
	if err == nil && st.Mask&unix.STATX_INO != 0 {
		if st.Mask&unix.STATX_BTIME == 0 {
			return newID(st.Ino, 0, 0), nil
		}
		return newID(st.Ino, st.Btime.Sec, int64(st.Btime.Nsec)), nil
	}
	// Older container runtimes refuse statx.
	var plain unix.Stat_t
	if err := unix.Stat(path, &plain); err != nil {
		return ID{}, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	return newID(plain.Ino, 0, 0), nil
}
