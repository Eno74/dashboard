package hackathons

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"dashboard/internal/shared"
)

// Which gate-passed contests the owner chose to run (진행; without a row a contest is on hold,
// 보류) and the auto-start switch (docs/architecture.md '공모전 명령'). With the switch on, each
// successful pull launches the approved gate-passed contest with the nearest deadline when nothing
// is routed or running and new work is known not to be frozen: one contest at a time, never one
// the owner did not approve, never one whose deadline is closer than its level needs.

const (
	// autoStartBy is the Command.By of the launches auto-start sends.
	autoStartBy = "dashboard:auto-start"
	// autoStartPending is how long auto-start waits for a contest it launched to leave gate_pass
	// before it stops with autoStartStuck.
	autoStartPending = 30 * time.Minute
	autoStartStuck   = "not_started"
)

// levelMinDays is how many days before the deadline a contest of each level needs. Any other level
// and an unset one need the most.
var levelMinDays = map[int]int{1: 2, 2: 5, 3: 10, 4: 14, 5: 30}

const maxMinDays = 30

// launchTight reports whether e's deadline is closer than its level needs (마감 빠듯): a deadline
// that does not read as a date counts as tight, no deadline as not.
func launchTight(e HarnessEntry, now time.Time) bool {
	if e.Deadline == nil {
		return false
	}
	need := maxMinDays
	if e.Level != nil {
		if d, ok := levelMinDays[*e.Level]; ok {
			need = d
		}
	}
	days, ok := harnessDays(e.Deadline, now)
	return !ok || days < need
}

// AutoStartView is the auto-start switch as GET /api/contest-harness shows it to the owner.
// StoppedCode is the command result code that turned it off (with StoppedAt); LaunchedID and
// LaunchedAt are its latest accepted launch.
type AutoStartView struct {
	Enabled     bool    `json:"enabled"`
	StoppedCode *string `json:"stoppedCode"`
	StoppedAt   *int64  `json:"stoppedAt"`
	LaunchedID  *string `json:"launchedId"`
	LaunchedAt  *int64  `json:"launchedAt"`
}

func (s *Server) readAutoStart(ctx context.Context) (AutoStartView, error) {
	var v AutoStartView
	err := s.db.QueryRowContext(ctx, `SELECT enabled, stopped_code, stopped_at, launched_id, launched_at FROM contest_autostart WHERE id = 1`).
		Scan(&v.Enabled, &v.StoppedCode, &v.StoppedAt, &v.LaunchedID, &v.LaunchedAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return v, err
}

// readApprovals is the set of contest ids the owner chose to run.
func (s *Server) readApprovals(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT contest_id FROM contest_approvals`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// AutoStartEnabled reports whether auto-start is on (false when it cannot be read): the contest
// bot's panel labels its switch with it.
func (s *Server) AutoStartEnabled() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	v, err := s.readAutoStart(ctx)
	if err != nil {
		log.Printf("contest auto-start: %v", err)
	}
	return v.Enabled
}

// SetAutoStart turns auto-start on or off for the owner (the progress tab and the contest bot's
// panel) and clears the code that stopped it. Turning it on asks for a pull, after which it runs.
func (s *Server) SetAutoStart(ctx context.Context, on bool) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO contest_autostart (id, enabled) VALUES (1, ?1)
		 ON CONFLICT (id) DO UPDATE SET enabled = ?1, stopped_code = NULL, stopped_at = NULL`, on)
	if err == nil {
		s.auto.clear.Store(true)
		if on {
			s.PullHarnessSoon()
		}
	}
	return err
}

// putAutoStart is PUT /api/contest-harness/auto-start {"enabled": bool}, the owner's only.
func (s *Server) putAutoStart(w http.ResponseWriter, r *http.Request, uid int64) {
	if s.commandOwner(r.Context(), uid) == "" {
		http.Error(w, "owner required", http.StatusForbidden)
		return
	}
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if !readSmallJSON(w, r, &in) || in.Enabled == nil {
		http.Error(w, "invalid auto-start", http.StatusBadRequest)
		return
	}
	if err := s.SetAutoStart(r.Context(), *in.Enabled); err != nil {
		shared.InternalError(w, "set contest auto-start", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// putApproval is PUT /api/contest-harness/approvals/{id} {"approved": bool}, the owner's only:
// true marks a contest that is gate_pass in the stored snapshot to run (진행), false puts it back on
// hold (보류). 404 when the contest is not gate-passed.
func (s *Server) putApproval(w http.ResponseWriter, r *http.Request, uid int64) {
	if s.commandOwner(r.Context(), uid) == "" {
		http.Error(w, "owner required", http.StatusForbidden)
		return
	}
	id := r.PathValue("id")
	var in struct {
		Approved *bool `json:"approved"`
	}
	if !isHarnessID(id) || !readSmallJSON(w, r, &in) || in.Approved == nil {
		http.Error(w, "invalid approval", http.StatusBadRequest)
		return
	}
	if !*in.Approved {
		if _, err := s.db.ExecContext(r.Context(), `DELETE FROM contest_approvals WHERE contest_id = ?`, id); err != nil {
			shared.InternalError(w, "store contest approval", err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	view, err := s.readHarness(r.Context())
	if err != nil {
		shared.InternalError(w, "read contest harness", err)
		return
	}
	if view.Snapshot == nil || !slices.ContainsFunc(view.Snapshot.Entries, func(e HarnessEntryView) bool { return e.ID == id && e.State == "gate_pass" }) {
		http.Error(w, "not a gate-passed contest", http.StatusNotFound)
		return
	}
	if _, err := s.db.ExecContext(r.Context(),
		`INSERT INTO contest_approvals (contest_id, approved_at) VALUES (?, ?) ON CONFLICT (contest_id) DO NOTHING`,
		id, time.Now().UnixMilli()); err != nil {
		shared.InternalError(w, "store contest approval", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// readSmallJSON reads one strict JSON object of at most 1 KiB into v.
func readSmallJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<10))
	return err == nil && utf8.Valid(body) && strictJSON(body, v) == nil
}

// autoStartChoice decides one pull's auto-start from the stored view: launch an entry, stop with a
// code, or neither (wait). It waits while auto-start is off, new work is frozen or not yet known
// not to be, a contest is routed or running, or the contest it launched last is still gate_pass
// since before that launch (and stops with autoStartStuck once that took autoStartPending). The
// launch is the approved gate_pass contest that is not tight with the nearest deadline (none
// last), then the higher priority, then by title and id.
func autoStartChoice(v HarnessView, approved map[string]bool, auto AutoStartView, now time.Time) (launch *HarnessEntry, stop string) {
	if !auto.Enabled || v.Snapshot == nil || v.NewWorkFrozen == nil || *v.NewWorkFrozen {
		return nil, ""
	}
	var candidates []HarnessEntry
	for _, e := range v.Snapshot.Entries {
		switch {
		case e.State == "routed" || e.State == "running":
			return nil, ""
		case auto.LaunchedID != nil && auto.LaunchedAt != nil && e.ID == *auto.LaunchedID && e.State == "gate_pass" &&
			(e.Since == nil || *e.Since <= *auto.LaunchedAt):
			if now.Sub(time.UnixMilli(*auto.LaunchedAt)) < autoStartPending {
				return nil, ""
			}
			stop = autoStartStuck
		case e.State == "gate_pass" && approved[e.ID] && !launchTight(e.HarnessEntry, now):
			candidates = append(candidates, e.HarnessEntry)
		}
	}
	if stop != "" || len(candidates) == 0 {
		return nil, stop
	}
	first := slices.MinFunc(candidates, func(x, y HarnessEntry) int {
		switch {
		case x.Deadline == nil && y.Deadline != nil:
			return 1
		case x.Deadline != nil && y.Deadline == nil:
			return -1
		case x.Deadline != nil && *x.Deadline != *y.Deadline:
			return cmp.Compare(*x.Deadline, *y.Deadline)
		}
		px, py := -1e18, -1e18
		if x.Priority != nil {
			px = *x.Priority
		}
		if y.Priority != nil {
			py = *y.Priority
		}
		return cmp.Or(cmp.Compare(py, px), cmp.Compare(x.Title, y.Title), cmp.Compare(x.ID, y.ID))
	})
	return &first, ""
}

// The backoffs of auto-start: a contest the harness answered wrong_state is skipped for
// wrongStateHold, and its approval dropped after wrongStateLimit such answers in a row; capacity
// and busy pause every launch for capacityPause, doubling with each such answer in a row up to
// capacityPauseMax.
const (
	wrongStateHold   = time.Hour
	wrongStateLimit  = 3
	capacityPause    = 15 * time.Minute
	capacityPauseMax = 2 * time.Hour
)

// autoStartState is what auto-start keeps in memory between pulls. pending is a write to
// contest_autostart that failed: until it goes through, auto-start counts as off and launches
// nothing. Only the pull goroutine touches it; SetAutoStart (the owner) asks it to start afresh
// through clear, so the owner never waits on a launch in flight.
type autoStartState struct {
	clear      atomic.Bool
	pending    func(context.Context) error
	pauseUntil time.Time
	busyRun    int                  // capacity or busy answers in a row
	holdUntil  map[string]time.Time // contest id → skipped until
	wrongRun   map[string]int       // contest id → wrong_state answers in a row
}

func (a *autoStartState) reset() {
	a.pending, a.pauseUntil, a.busyRun, a.holdUntil, a.wrongRun = nil, time.Time{}, 0, nil, nil
}

// autoStart runs auto-start after a stored pull and returns the line to tell the channel ("" for
// none): the launch it sent, or why it stopped. capacity and busy pause launches (growing), and
// wrong_state holds that contest for an hour and drops its approval after three in a row; any
// other failure turns auto-start off with its code.
func (s *Server) autoStart(ctx context.Context) string {
	a := &s.auto
	if a.clear.Swap(false) {
		a.reset()
	}
	now := s.harness.now()
	if a.pending != nil {
		if err := a.pending(ctx); err != nil {
			log.Printf("contest auto-start: %v", err)
			return ""
		}
		a.pending = nil
	}
	auto, err := s.readAutoStart(ctx)
	if err != nil || !auto.Enabled {
		if err != nil {
			log.Printf("contest auto-start: %v", err)
		}
		return ""
	}
	if now.Before(a.pauseUntil) {
		return ""
	}
	view, err := s.readHarness(ctx)
	if err != nil {
		log.Printf("contest auto-start: %v", err)
		return ""
	}
	approved, err := s.readApprovals(ctx)
	if err != nil {
		log.Printf("contest auto-start: %v", err)
		return ""
	}
	for id, until := range a.holdUntil {
		if now.Before(until) {
			delete(approved, id)
		} else {
			delete(a.holdUntil, id)
		}
	}
	launch, stop := autoStartChoice(view, approved, auto, now)
	if stop != "" {
		s.stopAutoStart(ctx, stop)
		return "⚠️ 자동 시작을 멈췄습니다: 시작을 보낸 공모전이 30분 동안 시작되지 않았습니다 (`" + stop + "`). 진행 탭에서 다시 켤 수 있습니다."
	}
	if launch == nil {
		return ""
	}
	r := s.ExecuteCommand(ctx, Command{RequestID: newRequestID(), ID: launch.ID, Action: "launch", By: autoStartBy})
	if r.Code != "capacity" && r.Code != "busy" {
		a.busyRun = 0
	}
	if r.Code != "wrong_state" {
		delete(a.wrongRun, launch.ID)
	}
	switch r.Code {
	case "ok", "duplicate":
		id, at := launch.ID, now.UnixMilli()
		a.write(ctx, func(ctx context.Context) error {
			_, err := s.db.ExecContext(ctx, `UPDATE contest_autostart SET launched_id = ?, launched_at = ? WHERE id = 1`, id, at)
			return err
		})
		return "▶️ 자동 시작: " + entryName(*launch)
	case "capacity", "busy":
		a.busyRun++
		a.pauseUntil = now.Add(min(capacityPause<<(a.busyRun-1), capacityPauseMax))
		return ""
	case "wrong_state":
		if a.holdUntil == nil {
			a.holdUntil, a.wrongRun = map[string]time.Time{}, map[string]int{}
		}
		a.holdUntil[launch.ID] = now.Add(wrongStateHold)
		if a.wrongRun[launch.ID]++; a.wrongRun[launch.ID] < wrongStateLimit {
			return ""
		}
		delete(a.wrongRun, launch.ID)
		if _, err := s.db.ExecContext(ctx, `DELETE FROM contest_approvals WHERE contest_id = ?`, launch.ID); err != nil {
			log.Printf("contest auto-start: %v", err)
			return ""
		}
		return fmt.Sprintf("⚠️ 자동 시작: %s 시작이 %d번 연속 `wrong_state`라 진행 선택을 보류로 되돌렸습니다.", entryName(*launch), wrongStateLimit)
	}
	s.stopAutoStart(ctx, r.Code)
	return "⚠️ 자동 시작을 멈췄습니다: " + entryName(*launch) + " 시작 실패 (`" + r.Code + "`). 진행 탭에서 다시 켤 수 있습니다."
}

// write runs a write to contest_autostart; when it fails it is kept in pending, which holds
// auto-start off until it goes through.
func (a *autoStartState) write(ctx context.Context, w func(context.Context) error) {
	if err := w(ctx); err != nil {
		log.Printf("contest auto-start: %v", err)
		a.pending = w
	}
}

// stopAutoStart turns auto-start off with the code that stopped it.
func (s *Server) stopAutoStart(ctx context.Context, code string) {
	log.Printf("contest auto-start stopped: %s", code)
	at := s.harness.now().UnixMilli()
	s.auto.write(ctx, func(ctx context.Context) error {
		_, err := s.db.ExecContext(ctx, `UPDATE contest_autostart SET enabled = 0, stopped_code = ?, stopped_at = ? WHERE id = 1`, code, at)
		return err
	})
}

// newRequestID is a random UUID v4, the request_id of a command.
func newRequestID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
