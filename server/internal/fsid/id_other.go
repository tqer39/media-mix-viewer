//go:build !windows && !unix

package fsid

import (
	"errors"
	"os"
)

func ID(*os.File) (string, error) { return "", errors.New("filesystem identity unavailable") }
