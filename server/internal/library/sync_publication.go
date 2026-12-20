package library

import (
	"errors"
	"os"
	"runtime"
)

// Unix requires fsync on the directory containing the changed names.
// Windows does not expose a portable directory fsync. Flush the surviving
// staging handle after link-count changes before dropping the witness.
func syncPublication(dir *os.Root, part string) error {
	var f *os.File
	var err error
	if runtime.GOOS == "windows" {
		if part == "" {
			return nil
		} // already flushed before removing the staging name
		f, err = dir.OpenFile(part, os.O_WRONLY, 0)
	} else {
		f, err = dir.Open(".")
	}
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}
