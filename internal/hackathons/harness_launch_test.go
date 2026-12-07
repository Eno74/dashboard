package hackathons

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dashboard/internal/testutil"
)

func gateEntry(id, deadline string, level int, priority float64) map[string]any {
	e := entryWith(id, id, "gate_pass")
	e["deadline"], e["level"], e["priority"] = deadline, level, priority
	return e
}

// launchDoc is an export of entries with new work not frozen.
func launchDoc(entries ...map[string]any) map[string]any {
	list := make([]any, len(entries))
	for i, e := range entries {
		list[i] = e
	}
	return map[string]any{"version": 1, "generated_at": "2026-12-04T09:00:00+09:00", "counts": map[string]int{},
		"entries": list, "attention": []any{}, "new_work_frozen": false}
}

// newLaunchHarness is a fake harness with commands on whose command account answers with the code
// in the file "code" and appends each request to "calls".
func newLaunchHarness(t *testing.T) (*fakeHarness, http.Handler) {
	t.Helper()
	t.Setenv("DASHBOARD_CONTEST_COMMAND_KEY", "/test/command")
	t.Setenv("DASHBOARD_STATUS_EMAIL", "a@example.com")
	f, h := newFakeHarness(t, true)
	script := fmt.Sprintf(`#!/bin/sh
case "$*" in
*contest-command@*)
	req=$(cat)
	printf '%%s\n' "$req" >> '%[1]s/calls'
	id=$(printf '%%s' "$req" | sed 's/.*"request_id":"\([^"]*\)".*/\1/')
	code=$(cat '%[1]s/code')
	ok=false
	[ "$code" = ok ] && ok=true
	printf '{"version":1,"request_id":"%%s","ok":%%s,"code":"%%s","message":"m","state":null}\n' "$id" "$ok" "$code"
	[ "$ok" = true ] || exit 1;;
*)
	cat '%[1]s/out.json'
	exit $(cat '%[1]s/exit');;
esac
`, f.dir)
	if err := os.WriteFile(f.s.harness.command, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	f.answer("ok")
	return f, h
}

func (f *fakeHarness) answer(code string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, "code"), []byte(code), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// launches are the commands the fake command account received.
func (f *fakeHarness) launches() []Command {
	f.t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.dir, "calls"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		f.t.Fatal(err)
	}
	var out []Command
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var c Command
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

func approve(t *testing.T, h http.Handler, id string, approved bool, status int) {
	t.Helper()
	testutil.Expect(t, testutil.Do(h, http.MethodPut, "/api/contest-harness/approvals/"+id, fmt.Sprintf(`{"approved":%t}`, approved)), status)
}

func entryView(t *testing.T, v HarnessView, id string) HarnessEntryView {
	t.Helper()
	for _, e := range v.Snapshot.Entries {
		if e.ID == id {
			return e
		}
	}
	t.Fatalf("no entry %s", id)
	return HarnessEntryView{}
}

// Approvals are the owner's, only for gate-passed contests, kept across pulls while the contest
// stays gate_pass and dropped when it leaves.
func TestContestApprovals(t *testing.T) {
	f, owner := newLaunchHarness(t)
	doc := launchDoc(gateEntry("pass", "2026-12-30", 1, 1), entryWith("held", "held", "hold"), gateEntry("tight", "2026-12-08", 3, 1))
	f.export(doc, 0)
	f.pull(0)
	other := testutil.AsUser(f.s.routes(), testutil.AddUser(t, f.s.db, "other", "other@example.com"))
	approve(t, other, "pass", true, http.StatusForbidden)
	testutil.Expect(t, testutil.Do(other, http.MethodPut, "/api/contest-harness/auto-start", `{"enabled":true}`), http.StatusForbidden)
	approve(t, owner, "held", true, http.StatusNotFound)
	approve(t, owner, "missing", true, http.StatusNotFound)
	for _, body := range []string{`{}`, `{"approved":"yes"}`, `{"approved":true,"x":1}`, `[]`} {
		testutil.Expect(t, testutil.Do(owner, http.MethodPut, "/api/contest-harness/approvals/pass", body), http.StatusBadRequest)
	}
	approve(t, owner, "pass", true, http.StatusNoContent)
	approve(t, owner, "pass", true, http.StatusNoContent)

	v := readView(t, owner)
	if e := entryView(t, v, "pass"); !e.Approved || e.Tight {
		t.Fatalf("pass = %+v", e)
	}
	if e := entryView(t, v, "tight"); e.Approved || !e.Tight {
		t.Fatalf("tight = %+v", e)
	}
	if v.AutoStart == nil || v.AutoStart.Enabled {
		t.Fatalf("auto-start = %+v", v.AutoStart)
	}
	if v := readView(t, other); v.AutoStart != nil || entryView(t, v, "pass").Approved {
		t.Fatal("another account sees the owner's choices")
	}

	f.pull(5 * time.Minute)
	if !entryView(t, readView(t, owner), "pass").Approved {
		t.Fatal("approval lost while still gate_pass")
	}
	setState(doc, "pass", "routed")
	f.export(doc, 0)
	f.pull(5 * time.Minute)
	setState(doc, "pass", "gate_pass")
	f.export(doc, 0)
	f.pull(5 * time.Minute)
	if entryView(t, readView(t, owner), "pass").Approved {
		t.Fatal("approval kept after the contest left gate_pass")
	}
	approve(t, owner, "pass", true, http.StatusNoContent)
	c := panelOf(f.s, HarnessViewPassed)
	if !strings.Contains(c.description, "자동 시작 · 꺼짐") || len(c.fields) != 1 ||
		!strings.Contains(c.fields[0][1], "`pass` · L1 · 우선순위 1 · **진행**") || !strings.Contains(c.fields[0][1], "`tight` · L3 · 우선순위 1 · 보류 · 마감 빠듯") {
		t.Fatalf("panel = %+v", c)
	}
	approve(t, owner, "pass", false, http.StatusNoContent)
	if entryView(t, readView(t, owner), "pass").Approved {
		t.Fatal("hold did not clear the approval")
	}
}

func choiceEntry(id, state, deadline string, level int, priority float64, since int64) HarnessEntryView {
	e := HarnessEntryView{HarnessEntry: HarnessEntry{ID: id, Title: id, State: state, Level: &level, Priority: &priority}, Since: &since}
	if deadline != "" {
		e.Deadline = &deadline
	}
	return e
}

func TestAutoStartChoice(t *testing.T) {
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	thawed, frozen := false, true
	view := func(entries ...HarnessEntryView) HarnessView {
		return HarnessView{NewWorkFrozen: &thawed, Snapshot: &HarnessSnapshotView{Entries: entries}}
	}
	on := AutoStartView{Enabled: true}
	all := map[string]bool{"late": true, "soon-low": true, "soon-high": true, "open": true, "tight": true, "unset": true, "x": true}
	base := []HarnessEntryView{
		choiceEntry("open", "gate_pass", "", 1, 9, 0),
		choiceEntry("late", "gate_pass", "2026-12-30", 1, 9, 0),
		choiceEntry("soon-low", "gate_pass", "2026-12-20", 2, 1, 0),
		choiceEntry("soon-high", "gate_pass", "2026-12-20", 2, 5, 0),
		// 4 days left: level 3 needs 10.
		choiceEntry("tight", "gate_pass", "2026-12-08", 3, 9, 0),
		choiceEntry("first", "gate_pass", "2026-12-05", 1, 9, 0), // not approved
	}
	unset := choiceEntry("unset", "gate_pass", "2026-12-25", 1, 9, 0)
	unset.Level = nil // 21 days: an unset level needs 30
	base = append(base, unset)
	pick := func(v HarnessView, approved map[string]bool, auto AutoStartView) string {
		t.Helper()
		e, stop := autoStartChoice(v, approved, auto, now)
		switch {
		case stop != "":
			return "stop:" + stop
		case e == nil:
			return ""
		}
		return e.ID
	}
	for name, c := range map[string]struct {
		v        HarnessView
		approved map[string]bool
		auto     AutoStartView
		want     string
	}{
		"nearest deadline, then higher priority": {view(base...), all, on, "soon-high"},
		"no deadline last":                       {view(base[0], base[1]), all, on, "late"},
		"no deadline when it is all there is":    {view(base[0]), all, on, "open"},
		"never one not approved":                 {view(base...), map[string]bool{"late": true}, on, "late"},
		"nothing approved":                       {view(base...), map[string]bool{}, on, ""},
		"tight and unset levels are skipped":     {view(base[4], base[6]), all, on, ""},
		"off":                                    {view(base...), all, AutoStartView{}, ""},
		"running":                                {view(append([]HarnessEntryView{choiceEntry("r", "running", "", 1, 1, 0)}, base...)...), all, on, ""},
		"routed":                                 {view(append(base, choiceEntry("r", "routed", "", 1, 1, 0))...), all, on, ""},
		"frozen":                                 {HarnessView{NewWorkFrozen: &frozen, Snapshot: view(base...).Snapshot}, all, on, ""},
		"frozen unknown":                         {HarnessView{Snapshot: view(base...).Snapshot}, all, on, ""},
	} {
		if got := pick(c.v, c.approved, c.auto); got != c.want {
			t.Errorf("%s = %q, want %q", name, got, c.want)
		}
	}

	// One at a time: the contest launched last holds the next launch while it is still gate_pass
	// from before the launch, and stops auto-start when it stays so for 30 minutes.
	launched := now.Add(-10 * time.Minute).UnixMilli()
	id := "x"
	waiting := AutoStartView{Enabled: true, LaunchedID: &id, LaunchedAt: &launched}
	x := choiceEntry("x", "gate_pass", "2026-12-30", 1, 1, launched-1)
	if got := pick(view(x, base[3]), all, waiting); got != "" {
		t.Errorf("pending launch = %q", got)
	}
	old := now.Add(-31 * time.Minute).UnixMilli()
	waiting.LaunchedAt = &old
	x.Since = &old
	if got := pick(view(x, base[3]), all, waiting); got != "stop:"+autoStartStuck {
		t.Errorf("stuck launch = %q", got)
	}
	// Back in gate_pass after the launch (stopped and returned): no longer pending.
	later := old + 1
	x.Since = &later
	if got := pick(view(x, base[3]), all, waiting); got != "soon-high" {
		t.Errorf("returned contest = %q", got)
	}
}

// With auto-start on, a pull launches one approved contest and waits for it; the next goes after it
// moves on. capacity waits; an unexpected code turns auto-start off and tells the
// channel once.
func TestAutoStartRun(t *testing.T) {
	f, owner := newLaunchHarness(t)
	doc := launchDoc(gateEntry("a", "2026-12-20", 1, 1), gateEntry("b", "2026-12-30", 1, 1), gateEntry("unapproved", "2026-12-10", 1, 9))
	f.export(doc, 0)
	f.pull(0)
	approve(t, owner, "a", true, http.StatusNoContent)
	approve(t, owner, "b", true, http.StatusNoContent)
	f.pull(5 * time.Minute)
	if got := f.launches(); len(got) != 0 {
		t.Fatalf("launched while off: %+v", got)
	}
	testutil.Expect(t, testutil.Do(owner, http.MethodPut, "/api/contest-harness/auto-start", `{"enabled":true}`), http.StatusNoContent)

	sent := f.pull(5 * time.Minute)
	got := f.launches()
	if len(got) != 1 || got[0].ID != "a" || got[0].Action != "launch" || got[0].By != autoStartBy || !requestUUID.MatchString(got[0].RequestID) {
		t.Fatalf("launches = %+v", got)
	}
	if len(sent) != 1 || !strings.Contains(sent[0], "자동 시작") {
		t.Fatalf("sent = %q", sent)
	}
	f.pull(5 * time.Minute)
	if n := len(f.launches()); n != 1 {
		t.Fatalf("launched %d while the first is pending", n)
	}
	setState(doc, "a", "running")
	f.export(doc, 0)
	f.pull(5 * time.Minute)
	if n := len(f.launches()); n != 1 {
		t.Fatalf("launched %d while one runs", n)
	}
	setState(doc, "a", "plan_review")
	f.answer("capacity")
	f.export(doc, 0)
	f.pull(5 * time.Minute)
	if got := f.launches(); len(got) != 2 || got[1].ID != "b" {
		t.Fatalf("launches = %+v", got)
	}
	if v := readView(t, owner); !v.AutoStart.Enabled || v.AutoStart.StoppedCode != nil {
		t.Fatalf("capacity stopped auto-start: %+v", v.AutoStart)
	}

	f.answer("unknown_id")
	f.forgetRepeats()
	// capacity pauses launches for 15 minutes.
	sent = f.pull(16 * time.Minute)
	if got := f.launches(); len(got) != 3 || got[2].ID != "b" {
		t.Fatalf("launches = %+v", got)
	}
	if len(sent) != 1 || !strings.Contains(sent[0], "자동 시작을 멈췄습니다") || !strings.Contains(sent[0], "unknown_id") {
		t.Fatalf("sent = %q", sent)
	}
	v := readView(t, owner)
	if v.AutoStart.Enabled || v.AutoStart.StoppedCode == nil || *v.AutoStart.StoppedCode != "unknown_id" {
		t.Fatalf("auto-start = %+v", v.AutoStart)
	}
	if sent := f.pull(5 * time.Minute); len(f.launches()) != 3 || len(sent) != 0 {
		t.Fatalf("stopped auto-start went on: %q", sent)
	}
	testutil.Expect(t, testutil.Do(owner, http.MethodPut, "/api/contest-harness/auto-start", `{"enabled":true}`), http.StatusNoContent)
	if v := readView(t, owner); !v.AutoStart.Enabled || v.AutoStart.StoppedCode != nil {
		t.Fatalf("turned on again = %+v", v.AutoStart)
	}
}

// forgetRepeats ages the stored commands: the pulls here run milliseconds apart, and a repeat
// within 3 seconds would get the stored answer instead of reaching the fake command account.
func (f *fakeHarness) forgetRepeats() {
	f.t.Helper()
	if _, err := f.s.db.Exec(`UPDATE harness_commands SET finished_at = finished_at - 60000`); err != nil {
		f.t.Fatal(err)
	}
}

// pullLaunch pulls after step and returns the ids it launched.
func (f *fakeHarness) pullLaunch(step time.Duration) []string {
	f.t.Helper()
	before := len(f.launches())
	f.forgetRepeats()
	f.pull(step)
	var ids []string
	for _, c := range f.launches()[before:] {
		ids = append(ids, c.ID)
	}
	return ids
}

func startAuto(t *testing.T, f *fakeHarness, owner http.Handler, ids ...string) {
	t.Helper()
	f.pull(0)
	for _, id := range ids {
		approve(t, owner, id, true, http.StatusNoContent)
	}
	testutil.Expect(t, testutil.Do(owner, http.MethodPut, "/api/contest-harness/auto-start", `{"enabled":true}`), http.StatusNoContent)
}

// wrong_state holds that contest for an hour while the others go on, and three in a row drop its
// approval with one line to the channel.
func TestAutoStartWrongState(t *testing.T) {
	f, owner := newLaunchHarness(t)
	f.export(launchDoc(gateEntry("a", "2026-12-20", 1, 1), gateEntry("b", "2026-12-30", 1, 1)), 0)
	startAuto(t, f, owner, "a", "b")
	f.answer("wrong_state")
	for i, step := range []struct {
		after time.Duration
		want  string
	}{{0, "a"}, {5 * time.Minute, "b"}, {5 * time.Minute, ""}, {61 * time.Minute, "a"}, {61 * time.Minute, "a"}, {time.Minute, "b"}} {
		before := len(f.sent)
		if got := strings.Join(f.pullLaunch(step.after), ","); got != step.want {
			t.Fatalf("pull %d launched %q, want %q", i, got, step.want)
		}
		sent := f.sent[before:]
		if dropped := i == 4; dropped != (len(sent) == 1 && strings.Contains(sent[0], "보류로 되돌렸습니다")) {
			t.Fatalf("pull %d sent %q", i, sent)
		}
	}
	v := readView(t, owner)
	if entryView(t, v, "a").Approved || !entryView(t, v, "b").Approved || !v.AutoStart.Enabled {
		t.Fatalf("after three wrong_state: %+v", v)
	}
}

// capacity and busy pause every launch, longer with each in a row; ok resets the pause.
func TestAutoStartCapacityBackoff(t *testing.T) {
	f, owner := newLaunchHarness(t)
	f.export(launchDoc(gateEntry("a", "2026-12-20", 1, 1)), 0)
	startAuto(t, f, owner, "a")
	f.answer("capacity")
	for i, step := range []struct {
		after time.Duration
		want  string
	}{{0, "a"}, {14 * time.Minute, ""}, {2 * time.Minute, "a"}, {29 * time.Minute, ""}, {2 * time.Minute, "a"}, {59 * time.Minute, ""}, {2 * time.Minute, "a"}} {
		if i == 6 {
			f.answer("busy")
		}
		if got := strings.Join(f.pullLaunch(step.after), ","); got != step.want {
			t.Fatalf("pull %d launched %q, want %q", i, got, step.want)
		}
	}
	if v := readView(t, owner); !v.AutoStart.Enabled {
		t.Fatal("capacity turned auto-start off")
	}
}

// A write to contest_autostart that fails holds auto-start off in memory: no launch until it goes
// through on a later pull.
func TestAutoStartFailedWrite(t *testing.T) {
	f, owner := newLaunchHarness(t)
	doc := launchDoc(gateEntry("a", "2026-12-20", 1, 1), gateEntry("b", "2026-12-30", 1, 1))
	f.export(doc, 0)
	startAuto(t, f, owner, "a", "b")
	block := func(on bool) {
		t.Helper()
		q := `DROP TRIGGER block_autostart`
		if on {
			q = `CREATE TRIGGER block_autostart BEFORE UPDATE ON contest_autostart BEGIN SELECT RAISE(ABORT, 'blocked'); END`
		}
		if _, err := f.s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	// The accepted launch is not recorded: without the hold the next pull would launch again.
	block(true)
	if got := f.pullLaunch(5 * time.Minute); len(got) != 1 || got[0] != "a" {
		t.Fatalf("launched %q", got)
	}
	if got := f.pullLaunch(5 * time.Minute); len(got) != 0 {
		t.Fatalf("launched %q with the write failing", got)
	}
	block(false)
	if got := f.pullLaunch(5 * time.Minute); len(got) != 0 {
		t.Fatalf("launched %q while a waits", got)
	}
	if v := readView(t, owner); v.AutoStart.LaunchedID == nil || *v.AutoStart.LaunchedID != "a" {
		t.Fatalf("launch not recorded: %+v", v.AutoStart)
	}

	// A stop that is not written still stops.
	setState(doc, "a", "plan_review")
	f.export(doc, 0)
	f.answer("unknown_id")
	block(true)
	if got := f.pullLaunch(5 * time.Minute); len(got) != 1 || got[0] != "b" {
		t.Fatalf("launched %q", got)
	}
	f.answer("ok")
	if got := f.pullLaunch(5 * time.Minute); len(got) != 0 {
		t.Fatalf("launched %q after a stop", got)
	}
	block(false)
	if got := f.pullLaunch(5 * time.Minute); len(got) != 0 {
		t.Fatalf("launched %q after a stop", got)
	}
	if v := readView(t, owner); v.AutoStart.Enabled || v.AutoStart.StoppedCode == nil || *v.AutoStart.StoppedCode != "unknown_id" {
		t.Fatalf("stop not recorded: %+v", v.AutoStart)
	}
}
