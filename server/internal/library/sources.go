package library

import (
	"context"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

type Source struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

// Keep sources across transient scan omissions, just like work_links.
func (s *Store) Sources(ctx context.Context, work string) ([]Source, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT id,url FROM work_sources WHERE work_id=? AND work_id IN (SELECT id FROM visible_works WHERE id=?) ORDER BY id", work, work)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Source{}
	for rows.Next() {
		var source Source
		if err := rows.Scan(&source.ID, &source.URL); err != nil {
			return nil, err
		}
		out = append(out, source)
	}
	return out, rows.Err()
}

func sourceURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "\\") || strings.IndexFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return "", ErrLink
	}
	host := u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.Is6() || ip.Zone() != "" {
			return "", ErrLink
		}
	} else if strings.ContainsAny(host, ":[]%") || strings.Trim(host, ".") == "" {
		return "", ErrLink
	}
	u.Host = strings.ToLower(strings.TrimSuffix(u.Host, ":"))
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return "", ErrLink
		}
		u.Host = strings.TrimSuffix(u.Host, ":"+port)
		standard := n == 443 && u.Scheme == "https" || n == 80 && u.Scheme == "http"
		if !standard {
			u.Host += ":" + strconv.FormatUint(n, 10)
		}
	}
	if u.Path == "" {
		u.Path = "/"
	}
	if len(u.String()) > 2048 {
		return "", ErrLink
	}
	return u.String(), nil
}

func (s *Store) EditSource(ctx context.Context, work, id, raw string, remove bool) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var visible bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM visible_works WHERE id=?)", work).Scan(&visible); err != nil {
		return err
	}
	if !visible {
		return ErrNotFound
	}
	query := "DELETE FROM work_sources WHERE work_id=?1 AND id=?2"
	args := []any{work, id}
	if !remove {
		value, err := sourceURL(raw)
		if err != nil {
			return err
		}
		query = "UPDATE OR IGNORE work_sources SET url=?3 WHERE work_id=?1 AND id=?2"
		args = append(args, value)
		if id == "" {
			query = "INSERT OR IGNORE INTO work_sources(work_id,url) VALUES(?,?)"
			args = []any{work, value}
		}
	}
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		if remove {
			return ErrNotFound
		}
		return ErrLink
	}
	return tx.Commit()
}
