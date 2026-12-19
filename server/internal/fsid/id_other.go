//go:build !windows && !unix

package fsid

import (
	"errors"
	"os"
)

func ID(*os.File) (string, error) { return "", errors.New("filesystem identity unavailable") }

// SingleLink rejects staging files that have acquired another name.
func SingleLink(file *os.File) bool { return false }
