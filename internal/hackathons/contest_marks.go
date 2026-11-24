package hackathons

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"dashboard/internal/shared"
)

const (
	maxContestMarks     = 2000
	maxContestMarkBody  = 8 << 10
	maxContestMarkID    = 600
	maxContestMarkTitle = 500
	maxContestMarkURL   = 1000
	contestMarkKeepDays = 365
)

var contestMarkIDRe = regexp.MustCompile(`^[a-z]{2,20}:.+$`)

// ContestMark is an account's mark on a contest of GET /api/hackathons, with the contest's
// title, link and end as they were when marked ("" and nil when not saved), so it can still be
// shown after the contest has left the list.
type ContestMark struct {
	ID        string  `json:"id"`
	Status    string  `json:"status"`
	UpdatedAt int64   `json:"updatedAt"`
	Title     string  `json:"title"`
	URL       string  `json:"url"`
	End       *string `json:"end"`
}

func (s *Server) listContestMarks(w http.ResponseWriter, r *http.Request, uid int64) {
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT contest_id, status, updated_at, title, url, end_at FROM contest_marks WHERE user_id = ? ORDER BY updated_at DESC, contest_id`, uid)
	if err != nil {
		shared.InternalError(w, "list contest marks", err)
		return
	}
	defer rows.Close()

	out := []ContestMark{}
	for rows.Next() {
		var m ContestMark
		var end sql.NullString
		if err := rows.Scan(&m.ID, &m.Status, &m.UpdatedAt, &m.Title, &m.URL, &end); err != nil {
			shared.InternalError(w, "scan contest marks", err)
			return
		}
		if end.Valid {
			m.End = &end.String
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		shared.InternalError(w, "list contest marks", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, out)
}

// putContestMark sets or (status null or omitted) clears one mark. Title, url and end are the
// contest as shown; an empty or missing one keeps what an earlier save stored.
func (s *Server) putContestMark(w http.ResponseWriter, r *http.Request, uid int64) {
	var in struct {
		ID     string  `json:"id"`
		Status *string `json:"status"`
		Title  string  `json:"title"`
		URL    string  `json:"url"`
		End    *string `json:"end"`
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
	in.Title = strings.TrimSpace(in.Title)
	if utf8.RuneCountInString(in.Title) > maxContestMarkTitle {
		http.Error(w, "invalid title", http.StatusBadRequest)
		return
	}
	if in.URL != "" && (len(in.URL) > maxContestMarkURL || !isHTTPSURL(in.URL)) {
		http.Error(w, "invalid url", http.StatusBadRequest)
		return
	}
	var end sql.NullString
	if in.End != nil && *in.End != "" {
		if _, ok := hackathonEnd(*in.End); !ok {
			http.Error(w, "invalid end", http.StatusBadRequest)
			return
		}
		end = sql.NullString{String: *in.End, Valid: true}
	}

	now := shared.NowMillis()
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		shared.InternalError(w, "save contest mark", err)
		return
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(r.Context(), `DELETE FROM contest_marks WHERE user_id = ? AND updated_at < ?`,
		uid, now-contestMarkKeepDays*24*60*60*1000); err != nil {
		shared.InternalError(w, "save contest mark", err)
		return
	}
	if in.Status == nil {
		if _, err := tx.ExecContext(r.Context(), `DELETE FROM contest_marks WHERE user_id = ? AND contest_id = ?`, uid, in.ID); err != nil {
			shared.InternalError(w, "save contest mark", err)
			return
		}
	} else {
		var exists, count int
		if err := tx.QueryRowContext(r.Context(),
			`SELECT EXISTS (SELECT 1 FROM contest_marks WHERE user_id = ? AND contest_id = ?), (SELECT COUNT(*) FROM contest_marks WHERE user_id = ?)`,
			uid, in.ID, uid).Scan(&exists, &count); err != nil {
			shared.InternalError(w, "save contest mark", err)
			return
		}
		if exists == 0 && count >= maxContestMarks {
			http.Error(w, "too many marks", http.StatusBadRequest)
			return
		}
		if _, err := tx.ExecContext(r.Context(),
			`INSERT INTO contest_marks (user_id, contest_id, status, updated_at, title, url, end_at) VALUES (?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT (user_id, contest_id) DO UPDATE SET
			   status     = excluded.status,
			   updated_at = excluded.updated_at,
			   title      = CASE WHEN excluded.title <> '' THEN excluded.title ELSE contest_marks.title END,
			   url        = CASE WHEN excluded.url <> '' THEN excluded.url ELSE contest_marks.url END,
			   end_at     = COALESCE(excluded.end_at, contest_marks.end_at)`,
			uid, in.ID, *in.Status, now, in.Title, in.URL, end); err != nil {
			shared.InternalError(w, "save contest mark", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		shared.InternalError(w, "save contest mark", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
