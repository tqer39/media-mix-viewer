//go:build linux

package httpapi

import "golang.org/x/sys/unix"

func freeBytes(path string) *uint64 {
	var st unix.Statfs_t
	if unix.Statfs(path, &st) != nil {
		return nil
	}
	size := st.Frsize
	if size <= 0 {
		size = st.Bsize
	}
	n := st.Bavail * uint64(size)
	return &n
}
