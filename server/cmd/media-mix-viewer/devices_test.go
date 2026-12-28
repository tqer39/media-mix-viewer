package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// liveServer is the real program, and the only process its test stops.
type liveServer struct {
	t    *testing.T
	addr string
	log  *ownLog
	kill func()
}

func serveWith(t *testing.T, env []string) *liveServer {
	t.Helper()
	s := &liveServer{t: t, addr: freeAddr(t), log: &ownLog{listening: make(chan struct{})}}
	c := exec.CommandContext(t.Context(), os.Args[0]) //nolint:gosec // the test binary itself
	c.Env = append(append(os.Environ(), "MMV_TEST_SERVE=1", "MMV_TEST_LOCK_WAIT=100ms", "MMV_SCAN_ON_STARTUP=false", "MMV_LISTEN="+s.addr), env...)
	c.Stdout, c.Stderr = s.log, s.log
	endWithParent(t, c)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = c.Wait(); close(done) }()
	s.kill = func() { _ = c.Process.Kill(); <-done }
	t.Cleanup(s.kill)
	select {
	case <-s.log.listening:
	case <-done:
		t.Fatalf("did not start\n%s", s.log.text.String())
	case <-time.After(30 * time.Second):
		t.Fatal("did not listen")
	}
	return s
}

func (s *liveServer) call(auth, method, path, body string) (int, map[string]any) {
	s.t.Helper()
	req, err := http.NewRequestWithContext(s.t.Context(), method, "http://"+s.addr+"/api/v1"+path, strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://"+s.addr)
	res, err := client.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var v map[string]any
	_ = json.Unmarshal(raw, &v)
	return res.StatusCode, v
}

func (s *liveServer) want(code int, auth, method, path, body string) map[string]any {
	s.t.Helper()
	got, v := s.call(auth, method, path, body)
	if got != code {
		s.t.Fatalf("%s %s: %d, want %d: %v\n%s", method, path, got, code, v, s.log.text.String())
	}
	return v
}

func (s *liveServer) guarded() {
	s.t.Helper()
	s.want(200, bootView, "GET", "/scan", "")
	s.want(200, bootAdmin, "GET", "/admin/mounts", "")
	s.want(401, "", "GET", "/scan", "")
}

// connect takes a device in by a code, as a browser on this computer does.
func (s *liveServer) connect() (id, token string) {
	s.t.Helper()
	code := s.want(200, bootAdmin, "POST", "/pairing", "")["code"].(string)
	token = s.want(200, "", "POST", "/pairing/claim", `{"code":"`+code+`"}`)["token"].(string)
	return s.want(200, token, "GET", "/devices/self", "")["id"].(string), token
}

func (s *liveServer) lose(id string) {
	s.t.Helper()
	s.want(200, bootAdmin, "POST", "/admin/devices/"+id+"/revoke", `{"reason":"lost"}`)
}

func devicePlace(t *testing.T) (base string, env []string) {
	t.Helper()
	base, env = editPlace(t)
	// The database gets a folder of its own, which goes back as a whole.
	for _, d := range []string{"state", "devices"} {
		if err := os.Mkdir(filepath.Join(base, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(filepath.Join(base, "s.db"), filepath.Join(base, "state", "s.db")); err != nil {
		t.Fatal(err)
	}
	return base, append(env, "MMV_DB_PATH="+filepath.Join(base, "state", "s.db"), "MMV_DEVICES_DIR="+filepath.Join(base, "devices"))
}

// The steps of an update that is taken back: the library goes back as a whole, the
// list of devices does not, and a device that was cut off stays out all the way.
func TestRevokedStaysOutWhenTheLibraryGoesBack(t *testing.T) {
	t.Parallel()
	base, env := devicePlace(t)
	state, kept := filepath.Join(base, "state"), filepath.Join(base, "kept")

	first := serveWith(t, env) // the setting alone makes no list
	first.guarded()
	first.want(503, bootAdmin, "POST", "/pairing", "")
	if code, out := command(t, env, "devices-reset"); code == 0 {
		t.Fatal("emptied while in use:", out)
	}
	first.kill()
	if code, out := command(t, env, "devices-reset"); code != 0 {
		t.Fatal(out)
	}

	s := serveWith(t, env)
	lostID, lost := s.connect()
	_, stays := s.connect()
	s.kill()
	if err := os.CopyFS(kept, os.DirFS(state)); err != nil {
		t.Fatal(err)
	}

	s = serveWith(t, env)
	s.lose(lostID)
	s.kill() // right after it was reported
	if err := os.RemoveAll(state); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(state, os.DirFS(kept)); err != nil {
		t.Fatal(err)
	}

	// Back on a server that has the list, one that does not know it, and up again.
	for _, step := range []struct {
		name    string
		env     []string
		revoked int
		others  int
	}{{"back", env, 401, 200}, {"without the list", append(env, "MMV_DEVICES_DIR="), 401, 401}, {"up again", env, 401, 200}} {
		s = serveWith(t, step.env)
		s.guarded()
		s.want(step.revoked, lost, "GET", "/scan", "")
		s.want(step.others, stays, "GET", "/scan", "")
		s.kill()
	}

	if code, out := command(t, env, "devices-reset"); code == 0 || !strings.Contains(out, "1 台") {
		t.Fatal("emptied without consent:", out)
	}
	if code, out := command(t, env, "devices-reset", "--yes"); code != 0 {
		t.Fatal(out)
	}
	s = serveWith(t, env)
	s.guarded()
	s.want(401, stays, "GET", "/scan", "")
}

// Two servers on different libraries, but with one list.
func TestSecondServerDoesNotUseTheList(t *testing.T) {
	t.Parallel()
	_, env := devicePlace(t)
	_, other := devicePlace(t)
	if code, out := command(t, env, "devices-reset"); code != 0 {
		t.Fatal(out)
	}
	s := serveWith(t, env)
	id, token := s.connect()
	for _, e := range env {
		if strings.HasPrefix(e, "MMV_DEVICES_DIR=") {
			other = append(other, e)
		}
	}
	second := serveWith(t, other)
	second.guarded()
	second.want(503, token, "GET", "/scan", "")
	s.want(200, token, "GET", "/scan", "")
	s.lose(id)
	second.want(503, token, "GET", "/scan", "")
	s.want(401, token, "GET", "/scan", "")
}

func TestDevicesNeedBothSharedTokens(t *testing.T) {
	t.Parallel()
	_, env := devicePlace(t)
	for _, name := range []string{"MMV_API_TOKEN=", "MMV_ADMIN_TOKEN="} {
		if code, out := command(t, append(env, "MMV_MOUNTS=", name)); code == 0 || !strings.Contains(out, "MMV_DEVICES_DIR requires") {
			t.Fatal(name, code, out)
		}
	}
}
