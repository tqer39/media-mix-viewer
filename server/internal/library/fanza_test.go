package library

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

func TestFanzaExactLabels(t *testing.T) {
	t.Parallel()
	db, err := Open(filepath.Join(t.TempDir(), "labels.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, name := range []string{"D 20261221", "D_123456", "D 123456", "d_20261221", "d 20261221", "d_1234567", "d_12345", "d  123456", "ad_123456", "d_123456x", "d-123456", "d_12345678901234567890"} {
		if metadata.FanzaNumber(name) != "" {
			t.Fatal(name)
		}
		if _, err := db.Exec("INSERT INTO library_groups(id,kind,name) VALUES (?,'tag',?)", name, name); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO group_members(group_id,book_id,origin) VALUES (?,'demo','auto')", name); err != nil {
			t.Fatal(err)
		}
	}
	if stats, err := migrateFanza(db); err != nil || stats != (fanzaStats{}) {
		t.Fatal(stats, err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM group_members WHERE origin='auto'").Scan(&count); err != nil || count != 12 {
		t.Fatal(count, err)
	}
}

func TestFanzaReferencesAndDecisions(t *testing.T) {
	t.Parallel()
	db, err := Open(filepath.Join(t.TempDir(), "refs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO work_meta(work_id,kind) VALUES ('a','book');
INSERT INTO library_groups(id,kind,name) VALUES
('empty','tag','d_000000'),('prune','tag','d_000001'),('alias','tag','d_000002'),
('suppressed','tag','d_000003'),('linked','tag','d_000004'),('accepted','tag','d_000005'),
('decision','tag','d_000006'),('segment','tag','d_000007'),('manual','tag','d_000008'),
('legacy','tag','d_000009'),('confirmed','tag','d_000010'),('deleted','tag','d_000011');
INSERT INTO group_members(group_id,book_id,origin) SELECT id,'a','auto' FROM library_groups WHERE id<>'empty';
INSERT INTO group_members(group_id,book_id,segment_id,origin) VALUES ('segment','a','s','manual'),('manual','b','','manual');
INSERT INTO tag_aliases VALUES ('alias','content','another name');
INSERT INTO tag_suppressions VALUES ('b','suppressed');
INSERT INTO tag_links VALUES ('alias','linked','manual');
INSERT INTO auto_tag_suppressions VALUES ('b','d_000009');
INSERT INTO character_confirmed VALUES ('confirmed');
INSERT INTO deleted_tags VALUES ('content','d_000011');
INSERT INTO suggestions(id,kind,target,value,value_key,source,created_at,state) VALUES
('yes','add_tag','a','{"groupId":"accepted"}','yes','decision','','accepted'),
('no','add_tag','b','{"groupId":"decision"}','no','decision','','never');`)
	if err != nil {
		t.Fatal(err)
	}
	stats, err := migrateFanza(db)
	if err != nil || stats != (fanzaStats{Works: 1, Numbers: 11, Detached: 10, Accepted: 1}) {
		t.Fatal(stats, err)
	}
	if stats, err = migrateFanza(db); err != nil || stats != (fanzaStats{}) {
		t.Fatal(stats, err)
	}
	s := Store{DB: db}
	groups, err := s.Groups(context.Background(), "", true)
	if err != nil || len(groups) != 11 {
		t.Fatal(len(groups), err)
	}
	for _, g := range groups {
		if g.ID == "prune" {
			t.Fatal("orphan visible to admin")
		}
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM group_members WHERE (group_id='accepted' AND origin='suggestion') OR origin='manual'`).Scan(&count); err != nil || count != 3 {
		t.Fatal(count, err)
	}
}

func TestFanzaMigration(t *testing.T) {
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
	exec(`INSERT INTO work_meta(work_id,kind) VALUES ('a','book'),('b','book');
INSERT INTO library_groups(id,kind,name,tag_kind) VALUES
('x','tag','d_000012','content'),('y','tag','d 000012','content'),
('z','tag','d_123456','content'),('other','tag','d_123456x','content'),
('char','tag','d_000012','character');
INSERT INTO group_members(group_id,book_id,origin) VALUES
('x','a','auto'),('y','a','auto'),('z','a','auto'),('x','b','manual'),
('other','a','auto'),('char','a','auto'),('z','missing','auto');
CREATE TRIGGER block BEFORE DELETE ON group_members WHEN OLD.group_id='z'
BEGIN SELECT RAISE(ABORT,'failure'); END;`)
	check := func(n, m int) {
		var numbers, members int
		if err := db.QueryRow("SELECT (SELECT count(*) FROM work_fanza),(SELECT count(*) FROM group_members)").Scan(&numbers, &members); err != nil || numbers != n || members != m {
			t.Fatalf("numbers=%d members=%d err=%v", numbers, members, err)
		}
	}
	if _, err := migrateFanza(db); err == nil {
		t.Fatal("expected rollback")
	}
	check(0, 7)
	exec("DROP TRIGGER block")
	exec(`CREATE TRIGGER skip BEFORE INSERT ON work_fanza BEGIN SELECT RAISE(IGNORE); END;`)
	if _, err := migrateFanza(db); err == nil {
		t.Fatal("an ignored insert must not detach the tag")
	}
	check(0, 7)
	exec("DROP TRIGGER skip")
	stats, err := migrateFanza(db)
	if err != nil || stats != (fanzaStats{Works: 2, Numbers: 2, Detached: 3, Missing: 1}) {
		t.Fatal(stats, err)
	}
	check(2, 4)
	db.Close()
	db = open()
	check(2, 4)
	s := &Store{DB: db}
	ctx := context.Background()
	if err := s.PrepareMetadata(ctx); err != nil {
		t.Fatal(err)
	}
	check(2, 4) // manual, missing metadata, unclassified content and character
	exec("UPDATE meta_state SET value='different' WHERE key='layouts'")
	if err := s.PrepareMetadata(ctx); err != nil {
		t.Fatal(err)
	}
	check(2, 4)
	if err := s.inTx(ctx, func(tx *sql.Tx) error {
		return s.applyAuto(ctx, tx, "missing", "book", metadata.Resolved{})
	}); err != nil {
		t.Fatal(err)
	}
	check(2, 4)
	exec("INSERT INTO tag_aliases(group_id,tag_kind,alias) VALUES ('z','content','old label')")
	db.Close()
	db = open()
	s.DB = db
	check(3, 3)
	if err := s.inTx(ctx, func(tx *sql.Tx) error {
		return s.applyAuto(ctx, tx, "a", "book", s.resolveBook("Demo [old label].cbz", nil))
	}); err != nil {
		t.Fatal(err)
	}
	r := s.resolveBook("Demo [d_000012] (d 123456).cbz", &metadata.Extract{Tags: []string{"d 000012", "d_123456x", "ad_123456", "d-123456", "d 2"}})
	if len(r.Tags) != 4 || len(r.Suggested) != 0 {
		t.Fatal(r)
	}
	if err := s.inTx(ctx, func(tx *sql.Tx) error { return s.applyAuto(ctx, tx, "b", "book", r) }); err != nil {
		t.Fatal(err)
	}
	all, err := s.loadMeta(ctx, map[string]string{"a": "A", "b": "B"})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range all {
		if !slices.Equal(m.FanzaNumbers, []string{"d_000012", "d_123456"}) {
			t.Fatal(m)
		}
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM group_members WHERE book_id IN ('a','b') AND group_id IN ('x','y','z') AND origin='auto'").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	if err := db.QueryRow("SELECT count(*) FROM group_members WHERE book_id='b' AND group_id='x' AND origin='manual'").Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
}
