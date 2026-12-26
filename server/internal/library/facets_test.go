package library

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// The first read sees only the legacy merged Tags array. Recollection is
// limited to the changed dummy archive and disambiguates Genre from Tags.
func TestFacetMigrationAndRecollection(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "test.db")
	s := &Store{Root: filepath.Join(dir, "library")}
	reopenFieldDB(t, s, file)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.DB.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	count := func(query string, want int) {
		t.Helper()
		var got int
		if err := s.DB.QueryRow(query).Scan(&got); err != nil || got != want {
			t.Fatalf("%s got=%d want=%d err=%v", query, got, want, err)
		}
	}
	const rel = "Series/1.cbz"
	archive := filepath.Join(s.Root, filepath.FromSlash(rel))
	write := func(xml string, d time.Duration) {
		t.Helper()
		comicInfoCBZ(t, archive, xml)
		touch(t, archive, d)
		scan(t, s)
		refresh(t, s)
	}
	write("<ComicInfo><Title>Demo</Title></ComicInfo>", time.Hour)
	id := bookByPath(t, s, rel).ID
	exec(`UPDATE work_meta SET comicinfo='{"authors":["Writer"],"tags":["History","Shared"],"characters":["Iris","Iris","Leo","Shared","Accepted"]}' WHERE work_id=?`, id)
	exec(`INSERT INTO library_groups(id,kind,name,tag_kind) VALUES
 ('f','tag','d_000123','content'),('w','tag','Writer','content'),
 ('g','tag','History','content'),('same','tag','Shared','content'),
 ('c','tag','Iris','character'),('other','tag','Iris','content'),
 ('manual','tag','Leo','character'),('ambiguous','tag','Shared','character'),
 ('unknown','tag','Ordinary','character'),('accepted','tag','Accepted','character');
 INSERT INTO group_members(group_id,book_id,origin) SELECT id,?,CASE WHEN id='manual' THEN 'manual' ELSE 'auto' END FROM library_groups`, id)
	exec(`INSERT INTO suggestions(id,kind,target,value,value_key,source,created_at,state) VALUES ('choice','add_tag',?,'{"groupId":"accepted"}','key','decision','','accepted')`, id)
	exec(`CREATE TRIGGER block_facet BEFORE INSERT ON work_facets WHEN NEW.name='Iris' BEGIN SELECT RAISE(IGNORE); END;`)
	if _, err := migrateTagFields(s.DB); err == nil {
		t.Fatal("missing persisted character must abort migration")
	}
	count("SELECT count(*) FROM group_members", 10)
	count("SELECT count(*) FROM work_facets", 0)
	exec("DROP TRIGGER block_facet")
	reopenFieldDB(t, s, file)
	count("SELECT count(*) FROM work_fanza", 1)
	count("SELECT detached FROM private_tag_counts WHERE role='author'", 1)
	count("SELECT detached FROM private_tag_counts WHERE role='character'", 1)
	count("SELECT detached FROM private_tag_counts WHERE role='genre'", 0)
	count("SELECT count(*) FROM work_facets WHERE role='genre'", 0)
	count("SELECT count(*) FROM work_facets WHERE role='character'", 4)
	count("SELECT count(*) FROM group_members WHERE group_id='other'", 1)
	count("SELECT count(*) FROM private_tag_review WHERE reason='tags_or_genre'", 1)
	const xml = "<ComicInfo><Genre>History, Mystery, History, Shared</Genre><Tags>Shared</Tags><Characters>Iris, Leo, Shared, Accepted</Characters></ComicInfo>"
	write(xml, 2*time.Hour)
	reopenFieldDB(t, s, file)
	write(xml, 3*time.Hour)
	// History was held before Genre was read, so only a person detaches it.
	count("SELECT detached FROM private_tag_counts WHERE role='genre'", 0)
	count("SELECT count(*) FROM private_tag_review WHERE name='History' AND reason='tags_or_genre'", 1)
	count("SELECT detached FROM private_tag_counts WHERE role='character'", 1)
	count("SELECT count(*) FROM group_members WHERE group_id IN ('f','w','c')", 0)
	count("SELECT count(*) FROM group_members WHERE group_id IN ('manual','other','ambiguous','unknown','same','accepted','g')", 7)
	count("SELECT count(*) FROM group_members WHERE origin='manual'", 1)
	count("SELECT count(*) FROM private_tag_review WHERE reason='accepted'", 1)
	count("SELECT count(*) FROM library_groups WHERE name='Mystery'", 0)
	check := func() {
		t.Helper()
		m := bookByPath(t, s, rel).Meta
		if !slices.Equal(m.Genres, []string{"History", "Mystery", "Shared"}) || !slices.Equal(m.Characters, []string{"Iris", "Leo", "Shared", "Accepted"}) || !slices.Equal(m.FanzaNumbers, []string{"d_000123"}) {
			t.Fatal(m)
		}
	}
	check()
	write("<unrelated/>", 4*time.Hour)
	check()
	write("<ComicInfo><Genre>New</Genre></ComicInfo>", 5*time.Hour)
	reopenFieldDB(t, s, file)
	m := bookByPath(t, s, rel).Meta
	if !slices.Equal(m.Genres, []string{"New"}) || len(m.Characters) != 0 {
		t.Fatal(m)
	}
}

func TestPublisherIndexUpgrade(t *testing.T) {
	t.Parallel()
	s, root := metaSetup(t)
	comicInfoCBZ(t, filepath.Join(root, "Demo", "1.cbz"), "<ComicInfo><Publisher>Demo Press</Publisher></ComicInfo>")
	scan(t, s)
	refresh(t, s)
	// Reproduce a database predating the index, without rereading the archive.
	if _, err := s.DB.Exec(`DROP TRIGGER publisher_insert; DROP TRIGGER publisher_update;
 DROP TABLE book_publishers; DROP INDEX tag_moves_by_field;`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := migrateTagFields(s.DB); err != nil {
			t.Fatal(err)
		}
		page, err := s.FacetPage(t.Context(), "publisher", "Press", Window{Limit: 1})
		if err != nil || len(page) != 1 || page[0].Books != 1 || page[0].Name != "Demo Press" {
			t.Fatal(page, err)
		}
	}
}

func TestVisibleFacets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, root := metaSetup(t)
	comicInfoCBZ(t, filepath.Join(root, "Demo", "[Writer] First (Source).cbz"), "<ComicInfo><Publisher>Demo Press</Publisher><Imprint>Line,Second</Imprint><OriginalWork>Source</OriginalWork><Genre>Fantasy, History</Genre><Characters>Iris</Characters></ComicInfo>")
	comicInfoCBZ(t, filepath.Join(root, "Demo", "2.cbz"), "<ComicInfo><Genre>Fantasy</Genre><Characters>Leo</Characters></ComicInfo>")
	scan(t, s)
	refresh(t, s)
	id := bookByPath(t, s, "Demo/[Writer] First (Source).cbz").ID
	if _, err := s.DB.Exec("INSERT INTO work_fanza(work_id,number) VALUES (?,?)", id, "d_000012"); err != nil {
		t.Fatal(err)
	}
	for field, name := range map[string]string{"original": "Source", "label": "Line", "series": "Demo", "publisher": "Demo Press", "fanza": "d_000012"} {
		list, err := s.Facets(ctx, field, name)
		if err != nil || len(list) != 1 || list[0].Name != name {
			t.Fatal(field, list, err)
		}
	}
	for _, f := range []Filter{
		{Exact: map[string][]string{"original": {"Source"}, "label": {"Line", "Second"}, "genre": {"Fantasy", "History"}, "publisher": {"Demo Press"}, "series": {"Demo"}, "fanza": {"d_000012"}}},
		{Genre: "Fantasy", Character: "Iris"}, {Q: "ist", Target: "genre"}, {Q: "Iri", Target: "character"}, {Q: "Iris"}} {
		books, err := s.searchBooksAll(ctx, f)
		if err != nil || len(books) != 1 {
			t.Fatal(f, books, err)
		}
		series, err := s.searchSeriesAll(ctx, f)
		if err != nil || len(series) != 1 {
			t.Fatal(f, series, err)
		}
	}
	list, err := s.Facets(ctx, "genre", "ant")
	if err != nil || len(list) != 1 || list[0].Books != 2 {
		t.Fatal(list, err)
	}
	books, err := s.searchBooksAll(ctx, Filter{Genre: "Fant"})
	if err != nil || len(books) != 0 {
		t.Fatal("expected exact filter", books, err)
	}
	for _, values := range [][]string{{"History", "Missing"}, {"Fantasy", "Missing"}} {
		books, err = s.searchBooksAll(ctx, Filter{Exact: map[string][]string{"genre": values}})
		if err != nil || len(books) != 0 {
			t.Fatal(values, books, err)
		}
	}
	if _, err = s.DB.Exec(`UPDATE work_meta SET comicinfo=json_set(comicinfo,'$.publishers',json('["New Press","Second Press"]')) WHERE work_id=?`, id); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		names []string
		want  int
	}{{[]string{"Demo Press"}, 0}, {[]string{"New Press", "Second Press"}, 1}, {[]string{"New Press", "Unknown"}, 0}} {
		books, err = s.searchBooksAll(ctx, Filter{Exact: map[string][]string{"publisher": tc.names}})
		if err != nil || len(books) != tc.want {
			t.Fatal(tc, books, err)
		}
	}
	if _, err = s.DB.Exec("UPDATE mounts SET enabled=0"); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"label", "original", "genre", "character", "series", "publisher", "fanza"} {
		list, err = s.Facets(ctx, role, "")
		if err != nil || len(list) != 0 {
			t.Fatal(list, err)
		}
	}
	for _, admin := range []bool{false, true} {
		books, err = s.searchBooksAll(ctx, Filter{Genre: "Fantasy", Admin: admin})
		if err != nil || len(books) != 0 {
			t.Fatal(books, err)
		}
	}
}

func TestFacetSameVolume(t *testing.T) {
	t.Parallel()
	s, root := metaSetup(t)
	for i, xml := range []string{"<Genre>History</Genre><Characters>Iris</Characters>", "<Genre>Fantasy</Genre><Characters>Leo</Characters>"} {
		comicInfoCBZ(t, filepath.Join(root, "Demo", []string{"1.cbz", "2.cbz"}[i]), "<ComicInfo>"+xml+"</ComicInfo>")
	}
	scan(t, s)
	refresh(t, s)
	for _, admin := range []bool{false, true} {
		for _, c := range []struct {
			genre, character string
			want             int
		}{{"History", "Iris", 1}, {"Fantasy", "Leo", 1}, {"History", "Leo", 0}, {"Fantasy", "Iris", 0}} {
			for _, f := range []Filter{
				{Genre: c.genre, Character: c.character, Admin: admin},
				{Genre: c.genre, Q: c.character[:2], Target: "character", Admin: admin},
				{Character: c.character, Q: c.genre[:3], Target: "genre", Admin: admin},
				{Genre: c.genre, Q: c.character, Target: "all", Admin: admin},
			} {
				b, be := s.searchBooksAll(context.Background(), f)
				series, se := s.searchSeriesAll(context.Background(), f)
				if be != nil || se != nil || len(b) != c.want || len(series) != c.want {
					t.Errorf("%+v books=%d series=%d errors=%v %v", f, len(b), len(series), be, se)
				}
			}
		}
	}
}

func TestExplicitFacetContentConflict(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "db")
	s := &Store{Root: filepath.Join(dir, "lib")}
	reopenFieldDB(t, s, file)
	const rel = "Demo/1.cbz"
	path := filepath.Join(s.Root, filepath.FromSlash(rel))
	write := func(tags string, d time.Duration) {
		comicInfoCBZ(t, path, "<ComicInfo><Genre>History, Fantasy</Genre><Characters>Iris, Leo</Characters><Tags>"+tags+"</Tags></ComicInfo>")
		touch(t, path, d)
		scan(t, s)
		refresh(t, s)
	}
	check := func(want int) {
		t.Helper()
		m := bookByPath(t, s, rel).Meta
		if len(m.Genres) != 2 || len(m.Characters) != 2 {
			t.Fatal(m)
		}
		for _, q := range []string{"SELECT count(*) FROM group_members JOIN library_groups ON group_id=id WHERE tag_kind='content' AND origin='auto'", "SELECT count(*) FROM private_tag_review WHERE reason='content_conflict' AND ((role='genre' AND name='History') OR (role='character' AND name='Iris'))", "SELECT count(*) FROM private_tag_review"} {
			var got int
			if err := s.DB.QueryRow(q).Scan(&got); err != nil || got != want {
				t.Errorf("%s got=%d want=%d err=%v", q, got, want, err)
			}
		}
	}
	write("History, Iris", time.Hour)
	check(2)
	// Simulate existing content memberships without a review record.
	if _, err := s.DB.Exec("DELETE FROM tag_field_review"); err != nil {
		t.Fatal(err)
	}
	reopenFieldDB(t, s, file)
	check(2)
	write("History, Iris", 2*time.Hour)
	check(2)
	write("", 3*time.Hour)
	check(0)
	reopenFieldDB(t, s, file)
	check(0)

	// Correct the dedicated fields instead. Explicit tags remain, with no hold.
	write("History, Iris", 4*time.Hour)
	check(2)
	comicInfoCBZ(t, path, "<ComicInfo><Tags>History, Iris</Tags></ComicInfo>")
	touch(t, path, 5*time.Hour)
	scan(t, s)
	refresh(t, s)
	reopenFieldDB(t, s, file)
	var tags, held int
	if err := s.DB.QueryRow("SELECT (SELECT count(*) FROM group_members),(SELECT count(*) FROM private_tag_review)").Scan(&tags, &held); err != nil || tags != 2 || held != 0 {
		t.Fatal(tags, held, err)
	}
}

func TestFacetRoleCorrection(t *testing.T) {
	t.Parallel()
	for _, pair := range [][2]string{{"Genre", "Characters"}, {"Characters", "Genre"}} {
		t.Run(pair[0], func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "db")
			s := &Store{Root: filepath.Join(dir, "lib")}
			reopenFieldDB(t, s, file)
			const rel = "Demo/1.cbz"
			path := filepath.Join(s.Root, filepath.FromSlash(rel))
			write := func(role, tags string, d time.Duration) {
				comicInfoCBZ(t, path, "<ComicInfo><"+role+">History</"+role+"><Tags>"+tags+"</Tags></ComicInfo>")
				touch(t, path, d)
				scan(t, s)
				if d == 2*time.Hour {
					reopenFieldDB(t, s, file)
				}
				refresh(t, s)
			}
			check := func(want int) {
				t.Helper()
				var tags, held, conflicts int
				if err := s.DB.QueryRow(`SELECT (SELECT count(*) FROM group_members),(SELECT count(*) FROM private_tag_review),(SELECT count(*) FROM private_tag_review WHERE reason='content_conflict')`).Scan(&tags, &held, &conflicts); err != nil || tags != want || held != want || conflicts != want {
					t.Errorf("tags=%d held=%d conflicts=%d want=%d err=%v", tags, held, conflicts, want, err)
				}
				m := bookByPath(t, s, rel).Meta
				if want == 0 && ((pair[1] == "Genre" && !slices.Equal(m.Genres, []string{"History"})) || (pair[1] == "Characters" && !slices.Equal(m.Characters, []string{"History"}))) {
					t.Fatal(m)
				}
			}
			write(pair[0], "History", time.Hour)
			check(1)
			reopenFieldDB(t, s, file)
			check(1)
			write(pair[1], "", 2*time.Hour)
			check(0)
			reopenFieldDB(t, s, file)
			check(0)
			write(pair[1], "", 3*time.Hour)
			check(0)
			reopenFieldDB(t, s, file)
			check(0)
		})
	}
}

func TestFacetCorrectionProtectsOtherSources(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "db")
	s := &Store{Root: filepath.Join(dir, "lib")}
	reopenFieldDB(t, s, file)
	const rel = "Demo/1.cbz"
	path := filepath.Join(s.Root, filepath.FromSlash(rel))
	write := func(xml string, d time.Duration) {
		comicInfoCBZ(t, path, "<ComicInfo>"+xml+"</ComicInfo>")
		touch(t, path, d)
		scan(t, s)
		refresh(t, s)
	}
	write("<Genre>Manual, Accepted, History</Genre><Tags>Manual, Accepted, History</Tags>", time.Hour)
	id := bookByPath(t, s, rel).ID
	if _, err := s.DB.Exec(`UPDATE group_members SET origin='manual' WHERE group_id IN (SELECT id FROM library_groups WHERE name='Manual');
 INSERT INTO suggestions(id,kind,target,value,value_key,source,created_at,state)
 SELECT 'choice','add_tag',?1,json_object('groupId',id),'key','decision','','accepted' FROM library_groups WHERE name='Accepted';
 INSERT INTO library_groups(id,kind,name,tag_kind) VALUES ('ambiguous','tag','Ambiguous','content');
 INSERT INTO group_members(group_id,book_id,origin) VALUES ('ambiguous',?1,'auto')`, id); err != nil {
		t.Fatal(err)
	}
	reopenFieldDB(t, s, file)
	write("<Characters>Manual, Accepted, History, Ambiguous</Characters>", 2*time.Hour)
	for range 2 {
		var n, manual, held int
		if err := s.DB.QueryRow(`SELECT count(*),sum(origin='manual'),(SELECT count(*) FROM private_tag_review WHERE name='Ambiguous' AND reason='no_evidence') FROM group_members WHERE group_id IN (SELECT id FROM library_groups WHERE name IN ('Manual','Accepted','Ambiguous'))`).Scan(&n, &manual, &held); err != nil || n != 3 || manual != 1 || held != 1 {
			t.Fatal(n, manual, held, err)
		}
		reopenFieldDB(t, s, file)
	}
}
