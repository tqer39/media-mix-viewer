package library

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	osexec "os/exec" // exec is a helper of other tests here
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// tableDump returns every row of every table but the given ones, so that a
// test can tell that nothing else changed.
func tableDump(t *testing.T, s *Store, except ...string) map[string][]string {
	t.Helper()
	names := func(q string) (out []string) {
		rows, err := s.DB.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var v string
			if err := rows.Scan(&v); err != nil {
				t.Fatal(err)
			}
			out = append(out, v)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	out := map[string][]string{}
	for _, table := range names(`SELECT name FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`) {
		if slices.Contains(except, table) {
			continue
		}
		columns := names(fmt.Sprintf(`SELECT '"'||name||'"' FROM pragma_table_info('%s')`, table))
		out[table] = names(fmt.Sprintf(`SELECT json_array(%s) AS v FROM "%s" ORDER BY v`, strings.Join(columns, ","), table))
	}
	return out
}

func sameTables(t *testing.T, before, after map[string][]string) {
	t.Helper()
	for table, rows := range before {
		if !slices.Equal(rows, after[table]) {
			t.Errorf("table %s changed: %d rows, then %d", table, len(rows), len(after[table]))
		}
	}
	if len(before) != len(after) {
		t.Errorf("tables: %d, then %d", len(before), len(after))
	}
}

// An imported value fills an empty field everywhere values are read, and
// steps back as soon as the book has a value of its own.
func TestImportedValuesFillEmptyFields(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dir := t.TempDir()
	file := filepath.Join(dir, "test.db")
	s := &Store{Root: filepath.Join(dir, "library")}
	reopenFieldDB(t, s, file)
	archive := func(name string) string { return filepath.Join(s.Root, "Series", name) }
	comicInfoCBZ(t, archive("1.cbz"), "<ComicInfo><Title>One</Title></ComicInfo>")
	comicInfoCBZ(t, archive("2.cbz"), "<ComicInfo><Genre>Mystery</Genre></ComicInfo>")
	scan(t, s)
	refresh(t, s)
	one, two := bookByPath(t, s, "Series/1.cbz").ID, bookByPath(t, s, "Series/2.cbz").ID
	if _, err := s.DB.Exec(`INSERT INTO imported_fields(source,work_id,role,name,field,held,run,position) VALUES
 ('komga',?1,'genre','Demo','both','','r1',0),('komga',?1,'genre','Held','genre','multiple_roles','r1',1),
 ('komga',?1,'unknown','Loose','tag','tag_only','r1',2),('komga',?1,'author','Writer','tag','','r1',3),
 ('komga',?1,'character','Iris','tag','','r1',4),('komga',?2,'genre','Demo','genre','','r1',0)`, one, two); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO imported_fields(source,work_id,role,name,field,held,run,position) VALUES ('komga',?,'genre','DEMO','genre','','r2',0)`, one); err == nil {
		t.Error("names that differ only in case must be one value")
	}
	check := func(id string, genres, from []string) {
		t.Helper()
		m, err := s.WorkMetadata(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(m.Genres, genres) || !slices.Equal(m.FromKomga, from) {
			t.Fatalf("genres=%v fromKomga=%v", m.Genres, m.FromKomga)
		}
	}
	missing := func(id string) []string {
		t.Helper()
		r, err := s.ReviewProposals(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return r.Missing
	}
	facets := func() string {
		t.Helper()
		list, err := s.Facets(ctx, "genre", "")
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, p := range list {
			out += fmt.Sprintf("%s=%d ", p.Name, p.Books)
		}
		return out
	}
	found := func(f Filter) int {
		t.Helper()
		list, err := s.searchBooksAll(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	check(one, []string{"Demo"}, []string{"genre", "character"})
	check(two, []string{"Mystery"}, nil)
	if got := facets(); got != "Demo=1 Mystery=1 " {
		t.Error(got)
	}
	if found(Filter{Genre: "Demo"}) != 1 || found(Filter{Q: "dem", Target: "genre"}) != 1 || found(Filter{Genre: "Held"}) != 0 {
		t.Error("filter or search does not follow the shown values")
	}
	if m := missing(one); slices.Contains(m, "genre") || slices.Contains(m, "character") || !slices.Contains(m, "author") {
		t.Errorf("missing: %v", m)
	}
	if _, err := s.SaveReading(ctx, one, 0, false, time.Unix(100, 0), "reader"); err != nil {
		t.Fatal(err)
	}
	if f, err := s.Frequencies(ctx, "reader", "genre", time.Unix(100, 0)); err != nil || len(f) != 1 || f["Demo"].Opens != 1 {
		t.Errorf("frequency: %v %v", f, err)
	}
	// An earlier version leaves its own view in place.
	if _, err := s.DB.Exec(`DROP VIEW visible_facets; CREATE VIEW visible_facets AS
 SELECT f.* FROM work_facets f JOIN visible_books b ON b.id=f.work_id WHERE b.root NOT IN (SELECT root FROM unavailable_roots)`); err != nil {
		t.Fatal(err)
	}
	reopenFieldDB(t, s, file)
	check(one, []string{"Demo"}, []string{"genre", "character"})
	comicInfoCBZ(t, archive("1.cbz"), "<ComicInfo><Genre>History</Genre></ComicInfo>")
	touch(t, archive("1.cbz"), time.Hour)
	scan(t, s)
	refresh(t, s)
	check(one, []string{"History"}, []string{"character"})
	if _, err := s.DB.Exec(`DELETE FROM imported_fields`); err != nil {
		t.Fatal(err)
	}
	check(one, []string{"History"}, nil)
	if !slices.Contains(missing(one), "character") {
		t.Error("character must be missing again")
	}
}

// The script against a database this server made: nothing but its own two
// tables ever changes, whatever the server does in between.
func TestImportKomgaScript(t *testing.T) {
	t.Parallel()
	python := ""
	for _, name := range []string{"python3", "python"} {
		// Windows has a python3 that only opens the store.
		if osexec.CommandContext(t.Context(), name, "-c", "import sys; sys.exit(sys.version_info < (3, 11))").Run() == nil { //nolint:gosec // G204: a fixed name
			python = name
			break
		}
	}
	if python == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("Python 3.11 is needed")
		}
		t.Skip("Python 3.11 is not installed")
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "..", "scripts", "import_komga.py"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	dir := t.TempDir()
	file := filepath.Join(dir, "test.db")
	s := &Store{Root: filepath.Join(dir, "library")}
	reopenFieldDB(t, s, file)
	archive := func(name string) string { return filepath.Join(s.Root, "Series", name) }
	comicInfoCBZ(t, archive("1.cbz"), "<ComicInfo><Title>One</Title><Writer>Writer</Writer></ComicInfo>")
	comicInfoCBZ(t, archive("2.cbz"), "<ComicInfo><Genre>Mystery</Genre><Tags>Mystery</Tags></ComicInfo>")
	comicInfoCBZ(t, archive("3.cbz"), "<ComicInfo><Title>Three</Title></ComicInfo>")
	scan(t, s)
	refresh(t, s)
	one, three := bookByPath(t, s, "Series/1.cbz").ID, bookByPath(t, s, "Series/3.cbz").ID
	if _, err := s.DB.Exec(`INSERT INTO library_groups(id,kind,name,tag_kind) VALUES ('m','tag','demo','content'),('h','tag','quiet','content');
 INSERT INTO group_members(group_id,book_id,origin) VALUES ('m',?1,'manual'),('h',?1,'auto');
 INSERT INTO tag_field_review(group_id,book_id,role,reason) VALUES ('h',?1,'unknown','tags_or_genre')`, one); err != nil {
		t.Fatal(err)
	}
	before := tableDump(t, s, "imported_fields", "import_exclusions")
	same := func() {
		t.Helper()
		sameTables(t, before, tableDump(t, s, "imported_fields", "import_exclusions"))
	}

	body := map[string]any{"readAt": "2026-01-01T00:00:00+00:00", "reading": false,
		"series": map[string]any{"s": map[string]any{"tags": []string{"demo", "loose"}, "genres": []string{"demo", "mystery", "quiet", "writer"}}}}
	var books []any
	for _, n := range []string{"1", "2", "3"} {
		books = append(books, map[string]any{"id": n, "url": "/demo/Series/" + n + ".cbz", "seriesId": "s", "deleted": false, "tags": []string{}})
	}
	body["books"] = books
	write := func(name, code string, value any) string {
		t.Helper()
		in, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		// The script itself knows how its files are signed.
		cmd := osexec.CommandContext(ctx, python, "-c", "import json,sys; sys.path.insert(0,sys.argv[1]); import import_komga as k; v=json.load(sys.stdin); json.dump("+code+",sys.stdout)", filepath.Dir(script)) //nolint:gosec // G204: fixed code
		cmd.Stdin = strings.NewReader(string(in))
		cmd.Env = append(os.Environ(), "PYTHONDONTWRITEBYTECODE=1")
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, out, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	read := write("read.json", "dict(format=k.READ_FORMAT,id=k.digest(v),body=v)", body)
	choice := func(name string, keep, out []string) string {
		return write(name, "dict(format=k.CHOICE_FORMAT,origin=k.digest(v['body']),list=k.list_id(k.digest(v['body']),[['genre',n,''] for n in v['keep']+v['out']]),out=[['genre',n,''] for n in v['out']],**{'in':[['genre',n,''] for n in v['keep']]})",
			map[string]any{"body": body, "keep": keep, "out": out})
	}
	try := func(args ...string) (string, error) {
		out, err := osexec.CommandContext(ctx, python, append([]string{"-I", script, "--db", file}, args...)...).CombinedOutput() //nolint:gosec // G204: the script under test
		return string(out), err
	}
	run := func(args ...string) map[string]any {
		t.Helper()
		out, err := try(args...)
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		for _, name := range []string{"demo", "mystery", "quiet", "writer", "loose"} {
			if strings.Contains(strings.ToLower(out), name) {
				t.Errorf("output names a genre: %s", out)
			}
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(out[strings.Index(out, "{"):]), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	genres := func(id string, want ...string) {
		t.Helper()
		m, err := s.WorkMetadata(ctx, id)
		if err != nil || !slices.Equal(m.Genres, want) {
			t.Fatalf("genres %v, want %v (%v)", m.Genres, want, err)
		}
	}
	from := []string{"--from", read, "--map", "library=/demo"}
	names := []string{"demo", "Mystery", "quiet", "writer"}
	all := append(slices.Clone(from), "--apply", "--choice", choice("all.json", names, []string{}))

	if v := run(from...); v["added"] != 15.0 || v["same_as_held_tag"] != 2.0 {
		t.Errorf("dry run: %v", v)
	}
	same()
	genres(one)

	// A person's tag, the held tag and every other table stay as they are.
	run(append(slices.Clone(all), "--limit", "1")...)
	run("--undo", "all")
	same()
	run(all...)
	same()
	genres(one, "demo", "Mystery", "quiet") // "writer" is this book's author
	genres(three, "demo", "Mystery", "quiet", "writer")
	if v := run(all...); v["added"] != 0.0 || v["run"] != nil {
		t.Errorf("second import: %v", v)
	}

	// Restarting and recomputing keep the values and the held tag.
	reopenFieldDB(t, s, file)
	refresh(t, s)
	same()
	genres(three, "demo", "Mystery", "quiet", "writer")

	// Taking one name out keeps the tag and the archive's genre of that name.
	run(append(slices.Clone(from), "--apply", "--choice", choice("some.json", []string{"quiet", "writer"}, []string{"demo", "Mystery"}))...)
	same()
	genres(three, "quiet", "writer")
	genres(bookByPath(t, s, "Series/2.cbz").ID, "Mystery")
	if out, err := try(all...); err == nil || !strings.Contains(out, "2 names were left out after the list was made") {
		t.Errorf("an older file must not bring names back: %s", out)
	}
	genres(three, "quiet", "writer")
	run("--undo", "all")
	same()
	genres(three)
}
