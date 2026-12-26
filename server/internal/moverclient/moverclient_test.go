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

// This version of the viewer must have no way to put a book in the trash. So nothing
// but this package may talk to the mover, and it knows two commands.
func TestNothingElseIsSent(t *testing.T) {
	var methods []string
	for i := range reflect.TypeFor[*Client]().NumMethod() {
		methods = append(methods, reflect.TypeFor[*Client]().Method(i).Name)
	}
	if !slices.Equal(methods, []string{"Claim", "Hello"}) {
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
	if len(commands) != 2 || !commands[helloPath] || !commands[ownerPath] {
		t.Errorf("commands: %v", commands)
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
		if err := ask(); !errors.Is(err, context.Canceled) || len(asked) != 0 {
			t.Fatal("asked after the stop", err)
		}
	}
}
