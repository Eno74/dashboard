package hackathons

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"dashboard/internal/testutil"
)

const testHarnessPage = "https://dash.test/#/hackathons/progress"

// fakeHarness stands in for ssh: a script that prints out.json and exits with the code in exit.
// Nothing here reaches a real host.
type fakeHarness struct {
	t      *testing.T
	s      *Server
	dir    string
	clock  time.Time
	sent   []string
	fail   error // what the fake Discord answers; nil sends
	panels int   // panel updates asked for
}

func newFakeHarness(t *testing.T, alerts bool) (*fakeHarness, http.Handler) {
	t.Helper()
	s, h := newTestServer(t, filepath.Join(t.TempDir(), "h.db"))
	f := &fakeHarness{t: t, s: s, dir: t.TempDir(), clock: time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)}
	script := filepath.Join(f.dir, "ssh")
	body := fmt.Sprintf("#!/bin/sh\ncat '%s/out.json'\nexit $(cat '%s/exit')\n", f.dir, f.dir)
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	s.harness = &harnessPuller{host: "vm.test", key: "/k", knownHosts: "/kh", command: script, timeout: 10 * time.Second,
		now: func() time.Time { return f.clock }, wake: make(chan struct{}, 1)}
	if alerts {
		s.SendHarnessAlerts(testHarnessPage, func(_ context.Context, text string) error {
			if f.fail != nil {
				return f.fail
			}
			f.sent = append(f.sent, text)
			return nil
		}, func(context.Context) { f.panels++ })
	}
	return f, h
}

// export makes the next pull print doc and exit with code.
func (f *fakeHarness) export(doc any, code int) {
	f.t.Helper()
	var raw []byte
	switch d := doc.(type) {
	case nil:
	case string:
		raw = []byte(d)
	default:
		raw = encode(f.t, d)
	}
	if err := os.WriteFile(filepath.Join(f.dir, "out.json"), raw, 0o644); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, "exit"), []byte(strconv.Itoa(code)), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// pull advances the clock by step, pulls once and returns the messages it sent.
func (f *fakeHarness) pull(step time.Duration) []string {
	f.clock = f.clock.Add(step)
	before := len(f.sent)
	f.s.pullHarness(context.Background())
	return f.sent[before:]
}

func entryWith(id, title, state string) map[string]any {
	return map[string]any{"id": id, "title": title, "organizer": "", "url": "", "deadline": "2026-12-24", "state": state,
		"type": nil, "level": 1, "priority": 2, "questions": []string{}, "reasons": []string{}, "latest_score": nil, "updated_at": nil}
}

func addEntry(doc map[string]any, e map[string]any) {
	doc["entries"] = append(doc["entries"].([]any), e)
}

func setState(doc map[string]any, id, state string) {
	for _, e := range doc["entries"].([]any) {
		if m := e.(map[string]any); m["id"] == id {
			m["state"] = state
		}
	}
}

func readView(t *testing.T, h http.Handler) HarnessView {
	t.Helper()
	rec := testutil.Do(h, http.MethodGet, "/api/contest-harness", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	var v HarnessView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// The first snapshot is the baseline; each later pull sends one message with what changed, none
// when nothing did, and every export text in it is escaped.
func TestHarnessTransitionsBatched(t *testing.T) {
	f, h := newFakeHarness(t, true)
	doc := harnessFixture(t)
	f.export(doc, 0)
	if sent := f.pull(0); len(sent) != 0 {
		t.Fatalf("baseline sent %q", sent)
	}
	base := f.clock.UnixMilli()

	addEntry(doc, entryWith("new-gate", "**Bold** [x](https://evil.example) <@123> @everyone", "gate_pass"))
	held := entryWith("new-hold", "Held", "hold")
	held["questions"] = []string{"Q1 `code`", "Q2", "Q3", "Q4"}
	addEntry(doc, held)
	setState(doc, "idea-contest", "plan_review")
	setState(doc, "2026-sample-hackathon", "running") // gate_pass → running: nothing to tell
	doc["attention"] = append(doc["attention"].([]any),
		map[string]any{"id": "new-gate", "code": "readiness_missing, needs_user_input", "next": "user_input"})
	// A row gaining a code tells only the new one.
	doc["attention"].([]any)[0].(map[string]any)["code"] = "approval_needed, runtime:missing"
	f.export(doc, 0)
	sent := f.pull(5 * time.Minute)
	if len(sent) != 1 {
		t.Fatalf("sent %d messages: %q", len(sent), sent)
	}
	msg := sent[0]
	for _, want := range []string{
		"🆕 게이트 통과: **\\*\\*Bold\\*\\* \\[x\\]\\(https\\://evil\\.example\\) \\<\\@123\\> \\@everyone** `new-gate` · 마감 2026\\-12\\-24 (D-20) · L1 · 우선순위 2",
		"⏸️ 보류: **Held** `new-hold`\n  ❓ Q1 \\`code\\`\n  ❓ Q2\n  ❓ Q3\n  외 1개",
		"📝 계획 검수 대기: **Idea contest** `idea-contest`",
		"⚠️ 확인 필요: `readiness_missing` `needs_user_input` **\\*\\*Bold",
		"→ `user_input`",
		"⚠️ 확인 필요: `runtime:missing` **Data challenge** → `user_submit_approval`",
		"자세히: <" + testHarnessPage + ">",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "](https://") || strings.Contains(msg, "<@123>") || strings.Contains(msg, "Sample") ||
		strings.Contains(msg, "`approval_needed`") {
		t.Errorf("message = %s", msg)
	}

	if sent := f.pull(5 * time.Minute); len(sent) != 0 {
		t.Fatalf("unchanged pull sent %q", sent)
	}

	// Since: the first pull for what was there, the change for what moved.
	v := readView(t, h)
	since := map[string]int64{}
	for _, e := range v.Snapshot.Entries {
		since[e.ID] = *e.Since
	}
	moved := base + (5 * time.Minute).Milliseconds()
	if since["data-challenge"] != base || since["idea-contest"] != moved || since["new-gate"] != moved {
		t.Fatalf("since = %v (base %d)", since, base)
	}

	// A contest that leaves the export and its state row go; coming back is new again.
	doc["entries"] = doc["entries"].([]any)[:3]
	f.export(doc, 0)
	f.pull(5 * time.Minute)
	var rows int
	if err := f.s.db.QueryRow(`SELECT COUNT(*) FROM harness_states`).Scan(&rows); err != nil || rows != 3 {
		t.Fatalf("state rows = %d %v", rows, err)
	}
}

// Pulls failing for over an hour are told once, the recovery once; a failed send is retried in
// the next pull's one message.
func TestHarnessFailureAndRetry(t *testing.T) {
	f, h := newFakeHarness(t, true)
	doc := harnessFixture(t)
	f.export(doc, 0)
	f.pull(0)
	pulled := f.clock.UnixMilli()

	f.export(nil, 255)
	if sent := f.pull(5 * time.Minute); len(sent) != 0 {
		t.Fatalf("first failure sent %q", sent)
	}
	v := readView(t, h)
	if v.Error == nil || *v.Error != "ssh_failed" || v.Snapshot == nil || *v.PulledAt != pulled || v.FailingSince == nil {
		t.Fatalf("after failure = %+v", v)
	}
	f.export(`{"version":2}`, 0)
	if sent := f.pull(55 * time.Minute); len(sent) != 0 {
		t.Fatalf("55 minutes sent %q", sent)
	}
	sent := f.pull(5 * time.Minute)
	if len(sent) != 1 || !strings.Contains(sent[0], "받지 못하고") || !strings.Contains(sent[0], "`bad_version`") {
		t.Fatalf("an hour of failures sent %q", sent)
	}
	if sent := f.pull(5 * time.Minute); len(sent) != 0 {
		t.Fatalf("told twice: %q", sent)
	}

	f.export(doc, 0)
	sent = f.pull(5 * time.Minute)
	if len(sent) != 1 || !strings.Contains(sent[0], harnessRecoveredLine) {
		t.Fatalf("recovery sent %q", sent)
	}
	if v := readView(t, h); v.Error != nil || v.FailingSince != nil {
		t.Fatalf("after recovery = %+v", v)
	}
	f.export(nil, 255)
	if sent := f.pull(5 * time.Minute); len(sent) != 0 {
		t.Fatalf("short failure sent %q", sent)
	}
	f.export(doc, 0)
	if sent := f.pull(5 * time.Minute); len(sent) != 0 {
		t.Fatalf("recovery from an untold failure sent %q", sent)
	}

	// Discord down: the lines wait and go out with the next pull's, in one message.
	f.fail = errors.New("discord POST: status 503")
	setState(doc, "idea-contest", "plan_review")
	f.export(doc, 0)
	f.pull(5 * time.Minute)
	f.fail = nil
	setState(doc, "data-challenge", "hold")
	f.export(doc, 0)
	sent = f.pull(5 * time.Minute)
	if len(sent) != 1 || !strings.Contains(sent[0], "계획 검수 대기: **Idea contest**") || !strings.Contains(sent[0], "보류: **Data challenge**") {
		t.Fatalf("retry sent %q", sent)
	}
}

// Without the bot nothing is sent but the snapshot and states are kept, so turning the bot on
// later starts from them instead of announcing every contest.
func TestHarnessWithoutBot(t *testing.T) {
	f, h := newFakeHarness(t, false)
	doc := harnessFixture(t)
	f.export(doc, 0)
	f.pull(0)
	setState(doc, "idea-contest", "plan_review")
	f.export(doc, 0)
	f.pull(5 * time.Minute)
	if v := readView(t, h); !v.Enabled || v.Snapshot == nil || v.Snapshot.Entries[1].State != "plan_review" {
		t.Fatalf("view = %+v", v)
	}
	f.s.SendHarnessAlerts(testHarnessPage, func(_ context.Context, text string) error { f.sent = append(f.sent, text); return nil }, nil)
	if sent := f.pull(5 * time.Minute); len(sent) != 0 {
		t.Fatalf("enabling the bot sent %q", sent)
	}
}

func TestHarnessViewOff(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "off.db"))
	v := readView(t, h)
	if v.Enabled || v.Snapshot != nil || v.Error != nil || v.PulledAt != nil {
		t.Fatalf("off = %+v", v)
	}
	if rec := testutil.Do(newRoutesWithoutUser(t), http.MethodGet, "/api/contest-harness", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("no session = %d", rec.Code)
	}
}

func newRoutesWithoutUser(t *testing.T) http.Handler {
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "anon.db"))
	return s.routes()
}

// fetch kills the whole process group on timeout and on oversize output, and reads the
// export's error form from a failed exit.
func TestHarnessFetch(t *testing.T) {
	dir := t.TempDir()
	run := func(name, body string, timeout time.Duration) *harnessFailure {
		t.Helper()
		script := filepath.Join(dir, name)
		if err := os.WriteFile(script, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		h := &harnessPuller{host: "vm.test", key: "/k", knownHosts: "/kh", command: script, timeout: timeout, now: time.Now}
		_, fail := h.fetch(context.Background())
		return fail
	}
	pidFile := filepath.Join(dir, "pid")
	for _, tc := range []struct {
		name, body string
		want       string
	}{
		{"timeout", "echo $$ > '" + pidFile + "'\nsleep 30", "timeout"},
		{"too large", "echo $$ > '" + pidFile + "'\nhead -c 1100000 /dev/zero\nsleep 30", "too_large"},
		{"error form", `printf '{"version":1,"error":"registry_locked"}'; exit 3`, "remote:registry_locked"},
		{"ssh failure", "exit 255", "ssh_failed"},
		{"other exit", "echo partial; exit 2", "exit_status"},
	} {
		_ = os.Remove(pidFile)
		start := time.Now()
		fail := run(strings.ReplaceAll(tc.name, " ", "-"), tc.body, 500*time.Millisecond)
		if fail == nil || fail.code != tc.want {
			t.Errorf("%s = %v, want %s", tc.name, fail, tc.want)
		}
		if took := time.Since(start); took > 8*time.Second {
			t.Errorf("%s took %s", tc.name, took)
		}
		if raw, err := os.ReadFile(pidFile); err == nil {
			pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
			// Killed members may linger as zombies until their new parent reaps them.
			err := syscall.Kill(-pid, 0)
			for wait := 0; err == nil && wait < 40; wait++ {
				time.Sleep(50 * time.Millisecond)
				err = syscall.Kill(-pid, 0)
			}
			if !errors.Is(err, syscall.ESRCH) {
				t.Errorf("%s left process group %d: %v", tc.name, pid, err)
			}
		}
	}
	h := &harnessPuller{host: "vm.test", key: "/k", knownHosts: "/kh", command: filepath.Join(dir, "missing"), timeout: time.Second, now: time.Now}
	if _, fail := h.fetch(context.Background()); fail == nil || fail.code != "unavailable" {
		t.Errorf("missing command = %v", fail)
	}
}

func TestLoadHarness(t *testing.T) {
	set := func(host, key, known string) *harnessPuller {
		t.Setenv(harnessHostEnv, host)
		t.Setenv(harnessKeyEnv, key)
		t.Setenv(harnessKnownHostsEnv, known)
		return loadHarness()
	}
	if set("", "", "") != nil {
		t.Fatal("on with nothing set")
	}
	for name, v := range map[string][3]string{
		"host only":         {"vm.test", "", ""},
		"option as host":    {"-oProxyCommand=sh", "/k", "/kh"},
		"user in host":      {"root@vm.test", "/k", "/kh"},
		"relative key":      {"vm.test", "id_ed25519", "/kh"},
		"key with a space":  {"vm.test", "/a b/k", "/kh"},
		"known hosts token": {"vm.test", "/k", "/home/%u/kh"},
	} {
		if set(v[0], v[1], v[2]) != nil {
			t.Errorf("%s: on", name)
		}
	}
	h := set("vm.test", "/home/dashboard/.ssh/contest-export", "/home/dashboard/.ssh/contest-export.known_hosts")
	if h == nil || h.command != "/usr/bin/ssh" {
		t.Fatalf("with every setting = %+v", h)
	}
	args := h.args()
	for _, want := range []string{"BatchMode=yes", "StrictHostKeyChecking=yes", "UserKnownHostsFile=/home/dashboard/.ssh/contest-export.known_hosts"} {
		if !slices.Contains(args, want) {
			t.Errorf("args lack %s: %q", want, args)
		}
	}
	if n := len(args); args[n-2] != "--" || args[n-1] != "contest-export@vm.test" {
		t.Errorf("destination = %q", args[n-2:])
	}
}

// /contest lists gate-passed and running contests by deadline, or one contest; text is escaped.
func TestHarnessAnswer(t *testing.T) {
	f, _ := newFakeHarness(t, true)
	if got := f.s.HarnessAnswer(""); !strings.Contains(got, "아직 공모전 하네스 자료를 받지 못했습니다") {
		t.Fatalf("before a pull = %q", got)
	}
	doc := harnessFixture(t)
	// A valid link Discord cannot hold inside <…> stays on the page and out of the message.
	doc["entries"].([]any)[1].(map[string]any)["url"] = "https://a.example/공모|x>@everyone"
	for i := range 12 {
		e := entryWith(fmt.Sprintf("run-%02d", i), fmt.Sprintf("Run %02d", i), "running")
		e["deadline"] = fmt.Sprintf("2027-01-%02d", 20-i)
		addEntry(doc, e)
	}
	none := entryWith("no-deadline", "No deadline", "gate_pass")
	none["deadline"] = nil
	addEntry(doc, none)
	f.export(doc, 0)
	f.pull(0)

	list := f.s.HarnessAnswer("")
	lines := strings.Split(list, "\n")
	// Heading, the sample (12-20), runs 11 down to 3, "외 4건" and the link.
	if len(lines) != 13 || !strings.Contains(lines[1], "`2026-sample-hackathon`") || !strings.Contains(lines[2], "`run-11`") ||
		lines[11] != "… 외 4건" || !strings.HasPrefix(lines[12], "자세히: <") {
		t.Fatalf("list =\n%s", list)
	}
	if strings.Contains(list, "<b>") || strings.Contains(list, "idea-contest") || strings.Contains(list, "no-deadline") {
		t.Fatalf("list =\n%s", list)
	}

	one := f.s.HarnessAnswer("data-challenge")
	for _, want := range []string{"**Data challenge** `data-challenge`", "상태: 제출 승인 대기", "마감 2026\\-12\\-10 (D-6)",
		"L3 · 우선순위 8 · data\\-analysis", "점수: final 88.5/85 · ready", "공고: <http://data.example/challenge>",
		"⚠️ `approval_needed` `data-challenge` → `user_submit_approval`"} {
		if !strings.Contains(one, want) {
			t.Errorf("one lacks %q:\n%s", want, one)
		}
	}
	if got := f.s.HarnessAnswer("idea-contest"); !strings.Contains(got, "질문:\n  ❓ Are students eligible? The page is unclear\\.") ||
		strings.Contains(got, "공고:") || strings.Contains(got, "@everyone") {
		t.Errorf("hold =\n%s", got)
	}
	if got := f.s.HarnessAnswer("Nope/../x"); !strings.Contains(got, "영문 소문자") {
		t.Errorf("bad id = %q", got)
	}
	if got := f.s.HarnessAnswer("missing"); !strings.Contains(got, "자료에 없습니다") {
		t.Errorf("unknown id = %q", got)
	}
	f.s.harness = nil
	if got := f.s.HarnessAnswer(""); got != "공모전 하네스 연동이 꺼져 있습니다." {
		t.Errorf("off = %q", got)
	}
}

// One message holds what fits in Discord's limit and counts the rest.
func TestHarnessMessageLimit(t *testing.T) {
	lines := make([]string, 40)
	for i := range lines {
		lines[i] = strings.Repeat("가", 99)
	}
	msg := harnessMessage(lines, testHarnessPage)
	if n := len([]rune(msg)); n > 2000 || !strings.Contains(msg, "… 외 23건") || !strings.HasSuffix(msg, "<"+testHarnessPage+">") {
		t.Fatalf("message (%d) ends %q", n, msg[len(msg)-80:])
	}
}
