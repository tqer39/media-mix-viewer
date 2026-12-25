package library

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"unicode"

	"github.com/tqer39/media-mix-viewer/server/internal/archive"
)

// A book in book_page_order has its pages in the order of lists, see
// archive.NaturalCompare. Any other has them as archive.ComparePages says,
// which puts some full width numbers wrong: positions, chapters, single pages
// and the page trash count pages, so a book keeps the order it began with.
// Rows stay when a book disappears, as those records do.
//
// left_pages holds the names of the pages of a book that disappeared, by their
// index, for when it comes back: an archive that was edited or packed again does not tell the
// order, as archive.ComparePages contradicts itself. It is a trigger so that
// an earlier version that opens this database remembers them too. Older tools
// read the triggers as well when they open it, so it has no recent syntax.
const pageOrderSchema = `
CREATE TABLE IF NOT EXISTS book_page_order(book_id TEXT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS left_pages(book_id TEXT PRIMARY KEY, names TEXT NOT NULL);
CREATE TRIGGER IF NOT EXISTS remember_left_pages BEFORE DELETE ON books
BEGIN INSERT OR REPLACE INTO left_pages(book_id,names)
 SELECT book_id,json_group_object(idx,name) FROM pages WHERE book_id=OLD.id GROUP BY book_id; END;
`

// leftPages returns the names in left_pages in the order the book had.
func leftPages(ctx context.Context, tx *sql.Tx, id string) ([]string, error) {
	return column(ctx, tx, `SELECT value FROM left_pages,json_each(names) WHERE book_id=? ORDER BY CAST(key AS INTEGER)`, id)
}

// forgetPlainPages drops the row of left_pages if the archive tells the same
// order by itself, however it is packed. That is so for most books.
func forgetPlainPages(ctx context.Context, tx *sql.Tx, id string) error {
	names, err := leftPages(ctx, tx, id)
	if err != nil {
		return err
	}
	for i, name := range names {
		// With no digits but 0 to 9 archive.ComparePages does not contradict
		// itself: if each name follows the one before, no other order does.
		if strings.ContainsFunc(name, func(r rune) bool { return r > unicode.MaxASCII && unicode.IsDigit(r) }) ||
			i > 0 && (archive.ComparePages(names[i-1], name) >= 0 || archive.NaturalCompare(names[i-1], name) >= 0) {
			return nil
		}
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM left_pages WHERE book_id=?`, id)
	return err
}

// orderPages puts the pages of a book that is about to be saved in its order.
// They come in the order of archive.ComparePages.
func orderPages(ctx context.Context, tx *sql.Tx, id string, pages []pageRow) error {
	stored, err := column(ctx, tx, `SELECT name FROM pages WHERE book_id=? ORDER BY idx`, id)
	if err != nil {
		return err
	}
	if len(stored) == 0 {
		if stored, err = leftPages(ctx, tx, id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM left_pages WHERE book_id=?`, id); err != nil {
		return err
	}
	if keepOrder(pages, stored) {
		return nil
	}
	// A book that was ever here has work_meta, even while its file is gone.
	// The others are for one that left before that table came.
	var natural, known bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM book_page_order WHERE book_id=?1),
 EXISTS(SELECT 1 FROM books WHERE id=?1)
 OR EXISTS(SELECT 1 FROM work_meta WHERE work_id=?1)
 OR EXISTS(SELECT 1 FROM progress WHERE book_id=?1)
 OR EXISTS(SELECT 1 FROM book_settings WHERE book_id=?1)
 OR EXISTS(SELECT 1 FROM segments WHERE book_id=?1)
 OR EXISTS(SELECT 1 FROM page_trash WHERE book=?1)
 OR EXISTS(SELECT 1 FROM page_revisions WHERE book=?1)
 OR EXISTS(SELECT 1 FROM reading_pages WHERE book=?1)`, id).Scan(&natural, &known); err != nil {
		return err
	}
	if !natural {
		if known {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO book_page_order(book_id) VALUES (?)`, id); err != nil {
			return err
		}
	}
	slices.SortStableFunc(pages, func(a, b pageRow) int { return archive.NaturalCompare(a.name, b.name) })
	return nil
}

// keepOrder puts the pages in the stored order if they have the same names.
func keepOrder(pages []pageRow, stored []string) bool {
	at := make(map[string]int, len(stored))
	for i, name := range stored {
		at[name] = i
	}
	if len(pages) != len(stored) || len(at) != len(stored) {
		return false
	}
	kept := make([]pageRow, len(pages))
	for _, p := range pages {
		i, ok := at[p.name]
		if !ok {
			return false
		}
		delete(at, p.name) // a name twice
		kept[i] = p
	}
	copy(pages, kept)
	return len(pages) > 0
}
