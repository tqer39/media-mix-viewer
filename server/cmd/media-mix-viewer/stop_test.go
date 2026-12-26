package main

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A mover that takes its time must not make an ordinary stop look like a fault, nor
// take the time that uploads need to be put away.
func TestStopWhileTheMoverIsSilent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cannot ask a process to stop")
	}
	for _, silent := range []string{"/v1/owner", "/v1/hello"} {
		t.Run(silent, func(t *testing.T) {
			dir, err := os.MkdirTemp("", "m") // the name of a socket must be short
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			ln, err := net.Listen("unix", filepath.Join(dir, "s"))
			if err != nil {
				t.Fatal(err)
			}
			asked, over := make(chan struct{}, 100), make(chan struct{})
			fake := &httptest.Server{Listener: ln, Config: &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				if r.URL.Path == silent {
					asked <- struct{}{}
					<-over
				}
				_, _ = io.WriteString(w, `{"relation":"unset","seen":"none","wait":0}`)
			})}}
			fake.Start()
			t.Cleanup(func() { close(over); fake.Close() })

			_, env := editPlace(t)
			s := startServer(t, os.Args[0], append(env, "MMV_MOVER_SOCKET="+ln.Addr().String())...)
			call := func(method, body string) ([]byte, error) {
				req, err := http.NewRequestWithContext(t.Context(), method, "http://"+s.addr+"/api/v1/admin/library-owner", strings.NewReader(body))
				if err != nil {
					return nil, err
				}
				req.Header.Set("Authorization", "Bearer "+bootAdmin)
				req.Header.Set("Content-Type", "application/json")
				res, err := http.DefaultClient.Do(req)
				if err != nil {
					return nil, err
				}
				defer func() { _ = res.Body.Close() }()
				raw, err := io.ReadAll(res.Body)
				if res.StatusCode >= 300 {
					err = errors.New(res.Status)
				}
				return raw, err
			}
			if silent == "/v1/owner" {
				raw, err := call("GET", "")
				var screen struct{ Token string }
				if err != nil || json.Unmarshal(raw, &screen) != nil || screen.Token == "" {
					t.Fatal(string(raw), err)
				}
				go func() { _, _ = call("POST", `{"token":"`+screen.Token+`"}`) }()
			} else {
				<-asked // the greeting, which nobody waits for
				go func() { _, _ = call("GET", "") }()
			}
			select {
			case <-asked:
			case <-time.After(patience):
				t.Fatal("the mover was not asked")
			}
			begun := time.Now()
			if err := s.c.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			for line := range s.lines {
				s.log.WriteString(line + "\n")
			}
			if err := s.c.Wait(); err != nil {
				t.Fatalf("%v after %v\n%s", err, time.Since(begun), s.log.String())
			}
			if took := time.Since(begun); took > 3*time.Second {
				t.Fatal("waited for the mover:", took)
			}
		})
	}
}
