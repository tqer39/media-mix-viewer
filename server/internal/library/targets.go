package library

import (
	"context"
	"database/sql"
	"errors"
)

type ProposalTarget struct {
	WorkID       string   `json:"workId"`
	Title        string   `json:"title"`
	SingleNumber bool     `json:"singleNumber"`
	Missing      []string `json:"missing"`
}

type TargetPage struct {
	Items []ProposalTarget `json:"items"`
	More  bool             `json:"more"`
}

// Page visible volumes before inspecting evidence to bound work even when
// every field is filled. Empty pages can still have a successor.
func (s *Store) ProposalTargets(ctx context.Context, win Window) (TargetPage, error) {
	page := TargetPage{Items: []ProposalTarget{}}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT b.id,COALESCE(NULLIF(w.manual_title,''),NULLIF(w.auto_title,''),public_name(b.title))
 FROM visible_books b JOIN work_meta w ON w.work_id=b.id AND w.kind='book'
 WHERE b.root NOT IN (SELECT root FROM unavailable_roots)
 ORDER BY (SELECT count(*) FROM work_fanza WHERE work_id=b.id)=1 DESC,b.id LIMIT ? OFFSET ?`, win.Limit+1, win.Offset)
		if err != nil {
			return err
		}
		defer rows.Close()
		var volumes []ProposalTarget
		for rows.Next() {
			var v ProposalTarget
			if err := rows.Scan(&v.WorkID, &v.Title); err != nil {
				return err
			}
			volumes = append(volumes, v)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(volumes) > win.Limit {
			page.More = true
			volumes = volumes[:win.Limit]
		}
		for _, v := range volumes {
			var review ProposalReview
			if err := readReview(ctx, tx, v.WorkID, &review); err != nil {
				if errors.Is(err, ErrProposalConflict) {
					continue
				}
				return err
			}
			if len(review.Missing) > 0 {
				v.SingleNumber = review.SingleNumber
				v.Missing = review.Missing
				page.Items = append(page.Items, v)
			}
		}
		return nil
	})
	return page, err
}
