package library

import (
	"context"
	"database/sql"
	"errors"
	"log"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

type fanzaStats struct {
	Works, Numbers, Detached, Held int
}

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

// Only whole-work automatic tags are eligible. Leave group definitions,
// aliases and explicit decisions intact. No media or archive access.
func migrateFanza(db *sql.DB) (fanzaStats, error) {
	ctx := context.Background()
	var stats fanzaStats
	s := Store{DB: db}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT g.id,m.book_id,g.name,w.work_id IS NULL
FROM library_groups g JOIN group_members m ON m.group_id=g.id
LEFT JOIN work_meta w ON w.work_id=m.book_id AND w.kind IN ('book','playback')
WHERE g.kind='tag' AND g.tag_kind IN ('content','original') AND g.name GLOB '[dD][_ ][0-9]*'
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
				stats.Held++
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
			if _, err := tx.ExecContext(ctx, "UPDATE group_members SET origin='suggestion'"+match+acceptedMembership, l.group, l.work); err != nil {
				return err
			}
			res, err := tx.ExecContext(ctx, "DELETE FROM group_members"+match, l.group, l.work)
			if err != nil {
				return err
			}
			removed, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if removed == 1 {
				stats.Detached++
			} else {
				stats.Held++
			}
		}
		return nil
	})
	if err != nil {
		return fanzaStats{}, err
	}
	if stats.Works > 0 {
		log.Printf("FANZA migration: works=%d numbers=%d detached=%d held=%d", stats.Works, stats.Numbers, stats.Detached, stats.Held)
	}
	return stats, nil
}
