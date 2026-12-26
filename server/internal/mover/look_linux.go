package mover

// Looking at files, without changing any.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"golang.org/x/sys/unix"
)

// inside keeps a path below its start: no links, no "..", no other mount.
const inside = unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_NO_XDEV

func fd(f *os.File) int { return int(f.Fd()) }

func openInside(dir *os.File, rel string, flags int) (*os.File, error) {
	for {
		h, err := unix.Openat2(fd(dir), rel, &unix.OpenHow{Flags: uint64(flags | unix.O_CLOEXEC), Resolve: inside})
		if errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN) { // a rename at the same time
			continue
		}
		if err != nil {
			return nil, err
		}
		return os.NewFile(uintptr(h), "folder or book"), nil // the name goes to no log
	}
}

func openFolder(dir *os.File, rel string) (*os.File, error) {
	return openInside(dir, rel, unix.O_RDONLY|unix.O_DIRECTORY)
}

// openLibrary takes only file systems on which a rename is one thing for the disk.
// Btrfs is not: a power cut after one of the two folders is synced leaves the book
// under both names.
func openLibrary(name string) (*os.File, error) {
	h, err := unix.Open(name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("漫画の置き場を開けません: %w", err)
	}
	f := os.NewFile(uintptr(h), "library")
	var st unix.Statfs_t
	if err := unix.Fstatfs(h, &st); err != nil {
		_ = f.Close()
		return nil, err
	}
	switch uint32(st.Type) { //nolint:gosec // magic numbers have 32 bits
	case unix.EXT4_SUPER_MAGIC, unix.XFS_SUPER_MAGIC:
		return f, nil
	}
	_ = f.Close()
	return nil, fmt.Errorf("漫画の置き場のファイルシステム(%#x)には対応していません。ext4 と XFS だけで動きます", uint32(st.Type)) //nolint:gosec // as above
}

var errNoJournal = errors.New("漫画の置き場のファイルシステムに journal がありません。電源が切れると本が2か所に残ることがあるので、動かしません。ゴミ箱の本は mover return-all で戻せます")

// journal finds out whether a power cut can leave a book under both names here, as on
// Btrfs. ext2, and ext4 made without a journal, have the same number as ext4. known is
// false if the system does not say; before Linux 5.1 it cannot. The driver that is for
// ext2 alone says nothing there, but the mount has its name.
func journal(library *os.File) (known bool, err error) {
	var fs unix.Statfs_t
	var st unix.Stat_t
	if err := errors.Join(unix.Fstatfs(fd(library), &fs), unix.Fstat(fd(library), &st)); err != nil {
		return false, err
	}
	if fs.Type != unix.EXT4_SUPER_MAGIC {
		return true, nil // XFS always has one
	}
	dev := fmt.Sprintf("%d:%d", unix.Major(st.Dev), unix.Minor(st.Dev))
	if disk, err := os.Readlink("/sys/dev/block/" + dev); err == nil {
		if raw, err := os.ReadFile(path.Join("/sys/fs/ext4", path.Base(disk), "journal_task")); err == nil {
			if strings.TrimSpace(string(raw)) == "<none>" {
				return true, errNoJournal
			}
			return true, nil
		}
	}
	if mounts, err := os.ReadFile("/proc/self/mountinfo"); err == nil && mountKind(string(mounts), dev) == "ext2" {
		return true, errNoJournal
	}
	return false, nil
}

// openTrash refuses a trash that is a link, another mount or someone else's.
func openTrash(library *os.File) (*os.File, error) {
	f, err := openFolder(library, trashFolder)
	if err != nil {
		return nil, fmt.Errorf("%s を開けません。先に、漫画のディスクがつながっているか確かめてください。別につないだフォルダーやリンクは使えません。まだ一度も作っていないときだけ、mover init で作ります: %w", trashFolder, err)
	}
	var st unix.Stat_t
	if err = unix.Fstat(fd(f), &st); err == nil && (int(st.Uid) != os.Geteuid() || st.Mode&0o777 != 0o700) {
		err = fmt.Errorf("%s の持ち主か権限が違います。移動係の利用者のもので、0700 でなければなりません", trashFolder)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// lockTrash is held until the file is closed or the process ends, however it ends.
// It never makes the file: a second mover could then lock another one.
func lockTrash(trash *os.File) (*os.File, error) {
	f, err := openInside(trash, lockFile, unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return nil, fmt.Errorf("%s/%s を開けません。自動では作りません: %w", trashFolder, lockFile, err)
	}
	for {
		err = unix.Flock(fd(f), unix.LOCK_EX|unix.LOCK_NB)
		if !errors.Is(err, unix.EINTR) {
			break
		}
	}
	if errors.Is(err, unix.EWOULDBLOCK) {
		err = ErrBusy
	}
	if err == nil {
		var held, there unix.Stat_t
		err = errors.Join(unix.Fstat(fd(f), &held), unix.Fstatat(fd(trash), lockFile, &there, unix.AT_SYMLINK_NOFOLLOW))
		if err == nil && (held.Mode&unix.S_IFMT != unix.S_IFREG || held.Dev != there.Dev || held.Ino != there.Ino) {
			err = fmt.Errorf("%s/%s が入れ替わりました", trashFolder, lockFile)
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func readOwn(trash *os.File, name ownName) ([]byte, error) {
	f, err := openInside(trash, name.name, unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

type savedState struct {
	Version int   `json:"v"`
	Elapsed int64 `json:"elapsed"`
	// Finished is how many lines finished.jsonl had. It never gets shorter, so fewer
	// lines mean that someone put an old one in its place.
	Finished int `json:"finished"`
}

type savedMarker struct {
	Version int    `json:"v"`
	Marker  number `json:"marker"`
}

func readMarker(trash *os.File) (number, error) {
	raw, err := readOwn(trash, ownMarker)
	if err != nil {
		return "", err
	}
	var m savedMarker
	if err := strict(raw, &m); err != nil {
		return "", err
	}
	if m.Version != recordVersion || m.Marker == "" {
		return "", errors.New("not a marker of this version")
	}
	return m.Marker, nil
}

// readOwner never fails: whatever is wrong with the file has a state of its own.
func readOwner(trash *os.File) holder {
	raw, err := readOwn(trash, ownOwner)
	switch {
	case errors.Is(err, unix.ENOENT):
		return noHolder
	case err != nil:
		return unreadableHolder
	}
	return decodeOwner(raw)
}

func identityOf(st *unix.Stat_t) identity {
	return identity{Size: st.Size, Mtime: st.Mtim.Nano(), Inode: st.Ino}
}

// statBook does not open the book for reading, so that a pipe cannot block it.
func statBook(dir *os.File, rel string) (unix.Stat_t, error) {
	var st unix.Stat_t
	f, err := openInside(dir, rel, unix.O_PATH)
	if err != nil {
		return st, err
	}
	defer f.Close()
	err = unix.Fstat(fd(f), &st)
	return st, err
}

// lookAt compares what is there with the book of a record. A path that now leads
// through a link, a file or another mount does not lead to the book.
func lookAt(dir *os.File, rel string, want identity) seen {
	st, err := statBook(dir, rel)
	switch {
	case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENOTDIR):
		return seenAbsent
	case errors.Is(err, unix.ELOOP), errors.Is(err, unix.EXDEV):
		return seenOther
	case err != nil:
		return seenUnclear
	case st.Mode&unix.S_IFMT == unix.S_IFREG && identityOf(&st) == want:
		return seenSame
	}
	return seenOther
}

// movable says why a file must stay where it is, or "".
func movable(st *unix.Stat_t, trash *os.File) reason {
	var there unix.Stat_t
	switch {
	case st.Mode&unix.S_IFMT != unix.S_IFREG:
		return reasonNotFile
	case st.Nlink != 1:
		return reasonLinked
	case unix.Fstat(fd(trash), &there) != nil:
		return reasonIO
	case st.Dev != there.Dev:
		return reasonOtherDisk
	}
	return ""
}

func reasonOf(err error) reason {
	for _, c := range []struct {
		is  error
		why reason
	}{
		{unix.ENOENT, reasonNotFound}, {unix.ENOTDIR, reasonNotFound},
		{unix.ELOOP, reasonPath}, {unix.EXDEV, reasonOtherDisk},
		{unix.EACCES, reasonUnwritable}, {unix.EPERM, reasonUnwritable},
		{unix.EROFS, reasonReadOnly},
		{unix.ENOSPC, reasonNoSpace}, {unix.EDQUOT, reasonNoSpace},
		{unix.EEXIST, reasonOccupied},
	} {
		if errors.Is(err, c.is) {
			return c.why
		}
	}
	return reasonIO
}

func splitPath(rel string) (folder, name string) {
	folder, name = path.Split(rel)
	if folder == "" {
		return ".", name
	}
	return strings.TrimSuffix(folder, "/"), name
}
