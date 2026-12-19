package fsid

import "os"

// RootID reads the directory identity through the same pinned root as its files.
func RootID(dir *os.Root) (string, error) {
	handle, err := dir.Open(".")
	if err != nil {
		return "", err
	}
	defer handle.Close()
	return ID(handle)
}
