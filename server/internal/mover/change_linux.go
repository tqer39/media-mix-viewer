package mover

// This is the only file of the package that changes anything on a disk.
//
//	moveBook       the only one that takes the name of a book: it renames, and fails
//	               if there is anything under the new name
//	everything     takes an ownName, or a folder: names that a book cannot have
//	else
//
// A folder is removed with AT_REMOVEDIR, which the system refuses for files and for
// folders that are not empty.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// ownName is a file in the trash that the mover wrote itself. Only the functions
// below make one, and none of them can yield the name of a book (.trashed).
type ownName struct{ name string }

var (
	ownMarker   = ownName{markerFile}
	ownLock     = ownName{lockFile}
	ownState    = ownName{stateFile}
	ownFinished = ownName{finishedFile}
	ownOwner    = ownName{ownerFile}
)

// notABook is asked right before a file goes or is replaced, however its name came
// about.
func (o ownName) notABook() error {
	if strings.HasSuffix(o.name, bookSuffix) {
		return errors.New("本の名前なので、消しも書き換えもしません")
	}
	return nil
}

func ownRecord(n number) ownName { return ownName{string(n) + recordSuffix} }

func (o ownName) temp() ownName { return ownName{o.name + tempSuffix} }

// step is told how far a change has got. Tests stop the mover there; it does
// nothing otherwise.
var step = func(string) {}

// moveBook never copies and never replaces.
func moveBook(from *os.File, name string, to *os.File, newName string) error {
	return unix.Renameat2(fd(from), name, fd(to), newName, unix.RENAME_NOREPLACE)
}

// writeOwn replaces a file of the mover as a whole, and returns once the disk has it.
func writeOwn(trash *os.File, name ownName, data []byte) (err error) {
	if err := name.notABook(); err != nil {
		return err
	}
	temp := name.temp()
	if err := removeOwn(trash, temp); err != nil { // left by an earlier end
		return err
	}
	h, err := unix.Openat(fd(trash), temp.name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(h), temp.name)
	_, err = f.Write(data)
	step("written")
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	step("synced")
	if err == nil {
		err = unix.Renameat(fd(trash), temp.name, fd(trash), name.name)
	}
	if err != nil {
		return errors.Join(err, removeOwn(trash, temp))
	}
	step("named")
	return trash.Sync()
}

// removeOwn is fine with a file that is not there.
func removeOwn(trash *os.File, name ownName) error {
	if err := name.notABook(); err != nil {
		return err
	}
	return missingIsFine(unix.Unlinkat(fd(trash), name.name, 0))
}

// makeProbe and removeProbe are for the empty file that tries out renames. A file
// with anything in it is not ours.
func makeProbe(trash *os.File) error {
	h, err := unix.Openat(fd(trash), probeFile, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	return unix.Close(h)
}

func removeProbe(library, trash *os.File) error {
	for name, dir := range map[string]*os.File{probeFile: trash, probeOutside: library} {
		var st unix.Stat_t
		err := unix.Fstatat(fd(dir), name, &st, unix.AT_SYMLINK_NOFOLLOW)
		if errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil {
			return err
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size != 0 || int(st.Uid) != os.Geteuid() {
			return fmt.Errorf("%s は移動係が作ったファイルではありません", name)
		}
		if err := unix.Unlinkat(fd(dir), name, 0); err != nil {
			return err
		}
	}
	return nil
}

// makeFolder gives a missing folder its name only when group and mode are those of
// the folder above. So a crash leaves nothing that looks finished and is not.
func makeFolder(parent *os.File, name string, n number) error {
	temp := folderPrefix + string(n)
	var want unix.Stat_t
	if err := unix.Fstat(fd(parent), &want); err != nil {
		return err
	}
	if err := removeFolder(parent, n); err != nil {
		return err
	}
	if err := unix.Mkdirat(fd(parent), temp, 0o700); err != nil {
		return err
	}
	step("folder made")
	err := func() error {
		dir, err := openFolder(parent, temp)
		if err != nil {
			return err
		}
		defer dir.Close()
		if err := unix.Fchown(fd(dir), -1, int(want.Gid)); err != nil {
			return err
		}
		step("folder group")
		if err := unix.Fchmod(fd(dir), want.Mode&0o7777); err != nil {
			return err
		}
		step("folder mode")
		// The system may drop setgid without an error, so look again.
		again, err := openFolder(parent, temp)
		if err != nil {
			return err
		}
		defer again.Close()
		var got unix.Stat_t
		if err := unix.Fstat(fd(again), &got); err != nil {
			return err
		}
		if got.Gid != want.Gid || got.Mode&0o7777 != want.Mode&0o7777 {
			return errors.New("the new folder did not take the group and mode of the one above")
		}
		if err := unix.Faccessat(fd(again), ".", unix.R_OK|unix.W_OK|unix.X_OK, 0); err != nil {
			return err
		}
		if err := again.Sync(); err != nil {
			return err
		}
		step("folder checked")
		return unix.Renameat2(fd(parent), temp, fd(parent), name, unix.RENAME_NOREPLACE)
	}()
	if err != nil {
		err = errors.Join(err, removeFolder(parent, n))
		if errors.Is(err, unix.EEXIST) { // someone else has just made it
			return nil
		}
		return err
	}
	step("folder named")
	return parent.Sync()
}

// removeFolder takes away only an empty folder that is still waiting for its name.
func removeFolder(parent *os.File, n number) error {
	return missingIsFine(unix.Unlinkat(fd(parent), folderPrefix+string(n), unix.AT_REMOVEDIR))
}

// removeSocket makes room for a new socket, and refuses to remove anything else.
func removeSocket(path string) error {
	var st unix.Stat_t
	err := unix.Lstat(path, &st)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFSOCK {
		return fmt.Errorf("%s はソケットではありません", filepath.Base(path))
	}
	return missingIsFine(unix.Unlink(path))
}

// syncBoth is for the two folders of a rename. Btrfs may have both names of the book
// after the first one, so openLibrary refuses it.
func syncBoth(first, second *os.File) error {
	err := first.Sync()
	step("one folder synced")
	return errors.Join(err, second.Sync())
}

// makeTrash is for init alone. The trash gets its name when it is complete. made
// tells that it is there, also if the disk could not confirm it.
func makeTrash(library *os.File, marker number) (made bool, err error) {
	temp := folderPrefix + string(marker)
	if err := unix.Mkdirat(fd(library), temp, 0o700); err != nil {
		return false, err
	}
	trash, err := openFolder(library, temp)
	if err != nil {
		return false, err
	}
	defer trash.Close()
	files := []struct {
		name ownName
		data []byte
	}{
		{ownMarker, encode(savedMarker{recordVersion, marker})}, {ownLock, nil},
		{ownState, encode(savedState{Version: recordVersion})}, {ownFinished, nil},
	}
	err = unix.Fchmod(fd(trash), 0o700) // a setgid folder above hands that bit down
	for _, f := range files {
		if err == nil {
			err = writeOwn(trash, f.name, f.data)
		}
	}
	if err == nil {
		err = unix.Renameat2(fd(library), temp, fd(library), trashFolder, unix.RENAME_NOREPLACE)
	}
	if err != nil {
		for _, f := range files {
			err = errors.Join(err, removeOwn(trash, f.name))
		}
		return false, errors.Join(err, removeFolder(library, marker))
	}
	step("trash named")
	return true, library.Sync()
}

func missingIsFine(err error) error {
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	return err
}
