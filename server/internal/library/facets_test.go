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
	count("SELECT detached FROM private_tag_counts WHERE role='genre'", 1)
	count("SELECT detached FROM private_tag_counts WHERE role='character'", 1)
	count("SELECT count(*) FROM group_members WHERE group_id IN ('f','w','g','c')", 0)
	count("SELECT count(*) FROM group_members WHERE group_id IN ('manual','other','ambiguous','unknown','same','accepted')", 6)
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

func TestVisibleFacets(t *testing.T) {
	ctx := context.Background()
	s, root := metaSetup(t)
	comicInfoCBZ(t, filepath.Join(root, "Demo", "1.cbz"), "<ComicInfo><Genre>Fantasy, History</Genre><Characters>Iris</Characters></ComicInfo>")
	comicInfoCBZ(t, filepath.Join(root, "Demo", "2.cbz"), "<ComicInfo><Genre>Fantasy</Genre><Characters>Leo</Characters></ComicInfo>")
	scan(t, s)
	refresh(t, s)
	for _, f := range []Filter{{Genre: "Fantasy", Character: "Iris"}, {Q: "ist", Target: "genre"}, {Q: "Iri", Target: "character"}, {Q: "Iris"}} {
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
	if _, err = s.DB.Exec("UPDATE mounts SET enabled=0"); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"genre", "character"} {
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
