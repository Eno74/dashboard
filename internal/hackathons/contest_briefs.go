package hackathons

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"dashboard/internal/shared"
)

const (
	maxBriefRequestBody = 8 << 10
	// maxPendingBriefs caps the contest runner's queue; a request beyond it is refused.
	maxPendingBriefs = 20
	briefKeepDays    = 365
)

// ContestBriefState is where a contest's brief stands: requested (pending for the runner) or
// done. StoredAt, Backend, Model and GeneratedAt describe the latest stored brief, null before the first;
// a contest requested again after a brief keeps showing that brief until the new one arrives.
type ContestBriefState struct {
	ID          string  `json:"id"`
	Status      string  `json:"status"`
	RequestedAt int64   `json:"requestedAt"`
	StoredAt    *int64  `json:"storedAt"`
	Backend     *string `json:"backend"`
	Model       *string `json:"model"`
	GeneratedAt *int64  `json:"generatedAt"`
}

// ContestBrief is a stored brief as the contest runner sent it (docs/contest-runner-api.md).
// Every text is model output from pages strangers wrote; clients must not render it as HTML.
type ContestBrief struct {
	ID           string   `json:"id"`
	SummaryMD    string   `json:"summaryMd"`
	Eligibility  string   `json:"eligibility"`
	Deadline     string   `json:"deadline"`
	Requirements []string `json:"requirements"`
	Judging      string   `json:"judging"`
	DraftMD      string   `json:"draftMd"`
	SourceURLs   []string `json:"sourceUrls"`
	Backend      string   `json:"backend"`
	Model        string   `json:"model"`
	GeneratedAt  int64    `json:"generatedAt"`
	StoredAt     int64    `json:"storedAt"`
}

// briefPending is the SQL condition of a request the runner has not answered yet.
const briefPending = `(stored_at IS NULL OR stored_at < requested_at)`

func (s *Server) listContestBriefs(w http.ResponseWriter, r *http.Request, _ int64) {
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT contest_id, requested_at, stored_at, backend, model, generated_at, `+briefPending+` FROM contest_briefs ORDER BY requested_at DESC, contest_id`)
	if err != nil {
		shared.InternalError(w, "list contest briefs", err)
		return
	}
	defer rows.Close()

	out := []ContestBriefState{}
	for rows.Next() {
		var b ContestBriefState
		var stored, generated sql.NullInt64
		var backend, model string
		var pending bool
		if err := rows.Scan(&b.ID, &b.RequestedAt, &stored, &backend, &model, &generated, &pending); err != nil {
			shared.InternalError(w, "scan contest briefs", err)
			return
		}
		b.Status = "done"
		if pending {
			b.Status = "requested"
		}
		if stored.Valid {
			b.StoredAt, b.Backend, b.Model, b.GeneratedAt = &stored.Int64, &backend, &model, &generated.Int64
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		shared.InternalError(w, "list contest briefs", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, out)
}

func (s *Server) getContestBrief(w http.ResponseWriter, r *http.Request, _ int64) {
	id := r.URL.Query().Get("id")
	if len(id) > maxContestMarkID || !contestMarkIDRe.MatchString(id) {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	b := ContestBrief{ID: id}
	var requirements, sources string
	err := s.db.QueryRowContext(r.Context(),
		`SELECT summary_md, eligibility, deadline, requirements, judging, draft_md, source_urls, backend, model, generated_at, stored_at
		 FROM contest_briefs WHERE contest_id = ? AND stored_at IS NOT NULL`, id).
		Scan(&b.SummaryMD, &b.Eligibility, &b.Deadline, &requirements, &b.Judging, &b.DraftMD, &sources, &b.Backend, &b.Model, &b.GeneratedAt, &b.StoredAt)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "no brief", http.StatusNotFound)
		return
	}
	if err == nil {
		err = json.Unmarshal([]byte(requirements), &b.Requirements)
	}
	if err == nil {
		err = json.Unmarshal([]byte(sources), &b.SourceURLs)
	}
	if err != nil {
		shared.InternalError(w, "read contest brief", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, b)
}

// requestContestBrief puts a contest in the runner's queue with the contest as shown. A contest
// already waiting keeps its place; one with a brief waits again for a newer one.
func (s *Server) requestContestBrief(w http.ResponseWriter, r *http.Request, uid int64) {
	var in struct {
		ID    string  `json:"id"`
		Title string  `json:"title"`
		URL   string  `json:"url"`
		End   *string `json:"end"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBriefRequestBody))
	if err := dec.Decode(&in); err != nil {
		http.Error(w, "body must be a contest", http.StatusBadRequest)
		return
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "body must be a contest", http.StatusBadRequest)
		return
	}
	if len(in.ID) > maxContestMarkID || !contestMarkIDRe.MatchString(in.ID) {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" || utf8.RuneCountInString(in.Title) > maxContestMarkTitle {
		http.Error(w, "invalid title", http.StatusBadRequest)
		return
	}
	if len(in.URL) > maxContestMarkURL || !isHTTPSURL(in.URL) {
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
		shared.InternalError(w, "request contest brief", err)
		return
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(r.Context(), `DELETE FROM contest_briefs WHERE requested_at < ?`,
		now-briefKeepDays*24*60*60*1000); err != nil {
		shared.InternalError(w, "request contest brief", err)
		return
	}
	var requested int64
	var stored sql.NullInt64
	err = tx.QueryRowContext(r.Context(), `SELECT requested_at, stored_at FROM contest_briefs WHERE contest_id = ?`, in.ID).Scan(&requested, &stored)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		shared.InternalError(w, "request contest brief", err)
		return
	}
	if exists && (!stored.Valid || stored.Int64 < requested) {
		// Already waiting: keep its place in the queue, only refresh the contest as shown.
		_, err = tx.ExecContext(r.Context(), `UPDATE contest_briefs SET title = ?, url = ?, end_at = COALESCE(?, end_at) WHERE contest_id = ?`,
			in.Title, in.URL, end, in.ID)
	} else {
		var pending int
		if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM contest_briefs WHERE `+briefPending).Scan(&pending); err != nil {
			shared.InternalError(w, "request contest brief", err)
			return
		}
		if pending >= maxPendingBriefs {
			http.Error(w, "too many pending requests", http.StatusBadRequest)
			return
		}
		// After the brief's store time even within the same millisecond, so it is pending again.
		at := now
		if stored.Valid && at <= stored.Int64 {
			at = stored.Int64 + 1
		}
		_, err = tx.ExecContext(r.Context(),
			`INSERT INTO contest_briefs (contest_id, requested_by, requested_at, title, url, end_at) VALUES (?, ?, ?, ?, ?, ?)
			 ON CONFLICT (contest_id) DO UPDATE SET
			   requested_by = excluded.requested_by,
			   requested_at = excluded.requested_at,
			   title        = excluded.title,
			   url          = excluded.url,
			   end_at       = COALESCE(excluded.end_at, contest_briefs.end_at)`,
			in.ID, uid, at, in.Title, in.URL, end)
	}
	if err != nil {
		shared.InternalError(w, "request contest brief", err)
		return
	}
	if err := tx.Commit(); err != nil {
		shared.InternalError(w, "request contest brief", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
