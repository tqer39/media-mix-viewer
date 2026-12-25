package library

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

// Evidence stays private. The unique key deliberately excludes the source URL:
// another search engine must not revive an explicitly dismissed value.
const proposalSchema = `
CREATE TABLE IF NOT EXISTS metadata_proposals(
 id TEXT PRIMARY KEY,work_id TEXT NOT NULL,field TEXT NOT NULL,value TEXT NOT NULL,
 comparison TEXT NOT NULL,identity TEXT NOT NULL,source TEXT NOT NULL CHECK(source='agent'),
 url TEXT NOT NULL,observed_at TEXT NOT NULL,reason TEXT NOT NULL,created_at TEXT NOT NULL,
 status TEXT NOT NULL CHECK(status IN ('pending','rejected','accepted','stale')),
 decided_at TEXT,detached_group TEXT,UNIQUE(work_id,field,comparison)
);
CREATE INDEX IF NOT EXISTS metadata_by_status ON metadata_proposals(work_id,status,field);
CREATE TABLE IF NOT EXISTS metadata_review_versions(
 work_id TEXT PRIMARY KEY,revision INTEGER NOT NULL
);
CREATE TRIGGER IF NOT EXISTS metadata_review_removed AFTER DELETE ON tag_field_review
BEGIN
 INSERT INTO metadata_review_versions VALUES(OLD.book_id,1)
 ON CONFLICT(work_id) DO UPDATE SET revision=revision+1;
END;
CREATE TRIGGER IF NOT EXISTS metadata_review_changed AFTER UPDATE ON tag_field_review
BEGIN
 INSERT INTO metadata_review_versions VALUES(OLD.book_id,1)
 ON CONFLICT(work_id) DO UPDATE SET revision=revision+1;
END;
`

var ErrProposalConflict = errors.New("metadata proposal conflict")

type ProposalInput struct {
	Field      string    `json:"field"`
	Value      string    `json:"value"`
	URL        string    `json:"url"`
	Reason     string    `json:"reason"`
	ObservedAt time.Time `json:"observedAt"`
	Version    string    `json:"version"`
}
type Proposal struct {
	EvidenceValid bool   `json:"evidenceValid"`
	ID            string `json:"id"`
	Field         string `json:"field"`
	Value         string `json:"value"`
	URL           string `json:"url"`
	Reason        string `json:"reason"`
	ObservedAt    string `json:"observedAt"`
	Source        string `json:"source"`
}
type HeldLink struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type ProposalReview struct {
	Version      string     `json:"version"`
	Missing      []string   `json:"missing"`
	Held         []HeldLink `json:"held"`
	Items        []Proposal `json:"items"`
	SingleNumber bool       `json:"-"`
	identity     string
}

func digest(parts ...any) string {
	b, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

const workFingerprint = `json_array(b.id,b.size,b.mtime_ns,b.page_count,b.series_id,w.manual_title,w.auto_title,w.comic_stamp)`

// keepProposals runs a change of a book's automatic values without making its
// undecided proposals look as if the book had been replaced: they stay for a
// person to decide. A replaced file changes the books row outside of change,
// so its proposals no longer match before either and stay withdrawn.
func keepProposals(ctx context.Context, tx *sql.Tx, book string, change func() error) error {
	fingerprint := func() (string, error) {
		var stamp string
		err := tx.QueryRowContext(ctx, `SELECT `+workFingerprint+` FROM books b JOIN work_meta w ON w.work_id=b.id AND w.kind='book'
 WHERE b.id=? AND EXISTS(SELECT 1 FROM metadata_proposals WHERE work_id=b.id AND status='pending')`, book).Scan(&stamp)
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return stamp, err
	}
	before, err := fingerprint()
	if err != nil {
		return err
	}
	if err := change(); err != nil || before == "" {
		return err
	}
	after, err := fingerprint()
	if err != nil || after == before {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE metadata_proposals SET identity=? WHERE work_id=? AND status='pending' AND identity=?`, digest(after), book, digest(before))
	return err
}

// One visible book only. Never use a path, a filename or an inferred title as
// an outbound search term. The work fingerprint detects replacement in place.
func proposalState(ctx context.Context, tx *sql.Tx, id string) (ProposalReview, error) {
	r := ProposalReview{Missing: []string{}, Held: []HeldLink{}, Items: []Proposal{}}
	var stamp string
	var revision int64
	err := tx.QueryRowContext(ctx, `SELECT `+workFingerprint+`,
 COALESCE((SELECT revision FROM metadata_review_versions WHERE work_id=b.id),0)
 FROM visible_books b JOIN work_meta w ON w.work_id=b.id AND w.kind='book'
 WHERE b.id=? AND b.root NOT IN (SELECT root FROM unavailable_roots)`, id).Scan(&stamp, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	r.identity = digest(stamp)
	e, err := loadTagEvidence(ctx, tx, id)
	if err != nil {
		return r, err
	}
	if e.invalid || e.missing {
		return r, ErrProposalConflict
	}
	var numbers int
	var genre, character, content, series, publisher bool
	err = tx.QueryRowContext(ctx, `SELECT
 (SELECT COUNT(*) FROM work_fanza WHERE work_id=?1),
 EXISTS(SELECT 1 FROM effective_facets WHERE work_id=?1 AND role='genre'),
 EXISTS(SELECT 1 FROM effective_facets WHERE work_id=?1 AND role='character'),
 EXISTS(SELECT 1 FROM group_members m JOIN library_groups g ON m.group_id=g.id
 LEFT JOIN tag_field_review r USING(group_id,book_id,segment_id)
 WHERE m.book_id=?1 AND m.segment_id='' AND g.kind='tag' AND g.tag_kind='content'
 AND (m.origin='manual' OR r.group_id IS NULL))
 OR EXISTS(SELECT 1 FROM tag_suppressions s JOIN library_groups g ON g.id=s.group_id WHERE s.work_id=?1 AND g.tag_kind='content')
 OR EXISTS(SELECT 1 FROM auto_tag_suppressions WHERE work_id=?1),
 EXISTS(SELECT 1 FROM tag_field_fallback WHERE work_id=?1 AND role='series'),
 EXISTS(SELECT 1 FROM tag_field_fallback WHERE work_id=?1 AND role='publisher')`, id).Scan(&numbers, &genre, &character, &content, &series, &publisher)
	if err != nil {
		return r, err
	}
	r.SingleNumber = numbers == 1
	for _, f := range []struct {
		name   string
		filled bool
	}{
		{"author", e.manualAuthor || len(e.people["author"]) > 0 || len(e.comic.Authors) > 0},
		{"circle", e.manualCircle || len(e.people["circle"]) > 0 || len(e.comic.Circles) > 0},
		{"series", series || e.series != "" || e.comic.Series != ""}, {"publisher", publisher || len(e.comic.Publishers) > 0},
		{"genre", genre}, {"character", character}, {"fanza", numbers > 0}, {"content", content},
	} {
		if !f.filled {
			r.Missing = append(r.Missing, f.name)
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT g.id,g.name FROM group_members m JOIN library_groups g ON g.id=m.group_id
 JOIN tag_field_review r USING(group_id,book_id,segment_id)
 WHERE m.book_id=? AND m.segment_id='' AND m.origin='auto' AND g.kind='tag' AND g.tag_kind='content'
 AND r.role='unknown' AND r.reason='no_evidence' AND NOT EXISTS(SELECT 1 FROM tag_aliases WHERE group_id=g.id)
 ORDER BY g.id`, id)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var link HeldLink
		if err := rows.Scan(&link.ID, &link.Name); err != nil {
			return r, err
		}
		r.Held = append(r.Held, link)
	}
	if err := rows.Err(); err != nil {
		return r, err
	}
	r.Version = digest(r.identity, r.Missing, r.Held, revision)
	return r, nil
}

func (s *Store) ReviewProposals(ctx context.Context, id string) (ProposalReview, error) {
	var r ProposalReview
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		return readReview(ctx, tx, id, &r)
	})
	return r, err
}

func readReview(ctx context.Context, tx *sql.Tx, id string, r *ProposalReview) error {
	var err error
	*r, err = proposalState(ctx, tx, id)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,field,value,url,reason,observed_at,source FROM metadata_proposals
 WHERE work_id=? AND status='pending' AND identity=? ORDER BY created_at,id`, id, r.identity)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var p Proposal
		if err := rows.Scan(&p.ID, &p.Field, &p.Value, &p.URL, &p.Reason, &p.ObservedAt, &p.Source); err != nil {
			return err
		}
		if slices.Contains(r.Missing, p.Field) {
			p.EvidenceValid = validEvidence(p.URL)
			r.Items = append(r.Items, p)
			r.Missing = slices.DeleteFunc(r.Missing, func(f string) bool { return f == p.Field })
		}
	}
	return rows.Err()
}

func validEvidence(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil ||
		len(raw) > 1024 || strings.ContainsAny(raw, "\\?#") ||
		strings.IndexFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return false
	}
	// net/url accepts Unicode separators that browsers map to delimiters.
	// Keep the authority to plain ASCII DNS labels, without ports or IDNA.
	if strings.IndexFunc(u.Host, func(r rune) bool { return r > unicode.MaxASCII }) >= 0 ||
		!sourceHost(u.Host) || strings.HasSuffix(u.Host, ".") || !strings.Contains(u.Host, ".") {
		return false
	}
	host := strings.ToLower(u.Host)
	if strings.Contains("."+host, ".xn--") {
		return false
	}
	for _, suffix := range []string{".local", ".localhost", ".internal", ".lan", ".home.arpa"} {
		if strings.HasSuffix(host, suffix) {
			return false
		}
	}
	last := host[strings.LastIndex(host, ".")+1:]
	return len(last) >= 2 && strings.IndexFunc(last, func(c rune) bool { return c < 'a' || c > 'z' }) < 0
}

func (s *Store) SubmitProposal(ctx context.Context, id string, p ProposalInput, now time.Time) error {
	p.Value = metadata.Clean(p.Value)
	p.Reason = strings.TrimSpace(p.Reason)
	if p.Field == "fanza" {
		p.Value = metadata.FanzaNumber(p.Value)
	}
	if p.Value == "" || len([]rune(p.Value)) > metadata.MaxName || p.Reason == "" || len([]rune(p.Reason)) > 400 ||
		strings.IndexFunc(p.Reason, unicode.IsControl) >= 0 || !validEvidence(p.URL) || p.ObservedAt.After(now.Add(time.Minute)) || p.ObservedAt.Before(now.Add(-20*time.Minute)) ||
		(p.Field == "content" && metadata.FanzaNumber(p.Value) != "") {
		return ErrInvalidMeta
	}
	return s.inTx(ctx, func(tx *sql.Tx) error {
		r, err := proposalState(ctx, tx, id)
		if err != nil {
			return err
		}
		if r.Version != p.Version || !slices.Contains(r.Missing, p.Field) {
			return ErrProposalConflict
		}
		if _, err := tx.ExecContext(ctx, `UPDATE metadata_proposals SET status='stale' WHERE work_id=? AND status='pending' AND identity<>?`, id, r.identity); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO metadata_proposals(id,work_id,field,value,comparison,identity,source,url,observed_at,reason,created_at,status)
 SELECT ?,?,?,?,?,?,'agent',?,?,?,?,'pending' WHERE NOT EXISTS(
 SELECT 1 FROM metadata_proposals WHERE work_id=? AND field=? AND status='pending')
 ON CONFLICT(work_id,field,comparison) DO UPDATE SET id=excluded.id,identity=excluded.identity,url=excluded.url,
 observed_at=excluded.observed_at,reason=excluded.reason,created_at=excluded.created_at,status='pending' WHERE status='stale'`,
			newSegmentID(), id, p.Field, p.Value, strings.ToLower(p.Value), r.identity, p.URL, p.ObservedAt.UTC().Format(time.RFC3339), p.Reason, now.UTC().Format(time.RFC3339), id, p.Field)
		return proposalChanged(res, err)
	})
}
func proposalChanged(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrProposalConflict
	}
	return nil
}

func (s *Store) DecideProposal(ctx context.Context, work, id, version, group string, accept bool, now time.Time) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		r, err := proposalState(ctx, tx, work)
		if err != nil {
			return err
		}
		if r.Version != version {
			return ErrProposalConflict
		}
		var field, value, evidence string
		err = tx.QueryRowContext(ctx, `SELECT field,value,url FROM metadata_proposals WHERE work_id=? AND id=? AND status='pending' AND identity=?`, work, id, r.identity).Scan(&field, &value, &evidence)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrProposalConflict
		}
		if err != nil {
			return err
		}
		if !slices.Contains(r.Missing, field) {
			return ErrProposalConflict
		}
		status := "rejected"
		if !accept && group != "" {
			return ErrInvalidMeta
		}
		if accept {
			if !validEvidence(evidence) {
				return ErrInvalidMeta
			}
			if err := saveProposal(ctx, tx, work, field, value); err != nil {
				return err
			}
			after, err := proposalState(ctx, tx, work)
			if err != nil {
				return err
			}
			if slices.Contains(after.Missing, field) {
				return ErrProposalConflict
			}
			if group != "" {
				if field == "content" || field == "fanza" || !slices.Contains(r.Held, HeldLink{ID: group, Name: value}) {
					return ErrProposalConflict
				}
				if err := proposalChanged(tx.ExecContext(ctx, `DELETE FROM group_members WHERE book_id=? AND group_id=? AND segment_id='' AND origin='auto'
 AND EXISTS(SELECT 1 FROM tag_field_review r WHERE r.book_id=group_members.book_id AND r.group_id=group_members.group_id
 AND r.segment_id='' AND r.role='unknown' AND r.reason='no_evidence')`, work, group)); err != nil {
					return err
				}
				if err := proposalChanged(tx.ExecContext(ctx, `INSERT INTO tag_suppressions(work_id,group_id) SELECT ?,? WHERE NOT EXISTS(
 SELECT 1 FROM tag_field_review WHERE book_id=? AND group_id=? AND segment_id='')`, work, group, work, group)); err != nil {
					return err
				}
			}
			status = "accepted"
		}
		return proposalChanged(tx.ExecContext(ctx, `UPDATE metadata_proposals SET status=?,decided_at=?,detached_group=NULLIF(?,'') WHERE id=? AND status='pending'`, status, now.UTC().Format(time.RFC3339), group, id))
	})
}

func saveProposal(ctx context.Context, tx *sql.Tx, id, field, value string) error {
	switch field {
	case "author", "circle":
		if err := proposalChanged(tx.ExecContext(ctx, `INSERT INTO work_people(work_id,role,manual,name,source,position) VALUES(?,?,1,?,'manual',0)`, id, field, value)); err != nil {
			return err
		}
		if err := proposalChanged(tx.ExecContext(ctx, `UPDATE work_meta SET manual_authors=manual_authors OR ?='author',manual_circles=manual_circles OR ?='circle' WHERE work_id=?`, field, field, id)); err != nil {
			return err
		}
		var saved bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM effective_people WHERE work_id=? AND role=? AND name=?)`, id, field, value).Scan(&saved); err != nil {
			return err
		}
		if !saved {
			return ErrProposalConflict
		}
		_, err := tx.ExecContext(ctx, `UPDATE work_meta SET version='' WHERE work_id=(SELECT series_id FROM books WHERE id=?)`, id)
		return err
	case "fanza":
		_, err := saveFanza(ctx, tx, id, value)
		return err
	case "genre", "character":
		return proposalChanged(tx.ExecContext(ctx, `INSERT INTO work_facets(work_id,role,name,position) VALUES(?,?,?,0)`, id, field, value))
	case "publisher", "series":
		return proposalChanged(tx.ExecContext(ctx, `INSERT INTO metadata_publication(work_id,role,name) VALUES(?,?,?)`, id, field, value))
	case "content":
		group, err := findTag(ctx, tx, "content", value)
		if err != nil {
			return err
		}
		if group == "" {
			group = newSegmentID()
			if err := proposalChanged(tx.ExecContext(ctx, `INSERT INTO library_groups(id,kind,name,tag_kind) SELECT ?,'tag',?,'content'
 WHERE NOT EXISTS(SELECT 1 FROM deleted_tags WHERE tag_kind='content' AND name=?)`, group, value, value)); err != nil {
				return err
			}
		}
		return proposalChanged(tx.ExecContext(ctx, `INSERT INTO group_members(group_id,book_id,origin)
 SELECT ?,?,'manual' WHERE NOT EXISTS(SELECT 1 FROM group_members WHERE group_id=? AND book_id=? AND segment_id='')
 AND EXISTS(SELECT 1 FROM library_groups WHERE id=? AND name=?)`, group, id, group, id, group, value))
	}
	return ErrInvalidMeta
}
