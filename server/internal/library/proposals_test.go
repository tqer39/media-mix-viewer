package library

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

func TestProposalPersistence(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "test.db")
	open := func() *Store {
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return &Store{DB: db}
	}
	s := open()
	exec := func(sql string) {
		t.Helper()
		if _, err := s.DB.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO series VALUES ('s','library','/','/');
 INSERT INTO books VALUES ('a','s','library','a.cbz','a',1,1,1);
 INSERT INTO work_meta(work_id,kind) VALUES ('a','book');
 INSERT INTO library_groups(id,kind,name) VALUES('g','tag','Writer'),('h','tag','Team');
 INSERT INTO group_members(group_id,book_id,origin) VALUES('g','a','auto'),('h','a','auto');
 INSERT INTO tag_field_review(group_id,book_id,role,reason) VALUES('g','a','unknown','no_evidence'),('h','a','unknown','no_evidence');`)
	review := func() ProposalReview {
		t.Helper()
		r, err := s.ReviewProposals(ctx, "a")
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	now := time.Now()
	propose := func(field, value string) ProposalReview {
		t.Helper()
		p := ProposalInput{Version: review().Version, Field: field, Value: value, URL: "https://example.org/work", Reason: "Edition verified", ObservedAt: now}
		if err := s.SubmitProposal(ctx, "a", p, now); err != nil {
			t.Fatal(field, err)
		}
		return review()
	}
	decide := func(r ProposalReview, g string) error {
		return s.DecideProposal(ctx, "a", r.Items[0].ID, r.Version, g, true, now)
	}
	r := propose("author", "Writer")
	exec(`CREATE TRIGGER fail BEFORE DELETE ON group_members BEGIN SELECT RAISE(IGNORE); END;`)
	if !errors.Is(decide(r, "g"), ErrProposalConflict) || len(review().Items) != 1 || len(review().Held) != 2 {
		t.Fatal("partial commit")
	}
	exec("DROP TRIGGER fail")
	if err := decide(r, ""); err != nil {
		t.Fatal(err)
	}
	r = propose("circle", "Team")
	exec("UPDATE work_meta SET manual_circles=1 WHERE work_id='a'")
	if !errors.Is(decide(r, "h"), ErrProposalConflict) || slices.Contains(review().Missing, "circle") {
		t.Fatal("manual empty overwritten")
	}
	exec("UPDATE work_meta SET manual_circles=0 WHERE work_id='a'")
	exec("UPDATE group_members SET origin='manual' WHERE group_id='h'")
	if !errors.Is(decide(r, "h"), ErrProposalConflict) {
		t.Fatal("manual tag detached")
	}
	if err := s.DecideProposal(ctx, "a", r.Items[0].ID, review().Version, "", false, now); err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct{ field, value string }{{"publisher", "Press"}, {"series", "Series"}, {"genre", "Drama"}, {"character", "Character"}, {"fanza", "d_000001"}} {
		r := propose(f.field, f.value)
		if values, err := s.Facets(ctx, f.field, f.value); err != nil || len(values) != 0 {
			t.Fatal("pending value leaked into filters", f.field, values, err)
		}
		if err := decide(r, ""); err != nil {
			t.Fatal(f.field, err)
		}
		if values, err := s.Facets(ctx, f.field, f.value); err != nil || len(values) != 1 || values[0].Books != 1 {
			t.Fatal("accepted value missing from filters", f.field, values, err)
		}
	}
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := storeComicInfo(ctx, tx, "a", "s", 1, 1, &metadata.Extract{}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	s.DB.Close()
	s = open()
	m, err := s.WorkMetadata(ctx, "a")
	if err != nil || len(m.Authors) != 1 || len(m.Genres) != 1 || len(m.Characters) != 1 || len(m.Publishers) != 1 || m.PublicationSeries != "Series" || len(m.FanzaNumbers) != 1 || len(review().Held) != 1 {
		t.Fatalf("after restart: %+v %v %+v", m, err, review())
	}
}

func TestProposalEvidence(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"http://example.org", "https://www.example.org/作品", "https://example.org/", "https://example.org/%25"} {
		if !validEvidence(raw) {
			t.Errorf("rejected %q", raw)
		}
	}
	for _, raw := range []string{
		"https://example.org/%", "https://example.org/%zz", "https://example.org/%2",
		"https://example：bad.org/item", "https://-a.example.org", "https://a..org", "https://a_.org",
		"https://xn--a.org", "https://example.org:", "https://example.org:443", "https://example.org/a b",
		"javascript:alert(1)", "ftp://example.org", "https://example.org/\\evil", "https://example.org/?",
		"https://user@example.org", "https://localhost", "https://127.0.0.1", "https://[::1]",
		"https://example.org/?key=private", "https://example.org/#private", "https://host.internal",
	} {
		if validEvidence(raw) {
			t.Errorf("accepted %q", raw)
		}
	}
}
