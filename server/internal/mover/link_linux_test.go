package mover

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// These try the viewer of this commit, and earlier ones, with the real mover: who has
// the trash after what a person does, and how often a person has to press the button.

// station is a place to run one viewer after the other with the same database.
type station struct {
	*place
	state  string
	places []string // folders that the viewer may write to
	s      *server
}

func (p *place) station(name string, places ...string) *station {
	p.Helper()
	state := filepath.Join(p.dir, "state-"+name)
	ck(p, os.Mkdir(state, 0o700))
	ck(p, os.Chown(state, viewerUID, viewerUID))
	return &station{place: p, state: state, places: places}
}

func (p *place) writable(name string) string {
	p.Helper()
	dir := filepath.Join(p.dir, name)
	ck(p, os.Mkdir(dir, 0o755))
	ck(p, os.Chown(dir, viewerUID, viewerUID))
	return dir
}

func (v *station) env() []string {
	var mounts []map[string]any
	for i, path := range v.places {
		mounts = append(mounts, map[string]any{"id": fmt.Sprint("w", i), "name": fmt.Sprint("取り込み", i), "path": path, "writable": true})
	}
	env := []string{"MMV_MOVER_SOCKET=" + filepath.Join(v.run, "mover.sock")}
	if mounts != nil {
		raw, err := json.Marshal(mounts)
		ck(v, err)
		env = append(env, "MMV_MOUNTS="+string(raw))
	}
	return env
}

func (v *station) up() *station {
	v.Helper()
	v.s = v.view("MMV_LAB_VIEWER", v.state, v.env()...)
	return v
}

// before runs a viewer that knows no mover for a while.
func (v *station) before() {
	v.Helper()
	v.s = v.view("MMV_LAB_PREVIOUS", v.state, v.env()...)
	v.s.scan()
	v.down()
}

func (v *station) down() { v.Helper(); v.s.stop() }

func (v *station) register() *station {
	v.Helper()
	for i := range v.places {
		ck(v, v.s.call("PUT", fmt.Sprint("/admin/mounts/w", i), map[string]any{"enabled": true}, nil))
	}
	return v
}

// copied is a station with a copy of the database, which must not be in use.
func (v *station) copied(name string, places ...string) *station {
	v.Helper()
	c := v.station(name, places...)
	for _, file := range []string{"library.db", "library.db-wal"} {
		raw, err := os.ReadFile(filepath.Join(v.state, file))
		if os.IsNotExist(err) && file != "library.db" {
			continue
		}
		ck(v, err)
		to := filepath.Join(c.state, file)
		ck(v, os.WriteFile(to, raw, 0o600))
		ck(v, os.Chown(to, viewerUID, viewerUID))
	}
	return c
}

type screen struct {
	State  string
	Token  string
	Places []struct{ State string }
	Trash  *struct {
		State       string
		Since       string
		LastContact *int64
		Wait        *int64
	}
}

func (v *station) screen() (r screen) {
	v.Helper()
	ck(v, v.s.call("GET", "/admin/library-owner", nil, &r))
	if r.Trash == nil {
		v.Fatal("no trash on the screen")
	}
	return r
}

// is compares the trash and all places with what the screen should show.
func (v *station) is(trash, places string) screen {
	v.Helper()
	r := v.screen()
	if r.Trash.State != trash {
		v.Fatalf("the trash is %+v, want %s\n%s", r.Trash, trash, v.s.log)
	}
	for _, p := range r.Places {
		if p.State != places {
			v.Fatalf("%+v, want %s\n%s", r.Places, places, v.s.log)
		}
	}
	return r
}

// press looks at the screen and presses the button once. It tells why it did not work.
func (v *station) press() string {
	v.Helper()
	r := v.screen()
	if r.Token == "" {
		v.Fatalf("no button: %+v", r)
	}
	if err := v.s.call("POST", "/admin/library-owner", map[string]string{"token": r.Token}, nil); err != nil {
		return err.Error()
	}
	return ""
}

func (v *station) pressed() {
	v.Helper()
	if why := v.press(); why != "" {
		v.Fatal(why)
	}
}

func (p *place) ownerIs(what string, before holder) {
	p.Helper()
	if now := p.onDisk(); now != before {
		p.Fatalf("%s: the owner was %+v and is %+v", what, before, now)
	}
}

const quick = "MMV_TEST_QUIET=1500"

func pause() { time.Sleep(1700 * time.Millisecond) }

// fresh has a trash that nobody has yet, and books for a viewer.
func fresh(t *testing.T) *place {
	needLab(t)
	p := newPlace(t, "ext4", 64)
	p.comic("series/a.cbz")
	p.setOwner(nil)
	return p
}

func TestLinkB1Scenes(t *testing.T) {
	// The usual beginning: one press, and the original has the trash.
	begin := func(t *testing.T, env ...string) (*place, *running, *station) {
		t.Helper()
		t.Parallel()
		p := fresh(t)
		m := p.start(env...)
		a := p.station("a", p.writable("w"))
		a.up().register()
		a.is("unset", "own")
		a.pressed()
		a.is("own", "own")
		return p, m, a
	}
	t.Run("restart", func(t *testing.T) {
		p, m, a := begin(t)
		had := p.onDisk()
		for range 2 {
			a.down()
			a.up().is("own", "own")
		}
		a.down()
		m.stop()
		m = p.start()
		a.up().is("own", "own")
		m.kill() // like a power cut
		a.is("stopped", "own")
		p.start()
		a.is("own", "own")
		p.ownerIs("restarts", had)
	})
	t.Run("press on a copy", func(t *testing.T) {
		p, _, a := begin(t)
		a.down()
		c := a.copied("c", a.places...)
		a.up()
		had := p.onDisk()
		c.up()
		if r := c.is("other", "other"); r.Trash.LastContact == nil || r.Trash.Wait == nil || *r.Trash.Wait == 0 {
			t.Fatalf("%+v", r.Trash)
		}
		c.pressed()
		c.is("other", "own")
		if why := c.press(); !strings.Contains(why, "動いている") {
			t.Fatal(why)
		}
		p.ownerIs("the original is at work", had)
		a.is("own", "other")
		a.pressed()
		a.is("own", "own")
		p.ownerIs("the original took its places back", had)
	})
	t.Run("press on a copy while the original is down", func(t *testing.T) {
		_, _, a := begin(t, quick)
		a.down()
		c := a.copied("c", a.places...)
		c.up()
		pause()
		c.pressed()
		c.is("own", "own")
		c.down()
		pause()
		a.up().is("other", "other")
		a.pressed()
		a.is("own", "own")
	})
	t.Run("backup put back", func(t *testing.T) {
		_, _, a := begin(t, quick)
		a.down()
		pause()
		b := a.copied("b", a.places...)
		b.up().is("other", "other")
		b.pressed()
		b.is("own", "own")
	})
	t.Run("backup put back at once", func(t *testing.T) {
		_, _, a := begin(t, "MMV_TEST_QUIET=20000")
		a.down()
		b := a.copied("b", a.places...)
		b.up()
		b.pressed()
		b.is("other", "own")
		time.Sleep(20 * time.Second)
		b.pressed()
		b.is("own", "own")
	})
	t.Run("the version before", func(t *testing.T) {
		p, _, a := begin(t, quick)
		had := p.onDisk()
		a.down()
		b := a.copied("b", a.places...)
		a.before()
		a.up().is("own", "own")
		a.down()
		b.before() // with a backup, and then with the original again
		p.ownerIs("a viewer that knows no mover", had)
		a.up().is("own", "own")
		a.down()
		pause()
		b.up().is("other", "other")
		b.pressed()
		b.is("own", "own")
	})
	t.Run("press while the mover is down", func(t *testing.T) {
		p, m, a := begin(t)
		had := p.onDisk()
		a.down()
		b := a.copied("b", a.places...)
		m.stop()
		b.up().is("stopped", "other")
		b.pressed()
		b.is("stopped", "own")
		p.ownerIs("no mover", had)
		p.start(quick)
		pause()
		b.is("other", "own")
		b.pressed()
		b.is("own", "own")
	})
	t.Run("return-all", func(t *testing.T) {
		p, m, a := begin(t)
		had := p.onDisk()
		a.down()
		m.stop()
		if code, out := p.command("return-all"); code != 0 {
			t.Fatal(code, out)
		}
		p.ownerIs("return-all", had)
		p.start()
		a.up().is("own", "own")
	})
	t.Run("the record is lost", func(t *testing.T) {
		p, m, a := begin(t)
		for state, raw := range map[string][]byte{"unset": nil, "broken": []byte(brokenOwner)} {
			p.setOwner(raw)
			m.shown(theOwner)
			a.is(state, "own")
			a.pressed()
			a.is("own", "own")
		}
		p.setOwner([]byte(newerOwner))
		m.shown(theOwner)
		if r := a.is("newer", "own"); r.Token != "" {
			t.Fatalf("%+v", r)
		}
	})
	t.Run("no places to write to", func(t *testing.T) {
		t.Parallel()
		p := fresh(t)
		p.start(quick)
		a := p.station("a").up()
		a.is("unset", "")
		a.pressed()
		a.is("own", "")
		a.down()
		pause()
		b := a.copied("b").up()
		b.is("other", "")
		b.pressed()
		b.is("own", "")
	})
}

// The trash waits for a person, whoever comes first.
func TestLinkB2NobodyPresses(t *testing.T) {
	t.Parallel()
	p := fresh(t)
	p.start()
	a := p.station("a", p.writable("w"))
	a.up().register()
	a.down()
	all := []*station{
		a,
		a.copied("same", a.places...),
		a.copied("empty", p.writable("empty")),
		a.copied("none"),
		a.copied("new", p.writable("new")),
	}
	for round := range 2 {
		for i, v := range all {
			v.up()
			if i == 4 {
				v.register()
			}
			if s := v.screen().Trash.State; s != "unset" {
				t.Fatal(round, i, s)
			}
			v.down()
		}
		slices.Reverse(all[:4])
	}
	if now := p.onDisk(); now != noHolder {
		t.Fatalf("%+v", now)
	}
}

// With the real two minutes and the real pace of the viewers.
func TestLinkB3CopyBesideTheOriginal(t *testing.T) {
	for _, same := range []bool{false, true} {
		t.Run(fmt.Sprint("same places ", same), func(t *testing.T) {
			t.Parallel()
			p := fresh(t)
			m := p.start()
			a := p.station("a", p.writable("w"))
			a.up().register()
			a.pressed()
			a.down()
			var c *station
			if same {
				c = a.copied("c", a.places...)
			} else {
				sh(t, "cp", "-a", a.places[0], filepath.Join(p.dir, "copy"))
				c = a.copied("c", filepath.Join(p.dir, "copy"))
			}
			a.up()
			had := p.onDisk()
			c.up().register().is("other", "other")
			c.pressed()
			c.is("other", "own")
			mine := "own"
			if same {
				mine = "other"
			}
			a.is("own", mine)
			from, err := m.status()
			ck(t, err)
			for end := time.Now().Add(130 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Second) {
				if why := c.press(); !strings.Contains(why, "動いている") {
					t.Fatal(why)
				}
			}
			p.ownerIs("the original is at work", had)
			to, err := m.status()
			ck(t, err)
			// One that finds its places in other hands is at work, but gains no time.
			if gained := to.Elapsed - from.Elapsed; same && gained != 0 || !same && (gained < 50 || gained > 140) {
				t.Fatal("gained", gained)
			}
			a.down()
			for begun := time.Now(); ; time.Sleep(time.Second) {
				if why := c.press(); why == "" {
					if time.Since(begun) < 59*time.Second {
						t.Fatal("too early", time.Since(begun))
					}
					break
				} else if time.Since(begun) > 125*time.Second {
					t.Fatal(why)
				}
			}
			c.is("own", "own")
		})
	}
}

func TestLinkB12MoverBefore(t *testing.T) {
	t.Parallel()
	p := fresh(t)
	c := p.program([]string{"mover"}, nil)
	if c.Path = os.Getenv("MMV_LAB_MOVER_BEFORE"); c.Path == "" {
		t.Fatal("MMV_LAB_MOVER_BEFORE must name the program of the version before")
	}
	m := p.follow(c, nil)
	m.wait(true)
	before := p.tree()
	a := p.station("a", p.writable("w"))
	a.up().register()
	if r := a.is("version", "own"); r.Token != "" {
		t.Fatalf("%+v", r)
	}
	a.s.scan()
	var series []any
	ck(t, a.s.call("GET", "/series", nil, &series))
	if len(series) != 1 {
		t.Fatal(series)
	}
	p.same("another version", before)
}

// The viewer is stopped while the mover is at it. The trash has one owner or none
// afterwards, never half of one, and the next look at the screen tells which.
func TestLinkB7StopMeanwhile(t *testing.T) {
	for _, c := range []struct {
		at    string
		kill  bool // the mover too
		after string
	}{{"written", false, "own"}, {"written", true, "unset"}, {"named", true, "own"}} {
		t.Run(fmt.Sprint(c.at, " kill ", c.kill), func(t *testing.T) {
			t.Parallel()
			p := fresh(t)
			m := p.start()
			a := p.station("a", p.writable("w"))
			a.up().register()
			r := a.is("unset", "own")
			reached, release := make(chan struct{}), make(chan struct{})
			free := sync.OnceFunc(func() { close(release) })
			t.Cleanup(free)
			var once sync.Once
			m.at(func(step string) bool {
				on := true
				if step == c.at {
					once.Do(func() { close(reached); <-release; on = !c.kill })
				}
				return on
			})
			go func() { _ = a.s.call("POST", "/admin/library-owner", map[string]string{"token": r.Token}, nil) }()
			select {
			case <-reached:
			case <-time.After(20 * time.Second):
				t.Fatal("the mover was not asked:", a.s.log)
			}
			begun := time.Now()
			a.down()
			if took, code := time.Since(begun), a.s.c.ProcessState.ExitCode(); code != 0 || took > 3*time.Second {
				t.Fatalf("exit %d after %v\n%s", code, took, a.s.log)
			}
			free()
			if c.kill {
				m.dead()
				p.start()
			} else {
				for end := time.Now().Add(10 * time.Second); p.onDisk().state != holdSet; time.Sleep(20 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatal("the mover did not finish:", m.log)
					}
				}
			}
			if h := p.onDisk(); h.state != holdSet && h != noHolder {
				t.Fatalf("half an owner: %+v", h)
			}
			a.up().is(c.after, "own")
			if c.after != "own" {
				a.pressed()
				a.is("own", "own")
			}
		})
	}
}
