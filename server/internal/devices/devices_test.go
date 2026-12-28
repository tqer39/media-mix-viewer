package devices

import (
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type lab struct {
	*Store
	t     *testing.T
	dir   string
	clock time.Time
}

func yes(int) error { return nil }

func newLab(t *testing.T) *lab {
	t.Helper()
	l := &lab{t: t, dir: t.TempDir(), clock: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	if err := Reset(l.dir, func(int) error { t.Error("asked about a list that is not there"); return nil }); err != nil {
		t.Fatal(err)
	}
	l.start()
	t.Cleanup(func() { l.Close() })
	if why := l.Stopped(); why != "" {
		t.Fatal(why)
	}
	return l
}

func (l *lab) start() {
	l.Store = Open(l.dir, 0, func() time.Time { return l.clock }, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func (l *lab) restart() {
	l.t.Helper()
	l.Close()
	l.start()
	if why := l.Stopped(); why != "" {
		l.t.Fatal(why)
	}
}

// add lets a device in without using its token yet.
func (l *lab) add(by, name string, role Role) (string, string) {
	l.t.Helper()
	token := NewToken()
	var d Device
	if err := l.With(by, func(tx *Tx) (err error) { d, err = tx.Add(name, role, Hash(token)); return err }); err != nil {
		l.t.Fatal(name, err)
	}
	return d.ID, token
}

func (l *lab) used(by, name string, role Role) (string, string) {
	l.t.Helper()
	id, token := l.add(by, name, role)
	if _, err := l.Authenticate(token); err != nil {
		l.t.Fatal(name, err)
	}
	return id, token
}

func (l *lab) works(token string) bool {
	l.t.Helper()
	_, err := l.Authenticate(token)
	if err != nil && !errors.Is(err, ErrUnknown) {
		l.t.Fatal(err)
	}
	return err == nil
}

func (l *lab) revoke(by, id string, lost bool) (cut, kept []string) {
	l.t.Helper()
	names := func(ds []Device) (out []string) {
		for _, d := range ds {
			out = append(out, d.Name)
		}
		slices.Sort(out)
		return out
	}
	if err := l.With(by, func(tx *Tx) error {
		f := tx.Retire
		if lost {
			f = tx.Lose
		}
		c, k, err := f(id)
		cut, kept = names(c), names(k)
		return err
	}); err != nil {
		l.t.Fatal(err)
	}
	return cut, kept
}

func (l *lab) names() string {
	l.t.Helper()
	list, err := l.List()
	if err != nil {
		l.t.Fatal(err)
	}
	var out []string
	for _, d := range list {
		n := d.Name
		if d.Retired != 0 {
			n = "(" + n + ")"
		}
		out = append(out, n)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func TestFirstUseConfirms(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	id, token := l.add(Shared, "pc", Admin)
	if raw, err := os.ReadFile(filepath.Join(l.dir, fileName)); err != nil || strings.Contains(string(raw), strings.TrimPrefix(token, Prefix)) {
		t.Fatal("the token is in the file:", err)
	}
	if err := l.With(id, func(*Tx) error { return nil }); err != nil {
		t.Fatal("a new administrator may act at once:", err)
	}
	_, late := l.add(Shared, "late", Viewer)
	l.clock = l.clock.Add(Unused - time.Second)
	if !l.works(token) {
		t.Fatal("just in time")
	}
	l.clock = l.clock.Add(time.Second)
	if l.works(late) || l.names() != "pc" {
		t.Fatal("not used in time:", l.names())
	}
	l.clock = l.clock.Add(365 * 24 * time.Hour)
	l.restart()
	if !l.works(token) || l.works(late) || l.works("") || l.works(Prefix) || l.works(id) || l.works(Hash(token)) {
		t.Fatal("a used token stays, and nothing else opens anything")
	}
}

func TestLostTakesAllBelow(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	a, ta := l.used(Shared, "a", Admin)
	b, tb := l.used(a, "b", Admin)
	_, tc := l.used(b, "c", Viewer)
	_, tw := l.add(b, "waiting", Viewer)
	_, to := l.used(Shared, "other", Viewer)
	var told map[string]bool
	l.OnCut(func(ids map[string]bool) { told = maps.Clone(ids) })
	cut, kept := l.revoke(Shared, a, true)
	if !slices.Equal(cut, []string{"a", "b", "c", "waiting"}) || kept != nil || len(told) != 4 || !told[a] {
		t.Fatal(cut, kept, told)
	}
	for range 2 {
		if l.works(ta) || l.works(tb) || l.works(tc) || l.works(tw) || !l.works(to) || l.names() != "other" {
			t.Fatal(l.names())
		}
		l.restart()
	}
}

func TestRetiredLeavesTheOthersAndTheirOrigin(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"itself", "its parent", "left by itself"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			l := newLab(t)
			top, _ := l.used(Shared, "top", Admin)
			a, ta := l.used(top, "a", Admin)
			b, tb := l.used(a, "b", Admin)
			_, tc := l.used(b, "c", Viewer)
			if how == "left by itself" {
				if _, kept, err := l.Leave(a); err != nil || len(kept) != 2 {
					t.Fatal(kept, err)
				}
			} else if cut, kept := l.revoke(b, a, false); !slices.Equal(cut, []string{"a"}) || !slices.Equal(kept, []string{"b", "c"}) {
				t.Fatal(cut, kept)
			}
			l.revoke(Shared, b, false) // two in a row
			l.restart()
			if l.works(ta) || l.works(tb) || !l.works(tc) || l.names() != "(a) (b) c top" {
				t.Fatal(l.names())
			}
			for _, by := range []string{a, b} {
				if err := l.With(by, func(*Tx) error { t.Error("a retired device acts"); return nil }); !errors.Is(err, ErrUnknown) {
					t.Fatal(err)
				}
			}
			if err := l.With(Shared, func(tx *Tx) error { _, _, err := tx.Retire(a); return err }); !errors.Is(err, ErrUnknown) {
				t.Fatal("retired twice:", err)
			}
			from := a
			if how == "its parent" {
				from = top
			}
			l.revoke(Shared, from, true)
			if l.works(tc) {
				t.Fatal("the origin was forgotten")
			}
			if want := map[bool]string{true: "", false: "top"}[from == top]; l.names() != want {
				t.Fatal(l.names())
			}
		})
	}
}

// A leaves right after letting B in. When A turns out to be lost, B's first use
// must fail.
func TestLostAfterLeavingBeforeFirstUse(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	a, _ := l.used(Shared, "a", Admin)
	_, tb := l.add(a, "b", Viewer)
	if _, _, err := l.Leave(a); err != nil {
		t.Fatal(err)
	}
	if l.names() != "(a) b" {
		t.Fatal(l.names())
	}
	l.revoke(Shared, a, true)
	if l.works(tb) || l.names() != "" {
		t.Fatal("still there:", l.names())
	}
}

func TestRetiredRowsGoWithTheLastDevice(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	a, _ := l.used(Shared, "a", Admin)
	b, _ := l.used(a, "b", Admin)
	c, _ := l.used(b, "c", Viewer)
	l.revoke(Shared, a, false)
	l.revoke(Shared, b, false)
	l.revoke(Shared, c, false)
	if l.names() != "" || len(l.rows) != 0 {
		t.Fatal(l.names(), l.rows)
	}
	// Also when the last one was let in but never came.
	a, _ = l.used(Shared, "a", Admin)
	l.add(a, "never", Viewer)
	l.revoke(Shared, a, false)
	l.clock = l.clock.Add(Unused)
	if l.names() != "" {
		t.Fatal(l.names())
	}
}

func TestLimitAndRoles(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	viewer, _ := l.used(Shared, "viewer", Viewer)
	if err := l.With(viewer, func(*Tx) error { t.Error("a viewer acts"); return nil }); !errors.Is(err, ErrUnknown) {
		t.Fatal(err)
	}
	if err := l.With(Shared, func(tx *Tx) error { _, err := tx.Add("x", "owner", Hash("x")); return err }); err == nil {
		t.Fatal("unknown role")
	}
	for range Limit - 2 {
		l.add(Shared, "x", Viewer)
	}
	// Two for the last place.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() {
			errs[i] = l.With(Shared, func(tx *Tx) error { _, err := tx.Add("last", Viewer, Hash(NewToken())); return err })
		})
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), ErrFull) {
		t.Fatal(errs)
	}
	l.clock = l.clock.Add(Unused)
	l.add(Shared, "again", Viewer) // the unused ones make room
}

// Whatever the order, a device added by one that is being cut off does not stay.
func TestAddAgainstLose(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	for range 30 {
		a, _ := l.used(Shared, "a", Admin)
		token := NewToken()
		var wg sync.WaitGroup
		wg.Go(func() {
			_ = l.With(a, func(tx *Tx) error { _, err := tx.Add("b", Viewer, Hash(token)); return err })
			_, _ = l.Authenticate(token)
		})
		wg.Go(func() { _ = l.With(Shared, func(tx *Tx) error { _, _, err := tx.Lose(a); return err }) })
		wg.Wait()
		if l.works(token) || l.names() != "" {
			t.Fatal(l.names())
		}
	}
}

// exec changes the file behind the back of the package.
func (l *lab) exec(queries ...string) {
	l.t.Helper()
	db, err := sql.Open("sqlite", dsn(filepath.Join(l.dir, fileName)))
	if err != nil {
		l.t.Fatal(err)
	}
	defer db.Close()
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			l.t.Fatal(q, err)
		}
	}
}

func TestDoubtfulListsAreLeftAlone(t *testing.T) {
	t.Parallel()
	for name, spoil := range map[string]func(*lab){
		"missing": func(l *lab) { _ = os.Remove(filepath.Join(l.dir, fileName)) },
		"empty":   func(l *lab) { _ = os.WriteFile(filepath.Join(l.dir, fileName), nil, 0o600) },
		"not a database": func(l *lab) {
			_ = os.WriteFile(filepath.Join(l.dir, fileName), []byte(strings.Repeat("x", 9000)), 0o600)
		},
		"cut short":                 func(l *lab) { _ = os.Truncate(filepath.Join(l.dir, fileName), 5000) },
		"another format":            func(l *lab) { l.exec("PRAGMA user_version = 2") },
		"another program":           func(l *lab) { l.exec("PRAGMA application_id = 1") },
		"another table":             func(l *lab) { l.exec("ALTER TABLE devices ADD COLUMN more TEXT") },
		"unknown role":              func(l *lab) { l.exec("UPDATE devices SET role = 'owner'") },
		"retired, but with a token": func(l *lab) { l.exec("UPDATE devices SET retired = 5") },
		"no token, not retired":     func(l *lab) { l.exec("UPDATE devices SET hash = '' WHERE name = 'a'") },
		"unknown parent":            func(l *lab) { l.exec("UPDATE devices SET parent = 'x' WHERE name = 'a'") },
		"its own parent":            func(l *lab) { l.exec("UPDATE devices SET parent = id WHERE name = 'a'") },
		"a circle": func(l *lab) {
			l.exec("UPDATE devices SET parent = (SELECT id FROM devices WHERE name = 'b') WHERE name = 'a'")
		},
		"one token twice": func(l *lab) { l.exec("UPDATE devices SET hash = (SELECT hash FROM devices WHERE name = 'a')") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newLab(t)
			a, token := l.used(Shared, "a", Admin)
			l.used(a, "b", Viewer)
			l.Close()
			spoil(l)
			path := filepath.Join(l.dir, fileName)
			before, beforeErr := os.ReadFile(path)
			l.start()
			if l.Stopped() == "" {
				t.Fatal("in use")
			}
			if _, err := l.Authenticate(token); !errors.Is(err, ErrStopped) {
				t.Fatal(err)
			}
			if err := l.With(Shared, func(*Tx) error { return nil }); !errors.Is(err, ErrStopped) {
				t.Fatal(err)
			}
			after, afterErr := os.ReadFile(path)
			if string(before) != string(after) || (beforeErr == nil) != (afterErr == nil) {
				t.Fatal("the file was changed")
			}
			l.Close()
			if err := Reset(l.dir, yes); err != nil {
				t.Fatal(err)
			}
			l.restart()
			if l.works(token) || l.names() != "" {
				t.Fatal("not empty")
			}
		})
	}
}

func TestOneUser(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	_, token := l.used(Shared, "a", Admin)
	second := &lab{t: t, dir: l.dir, clock: l.clock}
	second.start()
	defer second.Close()
	if second.Stopped() == "" {
		t.Fatal("two servers use one list")
	}
	if err := Reset(l.dir, yes); err == nil {
		t.Fatal("emptied while in use")
	}
	if !l.works(token) {
		t.Fatal("the first one is not disturbed")
	}
	l.Close()
	if err := Reset(l.dir, func(n int) error {
		if n != 1 {
			t.Error(n)
		}
		return io.EOF
	}); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	l.restart()
	if !l.works(token) {
		t.Fatal("emptied without consent")
	}
}

// Whatever a crash of Reset leaves behind, the old list does not come back.
func TestResetCutShort(t *testing.T) {
	t.Parallel()
	for name, left := range map[string]func(path string) error{
		"moved away": func(p string) error { return os.Rename(p, p+".discard") },
		"moved away, new one begun": func(p string) error {
			return errors.Join(os.Rename(p, p+".discard"), os.WriteFile(p+"-journal", []byte("old"), 0o600), os.WriteFile(p+".new", []byte("half"), 0o600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newLab(t)
			_, token := l.used(Shared, "a", Admin)
			l.Close()
			if err := left(filepath.Join(l.dir, fileName)); err != nil {
				t.Fatal(err)
			}
			l.start()
			if l.Stopped() == "" {
				t.Fatal("in use")
			}
			l.Close()
			if err := Reset(l.dir, yes); err != nil {
				t.Fatal(err)
			}
			l.restart()
			if l.works(token) {
				t.Fatal("the old list is back")
			}
			entries, _ := os.ReadDir(l.dir)
			for _, e := range entries {
				if n := e.Name(); n != fileName && n != fileName+".lock" {
					t.Error("left behind:", n)
				}
			}
		})
	}
}

// Reset does not claim success while the disk may still hold the old list.
func TestResetReportsAFailedSync(t *testing.T) {
	t.Parallel()
	for fail := 1; fail <= 2; fail++ {
		l := newLab(t)
		_, token := l.used(Shared, "a", Admin)
		l.Close()
		full, calls := errors.New("disk"), 0
		err := reset(l.dir, yes, func(string) error {
			if calls++; calls == fail {
				return full
			}
			return nil
		})
		if !errors.Is(err, full) || calls != fail {
			t.Fatal(fail, err, calls)
		}
		l.start()
		if l.Stopped() == "" && l.works(token) {
			t.Fatal("the old list is in use")
		}
		l.Close()
		if err := Reset(l.dir, yes); err != nil {
			t.Fatal(err)
		}
		l.restart()
		if l.Stopped() != "" || l.works(token) {
			t.Fatal(l.Stopped())
		}
	}
}

func TestUnwritable(t *testing.T) {
	t.Parallel()
	l := newLab(t)
	a, token := l.used(Shared, "a", Admin)
	_, fresh := l.add(Shared, "fresh", Viewer)
	if _, err := l.db.Exec("PRAGMA query_only = 1"); err != nil {
		t.Fatal(err)
	}
	told := false
	l.OnCut(func(map[string]bool) { told = true })
	if err := l.With(Shared, func(tx *Tx) error { _, _, err := tx.Lose(a); return err }); !errors.Is(err, ErrWrite) || told {
		t.Fatal(err, told)
	}
	if _, err := l.Authenticate(fresh); !errors.Is(err, ErrWrite) {
		t.Fatal("confirmed without being written:", err)
	}
	l.clock = l.clock.Add(24 * time.Hour)
	if !l.works(token) {
		t.Fatal("the date of the last use is no reason to refuse")
	}
}

// Moving an open file away works on Unix only, as does the danger.
func TestFileReplacedWhileRunning(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"gone", "replaced"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			l := newLab(t)
			a, token := l.used(Shared, "a", Admin)
			path := filepath.Join(l.dir, fileName)
			if err := os.Rename(path, path+".away"); err != nil {
				t.Skip("open files stay where they are:", err)
			}
			if how == "replaced" {
				raw, err := os.ReadFile(path + ".away")
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, raw, 0o600); err != nil { //nolint:gosec // in the folder of the test
					t.Fatal(err)
				}
			}
			if err := l.With(Shared, func(tx *Tx) error { _, _, err := tx.Lose(a); return err }); !errors.Is(err, ErrStopped) {
				t.Fatal("reported as cut off:", err)
			}
			if _, err := l.Authenticate(token); !errors.Is(err, ErrStopped) {
				t.Fatal(err)
			}
		})
	}
}

func TestCleanName(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"": "名前のない端末", " \n\t": "名前のない端末", "居間の\u202eタブレット\u200b\x00": "居間のタブレット", "a \n b": "a b",
		strings.Repeat("長", 60): strings.Repeat("長", MaxName), "<b>x</b>": "<b>x</b>", "\xffx": "x",
	} {
		if got := CleanName(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
