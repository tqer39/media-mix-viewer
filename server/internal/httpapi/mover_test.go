package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/fsid"
	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/moverclient"
	"github.com/tqer39/media-mix-viewer/server/internal/owner"
)

type moverID struct {
	File string `json:"file"`
	Born string `json:"born"`
}

// fakeMover answers as the real one does, which runs on Linux only. The lab of the
// mover tries this server with the real one.
type fakeMover struct {
	t  *testing.T
	ln net.Listener

	mu     sync.Mutex
	owner  *moverID
	quiet  int64  // seconds that are left until another one can have the trash
	state  string // instead of comparing: broken, newer, unsure, unknown
	how    string // "", "version", "silent", "lost" (does it, but does not say so)
	greets []bool
	when   []time.Time
	others []string // everything else that was sent
	told   moverID
	during func()
}

func (m *fakeMover) relation(who moverID) string {
	switch {
	case m.state != "":
		return m.state
	case m.owner == nil:
		return "unset"
	case *m.owner == who:
		return "own"
	}
	return "other"
}

func (m *fakeMover) seen() string {
	switch {
	case m.state == "unknown":
		return ""
	case m.state != "":
		return "seen-" + m.state
	case m.owner == nil:
		return "none"
	}
	return "seen-" + m.owner.File
}

func (m *fakeMover) standing(who moverID) map[string]any {
	a := map[string]any{"relation": m.relation(who), "since": map[string]int64{"at": 1767225600, "elapsed": 1}}
	if s := m.seen(); s != "" {
		a["seen"] = s
	}
	switch m.relation(who) {
	case "other":
		a["wait"] = m.quiet
		if m.quiet > 0 {
			a["lastContact"] = 120 - m.quiet
		}
	case "unset", "broken":
		a["wait"] = 0
	}
	return a
}

func (m *fakeMover) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/items" { // what is in it is the matter of trash_test.go
		_, _ = w.Write([]byte(`{"marker":"m","items":[]}`))
		return
	}
	var q struct {
		Owner moverID `json:"owner"`
		Count bool    `json:"count"`
		Seen  string  `json:"seen"`
	}
	if err := json.NewDecoder(r.Body).Decode(&q); err != nil || r.Method != http.MethodPost {
		m.t.Error(r.Method, r.URL.Path, err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.told = q.Owner
	switch m.how {
	case "version":
		http.NotFound(w, r)
		return
	case "silent":
		m.mu.Unlock()
		<-r.Context().Done()
		m.mu.Lock()
		return
	}
	if r.URL.Path == "/v1/hello" {
		m.greets, m.when = append(m.greets, q.Count), append(m.when, time.Now())
		_ = json.NewEncoder(w).Encode(m.standing(q.Owner))
		return
	}
	m.others = append(m.others, r.URL.Path)
	if m.during != nil {
		m.during()
	}
	reason := ""
	switch rel := m.relation(q.Owner); {
	case q.Seen != m.seen():
		reason = "owner_changed"
	case rel == "other" && m.quiet > 0:
		reason = "owner_active"
	case rel == "own":
	case rel == "unset", rel == "broken", rel == "other":
		m.owner, m.state = &q.Owner, ""
	default:
		reason = "owner_" + rel
	}
	if m.how == "lost" {
		panic(http.ErrAbortHandler)
	}
	item := m.standing(q.Owner)
	if reason != "" {
		item["reason"] = reason
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"item": item})
}

func (m *fakeMover) set(change func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change()
}

// sent forgets what it tells: how many greetings, and the paths of all else.
func (m *fakeMover) sent() (greets []bool, others []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	greets, others = m.greets, m.others
	m.greets, m.others, m.when = nil, nil, nil
	return greets, others
}

// moverFixture is a server with two writable places and a mover. database is the
// file that the server takes for its database.
type moverFixture struct {
	*ownerFixture
	m        *fakeMover
	socket   string
	database string
}

func newMoverFixture(t *testing.T) *moverFixture {
	t.Helper()
	f := &moverFixture{ownerFixture: newOwnerFixture(t), m: &fakeMover{t: t}, database: filepath.Join(t.TempDir(), "named.db")}
	if err := os.WriteFile(f.database, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "m") // the name of a socket must be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	f.socket = filepath.Join(dir, "s")
	f.serve()
	f.restarted(f.srv.Settings.Mounts)
	// They were made for the file with the tables.
	for _, place := range []string{f.edit, f.imports} {
		if err := os.Remove(filepath.Join(place, owner.Name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.srv.Store.CheckOwner(t.Context()); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *moverFixture) serve() {
	f.t.Helper()
	ln, err := net.Listen("unix", f.socket)
	if err != nil {
		f.t.Fatal(err)
	}
	srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: f.m, ReadHeaderTimeout: time.Second}}
	srv.Start()
	f.m.ln = ln
	f.t.Cleanup(srv.Close)
}

func (f *moverFixture) stopMover() {
	f.t.Helper()
	if err := f.m.ln.Close(); err != nil {
		f.t.Fatal(err)
	}
}

// restarted is the server after a start with these places.
func (f *moverFixture) restarted(mounts []config.Mount) {
	f.t.Helper()
	old := f.srv.Store
	f.srv.Settings.Mounts = mounts
	f.srv.Store = &library.Store{DB: old.DB, Root: old.Root, Extra: mounts, Layouts: old.Layouts, PageTrash: old.PageTrash,
		DBPath: f.database, Mover: moverclient.New(context.Background(), f.socket)}
	if err := f.srv.Store.ConfigureMounts(); err != nil {
		f.t.Fatal(err)
	}
}

func (f *moverFixture) replaceDatabase() {
	f.t.Helper()
	next := f.database + ".next"
	if err := os.WriteFile(next, nil, 0o600); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Rename(next, f.database); err != nil {
		f.t.Fatal(err)
	}
}

// press is what the button does. It tells the code and the text of a refusal.
func (f *moverFixture) press(token string) (int, string) {
	f.t.Helper()
	res := f.do("POST", ownerURL, map[string]string{"token": token})
	return res.Code, res.Body.String()
}

// is compares the places with one state, and the trash.
func (f *moverFixture) is(places library.PlaceState, trash library.TrashState) library.OwnerReport {
	f.t.Helper()
	r := f.report()
	if r.Trash == nil || r.Trash.State != trash {
		f.t.Fatalf("the trash is %+v, want %s", r.Trash, trash)
	}
	for _, p := range r.Places {
		if p.State != places {
			f.t.Fatalf("%+v, want %s", r.Places, places)
		}
	}
	return r
}

var someoneElse = &moverID{"99", "9.9"}

func TestTrashIsDecidedWithOnePress(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		mover  func(m *fakeMover)
		tags   bool // of another database too
		before library.TrashState
	}{
		{"nobody has it", func(*fakeMover) {}, false, library.TrashUnset},
		{"another one had it", func(m *fakeMover) { m.owner = someoneElse }, false, library.TrashOther},
		{"broken", func(m *fakeMover) { m.state = "broken" }, false, library.TrashBroken},
		{"put back from a backup", func(m *fakeMover) { m.owner = someoneElse }, true, library.TrashOther},
		{"tags only", func(m *fakeMover) {}, true, library.TrashOwn},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newMoverFixture(t)
			c.mover(f.m)
			places := library.PlaceOwn
			if c.tags {
				f.takenBy("1")
				places = library.PlaceOther
			}
			if c.before == library.TrashOwn {
				f.report()
				f.m.set(func() { me := f.m.told; f.m.owner = &me })
			}
			r := f.is(places, c.before)
			if r.Token == "" || (r.Mismatched != nil) != c.tags {
				t.Fatalf("%+v", r)
			}
			f.m.sent()
			if code, text := f.press(r.Token); code != http.StatusNoContent {
				t.Fatal(code, text)
			}
			if r := f.is(library.PlaceOwn, library.TrashOwn); r.Token != "" || r.Trash.Since != "2026-01-01T00:00:00Z" {
				t.Fatalf("%+v", r)
			}
			var want []string
			if c.before != library.TrashOwn {
				want = []string{"/v1/owner"}
			}
			if _, others := f.m.sent(); !slices.Equal(others, want) {
				t.Fatal(others)
			}
		})
	}
}

// As long as another viewer is at work, only what this one can see changes hands.
func TestTrashStaysWithTheOneAtWork(t *testing.T) {
	t.Parallel()
	f := newMoverFixture(t)
	f.m.owner, f.m.quiet = someoneElse, 100
	f.takenBy("1")
	r := f.is(library.PlaceOther, library.TrashOther)
	if *r.Trash.LastContact != 20 || *r.Trash.Wait != 100 {
		t.Fatalf("%+v", r.Trash)
	}
	if code, text := f.press(r.Token); code != http.StatusNoContent {
		t.Fatal(code, text)
	}
	r = f.is(library.PlaceOwn, library.TrashOther)
	for range 2 {
		if code, text := f.press(r.Token); code != http.StatusConflict || !strings.Contains(text, "そちらを止め、2分待って") {
			t.Fatal(code, text)
		}
	}
	f.m.set(func() { f.m.quiet = 0 }) // the screen was open all the time
	if code, text := f.press(r.Token); code != http.StatusNoContent {
		t.Fatal(code, text)
	}
	f.is(library.PlaceOwn, library.TrashOwn)
}

// A place that is only out of reach says nothing about whose the trash is.
func TestTrashDoesNotWaitForOtherPlaces(t *testing.T) {
	t.Parallel()
	for _, mover := range []*moverID{nil, someoneElse} {
		for name, spoil := range map[string]func(f *moverFixture){
			"gone": func(f *moverFixture) { f.move(f.imports) },
			"another folder": func(f *moverFixture) {
				f.move(f.imports)
				if err := os.Mkdir(f.imports, 0o750); err != nil {
					f.t.Fatal(err)
				}
			},
			"a later version": func(f *moverFixture) { f.tag(f.imports, `{"v":99}`) },
		} {
			t.Run(fmt.Sprint(name, mover), func(t *testing.T) {
				f := newMoverFixture(t)
				f.m.owner = mover
				spoil(f)
				r := f.report()
				if r.Token == "" || r.Places[1].State == library.PlaceOwn {
					t.Fatalf("%+v", r)
				}
				if code, text := f.press(r.Token); code != http.StatusNoContent {
					t.Fatal(code, text)
				}
				if r := f.report(); r.Trash.State != library.TrashOwn || r.Token != "" {
					t.Fatalf("%+v", r)
				}
			})
		}
	}
}

func (f *moverFixture) move(place string) {
	f.t.Helper()
	aside := place + " aside"
	if err := os.Rename(place, aside); err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = os.RemoveAll(aside) })
}

func (f *moverFixture) tag(place, text string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(place, owner.Name), []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *moverFixture) tags() (all string) {
	f.t.Helper()
	for _, place := range []string{f.edit, f.imports} {
		raw, err := os.ReadFile(filepath.Join(place, owner.Name))
		if err != nil {
			f.t.Fatal(err)
		}
		all += string(raw) + "\n"
	}
	return all
}

// With a tag of another database that has to stay, the trash would be of no use.
func TestNoButtonBesideANewerTag(t *testing.T) {
	t.Parallel()
	f := newMoverFixture(t)
	f.m.owner = someoneElse
	r := f.report()
	f.takenBy("1")
	f.tag(f.imports, `{"v":99}`)
	before := f.tags()
	if r := f.report(); r.Token != "" || r.Trash.State != library.TrashOther {
		t.Fatalf("%+v", r)
	}
	f.refused(r.Token, before)
}

// refused presses, and nothing may happen to the tags or the trash.
func (f *moverFixture) refused(token, tags string) {
	f.t.Helper()
	f.m.sent()
	if code, text := f.press(token); code != http.StatusConflict {
		f.t.Fatal(code, text)
	}
	if now := f.tags(); now != tags {
		f.t.Fatalf("the tags were\n%s and are\n%s", tags, now)
	}
	if _, others := f.m.sent(); len(others) != 0 {
		f.t.Fatal("the mover was asked", others)
	}
}

// These are not for a person to decide here.
func TestNoButtonForATrashThatCannotBeHad(t *testing.T) {
	t.Parallel()
	f := newMoverFixture(t)
	token := f.is(library.PlaceOwn, library.TrashUnset).Token
	for _, state := range []library.TrashState{library.TrashUnsure, library.TrashNewer, library.TrashUnknown} {
		f.m.set(func() { f.m.state = string(state) })
		if r := f.is(library.PlaceOwn, state); r.Token != "" {
			t.Fatalf("%+v", r)
		}
		f.refused(token, f.tags())
	}
	// The tags can be taken over all the same, and the mover is left alone.
	f.takenBy("1")
	for _, state := range []library.TrashState{library.TrashUnsure, library.TrashNewer, library.TrashUnknown} {
		f.takenBy("1")
		f.m.set(func() { f.m.state = string(state) })
		f.m.sent()
		if code, text := f.press(f.is(library.PlaceOther, state).Token); code != http.StatusNoContent {
			t.Fatal(code, text)
		}
		f.is(library.PlaceOwn, state)
		if _, others := f.m.sent(); len(others) != 0 {
			t.Fatal(others)
		}
	}
}

func TestPressIsAboutWhatWasShown(t *testing.T) {
	t.Parallel()
	for _, tags := range []bool{false, true} {
		t.Run(fmt.Sprint("tags ", tags), func(t *testing.T) {
			f := newMoverFixture(t)
			f.m.owner = someoneElse
			if tags {
				f.takenBy("1")
			}
			before := f.tags()
			shown := f.report().Token

			f.m.set(func() { f.m.owner = &moverID{"98", "9.8"} })
			f.refused(shown, before)
			f.m.set(func() { f.m.owner = nil })
			f.refused(shown, before)
			f.m.set(func() { f.m.owner = someoneElse })

			// The mover stops after the screen was opened.
			f.stopMover()
			f.refused(shown, before)
			r := f.report()
			if r.Trash.State != library.TrashStopped || (r.Token != "") != tags {
				t.Fatalf("%+v", r)
			}
			// And one that was stopped is back before the button is pressed.
			f.serve()
			if tags {
				f.refused(r.Token, before)
				f.stopMover()
				if code, text := f.press(r.Token); code != http.StatusNoContent {
					t.Fatal(code, text)
				}
				f.is(library.PlaceOwn, library.TrashStopped)
				f.serve()
			}
			// Now a press does what the screen says.
			r = f.is(library.PlaceOwn, library.TrashOther)
			if code, text := f.press(r.Token); code != http.StatusNoContent {
				t.Fatal(code, text)
			}
			f.is(library.PlaceOwn, library.TrashOwn)
		})
	}
}

func TestPressThatFailsMidway(t *testing.T) {
	t.Parallel()
	t.Run("a tag cannot be rewritten", func(t *testing.T) {
		f := newMoverFixture(t)
		f.takenBy("1")
		r := f.is(library.PlaceOther, library.TrashUnset)
		path, locked, free := filepath.Join(f.imports, owner.Name), os.FileMode(0o400), os.FileMode(0o600)
		if runtime.GOOS != "windows" { // where a file that is read-only gives up its name
			if os.Getuid() == 0 {
				t.Skip("root may write anywhere")
			}
			path, locked, free = f.imports, 0o500, 0o700
		}
		unlock := func() { _ = os.Chmod(path, free) }
		if err := os.Chmod(path, locked); err != nil {
			t.Fatal(err)
		}
		defer unlock()
		if code, text := f.press(r.Token); code != http.StatusConflict || !strings.Contains(text, "書き替えられません") {
			t.Fatal(code, text)
		}
		if _, others := f.m.sent(); len(others) != 0 {
			t.Fatal("the trash went ahead of the tags", others)
		}
		unlock()
		if code, text := f.press(f.report().Token); code != http.StatusNoContent {
			t.Fatal(code, text)
		}
		f.is(library.PlaceOwn, library.TrashOwn)
	})
	for _, tags := range []bool{false, true} {
		t.Run(fmt.Sprint("the answer is lost, tags ", tags), func(t *testing.T) {
			f := newMoverFixture(t)
			if tags {
				f.takenBy("1")
			}
			r := f.report()
			f.m.set(func() { f.m.how = "lost" })
			want := http.StatusConflict
			if tags {
				want = http.StatusNoContent
			}
			if code, text := f.press(r.Token); code != want {
				t.Fatal(code, text)
			}
			f.m.set(func() { f.m.how = "" })
			f.is(library.PlaceOwn, library.TrashOwn)
		})
	}
	t.Run("another database takes a place between the two", func(t *testing.T) {
		f := newMoverFixture(t)
		f.takenBy("1")
		trash, err := f.srv.Store.TrashOwner(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if tags, err := f.srv.Store.TakeOver(t.Context(), f.report().Token, trash); err != nil || !tags {
			t.Fatal(tags, err)
		}
		f.takenBy("2")
		f.m.sent()
		if err := f.srv.Store.ClaimTrash(t.Context(), trash); err == nil {
			t.Fatal("claimed")
		}
		if _, others := f.m.sent(); len(others) != 0 {
			t.Fatal(others)
		}
	})
}

// A slow mover must not hold up those who read.
func TestReadingGoesOnWhileTheTrashIsClaimed(t *testing.T) {
	t.Parallel()
	f := newMoverFixture(t)
	r := f.report()
	saved := 0
	f.m.set(func() {
		f.m.during = func() {
			saved = f.do("PUT", "/api/v1/books/"+f.book+"/progress", map[string]any{"page": 1, "completed": false}).Code
		}
	})
	done := make(chan int, 1)
	go func() { code, _ := f.press(r.Token); done <- code }()
	select {
	case code := <-done:
		if code != http.StatusNoContent || saved >= 300 || saved == 0 {
			t.Fatal(code, saved)
		}
	case <-time.After(hang):
		t.Fatal("saving a page waits for the mover")
	}
}

// The file under the name of the database is another one now, so this server knows
// nothing about it.
func TestNothingIsSentForAReplacedDatabase(t *testing.T) {
	t.Parallel()
	for _, places := range []bool{true, false} {
		t.Run(fmt.Sprint("places ", places), func(t *testing.T) {
			f := newMoverFixture(t)
			if !places {
				f.restarted(nil)
				if err := f.srv.Store.CheckOwner(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			r := f.report()
			if r.Token == "" || r.Trash.State != library.TrashUnset {
				t.Fatalf("%+v", r)
			}
			trash, err := f.srv.Store.TrashOwner(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			f.m.sent()
			f.replaceDatabase()
			if s := f.srv.Store.Greet(t.Context(), greetLimit).State; s != library.TrashUnknown {
				t.Fatal(s)
			}
			if r := f.report(); r.State != "replaced" || r.Token != "" || r.Trash.State != library.TrashUnknown {
				t.Fatalf("%+v", r)
			}
			if code, text := f.press(r.Token); code != http.StatusConflict || !strings.Contains(text, "起動し直して") {
				t.Fatal(code, text)
			}
			if err := f.srv.Store.ClaimTrash(t.Context(), trash); err == nil {
				t.Fatal("claimed")
			}
			if greets, others := f.m.sent(); len(greets)+len(others) != 0 {
				t.Fatal(greets, others)
			}
		})
	}
}

// greeting runs the loop with short pauses until the test ends.
func (f *moverFixture) greeting(every, again time.Duration) {
	f.t.Helper()
	oldEvery, oldAgain := greetEvery, greetAgain
	greetEvery, greetAgain = every, again
	ctx, stop := context.WithCancel(f.t.Context())
	over := make(chan struct{})
	go func() { defer close(over); f.srv.GreetMover(ctx) }()
	f.t.Cleanup(func() { stop(); <-over; greetEvery, greetAgain = oldEvery, oldAgain })
}

func (f *moverFixture) greeted(n int) []bool {
	f.t.Helper()
	for end := time.Now().Add(hang); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		f.m.mu.Lock()
		got := slices.Clone(f.m.greets)
		f.m.mu.Unlock()
		if len(got) >= n {
			return got
		}
	}
	f.t.Fatal("too few greetings")
	return nil
}

func TestGreetings(t *testing.T) {
	// Not beside others: it changes how often a server greets.
	f := newMoverFixture(t)
	f.greeting(30*time.Millisecond, 10*time.Millisecond)
	if got := f.greeted(3); slices.Contains(got, false) {
		t.Fatal(got)
	}
	// Someone made a copy the one in use. This server is still at work, but its time
	// does not count.
	f.takenBy("1")
	f.m.sent()
	if got := f.greeted(4); slices.Contains(got[1:], true) {
		t.Fatal(got)
	}
	// A greeting makes no tag and does not decide anything.
	if _, others := f.m.sent(); len(others) != 0 || !strings.Contains(f.tags(), `"1"`) {
		t.Fatal(others, f.tags())
	}
}

func TestGreetingMakesNoTag(t *testing.T) {
	t.Parallel()
	f := newMoverFixture(t)
	path := filepath.Join(f.edit, owner.Name)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	f.srv.Store.Greet(t.Context(), greetLimit)
	if _, err := os.Lstat(path); err == nil {
		t.Fatal("made a tag")
	}
}

// One greeting that is lost must not make a gap of two minutes.
func TestGreetingIsRepeatedSoon(t *testing.T) {
	// Not beside others: it changes how often a server greets.
	if greetEvery != time.Minute || greetAgain != 10*time.Second || greetLimit != 10*time.Second {
		t.Fatal(greetEvery, greetAgain, greetLimit)
	}
	f := newMoverFixture(t)
	f.stopMover()
	f.greeting(time.Hour, 20*time.Millisecond)
	time.Sleep(100 * time.Millisecond)
	f.serve()
	f.greeted(1)
	time.Sleep(200 * time.Millisecond)
	if greets, _ := f.m.sent(); len(greets) != 1 {
		t.Fatal(greets)
	}
}

// A busy database or a disk that hangs must not make this server look gone.
func TestGreetingsGoOnWhileEverythingIsStuck(t *testing.T) {
	// Not beside others: it measures how long it waits.
	for _, what := range []string{"database", "place"} {
		t.Run(what, func(t *testing.T) {
			f := newMoverFixture(t)
			if what == "database" {
				c, err := f.srv.Store.DB.Conn(t.Context()) // there is only one
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = c.Close() }()
			} else {
				release, ok := fsid.TryReserve("owner:" + f.edit)
				if !ok {
					t.Fatal("busy")
				}
				defer release()
			}
			begun := time.Now()
			for range 6 {
				f.srv.Store.Greet(t.Context(), 50*time.Millisecond)
			}
			if took := time.Since(begun); took > 5*time.Second {
				t.Fatal("greetings wait:", took)
			}
			if greets, _ := f.m.sent(); len(greets) != 6 || slices.Contains(greets, true) {
				t.Fatal(greets)
			}
		})
	}
}

// Whatever the mover does, the rest of the server does not notice.
func TestAnyMoverLeavesTheRestAlone(t *testing.T) {
	// Not beside others: it changes how often a server greets.
	for how, want := range map[string]library.TrashState{"version": library.TrashVersion, "silent": library.TrashStopped, "gone": library.TrashStopped} {
		t.Run(how, func(t *testing.T) {
			f := newMoverFixture(t)
			f.m.how = how
			if how == "gone" {
				f.stopMover()
			}
			f.greeting(30*time.Millisecond, 10*time.Millisecond)
			begun := time.Now()
			f.srv.scanMount(t.Context(), "", false)
			for _, path := range []string{"/api/v1/series", "/api/v1/books/" + f.book, "/api/v1/books/" + f.book + "/pages/0", "/api/v1/scan"} {
				if r := f.do("GET", path, nil); r.Code != http.StatusOK {
					t.Fatal(path, r.Code)
				}
			}
			d := decodeJSON[library.BookDetail](t, f.do("GET", "/api/v1/books/"+f.book, nil))
			if r := f.do("POST", "/api/v1/admin/books/"+f.book+"/pages", library.PageAction{Action: "delete", Version: d.PageEdit.Version, First: 0, Last: 0}); r.Code >= 300 {
				t.Fatal(r.Code, r.Body)
			}
			if took := time.Since(begun); took > 4*time.Second {
				t.Fatal("waited for the mover:", took)
			}
			if r := f.is(library.PlaceOwn, want); r.Token != "" {
				t.Fatalf("%+v", r)
			}
		})
	}
}

// Without a mover the answers are the same to the byte as before there was one.
func TestWithoutAMover(t *testing.T) {
	t.Parallel()
	f := newOwnerFixture(t)
	keys := func() string {
		var all map[string]json.RawMessage
		if err := json.Unmarshal(f.do("GET", ownerURL, nil).Body.Bytes(), &all); err != nil {
			t.Fatal(err)
		}
		var names []string
		for k := range all {
			names = append(names, k)
		}
		slices.Sort(names)
		return strings.Join(names, " ")
	}
	if got := keys(); got != "lastChanged lastRead mismatched places state unfinished unknownTrash" {
		t.Fatal(got)
	}
	f.takenBy("1")
	if got := keys(); got != "lastChanged lastRead mismatched places state token unfinished unknownTrash" {
		t.Fatal(got)
	}
	if s := f.srv.Store.Greet(t.Context(), greetLimit); s.State != library.TrashUnknown {
		t.Fatal(s)
	}
	// Without writable places nothing is compared, not even the database.
	database := filepath.Join(t.TempDir(), "named.db")
	if err := os.WriteFile(database, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.srv.Store = &library.Store{DB: f.srv.Store.DB, Root: f.srv.Store.Root, DBPath: database}
	f.report()
	if err := os.Remove(database); err != nil {
		t.Fatal(err)
	}
	if r := f.report(); r.State != "ok" || r.Trash != nil {
		t.Fatalf("%+v", r)
	}
}

func TestTrashIsForAdministratorsOnly(t *testing.T) {
	t.Parallel()
	f := newMoverFixture(t)
	r := f.report()
	f.m.sent()
	f.auth = token
	for _, res := range []*httptest.ResponseRecorder{f.do("GET", ownerURL, nil), f.do("POST", ownerURL, map[string]string{"token": r.Token})} {
		if res.Code != http.StatusForbidden || strings.Contains(res.Body.String(), "ゴミ箱") {
			t.Fatal(res.Code, res.Body)
		}
	}
	if greets, others := f.m.sent(); len(greets)+len(others) != 0 {
		t.Fatal(greets, others)
	}
}
