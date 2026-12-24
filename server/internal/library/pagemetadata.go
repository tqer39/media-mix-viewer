package library

import (
	"database/sql"
	"encoding/json"
	"slices"
	"time"
)

// Keep the original IDs, timestamps and chapter memberships. Whole-book
// metadata, links and collections never move because the book ID is stable.
type pageSnapshot struct {
	Removed   []int `json:",omitempty"`
	Pages     string
	Chapters  string
	Tags      string
	Singles   string
	Shift     *bool `json:",omitempty"` // absent in snapshots written before it was tracked
	Progress  int
	Completed bool
	Updated   string
}

func snapshotPages(tx *sql.Tx, id string) (pageSnapshot, error) {
	var v pageSnapshot
	var shift bool
	err := tx.QueryRow(`SELECT
 (SELECT json_group_array(json_array(name,width,height) ORDER BY idx) FROM pages WHERE book_id=?1),
 (SELECT json_group_array(json_array(id,title,start_page,end_page,created_at,updated_at) ORDER BY id) FROM segments WHERE book_id=?1),
 (SELECT json_group_array(json_array(group_id,segment_id,position,origin) ORDER BY group_id,segment_id) FROM group_members WHERE book_id=?1 AND segment_id<>''),
 COALESCE((SELECT single_pages FROM book_settings WHERE book_id=?1),'[]'),
 COALESCE((SELECT shift FROM book_settings WHERE book_id=?1),0),
 COALESCE((SELECT page FROM progress WHERE book_id=?1),0),
 COALESCE((SELECT completed FROM progress WHERE book_id=?1),0),
 COALESCE((SELECT updated_at FROM progress WHERE book_id=?1),'')`, id).Scan(&v.Pages, &v.Chapters, &v.Tags, &v.Singles, &shift, &v.Progress, &v.Completed, &v.Updated)
	v.Shift = &shift
	return v, err
}

func (a PageAction) removes(p int) bool {
	if a.Pages == nil {
		return a.First <= p && p <= a.Last
	}
	_, found := slices.BinarySearch(a.Pages, p)
	return found
}

func applyPages(tx *sql.Tx, id string, v pageSnapshot, action PageAction, count int, restore *trashItem) error {
	if restore != nil {
		old, edited := restore.original, restore.edited
		// A later chapter correction must not be silently overwritten.
		if v.Chapters != edited.Chapters || v.Tags != edited.Tags || v.Singles != edited.Singles {
			return ErrPageConflict
		}
		if v.Progress == edited.Progress && v.Completed == edited.Completed {
			v.Progress = old.Progress
		} else if len(edited.Removed) > 0 {
			for _, p := range edited.Removed {
				if p > v.Progress {
					break
				}
				v.Progress++
			}
		} else if v.Progress >= action.First {
			v.Progress += action.Last - action.First + 1
		}
		v.Singles = old.Singles
		// A shift changed by hand since the deletion is kept.
		if old.Shift != nil && edited.Shift != nil && *v.Shift == *edited.Shift {
			v.Shift = old.Shift
		}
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
		// boundary[p] is the number of surviving pages before p. A chapter
		// [a,b] survives as [boundary[a], boundary[b+1]-1] unless empty.
		boundary := make([]int, count+1)
		for i := range count {
			boundary[i+1] = boundary[i]
			if !action.removes(i) {
				boundary[i+1]++
			}
		}
		if v.Progress < 0 || v.Progress >= count {
			return ErrPageConflict
		}
		v.Progress = min(boundary[v.Progress], boundary[count]-1)
		var singles []int
		if err := json.Unmarshal([]byte(v.Singles), &singles); err != nil {
			return err
		}
		kept := []int{}
		for _, p := range singles {
			if p < 0 || p >= count {
				return ErrPageConflict
			}
			if !action.removes(p) {
				kept = append(kept, boundary[p])
			}
		}
		data, err := json.Marshal(kept)
		if err != nil {
			return err
		}
		v.Singles = string(data)
		if *v.Shift {
			var pages []spreadPage
			if err := json.Unmarshal([]byte(v.Pages), &pages); err != nil {
				return err
			}
			if len(pages) != count {
				return ErrPageConflict
			}
			keep := shiftAfterDelete(pages, singles, kept, boundary, action.removes)
			v.Shift = &keep
		}
		mapping, err := json.Marshal(boundary)
		if err != nil {
			return err
		}
		if _, err = tx.Exec("DELETE FROM pages WHERE book_id=?", id); err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO pages(book_id,idx,name,width,height)
 SELECT ?1,?2->>key,value->>0,value->>1,value->>2 FROM json_each(?3)
 WHERE (?2->>key) < (?2->>(key+1))`, id, string(mapping), v.Pages); err != nil {
			return err
		}
		for _, q := range []string{
			`DELETE FROM segments WHERE book_id=?1 AND (?2->>start_page)=(?2->>(end_page+1))`,
			`UPDATE segments SET start_page=?2->>start_page,end_page=(?2->>(end_page+1))-1 WHERE book_id=?1`,
		} {
			if _, err = tx.Exec(q, id, string(mapping)); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec("UPDATE book_settings SET single_pages=?,shift=? WHERE book_id=?", v.Singles, *v.Shift, id); err != nil {
		return err
	}
	_, err := tx.Exec("UPDATE progress SET page=?,updated_at=? WHERE book_id=?", v.Progress, time.Now().UTC().Format(time.RFC3339Nano), id)
	return err
}
