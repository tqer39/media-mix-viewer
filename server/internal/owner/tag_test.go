package owner

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// Killed at any moment, a change leaves the earlier tag or the new one, and the
// next change goes through.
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
		time.Sleep(time.Duration(i) * 700 * time.Microsecond)
		_ = c.Process.Kill()
		_ = c.Wait()
		got, seen, err := Read(dir)
		if err != nil || (got != tagA && got != tagB) {
			t.Fatal(got, err)
		}
		must(t, Replace(dir, tagA, seen))
	}
}
