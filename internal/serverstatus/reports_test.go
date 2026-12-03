package serverstatus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func (m *machine) report(_ context.Context, account string) ([]byte, error) {
	data, ok := m.reports[account]
	if !ok {
		return nil, errors.New("dial unix @dashboard-status/" + account + ": connect: connection refused")
	}
	return []byte(data), nil
}

// reportOf sets what account's reporter answers; nil units or containers come out as null.
func (m *machine) reportOf(account string, units []map[string]string, containers []reportContainer) {
	m.t.Helper()
	data, err := json.Marshal(report{Version: reportVersion, Units: units, Containers: containers})
	if err != nil {
		m.t.Fatal(err)
	}
	m.reports[account] = string(data)
}

// withAlerts makes every collect pass its alerts to the returned list.
func (f *fixture) withAlerts() *[]string {
	var sent []string
	f.s.SendAlerts("", func(_ context.Context, text string) error {
		sent = append(sent, text)
		return nil
	})
	return &sent
}

// Another account's user units and containers come from its report: a timer's failed run, a
// missing container, an unhealthy one, a section its reporter could not read, a reporter that
// does not answer.
func TestReportedUnits(t *testing.T) {
	f := newFixture(t, "study=podman:apps/study,user:apps/notes,user:apps/backup.timer,gone=podman:apps/gone,"+
		"sick=podman:apps/sick,old=podman:apps/old,box=podman:other/box")
	started := f.now.Add(-2 * time.Hour).UnixMilli()
	since := f.now.Add(-3 * time.Hour).Unix()
	timer := running("backup.timer", since)
	timer["SubState"], timer["Triggers"] = "waiting", "backup.service"
	f.m.reportOf("apps",
		[]map[string]string{running("notes.service", since), timer, {"Id": "backup.service", "ActiveState": "failed"}},
		[]reportContainer{
			{Name: "study", State: "running", Health: "healthy", StartedAt: started},
			{Name: "sick", State: "running", Health: "unhealthy", StartedAt: started},
			{Name: "old", State: "exited", StartedAt: started - 1000, ExitedAt: started},
		})

	st := f.tick()
	study := unitNamed(t, st, "study")
	if study.Up == nil || !*study.Up || study.State != "running (healthy)" || *study.ChangedAt != started {
		t.Fatalf("study = %+v", study)
	}
	if n := unitNamed(t, st, "notes"); n.Up == nil || !*n.Up || n.State != "active (running)" || *n.ChangedAt != since*1000 {
		t.Fatalf("notes = %+v", n)
	}
	if b := unitNamed(t, st, "backup.timer"); !*b.Up || !b.LastRunFailed {
		t.Fatalf("backup = %+v", b)
	}
	if g := unitNamed(t, st, "gone"); *g.Up || g.State != "not-found" {
		t.Fatalf("gone = %+v", g)
	}
	if s := unitNamed(t, st, "sick"); *s.Up || s.State != "running (unhealthy)" {
		t.Fatalf("sick = %+v", s)
	}
	if o := unitNamed(t, st, "old"); *o.Up || o.State != "exited" || *o.ChangedAt != started {
		t.Fatalf("old = %+v", o)
	}
	if box := unitNamed(t, st, "box"); box.Up != nil || box.State != stateUnknown || box.ChangedAt != nil {
		t.Fatalf("box = %+v", box)
	}
	if !slices.Equal(st.Reporters, []Reporter{{"apps", true}, {"other", false}}) || !slices.Contains(st.Unavailable, "units") {
		t.Fatalf("reporters = %+v, unavailable %v", st.Reporters, st.Unavailable)
	}
	want := []Reason{
		{Level: LevelProblem, Metric: "report", Name: "other"},
		{Level: LevelWarn, Metric: "unit-run", Name: "backup.timer"},
		{Level: LevelProblem, Metric: "unit", Name: "gone"},
		{Level: LevelProblem, Metric: "unit", Name: "sick"},
		{Level: LevelProblem, Metric: "unit", Name: "old"},
		{Level: LevelWarn, Metric: "unit-unknown", Name: "box"},
	}
	if st.Level != LevelProblem || !slices.Equal(st.Reasons, want) {
		t.Fatalf("verdict = %s %+v", st.Level, st.Reasons)
	}

	// podman failed there: the containers are unknown, the units still read.
	f.m.reportOf("apps", []map[string]string{running("notes.service", since)}, nil)
	st = f.tick()
	if s := unitNamed(t, st, "study"); s.Up != nil || *s.ChangedAt != started {
		t.Fatalf("study without podman = %+v", s)
	}
	if n := unitNamed(t, st, "notes"); n.Up == nil || !*n.Up {
		t.Fatalf("notes without podman = %+v", n)
	}
	if st.Reporters[0] != (Reporter{"apps", true}) {
		t.Fatalf("reporters = %+v", st.Reporters)
	}
}

// A report the dashboard cannot use counts as no answer.
func TestUnusableReport(t *testing.T) {
	for _, body := range []string{`{"version":2,"units":[],"containers":[]}`, `{"version":1,"units":{}}`, `not json`} {
		f := newFixture(t, "study=podman:apps/study")
		f.m.reports["apps"] = body
		st := f.tick()
		if s := unitNamed(t, st, "study"); s.Up != nil || !slices.Equal(st.Reporters, []Reporter{{"apps", false}}) {
			t.Fatalf("%s: study %+v, reporters %+v", body, s, st.Reporters)
		}
	}
}

// A container going down and up again alerts like any service; /status lists it down.
func TestContainerAlerts(t *testing.T) {
	f := newFixture(t, "study=podman:apps/study")
	sent := f.withAlerts()
	started := f.now.Add(-time.Hour).UnixMilli()
	up := func() {
		f.m.reportOf("apps", []map[string]string{}, []reportContainer{{Name: "study", State: "running", StartedAt: started}})
	}
	up()
	f.tick()
	f.tick()
	if len(*sent) != 0 {
		t.Fatalf("start sent %q", *sent)
	}

	f.m.reportOf("apps", []map[string]string{}, []reportContainer{{Name: "study", State: "exited", StartedAt: started, ExitedAt: f.now.UnixMilli()}})
	f.tick() // the first reading down is not confirmed yet
	if len(*sent) != 0 {
		t.Fatalf("unconfirmed down sent %q", *sent)
	}
	f.tick()
	if len(*sent) != 1 || !strings.HasPrefix((*sent)[0], "🔴 서비스 꺼짐: study (exited) · ") {
		t.Fatalf("down = %q", *sent)
	}
	if sum := f.s.Summary(); !strings.Contains(sum, "꺼진 서비스: study") {
		t.Fatalf("summary = %q", sum)
	}

	started = f.now.UnixMilli()
	up()
	f.tick()
	f.tick()
	if len(*sent) != 2 || !strings.HasPrefix((*sent)[1], "🟢 서비스 다시 켜짐: study (running) · ") {
		t.Fatalf("up again = %q", *sent)
	}
}

// A reporter that stops answering leaves its services unknown (no down alert, no stored change)
// and alerts as a problem of the verdict; answering again brings the verdict back.
func TestSilentReporterAlerts(t *testing.T) {
	f := newFixture(t, "study=podman:apps/study")
	sent := f.withAlerts()
	started := f.now.Add(-time.Hour).UnixMilli()
	f.m.reportOf("apps", []map[string]string{}, []reportContainer{{Name: "study", State: "running", StartedAt: started}})
	f.tick()
	answer := f.m.reports["apps"]

	delete(f.m.reports, "apps")
	for range levelConfirm - 1 {
		f.tick()
	}
	if len(*sent) != 0 {
		t.Fatalf("unconfirmed silence sent %q", *sent)
	}
	st := f.tick()
	if len(*sent) != 1 || !strings.HasPrefix((*sent)[0], "🔴 서버 문제: apps 계정 상태 보고 없음, study 상태를 읽지 못함 · ") {
		t.Fatalf("silence = %q", *sent)
	}
	if s := unitNamed(t, st, "study"); s.Up != nil || *s.ChangedAt != started {
		t.Fatalf("study while silent = %+v", s)
	}
	if sum := f.s.Summary(); !strings.Contains(sum, "꺼진 서비스: 없음") || !strings.Contains(sum, "이유: apps 계정 상태 보고 없음") {
		t.Fatalf("summary = %q", sum)
	}
	var rows int
	if err := f.s.db.QueryRow(`SELECT COUNT(*) FROM server_unit_changes`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("changes = %d %v", rows, err)
	}

	f.m.reports["apps"] = answer
	for range levelConfirm {
		f.tick()
	}
	if len(*sent) != 2 || !strings.HasPrefix((*sent)[1], "🟢 서버 상태 정상으로 돌아옴 · ") {
		t.Fatalf("answer again = %q", *sent)
	}
}

// The socket's answer counts only from the expected uid; nobody listening is an error.
func TestReadSocket(t *testing.T) {
	address := fmt.Sprintf("@dashboard-status-test/%d-%d", os.Getpid(), time.Now().UnixNano())
	ln, err := net.Listen("unix", address)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte(`{"version":1}`))
			_ = conn.Close()
		}
	}()
	ctx := context.Background()
	uid := uint32(os.Getuid())
	if data, err := readSocket(ctx, address, uid); err != nil || string(data) != `{"version":1}` {
		t.Fatalf("read = %q %v", data, err)
	}
	if _, err := readSocket(ctx, address, uid+1); err == nil || !strings.Contains(err.Error(), "held by uid") {
		t.Fatalf("other uid = %v", err)
	}
	if _, err := readSocket(ctx, address+"-none", uid); err == nil {
		t.Fatal("nobody listening read")
	}
}
