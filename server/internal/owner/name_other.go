//go:build !windows

package owner

import "os"

// nameNew gives a finished file its name, unless something has that name.
func nameNew(dir *os.Root, temp string) error { return dir.Link(temp, Name) }
