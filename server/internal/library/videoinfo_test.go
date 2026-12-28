package library

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
)

// desk decides about made-up works. Its disk may be ahead of the last scan.
type desk struct {
	t    *testing.T
	db   *sql.DB
	disk map[string][2]string // the videos and the information of a work
}

func newDesk(t *testing.T, works ...string) *desk {
	t.Helper()
	d := &desk{t, empty.New(t, filepath.Join(t.TempDir(), "s.db")), map[string][2]string{}}
	d.must(d.scope("all"))
	for _, w := range works {
		d.disk[w] = [2]string{"A", "1"}
		d.must(d.scan(w))
		d.must(d.read(w))
	}
	return d
}

func (d *desk) must(err error) {
	d.t.Helper()
	if err != nil {
		d.t.Fatal(err)
	}
}

func (d *desk) refused(what string, err error) {
	d.t.Helper()
	if !errors.Is(err, ErrVideoInfoChanged) {
		d.t.Fatalf("%s: %v", what, err)
	}
}

// do runs the steps in one transaction, as a request does.
func (d *desk) do(steps ...func(tx *sql.Tx) error) error {
	d.t.Helper()
	tx, err := d.db.BeginTx(d.t.Context(), nil)
	d.must(err)
	defer func() { _ = tx.Rollback() }()
	for _, step := range steps {
		if err := step(tx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *desk) scope(v string) error {
	return d.do(func(tx *sql.Tx) error { return setStateValue(d.t.Context(), tx, videoScopeKey, v) })
}

func (d *desk) scan(w string) error {
	return d.do(func(tx *sql.Tx) error { return saveVideoMark(d.t.Context(), tx, w, d.disk[w][0]) })
}

func (d *desk) read(w string) error {
	return d.do(func(tx *sql.Tx) error { return putInfo(d.t.Context(), tx, w, d.disk[w][0], d.disk[w][1]) })
}

func (d *desk) id(w, mark, payload string) string { return infoDigest(w, infoDigest(mark, payload)) }

func (d *desk) now(w string) videoNow {
	return videoNow{d.disk[w][0], infoDigest(d.disk[w][0], d.disk[w][1])}
}

func (d *desk) accept(w, id string, opened bool) func(*sql.Tx) error {
	return func(tx *sql.Tx) error { return acceptInfo(d.t.Context(), tx, id, d.now(w), opened) }
}

func (d *desk) drop(id, state string) func(*sql.Tx) error {
	return func(tx *sql.Tx) error { return dropInfo(d.t.Context(), tx, id, state) }
}

func (d *desk) undo(w, id string) func(*sql.Tx) error {
	return func(tx *sql.Tx) error { return undoInfo(d.t.Context(), tx, id, d.now(w)) }
}

func (d *desk) wrong(id string) func(*sql.Tx) error {
	return func(tx *sql.Tx) error { return wrongInfo(d.t.Context(), tx, id) }
}

func (d *desk) resume(seen int64) func(*sql.Tx) error {
	return func(tx *sql.Tx) error { return resumeVideoInfo(d.t.Context(), tx, seen) }
}

func (d *desk) stop() (s videoStop) {
	d.t.Helper()
	d.must(d.do(func(tx *sql.Tx) (err error) { s, err = readVideoStop(d.t.Context(), tx); return err }))
	return s
}

// change puts something else in the folder, and scans and reads it.
func (d *desk) change(w, mark, payload string) {
	d.t.Helper()
	d.disk[w] = [2]string{mark, payload}
	d.must(d.scan(w))
	d.must(d.read(w))
}

func (d *desk) query(q string, args ...any) map[string]string {
	d.t.Helper()
	rows, err := d.db.Query(q, args...)
	d.must(err)
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		d.must(rows.Scan(&k, &v))
		out[k] = v
	}
	d.must(rows.Err())
	return out
}

func (d *desk) states(w string) map[string]string {
	return d.query("SELECT id,state FROM video_info WHERE work_id=?", w)
}

// shown is what viewers get.
func (d *desk) shown(w string) string {
	return d.query("SELECT v.work_id,v.id FROM video_info v JOIN video_works w USING(work_id) WHERE v.work_id=? AND v.state='accepted' AND v.mark=w.mark", w)[w]
}

func (d *desk) all() map[string]string {
	out := d.query("SELECT id,json_array(work_id,digest,mark,payload,state,before,known_before,replaced_id,decided,decided_at) FROM video_info")
	maps.Copy(out, d.query("SELECT work_id,json_array(mark,known,current,trial) FROM video_works"))
	maps.Copy(out, d.query("SELECT key,value FROM meta_state"))
	return out
}

func (d *desk) shows(what, w, id string) {
	d.t.Helper()
	if got := d.shown(w); got != id {
		d.t.Fatalf("%s: shows %q, want %q", what, got, id)
	}
}

func TestVideoInfoDecisions(t *testing.T) {
	t.Parallel()
	t.Run("a rejected update leaves what is accepted", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t, "w")
		first, second := d.id("w", "A", "1"), d.id("w", "A", "2")
		d.shows("read only", "w", "")
		d.must(d.do(d.accept("w", first, false)))
		d.change("w", "A", "2")
		d.must(d.do(d.drop(second, infoPending)))
		d.shows("rejected", "w", first)
		d.must(d.read("w"))
		if got := d.states("w")[second]; got != infoRejected {
			t.Fatal("rejected information came back:", got)
		}
		d.must(d.do(d.undo("w", second)))
		d.must(d.do(d.accept("w", second, false)))
		d.shows("update", "w", second)
		d.refused("an old screen rejects it", d.do(d.drop(second, infoPending)))
		d.refused("undoing the earlier decision", d.do(d.undo("w", first)))
		d.must(d.do(d.undo("w", second)))
		d.shows("undone", "w", first)
	})
	t.Run("only what was read last", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t, "w")
		d.must(d.do(d.accept("w", d.id("w", "A", "1"), false)))
		d.change("w", "A", "2")
		d.must(d.do(d.accept("w", d.id("w", "A", "2"), false)))
		d.change("w", "A", "1")
		d.change("w", "A", "3")
		d.refused("information of earlier", d.do(d.accept("w", d.id("w", "A", "1"), true)))
		d.must(d.do(d.accept("w", d.id("w", "A", "3"), false)))
		d.disk["w"] = [2]string{"A", "4"}
		d.must(d.do(d.drop(d.id("w", "A", "3"), infoAccepted)))
		d.refused("taking back after the file changed", d.do(d.undo("w", d.id("w", "A", "3"))))
	})
	t.Run("another video with the old information", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t, "w")
		old, same := d.id("w", "A", "1"), d.id("w", "B", "1")
		d.must(d.do(d.accept("w", old, false)))
		d.disk["w"] = [2]string{"B", "1"}
		d.refused("reading before the scan", d.read("w"))
		d.shows("before the scan", "w", old)
		d.change("w", "B", "1")
		d.shows("after the scan", "w", "")
		d.refused("from the list", d.do(d.accept("w", same, false)))
		d.change("w", "A", "1")
		d.shows("the same video is back before anyone looked", "w", old)
		d.change("w", "B", "1")
		d.must(d.do(d.accept("w", same, true)))
		d.shows("opened", "w", same)
		d.must(d.do(d.undo("w", same)))
		d.shows("undone", "w", "")
		d.refused("from the list again", d.do(d.accept("w", same, false)))
		// Neither a rejection nor newer information settles it.
		d.must(d.do(d.drop(same, infoPending)))
		d.change("w", "B", "2")
		d.refused("newer information", d.do(d.accept("w", d.id("w", "B", "2"), false)))
		d.must(d.do(d.accept("w", d.id("w", "B", "2"), true)))
		d.change("w", "A", "1")
		d.shows("the first video is back after someone looked", "w", "")
	})
	t.Run("undo waits for the scan", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t, "w")
		first, second := d.id("w", "A", "1"), d.id("w", "B", "2")
		d.must(d.do(d.accept("w", first, false)))
		d.change("w", "B", "2")
		d.must(d.do(d.accept("w", second, true)))
		d.disk["w"] = [2]string{"A", "1"}
		d.refused("before the scan", d.do(d.undo("w", second)))
		d.must(d.scan("w"))
		d.must(d.do(d.undo("w", second)))
		d.shows("after the scan", "w", first)
	})
	t.Run("the trial", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t, "w")
		id := d.id("w", "A", "1")
		_, err := d.db.Exec("DELETE FROM meta_state WHERE key=?", videoScopeKey)
		d.must(err)
		d.refused("not chosen, and nobody ended the trial", d.do(d.accept("w", id, true)))
		_, err = d.db.Exec("UPDATE video_works SET trial=mark")
		d.must(err)
		d.must(d.do(d.accept("w", id, false)))
		d.must(d.do(d.drop(id, infoAccepted)))
		d.must(d.do(d.undo("w", id)))
		d.change("w", "B", "1")
		d.refused("chosen with another video", d.do(d.accept("w", d.id("w", "B", "1"), true)))
	})
	t.Run("nothing to read", func(t *testing.T) {
		t.Parallel()
		d := newDesk(t, "w", "v")
		d.must(d.do(d.accept("v", d.id("v", "A", "1"), false)))
		d.change("w", "A", "")
		d.change("v", "A", "")
		if len(d.states("w")) != 0 {
			t.Fatal(d.states("w"))
		}
		d.shows("accepted stays", "v", d.id("v", "A", "1"))
		d.refused("a work without a scan", d.read("x"))
	})
}

func TestVideoInfoStop(t *testing.T) {
	t.Parallel()
	d := newDesk(t, "a", "b", "c")
	a, b := d.id("a", "A", "1"), d.id("b", "A", "1")
	if got := d.stop(); got != (videoStop{}) {
		t.Fatal(got)
	}
	d.must(d.do(d.accept("a", a, false), d.accept("b", b, false)))

	// Taking off and stopping happen together or not at all.
	before := d.all()
	d.refused("a failure behind it", d.do(d.wrong(a), func(*sql.Tx) error { return ErrVideoInfoChanged }))
	d.refused("not accepted", d.do(d.wrong(d.id("c", "A", "1"))))
	if !maps.Equal(d.all(), before) {
		t.Fatal(d.all(), before)
	}
	d.must(d.do(d.wrong(a)))
	if got := d.stop(); got != (videoStop{1, true, a}) || d.shown("a") != "" {
		t.Fatal(got, d.shown("a"))
	}
	// A second one counts: who has seen the first only cannot go on.
	d.must(d.do(d.wrong(b)))
	d.refused("not seen the second", d.do(d.resume(1)))
	d.must(d.do(d.undo("b", b)))
	if got := d.stop(); got != (videoStop{2, true, b}) {
		t.Fatal("undoing resumed it:", got)
	}
	d.must(d.do(d.resume(2)))
	if got := d.stop(); got != (videoStop{Number: 3}) {
		t.Fatal(got)
	}
	d.refused("twice", d.do(d.resume(3)))
	d.must(d.do(d.drop(b, infoAccepted)))
	if got := d.stop(); got != (videoStop{Number: 3}) {
		t.Fatal("an ordinary removal stopped it:", got)
	}
}

// Whatever people do in whatever order, a refusal changes nothing, one work never
// touches another, only a scan or a decision changes what viewers see, and the
// last decision can be taken back.
func TestVideoInfoAnyOrder(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // the same every time
	pick := func(from ...string) string { return from[random.IntN(len(from))] }
	done, refused := 0, 0
	d := newDesk(t)
	for round := range 150 {
		works := []string{fmt.Sprint("w", round), fmt.Sprint("v", round)}
		for _, w := range works {
			d.disk[w] = [2]string{"A", "1"}
			d.must(d.scan(w))
		}
		for range 16 {
			w := pick(works...)
			other := works[0]
			if other == w {
				other = works[1]
			}
			states, others, shown, all := d.states(w), d.states(other), d.shown(w), d.all()
			id := "none"
			if ids := slices.Sorted(maps.Keys(states)); len(ids) > 0 {
				id = pick(ids...)
			}
			op := pick("put", "scan", "scan", "read", "read", "accept", "accept", "accept", "drop", "drop", "undo", "undo", "lock", "wrong")
			var err error
			opened := random.IntN(2) == 0
			switch op {
			case "put":
				d.disk[w] = [2]string{pick("A", "B", "A"), pick("1", "2", "3", "")}
			case "lock":
				d.must(d.scope(pick("all", "all", "trial")))
				if random.IntN(3) == 0 {
					_, err = d.db.Exec("UPDATE video_works SET trial=mark WHERE work_id=?", w)
					d.must(err)
				}
			case "scan":
				d.must(d.scan(w))
			case "read":
				err = d.read(w)
			case "accept":
				err = d.do(d.accept(w, id, opened))
			case "drop":
				err = d.do(d.drop(id, states[id]))
			case "wrong":
				number := d.stop().Number
				if err = d.do(d.wrong(id)); err == nil && d.stop() != (videoStop{number + 1, true, id}) {
					t.Fatal(d.stop())
				}
			case "undo":
				err = d.do(d.undo(w, id))
			}
			after := d.states(w)
			if err != nil {
				d.refused(op, err)
				refused++
				if !maps.Equal(d.all(), all) {
					t.Fatal(op, "was refused and changed", all, d.all())
				}
				continue
			}
			done++
			accepted := 0
			for _, s := range after {
				if s == infoAccepted {
					accepted++
				}
			}
			if accepted > 1 || !maps.Equal(d.states(other), others) {
				t.Fatal(op, after, others, d.states(other))
			}
			switch op {
			case "put", "lock", "read":
				if d.shown(w) != shown {
					t.Fatal(op, "changed what is shown")
				}
				for id, s := range states {
					if (s == infoAccepted || s == infoRejected) && after[id] != s {
						t.Fatal(op, "changed a decision", states, after)
					}
				}
			case "accept":
				if d.shown(w) != id || id != d.id(w, d.disk[w][0], d.disk[w][1]) {
					t.Fatal("accepted something else")
				}
			case "drop", "wrong":
				states[id] = infoRejected
				if !maps.Equal(after, states) {
					t.Fatal(op, states, after)
				}
			}
		}
	}
	if done < 500 || refused < 500 {
		t.Fatal(done, refused)
	}
}

func TestVideoMark(t *testing.T) {
	t.Parallel()
	one, two := videoFile{"a.mp4", 1, 2}, videoFile{"b.mp4", 3, 4}
	mark := videoMark([]videoFile{one, two})
	if videoMark([]videoFile{two, one}) != mark {
		t.Fatal("the order of the folder counts")
	}
	for _, other := range [][]videoFile{{one}, {one, two, {"c.mp4", 5, 6}}, {one, {"c.mp4", 3, 4}}, {one, {"b.mp4", 4, 4}}, {one, {"b.mp4", 3, 5}}, {{"a.mp4", 1, 21}, {"b.mp4", 3, 4}}} {
		if videoMark(other) == mark {
			t.Fatal(other)
		}
	}
}

// A scan ties what is shown to the videos in the folder.
func TestScanVideoMarks(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	s := &Store{DB: empty.New(t, filepath.Join(t.TempDir(), "s.db")), Root: t.TempDir(), Extra: []config.Mount{{ID: "mix", Name: "Mix", Path: root, Kind: "video"}}}
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ok(s.ConfigureMounts())
	ok(s.Register(t.Context(), "mix", true))
	at := time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)
	write := func(name, text string, at time.Time) {
		t.Helper()
		ok(os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o700))
		ok(os.WriteFile(filepath.Join(root, name), []byte(text), 0o600))
		ok(os.Chtimes(filepath.Join(root, name), at, at))
	}
	work := func(folder string) string { return playbackID("mix", folder) }
	marks := func() map[string]string {
		t.Helper()
		_, err := s.ScanRoots(t.Context(), "mix", slog.Default(), nil, false)
		ok(err)
		return (&desk{t: t, db: s.DB}).query("SELECT work_id,mark FROM video_works")
	}
	write("ABC-123/ABC-123.mp4", "one", at)
	write("ABC-124/ABC-124.wmv", "two", at)
	write("音/1.mp3", "sound", at)
	first := marks()
	if len(first) != 2 || first[work("ABC-123")] == "" || first[work("ABC-124")] == "" {
		t.Fatal(first)
	}
	_, err := s.DB.Exec("UPDATE video_works SET known='k',current='c',trial='t'")
	ok(err)
	same := func(what string, want bool) {
		t.Helper()
		if got := marks()[work("ABC-123")] == first[work("ABC-123")]; got != want {
			t.Fatal(what, got)
		}
	}
	same("nothing changed", true)
	write("ABC-123/movie.nfo", "<movie/>", at)
	write("ABC-123/ABC-123.mp3", "sound", at)
	same("other files", true)
	// Limits we accept: a copy to another disk must keep the works.
	ok(os.Remove(filepath.Join(root, "ABC-123/ABC-123.mp4")))
	write("ABC-123/ABC-123.mp4", "eno", at.Add(300*time.Millisecond))
	same("another file with the same name, size and second is not noticed", true)
	write("ABC-123/ABC-123.mp4", "one", at.Add(time.Second))
	same("a second later", false)
	write("ABC-123/ABC-123.mp4", "one more", at)
	same("another size", false)
	write("ABC-123/ABC-123.mp4", "one", at)
	same("as before", true)
	write("ABC-123/ABC-123-2.mp4", "x", at)
	same("one more video", false)
	ok(os.Remove(filepath.Join(root, "ABC-123/ABC-123-2.mp4")))
	ok(os.Remove(filepath.Join(root, "ABC-123/ABC-123.mp4")))
	if got, ok := marks()[work("ABC-123")]; got != "" || !ok {
		t.Fatal("a mark without a video:", got, ok)
	}
	write("ABC-123/ABC-123.mp4", "one", at)
	same("the video is back", true)
	ok(os.RemoveAll(filepath.Join(root, "ABC-123")))
	if got := marks(); len(got) != 2 {
		t.Fatal("the row of a folder that is away is gone:", got)
	}
	if got := (&desk{t: t, db: s.DB}).query("SELECT work_id,known||current||trial FROM video_works"); got[work("ABC-123")] != "kct" || got[work("ABC-124")] != "kct" {
		t.Fatal("a scan changed what people decided:", got)
	}
	if got := (&desk{t: t, db: s.DB}).query("SELECT id,state FROM video_info"); len(got) != 0 {
		t.Fatal("a scan read information:", got)
	}
}
