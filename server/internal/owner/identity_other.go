//go:build !unix && !windows

package owner

import "errors"

// fileID is not available here, so no database can own a folder.
func fileID(string) (ID, error) { return ID{}, errors.ErrUnsupported }
