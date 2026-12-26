package library

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

func TestTagFields(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "dummy.db")
	open := func() *sql.DB {
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	db := open()
	exec := func(q string) {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	check := func(q string, want int) {
		t.Helper()
		var got int
		if err := db.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Fatalf("got %d want %d: %v (%s)", got, want, err, q)
		}
	}
	exec(`INSERT INTO series VALUES ('s','library','folder','Demo series');
INSERT INTO books VALUES ('a','s','library','demo.cbz','demo',1,1,1);
INSERT INTO work_meta(work_id,kind,comicinfo) VALUES
('a','book','{"authors":["Writer","Both","Content"],"circles":["Both","Team"],"publisherFields":true,"separateLabels":true,"publishers":["Press"],"labels":["Label"],"series":"Demo series","tags":["Content"]}'),
('b','book','{"circles":["Old Press"]}');
INSERT INTO work_people VALUES ('a','circle',0,'Team','filename',0),('a','author',0,'Other','filename',0);
INSERT INTO library_groups(id,kind,name) VALUES ('w','tag','Writer'),('c','tag','Team'),('p','tag','Press'),('l','tag','Label'),('s','tag','Demo series'),('f','tag','d 000123'),('u','tag','Unknown'),('x','tag','Both'),('t','tag','Content'),('m','tag','Other'),('old','tag','Old Press');
INSERT INTO group_members(group_id,book_id,origin) SELECT id,CASE WHEN id='old' THEN 'b' ELSE 'a' END,CASE WHEN id='m' THEN 'manual' ELSE 'auto' END FROM library_groups;
INSERT INTO group_members(group_id,book_id,origin) VALUES ('w','b','auto');
CREATE TRIGGER fail BEFORE INSERT ON work_people WHEN NEW.name='Writer' BEGIN SELECT RAISE(IGNORE); END;`)
	if _, err := migrateTagFields(db); err == nil {
		t.Fatal("ignored insert")
	}
	check("SELECT count(*) FROM group_members", 12)
	check("SELECT count(*) FROM work_tag_moves", 0)
	exec("DROP TRIGGER fail")
	db.Close()
	db = open()
	check("SELECT count(*) FROM work_fanza", 1)
	check("SELECT count(*) FROM group_members", 6)
	check("SELECT count(*) FROM group_members WHERE origin='manual'", 1)
	check("SELECT count(*) FROM work_people WHERE name='Other'", 1)
	check("SELECT count(*) FROM books WHERE series_id='s' AND id='a'", 1)
	check("SELECT sum(links) FROM private_tag_review", 5)
	check("SELECT added FROM private_tag_counts WHERE role='author'", 1)
	check("SELECT matched FROM private_tag_counts WHERE role='circle'", 1)
	check("SELECT matched FROM private_tag_counts WHERE role='series'", 1)
	check("SELECT added FROM private_tag_counts WHERE role='publisher'", 1)
	check("SELECT added FROM private_tag_counts WHERE role='label'", 1)
	check("SELECT sum(detached) FROM private_tag_counts", 5)
	ctx := context.Background()
	s := Store{DB: db}
	if err := s.PrepareMetadata(ctx); err != nil {
		t.Fatal(err)
	}
	r := s.resolveBook("Demo [Writer] [Team] [Demo series] [Label] [Press].cbz", nil)
	for range 2 {
		if err := s.inTx(ctx, func(tx *sql.Tx) error { return s.applyAuto(ctx, tx, "a", "book", r) }); err != nil {
			t.Fatal(err)
		}
	}
	check("SELECT count(*) FROM group_members", 6)
	check("SELECT count(*) FROM work_people WHERE name='Writer'", 1)
	all, err := s.loadMeta(ctx, map[string]string{"a": "A"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(all["a"].Publishers, []string{"Press"}) || !slices.Equal(all["a"].Labels, []string{"Label"}) || len(all["a"].Authors) != 1 || len(all["a"].Circles) != 1 {
		t.Fatal(all["a"])
	}
	db.Close()
	db = open()
	check("SELECT count(*) FROM group_members", 6)
	check("SELECT count(*) FROM work_tag_moves", 5)
}

func TestTagFieldDecisions(t *testing.T) {
	t.Parallel()
	db, err := Open(filepath.Join(t.TempDir(), "decisions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO work_meta(work_id,kind,manual_authors,comicinfo) VALUES
 ('work','book',1,'{"authors":["Hidden"],"series":"Standalone","publishers":["Alias","Accepted"]}');
 INSERT INTO library_groups(id,kind,name) VALUES ('a','tag','Alias'),('b','tag','Accepted'),('c','tag','Hidden'),('d','tag','Standalone');
 INSERT INTO group_members(group_id,book_id,origin) SELECT id,'work','auto' FROM library_groups;
 INSERT INTO tag_aliases VALUES ('a','content','Variant');
 INSERT INTO suggestions(id,kind,target,value,value_key,source,created_at,state)
 VALUES ('decision','add_tag','work','{"groupId":"b"}','key','decision','','accepted');`)
	if err != nil {
		t.Fatal(err)
	}
	stats, err := migrateTagFields(db)
	if err != nil || stats["publisher"].Held != 2 || stats["author"].Held != 1 || stats["series"].Added != 1 {
		t.Fatal(stats, err)
	}
	s := Store{DB: db}
	ctx := context.Background()
	if err := s.PrepareMetadata(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.inTx(ctx, func(tx *sql.Tx) error { return s.applyAuto(ctx, tx, "work", "book", metadata.Resolved{}) }); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow("SELECT count(DISTINCT reason) FROM private_tag_review WHERE reason IN ('alias','accepted','manual_override')").Scan(&count); err != nil || count != 3 {
		t.Fatal(count, err)
	}
	all, err := s.loadMeta(ctx, map[string]string{"work": "Demo"})
	if err != nil || all["work"].PublicationSeries != "Standalone" || len(all["work"].Authors) != 0 {
		t.Fatal(all, err)
	}
}

func TestPublicationFields(t *testing.T) {
	t.Parallel()
	e, err := metadata.ParseComicInfo([]byte("<ComicInfo><Publisher>Press</Publisher><Imprint>Label</Imprint><Teams>Team</Teams></ComicInfo>"))
	if err != nil || !slices.Equal(e.Publishers, []string{"Press"}) || !slices.Equal(e.Labels, []string{"Label"}) || !slices.Equal(e.Circles, []string{"Team"}) {
		t.Fatal(e, err)
	}
}

func TestNewWorkTagEvidenceAndLayoutWithdrawal(t *testing.T) {
	t.Parallel()
	db, err := Open(filepath.Join(t.TempDir(), "new.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO meta_state VALUES ('layouts','tag/title');
 INSERT INTO series VALUES ('s','library','Category/Series','Series');
 INSERT INTO books VALUES ('a','s','library','Category/Series/Demo.cbz','Demo',1,1,1);
 INSERT INTO work_meta(work_id,kind,comicinfo) VALUES ('a','book','{"publishers":["Press"],"publisherFields":true,"separateLabels":true}');`)
	if err != nil {
		t.Fatal(err)
	}
	layouts, err := metadata.ParseLayouts("tag/title")
	if err != nil {
		t.Fatal(err)
	}
	s := Store{DB: db, Layouts: layouts}
	ctx := context.Background()
	r := s.resolveBook("Category/Series/[Team (Writer)] Demo [Writer] [Team] [Series] [Press].cbz", nil)
	if err := s.inTx(ctx, func(tx *sql.Tx) error { return s.applyAuto(ctx, tx, "a", "book", r) }); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM library_groups").Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	if stats, err := migrateTagFields(db); err != nil || len(stats) != 0 {
		t.Fatal(stats, err)
	}
	s.Layouts = nil
	if err := s.PrepareMetadata(ctx); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT count(*) FROM group_members").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}
