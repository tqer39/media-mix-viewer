package owner

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// nameNew gives a finished file its name, unless something has that name. A second
// link would do that too, but after one of two names is removed, Windows itself may
// keep the file open for a second or so and refuse to put another one in its place.
// The rename of os.Root cannot be used: it replaces what is there.
func nameNew(dir *os.Root, temp string) error {
	if err := renameNew(dir, temp); err != nil {
		return &os.LinkError{Op: "rename", Old: temp, New: Name, Err: err}
	}
	return nil
}

func renameNew(dir *os.Root, temp string) error {
	folder, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = folder.Close() }()
	from, err := windows.NewNTUnicodeString(temp)
	if err != nil {
		return err
	}
	to, err := windows.UTF16FromString(Name)
	if err != nil {
		return err
	}
	in := windows.Handle(folder.Fd())
	object := windows.OBJECT_ATTRIBUTES{RootDirectory: in, ObjectName: from}
	object.Length = uint32(unsafe.Sizeof(object))
	var file windows.Handle
	var status windows.IO_STATUS_BLOCK
	if err = windows.NtCreateFile(&file, windows.DELETE|windows.SYNCHRONIZE, &object, &status, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN,
		windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0); err != nil {
		return errno(err)
	}
	defer func() { _ = windows.CloseHandle(file) }()
	// FILE_RENAME_INFORMATION
	var info struct {
		Replace bool
		Folder  windows.Handle
		Length  uint32 // of the name in bytes, without the zero at its end
		Name    [len(Name) + 1]uint16
	}
	info.Folder, info.Length = in, uint32(2*copy(info.Name[:], to)-2)
	return errno(windows.NtSetInformationFile(file, &status, (*byte)(unsafe.Pointer(&info)), //nolint:gosec // the form this call takes
		uint32(unsafe.Sizeof(info)), windows.FileRenameInformation))
}

// errno makes a code that errors.Is knows.
func errno(err error) error {
	var status windows.NTStatus
	if errors.As(err, &status) {
		return status.Errno()
	}
	return err
}
