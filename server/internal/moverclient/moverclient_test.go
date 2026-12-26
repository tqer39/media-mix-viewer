package moverclient

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/owner"
)

var self = owner.ID{File: "7", Born: "1.5"}

func serve(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	dir, err := os.MkdirTemp("", "m") // the name of a socket must be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: h, ReadHeaderTimeout: time.Second}}
	srv.Start()
	t.Cleanup(srv.Close)
	return New(context.Background(), socket)
}

func TestWhatIsSent(t *testing.T) {
	var sent []string
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		sent = append(sent, r.Method+" "+r.URL.Path+" "+string(raw))
		if r.URL.Path == helloPath {
			_, _ = io.WriteString(w, `{"reason":"not about this","relation":"other","lastContact":3,"wait":117,"seen":"x","since":{"at":5,"elapsed":6},"later":1}`)
			return
		}
		_, _ = io.WriteString(w, `{"marker":"m","item":{"relation":"other","wait":0,"seen":"x","reason":"owner_active"}}`)
	})
	s, err := c.Hello(t.Context(), self, true)
	if err != nil || s.Relation != "other" || *s.LastContact != 3 || *s.Wait != 117 || s.Seen != "x" || s.Since.At != 5 || s.Reason != "" {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err = c.Hello(t.Context(), owner.ID{File: "7"}, false); err != nil {
		t.Fatal(err)
	}
	if s, err = c.Claim(t.Context(), self, "x"); err != nil || s.Reason != "owner_active" || s.LastContact != nil || *s.Wait != 0 {
		t.Fatalf("%+v %v", s, err)
	}
	// The mover refuses what it does not know and what is missing.
	if want := []string{
		`POST /v1/hello {"owner":{"file":"7","born":"1.5"},"count":true}`,
		`POST /v1/hello {"owner":{"file":"7","born":""},"count":false}`,
		`POST /v1/owner {"owner":{"file":"7","born":"1.5"},"seen":"x"}`,
	}; !slices.Equal(sent, want) {
		t.Fatalf("%q", sent)
	}
}

func TestAnotherVersion(t *testing.T) {
	for _, h := range []http.HandlerFunc{
		http.NotFound,
		func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadRequest) },
		func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html>") },
	} {
		c := serve(t, h)
		if _, err := c.Hello(t.Context(), self, true); !errors.Is(err, ErrVersion) {
			t.Error(err)
		}
		if _, err := c.Claim(t.Context(), self, "x"); !errors.Is(err, ErrVersion) {
			t.Error(err)
		}
	}
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	if _, err := c.Claim(t.Context(), self, "x"); err == nil || errors.Is(err, ErrVersion) {
		t.Error(err)
	}
}

func TestNoAnswer(t *testing.T) {
	if _, err := New(context.Background(), filepath.Join(t.TempDir(), "none")).Hello(t.Context(), self, true); err == nil {
		t.Error("answered without a mover")
	}
	c := serve(t, func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // or the server would not notice the end
		<-r.Context().Done()
	})
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := c.Hello(ctx, self, true); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
}

func TestBooks(t *testing.T) {
	var sent []string
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		sent = append(sent, strings.TrimSpace(r.Method+" "+r.URL.String()+" "+string(raw)))
		_, _ = io.WriteString(w, map[string]string{
			"/v1/hello":         `{"marker":"m","ready":true,"inTrash":4,"lastDay":3,"dayLimit":2,"totalLimit":1,"relation":"own"}`,
			"/v1/inspect":       `{"marker":"m","items":[{"id":"a","size":1,"mtimeNs":2,"inode":3},{"id":"b","reason":"linked"}]}`,
			"/v1/trash":         `{"marker":"m","item":{"number":"n","id":"a","state":"trashed"}}`,
			"/v1/restore":       `{"marker":"m","item":{"number":"n","state":"trashed","reason":"place_occupied"}}`,
			"/v1/lookup":        `{"marker":"m","items":[{"number":"n","state":"none"}]}`,
			"/v1/items":         `{"marker":"m","items":[{"number":"1","id":"a","state":"trashed","path":"g3g=","size":5,"moved":{"at":6}}],"next":"1"}`,
			"/v1/items?after=1": `{"marker":"m","items":[{"number":"2","state":"trashed","reason":"check_missing"}]}`,
		}[r.URL.String()])
	})
	s, err := c.Hello(t.Context(), self, true)
	if want := (Status{"m", true, 4, 3, 2, 1}); err != nil || s.Status != want {
		t.Fatalf("%+v %v", s, err)
	}
	path := "\x83x.cbz" // no UTF-8
	m, found, err := c.Inspect(t.Context(), []Book{{"a", path}, {"b", "b.cbz"}})
	if err != nil || m != "m" || len(found) != 2 || found[0].Identity != (Identity{1, 2, 3}) || found[1].Reason != "linked" {
		t.Fatalf("%v %+v %v", m, found, err)
	}
	m, r, err := c.Trash(t.Context(), self, "n", Book{"a", path}, found[0].Identity)
	if err != nil || m != "m" || r != (Result{"n", "a", "trashed", ""}) {
		t.Fatalf("%v %+v %v", m, r, err)
	}
	if _, r, err = c.Restore(t.Context(), "n"); err != nil || r.Reason != "place_occupied" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, all, err := c.Lookup(t.Context(), []string{"n"}); err != nil || len(all) != 1 || all[0].State != "none" {
		t.Fatalf("%+v %v", all, err)
	}
	m, items, err := c.Items(t.Context())
	if err != nil || m != "m" || len(items) != 2 || string(items[0].Path) != "\x83x" || items[0].Size != 5 || items[0].Moved.At != 6 || items[1].Reason != "check_missing" {
		t.Fatalf("%v %+v %v", m, items, err)
	}
	if want := []string{
		`POST /v1/hello {"owner":{"file":"7","born":"1.5"},"count":true}`,
		`POST /v1/inspect {"items":[{"id":"a","path":"g3guY2J6"},{"id":"b","path":"Yi5jYno="}]}`,
		`POST /v1/trash {"number":"n","id":"a","path":"g3guY2J6","size":1,"mtimeNs":2,"inode":3,"owner":{"file":"7","born":"1.5"}}`,
		`POST /v1/restore {"number":"n"}`,
		`POST /v1/lookup {"numbers":["n"]}`,
		"GET /v1/items", "GET /v1/items?after=1",
	}; !slices.Equal(sent, want) {
		t.Fatalf("%q", sent)
	}
}

// Half an answer must not pass for "not in the trash".
func TestAnswersThatDoNotFit(t *testing.T) {
	for _, body := range []string{`{}`, `{"marker":"m"}`, `{"marker":"m","items":[]}`, `{"items":[{"number":"n","state":"none"}],"item":{"number":"n","state":"none"}}`,
		`{"marker":"m","items":[{"number":"other","state":"none"}],"item":{"number":"other","state":"none"}}`,
		`{"marker":"m","items":[{"number":"n"}],"item":{"number":"n"}}`} {
		c := serve(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) })
		if _, _, err := c.Lookup(t.Context(), []string{"n"}); !errors.Is(err, ErrVersion) {
			t.Error("lookup", body, err)
		}
		if _, _, err := c.Restore(t.Context(), "n"); !errors.Is(err, ErrVersion) {
			t.Error("restore", body, err)
		}
		if _, _, err := c.Trash(t.Context(), self, "n", Book{"a", "a.cbz"}, Identity{}); !errors.Is(err, ErrVersion) {
			t.Error("trash", body, err)
		}
		if _, _, err := c.Inspect(t.Context(), []Book{{"a", "a.cbz"}}); !errors.Is(err, ErrVersion) {
			t.Error("inspect", body, err)
		}
	}
	turns := 0
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		turns++
		_, _ = io.WriteString(w, `{"marker":"m","items":[],"next":"1"}`)
	})
	if _, _, err := c.Items(t.Context()); !errors.Is(err, ErrVersion) || turns > 3 {
		t.Error("goes round in circles", err, turns)
	}
	c = serve(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	if _, _, err := c.Lookup(t.Context(), []string{"n"}); !errors.Is(err, ErrNotReady) {
		t.Error(err)
	}
}

// Nothing but this package may talk to the mover, and it knows no way to remove a
// book for good.
func TestNothingElseIsSent(t *testing.T) {
	var methods []string
	for i := range reflect.TypeFor[*Client]().NumMethod() {
		methods = append(methods, reflect.TypeFor[*Client]().Method(i).Name)
	}
	if !slices.Equal(methods, []string{"Claim", "Hello", "Inspect", "Items", "Lookup", "Restore", "Stopping", "Trash"}) {
		t.Errorf("the client can do %q", methods)
	}
	root := filepath.Join("..", "..")
	commands := map[string]bool{}
	files := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() && rel == "internal/mover" {
			return fs.SkipDir // the other side
		}
		if d.IsDir() || !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		files++
		tree, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		here := strings.HasPrefix(rel, "internal/moverclient/")
		for _, i := range tree.Imports {
			name, _ := strconv.Unquote(i.Path.Value)
			if strings.HasSuffix(name, "/internal/mover") && !strings.HasPrefix(rel, "cmd/media-mix-viewer/") {
				t.Errorf("%s uses the mover itself", rel)
			}
		}
		ast.Inspect(tree, func(n ast.Node) bool {
			l, ok := n.(*ast.BasicLit)
			if !ok || l.Kind != token.STRING {
				return true
			}
			text, _ := strconv.Unquote(l.Value)
			switch {
			case strings.HasPrefix(text, "unix") && text != "unixepoch" && !here:
				t.Errorf("%s opens a socket", rel)
			case strings.Contains(text, "/v1/") && !strings.Contains(text, "/api/v1/"):
				if commands[text] = true; !here {
					t.Errorf("%s knows the command %q", rel, text)
				}
			}
			return true
		})
		return nil
	})
	if err != nil || files < 50 {
		t.Fatal(files, err)
	}
	var known []string
	for name := range commands {
		known = append(known, name)
	}
	slices.Sort(known)
	if !slices.Equal(known, []string{"/v1/hello", "/v1/inspect", "/v1/items", "/v1/lookup", "/v1/owner", "/v1/restore", "/v1/trash"}) {
		t.Errorf("commands: %v", known)
	}
}

// A server that stops waits for no mover. A request that is only given up by a browser
// does not come here at all.
func TestStop(t *testing.T) {
	asked := make(chan struct{}, 9)
	c := serve(t, func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		asked <- struct{}{}
		<-r.Context().Done()
	})
	for _, ask := range []func() error{
		func() error { _, err := c.Hello(t.Context(), self, true); return err },
		func() error { _, err := c.Claim(t.Context(), self, "x"); return err },
		func() error {
			_, _, err := c.Trash(t.Context(), self, "n", Book{"a", "a.cbz"}, Identity{})
			return err
		},
	} {
		until, stop := context.WithCancel(t.Context())
		c.until = until
		done := make(chan error, 1)
		go func() { done <- ask() }()
		<-asked
		stop()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("waits on")
		}
		if err := ask(); !errors.Is(err, context.Canceled) || len(asked) != 0 || !c.Stopping() {
			t.Fatal("asked after the stop", err)
		}
	}
}
