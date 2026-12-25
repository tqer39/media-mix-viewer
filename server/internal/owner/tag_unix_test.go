//go:build unix

package owner

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Not parallel: the umask is of the whole process.
func TestTagIsReadableForOthers(t *testing.T) {
	path, dir := folder(t)
	old := syscall.Umask(0o077)
	err := Create(dir, tagA)
	syscall.Umask(old)
	must(t, err)
	st, err := os.Stat(filepath.Join(path, Name))
	must(t, err)
	if st.Mode().Perm() != 0o644 {
		t.Fatal(st.Mode())
	}
}

// A link must not lead the tag of one folder to the file of another.
func TestLinkIsNoTag(t *testing.T) {
	elsewhere, other := folder(t)
	must(t, Create(other, tagA))
	path, dir := folder(t)
	must(t, os.Symlink(filepath.Join(elsewhere, Name), filepath.Join(path, Name)))
	if _, _, err := Read(dir); err == nil {
		t.Fatal("followed a link")
	}
}
