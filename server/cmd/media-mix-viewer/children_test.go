package main

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/dblock"
)

// patience is far more than any single step takes, also on a busy computer, and
// well below the time limit of go test.
const patience = 2 * time.Minute

var client = &http.Client{Timeout: patience}

// endWithParent gives the program a pipe that closes when this process is gone,
// however it ends: go test reaches its time limit without any cleanup. TestMain
// watches the pipe, so an earlier version that a test has built does not. Such a
// server outlives a time limit, but not a test that fails.
func endWithParent(t *testing.T, c *exec.Cmd) {
	t.Helper()
	if _, err := c.StdinPipe(); err != nil {
		t.Fatal(err)
	}
}

func watchParent() {
	if os.Getenv("MMV_TEST_LEAVE") != "" {
		// Linux ends a server at its next log line once nobody reads the log. That
		// may take a while, and it would hide here that nothing else ends it.
		signal.Ignore(syscall.SIGPIPE)
	}
	if os.Getenv("MMV_TEST_LIKE_EARLIER") != "" {
		return
	}
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(1)
	}()
}

// Run by TestNoServerOutlivesItsTest in a process of its own.
func TestLeaveAServer(t *testing.T) {
	how := os.Getenv("MMV_TEST_LEAVE")
	if how == "" {
		t.Skip("only for TestNoServerOutlivesItsTest")
	}
	// TestNoServerOutlivesItsTest may be ended too. This process then has to end the
	// server, so it must not go first because nobody reads what it prints.
	signal.Ignore(syscall.SIGPIPE)
	s := launch(t, os.Args[0])
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		_ = s.c.Process.Kill()
		os.Exit(1)
	}()
	s.wait("msg=listening")
	fmt.Println("ready", s.c.Process.Pid)
	switch how {
	case "fails":
		t.Fatal("on purpose")
	case "time limit":
		go panic("as go test does then")
	}
	select {}
}

func TestNoServerOutlivesItsTest(t *testing.T) {
	for how, more := range map[string]string{
		"fails":      "MMV_TEST_LIKE_EARLIER=1", // or the pipe would hide a missing cleanup
		"time limit": "",
		"killed":     "",
	} {
		t.Run(how, func(t *testing.T) {
			_, env := editPlace(t)
			c := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLeaveAServer$") //nolint:gosec // the test binary itself
			c.Env = append(append(os.Environ(), env...), "MMV_TEST_LEAVE="+how, more)
			endWithParent(t, c)
			out, err := c.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := c.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
			var log strings.Builder
			pid := 0
			for in := bufio.NewScanner(out); in.Scan(); {
				log.WriteString(in.Text() + "\n")
				if n, _ := fmt.Sscanf(in.Text(), "ready %d", &pid); n == 1 && how == "killed" {
					_ = c.Process.Kill()
				}
			}
			if err := c.Wait(); err == nil || pid == 0 {
				t.Fatalf("no server was left: %v\n%s", err, log.String())
			}
			// The system frees the lock once the server is gone, not before.
			var db string
			for _, v := range env {
				if path, ok := strings.CutPrefix(v, "MMV_DB_PATH="); ok {
					db = path
				}
			}
			lock, err := dblock.Acquire(db, 20*time.Second, nil)
			if err != nil {
				if p, e := os.FindProcess(pid); e == nil { // it has the lock, so it is still that server
					_ = p.Kill()
				}
				t.Fatal("the server is still there:", err)
			}
			lock.Release()
		})
	}
}
