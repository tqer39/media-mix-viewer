package library

import (
	"path/filepath"
	"testing"
	"time"
)

func TestFrequency(t *testing.T) {
	t.Parallel()
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Store{DB: db}
	_, err = db.Exec(`INSERT INTO series VALUES ('s','library','folder','Demo');
 INSERT INTO books VALUES ('a','s','library','demo.cbz','demo',1,1,3);
 INSERT INTO work_facets VALUES ('a','genre','Demo',0);
 INSERT INTO library_groups VALUES ('t','tag','Demo','content');
 INSERT INTO group_members(group_id,book_id) VALUES('t','a')`)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	now := time.Unix(100, 0)
	save := func(page int) {
		t.Helper()
		if _, err := s.SaveReading(ctx, "a", page, false, now, "reader"); err != nil {
			t.Fatal(err)
		}
	}
	save(0)
	save(1)
	save(0)
	check := func(owner, field, key string, opens, pages int, score float64) {
		t.Helper()
		m, err := s.Frequencies(ctx, owner, field, now)
		if err != nil {
			t.Fatal(err)
		}
		v := m[key]
		if v.Opens != opens || v.Pages != pages || v.Recent != score {
			t.Fatalf("%s: %+v", field, v)
		}
	}
	check("reader", "genre", "Demo", 1, 2, 1.2)
	check("admin", "tag", "t", 0, 0, 0)
	if _, err = db.Exec("INSERT INTO work_facets VALUES ('a','genre','AAA',1)"); err != nil {
		t.Fatal(err)
	}
	for _, rank := range []string{"recent", "total"} {
		values, err := s.ReaderFacets(ctx, "genre", "", Window{Limit: 1}, "reader", rank, now.Unix())
		if err != nil || len(values) != 1 || values[0].Name != "Demo" || values[0].Frequency == nil {
			t.Fatalf("rank %s: %+v %v", rank, values, err)
		}
	}
	now = now.Add(30 * 24 * time.Hour)
	check("reader", "tag", "t", 1, 2, 0.6)
	save(0)
	check("reader", "tag", "t", 2, 3, 1.7)
	if err := s.ClearFrequency(ctx, "reader"); err != nil {
		t.Fatal(err)
	}
	check("reader", "tag", "t", 0, 0, 0)
}

func TestGuideRacingWithReading(t *testing.T) {
	t.Parallel()
	db, err := Open(filepath.Join(t.TempDir(), "race.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Store{DB: db}
	_, err = db.Exec(`INSERT INTO series VALUES ('s','library','folder','Demo');
 INSERT INTO books VALUES ('a','s','library','demo.cbz','demo',1,1,3)`)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	now := time.Unix(100, 0)
	start := make(chan struct{})
	results := make(chan error, 2)
	go func() { <-start; _, err := s.QueueGuide(ctx, "a", now.Add(time.Hour)); results <- err }()
	go func() { <-start; _, err := s.SaveReading(ctx, "a", 2, true, now, "reader"); results <- err }()
	close(start)
	for range 2 {
		if e := <-results; e != nil {
			t.Fatal(e)
		}
	}
	var p Progress
	if err = db.QueryRow("SELECT page,completed,updated_at FROM progress WHERE book_id='a'").Scan(&p.Page, &p.Completed, &p.UpdatedAt); err != nil {
		t.Fatal(err)
	}
	if p.Page != 2 || !p.Completed || p.UpdatedAt != now.UTC().Format(time.RFC3339) {
		t.Fatalf("lost completed position: %+v", p)
	}
}
