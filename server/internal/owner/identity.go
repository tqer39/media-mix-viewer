// Package owner tells which database a folder of books belongs to. A tag in the
// folder names the database's file, not its contents: a copy of the database has
// the same contents, but is another file.
package owner

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
)

// ID names one file. Both parts are needed: some systems reuse the number of a
// deleted file, and some tools copy the time.
type ID struct {
	File string // its number within the file system
	Born string // when it was created, or empty if the place does not say
}

// Identify looks a file up by its name, following links. Its errors name no path.
func Identify(path string) (ID, error) {
	id, err := fileID(path)
	return id, pathless(err)
}

// pathless keeps the operation and the cause of a failed file operation. Where the
// library is must not reach a screen, and callers pass errors on.
func pathless(err error) error {
	var path *os.PathError
	var link *os.LinkError
	switch joined, ok := err.(interface{ Unwrap() []error }); {
	case ok:
		var all []error
		for _, e := range joined.Unwrap() {
			all = append(all, pathless(e))
		}
		return errors.Join(all...)
	case errors.As(err, &path):
		return fmt.Errorf("%s: %w", path.Op, path.Err)
	case errors.As(err, &link):
		return fmt.Errorf("%s: %w", link.Op, link.Err)
	}
	return err
}

func newID(file uint64, sec, nsec int64) ID {
	id := ID{File: strconv.FormatUint(file, 10)}
	if sec > 0 { // zero or less stands for unknown
		id.Born = strconv.FormatInt(sec, 10) + "." + strconv.FormatInt(nsec, 10)
	}
	return id
}

// Match is how the database in use relates to the one a tag names.
type Match int

const (
	// Other is certainly another file, such as the original of a copy. It is the
	// zero value, so that nothing passes for the owner by accident.
	Other Match = iota
	// Unsure means that this place cannot tell a copy from the original.
	Unsure
	// Own is the same file.
	Own
)

// Compare does not look at the disk's number, which may change with a restart.
func Compare(a, b ID) Match { return compare(a, b, runtime.GOOS == "linux") }

// Where a copy always gets a new time, the same time with another number is not a
// copy but a file system that numbers its files anew each time it is mounted.
func compare(a, b ID, copyIsNew bool) Match {
	switch {
	case a.File == "" || b.File == "" || a.Born != b.Born:
		return Other
	case a.File == b.File && a.Born != "":
		return Own
	case a.File == b.File || (copyIsNew && a.Born != ""):
		return Unsure
	default:
		return Other
	}
}
