//go:build unix

package owner

import (
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// printLocks says whether another process has SQLite's shared lock on a database.
func printLocks(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0) //nolint:gosec // given by the test
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	// The range that every reader locks, from SQLite's file format.
	l := unix.Flock_t{Type: unix.F_WRLCK, Start: 0x40000002, Len: 510}
	if err := unix.FcntlFlock(f.Fd(), unix.F_GETLK, &l); err != nil {
		return err
	}
	fmt.Print(l.Type != unix.F_UNLCK)
	return nil
}

// Looking at the file must leave SQLite's locks alone. Without them, another
// program that closes the database as its seeming last user deletes the log this
// process still writes to, and all later writes are lost.
func TestIdentifyKeepsLocks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.db")
	server, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)")
	must(t, err)
	defer func() { _ = server.Close() }()
	server.SetMaxOpenConns(1)
	_, err = server.Exec("CREATE TABLE t(x); INSERT INTO t VALUES(1)")
	must(t, err)
	locked := func() string {
		t.Helper()
		c := exec.CommandContext(t.Context(), os.Args[0]) //nolint:gosec // the test binary itself
		c.Env = append(os.Environ(), "MMV_TEST_LOCKS="+path)
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return string(out)
	}
	if got := locked(); got != "true" {
		t.Fatal("this test cannot see the lock:", got)
	}
	identify(t, path)
	if got := locked(); got != "true" {
		t.Error("the lock is gone")
	}

	tool, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Log("the loss itself is not tried: no sqlite3 here")
		return
	}
	outside := func(want string) {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), tool, path, "SELECT count(*) FROM t").CombinedOutput() //nolint:gosec // a fixed command
		if err != nil || strings.TrimSpace(string(out)) != want {
			t.Fatalf("sqlite3 sees %s rows, not %s: %v", out, want, err)
		}
	}
	outside("1")
	_, err = server.Exec("INSERT INTO t VALUES(2)")
	must(t, err)
	outside("2")
}
