package library

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"math"
	"time"

	"modernc.org/sqlite"
)

const frequencySchema = `
CREATE TABLE IF NOT EXISTS reading_sessions(
 owner TEXT NOT NULL, book TEXT NOT NULL, touched INTEGER NOT NULL, PRIMARY KEY(owner,book));
CREATE TABLE IF NOT EXISTS reading_pages(
 owner TEXT NOT NULL, book TEXT NOT NULL, page INTEGER NOT NULL, PRIMARY KEY(owner,book,page),
 FOREIGN KEY(owner,book) REFERENCES reading_sessions(owner,book) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS reading_frequency(
 owner TEXT NOT NULL,field TEXT NOT NULL,value TEXT NOT NULL,opens INTEGER NOT NULL,
 pages INTEGER NOT NULL,recent REAL NOT NULL,updated INTEGER NOT NULL,PRIMARY KEY(owner,field,value));
`

type Frequency struct {
	Opens  int     `json:"opens"`
	Pages  int     `json:"pages"`
	Recent float64 `json:"recent"`
}

func init() {
	sqlite.MustRegisterDeterministicScalarFunction("reading_decay", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		seconds, _ := args[0].(int64)
		return math.Exp2(-float64(max(seconds, 0)) / (30 * 86400)), nil
	})
}

// Restrict the source before expanding JSON or joining fallback fields.
// UNION deduplicates inherited names and tags on multiple segments.
const readingValues = `
WITH book AS (
 SELECT b.id,b.series_id,CASE WHEN json_valid(m.comicinfo) THEN m.comicinfo END info
 FROM visible_books b LEFT JOIN work_meta m ON m.work_id=b.id
 WHERE b.id=?1 AND b.root NOT IN (SELECT root FROM unavailable_roots)
), attributes(field,value) AS (
 SELECT 'tag',g.id FROM book b JOIN group_members m ON m.book_id=b.id JOIN library_groups g ON g.id=m.group_id WHERE g.kind='tag'
 UNION SELECT role,name FROM effective_people WHERE work_id=(SELECT id FROM book)
 UNION SELECT role,name FROM effective_people WHERE work_id=(SELECT series_id FROM book) AND source='manual'
 UNION SELECT role,name FROM effective_facets WHERE work_id=(SELECT id FROM book)
 UNION SELECT 'publisher',name FROM book_publishers WHERE work_id=(SELECT id FROM book)
 UNION SELECT 'publisher',name FROM tag_field_fallback WHERE work_id=(SELECT id FROM book) AND role='publisher'
 UNION SELECT 'series',COALESCE(NULLIF(NULLIF(COALESCE(NULLIF(sm.manual_title,''),NULLIF(sm.auto_title,''),public_name(s.title)),'/'),''),
 NULLIF(json_extract(b.info,'$.series'),''),f.name)
 FROM book b JOIN visible_series s ON s.id=b.series_id LEFT JOIN work_meta sm ON sm.work_id=s.id
 LEFT JOIN tag_field_fallback f ON f.work_id=b.id AND f.role='series' AND f.source='comicinfo'
 UNION SELECT 'fanza',number FROM work_fanza WHERE work_id=(SELECT id FROM book)
)
INSERT INTO reading_frequency(owner,field,value,opens,pages,recent,updated)
 SELECT ?2,field,value,?3,1,?3*10+1,?4 FROM attributes WHERE value NOT IN ('','/')
 ON CONFLICT(owner,field,value) DO UPDATE SET opens=opens+excluded.opens,pages=pages+1,
 recent=recent*reading_decay(?4-updated)+excluded.recent,updated=max(updated,?4)`

func recordReading(ctx context.Context, tx *sql.Tx, owner, id string, page int, now int64) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM reading_sessions WHERE owner=? AND book=? AND touched<=?", owner, id, now-1800)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO reading_sessions VALUES(?,?,?)", owner, id, now)
	if err != nil {
		return err
	}
	opened, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if opened == 0 {
		if _, err = tx.ExecContext(ctx, "UPDATE reading_sessions SET touched=max(touched,?) WHERE owner=? AND book=?", now, owner, id); err != nil {
			return err
		}
	}
	res, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO reading_pages VALUES(?,?,?)", owner, id, page)
	if err != nil {
		return err
	}
	if n, e := res.RowsAffected(); e != nil || n == 0 {
		return e
	}
	_, err = tx.ExecContext(ctx, readingValues, id, owner, opened, now)
	return err
}

func (s *Store) Frequencies(ctx context.Context, owner, field string, now time.Time) (map[string]Frequency, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT value,opens,pages,recent*reading_decay(?-updated)/10.0 FROM reading_frequency WHERE owner=? AND field=?", now.Unix(), owner, field)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Frequency{}
	for rows.Next() {
		var key string
		var f Frequency
		if err = rows.Scan(&key, &f.Opens, &f.Pages, &f.Recent); err != nil {
			return nil, err
		}
		out[key] = f
	}
	return out, rows.Err()
}

func (s *Store) ClearFrequency(ctx context.Context, owner string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, "DELETE FROM reading_sessions WHERE owner=?", owner); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM reading_frequency WHERE owner=?", owner); err != nil {
		return err
	}
	return tx.Commit()
}

// Leave session deduplication intact so a pending flush cannot restore the value.
func (s *Store) ForgetFrequency(ctx context.Context, owner, field, value string) error {
	if value == "" || (field != "tag" && field != "label" && field != "original" && facetSource(field) == "") {
		return ErrFilter
	}
	_, err := s.DB.ExecContext(ctx, "DELETE FROM reading_frequency WHERE owner=? AND field=? AND value=?", owner, field, value)
	return err
}
