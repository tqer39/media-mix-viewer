package owner

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// Identify may open the file here: locks belong to each handle, not the process.
func Identify(path string) (ID, error) {
	f, err := os.Open(path) //nolint:gosec // the configured database
	if err != nil {
		return ID{}, err
	}
	var info windows.ByHandleFileInformation
	err = windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info)
	if err = errors.Join(err, f.Close()); err != nil {
		return ID{}, err
	}
	born := time.Unix(0, info.CreationTime.Nanoseconds())
	return newID(uint64(info.FileIndexHigh)<<32|uint64(info.FileIndexLow), born.Unix(), int64(born.Nanosecond())), nil
}
