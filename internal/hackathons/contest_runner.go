package hackathons

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"dashboard/internal/shared"
)

// The contest runner API (docs/contest-runner-api.md): a separate process lists the contests an
// account asked a brief for, stores each brief and reports its own status (runner_status.go). It
// authenticates with one shared bearer token that grants these three routes only; session
// cookies are not read here.

const (
	runnerTokenEnv    = "DASHBOARD_RUNNER_TOKEN"
	minRunnerToken    = 32
	maxRunnerPending  = 50
	maxRunnerBody     = 256 << 10
	maxBriefSummary   = 20000
	maxBriefText      = 4000
	maxBriefDeadline  = 200
	maxBriefItems     = 50
	maxBriefItem      = 1000
	maxBriefDraft     = 60000
	maxBriefSources   = 20
	maxBriefSourceURL = 2000
	maxBriefModel     = 100
	maxRunnerError    = 2000
	briefClockSkew    = 5 * time.Minute
)

// loadRunnerKey is the SHA-256 of DASHBOARD_RUNNER_TOKEN, nil (runner API off) when it is unset
// or too short to be a generated secret. Only the variable name is logged.
func loadRunnerKey() *[sha256.Size]byte {
	token := os.Getenv(runnerTokenEnv)
	if token == "" {
		return nil
	}
	if len(token) < minRunnerToken {
		log.Printf("%s is shorter than %d characters; the contest runner API is off", runnerTokenEnv, minRunnerToken)
		return nil
	}
	key := sha256.Sum256([]byte(token))
	return &key
}

// runnerAuthed answers 404 while the runner API is off and 401 unless the request carries the
// runner token as its one Authorization: Bearer header. Hashing both sides first makes the
// comparison constant-time whatever the presented length.
func (s *Server) runnerAuthed(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.runnerKey == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		got := sha256.Sum256([]byte(bearerToken(r)))
		if subtle.ConstantTimeCompare(got[:], s.runnerKey[:]) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "runner token required", http.StatusUnauthorized)
			return
		}
		h(w, r)
	}
}

// bearerToken is the credential of a single "Authorization: Bearer <token>" header, "" otherwise.
func bearerToken(r *http.Request) string {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return ""
	}
	scheme, token, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return token
}

// RunnerContest is a contest waiting for a brief, as it was shown when requested.
type RunnerContest struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	URL         string  `json:"url"`
	End         *string `json:"end"`
	RequestedAt int64   `json:"requestedAt"`
}

func (s *Server) listRunnerContests(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("status") != "pending" {
		http.Error(w, "status must be pending", http.StatusBadRequest)
		return
	}
	rows, err := s.db.QueryContext(r.Context(),
		`SELECT contest_id, title, url, end_at, requested_at FROM contest_briefs WHERE `+briefPending+`
		 ORDER BY requested_at, contest_id LIMIT ?`, maxRunnerPending)
	if err != nil {
		shared.InternalError(w, "list runner contests", err)
		return
	}
	defer rows.Close()

	out := []RunnerContest{}
	for rows.Next() {
		var c RunnerContest
		var end sql.NullString
		if err := rows.Scan(&c.ID, &c.Title, &c.URL, &end, &c.RequestedAt); err != nil {
			shared.InternalError(w, "scan runner contests", err)
			return
		}
		if end.Valid {
			c.End = &end.String
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		shared.InternalError(w, "list runner contests", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, out)
}

// putRunnerBrief stores the brief of a requested contest. Sending the stored brief again changes
// nothing, so a retry neither moves the store time nor answers a request made after it.
func (s *Server) putRunnerBrief(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID           *string   `json:"id"`
		SummaryMD    *string   `json:"summaryMd"`
		Eligibility  *string   `json:"eligibility"`
		Deadline     *string   `json:"deadline"`
		Requirements *[]string `json:"requirements"`
		Judging      *string   `json:"judging"`
		DraftMD      *string   `json:"draftMd"`
		SourceURLs   *[]string `json:"sourceUrls"`
		Backend      *string   `json:"backend"`
		Model        *string   `json:"model"`
		GeneratedAt  *int64    `json:"generatedAt"`
	}
	if tooLarge, err := decodeStrict(w, r, maxRunnerBody, &in); tooLarge {
		http.Error(w, "body too large", http.StatusBadRequest)
		return
	} else if err != nil || in.ID == nil || in.SummaryMD == nil || in.Eligibility == nil || in.Deadline == nil || in.Requirements == nil ||
		in.Judging == nil || in.DraftMD == nil || in.SourceURLs == nil || in.Backend == nil || in.Model == nil || in.GeneratedAt == nil {
		http.Error(w, "body must be a contest brief", http.StatusBadRequest)
		return
	}
	now := time.Now()
	for _, check := range []struct {
		field string
		ok    bool
	}{
		{"id", isContestID(*in.ID)},
		{"summaryMd", textWithin(*in.SummaryMD, 1, maxBriefSummary)},
		{"eligibility", textWithin(*in.Eligibility, 0, maxBriefText)},
		{"deadline", textWithin(*in.Deadline, 0, maxBriefDeadline)},
		{"requirements", len(*in.Requirements) <= maxBriefItems && allWithin(*in.Requirements, 1, maxBriefItem)},
		{"judging", textWithin(*in.Judging, 0, maxBriefText)},
		{"draftMd", textWithin(*in.DraftMD, 0, maxBriefDraft)},
		{"sourceUrls", len(*in.SourceURLs) <= maxBriefSources && allWebURLs(*in.SourceURLs)},
		{"backend", runnerBackendRe.MatchString(*in.Backend)},
		{"model", textWithin(*in.Model, 1, maxBriefModel)},
		{"generatedAt", *in.GeneratedAt > 0 && *in.GeneratedAt <= now.Add(briefClockSkew).UnixMilli()},
	} {
		if !check.ok {
			http.Error(w, "invalid "+check.field, http.StatusBadRequest)
			return
		}
	}
	requirements, err := json.Marshal(*in.Requirements)
	if err != nil {
		shared.InternalError(w, "store contest brief", err)
		return
	}
	sources, err := json.Marshal(*in.SourceURLs)
	if err != nil {
		shared.InternalError(w, "store contest brief", err)
		return
	}

	// stored_at is never before requested_at, so storing always answers the request it is for.
	res, err := s.db.ExecContext(r.Context(),
		`UPDATE contest_briefs SET summary_md = ?1, eligibility = ?2, deadline = ?3, requirements = ?4, judging = ?5,
		   draft_md = ?6, source_urls = ?7, backend = ?8, model = ?9, generated_at = ?10, stored_at = MAX(?11, requested_at)
		 WHERE contest_id = ?12 AND NOT (stored_at IS NOT NULL AND summary_md = ?1 AND eligibility = ?2 AND deadline = ?3
		   AND requirements = ?4 AND judging = ?5 AND draft_md = ?6 AND source_urls = ?7 AND backend = ?8 AND model = ?9
		   AND generated_at = ?10)`,
		*in.SummaryMD, *in.Eligibility, *in.Deadline, string(requirements), *in.Judging, *in.DraftMD, string(sources), *in.Backend,
		*in.Model, *in.GeneratedAt, now.UnixMilli(), *in.ID)
	if err != nil {
		shared.InternalError(w, "store contest brief", err)
		return
	}
	if n, err := res.RowsAffected(); err != nil {
		shared.InternalError(w, "store contest brief", err)
		return
	} else if n == 0 {
		var exists bool
		if err := s.db.QueryRowContext(r.Context(), `SELECT EXISTS (SELECT 1 FROM contest_briefs WHERE contest_id = ?)`, *in.ID).Scan(&exists); err != nil {
			shared.InternalError(w, "store contest brief", err)
			return
		}
		if !exists {
			http.Error(w, "unknown contest", http.StatusNotFound)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// runnerBackendRe is a backend name the runner reports ("claude-code", "deepseek").
var runnerBackendRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,49}$`)

// decodeStrict reads one JSON value of at most limit bytes into v, refusing unknown fields and
// trailing data. tooLarge reports a body over the limit.
func decodeStrict(w http.ResponseWriter, r *http.Request, limit int64, v any) (tooLarge bool, err error) {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	err = dec.Decode(v)
	if err == nil {
		var extra json.RawMessage
		if err = dec.Decode(&extra); err == io.EOF {
			err = nil
		} else if err == nil {
			err = errors.New("trailing data")
		}
	}
	var over *http.MaxBytesError
	return errors.As(err, &over), err
}

// isContestID reports whether id has the shape of a contest id.
func isContestID(id string) bool {
	return len(id) <= maxContestMarkID && contestMarkIDRe.MatchString(id)
}

func textWithin(s string, lo, hi int) bool {
	n := utf8.RuneCountInString(s)
	return n >= lo && n <= hi
}

func allWithin(items []string, lo, hi int) bool {
	for _, s := range items {
		if !textWithin(s, lo, hi) {
			return false
		}
	}
	return true
}

// allWebURLs reports whether every item is an absolute http(s) URL with a host, short enough to store.
func allWebURLs(items []string) bool {
	for _, s := range items {
		u, err := url.Parse(s)
		if err != nil || len(s) > maxBriefSourceURL || u.Host == "" ||
			!(strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")) {
			return false
		}
	}
	return true
}
