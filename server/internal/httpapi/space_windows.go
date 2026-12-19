package httpapi

import (
	"strings"

	"golang.org/x/sys/windows"
)

func freeBytes(path string) *uint64 {
	p, err := windows.UTF16PtrFromString(strings.TrimRight(path, `\/`) + `\`)
	var n uint64
	if err != nil || windows.GetDiskFreeSpaceEx(p, &n, nil, nil) != nil {
		return nil
	}
	return &n
}
