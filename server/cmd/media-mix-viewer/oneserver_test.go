package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// editPlace is a new database with one mount for page edits and one book in it.
func editPlace(t *testing.T) (base string, env []string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"lib", "cache", "trash", "edit"} {
		if err := os.Mkdir(filepath.Join(base, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Join(base, "edit")
	testcbz.Write(t, filepath.Join(root, "dummy.cbz"), testcbz.Mixed())
	mounts := []config.Mount{{ID: "page-edit", Name: "Dummy", Path: root, PageEdit: true}}
	raw, err := json.Marshal(mounts)
	if err != nil {
		t.Fatal(err)
	}
	db, err := library.Open(filepath.Join(base, "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &library.Store{DB: db, Root: filepath.Join(base, "lib"), Extra: mounts}
	if err := errors.Join(s.ConfigureMounts(), s.Register(t.Context(), "page-edit", true)); err != nil {
		t.Fatal(err)
	}
	return base, []string{"MMV_LIBRARY_DIR=" + filepath.Join(base, "lib"), "MMV_DB_PATH=" + filepath.Join(base, "s.db"),
		"MMV_CACHE_DIR=" + filepath.Join(base, "cache"), "MMV_PAGE_TRASH=" + filepath.Join(base, "trash"),
		"MMV_API_TOKEN=" + bootView, "MMV_ADMIN_TOKEN=" + bootAdmin, "MMV_MOUNTS=" + string(raw)}
}

// command runs the program to its end. One that starts to serve never ends, so it
// is stopped after longer than any of these commands takes.
func command(t *testing.T, env []string, args ...string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, os.Args[0], args...) //nolint:gosec // the test binary itself
	c.Env = append(append(os.Environ(), "MMV_TEST_SERVE=1", "MMV_TEST_LOCK_WAIT=100ms"), env...)
	endWithParent(t, c)
	out, err := c.CombinedOutput()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return c.ProcessState.ExitCode(), string(out)
}

// While a server changes a book, another one must not take the edit for one left
// by a crash. After a real crash the next start must repair it, lock or no lock.
func TestOneServerPerDatabase(t *testing.T) {
	base, env := editPlace(t)
	root, path := filepath.Join(base, "edit"), filepath.Join(base, "s.db")
	first := startServer(t, os.Args[0], env...)
	defer func() { _ = first.c.Process.Kill() }()

	// The moment in which the book has only its working name.
	book, id := filepath.Join(root, "dummy.cbz"), library.ID("book", "page-edit", "dummy.cbz")
	original := contents(t, root)
	db := openRaw(t, path)
	_, err := db.Exec("INSERT INTO page_swap VALUES(?,'w.old',?,'none',0)", id, fileID(t, book))
	if err = errors.Join(err, db.Close(), os.Rename(book, filepath.Join(root, "w.old"))); err != nil {
		t.Fatal(err)
	}
	state := func() map[string]string {
		t.Helper()
		all := contents(t, root)
		for _, name := range []string{path, path + "-wal"} {
			raw, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			all[filepath.Base(name)] = string(raw)
		}
		return all
	}
	before := state()
	for name, args := range map[string][]string{
		"server":     nil,
		"adopt-book": {"adopt-book", id, "page-edit", filepath.Join(base, "backup.db")},
	} {
		code, out := command(t, append(env, "MMV_LISTEN="+freeAddr(t)), args...)
		if code != exitBusy || !strings.Contains(out, "別のサーバーが使っています") || strings.Contains(out, "listening") {
			t.Errorf("%s beside a server: exit %d\n%s", name, code, out)
		}
		if strings.Contains(out, filepath.Base(base)) || strings.Contains(out, "s.db") {
			t.Errorf("%s names a path:\n%s", name, out)
		}
		if !maps.Equal(state(), before) {
			t.Fatalf("%s changed the database or the books: %v", name, names(contents(t, root)))
		}
	}
	for _, name := range []string{"version", "healthcheck"} {
		if code, out := command(t, append(env, "MMV_LISTEN="+first.addr), name); code != 0 {
			t.Errorf("%s beside a server: exit %d\n%s", name, code, out)
		}
	}

	first.end(true)
	if _, err := os.Stat(path + ".lock"); err != nil {
		t.Fatal("this test needs the file of the killed server:", err)
	}
	next := startServer(t, os.Args[0], env...)
	defer next.end(true)
	if got := contents(t, root); !maps.Equal(got, original) {
		t.Fatalf("not repaired after a crash: %v", names(got))
	}
}

// Scans and edits may outlast run, so only the end of the process may release.
func TestLockOutlastsRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cannot ask a process to stop")
	}
	_, env := editPlace(t)
	s := startServer(t, os.Args[0], append(env, "MMV_TEST_AFTER_RUN=1")...)
	if err := s.c.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	s.wait("locked after run: true")
	s.end(true)
}

// A stopping server gives up its port at once but may still be changing a book.
func TestStartWaitsForTheStoppingServer(t *testing.T) {
	_, env := editPlace(t)
	first := startServer(t, os.Args[0], env...)
	defer func() { _ = first.c.Process.Kill() }()
	finish := func() { _ = first.c.Process.Kill() }
	if runtime.GOOS != "windows" { // which cannot ask a process to stop
		// A request whose body has not arrived is still being worked on.
		c, err := net.Dial("tcp", first.addr)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		limit := time.Now().Add(patience)
		if err := c.SetDeadline(limit); err != nil {
			t.Fatal(err)
		}
		body := `{"page":0,"completed":false}`
		id := library.ID("book", "page-edit", "dummy.cbz")
		if _, err = io.WriteString(c, "PUT /api/v1/books/"+id+"/progress HTTP/1.1\r\nHost: "+first.addr+"\r\nAuthorization: Bearer "+bootView+
			"\r\nContent-Type: application/json\r\nExpect: 100-continue\r\nContent-Length: 28\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		// The server asks for the body once the handler reads it.
		reply := make([]byte, 512)
		if n, err := c.Read(reply); err != nil || !bytes.Contains(reply[:n], []byte("100 Continue")) {
			t.Fatal(string(reply), err)
		}
		if err := first.c.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		for { // until the port is free
			d, err := net.Dial("tcp", first.addr)
			if err != nil {
				break
			}
			_ = d.Close()
			if time.Now().After(limit) {
				t.Fatal("the stopping server keeps its port")
			}
		}
		finish = func() {
			_, _ = io.WriteString(c, body)
			if raw, err := io.ReadAll(c); err != nil || !bytes.Contains(raw, []byte("HTTP/1.1 2")) {
				t.Errorf("the last request failed: %v\n%s", err, raw)
			}
		}
	}
	next := launch(t, os.Args[0], append(env, "MMV_LISTEN="+first.addr)...)
	defer next.end(true)
	next.wait("waiting for it to stop")
	if strings.Contains(next.log.String(), "listening") {
		t.Fatal(next.log.String())
	}
	finish()
	next.wait("msg=listening")
}
