package library

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/config"
	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

// The names in the archive, as books from before have them, and in order.
var (
	mixedPages   = []string{"０１０.png", "００９.png", "10.png", "５.png", "２.png", "１.png", "a.png", "B.png", "20240101000000000002.png", "20240101000000000001.png"}
	earlierPages = []string{"０１０.png", "００９.png", "10.png", "20240101000000000002.png", "20240101000000000001.png", "a.png", "B.png", "１.png", "２.png", "５.png"}
	naturalPages = []string{"１.png", "２.png", "５.png", "００９.png", "10.png", "０１０.png", "20240101000000000001.png", "20240101000000000002.png", "a.png", "B.png"}
)

// pageLab is a library with a mount for page edits and one for imports.
type pageLab struct {
	*testing.T
	*Store
	lib, edit, add, trash string
}

func newPageLab(t *testing.T) pageLab {
	t.Helper()
	s, lib := setup(t)
	x := pageLab{t, s, lib, t.TempDir(), t.TempDir(), t.TempDir()}
	s.Extra = []config.Mount{{ID: "edit", Name: "Edit", Path: x.edit, PageEdit: true}, {ID: "add", Name: "Add", Path: x.add, Writable: true}}
	x.check(s.ConfigureMounts())
	for _, id := range []string{"edit", "add"} {
		x.check(s.Register(t.Context(), id, true))
	}
	x.scan()
	return x
}

func (x pageLab) check(err error) {
	x.Helper()
	if err != nil {
		x.Fatal(err)
	}
}

func (x pageLab) scan() {
	x.Helper()
	for _, id := range []string{RootLibrary, "edit", "add"} {
		_, err := x.ScanRoots(x.Context(), id, quiet, nil, false)
		x.check(err)
	}
}

func (x pageLab) write(path string, names ...string) {
	x.Helper()
	entries := make([]testcbz.Entry, len(names))
	for i, n := range names {
		entries[i] = testcbz.Entry{Name: n, Data: testcbz.Image(x, n, 5, 5)}
	}
	testcbz.WriteEntries(x, path, entries)
}

// touch makes the next scan read the archive again.
func (x pageLab) touch(path string) {
	x.Helper()
	st, err := os.Stat(path)
	x.check(err)
	later := st.ModTime().Add(time.Hour)
	x.check(os.Chtimes(path, later, later))
}

// earlier leaves a book as the version before this order did.
func (x pageLab) earlier(id string) {
	x.Helper()
	_, err := x.DB.Exec(`DELETE FROM book_page_order WHERE book_id=?`, id)
	x.check(err)
	for i, name := range earlierPages {
		_, err := x.DB.Exec(`UPDATE pages SET name=? WHERE book_id=? AND idx=?`, name, id, i)
		x.check(err)
	}
	x.want("from before", id, earlierPages)
}

func (x pageLab) want(when, id string, want []string) {
	x.Helper()
	tx, err := x.DB.Begin()
	x.check(err)
	defer func() { _ = tx.Rollback() }()
	got, err := column(x.Context(), tx, `SELECT name FROM pages WHERE book_id=? ORDER BY idx`, id)
	x.check(err)
	if !slices.Equal(got, want) {
		x.Errorf("%s:\n got %q\nwant %q", when, got, want)
	}
}

func (x pageLab) publish(name string, pages ...string) {
	x.Helper()
	x.write(filepath.Join(x.add, "book.part"), pages...)
	dir, err := os.OpenRoot(x.add)
	x.check(err)
	defer func() { _ = dir.Close() }()
	part, err := dir.Open("book.part")
	x.check(err)
	defer part.Close()
	st, err := part.Stat()
	x.check(err)
	x.check(x.Publish(x.Context(), dir, "add", "book.part", name, part, st.Size()))
	x.check(part.Close())
	x.check(dir.Remove("book.part"))
}

func TestNewBooksHaveNaturalPages(t *testing.T) {
	t.Parallel()
	x := newPageLab(t)
	file, id := filepath.Join(x.lib, "new.cbz"), ID("book", RootLibrary, "new.cbz")
	x.write(file, mixedPages...)
	x.scan()
	x.want("scanned", id, naturalPages)
	x.publish("new.cbz", mixedPages...)
	added := ID("book", "add", "new.cbz")
	x.want("imported", added, naturalPages)

	x.touch(file)
	x.touch(filepath.Join(x.add, "new.cbz"))
	x.scan()
	x.want("read again", id, naturalPages)
	x.want("imported and read again", added, naturalPages)

	// Away and back, with a position that counts pages.
	x.check(x.SaveProgress(t.Context(), id, 3, false, time.Now()))
	away := filepath.Join(t.TempDir(), "new.cbz")
	x.check(os.Rename(file, away))
	x.scan()
	x.want("away", id, nil)
	x.check(os.Rename(away, file))
	x.scan()
	x.want("back", id, naturalPages)

	x.write(file, append([]string{"３.png"}, mixedPages...)...)
	x.scan()
	x.want("another page", id, slices.Insert(slices.Clone(naturalPages), 2, "３.png"))
}

func TestEarlierBooksKeepTheirPages(t *testing.T) {
	t.Parallel()
	x := newPageLab(t)
	file, id := filepath.Join(x.lib, "old.cbz"), ID("book", RootLibrary, "old.cbz")
	x.write(file, mixedPages...)
	x.scan()
	x.earlier(id)
	x.scan()
	x.want("unchanged", id, earlierPages)
	x.touch(file)
	x.scan()
	x.want("read again", id, earlierPages)

	// Packed again: the earlier order has names it does not decide between.
	packed := slices.Clone(mixedPages)
	slices.Reverse(packed)
	x.write(file, packed...)
	x.touch(file)
	x.scan()
	x.want("packed again", id, earlierPages)

	// No position, chapter or setting tells that this book was here.
	away := filepath.Join(t.TempDir(), "old.cbz")
	x.check(os.Rename(file, away))
	x.scan()
	x.want("away", id, nil)
	x.check(os.Rename(away, file))
	x.scan()
	x.want("back", id, earlierPages)

	// Another book at the same path is under the same ID.
	x.write(file, append([]string{"３.png"}, mixedPages...)...)
	x.scan()
	x.want("another page", id, slices.Insert(slices.Clone(earlierPages), 9, "３.png"))
	x.write(file, "２.png", "０１０.png", "００９.png")
	x.scan()
	x.want("another book", id, []string{"０１０.png", "００９.png", "２.png"})

	// A renamed or moved file is a new book, to which no record points.
	for _, name := range []string{"renamed.cbz", "series-a/moved.cbz"} {
		to := filepath.Join(x.lib, filepath.FromSlash(name))
		x.write(file, mixedPages...)
		x.check(os.Rename(file, to))
		x.scan()
		x.want(name, ID("book", RootLibrary, name), naturalPages)
	}
	// Under its first name it is the first book again.
	x.check(os.Rename(filepath.Join(x.lib, "renamed.cbz"), file))
	x.scan()
	x.want("named back", id, earlierPages)
}

// left_pages keeps the order of pages by number, past ten too, and only where
// the archive may not tell it.
func TestLeftPages(t *testing.T) {
	t.Parallel()
	x := newPageLab(t)
	many := make([]string, 25)
	for i := range many {
		many[i] = fmt.Sprintf("%c１%02d.png", 'z'-i, i)
	}
	books := map[string][]string{
		"many":  many, // as they would be after an earlier version, say
		"plain": {"1.png", "2.png", "10.png", "第1話/1.png", "第1話/2.png", "第10話/1.png"},
		"ties":  {"a.png", "A.png"},
		"huge":  {"20240101000000000002.png", "20240101000000000001.png"},
		// In order for archive.NaturalCompare only, then for archive.ComparePages only.
		"long":   {"20240101000000000001.png", "20240101000000000002.png"},
		"zero":   {"20240101000000000002.png", "020240101000000000001.png"},
		"wide":   {"００９.png", "０１０.png"},
		"edited": {"2.png", "1.png"},
		// Each follows the one before, but the last also comes before the first.
		"circle": {"１1.png", "12.png", "a.png"},
	}
	for name, pages := range books {
		x.write(filepath.Join(x.lib, name+".cbz"), pages...)
	}
	x.scan()
	away := t.TempDir()
	for name, pages := range books {
		id := ID("book", RootLibrary, name+".cbz")
		for i, page := range pages {
			_, err := x.DB.Exec(`UPDATE pages SET name=? WHERE book_id=? AND idx=?`, page, id, i)
			x.check(err)
		}
		x.check(os.Rename(filepath.Join(x.lib, name+".cbz"), filepath.Join(away, name+".cbz")))
	}
	x.scan()
	for name, pages := range books {
		tx, err := x.DB.Begin()
		x.check(err)
		left, err := leftPages(t.Context(), tx, ID("book", RootLibrary, name+".cbz"))
		x.check(err)
		x.check(tx.Rollback())
		if name == "plain" {
			pages = nil
		}
		if !slices.Equal(left, pages) {
			t.Errorf("%s left %q, want %q", name, left, pages)
		}
		x.check(os.Rename(filepath.Join(away, name+".cbz"), filepath.Join(x.lib, name+".cbz")))
	}
	x.scan()
	for name, pages := range books {
		x.want(name+" back", ID("book", RootLibrary, name+".cbz"), pages)
	}
	var rows int
	x.check(x.DB.QueryRow(`SELECT count(*) FROM left_pages`).Scan(&rows))
	if rows != 0 {
		t.Errorf("%d rows left of books that are back", rows)
	}
}

// Tools with an older SQLite, such as the importer on Python 3.11, cannot open
// the database at all if a trigger, view or index has syntax they do not know.
func TestSchemaHasNoRecentSyntax(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	recent := regexp.MustCompile(`(?i)->|\b(?:HAVING|FILTER *\(|STRICT|RETURNING|MATERIALIZED|RIGHT JOIN|FULL JOIN|DISTINCT FROM)|\b(?:json_group_\w+|group_concat|string_agg)\([^()]*ORDER BY`)
	if !recent.MatchString("json_group_array(name ORDER BY idx)") {
		t.Fatal("does not find what it is for")
	}
	rows, err := s.DB.Query(`SELECT name,sql FROM sqlite_schema WHERE sql IS NOT NULL`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name, query string
		if err := rows.Scan(&name, &query); err != nil {
			t.Fatal(err)
		}
		if found := recent.FindString(query); found != "" {
			t.Errorf("%s has %q", name, found)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

// Any record that counts pages keeps the order, even without work_meta.
func TestCountedPagesKeepTheOrder(t *testing.T) {
	t.Parallel()
	for name, q := range map[string]string{
		"nothing":       "SELECT ?",
		"work_meta":     `INSERT INTO work_meta(work_id,kind) VALUES(?,'book')`,
		"progress":      `INSERT INTO progress(book_id,page,updated_at) VALUES(?,1,'')`,
		"book_settings": `INSERT INTO book_settings(book_id,shift) VALUES(?,1)`,
		"segments":      `INSERT INTO segments(id,book_id,title,start_page,end_page,created_at,updated_at) VALUES('s',?,'',0,1,'','')`,
		"page_trash":    `INSERT INTO page_trash(book,token,before_hash,after_hash,first_idx,last_idx,snapshot,edited) VALUES(?,'t','','',0,0,'','')`,
		"revisions":     `INSERT INTO page_revisions(book,revision) VALUES(?,'r')`,
		"reading_pages": `INSERT INTO reading_sessions(owner,book,touched) VALUES('o',?1,0); INSERT INTO reading_pages(owner,book,page) VALUES('o',?1,1)`,
	} {
		t.Run(name, func(t *testing.T) {
			s, root := setup(t)
			x := pageLab{T: t, Store: s, lib: root}
			id := ID("book", RootLibrary, "old.cbz")
			_, err := s.DB.Exec(q, id)
			x.check(err)
			x.write(filepath.Join(root, "old.cbz"), mixedPages...)
			scan(t, s)
			want := earlierPages
			if name == "nothing" {
				want = naturalPages
			}
			x.want(name, id, want)
		})
	}
}

func TestPageOrderOnReplacedMount(t *testing.T) {
	t.Parallel()
	x := newPageLab(t)
	old, fresh := ID("book", "add", "old.cbz"), ID("book", "add", "new.cbz")
	for _, name := range []string{"old.cbz", "new.cbz"} {
		x.write(filepath.Join(x.add, name), mixedPages...)
	}
	x.scan()
	x.earlier(old)
	// The administrator confirms another volume at the same path.
	x.check(os.Rename(x.add, filepath.Join(t.TempDir(), "gone")))
	x.check(os.Mkdir(x.add, 0o700))
	for _, name := range []string{"old.cbz", "new.cbz", "newer.cbz"} {
		x.write(filepath.Join(x.add, name), mixedPages...)
	}
	res, err := x.ScanRoots(t.Context(), "add", quiet, nil, true)
	x.check(err)
	if res.Updated != 2 || res.Added != 1 {
		t.Fatalf("not read again: %+v", res)
	}
	x.want("old", old, earlierPages)
	x.want("new", fresh, naturalPages)
	x.want("newer", ID("book", "add", "newer.cbz"), naturalPages)
}

func TestAdoptedBookKeepsItsPages(t *testing.T) {
	t.Parallel()
	x := newPageLab(t)
	id := ID("book", RootLibrary, "old.cbz")
	from, to := filepath.Join(x.lib, "old.cbz"), filepath.Join(x.edit, "old.cbz")
	x.write(from, mixedPages...)
	x.scan()
	x.earlier(id)
	raw, err := os.ReadFile(from)
	x.check(err)
	x.check(os.WriteFile(to, raw, 0o600)) //nolint:gosec // G703: in the test's own directory
	private, err := os.MkdirTemp(x.trash, "private")
	x.check(err)
	x.check(x.AdoptBook(t.Context(), id, "edit", filepath.Join(private, "before.db")))
	x.check(os.Remove(from))
	x.touch(to)
	x.scan()
	x.want("moved to the mount for page edits", id, earlierPages)
}

func TestPageEditsKeepTheOrder(t *testing.T) {
	t.Parallel()
	for name, pages := range map[string][]string{"old": earlierPages, "new": naturalPages} {
		t.Run(name, func(t *testing.T) {
			x := newPageLab(t)
			ctx := t.Context()
			trash, err := os.MkdirTemp(x.trash, "private")
			x.check(err)
			file, id := filepath.Join(x.edit, "book.cbz"), ID("book", "edit", "book.cbz")
			x.write(file, mixedPages...)
			x.scan()
			if name == "old" {
				x.earlier(id)
			}
			x.check(x.SaveProgress(ctx, id, 5, false, time.Now()))
			x.check(x.SaveSettings(ctx, id, SettingsChange{SinglePages: &[]int{4}}))
			_, err = x.CreateSegment(ctx, id, SegmentInput{Title: "chapter", StartPage: 3, EndPage: 6}, time.Now())
			x.check(err)
			before := legacySnapshot(t, x.Store, id)
			edit := func(action string, first, last int) {
				t.Helper()
				v, err := x.PageEditState(ctx, id)
				x.check(err)
				x.check(x.EditPages(ctx, id, trash, PageAction{Action: action, Version: v.Version, First: first, Last: last}))
			}
			left := slices.Delete(slices.Clone(pages), 1, 3)
			edit("delete", 1, 2)
			x.want("deleted", id, left)
			x.scan()
			x.want("scanned after deleting", id, left)
			x.touch(file)
			x.scan()
			x.want("read again after deleting", id, left)
			edit("restore", 0, 0)
			x.want("restored", id, pages)
			x.touch(file)
			x.scan()
			x.want("read again after restoring", id, pages)
			after := legacySnapshot(t, x.Store, id)
			if after.Updated = before.Updated; after != before {
				t.Errorf("got %+v\nwant %+v", after, before)
			}
		})
	}
}

// Tracks have the order of lists. The position names its track, so it stays
// on the same one when a scan finds them in the earlier order.
func TestTrackOrderKeepsThePosition(t *testing.T) {
	t.Parallel()
	s, _ := setup(t)
	x := pageLab{T: t, Store: s}
	root := t.TempDir()
	s.Extra = []config.Mount{{ID: "mix", Name: "Mix", Path: root, Kind: "audio"}}
	x.check(s.ConfigureMounts())
	x.check(s.Register(t.Context(), "mix", true))
	want := []string{"２.mp4", "9.wav", "１０.mp3"}
	for _, name := range want {
		x.check(os.WriteFile(filepath.Join(root, name), nil, 0o600))
	}
	for _, when := range []string{"new", "stored in the earlier order"} {
		_, err := s.ScanRoots(t.Context(), "mix", quiet, nil, false)
		x.check(err)
		works, err := s.Playback(t.Context(), "")
		x.check(err)
		if len(works) != 1 || len(works[0].Tracks) != len(want) {
			t.Fatal(works)
		}
		for i, track := range works[0].Tracks {
			if track.Name != want[i] || track.ID != playbackID("mix", want[i]) {
				t.Errorf("%s: track %d is %+v, want %s", when, i, track, want[i])
			}
		}
		_, err = s.DB.Exec(`UPDATE playback SET tracks=(SELECT json_group_array(json(value) ORDER BY key DESC) FROM json_each(tracks))`)
		x.check(err)
	}
	var rows int
	x.check(s.DB.QueryRow(`SELECT count(*) FROM book_page_order`).Scan(&rows))
	if rows != 0 {
		t.Errorf("%d works in book_page_order, which is for books", rows)
	}
}
