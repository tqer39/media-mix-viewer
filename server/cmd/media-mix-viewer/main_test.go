package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/dblock"
	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/owner"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// The test binary stands in for the real program, so startup is tested as is.
func TestMain(m *testing.M) {
	if os.Getenv("MMV_TEST_SERVE") != "" {
		watchParent()
		if d, err := time.ParseDuration(os.Getenv("MMV_TEST_LOCK_WAIT")); err == nil {
			lockWait = d
		}
		main()
		if os.Getenv("MMV_TEST_AFTER_RUN") != "" {
			_, err := dblock.Acquire(os.Getenv("MMV_DB_PATH"), 0, nil)
			fmt.Fprintln(os.Stderr, "locked after run:", errors.Is(err, dblock.ErrBusy))
		}
		return
	}
	os.Exit(m.Run())
}

const (
	bootView  = "view-dummy-0123456789"
	bootAdmin = "admin-dummy-0123456789"
)

type editIssue struct{ BookID, Title, Mount, Kind, Reason string }

// Every address freeAddr has given out. The system may offer a closed port again
// while the server it was meant for is still starting.
var given sync.Map

func freeAddr(t *testing.T) string {
	t.Helper()
	for {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := l.Addr().String()
		_ = l.Close()
		if _, again := given.LoadOrStore(addr, true); !again {
			return addr
		}
	}
}

// ownLog is what one process wrote. listening is closed once it has the port.
type ownLog struct {
	mu        sync.Mutex
	text      bytes.Buffer
	listening chan struct{}
	once      sync.Once
}

func (l *ownLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n, err := l.text.Write(p)
	if bytes.Contains(l.text.Bytes(), []byte("msg=listening")) {
		l.once.Do(func() { close(l.listening) })
	}
	return n, err
}

// boot starts the program, reads the administrator's notices and stops it.
// Only the process started here is stopped.
func boot(t *testing.T, base string, mounts []config.Mount) ([]editIssue, string) {
	t.Helper()
	issues, log, err := bootAt(t, freeAddr(t), base, mounts)
	if err != nil {
		t.Fatalf("%v\n%s", err, log)
	}
	return issues, log
}

// bootAt asks only after the process itself says that it has the port: until
// then another server there, such as one of a parallel test, would answer.
func bootAt(t *testing.T, addr, base string, mounts []config.Mount) ([]editIssue, string, error) {
	t.Helper()
	raw, err := json.Marshal(mounts)
	if err != nil {
		t.Fatal(err)
	}
	c := exec.CommandContext(t.Context(), os.Args[0]) //nolint:gosec // the test binary itself
	c.Env = append(os.Environ(), "MMV_TEST_SERVE=1", "MMV_LIBRARY_DIR="+filepath.Join(base, "lib"), "MMV_DB_PATH="+filepath.Join(base, "s.db"),
		"MMV_CACHE_DIR="+filepath.Join(base, "cache"), "MMV_PAGE_TRASH="+filepath.Join(base, "trash"), "MMV_LISTEN="+addr,
		"MMV_API_TOKEN="+bootView, "MMV_ADMIN_TOKEN="+bootAdmin, "MMV_SCAN_ON_STARTUP=false", "MMV_MOUNTS="+string(raw))
	out := &ownLog{listening: make(chan struct{})}
	c.Stdout, c.Stderr = out, out
	endWithParent(t, c)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	var exit error
	done := make(chan struct{})
	go func() { exit = c.Wait(); close(done) }()
	t.Cleanup(func() { _ = c.Process.Kill(); <-done })
	get := func(token string) (map[string]json.RawMessage, error) {
		req, _ := http.NewRequestWithContext(t.Context(), "GET", "http://"+addr+"/api/v1/scan", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("status %s", res.Status)
		}
		var v map[string]json.RawMessage
		return v, json.NewDecoder(res.Body).Decode(&v)
	}
	stop := func() string { // the log is complete once the process is gone
		_ = c.Process.Kill()
		<-done
		return out.text.String()
	}
	select {
	case <-out.listening:
	case <-done:
		return nil, out.text.String(), fmt.Errorf("did not start: %w", exit)
	case <-time.After(30 * time.Second):
		return nil, stop(), errors.New("did not listen")
	}
	status, err := get(bootAdmin)
	viewer, viewErr := get(bootView)
	log := stop()
	if err := errors.Join(err, viewErr); err != nil {
		return nil, log, err
	}
	if viewer["pageEditIssues"] != nil {
		t.Error("a viewer can see unfinished edits")
	}
	var issues []editIssue
	if raw := status["pageEditIssues"]; raw != nil {
		if err := json.Unmarshal(raw, &issues); err != nil {
			t.Fatal(err)
		}
	}
	return issues, log, nil
}

// Another server on the port must not be taken for the one started here, neither
// for its notices nor for having none.
func TestBootHearsOnlyItsOwnServer(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer other.Close()
	base := t.TempDir()
	if err := os.Mkdir(filepath.Join(base, "lib"), 0o700); err != nil {
		t.Fatal(err)
	}
	addr := other.Listener.Addr().String()
	if issues, log, err := bootAt(t, addr, base, []config.Mount{}); err == nil || !strings.Contains(log, "listen tcp "+addr) {
		t.Fatalf("heard another server: %v %v\n%s", issues, err, log)
	}
}

func fileID(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	id, err := fsid.ID(f)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func contents(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(root, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[e.Name()] = string(raw)
	}
	return files
}

// An unfinished page edit must never keep the program from starting, and must
// repair itself once its files can be trusted again.
func TestStartWithUnfinishedPageEdit(t *testing.T) {
	const foreign = "someone else's file"
	for _, sc := range []struct {
		name   string
		reason string // empty: repaired by the first start
	}{
		{"nothing", ""},
		{"disabled", ""},
		{"scanned", ""},
		{"removed", "設定"},
		{"path-missing", "フォルダー"},
		{"replaced", "記録と合いません"},
		{"row-lost", "一覧にありません"}, // left behind by a scan of an older version
	} {
		for _, swap := range []bool{false, true} {
			name := sc.name + "/clean"
			if swap {
				name = sc.name + "/unfinished"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				ck := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				base, err := filepath.EvalSymlinks(t.TempDir())
				ck(err)
				root := filepath.Join(base, "edit")
				for _, d := range []string{"lib", "cache", "trash", "edit"} {
					ck(os.MkdirAll(filepath.Join(base, d), 0o700))
				}
				book, held := filepath.Join(root, "dummy.cbz"), filepath.Join(root, "w.old")
				testcbz.Write(t, book, testcbz.Mixed())
				testcbz.Write(t, filepath.Join(root, "other.cbz"), testcbz.Mixed())
				raw, err := os.ReadFile(book)
				ck(err)
				original := string(raw)
				mounts := []config.Mount{{ID: "page-edit", Name: "Dummy", Path: root, PageEdit: true}}
				configured := mounts
				db, err := library.Open(filepath.Join(base, "s.db"))
				ck(err)
				defer db.Close()
				s := &library.Store{DB: db, Root: filepath.Join(base, "lib"), Extra: mounts}
				ck(s.ConfigureMounts())
				ck(s.Register(t.Context(), "page-edit", true))
				scan := func() {
					t.Helper()
					_, err := s.ScanRoots(t.Context(), "page-edit", quiet, nil, false)
					ck(err)
				}
				scan()
				id := library.ID("book", "page-edit", "dummy.cbz")
				if swap { // stopped right after the original was set aside
					_, err = db.Exec("INSERT INTO page_swap VALUES(?,'w.old',?,'none',0)", id, fileID(t, book))
					ck(err)
					ck(os.Rename(book, held))
				}
				switch sc.name {
				case "disabled":
					ck(s.Register(t.Context(), "page-edit", false))
				case "removed":
					mounts = []config.Mount{}
				case "scanned":
					scan()
				case "row-lost":
					_, err = db.Exec("DELETE FROM books WHERE id=?", id)
					ck(err)
				case "replaced":
					ck(os.WriteFile(book, []byte(foreign), 0o600))
				case "path-missing":
					ck(os.Rename(root, root+"-away"))
				}
				ck(db.Close())
				where := root
				if sc.name == "path-missing" {
					where += "-away"
				}
				before := contents(t, where)
				for range 2 { // the second start must behave like the first
					issues, log := boot(t, base, mounts)
					warned := strings.Count(log, `msg="page edit unfinished"`)
					if strings.Contains(log, "dummy") || strings.Contains(log, "w.old") || strings.Contains(log, "edit\\") || strings.Contains(log, "edit/") {
						t.Errorf("the log names a work or path:\n%s", log)
					}
					if !swap || sc.reason == "" {
						if len(issues) != 0 || warned != 0 {
							t.Fatalf("unexpected notice %v\n%s", issues, log)
						}
						continue
					}
					if len(issues) != 1 || issues[0].BookID != id || issues[0].Kind == "" || !strings.Contains(issues[0].Reason, sc.reason) || warned != 1 {
						t.Fatalf("missing notice %+v\n%s", issues, log)
					}
					// The operations script reads the log only after this line.
					if strings.Index(log, "page edit unfinished") > strings.Index(log, "msg=listening") {
						t.Error("warned after listening")
					}
					if got := contents(t, where); !maps.Equal(got, before) {
						t.Fatalf("files changed: %v", names(got))
					}
				}
				if !swap {
					return
				}
				// Undo the cause; the next start repairs the book by itself.
				switch sc.name {
				case "path-missing":
					ck(os.Rename(root+"-away", root))
				case "replaced":
					ck(os.Rename(book, filepath.Join(base, "moved-out")))
				case "row-lost":
					// The operator puts the name back, then a scan finds the book again.
					ck(os.Rename(held, book))
					db, err = library.Open(filepath.Join(base, "s.db"))
					ck(err)
					defer db.Close()
					s.DB = db
					scan()
				}
				if issues, log := boot(t, base, configured); len(issues) != 0 {
					t.Fatalf("not repaired %+v\n%s", issues, log)
				}
				got := contents(t, root)
				if len(got) != 3 || got[owner.Name] == "" || got["dummy.cbz"] != original {
					t.Fatalf("wrong files %v", names(got))
				}
			})
		}
	}
}

func TestDatabaseFailureStillStopsStartup(t *testing.T) {
	base := t.TempDir()
	t.Setenv("MMV_LIBRARY_DIR", base)
	t.Setenv("MMV_CACHE_DIR", filepath.Join(base, "cache"))
	path := filepath.Join(base, "s.db")
	t.Setenv("MMV_DB_PATH", path)
	// Should startup go on, it fails here at once instead of serving.
	t.Setenv("MMV_LISTEN", "invalid")
	db, err := library.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Recovery cannot read its records: a database fault, not one book's.
	if _, err = db.Exec("DROP TABLE page_swap; CREATE TABLE page_swap(unrelated TEXT)"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err = run(quiet); err == nil || !strings.Contains(err.Error(), "recover page edit") {
		t.Fatal(err)
	}
}

// Records of bulk edits end with the server that made them, but a command run
// beside a live server must leave them: that server can still undo.
func TestStartForgetsBulkEdits(t *testing.T) {
	base := t.TempDir()
	lib, path := filepath.Join(base, "lib"), filepath.Join(base, "s.db")
	if err := os.Mkdir(lib, 0o750); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MMV_LIBRARY_DIR", lib)
	t.Setenv("MMV_CACHE_DIR", filepath.Join(base, "cache"))
	t.Setenv("MMV_DB_PATH", path)
	rows := func(change string) (n int) {
		t.Helper()
		db, err := library.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(change); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow("SELECT COUNT(*) FROM bulk_watch").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := rows("INSERT INTO bulk_watch(token,group_id,book_id) VALUES ('old','tag','v1'),('old','tag','v2')"); n != 2 {
		t.Fatal(n)
	}
	if err := adopt([]string{"no-such-book", "library", filepath.Join(base, "backup.db")}); err == nil {
		t.Fatal("adopted a book that does not exist")
	}
	if n := rows(""); n != 2 {
		t.Fatal("a command took the records of a live server", n)
	}
	// Nor may a second server that cannot have the port, as one is running.
	running, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = running.Close() }()
	t.Setenv("MMV_LISTEN", running.Addr().String())
	if err := run(quiet); err == nil {
		t.Fatal("started on a port in use")
	}
	if n := rows(""); n != 2 {
		t.Fatal("a failed start took the records of the running server", n)
	}
	if _, out := boot(t, base, []config.Mount{}); strings.Contains(out, "not cleared") {
		t.Fatal(out)
	}
	if n := rows(""); n != 0 {
		t.Fatal("records of an earlier run are still there", n)
	}
	// Failing to clear them is no reason not to start. It is slow here, to show
	// that requests are only taken once it is over.
	rows(`INSERT INTO bulk_watch(token,group_id,book_id) VALUES ('old','tag','v1'); CREATE TRIGGER stop BEFORE DELETE ON bulk_watch BEGIN
 SELECT MAX(n) FROM (WITH RECURSIVE c(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM c WHERE n<100000) SELECT n FROM c);
 SELECT RAISE(ABORT,'dummy fault'); END`)
	_, out := boot(t, base, []config.Mount{})
	if clear, listen := strings.Index(out, "not cleared"), strings.Index(out, "msg=listening"); clear < 0 || listen < clear {
		t.Fatal(out)
	}
}

func names(m map[string]string) []string {
	return slices.Sorted(maps.Keys(m))
}

var quiet = slog.New(slog.DiscardHandler)
