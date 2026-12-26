package mover

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The names L1 to L22 are those of the conditions this has to meet before it may
// be used. docs/mover.md lists them.

func onEach(t *testing.T, test func(t *testing.T, fs string)) {
	needLab(t)
	for _, fs := range fileSystems {
		t.Run(fs, func(t *testing.T) { t.Parallel(); test(t, fs) })
	}
}

func TestL1Rename(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		b, c := p.add("series/a.cbz"), p.add("b.cbz")
		before := p.tree()
		m := p.start()
		n, k := m.trashed(b), m.trashed(c)
		if got, want := p.tree()[inTrash(n)], before[b.rel]; got != want {
			t.Fatalf("in the trash %q, was %q", got, want)
		}
		m.restored(k, c)

		// Another file under the name in the trash, and one under the old name.
		used := newNumber()
		p.put(used.book(), []byte("something else"))
		still := p.tree()
		m.is(m.trash(used, c), stateNone, reasonNumber)
		p.same("name used in the trash", still)
		other := p.add(b.rel)
		still = p.tree()
		m.is(m.restore(n), stateTrashed, reasonOccupied)
		p.same("place taken", still)
		ck(t, os.Remove(filepath.Join(p.lib, other.rel)))
		ck(t, os.Remove(filepath.Join(p.lib, inTrash(used))))
		m.stop()

		// The rename itself must refuse, not only the look before it.
		lib, err := openLibrary(p.lib)
		ck(t, err)
		ck(t, os.WriteFile(filepath.Join(p.lib, "x"), []byte("x"), 0o600))
		ck(t, os.WriteFile(filepath.Join(p.lib, "y"), []byte("y"), 0o600))
		still = p.tree()
		if err := moveBook(lib, "x", lib, "y"); !errors.Is(err, unix.EEXIST) {
			t.Fatal(err)
		}
		p.same("rename onto a file", still)
		ck(t, errors.Join(lib.Close(), os.Remove(filepath.Join(p.lib, "x")), os.Remove(filepath.Join(p.lib, "y"))))

		p.detach()
		p.attach()
		m = p.start()
		m.is(m.lookup(n), stateTrashed, "")
		m.restored(n, b)
		m.stop()
		after := p.tree()
		for _, b := range []book{b, c} {
			if after[b.rel] != before[b.rel] {
				t.Fatalf("%q was %q, is %q", b.rel, before[b.rel], after[b.rel])
			}
		}
	})
}

func TestL2MountInside(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		p.add("other/a.cbz")
		elsewhere := filepath.Join(p.disk, "elsewhere")
		ck(t, os.Mkdir(elsewhere, 0o755))
		inside := filepath.Join(p.lib, "other")
		sh(t, "mount", "--bind", elsewhere, inside)
		b := p.add("other/b.cbz")
		file := p.add("file.cbz")
		sh(t, "mount", "--bind", filepath.Join(p.lib, file.rel), filepath.Join(p.lib, file.rel))
		m := p.start()
		before := p.tree()
		m.is(m.trash(newNumber(), b), stateNone, reasonOtherDisk)
		m.is(m.trash(newNumber(), file), stateNone, reasonOtherDisk)
		p.same("a mount inside", before)
		m.stop()
		sh(t, "umount", filepath.Join(p.lib, file.rel))
		sh(t, "umount", inside)

		// The trash on a mount of its own, of the same disk.
		trash := filepath.Join(p.lib, trashFolder)
		sh(t, "mount", "--bind", trash, trash)
		before = p.tree()
		if code, out := p.command(""); code != 1 || !strings.Contains(out, trashFolder) {
			t.Fatal(code, out)
		}
		p.same("the trash is a mount", before)
		sh(t, "umount", trash)
	})
}

func TestL7Outside(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		b := p.add("series/real.cbz")
		outside := filepath.Join(p.disk, "outside")
		ck(t, os.Mkdir(outside, 0o755))
		secret := filepath.Join(outside, "o.cbz")
		ck(t, os.WriteFile(secret, []byte("outside"), 0o644))
		ck(t, os.Chown(secret, moverUID, moverUID))
		ck(t, os.Symlink(secret, filepath.Join(p.lib, "link.cbz")))
		ck(t, os.Symlink("real.cbz", filepath.Join(p.lib, "series/inner.cbz")))
		ck(t, os.Symlink(outside, filepath.Join(p.lib, "folder")))
		ck(t, os.Symlink("series", filepath.Join(p.lib, "inner")))
		twice := p.add("twice.cbz")
		ck(t, os.Link(filepath.Join(p.lib, twice.rel), filepath.Join(p.lib, "second name.cbz")))
		ck(t, unix.Mkfifo(filepath.Join(p.lib, "pipe.cbz"), 0o666))
		ck(t, os.Mkdir(filepath.Join(p.lib, "directory.cbz"), 0o777))
		p.add("plain.zip")
		p.add(".hidden/a.cbz")
		p.add(".hidden.cbz")
		own := filepath.Join(p.lib, ".mmv-owner")
		ck(t, os.WriteFile(own, []byte("tag"), 0o644))
		m := p.start()
		before := p.tree()
		var st unix.Stat_t
		ck(t, unix.Stat(secret, &st))
		for rel, why := range map[string]reason{
			"link.cbz": reasonPath, "series/inner.cbz": reasonPath, "folder/o.cbz": reasonPath, "inner/real.cbz": reasonPath,
			"twice.cbz": reasonLinked, "pipe.cbz": reasonNotFile, "directory.cbz": reasonNotFile,
			"../outside/o.cbz": reasonPath, "series/../series/real.cbz": reasonPath, secret: reasonPath, "series//real.cbz": reasonPath,
			"plain.zip": reasonPath, ".hidden/a.cbz": reasonPath, ".hidden.cbz": reasonPath, ".mmv-owner": reasonPath,
			".mmv-trash/state.json": reasonPath, "none.cbz": reasonNotFound, "none/none.cbz": reasonNotFound, "series/real.cbz/x.cbz": reasonNotFound,
		} {
			// As exact as someone who can see the file could ask for it.
			var is unix.Stat_t
			_ = unix.Stat(filepath.Join(p.lib, rel), &is)
			for _, id := range []identity{identityOf(&is), identityOf(&st)} {
				if r := m.trash(newNumber(), book{rel: rel, id: bookID(rel), identity: id}); r.State != stateNone || r.Reason != why {
					t.Errorf("%q: %+v, want %s", rel, r, why)
				}
			}
			seen, _ := ask[[]inspected](m, "/v1/inspect", map[string]any{"items": []inspectRequest{{bookID(rel), []byte(rel)}}})
			if len(seen) != 1 || seen[0].Reason != why || seen[0].identity != nil {
				t.Errorf("inspect %q: %+v", rel, seen)
			}
		}
		wrong := b
		wrong.id = bookID("other.cbz")
		m.is(m.trash(newNumber(), wrong), stateNone, reasonPath)
		for _, change := range []func(*identity){func(i *identity) { i.Size++ }, func(i *identity) { i.Mtime++ }, func(i *identity) { i.Inode++ }} {
			wrong = b
			change(&wrong.identity)
			m.is(m.trash(newNumber(), wrong), stateNone, reasonChanged)
		}
		p.same("refused paths", before)
		if raw, err := os.ReadFile(secret); err != nil || string(raw) != "outside" {
			t.Fatal(string(raw), err)
		}
		m.restored(m.trashed(b), b)

		// A folder on the way back that is now a link.
		n := m.trashed(b)
		ck(t, os.Rename(filepath.Join(p.lib, "series"), filepath.Join(p.lib, "moved")))
		ck(t, os.Symlink(outside, filepath.Join(p.lib, "series")))
		m.is(m.restore(n), stateTrashed, reasonOccupied)
		ck(t, os.Remove(filepath.Join(p.lib, "series")))
		ck(t, os.WriteFile(filepath.Join(p.lib, "series"), []byte("a file"), 0o644))
		m.is(m.restore(n), stateTrashed, reasonNoFolder)
		m.onlyAt(b, inTrash(n))
		m.stop()

		// The trash is a link, to a trash that would do.
		trash := filepath.Join(p.lib, trashFolder)
		ck(t, os.Rename(trash, filepath.Join(p.lib, "real trash")))
		ck(t, os.Symlink("real trash", trash))
		before = p.tree()
		for _, name := range []string{"", "return-all", "init"} {
			if code, out := p.command(name); code != 1 {
				t.Fatal(name, code, out)
			}
		}
		p.same("the trash is a link", before)
	})
}

func TestL8Swap(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		m := p.start()
		full := func(b book) string { return filepath.Join(p.lib, b.rel) }
		aside := func(b book) string { return filepath.Join(p.lib, "aside "+b.hash) }
		for _, at := range []string{"checked", "recorded", "moved"} {
			for name, do := range map[string]func(b, other book){
				"another file":   func(b, other book) { ck(t, os.Rename(full(b), aside(b))); ck(t, os.Rename(full(other), full(b))) },
				"file gone":      func(b, _ book) { ck(t, os.Rename(full(b), aside(b))) },
				"longer":         func(b, _ book) { addTo(t, full(b)) },
				"a folder":       func(b, _ book) { ck(t, os.Rename(full(b), aside(b))); ck(t, os.Mkdir(full(b), 0o755)) },
				"a link":         func(b, _ book) { ck(t, os.Rename(full(b), aside(b))); ck(t, os.Symlink("x", full(b))) },
				"name taken":     func(b, other book) { ck(t, os.Rename(full(b), aside(b))); ck(t, os.Rename(full(other), full(b))) },
				"folder moved":   func(b, _ book) { ck(t, os.Rename(filepath.Dir(full(b)), filepath.Dir(full(b))+" new")) },
				"nothing at all": func(book, book) {},
			} {
				b, other := p.add(at+" "+name+"/b.cbz"), p.add(at+" "+name+"/other.cbz")
				n := newNumber()
				if at == "moved" && name != "name taken" && name != "nothing at all" {
					continue // the file has left its old place
				}
				count := len(p.tree())
				m.at(func(s string) bool {
					if s == at {
						m.at(nil)
						if at == "moved" && name == "name taken" {
							// Something else in the trash under the number, and the old name taken.
							ck(t, os.Rename(filepath.Join(p.lib, inTrash(n)), aside(b)))
							addTo(t, aside(b))
							ck(t, os.Rename(aside(b), filepath.Join(p.lib, inTrash(n))))
							ck(t, os.Rename(full(other), full(b)))
						} else {
							do(b, other)
						}
					}
					return true
				})
				r := m.trash(n, b)
				if r.Reason == "" && name != "nothing at all" && name != "folder moved" {
					t.Errorf("%s, %s: %+v", at, name, r)
				}
				if name == "another file" && r.State != stateRestored {
					t.Errorf("%s, %s was not put back: %+v", at, name, r)
				}
				if name == "another file" {
					p.onlyAt(other, b.rel)
				}
				// Only the record is more than before. "a folder" and "a link" made one entry.
				want := count + 1
				if name == "a folder" || name == "a link" {
					want++
				}
				if got := len(p.tree()); got != want {
					t.Errorf("%s, %s: %d entries, want %d", at, name, got, want)
				}
				if name != "longer" && (at != "moved" || name != "name taken") {
					if len(p.where(b)) != 1 {
						t.Errorf("%s, %s: the book is at %q", at, name, p.where(b))
					}
				}
				if len(p.where(other)) != 1 {
					t.Errorf("%s, %s: the other is at %q", at, name, p.where(other))
				}
			}
		}
		b := p.add("next.cbz")
		m.restored(m.trashed(b), b)
	})
}

func addTo(t *testing.T, path string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	ck(t, err)
	_, err = f.WriteString("more")
	ck(t, errors.Join(err, f.Close()))
}

func TestL10FileSystem(t *testing.T) {
	needLab(t)
	refused := func(t *testing.T, mount func(dir string)) {
		dir := labDir(t)
		p := &place{TB: t, dir: dir, lib: filepath.Join(dir, "library"), run: filepath.Join(dir, "run")}
		ck(t, os.Mkdir(p.lib, 0o755))
		ck(t, os.Mkdir(p.run, 0o755))
		mount(p.lib)
		t.Cleanup(func() { sh(t, "umount", p.lib) })
		before := p.tree()
		for _, name := range []string{"init", "", "return-all"} {
			if code, out := p.command(name); code != 1 || !strings.Contains(out, "ファイルシステム") {
				t.Fatal(name, code, out)
			}
		}
		p.same("another file system", before)
	}
	t.Run("tmpfs", func(t *testing.T) {
		refused(t, func(dir string) {
			sh(t, "mount", "-t", "tmpfs", "-o", fmt.Sprintf("uid=%d,gid=%d", moverUID, moverUID), "tmpfs", dir)
		})
	})
	t.Run("exfat", func(t *testing.T) {
		if _, err := exec.LookPath("mkfs.exfat"); err != nil {
			t.Skip("NOT TRIED: no mkfs.exfat")
		}
		if out, err := exec.Command("modprobe", "exfat").CombinedOutput(); err != nil {
			t.Skipf("NOT TRIED: no exfat here: %s", out)
		}
		refused(t, func(dir string) {
			img := filepath.Join(filepath.Dir(dir), "image")
			ck(t, os.WriteFile(img, nil, 0o600))
			ck(t, os.Truncate(img, 32<<20))
			sh(t, "mkfs.exfat", img)
			sh(t, "mount", "-o", fmt.Sprintf("loop,uid=%d,gid=%d", moverUID, moverUID), img, dir)
		})
	})
}

// moves are the changes that L11 and L12 interrupt. Each returns the number, and
// what to ask the mover for.
var moves = []struct {
	name    string
	prepare func(m *running, i int) (book, number)
	ask     func(m *running, b book, n number) bool
	end     state
}{
	{"trash", func(m *running, i int) (book, number) {
		return m.add(fmt.Sprintf("trash %d/b.cbz", i)), newNumber()
	}, func(m *running, b book, n number) bool {
		_, ok := ask[result](m, "/v1/trash", request(n, b))
		return ok
	}, stateTrashed},
	{"restore", func(m *running, i int) (book, number) {
		b := m.add(fmt.Sprintf("restore %d/b.cbz", i))
		return b, m.trashed(b)
	}, askRestore, stateRestored},
	{"restore into new folders", func(m *running, i int) (book, number) {
		b := m.add(fmt.Sprintf("folders %d/one/b.cbz", i))
		ck(m, os.Chmod(filepath.Join(m.lib, fmt.Sprintf("folders %d", i)), 0o755))
		n := m.trashed(b)
		ck(m, os.RemoveAll(filepath.Join(m.lib, fmt.Sprintf("folders %d", i))))
		return b, n
	}, askRestore, stateRestored},
}

func askRestore(m *running, _ book, n number) bool {
	_, ok := ask[result](m, "/v1/restore", map[string]any{"number": n})
	return ok
}

// consistent compares the record with the files and the table, and returns the state.
func (m *running) consistent(b book, n number) state {
	m.Helper()
	at := m.where(b)
	r := m.lookup(n)
	want := map[state]string{stateTrashed: inTrash(n), stateRestored: b.rel, stateNone: b.rel}[r.State]
	if len(at) != 1 || at[0] != want || r.Reason != "" {
		m.Fatalf("%q is at %q, answer %+v\n%s", b.rel, at, r, m.log)
	}
	switch rec := m.recordOf(n); {
	case r.State == stateNone && rec != nil, r.State != stateNone && (rec == nil || rec.State != r.State):
		m.Fatalf("answer %+v, record %+v", r, rec)
	}
	for name := range m.tree() {
		if strings.Contains(name, folderPrefix) || strings.HasSuffix(name, tempSuffix) || strings.Contains(name, "probe") {
			m.Fatalf("%q was left", name)
		}
	}
	return r.State
}

func TestL11Kill(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		limits := "MMV_MOVER_DAY_LIMIT=10000"
		for _, move := range moves {
			var steps []string
			m := p.start(limits)
			b, n := move.prepare(m, 0)
			m.at(func(s string) bool { steps = append(steps, s); return true })
			if !move.ask(m, b, n) || m.consistent(b, n) != move.end {
				t.Fatal(move.name, m.log)
			}
			t.Logf("%s: %d steps: %s", move.name, len(steps), strings.Join(steps, ", "))
			if len(steps) < 10 {
				t.Fatal("steps are missing")
			}
			for i := range steps {
				m.at(nil)
				b, n := move.prepare(m, i+1)
				left := i
				m.at(func(string) bool { left--; return left >= 0 })
				if move.ask(m, b, n) {
					t.Fatalf("%s: step %d did not end the mover", move.name, i)
				}
				m.dead()
				if at := p.where(b); len(at) != 1 {
					t.Fatalf("%s, %s (%d): the book is at %q", move.name, steps[i], i, at)
				}
				// The next start is ended at its first step as well, if it has one.
				again := p.launch(func(string) bool { return false }, limits)
				select {
				case <-again.over:
				case <-time.After(200 * time.Millisecond):
					again.kill()
				}
				m = p.start(limits)
				first := m.consistent(b, n)
				settled := p.tree()
				m.kill()
				m = p.start(limits)
				if second := m.consistent(b, n); second != first {
					t.Fatalf("%s, %s: %s, then %s", move.name, steps[i], first, second)
				}
				p.same("a second start after "+move.name+", "+steps[i], settled)
				// And what was interrupted can be done now.
				switch {
				case move.end == stateTrashed && first != stateTrashed:
					m.restored(m.trashed(b), b)
				case first == stateTrashed:
					m.restored(n, b)
				}
			}
			m.stop()
		}
	})
}

// old puts a finished move into the trash as if it had ended days ago.
func (p *place) old(b book) number {
	n := newNumber()
	long := time.Now().Add(-100 * time.Hour).Unix()
	p.put(string(n)+recordSuffix, encode(record{Path: []byte(b.rel), identity: b.identity,
		summary: summary{recordVersion, n, b.id, stateRestored, stamp{long, 10}, &stamp{long + 60, 20}}}))
	return n
}

func TestL11KillWhilePacking(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		b, kept := p.add("series/b.cbz"), p.add("kept.cbz")
		p.put(stateFile, encode(savedState{recordVersion, 1000000}))
		m := p.start()
		k := m.trashed(kept)
		m.stop()
		packed := []number{p.old(b)} // so that there is a file to replace
		p.start().stop()
		check := func(m *running, all []number) {
			t.Helper()
			for _, n := range all {
				m.is(m.lookup(n), stateRestored, "")
				// The number is used up, so the book stays.
				m.is(m.trash(n, b), stateRestored, "")
			}
			m.is(m.lookup(k), stateTrashed, "")
			m.onlyAt(b, b.rel)
			m.onlyAt(kept, inTrash(k))
			if s := m.wait(true); s.InTrash != 1 || s.LastDay != 1 || s.Check != 0 {
				t.Fatalf("%+v", s)
			}
		}
		var steps []string
		packed = append(packed, p.old(b), p.old(b))
		m = p.launch(func(s string) bool { steps = append(steps, s); return true })
		m.wait(true)
		check(m, packed)
		m.stop()
		t.Logf("%d steps: %s", len(steps), strings.Join(steps, ", "))
		for len(steps) > 0 && steps[len(steps)-1] != "record removed" {
			steps = steps[:len(steps)-1] // the time that is saved at the end
		}
		if len(steps) < 7 {
			t.Fatal("steps are missing")
		}
		for i := range steps {
			packed = append(packed, p.old(b), p.old(b))
			left := i
			p.launch(func(string) bool { left--; return left >= 0 }).dead()
			m = p.start()
			check(m, packed)
			m.stop()
			before := p.tree()
			m = p.start()
			check(m, packed)
			m.kill()
			p.same("a second start", before)
		}
		raw, err := os.ReadFile(filepath.Join(p.lib, trashFolder, finishedFile))
		ck(t, err)
		lines, err := decodeFinished(raw)
		if err != nil || len(lines) != len(packed) {
			t.Fatalf("%d lines for %d moves: %v", len(lines), len(packed), err)
		}
		if strings.Contains(string(raw), base64.StdEncoding.EncodeToString([]byte(b.rel))) {
			t.Fatal("a path was kept")
		}
	})
}

// flakey is the disk of a place behind a device that can lose everything that is
// written from some moment on, like a power cut.
type flakey struct {
	*place
	name, size, loop string
}

func newFlakey(t *testing.T, fs string) *flakey {
	if out, err := exec.Command("modprobe", "dm-flakey").CombinedOutput(); err != nil {
		t.Skipf("L12 NOT CONFIRMED: no dm-flakey here: %s", out)
	}
	p := newPlace(t, fs, 320)
	p.unmount()
	f := &flakey{place: p, name: "mmv-lab-" + fs, loop: p.dev, size: sh(t, "blockdev", "--getsz", p.dev)}
	sh(t, "dmsetup", "create", f.name, "--table", f.table(false))
	t.Cleanup(func() {
		f.unmount()
		sh(t, "dmsetup", "remove", "--retry", f.name)
	})
	f.mount("/dev/mapper/" + f.name)
	return f
}

func (f *flakey) table(lose bool) string {
	if lose {
		return fmt.Sprintf("0 %s flakey %s 0 0 1000 1 drop_writes", f.size, f.loop)
	}
	return fmt.Sprintf("0 %s flakey %s 0 1000 0", f.size, f.loop)
}

func (f *flakey) load(lose bool) {
	f.Helper()
	sh(f, "dmsetup", "suspend", "--nolockfs", f.name) // or it would write everything out first
	sh(f, "dmsetup", "load", f.name, "--table", f.table(lose))
	sh(f, "dmsetup", "resume", f.name)
}

// powerBack ends what is left and shows what the disk really had.
func (f *flakey) powerBack() {
	f.Helper()
	f.unmount()
	f.load(false)
	f.mount("/dev/mapper/" + f.name)
}

func TestL12PowerCut(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		f := newFlakey(t, fs)
		// The disk must really lose what was not synced.
		kept := f.add("kept.cbz")
		sh(t, "sync", "-f", f.lib)
		lost := f.add("lost.cbz")
		f.load(true)
		f.powerBack()
		f.onlyAt(kept, kept.rel)
		if at := f.where(lost); len(at) != 0 {
			t.Fatal("this disk loses nothing:", at)
		}

		limits := "MMV_MOVER_DAY_LIMIT=10000"
		for _, move := range moves {
			n := 0
			m := f.start(limits)
			b, k := move.prepare(m, 0)
			m.at(func(string) bool { n++; return true })
			move.ask(m, b, k)
			for i := range n + 1 { // the last one is after the answer
				m.at(nil)
				b, k := move.prepare(m, i+1)
				sh(t, "sync", "-f", f.lib)
				left := i
				m.at(func(string) bool {
					if left--; left < 0 {
						f.load(true)
						return false
					}
					return true
				})
				if move.ask(m, b, k) != (i == n) {
					t.Fatal(move.name, i, m.log)
				}
				if i == n {
					f.load(true)
					m.kill()
				}
				m.dead()
				f.powerBack()
				if at := f.where(b); len(at) != 1 {
					t.Fatalf("%s, power cut at step %d: the book is at %q", move.name, i, at)
				}
				m = f.start(limits)
				got := m.consistent(b, k)
				if i == n && got != move.end {
					t.Fatalf("%s was answered, but after the power cut it is %s", move.name, got)
				}
				if got == stateTrashed {
					m.restored(k, b)
				}
			}
			t.Logf("%s: %d power cuts", move.name, n+1)
			m.stop()
		}
	})
}

func TestL20FolderNotWritable(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		m := p.start()
		for name, set := range map[string]func(dir, file string){
			"another owner": func(dir, _ string) { ck(t, os.Chown(dir, otherUID, otherUID)) },
			"read only":     func(dir, _ string) { ck(t, os.Chmod(dir, 0o555)) },
			"sticky": func(dir, file string) {
				ck(t, os.Chown(dir, otherUID, shelfGID))
				ck(t, os.Chmod(dir, 0o775|os.ModeSticky))
				ck(t, os.Chown(file, otherUID, otherUID))
				ck(t, os.Chmod(file, 0o644))
			},
		} {
			b, next := p.add(name+"/b.cbz"), p.add(name+" next/b.cbz")
			set(filepath.Join(p.lib, name), filepath.Join(p.lib, b.rel))
			before := p.tree()[b.rel]
			n := newNumber()
			m.is(m.trash(n, b), stateRestored, reasonUnwritable)
			p.onlyAt(b, b.rel)
			if after := p.tree()[b.rel]; after != before {
				t.Fatalf("%s: %q became %q", name, before, after)
			}
			if r := p.recordOf(n); r == nil || r.State != stateRestored || r.Ended == nil {
				t.Fatalf("%s: record %+v", name, r)
			}
			m.is(m.trash(n, b), stateRestored, "") // the number is used up
			m.restored(m.trashed(next), next)
		}
		// The same on the way back.
		b := p.add("back/b.cbz")
		n := m.trashed(b)
		ck(t, os.Chmod(filepath.Join(p.lib, "back"), 0o555))
		m.is(m.restore(n), stateTrashed, reasonUnwritable)
		m.onlyAt(b, inTrash(n))
		ck(t, os.Chmod(filepath.Join(p.lib, "back"), 0o755))
		m.restored(n, b)
	})
}

func TestL21MissingFolder(t *testing.T) {
	onEach(t, func(t *testing.T, fs string) {
		p := newPlace(t, fs, 320)
		m := p.start()
		type about struct{ mode, gid uint32 }
		of := func(rel string) about {
			var st unix.Stat_t
			ck(t, unix.Stat(filepath.Join(p.lib, rel), &st))
			return about{st.Mode & 0o7777, st.Gid}
		}
		for _, c := range []struct {
			name string
			gid  int
			mode uint32
			ok   bool
		}{
			{"plain", moverUID, 0o755, true},
			{"shared", shelfGID, 0o750, true},
			{"setgid", shelfGID, 0o2770, true},
			{"setgid of its own", moverUID, 0o2755, true},
			// The mover is not in this group, so it cannot pass it on, or not with setgid.
			{"foreign group", otherUID, 0o777, false},
			{"foreign setgid", otherUID, 0o2777, false},
		} {
			for _, folders := range []string{"one", "one/two"} {
				rel := c.name + "/" + folders + "/b.cbz"
				b := p.add(rel)
				top := filepath.Join(p.lib, c.name)
				ck(t, os.Chown(top, moverUID, c.gid))
				ck(t, unix.Chmod(top, c.mode))
				n := m.trashed(b)
				ck(t, os.RemoveAll(filepath.Join(top, "one")))
				before := p.tree()
				if !c.ok {
					m.is(m.restore(n), stateTrashed, reasonNoFolder)
					m.onlyAt(b, inTrash(n))
					after := p.tree()
					delete(before, filepath.Join(trashFolder, string(n)+recordSuffix))
					delete(after, filepath.Join(trashFolder, string(n)+recordSuffix))
					if !maps.Equal(before, after) {
						t.Fatalf("%s: something was left: %v", c.name, slices.Collect(maps.Keys(after)))
					}
					continue
				}
				m.restored(n, b)
				for dir := filepath.Dir(rel); dir != c.name; dir = filepath.Dir(dir) {
					if got, want := of(dir), of(c.name); got != want {
						t.Fatalf("%s: %+v, want %+v", dir, got, want)
					}
				}
				ck(t, os.RemoveAll(filepath.Join(top, "one")))
			}
		}
	})
}

func (p *place) fill() (empty func()) {
	p.Helper()
	path := filepath.Join(p.disk, "filler")
	f, err := os.Create(path)
	ck(p, err)
	ck(p, os.Chown(path, moverUID, moverUID))
	block := make([]byte, 1<<20)
	for size := len(block); size >= 512; {
		if _, err := f.Write(block[:size]); errors.Is(err, unix.ENOSPC) {
			size /= 2
		} else {
			ck(p, err)
		}
	}
	ck(p, errors.Join(f.Sync(), f.Close()))
	return func() { p.Helper(); ck(p, os.Remove(path)); sh(p, "sync", "-f", p.disk) }
}

func TestL22FullOrReadOnly(t *testing.T) {
	needLab(t)
	for _, fs := range fileSystems {
		t.Run(fs, func(t *testing.T) {
			t.Parallel()
			p := newPlace(t, fs, 320)
			b, c := p.add("series/b.cbz"), p.add("series/c.cbz")
			m := p.start()
			n := m.trashed(b)
			refused := func(m *running, why reason) {
				t.Helper()
				k := newNumber()
				r := m.trash(k, c)
				if fs == "btrfs" && why == reasonNoSpace && r.State == stateTrashed {
					// Small files go where a full disk still has room, so this may work.
					m.onlyAt(c, inTrash(k))
					m.restored(k, c)
					t.Log("btrfs had room for the record")
					return
				}
				m.is(r, stateNone, why)
				m.onlyAt(c, c.rel)
				if r := p.recordOf(k); r != nil {
					t.Fatalf("%+v", r)
				}
				m.is(m.restore(n), stateTrashed, why)
				m.onlyAt(b, inTrash(n))
			}
			empty := p.fill()
			refused(m, reasonNoSpace)
			empty()
			m.restored(n, b)
			n = m.trashed(b)

			// Read-only while running: the bind mount, as the mover sees it.
			sh(t, "mount", "-o", "remount,ro,bind", p.lib)
			before := p.tree()
			refused(m, reasonReadOnly)
			p.same("read-only", before)
			sh(t, "mount", "-o", "remount,rw,bind", p.lib)
			m.restored(n, b)
			n = m.trashed(b)
			m.stop()

			// Read-only at the start, and mended without another start.
			before = p.tree()
			sh(t, "mount", "-o", "remount,ro,bind", p.lib)
			m = p.launch(nil)
			if s := m.wait(false); s.Reason == "" {
				t.Fatalf("%+v", s)
			}
			if code, _, err := send(m.viewer(), "POST", "/v1/restore", []byte(`{"number":"`+string(n)+`"}`)); err != nil || code != http.StatusServiceUnavailable {
				t.Fatal(code, err)
			}
			p.same("read-only at the start", before)
			sh(t, "mount", "-o", "remount,rw,bind", p.lib)
			m.wait(true)
			m.restored(n, b)
			k := m.trashed(c)
			m.restored(k, c)
		})
	}
}

// The rules of the API that need no special disk.
func TestLabCommands(t *testing.T) {
	needLab(t)
	p := newPlace(t, "ext4", 64)
	a, b, c := p.add("a.cbz"), p.add("b.cbz"), p.add("c.cbz")
	m := p.start("MMV_MOVER_DAY_LIMIT=3", "MMV_MOVER_TOTAL_LIMIT=2")
	na := m.trashed(a)
	before := p.tree()
	m.is(m.trash(na, a), stateTrashed, "")        // sent twice
	m.is(m.trash(na, b), stateNone, reasonNumber) // for another book
	p.same("sent twice", before)
	m.restored(na, a)
	m.is(m.trash(na, a), stateRestored, "") // sent late: stays where it is
	m.is(m.restore(na), stateRestored, "")
	m.onlyAt(a, a.rel)
	nb := m.trashed(b)
	nc := m.trashed(c)
	m.is(m.trash(newNumber(), a), stateNone, reasonLimitTotal)
	m.restored(nc, c)
	m.is(m.trash(newNumber(), a), stateNone, reasonLimitDay) // also counts what came back
	m.is(m.restore(newNumber()), stateNone, reasonUnknown)
	m.is(m.lookup(newNumber()), stateNone, "")

	code, raw, err := send(m.viewer(), "GET", "/v1/items", nil)
	var list struct{ Items []item }
	if err != nil || code != 200 || json.Unmarshal(raw, &list) != nil || len(list.Items) != 1 || list.Items[0].Number != nb || string(list.Items[0].Path) != b.rel {
		t.Fatal(code, string(raw), err)
	}
	if s := m.wait(true); s.InTrash != 1 || s.LastDay != 3 || s.Check != 0 || s.Purge {
		t.Fatalf("%+v", s)
	}
	many := make([]number, 101)
	for i := range many {
		many[i] = newNumber()
	}
	tooMany, _ := json.Marshal(map[string]any{"numbers": many})
	before = p.tree()
	for _, q := range []struct{ method, path, body string }{
		{"POST", "/v1/trash", `{"number":"x"}`}, {"POST", "/v1/trash", `{}`}, {"POST", "/v1/restore", `{}`},
		{"POST", "/v1/restore", `{"number":"` + string(nb) + `","force":true}`},
		{"POST", "/v1/restore", `{"number":"` + string(nb) + `"}{}`},
		{"POST", "/v1/lookup", string(tooMany)}, {"GET", "/v1/items?after=x", ""},
		{"POST", "/v1/purge", `{"number":"` + string(nb) + `"}`}, {"DELETE", "/v1/items", ""}, {"DELETE", "/v1/trash", ""},
		{"POST", "/v1/restore", strings.Repeat(" ", bodyLimit+1)},
	} {
		if code, raw, err := send(m.viewer(), q.method, q.path, []byte(q.body)); err == nil && code < 400 {
			t.Errorf("%s %s: %d %s", q.method, q.path, code, raw)
		}
	}
	p.same("malformed requests", before)

	// By hand: put back, taken away, replaced.
	ck(t, os.Rename(filepath.Join(p.lib, inTrash(nb)), filepath.Join(p.lib, b.rel)))
	m.is(m.lookup(nb), stateRestored, "")
	m.stop()
	m = p.start()
	n := m.trashed(a)
	ck(t, os.Rename(filepath.Join(p.lib, inTrash(n)), filepath.Join(p.lib, "aside")))
	m.is(m.lookup(n), stateTrashed, checkMissing)
	m.is(m.restore(n), stateTrashed, checkMissing)
	ck(t, os.WriteFile(filepath.Join(p.lib, inTrash(n)), []byte("other"), 0o600))
	m.is(m.restore(n), stateTrashed, checkDifferent)
	if s := m.wait(true); s.Check != 1 || s.InTrash != 1 {
		t.Fatalf("%+v", s)
	}
	ck(t, os.Rename(filepath.Join(p.lib, "aside"), filepath.Join(p.lib, inTrash(n))))
	m.restored(n, a) // the cause is gone, and so is the question

	// Time in touch is kept over a restart.
	m.stop()
	raw, err = os.ReadFile(filepath.Join(p.lib, trashFolder, stateFile))
	var saved savedState
	if err != nil || strict(raw, &saved) != nil {
		t.Fatal(string(raw), err)
	}
	p.put(stateFile, encode(savedState{recordVersion, 500}))
	m = p.start()
	if s := m.wait(true); s.Elapsed != 500 {
		t.Fatalf("%+v", s)
	}
	n = m.trashed(a)
	m.stop()
	ck(t, os.Remove(filepath.Join(p.lib, trashFolder, stateFile)))
	m = p.start()
	if s := m.wait(true); s.Elapsed < 500 || s.Elapsed > 520 { // from the record
		t.Fatalf("%+v", s)
	}
	m.stop()

	// A wrong marker stops everything; a lost one as well.
	before = p.tree()
	m = p.launch(nil, "MMV_MOVER_MARKER="+strings.Repeat("1", 32))
	m.wait(false)
	for _, path := range []string{"trash", "restore", "lookup", "inspect"} {
		if code, _, err := send(m.viewer(), "POST", "/v1/"+path, []byte("{}")); err != nil || code != http.StatusServiceUnavailable {
			t.Fatal(path, code, err)
		}
	}
	m.stop()
	if code, out := p.command("return-all", "MMV_MOVER_MARKER="+strings.Repeat("1", 32)); code != 1 {
		t.Fatal(code, out)
	}
	p.same("a wrong marker", before)
	m = p.start()
	ck(t, os.Rename(filepath.Join(p.lib, trashFolder, markerFile), filepath.Join(p.lib, "marker aside")))
	m.wait(false)
	ck(t, os.Rename(filepath.Join(p.lib, "marker aside"), filepath.Join(p.lib, trashFolder, markerFile)))
	m.wait(true)
	m.restored(n, a)
}

// A move that is in finished.jsonl and still has its record, as after a crash, is
// one move for the limits.
func TestLabCountedOnce(t *testing.T) {
	needLab(t)
	p := newPlace(t, "ext4", 64)
	a, b := p.add("a.cbz"), p.add("b.cbz")
	now := time.Now().Unix()
	r := record{Path: []byte(a.rel), identity: a.identity,
		summary: summary{recordVersion, newNumber(), a.id, stateRestored, stamp{now, 0}, &stamp{now, 0}}}
	p.put(string(r.Number)+recordSuffix, encode(r))
	p.put(finishedFile, encode(r.summary))
	m := p.start("MMV_MOVER_DAY_LIMIT=2")
	if s := m.wait(true); s.LastDay != 1 || s.InTrash != 0 || s.Check != 0 {
		t.Fatalf("%+v", s)
	}
	if p.recordOf(r.Number) != nil {
		t.Fatal("the record is still there")
	}
	m.trashed(b)
	m.is(m.trash(newNumber(), a), stateNone, reasonLimitDay)
}

// return-all works although finished.jsonl is broken, and a mover does not start
// to take commands then. Books that cannot come back are counted.
func TestLabReturnAll(t *testing.T) {
	needLab(t)
	p := newPlace(t, "ext4", 64)
	a, b, c := p.add("s/a.cbz"), p.add("s/b.cbz"), p.add("s/c.cbz")
	m := p.start()
	na, nb, nc := m.trashed(a), m.trashed(b), m.trashed(c)
	if code, out := p.command("return-all"); code != 75 {
		t.Fatal(code, out)
	}
	m.stop()
	other := p.add(b.rel)
	p.put(finishedFile, []byte(`{"v":1,"num`))
	p.put(string(nc)+recordSuffix, []byte("{"))
	before := p.tree()
	m = p.launch(nil)
	m.wait(false)
	m.stop()
	p.same("finished.jsonl is broken", before)
	code, out := p.command("return-all")
	if code != 1 || !strings.Contains(out, "戻した本: 1 冊、残った本: 2 冊") || strings.Contains(out, "a.cbz") || strings.Contains(out, "b.cbz") {
		t.Fatal(code, out)
	}
	p.onlyAt(a, a.rel)
	p.onlyAt(b, inTrash(nb))
	p.onlyAt(other, b.rel)
	p.onlyAt(c, inTrash(nc))
	_ = na
}

// Whatever the mover does to a disk, the system sees it. This lets strace write
// down every call that can remove or replace a file, and looks for one that is not
// about the mover's own files.
func TestLabNoCallRemovesABook(t *testing.T) {
	needLab(t)
	p := newPlace(t, "ext4", 64)
	b := p.add("s/b.cbz")
	p.add("s/c.cbz")
	p.put(stateFile, encode(savedState{recordVersion, 1000000}))
	p.old(b)
	log := filepath.Join(p.dir, "calls")
	run := func(args ...string) *exec.Cmd {
		strace := exec.Command("strace", append([]string{"-f", "-qq", "-A", "-u", "mmvmover", "-e",
			"trace=unlink,unlinkat,rmdir,rename,renameat,renameat2,truncate,ftruncate,fallocate,copy_file_range,sendfile,link,linkat,open,openat,openat2,creat",
			"-o", log, os.Args[0]}, args...)...)
		strace.Env = p.env()
		strace.Dir = "/"
		return strace
	}
	_ = exec.Command("useradd", "--uid", fmt.Sprint(moverUID), "--user-group", "--no-create-home", "mmvmover").Run()
	sh(t, "usermod", "-a", "-G", fmt.Sprint(groupFor(t, socketGID)), "mmvmover")
	s := run()
	m := &running{place: p, c: s, log: &lockedBuffer{}, over: make(chan struct{})}
	s.Stdout, s.Stderr = m.log, m.log
	s.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	ck(t, s.Start())
	go func() { _ = s.Wait(); close(m.over) }()
	t.Cleanup(func() { _ = syscall.Kill(-s.Process.Pid, syscall.SIGKILL); <-m.over })
	m.wait(true)
	n := m.trashed(b)
	ck(t, os.Remove(filepath.Join(p.lib, "s/c.cbz")))
	ck(t, os.Remove(filepath.Join(p.lib, "s")))
	m.restored(n, b)
	c := p.add("s/c.cbz")
	k := m.trashed(c)
	other := p.add("s/c.cbz")
	m.is(m.restore(k), stateTrashed, reasonOccupied)
	ck(t, os.Remove(filepath.Join(p.lib, other.rel)))
	sh(t, "pkill", "-TERM", "-P", fmt.Sprint(s.Process.Pid)) // strace itself would only let go
	m.dead()
	if out, err := run("return-all").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	p.onlyAt(c, c.rel)

	raw, err := os.ReadFile(log)
	ck(t, err)
	hex32 := `[0-9a-f]{32}`
	fine := regexp.MustCompile(`unlinkat\(\d+, "(` + hex32 + `\.json(\.tmp)?|state\.json\.tmp|finished\.jsonl\.tmp|probe|\.mmv-probe)", 0\)` +
		`|unlinkat\(\d+, "\.mmv-new-` + hex32 + `", AT_REMOVEDIR\)` +
		`|unlink(at)?\((AT_FDCWD, )?"[^"]*/mover\.sock"(, 0)?\)` +
		`|renameat\(\d+, "(` + hex32 + `\.json|state\.json|finished\.jsonl)\.tmp", \d+, "(` + hex32 + `\.json|state\.json|finished\.jsonl)"\)` +
		`|renameat2\(\d+, "[^"]*", \d+, "[^"]*", RENAME_NOREPLACE\)`)
	opening := regexp.MustCompile(`O_WRONLY|O_RDWR|O_TRUNC|O_CREAT|creat\(`)
	ownFile := regexp.MustCompile(`openat\(\d+, "(` + hex32 + `\.json\.tmp|state\.json\.tmp|finished\.jsonl\.tmp|probe)"`)
	seen := map[string]int{}
	for _, line := range wholeCalls(string(raw)) {
		if !strings.Contains(line, "(") {
			continue
		}
		call := regexp.MustCompile(`[a-z0-9_]+\(`).FindString(line)
		seen[call]++
		if strings.HasPrefix(call, "open") || call == "creat(" {
			if opening.MatchString(line) && !ownFile.MatchString(line) && !strings.Contains(line, "/dev/null") && !strings.Contains(line, "/sys/") && !strings.Contains(line, "/proc/") {
				t.Errorf("opened for writing: %s", line)
			}
			continue
		}
		if !fine.MatchString(line) {
			t.Errorf("not about the mover's own files: %s", line)
		}
	}
	t.Log(seen)
	if seen["unlinkat("] < 5 || seen["renameat2("] < 5 || seen["renameat("] < 5 {
		t.Fatalf("strace saw too little: %v", seen)
	}
}

// wholeCalls joins what strace cuts in two when another thread comes between.
func wholeCalls(log string) (calls []string) {
	open := map[string]string{}
	for line := range strings.Lines(log) {
		line = strings.TrimSpace(line)
		pid, _, _ := strings.Cut(line, " ")
		if begin, ok := strings.CutSuffix(line, " <unfinished ...>"); ok {
			open[pid] = begin
			continue
		}
		if _, end, ok := strings.Cut(line, " resumed>"); ok {
			line = open[pid] + end
			delete(open, pid)
		}
		calls = append(calls, line)
	}
	for _, begin := range open { // the process ended first
		calls = append(calls, begin+")")
	}
	return calls
}

func TestWholeCalls(t *testing.T) {
	got := wholeCalls("7  rename(\"a\", \"b\" <unfinished ...>\n8 close(1) = 0\n7  <... rename resumed>) = 0\n9 unlink(\"c\" <unfinished ...>\n")
	want := []string{"8 close(1) = 0", `7  rename("a", "b") = 0`, `9 unlink("c")`}
	if !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

func groupFor(t *testing.T, gid int) string {
	t.Helper()
	_ = exec.Command("groupadd", "--gid", fmt.Sprint(gid), "mmvsocket").Run()
	return "mmvsocket"
}

// Who may do what, without containers. TestL3 and TestL4 do it with them.
func TestLabPeers(t *testing.T) {
	needLab(t)
	p := newPlace(t, "ext4", 64)
	b := p.add("b.cbz")
	m := p.start()
	before := p.tree()
	body, _ := json.Marshal(request(newNumber(), b))
	if _, _, err := send(p.as(viewerUID, viewerUID), "GET", "/v1/status", nil); !errors.Is(err, unix.EACCES) {
		t.Fatal("outside the group:", err)
	}
	for _, uid := range []int{0, otherUID} {
		if code, raw, err := send(p.as(uid, uid, socketGID), "GET", "/v1/status", nil); err == nil || errors.Is(err, unix.EACCES) {
			t.Fatal(uid, code, string(raw), err)
		}
	}
	for _, path := range []string{"trash", "restore", "lookup", "inspect"} {
		if code, raw, err := send(p.as(moverUID, moverUID), "POST", "/v1/"+path, body); err != nil || code != http.StatusForbidden {
			t.Fatal(path, code, string(raw), err)
		}
	}
	if code, _, err := send(p.as(moverUID, moverUID), "GET", "/v1/items", nil); err != nil || code != http.StatusForbidden {
		t.Fatal(code, err)
	}
	p.same("others", before)
	m.is(m.trash(newNumber(), b), stateTrashed, "")
}
