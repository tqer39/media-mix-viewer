package library

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

func reopenFieldDB(t *testing.T, s *Store, file string) {
	t.Helper()
	if s.DB != nil {
		s.DB.Close()
	}
	if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
		s.DB = empty.New(t, file)
		return
	}
	db, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s.DB = db
}

func TestWithdrawTagWithoutMetadata(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "dummy.db")
	s := &Store{}
	reopenFieldDB(t, s, file)
	_, err := s.DB.Exec(`INSERT INTO meta_state VALUES ('layouts','tag/title');
 INSERT INTO series VALUES ('s','library','Category/Series','Series');
 INSERT INTO books VALUES ('a','s','library','Category/Series/2.cbz','2',1,1,1);
 INSERT INTO library_groups(id,kind,name) VALUES ('g','tag','Category');
 INSERT INTO group_members(group_id,book_id,origin) VALUES ('g','a','auto');`)
	if err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		groups, err := s.Groups(ctx, "content", false)
		if err != nil || len(groups) != 0 {
			t.Fatal("viewer groups", groups, err)
		}
		found, err := s.searchBooksAll(ctx, Filter{Q: "Category", Target: "tag"})
		if err != nil || len(found) != 0 {
			t.Fatal("search", len(found), err)
		}
		members, err := s.Memberships(ctx, "a")
		if err != nil || len(members) != 0 {
			t.Fatal("detail", members, err)
		}
		var n int
		if err := s.DB.QueryRow("SELECT sum(links) FROM private_tag_review WHERE name='Category'").Scan(&n); err != nil || n != 1 {
			t.Fatal("private record", n, err)
		}
	}
	for range 2 {
		reopenFieldDB(t, s, file)
		if err := s.PrepareMetadata(ctx); err != nil {
			t.Fatal(err)
		}
		check()
		refresh(t, s)
		check()
	}
}

func TestTagFieldsRespectNewComicInfo(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	file := filepath.Join(dir, "dummy.db")
	s := &Store{Root: filepath.Join(dir, "lib")}
	reopenFieldDB(t, s, file)
	const rel = "Series/2.cbz"
	archive := filepath.Join(s.Root, filepath.FromSlash(rel))
	write := func(xml string, offset time.Duration) {
		t.Helper()
		comicInfoCBZ(t, archive, xml)
		touch(t, archive, offset)
		scan(t, s)
		refresh(t, s)
	}
	write("<ComicInfo><Writer>Writer</Writer><Teams>Team</Teams><Publisher>Press</Publisher></ComicInfo>", time.Hour)
	b := bookByPath(t, s, rel)
	if _, err := s.DB.Exec(`INSERT INTO library_groups(id,kind,name) VALUES ('a','tag','Writer'),('c','tag','Team'),('p','tag','Press'),('f','tag','d_000123');
 INSERT INTO group_members(group_id,book_id,origin) SELECT id,?,'auto' FROM library_groups`, b.ID); err != nil {
		t.Fatal(err)
	}
	reopenFieldDB(t, s, file)
	check := func(authors, circles, publishers []string) {
		t.Helper()
		m := bookByPath(t, s, rel).Meta
		if !slices.Equal(names(m.Authors), authors) || !slices.Equal(names(m.Circles), circles) || !slices.Equal(m.Publishers, publishers) || !slices.Equal(m.FanzaNumbers, []string{"d_000123"}) {
			t.Fatal(m)
		}
	}
	check([]string{"Writer:comicinfo"}, []string{"Team:comicinfo"}, []string{"Press"})
	if err := s.inTx(ctx, func(tx *sql.Tx) error { return storeComicInfo(ctx, tx, b.ID, b.SeriesID, 1, 2, unreadComic) }); err != nil {
		t.Fatal(err)
	}
	refresh(t, s)
	check([]string{"Writer:comicinfo"}, []string{"Team:comicinfo"}, []string{"Press"})
	write("<ComicInfo><Writer>", 90*time.Minute)
	check([]string{"Writer:comicinfo"}, []string{"Team:comicinfo"}, []string{"Press"})
	for i, broken := range []string{"<ComicInfo><Writer></ComicInfo>", "<unrelated/>", "<ComicInfo/><extra/>"} {
		write(broken, time.Duration(95+i)*time.Minute)
		reopenFieldDB(t, s, file)
		refresh(t, s)
		check([]string{"Writer:comicinfo"}, []string{"Team:comicinfo"}, []string{"Press"})
	}
	write("<ComicInfo><Writer>Corrected</Writer></ComicInfo>", 2*time.Hour)
	check([]string{"Corrected:comicinfo"}, nil, nil)
	reopenFieldDB(t, s, file)
	refresh(t, s)
	check([]string{"Corrected:comicinfo"}, nil, nil)
	write("<ComicInfo/>", 3*time.Hour)
	check(nil, nil, nil)
	if _, err := s.EditMetadata(ctx, b.ID, MetaEdit{Authors: &[]string{"Manual"}}); err != nil {
		t.Fatal(err)
	}
	write("<ComicInfo><Writer>New</Writer><Teams>Current</Teams></ComicInfo>", 4*time.Hour)
	check([]string{"Manual:manual"}, []string{"Current:comicinfo"}, nil)
	if _, err := s.EditMetadata(ctx, b.ID, MetaEdit{ResetAuthors: true}); err != nil {
		t.Fatal(err)
	}
	check([]string{"New:comicinfo"}, []string{"Current:comicinfo"}, nil)
	reopenFieldDB(t, s, file)
	refresh(t, s)
	check([]string{"New:comicinfo"}, []string{"Current:comicinfo"}, nil)
	testcbz.Write(t, archive, testcbz.Mixed()[:1])
	touch(t, archive, 5*time.Hour)
	scan(t, s)
	refresh(t, s)
	check(nil, nil, nil)
}
