package hackathons

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"dashboard/internal/testutil"
)

// statusBody is a valid running-on-fallback report with change applied (nil value: JSON null,
// a "-" prefixed key: field left out).
func statusBody(change map[string]any) string {
	m := map[string]any{
		"backend": "deepseek", "model": "deepseek-chat", "state": "running", "contestId": "devpost:1",
		"fallbackActive": true, "fallbackReason": "limit-reached", "cliSignedIn": true, "cliSignInExpiresAt": 1766000000000,
		"lastError": "usage limit <b>reached</b>",
		"lastRun":   map[string]any{"at": 1764000300000, "contestId": "devpost:0", "result": "ok", "backend": "claude-code", "model": "claude-sonnet-4-5", "error": ""},
	}
	for k, v := range change {
		if field, ok := strings.CutPrefix(k, "-"); ok {
			delete(m, field)
		} else {
			m[k] = v
		}
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func runnerStatus(t *testing.T, h http.Handler) *RunnerStatus {
	t.Helper()
	rec := testutil.Do(h, "GET", "/api/contest-runner", "")
	testutil.Expect(t, rec, http.StatusOK)
	var out *RunnerStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func putStatus(t *testing.T, runner http.Handler, body string) {
	t.Helper()
	testutil.Expect(t, runnerDo(runner, "PUT", "/api/runner/status", runnerAuth, body), http.StatusNoContent)
}

func TestRunnerStatusRoundTrip(t *testing.T) {
	s, user, runner := newRunnerServer(t)
	testutil.Expect(t, testutil.Do(user, "GET", "/api/contest-runner", ""), http.StatusOK)
	if got := runnerStatus(t, user); got != nil {
		t.Fatalf("never reported = %+v", got)
	}
	requestBrief(t, user, "devpost:1")

	putStatus(t, runner, statusBody(nil))
	got := runnerStatus(t, user)
	if got == nil || got.Stale || got.Backend != "deepseek" || got.State != "running" || *got.ContestID != "devpost:1" ||
		got.ContestTitle == nil || *got.ContestTitle != "Contest devpost:1" || !got.FallbackActive || *got.FallbackReason != "limit-reached" ||
		!*got.CLISignedIn || *got.CLISignInExpiresAt != 1766000000000 || got.LastError != "usage limit <b>reached</b>" {
		t.Fatalf("status = %+v", got)
	}
	wantRun := RunnerRunView{RunnerRun: RunnerRun{At: 1764000300000, ContestID: got.Runs[0].ContestID, Result: "ok", Backend: "claude-code", Model: "claude-sonnet-4-5"}}
	if len(got.Runs) != 1 || *got.Runs[0].ContestID != "devpost:0" || !reflect.DeepEqual(got.Runs[0], wantRun) {
		t.Fatalf("runs = %+v", got.Runs)
	}

	// The same report again keeps one run; an idle report on the main backend replaces the state.
	putStatus(t, runner, statusBody(nil))
	putStatus(t, runner, statusBody(map[string]any{"backend": "claude-code", "model": "claude-sonnet-4-5", "state": "idle", "contestId": nil,
		"fallbackActive": false, "fallbackReason": nil, "cliSignedIn": nil, "cliSignInExpiresAt": nil, "lastError": "",
		"lastRun": map[string]any{"at": 1764000900000, "contestId": "devpost:1", "result": "failed", "backend": "deepseek", "model": "", "error": "timeout"}}))
	got = runnerStatus(t, user)
	if got.State != "idle" || got.ContestID != nil || got.ContestTitle != nil || got.FallbackActive || got.FallbackReason != nil || got.CLISignedIn != nil {
		t.Fatalf("idle status = %+v", got)
	}
	if len(got.Runs) != 2 || got.Runs[0].At != 1764000900000 || got.Runs[0].Error != "timeout" || *got.Runs[0].ContestTitle != "Contest devpost:1" {
		t.Fatalf("runs after second = %+v", got.Runs)
	}

	// No lastRun leaves the history alone; only the latest 20 runs are kept, 10 shown.
	putStatus(t, runner, statusBody(map[string]any{"lastRun": nil}))
	for i := range 25 {
		putStatus(t, runner, statusBody(map[string]any{"lastRun": map[string]any{"at": 1764001000000 + i, "contestId": nil, "result": "skipped",
			"backend": "claude-code", "model": "", "error": ""}}))
	}
	var kept int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM runner_runs`).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if got = runnerStatus(t, user); kept != keptRunnerRuns || len(got.Runs) != shownRunnerRuns || got.Runs[0].At != 1764001000024 {
		t.Fatalf("kept %d, shown %d, newest %d", kept, len(got.Runs), got.Runs[0].At)
	}

	// A report older than the window is stale, whatever state it gave.
	if _, err := s.db.Exec(`UPDATE runner_status SET received_at = ?`, time.Now().Add(-runnerStaleAfter-time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if got = runnerStatus(t, user); !got.Stale || got.State != "running" {
		t.Fatalf("old report = %+v", got)
	}
	putStatus(t, runner, statusBody(nil))
	if got = runnerStatus(t, user); got.Stale {
		t.Fatalf("fresh report stale: %+v", got)
	}
}

func TestRunnerStatusRejects(t *testing.T) {
	_, user, runner := newRunnerServer(t)
	run := func(change map[string]any) map[string]any {
		m := map[string]any{"at": 1764000300000, "contestId": nil, "result": "ok", "backend": "claude-code", "model": "", "error": ""}
		for k, v := range change {
			if field, ok := strings.CutPrefix(k, "-"); ok {
				delete(m, field)
			} else {
				m[k] = v
			}
		}
		return m
	}
	for _, tc := range []struct {
		name, body, want string
	}{
		{"not json", `{`, "body must be a runner status"},
		{"trailing", statusBody(nil) + "{}", "body must be a runner status"},
		{"unknown field", statusBody(map[string]any{"html": "<b>"}), "body must be a runner status"},
		{"missing nullable", statusBody(map[string]any{"-cliSignedIn": true}), "body must be a runner status"},
		{"missing lastRun", statusBody(map[string]any{"-lastRun": true}), "body must be a runner status"},
		{"null backend", statusBody(map[string]any{"backend": nil}), "body must be a runner status"},
		{"wrong type", statusBody(map[string]any{"fallbackActive": "yes"}), "body must be a runner status"},
		{"nullable wrong type", statusBody(map[string]any{"cliSignInExpiresAt": "soon"}), "body must be a runner status"},
		{"run unknown field", statusBody(map[string]any{"lastRun": run(map[string]any{"html": "x"})}), "body must be a runner status"},
		{"run missing field", statusBody(map[string]any{"lastRun": run(map[string]any{"-error": true})}), "body must be a runner status"},
		{"too large", statusBody(map[string]any{"lastError": strings.Repeat("a", maxRunnerStatusBody)}), "body too large"},
		{"bad backend", statusBody(map[string]any{"backend": "<script>"}), "invalid backend"},
		{"long model", statusBody(map[string]any{"model": strings.Repeat("m", maxBriefModel+1)}), "invalid model"},
		{"bad state", statusBody(map[string]any{"state": "sleeping"}), "invalid state"},
		{"running without contest", statusBody(map[string]any{"contestId": nil}), "invalid contestId"},
		{"idle with contest", statusBody(map[string]any{"state": "idle"}), "invalid contestId"},
		{"bad contest id", statusBody(map[string]any{"contestId": "nope"}), "invalid contestId"},
		{"fallback without reason", statusBody(map[string]any{"fallbackReason": nil}), "invalid fallbackReason"},
		{"reason without fallback", statusBody(map[string]any{"fallbackActive": false}), "invalid fallbackReason"},
		{"unknown reason", statusBody(map[string]any{"fallbackReason": "tired"}), "invalid fallbackReason"},
		{"zero expiry", statusBody(map[string]any{"cliSignInExpiresAt": 0}), "invalid cliSignInExpiresAt"},
		{"long error", statusBody(map[string]any{"lastError": strings.Repeat("가", maxRunnerError+1)}), "invalid lastError"},
		{"future run", statusBody(map[string]any{"lastRun": run(map[string]any{"at": int64(1) << 50})}), "invalid lastRun.at"},
		{"run bad contest", statusBody(map[string]any{"lastRun": run(map[string]any{"contestId": "x"})}), "invalid lastRun.contestId"},
		{"run bad result", statusBody(map[string]any{"lastRun": run(map[string]any{"result": "done"})}), "invalid lastRun.result"},
		{"run bad backend", statusBody(map[string]any{"lastRun": run(map[string]any{"backend": ""})}), "invalid lastRun.backend"},
		{"run long error", statusBody(map[string]any{"lastRun": run(map[string]any{"error": strings.Repeat("e", maxRunnerError+1)})}), "invalid lastRun.error"},
	} {
		rec := runnerDo(runner, "PUT", "/api/runner/status", runnerAuth, tc.body)
		if rec.Code != http.StatusBadRequest || strings.TrimSpace(rec.Body.String()) != tc.want {
			t.Errorf("%s: %d %q, want 400 %q", tc.name, rec.Code, rec.Body, tc.want)
		}
	}
	if got := runnerStatus(t, user); got != nil {
		t.Fatalf("a rejected report was stored: %+v", got)
	}
}
