package library

import (
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Exercise the previous CHECK, a combined cache, an already detached
// publisher and both kinds of original candidates, using only dummy data.
func TestPublicationUpgrade(t *testing.T) {
	file := filepath.Join(t.TempDir(), "dummy.db")
	s := &Store{}
	reopenFieldDB(t, s, file)
	exec := func(q string) {
		t.Helper()
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	count := func(q string, want int) {
		t.Helper()
		var got int
		if err := s.DB.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: %d want %d: %v", q, got, want, err)
		}
	}
	exec(`DELETE FROM meta_state WHERE key='publication_v1';
 DROP VIEW work_labels; DROP VIEW visible_facets; DROP TABLE work_facets;
 CREATE TABLE work_facets(work_id TEXT, role TEXT CHECK(role IN ('genre','character')),name TEXT,position INTEGER,PRIMARY KEY(work_id,role,name));
 INSERT INTO work_facets VALUES('a','genre','Demo',0);
 INSERT INTO series VALUES('s','library','Collection','Collection');
 INSERT INTO books VALUES('a','s','library','Collection/[Writer] 【Line】 Story (Source).cbz','Story',1,1,1),
 ('b','s','library','Collection/[Writer] 【Legacy】 Story (Story).cbz','Story',1,1,1),
 ('c','s','library','Collection/[Writer] Story (Collection).cbz','Story',1,1,1);
 INSERT INTO work_meta(work_id,kind,comicinfo) VALUES
 ('a','book','{"publisherFields":true,"separateLabels":true,"publishers":["Press"],"labels":["Line"]}'),('b','book','{"publisherFields":true,"publishers":["Legacy"]}'),('c','book',NULL);
 INSERT INTO work_tag_moves VALUES('a','publisher','Line','comicinfo',1);
 INSERT INTO library_groups(id,kind,name,tag_kind) VALUES ('o','tag','Source','original'),('t','tag','Story','original'),('s','tag','Collection','original'),('u','tag','Unknown','original');
 INSERT INTO group_members(group_id,book_id,origin) VALUES ('o','a','auto'),('t','b','auto'),('s','c','auto'),('u','a','auto');
 CREATE TRIGGER fail BEFORE DELETE ON group_members BEGIN SELECT RAISE(ABORT,'dummy'); END;`)
	if _, err := migrateTagFields(s.DB); err == nil {
		t.Fatal("expected rollback")
	}
	count("SELECT count(*) FROM meta_state WHERE key='publication_v1'", 0)
	count("SELECT count(*) FROM work_tag_moves WHERE role='publisher'", 1)
	count("SELECT count(*) FROM work_facets", 1)
	exec("DROP TRIGGER fail")
	reopenFieldDB(t, s, file)
	for range 2 {
		count("SELECT count(*) FROM work_facets", 3)
		count("SELECT count(*) FROM work_tag_moves WHERE role='label'", 1)
		count("SELECT count(*) FROM group_members", 3)
		count("SELECT sum(links) FROM private_tag_review WHERE reason='title_or_series'", 2)
		count("SELECT sum(links) FROM private_tag_review WHERE reason='legacy_publisher_or_label'", 1)
		count("SELECT sum(links) FROM private_tag_review WHERE reason='no_evidence'", 1)
		got, err := s.searchBooksAll(t.Context(), Filter{Exact: map[string][]string{"original": {"Source"}, "label": {"Line"}}})
		if err != nil || len(got) != 1 || !slices.Equal(got[0].Meta.Publishers, []string{"Press"}) {
			t.Fatal(got, err)
		}
		stats, err := migrateTagFields(s.DB)
		if err != nil || stats["label"].Added != 0 || stats["original"].Added != 0 {
			t.Fatal(stats, err)
		}
		reopenFieldDB(t, s, file)
	}
}

func TestPublicationCollection(t *testing.T) {
	s, root := metaSetup(t)
	const rel = "[Writer] Story (Source) [Line].cbz"
	file := filepath.Join(root, rel)
	comicInfoCBZ(t, file, "<ComicInfo><Publisher>Press</Publisher><Imprint>Line</Imprint></ComicInfo>")
	touch(t, file, time.Hour)
	scan(t, s)
	refresh(t, s)
	book := bookByPath(t, s, rel)
	if !slices.Equal(book.Meta.Labels, []string{"Line"}) || !slices.Equal(book.Meta.Originals, []string{"Source"}) || len(kindsOf(t, s, book.ID)) != 0 {
		t.Fatal(book.Meta, kindsOf(t, s, book.ID))
	}
	var parent string
	if err := s.DB.QueryRow("SELECT publisher FROM work_labels WHERE work_id=?", book.ID).Scan(&parent); err != nil || parent != "Press" {
		t.Fatal(parent, err)
	}
	for _, role := range []string{"label", "original"} {
		got, err := s.Facets(t.Context(), role, "")
		if err != nil || len(got) != 1 || got[0].Books != 1 {
			t.Fatal(got, err)
		}
	}
}

func TestAmbiguousPublicationTagsStayAttached(t *testing.T) {
	for _, tc := range []struct{ file, kind, name string }{
		{"【総集編】Story", "content", "総集編"},
		{"[Writer] 【特装版】 Story", "content", "特装版"},
		{"Story 【電子版】", "content", "電子版"},
		{"【Line】Story", "content", "Line"},
		{"[Writer] Story (story)", "original", "story"},
		{"[Writer] Story (Ｓ ｔｏｒｙ)", "original", "S tory"},
		{"[Writer] Story (【sToRy】)", "original", "【sToRy】"},
		{"[Writer] Story (col-lection)", "original", "col-lection"},
		{"[Writer] Story (オリジナル)", "original", "オリジナル"},
		{"[Writer] Story (漫画)", "original", "漫画"},
		{"[Writer] Story (総集編)", "original", "総集編"},
		{"[Writer] Story (特装版)", "original", "特装版"},
		{"[Writer] Story (電子版)", "original", "電子版"},
		{"[Writer] Story (★★)", "original", "★★"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "dummy.db")
			s := &Store{}
			reopenFieldDB(t, s, file)
			must := func(q string, args ...any) {
				t.Helper()
				if _, err := s.DB.Exec(q, args...); err != nil {
					t.Fatal(err)
				}
			}
			must("INSERT INTO series VALUES('s','library','Collection','Collection')")
			must("INSERT INTO books VALUES('a','s','library',?,'Story',1,1,1)", "Collection/"+tc.file+".cbz")
			must("INSERT INTO work_meta(work_id,kind) VALUES('a','book')")
			must("INSERT INTO library_groups(id,kind,name,tag_kind) VALUES('g','tag',?,?)", tc.name, tc.kind)
			must("INSERT INTO group_members(group_id,book_id,origin) VALUES('g','a','auto')")
			for range 2 {
				reopenFieldDB(t, s, file)
				var held, fields int
				if err := s.DB.QueryRow("SELECT (SELECT count(*) FROM tag_field_review JOIN group_members USING(group_id,book_id,segment_id) WHERE group_id='g'),(SELECT count(*) FROM work_facets)").Scan(&held, &fields); err != nil || held != 1 || fields != 0 {
					t.Fatalf("held=%d fields=%d err=%v", held, fields, err)
				}
			}
		})
	}
}
