//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package dblock

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// flock belongs to the open file, unlike fcntl's locks, which the process loses
// when it closes any other handle of the same file.
func tryLock(f *os.File) error {
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) //nolint:gosec // a file descriptor fits
		if errors.Is(err, unix.EWOULDBLOCK) {
			return ErrBusy
		}
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}
