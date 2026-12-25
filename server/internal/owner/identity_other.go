//go:build !unix && !windows

package owner

import "errors"

// Identify is not available here, so no database can own a folder.
func Identify(string) (ID, error) { return ID{}, errors.ErrUnsupported }
