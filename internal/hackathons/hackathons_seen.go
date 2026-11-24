package hackathons

import (
	"context"
	"database/sql"
	"time"

	"dashboard/internal/shared"
)

const (
	contestSeenKeep     = 60 * 24 * time.Hour
	contestEndChangeFor = 14 * 24 * time.Hour
	// contestNewFor is how long after its notice went up (or its application opened) a
	// contest first seen by the server still counts as new.
	contestNewFor = 7 * 24 * time.Hour
)

// contestAddedAt is when h became new: the server's first sight, unless the source says the
// notice went up (Posted) or the application opened (Start) more than contestNewFor before
// that. Then the notice is old and only entered the fetched list late (lists read by
// deadline, or a source that was down), and that earlier time is used instead, so the contest
// is not shown as new and sorts by its age. firstSeen 0 (listed before tracking) stays 0.
func contestAddedAt(firstSeen int64, h Hackathon) int64 {
	if firstSeen == 0 {
		return 0
	}
	opened := h.Posted
	if opened == 0 && h.Start != nil {
		if t, ok := hackathonStart(*h.Start); ok {
			opened = t.UnixMilli()
		}
	}
	if opened > 0 && opened < firstSeen-contestNewFor.Milliseconds() {
		return opened
	}
	return firstSeen
}

// hackathonStart is the instant a start value begins; a date-only start begins at Seoul midnight.
func hackathonStart(s string) (time.Time, bool) {
	if d, err := time.ParseInLocation(shared.DateLayout, s, shared.Seoul); err == nil {
		return d, true
	}
	t, err := time.Parse(time.RFC3339, s)
	return t, err == nil
}

// contestSeen is what the server knows of one contest across requests.
type contestSeen struct {
	firstSeen   int64
	previousEnd *string
}

// recordContests stores a fresh list of one source: first sight (0 when the source was not
// tracked yet) and end changes. Rows unseen for 60 days are dropped.
func (s *Server) recordContests(ctx context.Context, source string, items []Hackathon, now time.Time) error {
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
func (s *Server) contestsSeen(ctx context.Context, now time.Time) (map[string]contestSeen, error) {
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
