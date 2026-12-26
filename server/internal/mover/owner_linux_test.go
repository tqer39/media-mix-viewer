package mover

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func (m *running) hello(who ownerID, counts bool) (h hello) {
	m.Helper()
	raw, err := json.Marshal(map[string]any{"owner": who, "count": counts})
	ck(m, err)
	code, raw, err := send(m.viewer(), "POST", "/v1/hello", raw)
	if err != nil || code != http.StatusOK || json.Unmarshal(raw, &h) != nil || h.Relation == "" || h.Owner == "" {
		m.Fatal(code, string(raw), err, m.log)
	}
	if strings.Contains(string(raw), theOwner.Born) || strings.Contains(string(raw), aCopy.Born) {
		m.Fatal("the answer tells who the owner is:", string(raw))
	}
	return h
}

func (m *running) claim(who ownerID, seen string) claimed {
	m.Helper()
	r, ok := ask[claimed](m, "/v1/owner", map[string]any{"owner": who, "seen": seen})
	if !ok {
		m.Fatal("no answer:", m.log)
	}
	return r
}

// claimed makes who the owner, like a person who has looked before.
func (m *running) claimed(who ownerID) {
	m.Helper()
	if r := m.claim(who, m.shown(who)); r.Reason != "" || r.Relation != relOwn {
		m.Fatalf("%+v\n%s", r, m.log)
	}
}

// shown waits until the mover has noticed what a test did to the file.
func (m *running) shown(who ownerID) string {
	m.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if h := m.hello(who, true); h.Seen == m.seen() {
			return h.Seen
		}
	}
	m.Fatal("the mover does not see the file as it is:", m.log)
	return ""
}

func (m *running) trashAs(who ownerID, n number, b book) result {
	m.Helper()
	r, ok := ask[result](m, "/v1/trash", requestOf(who, n, b))
	if !ok {
		m.Fatal("no answer:", m.log)
	}
	return r
}

func (p *place) ownerPath() string { return filepath.Join(p.lib, trashFolder, ownerFile) }

// setOwner puts a file there as someone else would. nil takes it away.
func (p *place) setOwner(raw []byte) {
	p.Helper()
	if err := os.RemoveAll(p.ownerPath()); err != nil {
		p.Fatal(err)
	}
	if raw != nil {
		p.put(ownerFile, raw)
	}
}

// onDisk is what a mover should make of the file.
func (p *place) onDisk() holder {
	p.Helper()
	raw, err := os.ReadFile(p.ownerPath())
	if errors.Is(err, fs.ErrNotExist) {
		return noHolder
	}
	ck(p, err)
	return decodeOwner(raw)
}

// owners are files of all kinds, with who asks and what comes of it.
var owners = []struct {
	name string
	set  func(p *place)
	who  ownerID
	rel  relation
}{
	{"own", func(p *place) { p.setOwner(ownedBy(theOwner)) }, theOwner, relOwn},
	{"other", func(p *place) { p.setOwner(ownedBy(theOwner)) }, aCopy, relOther},
	{"number used again", func(p *place) { p.setOwner(ownedBy(theOwner)) }, ownerID{theOwner.File, aCopy.Born}, relOther},
	{"numbered anew", func(p *place) { p.setOwner(ownedBy(theOwner)) }, ownerID{"1003", theOwner.Born}, relUnsure},
	{"no date", func(p *place) { p.setOwner(ownedBy(theOwner)) }, ownerID{File: theOwner.File}, relUnsure},
	{"none", func(p *place) { p.setOwner(nil) }, theOwner, relUnset},
	{"none, no date", func(p *place) { p.setOwner(nil) }, ownerID{File: theOwner.File}, relUnsure},
	{"cut", func(p *place) { p.setOwner([]byte(brokenOwner)) }, theOwner, relBroken},
	{"empty", func(p *place) { p.setOwner([]byte{}) }, theOwner, relBroken},
	{"unreadable", func(p *place) { p.setOwner(ownedBy(theOwner)); ck(p, os.Chmod(p.ownerPath(), 0)) }, theOwner, relBroken},
	{"a link", func(p *place) { p.setOwner(nil); ck(p, os.Symlink(stateFile, p.ownerPath())) }, theOwner, relBroken},
	{"newer", func(p *place) { p.setOwner([]byte(newerOwner)) }, theOwner, relNewer},
}

func TestOwnA2EveryRelation(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		m := p.start("MMV_TEST_TICK=3600000") // so that the commands themselves have to look
		for _, c := range owners {
			p.setOwner(ownedBy(theOwner))
			b, next := p.add(c.name+"/b.cbz"), p.add(c.name+"/next.cbz")
			n := m.trashed(b)
			c.set(p)
			before := p.tree()
			if c.rel != relOwn {
				k := newNumber()
				m.is(m.trashAs(c.who, k, next), stateNone, c.rel.refusal())
				p.same(c.name, before)
				if p.recordOf(k) != nil {
					t.Fatal(c.name, "left a record")
				}
			} else {
				k := newNumber()
				m.is(m.trashAs(c.who, k, next), stateTrashed, "")
				m.restored(k, next)
			}
			if h := m.hello(c.who, false); h.Relation != c.rel || h.Seen != p.seen() || h.Owner == holdUnknown {
				t.Fatalf("%s: %+v", c.name, h)
			}
			file := p.tree()[filepath.Join(trashFolder, ownerFile)]
			m.restored(n, b)
			if now := p.tree()[filepath.Join(trashFolder, ownerFile)]; now != file {
				t.Fatalf("%s: owner.json was %q, is %q", c.name, file, now)
			}
		}
	})
}

// seen is what the mover should say is there. It reads as another user than this test.
func (p *place) seen() string {
	p.Helper()
	st, err := os.Lstat(p.ownerPath())
	if err == nil && (!st.Mode().IsRegular() || st.Mode().Perm() == 0) {
		return unreadableHolder.seen
	}
	return p.onDisk().seen
}

func TestOwnA3Form(t *testing.T) {
	needLab(t)
	p := newPlace(t, "ext4", 64)
	b := p.add("b.cbz")
	m := p.start()
	before := p.tree()
	h := m.hello(theOwner, false)
	form := func(change func(map[string]any)) string {
		raw, _ := json.Marshal(request(newNumber(), b))
		var all map[string]any
		d := json.NewDecoder(strings.NewReader(string(raw)))
		d.UseNumber()
		ck(t, d.Decode(&all))
		change(all)
		raw, _ = json.Marshal(all)
		return string(raw)
	}
	long := strings.Repeat("1", 65)
	for _, q := range [][2]string{
		{"trash", form(func(q map[string]any) { delete(q, "owner") })},
		{"trash", form(func(q map[string]any) { q["owner"] = nil })},
		{"trash", form(func(q map[string]any) { q["owner"] = map[string]any{} })},
		{"trash", form(func(q map[string]any) { q["owner"] = map[string]any{"file": "", "born": theOwner.Born} })},
		{"trash", form(func(q map[string]any) { q["owner"] = map[string]any{"file": long, "born": theOwner.Born} })},
		{"trash", form(func(q map[string]any) {
			q["owner"] = map[string]any{"file": theOwner.File, "born": theOwner.Born, "force": true}
		})},
		{"trash", form(func(q map[string]any) { q["force"] = true })},
		{"hello", `{}`}, {"hello", `{"count":true}`}, {"hello", `{"owner":{"file":"1","born":"2"}}`}, {"hello", `{"owner":{"file":"1","born":"2"},"count":true,"x":1}`},
		{"owner", `{}`}, {"owner", `{"seen":"` + h.Seen + `"}`}, {"owner", `{"owner":{"file":"1","born":"2"}}`}, {"owner", `{"owner":{"file":"1","born":"2"},"seen":""}`},
		{"owner", `{"owner":{"file":"1","born":"2"},"seen":"` + h.Seen + `","force":true}`},
	} {
		if code, raw, err := send(m.viewer(), "POST", "/v1/"+q[0], []byte(q[1])); err != nil || code != http.StatusBadRequest {
			t.Errorf("%s %s: %d %s %v", q[0], q[1], code, raw, err)
		}
	}
	p.same("wrong forms", before)
	m.is(m.trash(newNumber(), b), stateTrashed, "")
}

func TestOwnA4Seen(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		m := p.start("MMV_TEST_QUIET=0", "MMV_TEST_TICK=3600000")
		stale := m.hello(aCopy, true).Seen
		for _, c := range owners {
			c.set(p)
			before := p.tree()
			for _, seen := range []string{stale + "x", "none", "unreadable", stale} {
				if seen == p.seen() {
					continue
				}
				r := m.claim(c.who, seen)
				if want := reasonOwnerChanged; r.Reason != want && c.rel != relOwn {
					t.Fatalf("%s: %+v, want %s", c.name, r, want)
				}
				p.same(c.name+", not seen like this", before)
			}
			h := m.hello(c.who, true)
			r := m.claim(c.who, h.Seen)
			can := c.rel == relOther || c.rel == relUnset || c.rel == relBroken
			switch {
			case can:
				if h.Wait == nil || *h.Wait != 0 {
					t.Fatalf("%s: %+v", c.name, h)
				}
				if on := p.onDisk(); r.Reason != "" || r.Relation != relOwn || on.id != c.who || r.Since == nil || *r.Since != on.since || r.Seen != on.seen || on.since.At == 0 {
					t.Fatalf("%s: %+v, on the disk %+v", c.name, r, on)
				}
			case c.rel == relOwn:
				if r.Reason != "" || r.Relation != relOwn {
					t.Fatalf("%s: %+v", c.name, r)
				}
				p.same(c.name, before)
			default:
				if r.Reason != c.rel.refusal() || h.Wait != nil {
					t.Fatalf("%s: %+v, %+v", c.name, r, h)
				}
				p.same(c.name, before)
			}
		}
	})
}

func TestOwnA5OwnerAtWork(t *testing.T) {
	needLab(t)
	p := newPlace(t, "ext4", 64)
	b := p.add("b.cbz")
	m := p.start("MMV_TEST_QUIET=1500")
	time.Sleep(1600 * time.Millisecond) // since it became ready
	for _, counts := range []bool{true, false} {
		m.hello(theOwner, counts)
		before := p.tree()
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
			h := m.hello(aCopy, true)
			if h.Relation != relOther || h.LastContact == nil || h.Wait == nil || *h.Wait == 0 {
				t.Fatalf("%+v", h)
			}
			if r := m.claim(aCopy, h.Seen); r.Reason != reasonOwnerActive || r.Relation != relOther {
				t.Fatalf("counts %v: %+v", counts, r)
			}
			m.is(m.trashAs(aCopy, newNumber(), b), stateNone, reasonOwnerOther)
			m.hello(theOwner, counts)
		}
		p.same("the owner is at work", before)
	}
	time.Sleep(1600 * time.Millisecond)
	m.claimed(aCopy)
	m.is(m.trash(newNumber(), b), stateNone, reasonOwnerOther)
	n := newNumber()
	m.is(m.trashAs(aCopy, n, b), stateTrashed, "")
	m.restored(n, b)
}

// The waiting begins when the mover is ready, each time anew.
func TestOwnA6ReadyAgain(t *testing.T) {
	needLab(t)
	p := newPlace(t, "ext4", 64)
	m := p.start("MMV_TEST_QUIET=2000")
	marker := filepath.Join(p.lib, trashFolder, markerFile)
	for round := range 2 {
		h := m.hello(aCopy, true)
		if h.Wait == nil || *h.Wait == 0 || h.LastContact != nil {
			t.Fatalf("%d: %+v", round, h)
		}
		if r := m.claim(aCopy, h.Seen); r.Reason != reasonOwnerActive {
			t.Fatalf("%d: %+v", round, r)
		}
		time.Sleep(2100 * time.Millisecond)
		if h := m.hello(aCopy, true); h.Wait == nil || *h.Wait != 0 {
			t.Fatalf("%d: %+v", round, h)
		}
		ck(t, os.Rename(marker, marker+" aside"))
		m.wait(false)
		ck(t, os.Rename(marker+" aside", marker))
		m.wait(true)
	}
	// Nobody has to wait for an owner that there is not.
	p.setOwner(nil)
	m.claimed(aCopy)
	p.setOwner([]byte(brokenOwner))
	m.claimed(theOwner)
}

// duringTrash asks for something else while the owner's book is on its way. The answer
// must not come before the book is there.
func duringTrash[R any](m *running, n number, b book, path string, body any) (R, result) {
	m.Helper()
	half, goOn := make(chan struct{}), make(chan struct{})
	m.at(func(s string) bool {
		if s == "recorded" {
			m.at(nil)
			close(half)
			<-goOn
		}
		return true
	})
	first, second := make(chan result, 1), make(chan R, 1)
	go func() { r, _ := ask[result](m, "/v1/trash", request(n, b)); first <- r }()
	<-half
	go func() { r, _ := ask[R](m, path, body); second <- r }()
	select {
	case r := <-second:
		m.Errorf("%s did not wait: %+v", path, r)
		close(goOn)
		return r, <-first
	case <-time.After(500 * time.Millisecond):
	}
	close(goOn)
	return <-second, <-first
}

func TestOwnA7ChangeWhileTrashing(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		m := p.start("MMV_TEST_QUIET=0", "MMV_MOVER_DAY_LIMIT=10000")
		b, next := p.add("half/b.cbz"), p.add("half/next.cbz")
		n := newNumber()
		c, r := duringTrash[claimed](m, n, b, "/v1/owner", map[string]any{"owner": aCopy, "seen": m.shown(aCopy)})
		m.is(r, stateTrashed, "")
		if c.Reason != "" || c.Relation != relOwn {
			t.Fatalf("%+v", c)
		}
		m.is(m.trash(newNumber(), next), stateNone, reasonOwnerOther)
		m.onlyAt(b, inTrash(n))
		moved := 0
		for round := range 10 {
			p.setOwner(ownedBy(theOwner))
			var books []book
			for i := range 20 {
				books = append(books, p.add(fmt.Sprintf("%d/%d.cbz", round, i)))
			}
			seen := m.shown(aCopy)
			var over sync.WaitGroup
			var mu sync.Mutex
			taken := false
			over.Add(1)
			go func() {
				defer over.Done()
				time.Sleep(time.Duration(round*5) * time.Millisecond)
				if r := m.claim(aCopy, seen); r.Reason != "" {
					t.Errorf("%+v", r)
				}
				mu.Lock()
				defer mu.Unlock()
				taken = true
			}()
			refused := false
			// Looked at when both are done: a file of the mover may go while the
			// folders are read.
			places := map[book]string{}
			for _, b := range books {
				mu.Lock()
				late := taken
				mu.Unlock()
				n := newNumber()
				r := m.trash(n, b)
				switch {
				case r.State == stateTrashed && !refused && !late:
					moved++
					places[b] = inTrash(n)
				case r.State == stateNone && r.Reason == reasonOwnerOther:
					refused = true
					places[b] = b.rel
				default:
					t.Errorf("%+v, refused before: %v, after the change: %v", r, refused, late)
				}
			}
			over.Wait()
			for b, at := range places {
				p.onlyAt(b, at)
			}
			m.is(m.trash(newNumber(), p.add(fmt.Sprintf("%d/last.cbz", round))), stateNone, reasonOwnerOther)
		}
		t.Log(moved, "books moved before the changes")
	})
}

func TestOwnA8OnlyTheOwnerCounts(t *testing.T) {
	needLab(t)
	p := newPlace(t, "ext4", 64)
	m := p.start()
	look := func() {
		t.Helper()
		m.hello(aCopy, true)
		m.lookup(newNumber())
		for _, path := range []string{"status", "items"} {
			if code, _, err := send(m.viewer(), "GET", "/v1/"+path, nil); err != nil || code != http.StatusOK {
				t.Fatal(path, code, err)
			}
		}
	}
	before := m.wait(true).Elapsed
	for range 10 {
		look()
		time.Sleep(300 * time.Millisecond)
	}
	if now := m.wait(true).Elapsed; now != before {
		t.Fatalf("a copy made %d into %d", before, now)
	}
	// Between those of the copy, the owner's count as if it were alone.
	first := time.Now()
	m.hello(theOwner, true)
	for range 10 {
		look()
		time.Sleep(200 * time.Millisecond)
		look()
		time.Sleep(200 * time.Millisecond)
		m.hello(theOwner, true)
	}
	want := time.Since(first).Seconds()
	if got := float64(m.wait(true).Elapsed - before); got < want-1.2 || got > want+0.2 {
		t.Fatalf("%v seconds counted in %v", got, want)
	}
}

func TestOwnA9NotCounting(t *testing.T) {
	needLab(t)
	p := newPlace(t, "ext4", 64)
	m := p.start("MMV_TEST_QUIET=0")
	before := m.wait(true).Elapsed
	for range 8 {
		m.hello(theOwner, false)
		time.Sleep(300 * time.Millisecond)
	}
	// One greeting before the change and one after it.
	m.hello(theOwner, true)
	time.Sleep(1200 * time.Millisecond)
	m.claimed(aCopy)
	m.hello(aCopy, true)
	if now := m.wait(true).Elapsed; now != before {
		t.Fatalf("%d became %d", before, now)
	}
}

func TestOwnA10NotReady(t *testing.T) {
	needLab(t)
	p := newPlace(t, "ext4", 64)
	b := p.add("b.cbz")
	for _, raw := range [][]byte{ownedBy(theOwner), nil} {
		p.setOwner(raw)
		goOn := make(chan struct{})
		reached := make(chan struct{})
		m := p.launch(func(s string) bool {
			if s == "loading" {
				close(reached)
				<-goOn
			}
			return true
		})
		<-reached
		unknown := func(why string) {
			t.Helper()
			h := m.hello(theOwner, true)
			if h.Ready || h.Relation != relUnknown || h.Owner != holdUnknown || h.Since != nil || h.Seen != "" || h.Wait != nil || h.LastContact != nil {
				t.Fatalf("%s: %+v", why, h)
			}
		}
		for range 4 {
			unknown("while it reads")
			time.Sleep(400 * time.Millisecond)
		}
		m.at(nil)
		close(goOn)
		if s := m.wait(true); s.Elapsed > 6 { // which is in the file
			t.Fatalf("counted %d seconds", s.Elapsed)
		}
		if h := m.hello(theOwner, false); h.Relation != map[bool]relation{true: relOwn, false: relUnset}[raw != nil] || h.LastContact != nil && raw == nil {
			t.Fatalf("%+v", h)
		}
		marker := filepath.Join(p.lib, trashFolder, markerFile)
		ck(t, os.Rename(marker, marker+" aside"))
		m.wait(false)
		before := p.tree()
		unknown("without a marker")
		for path, body := range map[string]any{"trash": request(newNumber(), b), "owner": map[string]any{"owner": theOwner, "seen": "none"}} {
			raw, err := json.Marshal(body)
			ck(t, err)
			if code, _, err := send(m.viewer(), "POST", "/v1/"+path, raw); err != nil || code != http.StatusServiceUnavailable {
				t.Fatal(path, code, err)
			}
		}
		p.same("not ready", before)
		ck(t, os.Rename(marker+" aside", marker))
		m.wait(true)
		m.stop()
	}
}

// claims are the changes of owner.json that A11 interrupts.
var claims = []struct {
	name   string
	before []byte
}{
	{"first owner", nil},
	{"another owner", ownedBy(theOwner)},
	{"instead of a broken one", []byte(brokenOwner)},
}

// settledOwner starts after an end, and tells whether the new owner is there.
func (p *place) settledOwner(when string, before []byte, kept book, k number) bool {
	p.Helper()
	on := p.onDisk()
	was := noHolder
	if before != nil {
		was = decodeOwner(before)
	}
	is := on.state == holdSet && on.id == aCopy
	if !is && on.seen != was.seen {
		p.Fatalf("%s: neither before nor after: %+v", when, on)
	}
	m := p.start("MMV_TEST_QUIET=0")
	if h := m.hello(aCopy, false); h.Seen != on.seen || (h.Relation == relOwn) != is {
		p.Fatalf("%s: %+v, on the disk %+v", when, h, on)
	}
	m.onlyAt(kept, inTrash(k))
	m.is(m.lookup(k), stateTrashed, "")
	m.claimed(aCopy)
	m.stop()
	return is
}

func TestOwnA11Kill(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		kept := p.add("kept.cbz")
		m := p.start()
		k := m.trashed(kept)
		m.stop()
		for _, c := range claims {
			var steps []string
			ends := map[bool]int{}
			for i := 0; i == 0 || i <= len(steps); i++ { // the first round only counts
				p.setOwner(c.before)
				m := p.start("MMV_TEST_QUIET=0")
				seen := m.hello(aCopy, true).Seen
				left := i - 1
				m.at(func(s string) bool {
					if i == 0 {
						steps = append(steps, s)
						return true
					}
					left--
					return left >= 0
				})
				_, ok := ask[claimed](m, "/v1/owner", map[string]any{"owner": aCopy, "seen": seen})
				if ok != (i == 0) {
					t.Fatal(c.name, i, m.log)
				}
				if i == 0 {
					m.at(nil)
					m.stop()
					if len(steps) != 3 {
						t.Fatal("steps are missing:", steps)
					}
					continue
				}
				m.dead()
				ends[p.settledOwner(fmt.Sprintf("%s, ended at %s", c.name, steps[i-1]), c.before, kept, k)]++
			}
			if ends[true] == 0 || ends[false] == 0 {
				t.Fatal("not both ends were seen:", ends)
			}
		}
	})
}

func TestOwnA11PowerCut(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		f := newFlakey(t, fs)
		kept := f.add("kept.cbz")
		m := f.start()
		k := m.trashed(kept)
		m.stop()
		for _, c := range claims {
			for i := range 4 { // the last one is after the answer
				f.setOwner(c.before)
				m := f.start("MMV_TEST_QUIET=0")
				seen := m.hello(aCopy, true).Seen
				sh(t, "sync", "-f", f.lib)
				left := i
				m.at(func(string) bool {
					if left--; left < 0 {
						f.load(loses)
						return false
					}
					return true
				})
				r, ok := ask[claimed](m, "/v1/owner", map[string]any{"owner": aCopy, "seen": seen})
				if ok != (i == 3) || ok && r.Reason != "" {
					t.Fatal(c.name, i, r, m.log)
				}
				if ok {
					f.load(loses)
					m.kill()
				}
				m.dead()
				f.powerBack()
				if is := f.settledOwner(fmt.Sprintf("%s, power cut at step %d", c.name, i), c.before, kept, k); ok && !is {
					t.Fatal(c.name, "was answered, but is gone after the power cut")
				}
			}
			t.Logf("%s: 4 power cuts", c.name)
		}
	})
}

func TestOwnA12ReturnAll(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		for _, c := range owners {
			p.setOwner(ownedBy(theOwner))
			a, b := p.add(c.name+"/a.cbz"), p.add(c.name+"/b.cbz")
			m := p.start()
			m.trashed(a)
			m.trashed(b)
			m.stop()
			c.set(p)
			before := p.tree()[filepath.Join(trashFolder, ownerFile)]
			if code, out := p.command("return-all"); code != 0 || !strings.Contains(out, "戻した本: 2 冊、残った本: 0 冊") {
				t.Fatal(c.name, code, out)
			}
			p.onlyAt(a, a.rel)
			p.onlyAt(b, b.rel)
			if after := p.tree()[filepath.Join(trashFolder, ownerFile)]; after != before {
				t.Fatalf("%s: %q became %q", c.name, before, after)
			}
		}
	})
}

// The version before this one knows no owner. It has to live with the file, and must
// not take commands that rely on it.
func TestOwnA13VersionBefore(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		program := os.Getenv("MMV_LAB_MOVER_BEFORE")
		if program == "" {
			t.Fatal("MMV_LAB_MOVER_BEFORE must name the program of the version before")
		}
		p := newPlace(t, fs, 320)
		old := func(args ...string) *exec.Cmd {
			c := p.program(append([]string{"mover"}, args...), nil)
			c.Path = program
			return c
		}
		file := filepath.Join(trashFolder, ownerFile)
		for _, c := range owners {
			p.setOwner(ownedBy(theOwner))
			b, next := p.add(c.name+"/b.cbz"), p.add(c.name+"/next.cbz")
			m := p.start()
			m.trashed(b)
			m.stop()
			c.set(p)
			p.put(ownerFile+tempSuffix, []byte(brokenOwner))
			before := p.tree()
			m = p.follow(old(), nil)
			m.wait(true)
			for path, want := range map[string]int{"trash": http.StatusBadRequest, "hello": http.StatusNotFound, "owner": http.StatusNotFound} {
				raw, err := json.Marshal(request(newNumber(), next))
				ck(t, err)
				if code, raw, err := send(m.viewer(), "POST", "/v1/"+path, raw); err != nil || code != want {
					t.Fatal(c.name, path, code, string(raw), err)
				}
			}
			p.onlyAt(next, next.rel)
			m.stop()
			if out, err := old("return-all").CombinedOutput(); err != nil || !strings.Contains(string(out), "戻した本: 1 冊、残った本: 0 冊") {
				t.Fatal(c.name, err, string(out))
			}
			p.onlyAt(b, b.rel)
			after := p.tree()
			for _, name := range []string{file, file + tempSuffix} {
				if after[name] != before[name] {
					t.Fatalf("%s: %q was %q, is %q", c.name, name, before[name], after[name])
				}
			}
			// And back again to this version, which goes on with the same owner.
			p.setOwner(ownedBy(theOwner))
			m = p.start()
			if h := m.hello(theOwner, true); h.Relation != relOwn {
				t.Fatalf("%s: %+v", c.name, h)
			}
			m.stop()
		}
	})
}

func TestOwnA14UsedNumbers(t *testing.T) {
	needLab(t)
	p := newPlace(t, "ext4", 64)
	a, b := p.add("a.cbz"), p.add("b.cbz")
	m := p.start()
	na, nb := m.trashed(a), m.trashed(b)
	m.restored(nb, b)
	before := p.tree()
	for _, who := range []ownerID{aCopy, theOwner, {File: "7"}} {
		m.is(m.trashAs(who, na, a), stateTrashed, "")
		m.is(m.trashAs(who, nb, b), stateRestored, "")
		m.is(m.trashAs(who, na, b), stateNone, reasonNumber)
	}
	p.same("sent again", before)
}

func TestOwnA15AtTheSameTime(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		m := p.start("MMV_MOVER_DAY_LIMIT=10000")
		half := p.add("half/b.cbz")
		n := newNumber()
		back, there := duringTrash[result](m, n, half, "/v1/restore", map[string]any{"number": n})
		m.is(there, stateTrashed, "")
		m.is(back, stateRestored, "")
		p.onlyAt(half, half.rel)
		var books []book
		for i := range 4 {
			books = append(books, p.add(fmt.Sprintf("s/%d.cbz", i)))
		}
		var mu sync.Mutex
		var numbers []number
		stop := make(chan struct{})
		var copies sync.WaitGroup
		copies.Add(1)
		go func() { // the copy puts back whatever it finds
			defer copies.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				mu.Lock()
				all := slices.Clone(numbers[max(0, len(numbers)-6):])
				mu.Unlock()
				for _, n := range all {
					if _, ok := ask[result](m, "/v1/restore", map[string]any{"number": n}); !ok {
						t.Error("no answer")
						return
					}
				}
			}
		}()
		for i := range 60 {
			b := books[i%len(books)]
			n := newNumber()
			mu.Lock()
			numbers = append(numbers, n)
			mu.Unlock()
			m.trash(n, b)
			if at := p.whereNow(b); len(at) > 1 {
				t.Fatalf("%q is at %q", b.rel, at)
			}
			if i%3 == 0 {
				m.restore(n)
			}
		}
		close(stop)
		copies.Wait()
		for _, n := range numbers {
			m.restore(n)
		}
		for _, b := range books {
			p.onlyAt(b, b.rel)
		}
		if s := m.wait(true); s.InTrash != 0 || s.Check != 0 {
			t.Fatalf("%+v", s)
		}
	})
}

// whereNow looks at the two folders of a book alone, while others move it.
func (p *place) whereNow(b book) (found []string) {
	p.Helper()
	for _, dir := range []string{filepath.Dir(b.rel), trashFolder} {
		all, err := os.ReadDir(filepath.Join(p.lib, dir))
		ck(p, err)
		for _, e := range all {
			if st, err := e.Info(); err == nil && identityOf(&unix.Stat_t{Size: st.Size(), Mtim: unix.NsecToTimespec(st.ModTime().UnixNano()), Ino: st.Sys().(*syscall.Stat_t).Ino}) == b.identity {
				found = append(found, filepath.Join(dir, e.Name()))
			}
		}
	}
	return found
}

// The file goes away or breaks while the mover runs.
func TestOwnA17FileChanges(t *testing.T) {
	needLab(t)
	p := newPlace(t, "ext4", 64)
	b := p.add("b.cbz")
	for name, c := range map[string]struct {
		set  func()
		want relation
	}{
		"gone":   {func() { p.setOwner(nil) }, relUnset},
		"broken": {func() { p.setOwner([]byte(brokenOwner)) }, relBroken},
	} {
		p.setOwner(ownedBy(theOwner))
		m := p.start() // looks around every 300 ms
		if h := m.hello(theOwner, true); h.Relation != relOwn {
			t.Fatalf("%+v", h)
		}
		c.set()
		for end := time.Now().Add(5 * time.Second); m.hello(theOwner, true).Relation != c.want; time.Sleep(50 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: %+v", name, m.hello(theOwner, true))
			}
		}
		m.claimed(theOwner)
		m.restored(m.trashed(b), b)
		m.stop()

		// Without looking around, a refused command is enough to learn it.
		m = p.start("MMV_TEST_TICK=3600000", "MMV_TEST_QUIET=0")
		for _, command := range []func(seen string){
			func(string) { m.is(m.trash(newNumber(), b), stateNone, c.want.refusal()) },
			func(seen string) {
				if r := m.claim(aCopy, seen); r.Reason != reasonOwnerChanged || r.Relation != c.want {
					t.Fatalf("%s: %+v", name, r)
				}
			},
		} {
			seen := m.hello(aCopy, true).Seen
			c.set()
			command(seen)
			if h := m.hello(theOwner, true); h.Relation != c.want {
				t.Fatalf("%s: %+v", name, h)
			}
			m.claimed(theOwner)
		}
		m.stop()
	}
}

func TestOwnA18NotWritten(t *testing.T) {
	needLab(t)
	t.Run("full", func(t *testing.T) {
		p := newPlace(t, "ext4", 64)
		m := p.start("MMV_TEST_QUIET=0")
		h := m.hello(aCopy, true)
		before := p.tree()
		empty := p.fill()
		if r := m.claim(aCopy, h.Seen); r.Reason != reasonNoSpace || r.Relation != relOther || r.Seen != h.Seen {
			t.Fatalf("%+v", r)
		}
		p.same("no space", before)
		empty()
		m.claimed(aCopy)
	})
	// The file has its new name, and then the disk fails to confirm it.
	t.Run("not confirmed", func(t *testing.T) {
		f := newFlakey(t, "ext4")
		m := f.start("MMV_TEST_QUIET=0", "MMV_TEST_TICK=3600000")
		h := m.hello(aCopy, true)
		sh(t, "sync", "-f", f.lib)
		m.at(func(s string) bool {
			if s == "named" {
				m.at(nil)
				f.load(fails)
			}
			return true
		})
		r := m.claim(aCopy, h.Seen)
		on := f.onDisk()
		if r.Reason != reasonIO || on.id != aCopy || r.Relation != relOwn || r.Seen != on.seen {
			t.Fatalf("%+v, on the disk %+v", r, on)
		}
		if h := m.hello(aCopy, true); h.Relation != relOwn || h.Seen != on.seen {
			t.Fatalf("%+v", h)
		}
		m.kill()
		f.powerBack()
		m = f.start("MMV_TEST_QUIET=0")
		if h := m.hello(aCopy, true); h.Seen != f.onDisk().seen {
			t.Fatalf("%+v", h)
		}
		m.claimed(aCopy)
	})
}
