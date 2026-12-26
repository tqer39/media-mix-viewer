package mover

// The lab: disk images on loop devices, and movers that really run as another user.
// It needs root and MMV_LAB=1, and is meant for a machine that is thrown away.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const (
	moverUID  = 12001 // also the owner and group of the books
	viewerUID = 65532
	otherUID  = 12003
	socketGID = 12099
	shelfGID  = 12050 // a group of the books that the mover and the viewer are in
	markerHex = "00112233445566778899aabbccddeeff"
)

var fileSystems = []string{"ext4", "xfs"}

func TestMain(m *testing.M) {
	switch os.Getenv("MMV_TEST_ROLE") {
	case "mover":
		moverRole()
	case "client":
		clientRole()
	case "network":
		networkRole()
	}
	os.Exit(m.Run())
}

// moverRole is the mover itself. With MMV_TEST_STEPS it stops after every step
// until the test lets it go on.
func moverRole() {
	if os.Getenv("MMV_TEST_STEPS") != "" {
		out, in := os.NewFile(3, "steps"), os.NewFile(4, "go on")
		step = func(name string) {
			if _, err := fmt.Fprintln(out, name); err != nil {
				os.Exit(9)
			}
			if _, err := in.Read(make([]byte, 1)); err != nil {
				os.Exit(9) // the test is gone
			}
		}
	}
	for name, d := range map[string]*time.Duration{"MMV_TEST_TICK": &tick, "MMV_TEST_DAILY": &daily, "MMV_TEST_WRITE": &writeLimit, "MMV_TEST_QUIET": &ownerQuiet} {
		if ms, err := strconv.Atoi(os.Getenv(name)); err == nil {
			*d = time.Duration(ms) * time.Millisecond
		}
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	command := ""
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	cfg, err := Load(os.LookupEnv, command != "init")
	if err == nil {
		switch command {
		case "init":
			marker := markerHex
			if other := os.Getenv("MMV_TEST_INIT"); other != "" {
				marker = other
			}
			err = Init(cfg, marker, os.Stdout)
		case "return-all":
			err = ReturnAll(cfg, log, os.Stdout)
		default:
			ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
			defer stop()
			err = Run(ctx, cfg, log)
		}
	}
	switch {
	case errors.Is(err, ErrBusy):
		fmt.Fprintln(os.Stderr, err)
		os.Exit(75)
	case err != nil:
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// clientRole sends one request, for containers without any other program.
func clientRole() {
	code, body, err := send(func(ctx context.Context) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", DefaultSocket)
	}, os.Args[1], os.Args[2], []byte(os.Args[3]))
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(3)
	}
	fmt.Println(code, strings.TrimSpace(string(body)))
	os.Exit(0)
}

// networkRole lists the interfaces and tries to get out.
func networkRole() {
	all, err := net.Interfaces()
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(3)
	}
	for _, i := range all {
		fmt.Print(i.Name, " ")
	}
	c, err := net.DialTimeout("tcp", os.Args[1], 5*time.Second)
	if err == nil {
		_ = c.Close()
	}
	fmt.Println("reached:", err == nil)
	os.Exit(0)
}

func send(dial func(context.Context) (net.Conn, error), method, path string, body []byte) (int, []byte, error) {
	tr := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) }}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(context.Background(), method, "http://mover"+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	res, err := (&http.Client{Transport: tr, Timeout: time.Minute}).Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	return res.StatusCode, raw, err
}

func needLab(t *testing.T) {
	t.Helper()
	if os.Getenv("MMV_LAB") != "1" {
		t.Skip("set MMV_LAB=1, as root on a throw-away Linux machine")
	}
	if os.Geteuid() != 0 {
		t.Fatal("the lab needs root")
	}
}

func ck(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func sh(t testing.TB, name string, args ...string) string {
	t.Helper()
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %q: %v\n%s", name, args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// untidy reports a failed clean-up. After a real failure it is only a remark, so that
// what caught a broken mover is not mistaken for this.
func untidy(t testing.TB, format string, args ...any) {
	t.Helper()
	if t.Failed() {
		t.Logf("after the failure: "+format, args...)
		return
	}
	t.Errorf("only the clean-up failed: "+format, args...)
}

func labDir(t testing.TB) string {
	t.Helper()
	dir, err := os.MkdirTemp(os.Getenv("MMV_LAB_DIR"), "lab")
	ck(t, err)
	ck(t, os.Chmod(dir, 0o755))
	t.Cleanup(func() {
		// Never remove through a mount that could not be taken off.
		if raw, _ := os.ReadFile("/proc/self/mounts"); strings.Contains(string(raw), dir+"/") {
			untidy(t, "still mounted below %s", dir)
			return
		}
		_ = os.RemoveAll(dir)
	})
	return dir
}

// place is one disk with a library, which is a bind mount as in a container.
type place struct {
	testing.TB
	fs, dir, dev, disk, lib, run string
	made                         int
}

func newPlace(t testing.TB, fs string, megabytes int) *place {
	t.Helper()
	p := bare(t, fs, megabytes)
	p.library()
	return p
}

// bare has a disk and no library yet.
func bare(t testing.TB, fs string, megabytes int) *place {
	t.Helper()
	p := &place{TB: t, fs: fs, dir: labDir(t)}
	p.disk, p.lib, p.run = filepath.Join(p.dir, "disk"), filepath.Join(p.dir, "library"), filepath.Join(p.dir, "run")
	for _, d := range []string{p.disk, p.lib, p.run} {
		ck(t, os.Mkdir(d, 0o755))
	}
	ck(t, os.Chown(p.run, moverUID, socketGID))
	ck(t, os.Chmod(p.run, 0o750|os.ModeSetgid))
	img := filepath.Join(p.dir, "image")
	f, err := os.Create(img)
	ck(t, err)
	ck(t, f.Truncate(int64(megabytes)<<20))
	ck(t, f.Close())
	sh(t, "mkfs."+fs, img)
	p.attach()
	t.Cleanup(p.detach)
	return p
}

func (p *place) attach() {
	p.Helper()
	p.dev = sh(p, "losetup", "--find", "--show", filepath.Join(p.dir, "image"))
	p.mount(p.dev)
}

func (p *place) mount(dev string) {
	p.Helper()
	sh(p, "mount", dev, p.disk)
	if _, err := os.Stat(filepath.Join(p.disk, "books")); err == nil {
		sh(p, "mount", "--bind", filepath.Join(p.disk, "books"), p.lib)
	}
}

func (p *place) unmount() {
	for _, d := range []string{p.lib, p.disk} {
		for exec.Command("mountpoint", "-q", d).Run() == nil {
			if out, err := exec.Command("umount", d).CombinedOutput(); err != nil {
				untidy(p, "umount %s: %s", d, out)
				return
			}
		}
	}
}

// release unmounts the disk, which is dev, and waits until the system has let go of it. A process with
// mounts of its own, like one that another test has just started, may have taken along a
// copy of this mount. Then umount succeeds here while the disk is still in use, and its
// journal is not closed. Only an exclusive open tells.
func (p *place) release(dev string) {
	p.Helper()
	p.unmount()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		h, err := unix.Open(dev, unix.O_RDONLY|unix.O_EXCL|unix.O_CLOEXEC, 0)
		if err == nil {
			ck(p, unix.Close(h))
			return
		}
		if !errors.Is(err, unix.EBUSY) || time.Now().After(end) {
			p.Fatalf("%s is not free after umount: %v, mounted for %q", dev, err, holders(dev))
		}
	}
}

// holders are the processes that see dev mounted.
func holders(dev string) (found []string) {
	all, _ := filepath.Glob("/proc/[0-9]*/mountinfo")
	for _, name := range all {
		if raw, err := os.ReadFile(name); err == nil && strings.Contains(string(raw), " "+dev+" ") {
			comm, _ := os.ReadFile(filepath.Join(filepath.Dir(name), "comm"))
			found = append(found, filepath.Base(filepath.Dir(name))+" "+strings.TrimSpace(string(comm)))
		}
	}
	return found
}

func (p *place) detach() {
	p.unmount()
	if p.dev != "" {
		if out, err := exec.Command("losetup", "-d", p.dev).CombinedOutput(); err != nil {
			untidy(p, "losetup -d: %s", out)
		}
		p.dev = ""
	}
}

func (p *place) library() {
	p.Helper()
	books := filepath.Join(p.disk, "books")
	ck(p, os.Mkdir(books, 0o755))
	ck(p, os.Chown(books, moverUID, moverUID))
	sh(p, "mount", "--bind", books, p.lib)
	if code, out := p.command("init"); code != 0 {
		p.Fatal(code, out)
	}
	p.put(ownerFile, ownedBy(theOwner))
}

type book struct {
	rel, id, hash string
	identity
}

func hashOf(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

// add writes a dummy: no command of the mover looks inside.
func (p *place) add(rel string) book {
	p.Helper()
	raw := make([]byte, 3000)
	_, _ = rand.Read(raw)
	return p.addRaw(rel, raw)
}

func (p *place) addRaw(rel string, raw []byte) book {
	p.Helper()
	full := filepath.Join(p.lib, rel)
	p.folders(filepath.Dir(rel))
	ck(p, os.WriteFile(full, raw, 0o640))
	ck(p, os.Chown(full, moverUID, moverUID))
	p.made++
	at := time.Unix(1700000000+int64(p.made), 123456789)
	ck(p, os.Chtimes(full, at, at))
	return p.known(rel)
}

// known reads a file that is there as a book.
func (p *place) known(rel string) book {
	p.Helper()
	full := filepath.Join(p.lib, rel)
	raw, err := os.ReadFile(full)
	ck(p, err)
	var st unix.Stat_t
	ck(p, unix.Lstat(full, &st))
	return book{rel, bookID(rel), hashOf(raw), identityOf(&st)}
}

func (p *place) folders(rel string) {
	p.Helper()
	at := p.lib
	for _, part := range strings.Split(rel, "/") {
		at = filepath.Join(at, part)
		if err := os.Mkdir(at, 0o755); err == nil {
			ck(p, os.Chown(at, moverUID, moverUID))
		} else if !errors.Is(err, fs.ErrExist) {
			p.Fatal(err)
		}
	}
}

// tree is everything in the library and the trash, down to the inode.
func (p *place) tree() map[string]string {
	p.Helper()
	all := map[string]string{}
	ck(p, filepath.WalkDir(p.lib, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		var st unix.Stat_t
		if err := unix.Lstat(path, &st); err != nil {
			return err
		}
		rel, _ := filepath.Rel(p.lib, path)
		text := fmt.Sprintf("%o %d:%d", st.Mode, st.Uid, st.Gid)
		if d.Type().IsRegular() {
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			text += fmt.Sprintf(" %d %d %d %s", st.Ino, st.Size, st.Mtim.Nano(), hashOf(raw))
		}
		all[rel] = text
		return nil
	}))
	return all
}

// where lists every file with the bytes of the book.
func (p *place) where(b book) (found []string) {
	p.Helper()
	for name, text := range p.tree() {
		if strings.HasSuffix(text, " "+b.hash) {
			found = append(found, name)
		}
	}
	slices.Sort(found)
	return found
}

func inTrash(n number) string { return filepath.Join(trashFolder, n.book()) }

func (p *place) onlyAt(b book, name string) {
	p.Helper()
	if at := p.where(b); !slices.Equal(at, []string{name}) {
		p.Fatalf("%q is at %q, want %q", b.rel, at, name)
	}
}

func (p *place) same(what string, before map[string]string) {
	p.Helper()
	if after := p.tree(); !maps.Equal(before, after) {
		for name := range maps.Keys(before) {
			if before[name] != after[name] {
				p.Errorf("%s: %q was %q, is %q", what, name, before[name], after[name])
			}
		}
		for name := range maps.Keys(after) {
			if _, ok := before[name]; !ok {
				p.Errorf("%s: %q is new: %q", what, name, after[name])
			}
		}
		p.FailNow()
	}
}

func (p *place) recordOf(n number) *record {
	p.Helper()
	raw, err := os.ReadFile(filepath.Join(p.lib, trashFolder, string(n)+recordSuffix))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	ck(p, err)
	r, err := decodeRecord(raw, n)
	ck(p, err)
	return &r
}

func (p *place) put(name string, raw []byte) {
	p.Helper()
	full := filepath.Join(p.lib, trashFolder, name)
	ck(p, os.WriteFile(full, raw, 0o600))
	ck(p, os.Chown(full, moverUID, moverUID))
}

func newNumber() number {
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	return number(hex.EncodeToString(raw))
}

func (p *place) env(more ...string) []string {
	return append([]string{"MMV_TEST_ROLE=mover", "MMV_TEST_TICK=300", "MMV_MOVER_LIBRARY=" + p.lib, "MMV_MOVER_SOCKET=" + filepath.Join(p.run, "mover.sock"),
		"MMV_MOVER_ALLOW_UID=" + strconv.Itoa(viewerUID), "MMV_MOVER_MARKER=" + markerHex}, more...)
}

func (p *place) program(args, env []string) *exec.Cmd {
	c := exec.Command(os.Args[0], args...)
	c.Env = p.env(env...)
	c.Dir = "/"
	c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: moverUID, Gid: moverUID, Groups: []uint32{socketGID, shelfGID}}}
	return c
}

// command runs init or return-all, or a mover that is expected to end by itself.
func (p *place) command(name string, env ...string) (int, string) {
	p.Helper()
	args := []string{name}
	if name == "" {
		args = nil
	}
	c := p.program(args, env)
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	ck(p, c.Start())
	late := time.AfterFunc(time.Minute, func() { _ = c.Process.Kill() })
	defer late.Stop()
	_ = c.Wait()
	return c.ProcessState.ExitCode(), out.String()
}

// running is a mover that a test talks to.
type running struct {
	*place
	c    *exec.Cmd
	log  *lockedBuffer
	over chan struct{}

	mu   sync.Mutex
	hook func(step string) bool // false ends the mover there
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(raw []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(raw)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// launch starts a mover. hook sees every step from the start.
func (p *place) launch(hook func(string) bool, env ...string) *running {
	p.Helper()
	return p.follow(p.program(nil, env), hook)
}

// follow starts c, which is a mover or runs one, and holds it at every step.
func (p *place) follow(c *exec.Cmd, hook func(string) bool) *running {
	p.Helper()
	m := &running{place: p, c: c, log: &lockedBuffer{}, over: make(chan struct{}), hook: hook}
	m.c.Env = append(m.c.Env, "MMV_TEST_STEPS=1")
	m.c.Stdout, m.c.Stderr = m.log, m.log
	stepsOut, stepsIn, err := os.Pipe()
	ck(p, err)
	goOut, goIn, err := os.Pipe()
	ck(p, err)
	m.c.ExtraFiles = []*os.File{stepsIn, goOut}
	ck(p, m.c.Start())
	_, _ = stepsIn.Close(), goOut.Close()
	go func() {
		defer func() { _, _ = stepsOut.Close(), goIn.Close() }()
		for in := bufio.NewScanner(stepsOut); in.Scan(); {
			m.mu.Lock()
			hook := m.hook
			m.mu.Unlock()
			if hook != nil && !hook(in.Text()) {
				_ = m.c.Process.Kill()
				return
			}
			if _, err := goIn.Write([]byte{1}); err != nil {
				return
			}
		}
	}()
	go func() { _ = m.c.Wait(); close(m.over) }()
	p.Cleanup(m.kill)
	return m
}

func (m *running) at(hook func(string) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.hook = hook
}

func (p *place) start(env ...string) *running {
	p.Helper()
	m := p.launch(nil, env...)
	m.wait(true)
	return m
}

func (m *running) wait(ready bool) status {
	m.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		select {
		case <-m.over:
			m.Fatal("the mover ended:", m.log)
		default:
		}
		if s, err := m.status(); err == nil && s.Ready == ready && (ready || s.Reason != "起動しています") {
			return s
		}
	}
	m.Fatalf("not ready=%v in time: %s", ready, m.log)
	return status{}
}

func (m *running) kill() { _ = m.c.Process.Kill(); <-m.over }

func (m *running) dead() {
	m.Helper()
	select {
	case <-m.over:
	case <-time.After(30 * time.Second):
		m.Fatal("the mover did not end:", m.log)
	}
}

func (m *running) stop() {
	m.Helper()
	ck(m, m.c.Process.Signal(syscall.SIGTERM))
	m.dead()
	if m.c.ProcessState.ExitCode() != 0 {
		m.Fatal(m.c.ProcessState, m.log)
	}
}

// as connects to the socket as another user. The thread that changed its user is
// not used for anything else afterwards.
func (p *place) as(uid, gid int, groups ...uint32) func(context.Context) (net.Conn, error) {
	return func(context.Context) (net.Conn, error) {
		type result struct {
			c   net.Conn
			err error
		}
		done := make(chan result, 1)
		go func() {
			runtime.LockOSThread() // and never unlocked: the thread ends with this function
			err := setThreadUser(uid, gid, groups)
			var c net.Conn
			if err == nil {
				c, err = net.DialTimeout("unix", filepath.Join(p.run, "mover.sock"), 10*time.Second)
			}
			done <- result{c, err}
		}()
		r := <-done
		return r.c, r.err
	}
}

func (p *place) viewer() func(context.Context) (net.Conn, error) {
	return p.as(viewerUID, viewerUID, socketGID)
}

func (m *running) status() (s status, err error) {
	code, raw, err := send(m.as(moverUID, moverUID), "GET", "/v1/status", nil)
	if err == nil && code != http.StatusOK {
		err = fmt.Errorf("status %d", code)
	}
	if err == nil {
		err = json.Unmarshal(raw, &s)
	}
	return s, err
}

// ask sends a command as the viewer. ok is false if the mover died over it.
func ask[R any](m *running, path string, body any) (r R, ok bool) {
	m.Helper()
	raw, err := json.Marshal(body)
	ck(m, err)
	code, raw, err := send(m.viewer(), "POST", path, raw)
	if err != nil {
		_, _ = fmt.Fprintf(m.log, "(the test: %s: %v)\n", path, err)
		return r, false
	}
	var a struct {
		Marker number          `json:"marker"`
		Reason string          `json:"reason"`
		Item   json.RawMessage `json:"item"`
		Items  json.RawMessage `json:"items"`
	}
	ck(m, json.Unmarshal(raw, &a))
	if code != http.StatusOK || a.Marker != markerHex {
		m.Fatalf("%s: %d %s\n%s", path, code, raw, m.log)
	}
	if a.Item == nil {
		a.Item = a.Items
	}
	ck(m, json.Unmarshal(a.Item, &r))
	return r, true
}

func request(n number, b book) trashRequest { return requestOf(theOwner, n, b) }

func requestOf(who ownerID, n number, b book) trashRequest {
	return trashRequest{n, b.id, []byte(b.rel), b.identity, &who}
}

func (m *running) trash(n number, b book) result {
	m.Helper()
	r, ok := ask[result](m, "/v1/trash", request(n, b))
	if !ok {
		m.Fatal("no answer:", m.log)
	}
	return r
}

func (m *running) restore(n number) result {
	m.Helper()
	r, ok := ask[result](m, "/v1/restore", map[string]any{"number": n})
	if !ok {
		m.Fatal("no answer:", m.log)
	}
	return r
}

func (m *running) lookup(n number) result {
	m.Helper()
	r, ok := ask[[]result](m, "/v1/lookup", map[string]any{"numbers": []number{n}})
	if !ok || len(r) != 1 {
		m.Fatal("no answer:", r, m.log)
	}
	return r[0]
}

func (m *running) is(r result, s state, why reason) {
	m.Helper()
	if r.State != s || r.Reason != why {
		m.Fatalf("%+v, want %s %q\n%s", r, s, why, m.log)
	}
}

// trashed puts a book in the trash, and restored takes it out again.
func (m *running) trashed(b book) number {
	m.Helper()
	n := newNumber()
	m.is(m.trash(n, b), stateTrashed, "")
	m.onlyAt(b, inTrash(n))
	return n
}

func (m *running) restored(n number, b book) {
	m.Helper()
	m.is(m.restore(n), stateRestored, "")
	m.onlyAt(b, b.rel)
	if now := m.known(b.rel); now != b {
		m.Fatalf("%+v came back as %+v", b, now)
	}
}
