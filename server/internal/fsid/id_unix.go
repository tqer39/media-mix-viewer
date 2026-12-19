//go:build unix

package fsid

import (
	"fmt"
	"os"
	"syscall"
)

// ID identifies the object behind an open handle, independent of link names.
func ID(file *os.File) (string, error) {
	st, err := file.Stat()
	if err != nil {
		return "", err
	}
	raw := st.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d:%d", raw.Dev, raw.Ino), nil
}

// SingleLink rejects staging files that have acquired another name.
func SingleLink(file *os.File) bool {
	st, err := file.Stat()
	return err == nil && st.Sys().(*syscall.Stat_t).Nlink == 1
}
