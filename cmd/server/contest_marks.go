package main

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
)

const (
	maxContestMarks     = 2000
	maxContestMarkBody  = 4 << 10
	maxContestMarkID    = 600
	contestMarkKeepDays = 365
)

var contestMarkIDRe = regexp.MustCompile(`^[a-z]{2,20}:.+$`)

// ContestMark is an account's mark on a contest of GET /api/hackathons.
type ContestMark struct {
	ID        string `json:"id"`
	Status    string `json:"status"`
	UpdatedAt int64  `json:"updatedAt"`
}

func (s *server) listContestMarks(w http.ResponseWriter, r *http.Request, uid int64) {
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT contest_id, status, updated_at FROM contest_marks WHERE user_id = ? ORDER BY updated_at DESC, contest_id`, uid)
	if err != nil {
		internalError(w, "list contest marks", err)
		return
	}
	defer rows.Close()

	out := []ContestMark{}
	for rows.Next() {
		var m ContestMark
		if err := rows.Scan(&m.ID, &m.Status, &m.UpdatedAt); err != nil {
			internalError(w, "scan contest marks", err)
			return
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		internalError(w, "list contest marks", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// putContestMark sets or (status null or omitted) clears one mark.
func (s *server) putContestMark(w http.ResponseWriter, r *http.Request, uid int64) {
	var in struct {
		ID     string  `json:"id"`
		Status *string `json:"status"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxContestMarkBody))
	if err := dec.Decode(&in); err != nil {
		http.Error(w, "body must be a contest mark", http.StatusBadRequest)
		return
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "body must be a contest mark", http.StatusBadRequest)
		return
	}
	if len(in.ID) > maxContestMarkID || !contestMarkIDRe.MatchString(in.ID) {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if in.Status != nil {
		switch *in.Status {
		case "interested", "applied", "hidden":
		default:
			http.Error(w, "invalid status", http.StatusBadRequest)
			return
		}
	}

	now := nowMillis()
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		internalError(w, "save contest mark", err)
		return
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(r.Context(), `DELETE FROM contest_marks WHERE user_id = ? AND updated_at < ?`,
		uid, now-contestMarkKeepDays*24*60*60*1000); err != nil {
		internalError(w, "save contest mark", err)
		return
	}
	if in.Status == nil {
		if _, err := tx.ExecContext(r.Context(), `DELETE FROM contest_marks WHERE user_id = ? AND contest_id = ?`, uid, in.ID); err != nil {
			internalError(w, "save contest mark", err)
			return
		}
	} else {
		var exists, count int
		if err := tx.QueryRowContext(r.Context(),
			`SELECT EXISTS (SELECT 1 FROM contest_marks WHERE user_id = ? AND contest_id = ?), (SELECT COUNT(*) FROM contest_marks WHERE user_id = ?)`,
			uid, in.ID, uid).Scan(&exists, &count); err != nil {
			internalError(w, "save contest mark", err)
			return
		}
		if exists == 0 && count >= maxContestMarks {
			http.Error(w, "too many marks", http.StatusBadRequest)
			return
		}
		if _, err := tx.ExecContext(r.Context(),
			`INSERT INTO contest_marks (user_id, contest_id, status, updated_at) VALUES (?, ?, ?, ?)
			 ON CONFLICT (user_id, contest_id) DO UPDATE SET status = excluded.status, updated_at = excluded.updated_at`,
			uid, in.ID, *in.Status, now); err != nil {
			internalError(w, "save contest mark", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		internalError(w, "save contest mark", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
