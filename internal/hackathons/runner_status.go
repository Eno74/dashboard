package hackathons

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"dashboard/internal/shared"
)

// The contest runner's status: PUT /api/runner/status (runner token) stores its latest report and
// the runs it names; GET /api/contest-runner (session) shows them on the contests page. Every
// string is the runner's own text and is shown as text.

const (
	maxRunnerStatusBody = 16 << 10
	keptRunnerRuns      = 20
	shownRunnerRuns     = 10
	// The runner reports at least every 10 minutes; a report older than this no longer says what it does now.
	runnerStaleAfter = 30 * time.Minute
)

// RunnerRun is one finished run of the runner, keyed by At (Unix ms it ended).
type RunnerRun struct {
	At        int64   `json:"at"`
	ContestID *string `json:"contestId"`
	Result    string  `json:"result"`
	Backend   string  `json:"backend"`
	Model     string  `json:"model"`
	Error     string  `json:"error"`
}

// RunnerReport is a validated PUT /api/runner/status body (docs/contest-runner-api.md).
type RunnerReport struct {
	Backend            string     `json:"backend"`
	Model              string     `json:"model"`
	State              string     `json:"state"`
	ContestID          *string    `json:"contestId"`
	FallbackActive     bool       `json:"fallbackActive"`
	FallbackReason     *string    `json:"fallbackReason"`
	CLISignedIn        *bool      `json:"cliSignedIn"`
	CLISignInExpiresAt *int64     `json:"cliSignInExpiresAt"`
	LastError          string     `json:"lastError"`
	LastRun            *RunnerRun `json:"lastRun"`
}

// RunnerRunView is a run as the contests page shows it, with the requested contest's title when known.
type RunnerRunView struct {
	RunnerRun
	ContestTitle *string `json:"contestTitle"`
}

// RunnerStatus is the latest report with when the server received it. Stale: received more than
// 30 minutes ago, so State no longer tells what the runner is doing.
type RunnerStatus struct {
	RunnerReport
	ReceivedAt   int64           `json:"receivedAt"`
	Stale        bool            `json:"stale"`
	ContestTitle *string         `json:"contestTitle"`
	Runs         []RunnerRunView `json:"runs"`
}

// nullableJSON decodes a field that must be present but may be null. present is false when the
// field was left out; a value of the wrong shape is an error.
func nullableJSON(raw json.RawMessage, v any) (present, null bool, err error) {
	if len(raw) == 0 {
		return false, false, nil
	}
	if bytes.Equal(raw, []byte("null")) {
		return true, true, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return true, false, dec.Decode(v)
}

var errRunnerStatusShape = errors.New("body must be a runner status")

// fieldError is a field that broke its limit; the message is "invalid <field>".
type fieldError string

func (f fieldError) Error() string { return "invalid " + string(f) }

// parseRunnerStatus reads and checks a status body; the error text is the 400 message.
func parseRunnerStatus(w http.ResponseWriter, r *http.Request, now time.Time) (RunnerReport, error) {
	var in struct {
		Backend            *string         `json:"backend"`
		Model              *string         `json:"model"`
		State              *string         `json:"state"`
		ContestID          json.RawMessage `json:"contestId"`
		FallbackActive     *bool           `json:"fallbackActive"`
		FallbackReason     json.RawMessage `json:"fallbackReason"`
		CLISignedIn        json.RawMessage `json:"cliSignedIn"`
		CLISignInExpiresAt json.RawMessage `json:"cliSignInExpiresAt"`
		LastError          *string         `json:"lastError"`
		LastRun            json.RawMessage `json:"lastRun"`
	}
	if tooLarge, err := decodeStrict(w, r, maxRunnerStatusBody, &in); tooLarge {
		return RunnerReport{}, errors.New("body too large")
	} else if err != nil || in.Backend == nil || in.Model == nil || in.State == nil || in.FallbackActive == nil || in.LastError == nil {
		return RunnerReport{}, errRunnerStatusShape
	}
	out := RunnerReport{Backend: *in.Backend, Model: *in.Model, State: *in.State, FallbackActive: *in.FallbackActive, LastError: *in.LastError}
	var contestID, reason string
	var signedIn bool
	var expires int64
	var run struct {
		At        *int64          `json:"at"`
		ContestID json.RawMessage `json:"contestId"`
		Result    *string         `json:"result"`
		Backend   *string         `json:"backend"`
		Model     *string         `json:"model"`
		Error     *string         `json:"error"`
	}
	var runContest string
	fields := []struct {
		raw json.RawMessage
		v   any
		set func()
	}{
		{in.ContestID, &contestID, func() { out.ContestID = &contestID }},
		{in.FallbackReason, &reason, func() { out.FallbackReason = &reason }},
		{in.CLISignedIn, &signedIn, func() { out.CLISignedIn = &signedIn }},
		{in.CLISignInExpiresAt, &expires, func() { out.CLISignInExpiresAt = &expires }},
		{in.LastRun, &run, func() { out.LastRun = &RunnerRun{} }},
	}
	for _, f := range fields {
		present, null, err := nullableJSON(f.raw, f.v)
		if !present || err != nil {
			return RunnerReport{}, errRunnerStatusShape
		}
		if !null {
			f.set()
		}
	}
	if out.LastRun != nil {
		if run.At == nil || run.Result == nil || run.Backend == nil || run.Model == nil || run.Error == nil {
			return RunnerReport{}, errRunnerStatusShape
		}
		present, null, err := nullableJSON(run.ContestID, &runContest)
		if !present || err != nil {
			return RunnerReport{}, errRunnerStatusShape
		}
		*out.LastRun = RunnerRun{At: *run.At, Result: *run.Result, Backend: *run.Backend, Model: *run.Model, Error: *run.Error}
		if !null {
			out.LastRun.ContestID = &runContest
		}
	}

	running := out.State == "running"
	checks := []struct {
		field string
		ok    bool
	}{
		{"backend", runnerBackendRe.MatchString(out.Backend)},
		{"model", textWithin(out.Model, 0, maxBriefModel)},
		{"state", running || out.State == "idle" || out.State == "error"},
		{"contestId", (out.ContestID != nil) == running && (out.ContestID == nil || isContestID(*out.ContestID))},
		{"fallbackReason", (out.FallbackReason != nil) == out.FallbackActive && (out.FallbackReason == nil ||
			*out.FallbackReason == "limit-reached" || *out.FallbackReason == "not-signed-in" || *out.FallbackReason == "error" || *out.FallbackReason == "other")},
		{"cliSignInExpiresAt", out.CLISignInExpiresAt == nil || *out.CLISignInExpiresAt > 0},
		{"lastError", textWithin(out.LastError, 0, maxRunnerError)},
	}
	if run := out.LastRun; run != nil {
		checks = append(checks, []struct {
			field string
			ok    bool
		}{
			{"lastRun.at", run.At > 0 && run.At <= now.Add(briefClockSkew).UnixMilli()},
			{"lastRun.contestId", run.ContestID == nil || isContestID(*run.ContestID)},
			{"lastRun.result", run.Result == "ok" || run.Result == "failed" || run.Result == "skipped"},
			{"lastRun.backend", runnerBackendRe.MatchString(run.Backend)},
			{"lastRun.model", textWithin(run.Model, 0, maxBriefModel)},
			{"lastRun.error", textWithin(run.Error, 0, maxRunnerError)},
		}...)
	}
	for _, c := range checks {
		if !c.ok {
			return RunnerReport{}, fieldError(c.field)
		}
	}
	return out, nil
}

func (s *Server) putRunnerStatus(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	report, err := parseRunnerStatus(w, r, now)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	body, err := json.Marshal(report)
	if err != nil {
		shared.InternalError(w, "store runner status", err)
		return
	}
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		shared.InternalError(w, "store runner status", err)
		return
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(r.Context(),
		`INSERT INTO runner_status (id, received_at, report) VALUES (1, ?, ?)
		 ON CONFLICT (id) DO UPDATE SET received_at = excluded.received_at, report = excluded.report`, now.UnixMilli(), string(body)); err != nil {
		shared.InternalError(w, "store runner status", err)
		return
	}
	if run := report.LastRun; run != nil {
		if _, err := tx.ExecContext(r.Context(),
			`INSERT INTO runner_runs (at, received_at, contest_id, result, backend, model, error) VALUES (?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT (at) DO NOTHING`, run.At, now.UnixMilli(), run.ContestID, run.Result, run.Backend, run.Model, run.Error); err != nil {
			shared.InternalError(w, "store runner status", err)
			return
		}
		if _, err := tx.ExecContext(r.Context(),
			`DELETE FROM runner_runs WHERE at NOT IN (SELECT at FROM runner_runs ORDER BY at DESC LIMIT ?)`, keptRunnerRuns); err != nil {
			shared.InternalError(w, "store runner status", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		shared.InternalError(w, "store runner status", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// getRunnerStatus answers null when the runner has never reported.
func (s *Server) getRunnerStatus(w http.ResponseWriter, r *http.Request, _ int64) {
	var out RunnerStatus
	var report string
	err := s.db.QueryRowContext(r.Context(),
		`SELECT rs.received_at, rs.report, cb.title FROM runner_status rs
		 LEFT JOIN contest_briefs cb ON cb.contest_id = json_extract(rs.report, '$.contestId') WHERE rs.id = 1`).Scan(&out.ReceivedAt, &report, &out.ContestTitle)
	if errors.Is(err, sql.ErrNoRows) {
		shared.WriteJSON(w, http.StatusOK, nil)
		return
	}
	if err == nil {
		err = json.Unmarshal([]byte(report), &out.RunnerReport)
	}
	if err != nil {
		shared.InternalError(w, "read runner status", err)
		return
	}
	out.Stale = time.Since(time.UnixMilli(out.ReceivedAt)) > runnerStaleAfter

	rows, err := s.db.QueryContext(r.Context(),
		`SELECT rr.at, rr.contest_id, rr.result, rr.backend, rr.model, rr.error, cb.title FROM runner_runs rr
		 LEFT JOIN contest_briefs cb ON cb.contest_id = rr.contest_id ORDER BY rr.at DESC LIMIT ?`, shownRunnerRuns)
	if err != nil {
		shared.InternalError(w, "read runner runs", err)
		return
	}
	defer rows.Close()
	out.Runs = []RunnerRunView{}
	for rows.Next() {
		var run RunnerRunView
		if err := rows.Scan(&run.At, &run.ContestID, &run.Result, &run.Backend, &run.Model, &run.Error, &run.ContestTitle); err != nil {
			shared.InternalError(w, "scan runner runs", err)
			return
		}
		out.Runs = append(out.Runs, run)
	}
	if err := rows.Err(); err != nil {
		shared.InternalError(w, "read runner runs", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, out)
}
