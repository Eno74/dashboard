package hackathons

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"dashboard/internal/shared"
)

// The contest harness (Autocontest-Harness on its own VM) is shown on the contests page and in
// Discord from the export it prints to one ssh login (docs/architecture.md '공모전 하네스'). The
// dashboard pulls it every 5 minutes (sooner when the contest bot's panel asks, at most once a
// minute), keeps the latest valid snapshot and each contest's state in SQLite, and reports what
// changed between two snapshots.

const (
	harnessHostEnv       = "DASHBOARD_CONTEST_EXPORT_HOST"
	harnessKeyEnv        = "DASHBOARD_CONTEST_EXPORT_KEY"
	harnessKnownHostsEnv = "DASHBOARD_CONTEST_EXPORT_KNOWN_HOSTS"
	// harnessUser is the VM account whose forced command prints the export.
	harnessUser = "contest-export"
	// harnessSSH is run by its absolute path, not looked up in PATH.
	harnessSSH = "/usr/bin/ssh"

	harnessInterval  = 5 * time.Minute
	harnessTimeout   = 60 * time.Second
	maxHarnessOutput = 1 << 20
	// harnessPullSoonAfter is how long after a pull started PullHarnessSoon may start another.
	harnessPullSoonAfter = time.Minute
)

// harnessHostRe is a host name or IP address; it cannot start with '-' and has no user part.
var harnessHostRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.:-]{0,252}$`)

// harnessPuller is the ssh setting and the alert state of the export pull.
type harnessPuller struct {
	pendingThreads        map[string]pendingThread
	thread                threadAlert
	closeThread           threadClose
	post                  threadPost           // the session replies' poster (SendThreadReplies); nil: none
	upload                threadFile           // the final PDFs' uploader (SendThreadFiles); nil: none
	finalsPage            string               // the dashboard's attention tab, linked for a file Discord cannot take
	attach                bool                 // DISCORD_CONTEST_FINAL_ATTACH: attach final PDFs; otherwise link them
	finalRetry            map[string]time.Time // "<id>/<sha256>" → when a failed final file may be tried again; pull goroutine only
	host, key, knownHosts string
	command               string        // harnessSSH; tests point it at a fake
	timeout               time.Duration // harnessTimeout
	now                   func() time.Time

	// Set by SendHarnessAlerts; send nil: no alerts, panel nil: no panel.
	page  string
	send  func(ctx context.Context, text string) error
	panel func(ctx context.Context)
	// weekly posts a weekly round's message (SendWeeklyRounds); nil: none.
	weekly func(ctx context.Context, nonce, text string) error
	// Lines a failed send left for the next message; only the pull goroutine touches it.
	pending []string

	// wake asks the pull loop for a pull now (PullHarnessSoon); last is when the latest pull
	// started or was asked for.
	wake         chan struct{}
	mu           sync.Mutex
	last         time.Time
	commandTimer *time.Timer
}

// loadHarness reads the DASHBOARD_CONTEST_EXPORT_* settings once. All unset: the pull is off and
// nil is returned. A partial or malformed set also turns it off, logging only variable names.
func loadHarness() *harnessPuller {
	host := strings.TrimSpace(os.Getenv(harnessHostEnv))
	key := strings.TrimSpace(os.Getenv(harnessKeyEnv))
	known := strings.TrimSpace(os.Getenv(harnessKnownHostsEnv))
	if host == "" && key == "" && known == "" {
		return nil
	}
	var bad []string
	if !harnessHostRe.MatchString(host) {
		bad = append(bad, harnessHostEnv)
	}
	// ssh splits UserKnownHostsFile at spaces and expands % and ~ in both paths.
	for name, path := range map[string]string{harnessKeyEnv: key, harnessKnownHostsEnv: known} {
		if !filepath.IsAbs(path) || strings.ContainsAny(path, " \t%~\"'") {
			bad = append(bad, name)
		}
	}
	if len(bad) > 0 {
		log.Printf("contest harness off: %s unset or malformed", strings.Join(bad, ", "))
		return nil
	}
	return &harnessPuller{host: host, key: key, knownHosts: known, command: harnessSSH, timeout: harnessTimeout, now: time.Now,
		wake: make(chan struct{}, 1)}
}

// args are the ssh arguments: no config file, only the given key and pinned host key, no
// prompts, agent, forwarding or remote command (the VM's forced command prints the export).
func (h *harnessPuller) args() []string {
	return h.sshArgs(h.key, harnessUser)
}

func (h *harnessPuller) sshArgs(key, user string) []string {
	return []string{
		"-F", "none",
		"-i", key,
		"-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=yes",
		"-o", "UserKnownHostsFile=" + h.knownHosts,
		"-o", "GlobalKnownHostsFile=/dev/null",
		"-o", "IdentitiesOnly=yes",
		"-o", "IdentityAgent=none",
		"-o", "ConnectTimeout=20",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=2",
		"-o", "ForwardAgent=no",
		"-o", "ForwardX11=no",
		"-o", "ClearAllForwardings=yes",
		"-o", "PermitLocalCommand=no",
		"-o", "LogLevel=ERROR",
		"-T",
		"--", user + "@" + h.host,
	}
}

// fetch runs ssh once and returns the export, or the failure code. The process group is killed
// when the pull runs past the timeout or prints more than the size cap; stderr is dropped (it may
// name the host).
func (h *harnessPuller) fetch(ctx context.Context) ([]byte, *harnessFailure) {
	ctx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, h.command, h.args()...)
	env := []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	if home := os.Getenv("HOME"); home != "" {
		env = append(env, "HOME="+home)
	}
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, failure("unavailable")
	}
	if err := cmd.Start(); err != nil {
		return nil, failure("unavailable")
	}
	out, readErr := io.ReadAll(io.LimitReader(stdout, maxHarnessOutput+1))
	tooLarge := len(out) > maxHarnessOutput
	if tooLarge {
		cancel()
	}
	waitErr := cmd.Wait()
	switch {
	case tooLarge:
		return nil, failure("too_large")
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, failure("timeout")
	case readErr != nil:
		return nil, failure("unreadable")
	}
	var exit *exec.ExitError
	if errors.As(waitErr, &exit) {
		if f, ok := parseHarnessError(out); ok {
			return nil, f
		}
		if exit.ExitCode() == 255 {
			return nil, failure("ssh_failed")
		}
		return nil, failure("exit_status")
	}
	if waitErr != nil {
		return nil, failure("unavailable")
	}
	return out, nil
}

// SendHarnessAlerts makes every pull after this call report the changes it finds through send,
// linking to page (the dashboard's harness tab), and then call panel (the contest bot's panel
// update; nil for none) to show the pull's result. Call it before RunHarness.
func (s *Server) SendHarnessAlerts(page string, send func(ctx context.Context, text string) error, panel func(ctx context.Context)) {
	if s.harness != nil {
		s.harness.page, s.harness.send, s.harness.panel = page, send, panel
	}
}

// RunHarness pulls the export at once and then every 5 minutes, or sooner when PullHarnessSoon
// asks. With the pull off it returns at once; otherwise it never returns.
func (s *Server) RunHarness() {
	h := s.harness
	if h == nil {
		return
	}
	for {
		s.pullHarness(context.Background())
		wait := time.NewTimer(harnessInterval)
		select {
		case <-wait.C:
		case <-h.wake:
			wait.Stop()
		}
	}
}

// PullHarnessSoon asks RunHarness for a pull now (the panel's 새로고침) unless a pull started or
// was asked for in the last minute, so pressing it again and again opens ssh at most once a minute.
func (s *Server) PullHarnessSoon() {
	h := s.harness
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if now := h.now(); now.Sub(h.last) >= harnessPullSoonAfter {
		h.last = now
		select {
		case h.wake <- struct{}{}:
		default:
		}
	}
}

// pullHarness runs one pull: it stores the snapshot or the failure and sends one message with
// whatever changed.
func (s *Server) pullHarness(ctx context.Context) {
	h := s.harness
	now := h.now()
	h.mu.Lock()
	h.last = now
	h.mu.Unlock()
	out, fail := h.fetch(ctx)
	var snap *HarnessSnapshot
	if fail == nil {
		snap, fail = parseHarnessExport(out)
	}
	if fail != nil {
		s.receiveHarnessHost(ctx, fail.host, now)
	} else {
		s.receiveHarnessHost(ctx, snap.host, now)
	}
	var lines []string
	if fail != nil {
		log.Printf("contest harness pull: %s", fail.code)
		since, told, err := s.storeHarnessFailure(ctx, fail.code, now)
		if err != nil {
			log.Printf("contest harness store: %v", err)
			return
		}
		// Told once per run of failures: the line waits in pending until a send goes through.
		if h.send != nil && !told && now.Sub(since) >= harnessFailAlertAfter {
			if _, err := s.db.ExecContext(ctx, `UPDATE harness_export SET failure_told = 1 WHERE id = 1`); err != nil {
				log.Printf("contest harness store: %v", err)
				return
			}
			lines = append(lines, harnessFailingLine(fail.code, since))
		}
	} else {
		prev, told, err := s.storeHarnessSnapshot(ctx, snap, now)
		if err != nil {
			log.Printf("contest harness store: %v", err)
			return
		}
		if told {
			lines = append(lines, harnessRecoveredLine)
		}
		if h.thread != nil {
			h.threadEvents(ctx, prev, snap, func(e HarnessEntry) bool { return s.finalsReady(ctx, e) })
			if h.post != nil {
				s.replyEvents(ctx, snap, now)
			}
			if h.post != nil && h.upload != nil {
				s.finalEvents(ctx, snap, now)
			}
		} else {
			lines = append(lines, harnessEvents(prev, snap, now)...)
		}
		s.weeklyEvent(ctx, snap.weekly, now)
		if s.CommandsEnabled() {
			if line := s.autoStart(ctx); line != "" {
				lines = append(lines, line)
			}
		}
	}
	if h.send != nil {
		h.notify(ctx, lines)
	}
	if h.panel != nil {
		h.panel(ctx)
	}
}

// storeHarnessFailure records a failed pull and returns since when pulls have been failing and
// whether the channel was already told.
func (s *Server) storeHarnessFailure(ctx context.Context, code string, now time.Time) (since time.Time, told bool, err error) {
	var ms int64
	err = s.db.QueryRowContext(ctx,
		`INSERT INTO harness_export (id, attempted_at, error, failing_since) VALUES (1, ?1, ?2, ?1)
		 ON CONFLICT (id) DO UPDATE SET attempted_at = ?1, error = ?2, failing_since = COALESCE(failing_since, ?1)
		 RETURNING failing_since, failure_told`, now.UnixMilli(), code).Scan(&ms, &told)
	return time.UnixMilli(ms), told, err
}

// storeHarnessSnapshot replaces the stored snapshot and each contest's state, and returns the
// previous snapshot (nil before the first or when it no longer reads) and whether the channel
// had been told that pulls were failing.
func (s *Server) storeHarnessSnapshot(ctx context.Context, snap *HarnessSnapshot, now time.Time) (prev *HarnessSnapshot, told bool, err error) {
	body, err := json.Marshal(snap)
	if err != nil {
		return nil, false, err
	}
	ids := make([]string, len(snap.Entries))
	passed := []string{} // "[]", not null, so json_each lists nothing
	for i, e := range snap.Entries {
		ids[i] = e.ID
		if e.State == "gate_pass" {
			passed = append(passed, e.ID)
		}
	}
	passedList, err := json.Marshal(passed)
	if err != nil {
		return nil, false, err
	}
	idList, err := json.Marshal(ids)
	if err != nil {
		return nil, false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()

	var old sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT snapshot, failure_told FROM harness_export WHERE id = 1`).Scan(&old, &told)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, false, err
	}
	if old.Valid {
		prev = new(HarnessSnapshot)
		if json.Unmarshal([]byte(old.String), prev) != nil {
			prev = nil
		}
	}
	at := now.UnixMilli()
	if _, err = tx.ExecContext(ctx,
		`INSERT INTO harness_export (id, snapshot, pulled_at, attempted_at) VALUES (1, ?1, ?2, ?2)
		 ON CONFLICT (id) DO UPDATE SET snapshot = ?1, pulled_at = ?2, attempted_at = ?2, error = NULL,
		   failing_since = NULL, failure_told = 0`, string(body), at); err != nil {
		return nil, false, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM harness_states WHERE contest_id NOT IN (SELECT value FROM json_each(?))`, string(idList)); err != nil {
		return nil, false, err
	}
	// An approval lasts while its contest stays gate-passed.
	if _, err = tx.ExecContext(ctx, `DELETE FROM contest_approvals WHERE contest_id NOT IN (SELECT value FROM json_each(?))`, string(passedList)); err != nil {
		return nil, false, err
	}
	for _, e := range snap.Entries {
		if _, err = tx.ExecContext(ctx,
			`INSERT INTO harness_states (contest_id, state, since) VALUES (?1, ?2, ?3)
			 ON CONFLICT (contest_id) DO UPDATE SET state = ?2, since = CASE WHEN state = ?2 THEN since ELSE ?3 END`,
			e.ID, e.State, at); err != nil {
			return nil, false, err
		}
	}
	return prev, told, tx.Commit()
}

// HarnessView is GET /api/contest-harness: whether the pull is on, the latest valid snapshot with
// when each contest entered its state, and how the latest pull went.
type HarnessView struct {
	NewWorkFrozen *bool                `json:"newWorkFrozen"`
	CanCommand    bool                 `json:"canCommand,omitempty"`
	AutoStart     *AutoStartView       `json:"autoStart,omitempty"` // the owner's only
	Enabled       bool                 `json:"enabled"`
	PulledAt      *int64               `json:"pulledAt"`
	AttemptedAt   *int64               `json:"attemptedAt"`
	Error         *string              `json:"error"`
	FailingSince  *int64               `json:"failingSince"`
	Snapshot      *HarnessSnapshotView `json:"snapshot"`
}

// HarnessSnapshotView is a stored snapshot whose entries carry Since.
type HarnessSnapshotView struct {
	GeneratedAt string             `json:"generatedAt"`
	Counts      map[string]int     `json:"counts"`
	Entries     []HarnessEntryView `json:"entries"`
	Attention   []HarnessAttention `json:"attention"`
}

// HarnessEntryView is an entry with the Unix ms the dashboard first saw it in its state. A
// gate-passed entry carries Tight (launchTight) and, for the owner, Approved (진행).
type HarnessEntryView struct {
	HarnessEntry
	Controls []shared.ContestControl `json:"controls,omitempty"`
	Since    *int64                  `json:"since"`
	Approved bool                    `json:"approved,omitempty"`
	Tight    bool                    `json:"tight,omitempty"`
}

// readHarness reads the stored pull state; Snapshot stays nil before the first valid export.
func (s *Server) readHarness(ctx context.Context) (HarnessView, error) {
	view := HarnessView{Enabled: s.harness != nil}
	if err := s.db.QueryRowContext(ctx, `SELECT action='stop_all' FROM harness_commands
		WHERE contest_id='all' AND action IN ('stop_all','resume_all') AND json_extract(result,'$.ok')=1
		ORDER BY finished_at DESC, rowid DESC LIMIT 1`).Scan(&view.NewWorkFrozen); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return view, err
	}
	var snapshot sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT snapshot, pulled_at, attempted_at, error, failing_since FROM harness_export WHERE id = 1`).
		Scan(&snapshot, &view.PulledAt, &view.AttemptedAt, &view.Error, &view.FailingSince)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !snapshot.Valid) {
		return view, nil
	}
	if err != nil {
		return view, err
	}
	var snap HarnessSnapshot
	if err := json.Unmarshal([]byte(snapshot.String), &snap); err != nil {
		return view, err
	}
	if snap.NewWorkFrozen != nil {
		view.NewWorkFrozen = snap.NewWorkFrozen
	}
	since := map[string]int64{}
	rows, err := s.db.QueryContext(ctx, `SELECT contest_id, since FROM harness_states`)
	if err != nil {
		return view, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var at int64
		if err := rows.Scan(&id, &at); err != nil {
			return view, err
		}
		since[id] = at
	}
	if err := rows.Err(); err != nil {
		return view, err
	}
	out := &HarnessSnapshotView{GeneratedAt: snap.GeneratedAt, Counts: snap.Counts, Attention: snap.Attention,
		Entries: make([]HarnessEntryView, len(snap.Entries))}
	for i, e := range snap.Entries {
		out.Entries[i].HarnessEntry = e
		if at, ok := since[e.ID]; ok {
			out.Entries[i].Since = &at
		}
	}
	view.Snapshot = out
	return view, nil
}

// getHarness answers every account, as the runner status does.
func (s *Server) getHarness(w http.ResponseWriter, r *http.Request, uid int64) {
	view, err := s.readHarness(r.Context())
	if err != nil {
		shared.InternalError(w, "read contest harness", err)
		return
	}
	view.CanCommand = s.commandOwner(r.Context(), uid) != ""
	var approved map[string]bool
	if view.CanCommand {
		auto, err := s.readAutoStart(r.Context())
		if err == nil {
			approved, err = s.readApprovals(r.Context())
		}
		if err != nil {
			shared.InternalError(w, "read contest auto-start", err)
			return
		}
		view.AutoStart = &auto
	}
	if view.Snapshot != nil {
		now := time.Now()
		if s.harness != nil {
			now = s.harness.now()
		}
		attention := groupedAttention(&HarnessSnapshot{Attention: view.Snapshot.Attention})
		for i := range view.Snapshot.Entries {
			e := &view.Snapshot.Entries[i]
			if view.CanCommand {
				e.Controls = controls(e.HarnessEntry, attention[e.ID], s.finalsReady(r.Context(), e.HarnessEntry))
			}
			if e.State == "gate_pass" {
				e.Approved, e.Tight = approved[e.ID], launchTight(e.HarnessEntry, now)
			}
			e.RequestToken = ""
			if !view.CanCommand {
				e.LastReply = nil  // the owner's session talking to the owner
				e.FinalFiles = nil // the owner's signed papers
			}
		}
	}
	shared.WriteJSON(w, http.StatusOK, view)
}

// refreshAfterCommand coalesces successful commands during the pull cooldown.
func (s *Server) refreshAfterCommand() {
	h := s.harness
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.commandTimer != nil {
		return
	}
	delay := harnessPullSoonAfter - h.now().Sub(h.last)
	if delay <= 0 {
		h.last = h.now()
		select {
		case h.wake <- struct{}{}:
		default:
		}
		return
	}
	h.commandTimer = time.AfterFunc(delay, func() { h.mu.Lock(); h.commandTimer = nil; h.mu.Unlock(); s.refreshAfterCommand() })
}
