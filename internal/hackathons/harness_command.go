package hackathons

import (
	"bytes"
	"context"
	"crypto/sha256"
	"dashboard/internal/shared"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

type Command = shared.Command
type CommandResult = shared.CommandResult

var requestUUID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")

type commandChannel struct {
	key    string
	mu     sync.Mutex
	active map[string]bool
}

func loadCommand() *commandChannel {
	key := os.Getenv("DASHBOARD_CONTEST_COMMAND_KEY")
	if !filepath.IsAbs(key) || strings.ContainsAny(key, " \t\r\n%~\"'") {
		return nil
	}
	return &commandChannel{key: key, active: map[string]bool{}}
}
func (s *Server) commandOwner(ctx context.Context, uid int64) string {
	if s.commands == nil || s.harness == nil || s.owner == "" {
		return ""
	}
	var email string
	if s.db.QueryRowContext(ctx, "SELECT email FROM users WHERE id=?", uid).Scan(&email) != nil || !strings.EqualFold(s.owner, email) {
		return ""
	}
	return email
}
func (s *Server) postCommand(w http.ResponseWriter, r *http.Request, uid int64) {
	email := s.commandOwner(r.Context(), uid)
	if email == "" {
		http.Error(w, "owner required", 403)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	var c Command
	if err != nil || !utf8.Valid(body) || strictJSON(body, &c) != nil || c.By != "" || c.Version != 0 {
		http.Error(w, "invalid command", 400)
		return
	}
	if !validCommand(c) {
		http.Error(w, "invalid command", 400)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(100 * time.Second))
	c.By = "dashboard:" + email
	result := s.ExecuteCommand(r.Context(), c)
	shared.WriteJSON(w, 200, result)
}
func validCommand(c Command) bool {
	if !requestUUID.MatchString(c.RequestID) || !isHarnessID(c.ID) || utf8.RuneCountInString(c.Text) > 4000 || (c.Action == "gate" || c.Action == "stop_all" || c.Action == "resume_all") != (c.ID == "all") {
		return false
	}
	if (c.Action == "choose_concept" && (c.Concept < 1 || c.Concept > 3)) || (c.Action != "choose_concept" && c.Concept != 0) || (c.Action == "approve_submit") != (c.Expected != "") {
		return false
	}
	switch c.Action {
	case "answer", "approve_plan", "approve_submit", "skip":
		return strings.TrimSpace(c.Text) != ""
	case "choose_concept", "launch", "gate", "stop", "stop_all", "resume_all":
		return true
	}
	return false
}
func (s *Server) ExecuteCommand(ctx context.Context, c Command) CommandResult {
	fail := func(code, msg string) CommandResult {
		return CommandResult{Version: 1, RequestID: c.RequestID, Code: code, Message: msg}
	}
	c.Version = 1
	raw, err := json.Marshal(c)
	if err != nil || len(raw) > 16<<10 || !validCommand(c) {
		return fail("bad_request", "입력을 확인해 주세요.")
	}
	h, ch := s.harness, s.commands
	if h == nil || ch == nil {
		return fail("harness_error", "명령 연동이 꺼져 있습니다.")
	}
	lockID := c.ID
	if c.Action == "gate" {
		lockID = ":gate"
	}
	ch.mu.Lock()
	if ch.active[lockID] {
		ch.mu.Unlock()
		return fail("busy", "처리 중인 명령이 있습니다.")
	}
	ch.active[lockID] = true
	ch.mu.Unlock()
	defer func() { ch.mu.Lock(); delete(ch.active, lockID); ch.mu.Unlock() }()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
	defer cancel()
	// Hash the intent without the delivery UUID so rapid repeat presses can
	// return the first result without storing the owner's words.
	intent := c
	intent.RequestID = ""
	encodedIntent, _ := json.Marshal(intent)
	fingerprint := sha256.Sum256(encodedIntent)
	var saved sql.NullString
	var same bool
	err = s.db.QueryRowContext(ctx, "SELECT payload=?,result FROM harness_commands WHERE request_id=?", fingerprint[:], c.RequestID).Scan(&same, &saved)
	switch {
	case err == nil:
		if !same {
			return fail("bad_request", "다른 요청이 같은 번호를 사용했습니다.")
		}
		var result CommandResult
		if saved.Valid && json.Unmarshal([]byte(saved.String), &result) == nil {
			return result
		}
		// A previous process may have stopped after sending this request. The VM
	// deduplicates the same UUID even when the dashboard lost its reply.
	case !errors.Is(err, sql.ErrNoRows):
		return fail("harness_error", "요청 기록을 읽지 못했습니다.")
	}
	if !same && c.ID != "all" {
		var previous string
		err := s.db.QueryRowContext(ctx, "SELECT result FROM harness_commands WHERE contest_id=? AND payload=? AND finished_at>=? AND result IS NOT NULL ORDER BY finished_at DESC LIMIT 1", c.ID, fingerprint[:], time.Now().Add(-3*time.Second).UnixMilli()).Scan(&previous)
		if err == nil {
			var result CommandResult
			if json.Unmarshal([]byte(previous), &result) != nil {
				return fail("harness_error", "요청 기록을 읽지 못했습니다.")
			}
			result.RequestID = c.RequestID
			body, _ := json.Marshal(result)
			if _, err := s.db.ExecContext(ctx, "INSERT INTO harness_commands(request_id,contest_id,created_at,payload,result,finished_at) VALUES(?1,?2,?3,?4,?5,?3)", c.RequestID, c.ID, time.Now().UnixMilli(), fingerprint[:], string(body)); err != nil {
				return fail("harness_error", "요청을 기록하지 못했습니다.")
			}
			return result
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fail("harness_error", "요청 기록을 읽지 못했습니다.")
		}
	}
	if !same && c.Action == "gate" {
		var recent bool
		if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM harness_commands WHERE contest_id='all' AND (action IS NULL OR action='gate') AND created_at>?)", time.Now().Add(-10*time.Minute).UnixMilli()).Scan(&recent); err != nil {
			return fail("harness_error", "요청 기록을 읽지 못했습니다.")
		}
		if recent {
			return fail("busy", "게이트는 10분마다 실행할 수 있습니다.")
		}
	}
	if !same && c.Action == "approve_submit" {
		view, err := s.readHarness(ctx)
		eligible := false
		if err == nil && view.Snapshot != nil {
			for _, e := range view.Snapshot.Entries {
				// The token binds the approval to the listed final files; all of them must have gone to the owner.
				if e.ID == c.ID && e.State == "awaiting_approval" && e.ApprovalEligible && e.RequestToken == c.Expected &&
					(len(e.FinalFiles) == 0 || s.finalsReady(ctx, e.HarnessEntry)) {
					eligible = true
					break
				}
			}
		}
		if !eligible {
			return fail("stale_request", "승인 요청이 바뀌었습니다.")
		}
	}
	if _, err = s.db.ExecContext(ctx, "INSERT INTO harness_commands(request_id,contest_id,created_at,payload,action) VALUES(?,?,?,?,?) ON CONFLICT(request_id) DO NOTHING", c.RequestID, c.ID, time.Now().UnixMilli(), fingerprint[:], c.Action); err != nil {
		return fail("harness_error", "요청을 기록하지 못했습니다.")
	}
	result := fail("harness_error", "명령 결과를 확인할 수 없습니다.")
	if out, exitOK, ok := s.runCommand(ctx, raw, 16384); ok {
		var wire CommandResult
		var fields map[string]json.RawMessage
		complete := utf8.Valid(out) && json.Unmarshal(out, &fields) == nil && fields["state"] != nil && (string(fields["ok"]) == "true" || string(fields["ok"]) == "false")
		if complete && strictJSON(out, &wire) == nil && wire.Version == 1 && wire.RequestID == c.RequestID && wire.OK == exitOK && validResult(wire) {
			result = wire
		}
	}
	if ctx.Err() == context.DeadlineExceeded {
		result = fail("timeout", "명령 응답 시간이 지났습니다.")
	}
	body, _ := json.Marshal(result)
	storeCtx, done := context.WithTimeout(context.Background(), 2*time.Second)
	defer done()
	if _, err = s.db.ExecContext(storeCtx, "UPDATE harness_commands SET result=?, finished_at=? WHERE request_id=?", string(body), time.Now().UnixMilli(), c.RequestID); err != nil {
		return fail("harness_error", "명령 결과를 기록하지 못했습니다.")
	}
	if result.OK {
		s.refreshAfterCommand()
	}
	return result
}

// runCommand writes raw to the command channel's forced command over ssh and returns its stdout
// when it was read whole within limit bytes and the command exited 0 (exitOK) or 1 (a refusal).
// More output kills the process group, as does ctx ending; stderr is dropped.
func (s *Server) runCommand(ctx context.Context, raw []byte, limit int) (out []byte, exitOK, ok bool) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.harness.command, s.harness.sshArgs(s.commands.key, "contest-command")...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.Stdin = bytes.NewReader(raw)
	cmd.WaitDelay = time.Second
	pipe, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil, false, false
	}
	out, readErr := io.ReadAll(io.LimitReader(pipe, int64(limit)+1))
	if len(out) > limit {
		cancel()
	}
	waitErr := cmd.Wait()
	var exit *exec.ExitError
	if readErr != nil || len(out) > limit || (waitErr != nil && !(errors.As(waitErr, &exit) && exit.ExitCode() == 1)) {
		return nil, false, false
	}
	return out, waitErr == nil, true
}

func validResult(r CommandResult) bool {
	if !harnessText(r.Message, 1, 1000, false) || (r.State != nil && !harnessStateRe.MatchString(*r.State)) {
		return false
	}
	switch r.Code {
	case "ok":
		return r.OK
	case "duplicate":
		return true
	case "bad_request", "unknown_id", "wrong_state", "stale_request", "busy", "capacity", "harness_error", "timeout":
		return !r.OK
	}
	return false
}
