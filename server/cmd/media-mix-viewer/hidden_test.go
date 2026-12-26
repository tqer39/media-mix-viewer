package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/library"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// hiddenPlace has the series 庭 of two volumes, each with its own author. All
// names are invented.
func hiddenPlace(t *testing.T) (p place, series, hidden string) {
	t.Helper()
	base := t.TempDir()
	for i := 1; i <= 2; i++ {
		testcbz.WriteEntries(t, filepath.Join(base, "lib", "庭", fmt.Sprintf("%d.cbz", i)), []testcbz.Entry{
			{Name: "1.png", Data: testcbz.Image(t, "1.png", 30, 40)},
			{Name: "ComicInfo.xml", Data: fmt.Appendf(nil, "<ComicInfo><Title>題%d</Title><Writer>作者%d</Writer></ComicInfo>", i, i)},
		})
	}
	if err := os.Mkdir(filepath.Join(base, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	return place{t: t, dir: filepath.Join(base, "state"), env: []string{"MMV_LIBRARY_DIR=" + filepath.Join(base, "lib"), "MMV_CACHE_DIR=" + filepath.Join(base, "cache"),
		"MMV_API_TOKEN=" + bootView, "MMV_ADMIN_TOKEN=" + bootAdmin, "MMV_SCAN_ON_STARTUP=true", "MMV_MOUNTS=", "MMV_FOLDER_LAYOUT="}}, library.ID("series", "library", "庭"), library.ID("book", "library", "庭/1.cbz")
}

// catalogue is what a viewer gets of the series, by name and by search.
func catalogue(s *running, series string) string {
	s.t.Helper()
	token := s.token
	defer func() { s.token = token }()
	s.token = bootView
	return string(call[json.RawMessage](s, "GET", "/series/"+series, nil)) + string(call[json.RawMessage](s, "GET", "/series?q=%E4%BD%9C%E8%80%851", nil))
}

// The first answer after a start already leaves out what an earlier version put
// back, even where the ordinary recomputation cannot.
func TestStartSettlesHiddenBooks(t *testing.T) {
	p, series, hidden := hiddenPlace(t)
	s := p.start(os.Args[0])
	hideBook(s, hidden)
	s.stop()
	p.edit(`INSERT OR REPLACE INTO work_people(work_id,role,manual,name,source,position) VALUES (?,'author',0,'作者1','comicinfo',0)`, series)
	p.edit(`UPDATE work_meta SET comicinfo='{"series":' WHERE work_id=?`, library.ID("book", "library", "庭/2.cbz"))
	s = launch(t, os.Args[0], append(p.env, "MMV_DB_PATH="+p.path(), "MMV_SCAN_ON_STARTUP=false")...)
	s.fails = `msg="metadata refresh failed" err="SQL logic error: malformed JSON`
	s.wait("msg=listening")
	if got := catalogue(s, series); strings.Contains(got, "作者1") {
		t.Fatal(got)
	}
	s.wait(s.fails) // before or after listening
	if got := catalogue(s, series); strings.Contains(got, "作者1") {
		t.Fatal("after the recomputation", got)
	}
	s.stop()
	if out := s.log.String(); !strings.Contains(out, `msg="hidden series cleanup failed" series=1`) {
		t.Fatal(out)
	}
}

// Going back without the saved database keeps books hidden, but the earlier
// version names their authors on the series again. This one takes them out.
func TestVersionsKeepHidden(t *testing.T) {
	if os.Getenv("MMV_TEST_VERSIONS") == "" {
		t.Skip("builds an earlier version: set MMV_TEST_VERSIONS=1")
	}
	earlier, current := buildPrevious(t, previousCommit(t)), os.Args[0]
	p, series, hidden := hiddenPlace(t)
	p.start(earlier).stop()
	saved := p.copyTo(filepath.Join(t.TempDir(), "saved"))
	s := p.start(current)
	if !strings.Contains(catalogue(s, series), "作者1") {
		t.Fatal("nothing to hide")
	}
	hideBook(s, hidden)
	if got := catalogue(s, series); strings.Contains(got, "作者1") || strings.Contains(got, hidden) {
		t.Fatal(got)
	}
	s.stop()

	s = p.start(earlier)
	got := catalogue(s, series)
	s.stop()
	if strings.Contains(got, hidden) || strings.Contains(got, "題1") {
		t.Fatal("the earlier version shows the book", got)
	}
	if !strings.Contains(got, "作者1") {
		t.Fatal("the earlier version no longer names the author: say so in docs/rollback.md", got)
	}
	s = launch(t, current, append(p.env, "MMV_DB_PATH="+p.path())...)
	s.wait("msg=listening")
	if got := catalogue(s, series); strings.Contains(got, "作者1") || strings.Contains(got, hidden) {
		t.Fatal("updated again", got)
	}
	s.stop()

	// The saved database knows of no hidden book, as docs/rollback.md warns.
	s = saved.start(earlier)
	defer s.stop()
	if got := catalogue(s, series); !strings.Contains(got, hidden) {
		t.Fatal(got)
	}
}
