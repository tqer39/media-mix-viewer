package mover

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// server is a real viewer that sees the library of a place, as its own user.
type server struct {
	*place
	c     *exec.Cmd
	log   *lockedBuffer
	base  string // empty until it listens
	state string // the folder of the database
	over  chan struct{}
}

const serverToken = "lab-admin-0123456789"

// view starts the viewer in the program that the variable names. state keeps the
// database between two of them. env are more settings.
func (p *place) view(variable, state string, env ...string) *server {
	p.Helper()
	program := os.Getenv(variable)
	if program == "" {
		p.Fatalf("%s must name the program of a viewer", variable)
	}
	s := &server{place: p, state: state, log: &lockedBuffer{}, over: make(chan struct{})}
	s.c = exec.Command(program)
	s.c.Env = []string{"MMV_LIBRARY_DIR=" + p.lib, "MMV_DB_PATH=" + filepath.Join(state, "library.db"), "MMV_CACHE_DIR=" + filepath.Join(state, "cache"),
		"MMV_API_TOKEN=lab-reader-0123456789", "MMV_ADMIN_TOKEN=" + serverToken, "MMV_LISTEN=127.0.0.1:0"}
	s.c.Env = append(s.c.Env, env...)
	s.c.Dir = "/"
	s.c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: viewerUID, Gid: viewerUID, Groups: []uint32{shelfGID, socketGID}}}
	s.c.Stdout, s.c.Stderr = s.log, s.log
	ck(p, s.c.Start())
	go func() { _ = s.c.Wait(); close(s.over) }()
	p.Cleanup(func() { _ = s.c.Process.Kill(); <-s.over })
	s.scanned()
	return s
}

// listening is the address at which the viewer itself listens, or "". The viewer lets the
// system choose the port: one that a test had chosen could go to another test before the
// viewer is ready for it. It does not log the choice, so this looks at its sockets.
func (s *server) listening() string {
	s.Helper()
	proc := fmt.Sprint("/proc/", s.c.Process.Pid)
	table, err := os.ReadFile(proc + "/net/tcp")
	if err != nil {
		return "" // it ended, which scanned tells
	}
	own := map[string]bool{}
	all, _ := filepath.Glob(proc + "/fd/*")
	for _, name := range all {
		if to, err := os.Readlink(name); err == nil {
			own[to] = true
		}
	}
	for _, line := range strings.Split(string(table), "\n") {
		// The number, here, there, the state (0A listens), and the inode as the tenth.
		f := strings.Fields(line)
		if len(f) < 10 || f[3] != "0A" || !own["socket:["+f[9]+"]"] {
			continue
		}
		port, err := strconv.ParseUint(strings.TrimPrefix(f[1], "0100007F:"), 16, 16)
		ck(s, err)
		return fmt.Sprint("127.0.0.1:", port)
	}
	return ""
}

func (s *server) call(method, path string, body, to any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(method, s.base+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+serverToken)
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Timeout: time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, err = io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %d %s", method, path, res.StatusCode, raw)
	}
	if to != nil {
		return json.Unmarshal(raw, to)
	}
	return nil
}

// scanned waits for the end of a scan. A viewer begins with one.
func (s *server) scanned() {
	s.Helper()
	for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		select {
		case <-s.over:
			s.Fatal("the viewer ended:", s.log)
		default:
		}
		if s.base == "" {
			addr := s.listening()
			if addr == "" {
				continue
			}
			s.base = "http://" + addr + "/api/v1"
		}
		var scan struct {
			Running    bool    `json:"running"`
			FinishedAt *string `json:"finishedAt"`
		}
		if s.call("GET", "/scan", nil, &scan) == nil && !scan.Running && scan.FinishedAt != nil {
			return
		}
	}
	s.Fatal("no scan in time:", s.log)
}

func (s *server) scan() {
	s.Helper()
	ck(s, s.call("POST", "/scan", nil, nil))
	s.scanned()
}

func (s *server) stop() {
	s.Helper()
	ck(s, s.c.Process.Signal(syscall.SIGTERM))
	select {
	case <-s.over:
	case <-time.After(30 * time.Second):
		s.Fatal("the viewer did not stop:", s.log)
	}
}

// rows is what a query finds in the database while no viewer runs.
func (s *server) rows(query string) (all []string) {
	s.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(s.state, "library.db"))
	ck(s, err)
	defer db.Close()
	found, err := db.Query(query)
	ck(s, err)
	defer found.Close()
	names, err := found.Columns()
	ck(s, err)
	for found.Next() {
		row, to := make([]any, len(names)), make([]any, len(names))
		for i := range row {
			to[i] = &row[i]
		}
		ck(s, found.Scan(to...))
		all = append(all, fmt.Sprintf("%q", row))
	}
	ck(s, found.Err())
	slices.Sort(all)
	return all
}

func (p *place) stateFolder() string {
	p.Helper()
	dir := filepath.Join(p.dir, "state")
	ck(p, os.Mkdir(dir, 0o700))
	ck(p, os.Chown(dir, viewerUID, viewerUID))
	return dir
}

// comic adds a book that a viewer can read, for the group that it is in.
func (p *place) comic(rel string) book {
	p.Helper()
	p.folders(filepath.Dir(rel))
	full := filepath.Join(p.lib, rel)
	p.made++ // so that no two have the same bytes
	testcbz.Write(p, full, append(testcbz.Mixed(), testcbz.Page{Name: "11.png", Width: 20 + p.made, Height: 90}))
	ck(p, os.Chown(full, moverUID, shelfGID))
	ck(p, os.Chmod(full, 0o640))
	return p.known(rel)
}

// Names are bytes. This one is Shift_JIS with a line break, which no string of JSON
// could carry.
func TestL9NotUTF8(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		name := "\x83\x65\x83\x58\x83\x67\n\x91\xe6\x82\x50\x8a\xaa.cbz"
		b := p.comic("series/" + name)
		p.comic("series/other.cbz")
		s := p.view("MMV_LAB_VIEWER", p.stateFolder())
		ck(t, s.call("PUT", "/books/"+b.id+"/progress", map[string]any{"page": 1, "completed": false}, nil))
		const query = "SELECT id,hex(rel_path),size,mtime_ns FROM books"
		s.stop()
		before := s.rows(query)
		if want := fmt.Sprintf("%X", b.rel); !slices.ContainsFunc(before, func(r string) bool { return strings.Contains(r, b.id) && strings.Contains(r, want) }) {
			t.Fatal("not registered under its bytes:", before)
		}
		m := p.start()
		n := m.trashed(b)
		s = p.view("MMV_LAB_VIEWER", s.state)
		s.stop()
		if now := s.rows(query); len(now) != 1 {
			t.Fatal(now)
		}
		// The mover hands the same bytes back.
		code, raw, err := send(m.viewer(), "GET", "/v1/items", nil)
		var list struct{ Items []item }
		if err != nil || code != 200 || json.Unmarshal(raw, &list) != nil || len(list.Items) != 1 || string(list.Items[0].Path) != b.rel || list.Items[0].ID != b.id {
			t.Fatal(code, string(raw), err)
		}
		m.restored(n, b)
		s = p.view("MMV_LAB_VIEWER", s.state)
		s.stop()
		if after := s.rows(query); !slices.Equal(before, after) {
			t.Fatalf("%q became %q", before, after)
		}
		// A folder may have such a name too, also if it has to be made again.
		deep := p.add("\x83\x65\n/\x83\x58/b.cbz")
		k := m.trashed(deep)
		ck(t, os.RemoveAll(filepath.Join(p.lib, "\x83\x65\n")))
		m.restored(k, deep)
		if r := s.rows("SELECT book_id,page FROM progress"); len(r) != 1 || !strings.Contains(r[0], b.id) {
			t.Fatal(r)
		}
	})
}

// A folder that was made again must let the viewer in, by its group alone.
func TestL21ViewerReads(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		p.comic("stays/a.cbz")
		one, two := p.comic("closed/one/b.cbz"), p.comic("closed/one/two/c.cbz")
		top := filepath.Join(p.lib, "closed")
		for _, d := range []string{"", "one", "one/two"} {
			ck(t, os.Chown(filepath.Join(top, d), moverUID, shelfGID))
			ck(t, os.Chmod(filepath.Join(top, d), 0o750|os.ModeSetgid))
		}
		s := p.view("MMV_LAB_VIEWER", p.stateFolder())
		s.stop()
		before := s.rows("SELECT * FROM books")
		if len(before) != 3 {
			t.Fatal(before)
		}
		m := p.start()
		n1, n2 := m.trashed(one), m.trashed(two)
		ck(t, os.RemoveAll(filepath.Join(top, "one")))
		// The viewer has to forget the two. If their rows stayed, they would be there in
		// the end also if it could not read the new folders.
		s = p.view("MMV_LAB_VIEWER", s.state)
		s.stop()
		if now := s.rows("SELECT id FROM books"); len(now) != 1 {
			t.Fatal(now)
		}
		m.restored(n2, two) // makes both folders
		m.restored(n1, one)
		s = p.view("MMV_LAB_VIEWER", s.state)
		s.stop()
		if after := s.rows("SELECT * FROM books"); !slices.Equal(before, after) {
			t.Fatalf("%q became %q\n%s", before, after, s.log)
		}
	})
}

// The scan and the tag of a place leave the trash alone, also if they cannot read it.
func TestLabViewerSkipsTrash(t *testing.T) {
	needLab(t)
	p := newPlace(t, "ext4", 64)
	a, b := p.comic("s/a.cbz"), p.comic("s/b.cbz")
	ck(t, os.WriteFile(filepath.Join(p.lib, ".mmv-owner"), []byte("someone's tag"), 0o644))
	m := p.start()
	m.trashed(b)
	m.stop()
	before := p.tree()
	s := p.view("MMV_LAB_VIEWER", p.stateFolder())
	s.scan()
	s.stop()
	if rows := s.rows("SELECT id FROM books"); len(rows) != 1 || !strings.Contains(rows[0], a.id) {
		t.Fatal(rows)
	}
	if strings.Contains(s.log.String(), "unreadable") || strings.Contains(s.log.String(), "mmv-trash") {
		t.Fatal(s.log)
	}
	p.same("a scan", before)
}

func TestL13BackToPreviousVersion(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		var books []book
		for i := range 6 {
			books = append(books, p.comic(fmt.Sprintf("series %d/b %d.cbz", i/2, i)))
		}
		s := p.view("MMV_LAB_VIEWER", p.stateFolder())
		group := func(kind, name string) string {
			t.Helper()
			var g struct{ ID string }
			body := map[string]any{"kind": kind, "name": name}
			if kind == "tag" {
				body["tagKind"] = "content"
			}
			ck(t, s.call("POST", "/groups", body, &g))
			return url.PathEscape(g.ID)
		}
		tag, list := group("tag", "手のタグ"), group("collection", "順")
		for i, b := range books {
			ck(t, s.call("PUT", "/books/"+b.id+"/progress", map[string]any{"page": i % 2, "completed": i == 3}, nil))
			ck(t, s.call("PUT", "/books/"+b.id+"/settings", map[string]any{"shift": true, "singlePages": []int{1}}, nil))
			ck(t, s.call("POST", "/books/"+b.id+"/segments", map[string]any{"title": "章", "startPage": 0, "endPage": 1}, nil))
			for _, g := range []string{tag, list} {
				ck(t, s.call("PUT", "/groups/"+g+"/books", map[string]any{"action": "add", "bookId": b.id, "segmentId": ""}, nil))
			}
		}
		s.stop()
		tables := s.rows("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'")
		all := func() map[string][]string {
			t.Helper()
			found := map[string][]string{}
			for _, name := range tables {
				name = strings.Trim(name, `[]"`)
				found[name] = s.rows(`SELECT * FROM "` + name + `"`)
			}
			return found
		}
		before, files := all(), p.tree()
		for _, name := range []string{"books", "pages", "progress", "group_members", "library_groups", "book_settings", "segments"} {
			if len(before[name]) == 0 {
				t.Fatal("nothing to lose in", name)
			}
		}

		m := p.start()
		for _, i := range []int{0, 1, 2, 5} { // a whole series, and parts
			m.trashed(books[i])
		}
		s = p.view("MMV_LAB_VIEWER", s.state) // forgets the four
		s.stop()
		if now := s.rows("SELECT id FROM books"); len(now) != 2 {
			t.Fatal(now)
		}
		m.stop()
		if code, out := p.command("return-all"); code != 0 || !strings.Contains(out, "戻した本: 4 冊、残った本: 0 冊") {
			t.Fatal(code, out)
		}
		s = p.view("MMV_LAB_PREVIOUS", s.state)
		var list2 []any
		ck(t, s.call("GET", "/continue", nil, &list2))
		if len(list2) == 0 {
			t.Error("nothing to continue with")
		}
		s.stop()
		after := all()
		for name, rows := range before {
			for _, r := range rows {
				if !slices.Contains(after[name], r) {
					t.Errorf("%s lost %s; now %v", name, r, after[name])
				}
			}
		}
		now := p.tree()
		for _, b := range books {
			if files[b.rel] != now[b.rel] {
				t.Errorf("%q was %q, is %q", b.rel, files[b.rel], now[b.rel])
			}
		}
	})
}
