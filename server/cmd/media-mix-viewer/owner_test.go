package main

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
)

const (
	foreignTag = "another database uses this place"
	newTag     = "made one for this database"
)

// copyDatabase is the way to copy one that may be in use.
func copyDatabase(t *testing.T, from, to string) {
	t.Helper()
	db := openRaw(t, from)
	defer db.Close()
	if _, err := db.Exec("VACUUM INTO ?", to); err != nil {
		t.Fatal(err)
	}
}

func deleteOnePage(s *running, id string) {
	s.t.Helper()
	version := call[struct{ PageEdit struct{ Version string } }](s, "GET", "/books/"+id, nil).PageEdit.Version
	call[any](s, "POST", "/admin/books/"+id+"/pages", object{"action": "delete", "version": version, "first": 0, "last": 0})
}

// A server on a copy starts, reads and scans, and says what is wrong, whether the
// original is running or not.
func TestStartOnACopy(t *testing.T) {
	base, env := editPlace(t)
	id := library.ID("book", "page-edit", "dummy.cbz")
	copied := filepath.Join(base, "copy.db")
	original := startServer(t, os.Args[0], env...)
	defer func() { _ = original.c.Process.Kill() }()
	if log := original.log.String(); !strings.Contains(log, newTag) || strings.Contains(log, foreignTag) {
		t.Fatal(log)
	}
	copyDatabase(t, filepath.Join(base, "s.db"), copied)
	deleteOnePage(original, id) // after the copy was made, as in real life
	files := func() map[string]string {
		all := contents(t, filepath.Join(base, "edit"))
		for name, raw := range contents(t, filepath.Join(base, "trash")) {
			all["trash/"+name] = raw
		}
		return all
	}
	before := files()
	for _, scan := range []string{"true", "false"} {
		// A new file each time: the scan of one start changes its records.
		db := copied + scan
		copyDatabase(t, copied, db)
		s := launch(t, os.Args[0], append(env, "MMV_DB_PATH="+db, "MMV_SCAN_ON_STARTUP="+scan)...)
		s.wait("msg=listening")
		if !strings.Contains(s.log.String(), foreignTag) {
			t.Error("not said before listening:", s.log.String())
		}
		if scan == "true" {
			s.wait(`msg="scan finished"`)
		}
		r := call[library.OwnerReport](s, "GET", "/admin/library-owner", nil)
		if r.State != "stopped" || r.Mismatched == nil || *r.Mismatched != 1 || r.UnknownTrash == nil || *r.UnknownTrash != 1 {
			t.Errorf("scan %s: %+v", scan, r)
		}
		s.stop()
		if got := files(); !maps.Equal(got, before) {
			t.Fatal("the copy changed files:", names(got))
		}
	}
	// The first scan made the copy's records fit the files, so the next start finds
	// no difference. It must stop all the same: zero does not mean safe.
	s := launch(t, os.Args[0], append(env, "MMV_DB_PATH="+copied+"true", "MMV_SCAN_ON_STARTUP=false")...)
	s.wait("msg=listening")
	r := call[library.OwnerReport](s, "GET", "/admin/library-owner", nil)
	if r.State != "stopped" || r.Mismatched == nil || *r.Mismatched != 0 {
		t.Errorf("second start: %+v", r)
	}
	s.stop()
	if got := files(); !maps.Equal(got, before) {
		t.Fatal("the copy changed files:", names(got))
	}
	if r := call[library.OwnerReport](original, "GET", "/admin/library-owner", nil); r.State != "ok" {
		t.Fatalf("%+v", r)
	}
	original.stop()
}

// The ways an update and a way back take the database's file, with the version
// people come from. It knows nothing of tags.
func TestVersionsKeepOwner(t *testing.T) {
	if os.Getenv("MMV_TEST_VERSIONS") == "" {
		t.Skip("builds an earlier version: set MMV_TEST_VERSIONS=1")
	}
	earlier, current := buildPrevious(t, previousCommit(t)), os.Args[0]
	base, env := editPlace(t)
	at := func(name string) place { return place{t: t, dir: filepath.Join(base, name), env: env} }
	if err := os.Mkdir(at("state").dir, 0o700); err != nil {
		t.Fatal(err)
	}
	copyDatabase(t, filepath.Join(base, "s.db"), at("state").path())
	usual := at("state")
	id := library.ID("book", "page-edit", "dummy.cbz")
	quietly := func(p place, step string) {
		t.Helper()
		s := p.start(current)
		r := call[library.OwnerReport](s, "GET", "/admin/library-owner", nil)
		s.stop()
		if r.State != "ok" || strings.Contains(s.log.String(), "level=WARN") {
			t.Fatalf("%s: %+v\n%s", step, r, s.log.String())
		}
	}
	usual.start(earlier).stop()
	saved := usual.copyTo(filepath.Join(base, "saved"))
	quietly(usual, "first start after the update")
	quietly(usual, "next start")
	s := usual.start(current)
	s.end(true)
	quietly(usual, "start after a crash")

	restored := saved.copyTo(filepath.Join(base, "restored"))
	restored.start(earlier).stop()
	quietly(usual, "updated again with the database set aside") // 8b

	s = restored.start(earlier)
	deleteOnePage(s, id) // an earlier version does not look at the tag
	s.stop()
	s = restored.start(current) // 8a
	r := call[library.OwnerReport](s, "GET", "/admin/library-owner", nil)
	if r.State != "stopped" || r.Mismatched == nil || *r.Mismatched != 0 || r.UnknownTrash == nil || *r.UnknownTrash != 0 {
		t.Fatalf("%+v", r)
	}
	call[any](s, "POST", "/admin/library-owner", object{"token": r.Token})
	deleteOnePage(s, id)
	s.stop()
	quietly(restored, "start after taking over")

	s = usual.start(current)
	defer s.stop()
	if r := call[library.OwnerReport](s, "GET", "/admin/library-owner", nil); r.State != "stopped" || *r.Mismatched != 1 {
		t.Fatalf("%+v", r)
	}
}

// A drill with empty folders instead of the books puts nothing into them.
func TestDrillWithEmptyFolders(t *testing.T) {
	base, env := editPlace(t)
	startServer(t, os.Args[0], env...).stop()
	copied, empty := filepath.Join(base, "copy.db"), filepath.Join(base, "empty")
	copyDatabase(t, filepath.Join(base, "s.db"), copied)
	if err := os.Mkdir(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	mounts := `MMV_MOUNTS=[{"id":"page-edit","name":"Dummy","pageEdit":true,"path":"` + filepath.ToSlash(empty) + `"}]`
	s := launch(t, os.Args[0], append(env, "MMV_DB_PATH="+copied, "MMV_SCAN_ON_STARTUP=false", mounts)...)
	s.wait("msg=listening")
	r := call[library.OwnerReport](s, "GET", "/admin/library-owner", nil)
	s.stop()
	if len(r.Places) != 1 || r.Places[0].State != library.PlaceChanged || len(contents(t, empty)) != 0 {
		t.Fatalf("%+v", r)
	}
}

func previousCommit(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "previous-version.json"))
	if err != nil {
		t.Fatal(err)
	}
	var previous previousVersion
	if err := json.Unmarshal(raw, &previous); err != nil || previous.Commit == "" {
		t.Fatal(previous, err)
	}
	return previous.Commit
}
