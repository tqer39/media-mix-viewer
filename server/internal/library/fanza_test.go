package library

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

func TestFanzaMigration(t *testing.T) {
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
	if err != nil || stats != (fanzaStats{Works: 2, Numbers: 2, Detached: 3, Held: 1}) {
		t.Fatal(stats, err)
	}
	check(2, 4)
	db.Close()
	db = open()
	check(2, 4)
	s := &Store{DB: db}
	ctx := context.Background()
	exec("INSERT INTO tag_aliases(group_id,tag_kind,alias) VALUES ('z','content','old label')")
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
