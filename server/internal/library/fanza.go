package library

import (
	"context"
	"database/sql"
	"errors"
	"log"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

type fanzaStats struct {
	Works    int // distinct works with matching automatic whole-work memberships
	Numbers  int // distinct work/number pairs newly persisted as migrated
	Detached int // automatic memberships removed after verification
	Missing  int // memberships awaiting a book or playback metadata row
	Accepted int // memberships retained as explicit suggestion decisions
}

// Match metadata.FanzaNumber exactly. Only the migration may remove these
// automatic links. A layout reset or refresh can precede metadata recovery.
const fanzaGroup = `g.kind='tag' AND g.tag_kind IN ('content','original')
 AND g.name GLOB 'd[_ ][0-9][0-9][0-9][0-9][0-9][0-9]'`

const excludeFanza = ` AND NOT (segment_id='' AND EXISTS (
 SELECT 1 FROM library_groups g WHERE g.id=group_members.group_id AND ` + fanzaGroup + `))`

// Never sweep unrelated empty groups. A removed membership identifies the
// only candidate, and even an invisible member or a saved preference vetoes deletion.
const pruneFanza = `DELETE FROM library_groups AS g WHERE g.id=? AND ` + fanzaGroup + `
 AND NOT EXISTS (SELECT 1 FROM group_members WHERE group_id=g.id)
 AND NOT EXISTS (SELECT 1 FROM tag_aliases WHERE group_id=g.id)
 AND NOT EXISTS (SELECT 1 FROM tag_links WHERE character_id=g.id OR original_id=g.id)
 AND NOT EXISTS (SELECT 1 FROM character_confirmed WHERE character_id=g.id)
 AND NOT EXISTS (SELECT 1 FROM tag_suppressions WHERE group_id=g.id)
 AND NOT EXISTS (SELECT 1 FROM auto_tag_suppressions WHERE name=g.name)
 AND NOT EXISTS (SELECT 1 FROM deleted_tags WHERE tag_kind=g.tag_kind AND name=g.name)
 AND NOT EXISTS (SELECT 1 FROM suggestions WHERE kind='add_tag' AND (
  value_key=g.tag_kind||'/'||g.name OR json_extract(value,'$.groupId')=g.id
  OR (json_extract(value,'$.tagKind')=g.tag_kind AND json_extract(value,'$.name')=g.name COLLATE NOCASE)))`

// Numbers can outlive their original source. Never replace migrated values
// when an archive is temporarily unavailable or the metadata is refreshed.
func saveFanza(ctx context.Context, tx *sql.Tx, work, number string) (int, error) {
	res, err := tx.ExecContext(ctx, `INSERT INTO work_fanza(work_id,number,migrated) VALUES (?,?,1)
 ON CONFLICT(work_id,number) DO UPDATE SET migrated=1 WHERE migrated=0`, work, number)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	var saved bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM work_fanza WHERE work_id=? AND number=? AND migrated=1)`, work, number).Scan(&saved); err != nil {
		return 0, err
	}
	if !saved {
		return 0, errors.New("FANZA number missing after insert")
	}
	return int(n), nil
}

// Only whole-work automatic tags are eligible. No media or archive access.
func migrateFanza(db *sql.DB) (fanzaStats, error) {
	ctx := context.Background()
	var stats fanzaStats
	s := Store{DB: db}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT g.id,m.book_id,g.name,w.work_id IS NULL
FROM library_groups g JOIN group_members m ON m.group_id=g.id
LEFT JOIN work_meta w ON w.work_id=m.book_id AND w.kind IN ('book','playback')
WHERE `+fanzaGroup+`
AND m.origin='auto' AND m.segment_id=''`)
		if err != nil {
			return err
		}
		defer rows.Close()
		type link struct{ group, work, number string }
		var links []link
		works := map[string]bool{}
		for rows.Next() {
			var l link
			var name string
			var missing bool
			if err := rows.Scan(&l.group, &l.work, &name, &missing); err != nil {
				return err
			}
			l.number = metadata.FanzaNumber(name)
			if l.number == "" {
				continue
			}
			works[l.work] = true
			if missing {
				stats.Missing++
				continue
			}
			links = append(links, l)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		stats.Works = len(works)
		const match = ` WHERE group_id=? AND book_id=? AND segment_id='' AND origin='auto'`
		for _, l := range links {
			n, err := saveFanza(ctx, tx, l.work, l.number)
			if err != nil {
				return err
			}
			stats.Numbers += n
			accepted, err := tx.ExecContext(ctx, "UPDATE group_members SET origin='suggestion'"+match+acceptedMembership, l.group, l.work)
			if err != nil {
				return err
			}
			if count, err := accepted.RowsAffected(); err != nil {
				return err
			} else if count == 1 {
				stats.Accepted++
				continue
			}
			res, err := tx.ExecContext(ctx, "DELETE FROM group_members"+match, l.group, l.work)
			if err != nil {
				return err
			}
			removed, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if removed != 1 {
				return errors.New("FANZA membership was not detached")
			}
			stats.Detached++
			if _, err := tx.ExecContext(ctx, pruneFanza, l.group); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fanzaStats{}, err
	}
	if stats.Works > 0 {
		log.Printf("FANZA migration: works=%d numbers=%d detached=%d held=%d missing_meta=%d accepted=%d",
			stats.Works, stats.Numbers, stats.Detached, stats.Missing+stats.Accepted, stats.Missing, stats.Accepted)
	}
	return stats, nil
}
