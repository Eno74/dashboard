package main

import (
	"context"
	"database/sql"
	"time"
)

const (
	contestSeenKeep     = 60 * 24 * time.Hour
	contestEndChangeFor = 14 * 24 * time.Hour
)

// contestSeen is what the server knows of one contest across requests.
type contestSeen struct {
	firstSeen   int64
	previousEnd *string
}

// recordContests stores a fresh list of one source: first sight (0 when the source was not
// tracked yet) and end changes. Rows unseen for 60 days are dropped.
func (s *server) recordContests(ctx context.Context, source string, items []Hackathon, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	prefix := source + ":"
	var tracked int
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM contest_seen WHERE substr(contest_id, 1, ?) = ?)`, len(prefix), prefix).Scan(&tracked); err != nil {
		return err
	}
	ms := now.UnixMilli()
	first := int64(0)
	if tracked == 1 {
		first = ms
	}
	for _, h := range items {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO contest_seen (contest_id, first_seen, last_seen, end_at) VALUES (?, ?, ?, ?)
			 ON CONFLICT (contest_id) DO UPDATE SET
			   last_seen      = excluded.last_seen,
			   prev_end_at    = CASE WHEN contest_seen.end_at <> excluded.end_at THEN contest_seen.end_at ELSE contest_seen.prev_end_at END,
			   end_changed_at = CASE WHEN contest_seen.end_at <> excluded.end_at THEN excluded.last_seen ELSE contest_seen.end_changed_at END,
			   end_at         = excluded.end_at`,
			h.ID, first, ms, h.End); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM contest_seen WHERE last_seen < ?`, now.Add(-contestSeenKeep).UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

// contestsSeen returns every tracked contest by id; previousEnd is set only for an end
// changed within the last 14 days.
func (s *server) contestsSeen(ctx context.Context, now time.Time) (map[string]contestSeen, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT contest_id, first_seen, prev_end_at, end_changed_at FROM contest_seen`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	since := now.Add(-contestEndChangeFor).UnixMilli()
	out := map[string]contestSeen{}
	for rows.Next() {
		var (
			id      string
			first   int64
			prev    sql.NullString
			changed sql.NullInt64
		)
		if err := rows.Scan(&id, &first, &prev, &changed); err != nil {
			return nil, err
		}
		c := contestSeen{firstSeen: first}
		if prev.Valid && changed.Valid && changed.Int64 >= since {
			c.previousEnd = &prev.String
		}
		out[id] = c
	}
	return out, rows.Err()
}
