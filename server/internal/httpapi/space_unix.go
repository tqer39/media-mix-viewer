//go:build linux || darwin

package httpapi

import "golang.org/x/sys/unix"

func freeBytes(path string) *uint64 {
	var st unix.Statfs_t
	if unix.Statfs(path, &st) != nil {
		return nil
	}
	n := st.Bavail * uint64(st.Bsize)
	return &n
}
