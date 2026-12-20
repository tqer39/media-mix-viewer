package library

import (
	"database/sql"
	"encoding/json"
	"time"
)

// Keep the original IDs, timestamps and chapter memberships. Whole-book
// metadata, links and collections never move because the book ID is stable.
type pageSnapshot struct {
	Pages     string
	Chapters  string
	Tags      string
	Singles   string
	Progress  int
	Completed bool
	Updated   string
}

func snapshotPages(tx *sql.Tx, id string) (pageSnapshot, error) {
	var v pageSnapshot
	err := tx.QueryRow(`SELECT
 (SELECT json_group_array(json_array(name,width,height) ORDER BY idx) FROM pages WHERE book_id=?1),
 (SELECT json_group_array(json_array(id,title,start_page,end_page,created_at,updated_at) ORDER BY id) FROM segments WHERE book_id=?1),
 (SELECT json_group_array(json_array(group_id,segment_id,position,origin) ORDER BY group_id,segment_id) FROM group_members WHERE book_id=?1 AND segment_id<>''),
 COALESCE((SELECT single_pages FROM book_settings WHERE book_id=?1),'[]'),
 COALESCE((SELECT page FROM progress WHERE book_id=?1),0),
 COALESCE((SELECT completed FROM progress WHERE book_id=?1),0),
 COALESCE((SELECT updated_at FROM progress WHERE book_id=?1),'')`, id).Scan(&v.Pages, &v.Chapters, &v.Tags, &v.Singles, &v.Progress, &v.Completed, &v.Updated)
	return v, err
}

func applyPages(tx *sql.Tx, id string, v pageSnapshot, first, last, count int, restore *trashItem) error {
	delta := last - first + 1
	if restore != nil {
		old, edited := restore.original, restore.edited
		// A later chapter correction must not be silently overwritten.
		if v.Chapters != edited.Chapters || v.Tags != edited.Tags || v.Singles != edited.Singles {
			return ErrPageConflict
		}
		if v.Progress == edited.Progress && v.Completed == edited.Completed {
			v.Progress = old.Progress
		} else if v.Progress >= first {
			v.Progress += delta
		}
		v.Singles = old.Singles
		for _, q := range []struct{ sql, data string }{
			{"DELETE FROM pages WHERE book_id=?", ""},
			{`INSERT INTO pages(book_id,idx,name,width,height) SELECT ?,key,value->>0,value->>1,value->>2 FROM json_each(?)`, old.Pages},
			{"DELETE FROM segments WHERE book_id=?", ""},
			{`INSERT INTO segments(id,book_id,title,start_page,end_page,created_at,updated_at) SELECT value->>0,?,value->>1,value->>2,value->>3,value->>4,value->>5 FROM json_each(?)`, old.Chapters},
			{`INSERT INTO group_members(group_id,book_id,segment_id,position,origin) SELECT value->>0,?,value->>1,value->>2,value->>3 FROM json_each(?)`, old.Tags},
		} {
			args := []any{id}
			if q.data != "" {
				args = append(args, q.data)
			}
			if _, err := tx.Exec(q.sql, args...); err != nil {
				return err
			}
		}
	} else {
		switch {
		case v.Progress > last:
			v.Progress -= delta
		case v.Progress >= first:
			v.Progress = min(first, count-delta-1)
		}
		var singles []int
		if err := json.Unmarshal([]byte(v.Singles), &singles); err != nil {
			return err
		}
		kept := []int{}
		for _, p := range singles {
			if p < first {
				kept = append(kept, p)
			} else if p > last {
				kept = append(kept, p-delta)
			}
		}
		data, err := json.Marshal(kept)
		if err != nil {
			return err
		}
		v.Singles = string(data)
		// Use negative temporary indices so updates cannot collide with existing keys.
		for _, q := range []string{
			`DELETE FROM pages WHERE book_id=?1 AND idx BETWEEN ?2 AND ?3`,
			`UPDATE pages SET idx=-idx WHERE book_id=?1 AND idx>?3`,
			`UPDATE pages SET idx=-idx-(?3-?2+1) WHERE book_id=?1 AND idx<0`,
			`DELETE FROM segments WHERE book_id=?1 AND start_page>=?2 AND end_page<=?3`,
			`UPDATE segments SET
 start_page=CASE WHEN start_page>?3 THEN start_page-(?3-?2+1) ELSE min(start_page,?2) END,
 end_page=CASE WHEN end_page>?3 THEN end_page-(?3-?2+1) ELSE min(end_page,?2-1) END WHERE book_id=?1`,
		} {
			if _, err := tx.Exec(q, id, first, last); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec("UPDATE book_settings SET single_pages=? WHERE book_id=?", v.Singles, id); err != nil {
		return err
	}
	_, err := tx.Exec("UPDATE progress SET page=?,updated_at=? WHERE book_id=?", v.Progress, time.Now().UTC().Format(time.RFC3339Nano), id)
	return err
}
