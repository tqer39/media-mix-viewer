package owner

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	for name, run := range map[string]func(string) error{"MMV_TEST_LOCKS": printLocks, "MMV_TEST_REPLACE": replaceForever} {
		if v := os.Getenv(name); v != "" {
			if err := run(v); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		}
	}
	os.Exit(m.Run())
}

func folder(t *testing.T) (string, *os.Root) {
	t.Helper()
	path := t.TempDir()
	dir, err := os.OpenRoot(path)
	must(t, err)
	t.Cleanup(func() { _ = dir.Close() })
	return path, dir
}

func files(t *testing.T, path string) string {
	t.Helper()
	entries, err := os.ReadDir(path)
	must(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return strings.Join(names, " ")
}

var (
	tagA = Tag{ID{"7", "1700000000.5"}, time.Date(2026, 12, 26, 1, 2, 3, 0, time.UTC)}
	tagB = Tag{ID{"8", ""}, time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)}
)

func TestTag(t *testing.T) {
	path, dir := folder(t)
	if _, _, err := Read(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := Replace(dir, tagA, ""); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("replaced nothing:", err)
	}
	must(t, Create(dir, tagA))
	got, seen, err := Read(dir)
	if err != nil || got != tagA || seen == "" {
		t.Fatal(got, seen, err)
	}
	if err := Create(dir, tagB); !errors.Is(err, os.ErrExist) {
		t.Fatal("created over another:", err)
	}
	if err := Replace(dir, tagB, "something else"); !errors.Is(err, ErrChanged) {
		t.Fatal("replaced an unseen tag:", err)
	}
	if got, _, err := Read(dir); err != nil || got != tagA {
		t.Fatal("a refused change did something:", got, err)
	}
	must(t, Replace(dir, tagB, seen))
	if got, _, err := Read(dir); err != nil || got != tagB {
		t.Fatal(got, err)
	}
	if err := Replace(dir, tagA, seen); !errors.Is(err, ErrChanged) {
		t.Fatal("used the earlier sight again:", err)
	}
	if got := files(t, path); got != Name {
		t.Fatal("left behind:", got)
	}
}

func TestUnusableTags(t *testing.T) {
	good := string(encode(tagA))
	for name, c := range map[string]struct {
		text string
		want error
	}{
		"empty":        {"", ErrBroken},
		"cut":          {good[:len(good)/2], ErrBroken},
		"zeros":        {strings.Repeat("\x00", len(good)), ErrBroken},
		"one digit":    {strings.Replace(good, `"file":"7"`, `"file":"9"`, 1), ErrBroken},
		"no owner":     {string(encode(Tag{Since: tagA.Since})), ErrBroken},
		"huge":         {good + strings.Repeat(" ", limit), ErrBroken},
		"later":        {`{"v":2,"file":7,"more":[]}`, ErrNewer},
		"earlier than": {`{"v":0}`, ErrBroken},
	} {
		t.Run(name, func(t *testing.T) {
			path, dir := folder(t)
			file := filepath.Join(path, Name)
			must(t, os.WriteFile(file, []byte(c.text), 0o600))
			_, seen, err := Read(dir)
			if !errors.Is(err, c.want) || seen == "" {
				t.Fatal(seen, err)
			}
			if err := Create(dir, tagB); !errors.Is(err, os.ErrExist) {
				t.Fatal("created over it:", err)
			}
			err = Replace(dir, tagB, seen)
			if errors.Is(c.want, ErrNewer) {
				raw, _ := os.ReadFile(file)
				if !errors.Is(err, ErrNewer) || string(raw) != c.text {
					t.Fatal("changed a later version's tag:", err)
				}
				return
			}
			must(t, err)
			if got, _, err := Read(dir); err != nil || got != tagB {
				t.Fatal(got, err)
			}
		})
	}
	path, dir := folder(t)
	must(t, os.Mkdir(filepath.Join(path, Name), 0o700))
	if _, _, err := Read(dir); !errors.Is(err, ErrBroken) {
		t.Fatal("a folder:", err)
	}
}

// Of all that begin at once exactly one becomes the owner, and stays it.
func TestCreateAtOnce(t *testing.T) {
	path, dir := folder(t)
	const n = 16
	errs := make([]error, n)
	start := make(chan struct{})
	var all sync.WaitGroup
	for i := range n {
		all.Go(func() {
			<-start
			errs[i] = Create(dir, Tag{newID(uint64(i)+1, 1, 0), tagA.Since})
		})
	}
	close(start)
	all.Wait()
	winner := -1
	for i, err := range errs {
		switch {
		case err == nil && winner < 0:
			winner = i
		case !errors.Is(err, os.ErrExist):
			t.Errorf("%d: %v (winner %d)", i, err, winner)
		}
	}
	got, _, err := Read(dir)
	if err != nil || got.ID != newID(uint64(winner)+1, 1, 0) {
		t.Fatal(got, err, winner)
	}
	if got := files(t, path); got != Name {
		t.Fatal("left behind:", got)
	}
}

func replaceForever(path string) error {
	dir, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	for i := 0; ; i++ {
		_, seen, err := Read(dir)
		if err != nil {
			return err
		}
		if err = Replace(dir, []Tag{tagA, tagB}[i%2], seen); err != nil {
			return err
		}
		if i == 0 {
			fmt.Println("started")
		}
	}
}

// The name goes to a whole file only, and never to one that had it before: then no
// interruption can leave a part of a tag.
func TestOnlyWholeTagsGetTheName(t *testing.T) {
	path, dir := folder(t)
	must(t, Create(dir, tagA))
	file := filepath.Join(path, Name)
	called := false
	stop := errors.New("stop")
	if err := put(dir, tagB, func(temp string) error {
		called = true
		raw, err := dir.ReadFile(temp)
		must(t, err)
		if got, err := decode(raw); err != nil || got != tagB {
			t.Error("named before it is whole:", got, err)
		}
		if got, _, err := Read(dir); err != nil || got != tagA {
			t.Error("the earlier tag changed first:", got, err)
		}
		return stop
	}); !called || !errors.Is(err, stop) {
		t.Fatal(called, err)
	}
	if got := files(t, path); got != Name {
		t.Fatal("left behind:", got)
	}
	before := opened(t, file)
	_, seen, err := Read(dir)
	must(t, err)
	must(t, Replace(dir, tagB, seen))
	if os.SameFile(before, opened(t, file)) {
		t.Fatal("written over the earlier tag")
	}
}

// opened does not wait with asking which file it is, as os.Stat does on Windows.
func opened(t *testing.T, path string) os.FileInfo {
	t.Helper()
	f, err := os.Open(path)
	must(t, err)
	defer f.Close()
	st, err := f.Stat()
	must(t, err)
	return st
}

// Whoever looks while the tag changes finds one of the two, never none.
func TestReadWhileReplacing(t *testing.T) {
	path, dir := folder(t)
	must(t, Create(dir, tagA))
	other, err := os.OpenRoot(path)
	must(t, err)
	defer func() { _ = other.Close() }()
	done := make(chan struct{})
	var reader sync.WaitGroup
	reader.Go(func() {
		for {
			select {
			case <-done:
				return
			default:
			}
			if got, _, err := Read(other); err != nil || (got != tagA && got != tagB) {
				t.Error(got, err)
				return
			}
		}
	})
	for i := range 300 {
		_, seen, err := Read(dir)
		must(t, err)
		must(t, Replace(dir, []Tag{tagB, tagA}[i%2], seen))
	}
	close(done)
	reader.Wait()
}

func TestReplacedMeanwhile(t *testing.T) {
	_, dir := folder(t)
	must(t, Create(dir, tagA))
	must(t, holds(dir, tagA))
	if err := holds(dir, tagB); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
}

// Errors reach logs and screens. Where the library is stays out of them.
func TestErrorsNameNoPath(t *testing.T) {
	path, dir := folder(t)
	must(t, os.Mkdir(filepath.Join(path, Name), 0o700))
	broken := &os.PathError{Op: "write", Path: path, Err: os.ErrPermission}
	for name, err := range map[string]error{
		"create":  Create(dir, tagA),
		"replace": Replace(dir, tagA, ""),
		"joined":  pathless(errors.Join(broken, &os.LinkError{Op: "link", Old: path, New: path, Err: os.ErrExist})),
	} {
		if err == nil || strings.Contains(err.Error(), filepath.Base(filepath.Dir(path))) || strings.Contains(err.Error(), Name) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := pathless(broken); !errors.Is(err, os.ErrPermission) || err.Error() != "write: "+os.ErrPermission.Error() {
		t.Error(err)
	}
}

// Killed while a new tag is on its way, a change leaves the earlier tag or the new
// one, and the next change goes through.
func TestKilledWhileReplacing(t *testing.T) {
	path, dir := folder(t)
	must(t, Create(dir, tagA))
	for i := range 20 {
		c := exec.CommandContext(t.Context(), os.Args[0]) //nolint:gosec // the test binary itself
		c.Env = append(os.Environ(), "MMV_TEST_REPLACE="+path)
		out, err := c.StdoutPipe()
		must(t, err)
		must(t, c.Start())
		if _, err := out.Read(make([]byte, 16)); err != nil {
			t.Fatal("did not start:", err)
		}
		// Aim at the moment between the temporary file and its new name.
		for limit := time.Now().Add(5 * time.Second); !strings.Contains(files(t, path), ".tmp") && time.Now().Before(limit); {
			runtime.Gosched()
		}
		time.Sleep(time.Duration(i) * 20 * time.Microsecond)
		_ = c.Process.Kill()
		_ = c.Wait()
		got, seen, err := Read(dir)
		if err != nil || (got != tagA && got != tagB) {
			t.Fatal(got, err)
		}
		must(t, Replace(dir, tagA, seen))
	}
}
