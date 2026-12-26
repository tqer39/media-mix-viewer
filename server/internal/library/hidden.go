package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Hiding takes volumes out of every list and screen, for administrators too.
// It only writes to the database: files, progress, tags, collections and links
// stay, so that restoring brings back all of it. Rows of hidden_books outlive
// their book like progress does, and an earlier version, which does not know the
// table, still reads through the view.
const hiddenSchema = `
CREATE TABLE IF NOT EXISTS hidden_books (
 book_id TEXT PRIMARY KEY, batch TEXT NOT NULL, hidden_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS hidden_batch ON hidden_books(batch);
DROP VIEW IF EXISTS visible_books;
CREATE VIEW visible_books AS
 SELECT * FROM books WHERE root IN (SELECT id FROM mounts WHERE configured AND enabled)
 AND id NOT IN (SELECT book_id FROM hidden_books);`

// notHidden is for queries on books b that cannot use visible_books.
const notHidden = ` AND b.id NOT IN (SELECT book_id FROM hidden_books)`

// ErrHideEditing means that the choice has a book whose page edit has not ended.
var ErrHideEditing = errors.New("a chosen book has an unfinished page edit; nothing was hidden")

// HidePreview is what hiding a choice would do.
type HidePreview struct {
	// Revision names the exact volumes; see BulkState.
	Revision string         `json:"revision"`
	Books    int            `json:"books"`
	Series   int            `json:"series"`
	Missing  []SelectedWork `json:"missing"`
	// Folderless is set if the choice has the series "/", which gathers
	// unrelated books without a folder.
	Folderless bool `json:"folderless"`
	// Editing counts the books that keep the choice from being hidden.
	Editing int `json:"editing"`
}

type HideResult struct {
	Batch string `json:"batch"`
	Books int    `json:"books"`
	// Unsettled counts the series that lost their automatic title and people
	// because they could not be computed.
	Unsettled int `json:"-"`
}

// HiddenBook is one row of the list of hidden works.
type HiddenBook struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	SeriesTitle string `json:"seriesTitle"`
	MountName   string `json:"mountName"`
	HiddenAt    string `json:"hiddenAt"`
	Batch       string `json:"batch"`
	// BatchBooks counts the listed books hidden in the same operation.
	BatchBooks int `json:"batchBooks"`
}

func (s *Store) PreviewHide(ctx context.Context, items []SelectedWork) (HidePreview, error) {
	var out HidePreview
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		books, _, missing, err := expandSelection(ctx, tx, items)
		if err != nil {
			return err
		}
		out.Revision, out.Books, out.Missing = bulkRevision(books), len(books), missing
		list, err := json.Marshal(books)
		if err != nil {
			return err
		}
		chosen := []string{}
		for _, item := range items {
			if item.Kind == "series" {
				chosen = append(chosen, item.ID)
			}
		}
		folders, err := json.Marshal(chosen)
		if err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(DISTINCT b.series_id) FROM json_each(?1) j JOIN books b ON b.id=j.value),
 (SELECT COUNT(*) FROM page_swap WHERE book IN (SELECT value FROM json_each(?1))),
 EXISTS(SELECT 1 FROM series s JOIN json_each(?2) j ON j.value=s.id WHERE s.rel_path='')`, string(list), string(folders)).Scan(&out.Series, &out.Editing, &out.Folderless)
	})
	return out, err
}

// Hide takes every chosen volume out of sight, or none if the choice is no
// longer what was shown. The series they leave are recomputed at once, so that
// nothing of the hidden books is left when this returns.
func (s *Store) Hide(ctx context.Context, items []SelectedWork, revision string, now time.Time) (HideResult, error) {
	var out HideResult
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		books, _, missing, err := expandSelection(ctx, tx, items)
		if err != nil {
			return err
		}
		// Also the second of two equal requests.
		if len(missing) > 0 || bulkRevision(books) != revision {
			return ErrBulkChanged
		}
		raw, err := json.Marshal(books)
		if err != nil {
			return err
		}
		list := string(raw)
		var editing bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM page_swap WHERE book IN (SELECT value FROM json_each(?)))`, list).Scan(&editing); err != nil {
			return err
		}
		if editing {
			return ErrHideEditing
		}
		out = HideResult{Batch: newSegmentID(), Books: len(books)}
		if _, err := tx.ExecContext(ctx, `INSERT INTO hidden_books(book_id,batch,hidden_at) SELECT value,?,? FROM json_each(?)`,
			out.Batch, now.UTC().Format(time.RFC3339), list); err != nil {
			return err
		}
		out.Unsettled, err = s.settleBooks(ctx, tx, list, true)
		return err
	})
	if err != nil {
		return HideResult{}, err
	}
	return out, nil
}

// RestoreHidden shows the books of one operation, or the given ones, again. It
// skips books that are not hidden and returns how many were.
func (s *Store) RestoreHidden(ctx context.Context, batch string, books []string) (int, error) {
	if (batch == "") == (len(books) == 0) {
		return 0, ErrGroup
	}
	if len(books) > MaxBulkBooks {
		return 0, ErrBulkLimit
	}
	n := 0
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		given, err := json.Marshal(books)
		if err != nil {
			return err
		}
		restored, err := column(ctx, tx, `DELETE FROM hidden_books WHERE batch=? OR book_id IN (SELECT value FROM json_each(?)) RETURNING book_id`, batch, string(given))
		if err != nil {
			return err
		}
		n = len(restored)
		list, err := json.Marshal(restored)
		if err != nil {
			return err
		}
		_, err = s.settleBooks(ctx, tx, string(list), false)
		return err
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// AnyHidden reports whether any book is hidden or in the trash, also one that is gone
// since: the numbers of a scan would tell how many.
func (s *Store) AnyHidden(ctx context.Context) (hidden bool, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM hidden_books) OR EXISTS(SELECT 1 FROM trash_items)`).Scan(&hidden)
	return hidden, err
}

// Visible reports whether the book can be read: it is neither unknown nor
// hidden, and its mount is in use.
func (s *Store) Visible(ctx context.Context, id string) (visible bool, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM visible_books WHERE id=?)`, id).Scan(&visible)
	return visible, err
}

// HiddenBooks lists the hidden books of the mounts in use, the latest operation
// first, and their number.
func (s *Store) HiddenBooks(ctx context.Context, q string, w Window) ([]HiddenBook, int, error) {
	if len([]rune(q)) > 200 {
		return nil, 0, ErrFilter
	}
	const hidden = `WITH hidden AS (SELECT b.id,b.root,b.title AS name,h.batch,h.hidden_at,
 COALESCE(m.manual_title,NULLIF(m.auto_title,''),b.title) AS title,
 COALESCE(sm.manual_title,NULLIF(sm.auto_title,''),public_name(s.title)) AS series,
 COUNT(*) OVER (PARTITION BY h.batch) AS batch_books
 FROM hidden_books h JOIN books b ON b.id=h.book_id JOIN visible_series s ON s.id=b.series_id
 LEFT JOIN work_meta m ON m.work_id=b.id LEFT JOIN work_meta sm ON sm.work_id=s.id)
 SELECT `
	const from = ` FROM hidden WHERE name_match(title,?1) OR name_match(name,?1) OR name_match(series,?1)`
	key := nameMatchKey(q)
	out, total := []HiddenBook{}, 0
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, hidden+`COUNT(*)`+from, key).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.sql()
		rows, err := tx.QueryContext(ctx, hidden+`id,title,series,root,hidden_at,batch,batch_books`+from+`
 ORDER BY hidden_at DESC,batch,series COLLATE NATSORT,title COLLATE NATSORT,id LIMIT ?2 OFFSET ?3`, key, limit, offset)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var b HiddenBook
			if err := rows.Scan(&b.ID, &b.Title, &b.SeriesTitle, &b.MountName, &b.HiddenAt, &b.Batch, &b.BatchBooks); err != nil {
				return err
			}
			if m, ok := s.Mount(b.MountName); ok {
				b.MountName = m.Name
			}
			out = append(out, b)
		}
		return rows.Err()
	})
	return out, total, err
}

// SettleHidden recomputes every series with hidden books. An earlier version
// counts those, so this runs before the first request is answered. It returns
// how many series could not be computed; those show their folder name. Neither
// that nor an error is a reason not to start.
func (s *Store) SettleHidden(ctx context.Context) (unsettled int, err error) {
	var list []settling
	if err := s.inTx(ctx, func(tx *sql.Tx) error {
		list, err = seriesToSettle(ctx, tx, `SELECT book_id FROM hidden_books`)
		return err
	}); err != nil {
		return 0, err
	}
	for start := 0; start < len(list); start += refreshBatch {
		batch, failed := list[start:min(start+refreshBatch, len(list))], 0
		if e := s.inTx(ctx, func(tx *sql.Tx) (err error) {
			failed, err = s.settle(ctx, tx, batch, true)
			return err
		}); e != nil {
			failed, err = len(batch), e
		}
		unsettled += failed
	}
	return unsettled, err
}

type settling struct{ id, rel string }

func seriesToSettle(ctx context.Context, tx *sql.Tx, books string, args ...any) ([]settling, error) {
	//nolint:gosec // G202: books is a fixed subquery; values are bound
	rows, err := tx.QueryContext(ctx, `SELECT id,rel_path FROM series WHERE id IN (SELECT series_id FROM books WHERE id IN (`+books+`))`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []settling
	for rows.Next() {
		var x settling
		if err := rows.Scan(&x.id, &x.rel); err != nil {
			return nil, err
		}
		list = append(list, x)
	}
	return list, rows.Err()
}

func (s *Store) settleBooks(ctx context.Context, tx *sql.Tx, books string, clear bool) (int, error) {
	list, err := seriesToSettle(ctx, tx, `SELECT value FROM json_each(?)`, books)
	if err != nil {
		return 0, err
	}
	return s.settle(ctx, tx, list, clear)
}

// settle computes the automatic values of each series by itself: one that
// cannot be, such as for unreadable stored metadata, keeps none of the others
// from it. With clear it loses its values, which may come from a hidden book.
// Manual values stay. All are left stale for the next RefreshMetadata, which
// may know more about their books.
func (s *Store) settle(ctx context.Context, tx *sql.Tx, list []settling, clear bool) (failed int, err error) {
	for _, x := range list {
		if _, err := tx.ExecContext(ctx, `SAVEPOINT settle`); err != nil {
			return failed, err
		}
		values, err := s.resolveSeries(ctx, tx, x.id, x.rel)
		if err == nil {
			err = s.applyAuto(ctx, tx, x.id, "series", values)
		}
		if err != nil {
			failed++
			if _, err := tx.ExecContext(ctx, `ROLLBACK TO settle`); err != nil {
				return failed, err
			}
			if clear {
				if _, err := tx.ExecContext(ctx, `UPDATE work_meta SET auto_title='',auto_title_source='' WHERE work_id=?`, x.id); err != nil {
					return failed, err
				}
				if err := writePeople(ctx, tx, x.id, false, nil, nil); err != nil {
					return failed, err
				}
			}
		}
		if _, err := tx.ExecContext(ctx, `RELEASE settle`); err != nil {
			return failed, err
		}
		if err := markStale(ctx, tx, x.id, "series"); err != nil {
			return failed, err
		}
	}
	return failed, nil
}
