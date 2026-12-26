package mover

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// These run the image, with the settings that a real one would have: no network, no
// capabilities, nothing writable but the library and the folder of the socket. The
// image also has this test program, because it has nothing else to send a request.

type compose struct {
	*place
	file, project string
}

func image(t testing.TB) string {
	t.Helper()
	name := os.Getenv("MMV_LAB_IMAGE")
	if name == "" {
		t.Fatal("MMV_LAB_IMAGE must name the image")
	}
	return name
}

func (p *place) binds(readOnlySocket bool) []map[string]any {
	fixed := map[string]any{"create_host_path": false}
	return []map[string]any{
		{"type": "bind", "source": p.lib, "target": "/library", "bind": fixed},
		{"type": "bind", "source": p.run, "target": "/run/mover", "read_only": readOnlySocket, "bind": fixed},
	}
}

// up writes a compose file. JSON is YAML too.
func up(p *place, marker string) *compose {
	p.Helper()
	c := &compose{p, filepath.Join(p.dir, "compose.yaml"), "mmvlab" + strings.ToLower(filepath.Base(p.dir))}
	raw, err := json.Marshal(map[string]any{"services": map[string]any{"mover": map[string]any{
		"image": image(p), "command": []string{"mover"}, "restart": "no", "network_mode": "none",
		"user": fmt.Sprintf("%d:%d", moverUID, moverUID), "group_add": []string{fmt.Sprint(socketGID)},
		"read_only": true, "cap_drop": []string{"ALL"}, "security_opt": []string{"no-new-privileges:true"},
		"mem_limit": "128m", "pids_limit": 64,
		"environment": map[string]string{"MMV_MOVER_ALLOW_UID": fmt.Sprint(viewerUID), "MMV_MOVER_MARKER": marker},
		"volumes":     p.binds(false),
		"healthcheck": map[string]any{"test": []string{"CMD", "/usr/local/bin/media-mix-viewer", "mover-health"}, "interval": "1s", "timeout": "5s", "retries": 3},
	}}})
	ck(p, err)
	ck(p, os.WriteFile(c.file, raw, 0o600))
	p.Cleanup(func() { _, _ = c.compose("down", "--timeout", "5") })
	if out, err := c.compose("up", "-d"); err != nil {
		p.Fatal(out)
	}
	return c
}

func (c *compose) compose(args ...string) (string, error) {
	out, err := exec.Command("docker", append([]string{"compose", "-p", c.project, "-f", c.file}, args...)...).CombinedOutput()
	return string(out), err
}

func (c *compose) id() string {
	c.Helper()
	out, err := exec.Command("docker", "compose", "-p", c.project, "-f", c.file, "ps", "-aq", "mover").Output()
	ck(c, err)
	return strings.TrimSpace(string(out))
}

func (c *compose) health(want string) {
	c.Helper()
	got := ""
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if got = sh(c, "docker", "inspect", "--format", "{{.State.Status}} {{.State.Health.Status}}", c.id()); got == "running "+want {
			return
		}
	}
	out, _ := c.compose("logs")
	c.Fatalf("%s, want %s\n%s", got, want, out)
}

// other runs a second container beside the mover, and gives its exit code.
func (p *place) other(user string, groups []string, readOnlySocket bool, entry string, env []string, args ...string) (int, string) {
	p.Helper()
	all := []string{"run", "--rm", "--network", "none", "--user", user, "--read-only", "--security-opt", "no-new-privileges", "--entrypoint", entry}
	if !strings.HasPrefix(user, "0:") {
		all = append(all, "--cap-drop", "ALL")
	}
	for _, g := range groups {
		all = append(all, "--group-add", g)
	}
	for _, e := range env {
		all = append(all, "-e", e)
	}
	socket := "type=bind,source=" + p.run + ",target=/run/mover"
	if readOnlySocket {
		socket += ",readonly"
	}
	all = append(all, "--mount", socket)
	if !readOnlySocket {
		all = append(all, "--mount", "type=bind,source="+p.lib+",target=/library")
	}
	c := exec.Command("docker", append(append(all, image(p)), args...)...)
	out, _ := c.CombinedOutput()
	return c.ProcessState.ExitCode(), string(out)
}

func (p *place) client(user string, groups []string, method, path string, body any) (int, string) {
	p.Helper()
	raw, err := json.Marshal(body)
	ck(p, err)
	return p.other(user, groups, true, "/mover.test", []string{"MMV_TEST_ROLE=client"}, method, path, string(raw))
}

func pair(uid int) string { return fmt.Sprintf("%d:%d", uid, uid) }

func TestL2TwoBinds(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		p.add("a.cbz")
		// The trash comes from the same disk, but as a mount of its own.
		apart := filepath.Join(p.disk, "trash apart")
		sh(t, "cp", "-a", filepath.Join(p.lib, trashFolder), apart)
		before := p.tree()
		out, err := exec.Command("docker", "run", "--rm", "--network", "none", "--user", pair(moverUID), "--group-add", fmt.Sprint(socketGID),
			"-e", "MMV_MOVER_ALLOW_UID="+fmt.Sprint(viewerUID), "-e", "MMV_MOVER_MARKER="+markerHex,
			"--mount", "type=bind,source="+p.lib+",target=/library", "--mount", "type=bind,source="+apart+",target=/library/"+trashFolder,
			"--mount", "type=bind,source="+p.run+",target=/run/mover", image(t), "mover").CombinedOutput()
		// Only the mover says so. Docker itself would fail in other words.
		if err == nil || !strings.Contains(string(out), trashFolder+" を開けません") {
			t.Fatal(err, string(out))
		}
		p.same("two binds", before)
		if left, _ := os.ReadDir(p.run); len(left) != 0 {
			t.Fatal("a socket was made")
		}
	})
}

func TestL3L4L6Containers(t *testing.T) {
	needLab(t)
	p := newPlace(t, "ext4", 128)
	b := p.add("s/b.cbz")
	c := up(p, markerHex)
	c.health("healthy") // L4: Docker itself says so
	group := []string{fmt.Sprint(socketGID)}

	t.Run("L3", func(t *testing.T) {
		if got := sh(t, "stat", "-c", "%a %u %g %F", filepath.Join(p.run, "mover.sock")); got != fmt.Sprintf("660 %d %d socket", moverUID, socketGID) {
			t.Fatal(got)
		}
		if code, out := p.client(pair(viewerUID), group, "GET", "/v1/status", nil); code != 0 || !strings.HasPrefix(out, "200 ") || !strings.Contains(out, `"ready":true`) {
			t.Fatal(code, out)
		}
		if code, out := p.client(pair(viewerUID), nil, "GET", "/v1/status", nil); code != 3 || !strings.Contains(out, "permission denied") {
			t.Fatal(code, out)
		}
	})
	t.Run("L4", func(t *testing.T) {
		before := p.tree()
		n := newNumber()
		for path, body := range map[string]any{"trash": request(n, b), "restore": map[string]any{"number": n}, "lookup": map[string]any{"numbers": []number{n}},
			"inspect": map[string]any{"items": []inspectRequest{{b.id, []byte(b.rel)}}}} {
			if code, out := p.client(pair(moverUID), nil, "POST", "/v1/"+path, body); code != 0 || !strings.HasPrefix(out, "403 ") {
				t.Fatal(path, code, out)
			}
		}
		if code, out := p.client(pair(moverUID), nil, "GET", "/v1/status", nil); code != 0 || !strings.HasPrefix(out, "200 ") {
			t.Fatal(code, out)
		}
		for _, uid := range []int{otherUID, 0} {
			if code, out := p.client(pair(uid), group, "GET", "/v1/status", nil); code != 3 || strings.Contains(out, "permission denied") {
				t.Fatal("not hung up on", uid, code, out)
			}
		}
		// From the host: root is hung up on, and root as the user of the mover is not.
		curl := []string{"curl", "-sS", "--max-time", "10", "--unix-socket", filepath.Join(p.run, "mover.sock"), "http://mover/v1/status"}
		if out, err := exec.Command(curl[0], curl[1:]...).CombinedOutput(); err == nil {
			t.Fatal("root got", string(out))
		}
		out := sh(t, "setpriv", append([]string{fmt.Sprintf("--reuid=%d", moverUID), fmt.Sprintf("--regid=%d", moverUID), "--clear-groups", "--no-new-privs"}, curl...)...)
		if !strings.Contains(out, `"ready":true`) {
			t.Fatal(out)
		}
		p.same("those who may not", before)

		// The viewer may do everything.
		for _, q := range []struct {
			path string
			body any
			want string
		}{
			{"inspect", map[string]any{"items": []inspectRequest{{b.id, []byte(b.rel)}}}, fmt.Sprintf(`"inode":%d`, b.Inode)},
			{"trash", request(n, b), `"state":"trashed"`},
			{"lookup", map[string]any{"numbers": []number{n}}, `"state":"trashed"`},
			{"restore", map[string]any{"number": n}, `"state":"restored"`},
		} {
			if code, out := p.client(pair(viewerUID), group, "POST", "/v1/"+q.path, q.body); code != 0 || !strings.HasPrefix(out, "200 ") || !strings.Contains(out, q.want) {
				t.Fatal(q.path, code, out)
			}
		}
		if code, out := p.client(pair(viewerUID), group, "GET", "/v1/items", nil); code != 0 || !strings.HasPrefix(out, "200 ") {
			t.Fatal(code, out)
		}
		p.onlyAt(b, b.rel)
	})
	t.Run("L6", func(t *testing.T) {
		inside := sh(t, "docker", "exec", "-e", "MMV_TEST_ROLE=network", c.id(), "/mover.test", "1.1.1.1:443")
		if inside != "lo reached: false" {
			t.Fatal(inside)
		}
		// The same program does see a network where there is one.
		outside := sh(t, "docker", "run", "--rm", "-e", "MMV_TEST_ROLE=network", "--entrypoint", "/mover.test", image(t), "1.1.1.1:443")
		if !strings.Contains(outside, "eth0") || !strings.Contains(outside, "reached: true") {
			t.Fatal(outside)
		}
	})
	t.Run("L10", func(t *testing.T) {
		// A container sees the journal as well: it neither wonders here nor starts there.
		if log := sh(t, "docker", "logs", c.id()); strings.Contains(log, "journal") {
			t.Fatal(log)
		}
		q := bare(t, "ext4", 64)
		sh(t, "umount", q.disk)
		sh(t, "mkfs.ext4", "-F", "-O", "^has_journal", q.dev)
		sh(t, "mount", q.dev, q.lib)
		ck(t, os.Chown(q.lib, moverUID, moverUID))
		before := q.tree()
		out, err := exec.Command("docker", "run", "--rm", "--network", "none", "--user", pair(moverUID), "-e", "MMV_MOVER_ALLOW_UID="+fmt.Sprint(viewerUID),
			"--mount", "type=bind,source="+q.lib+",target=/library", image(t), "mover", "init").CombinedOutput()
		if err == nil || !strings.Contains(string(out), "journal がありません") {
			t.Fatal(err, string(out))
		}
		q.same("no journal", before)
	})
	t.Run("L4 wrong marker", func(t *testing.T) {
		q := newPlace(t, "ext4", 128)
		up(q, strings.Repeat("1", 32)).health("unhealthy")
	})
}

func TestL5OneAtATime(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		b := p.add("s/b.cbz")
		c := up(p, markerHex)
		c.health("healthy")
		group := []string{fmt.Sprint(socketGID)}
		n := newNumber()
		if code, out := p.client(pair(viewerUID), group, "POST", "/v1/trash", request(n, b)); code != 0 || !strings.Contains(out, `"state":"trashed"`) {
			t.Fatal(code, out)
		}
		socket := func() string { return sh(t, "stat", "-c", "%i %a %u %g %z", filepath.Join(p.run, "mover.sock")) }
		before, sock := p.tree(), socket()
		env := []string{"MMV_MOVER_ALLOW_UID=" + fmt.Sprint(viewerUID), "MMV_MOVER_MARKER=" + markerHex}
		for args, want := range map[string]int{"mover": 75, "mover return-all": 75, "mover init": 1} {
			if code, out := p.other(pair(moverUID), group, false, "/usr/local/bin/media-mix-viewer", env, strings.Fields(args)...); code != want {
				t.Fatal(args, code, out)
			}
			p.same(args, before)
			if now := socket(); now != sock {
				t.Fatalf("%s: the socket was %s, is %s", args, sock, now)
			}
		}
		c.health("healthy")

		sh(t, "docker", "kill", "--signal", "KILL", c.id())
		sh(t, "docker", "start", c.id())
		c.health("healthy")
		if code, out := p.client(pair(viewerUID), group, "POST", "/v1/restore", map[string]any{"number": n}); code != 0 || !strings.Contains(out, `"state":"restored"`) {
			t.Fatal(code, out)
		}
		p.onlyAt(b, b.rel)

		sh(t, "docker", "stop", c.id())
		ck(t, os.Remove(filepath.Join(p.lib, trashFolder, lockFile)))
		before = p.tree()
		for _, args := range []string{"mover", "mover return-all"} {
			if code, out := p.other(pair(moverUID), group, false, "/usr/local/bin/media-mix-viewer", env, strings.Fields(args)...); code != 1 || !strings.Contains(out, lockFile) {
				t.Fatal(args, code, out)
			}
		}
		p.same("no lock", before)
	})
}
