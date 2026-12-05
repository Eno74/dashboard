package serverstatus

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"dashboard/internal/shared"
	"dashboard/internal/testutil"
)

// vmReading is a VM 1 day up on one core, memory 75% and the root disk 50% used, the container
// running healthy, received at.
func vmReading(at time.Time) shared.VMReading {
	ms := at.UnixMilli()
	uptime, cpu, started := 86400.0, 40.0, at.Add(-time.Hour).UnixMilli()
	return shared.VMReading{Enabled: true, ReceivedAt: &ms, AttemptedAt: &ms, Host: &shared.VMHost{
		UptimeSeconds: &uptime,
		CPU:           &shared.VMCPU{Cores: 1, Total: 1000, Idle: 600, Percent: &cpu, Load: [3]float64{0.5, 0.4, 0.3}},
		Memory:        &shared.VMMemory{Total: 4000, Available: 1000, SwapTotal: 0, SwapFree: 0},
		Disk:          &shared.VMDisk{Total: 1000, Free: 500, Available: 500},
		Container:     &shared.VMContainer{State: "running", Health: "healthy", StartedAt: &started},
	}}
}

func reasonKeys(reasons []Reason) []string {
	keys := make([]string, len(reasons))
	for i, r := range reasons {
		keys[i] = string(r.Level) + ":" + r.Metric + ":" + r.Name
	}
	return keys
}

func TestJudgeVM(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	v := judgeVM(vmReading(now.Add(-5*time.Minute)), defaultThresholds, now)
	if !v.Enabled || !v.Online || v.Level != LevelOK || len(v.Reasons) != 0 {
		t.Fatalf("fresh = %+v", v)
	}
	if *v.Uptime != 86400 || v.CPU.Cores != 1 || *v.CPU.Percent != 40 || v.Memory.Used != 3000 || v.Memory.Percent != 75 ||
		v.Disk.Used != 500 || v.Disk.Percent != 50 || v.Container.State != "running (healthy)" || !v.Container.Up {
		t.Fatalf("figures = %+v %+v %+v %+v", v.CPU, v.Memory, v.Disk, v.Container)
	}

	cases := []struct {
		name   string
		age    time.Duration
		change func(*shared.VMReading)
		online bool
		level  Level
		want   []string
	}{
		{"stale", 20 * time.Minute, nil, false, LevelWarn, []string{"warn:stale:"}},
		{"lost", 2 * time.Hour, nil, false, LevelProblem, []string{"problem:stale:"}},
		{"never", 0, func(r *shared.VMReading) { r.ReceivedAt, r.Host = nil, nil }, false, LevelProblem, []string{"problem:stale:"}},
		{"container exited", 0, func(r *shared.VMReading) { r.Host.Container.State, r.Host.Container.Health = "exited", "" },
			true, LevelProblem, []string{"problem:unit:contest-harness"}},
		{"container unhealthy", 0, func(r *shared.VMReading) { r.Host.Container.Health = "unhealthy" },
			true, LevelProblem, []string{"problem:unit:contest-harness"}},
		{"container unreadable", 0, func(r *shared.VMReading) { r.Host.Container = nil },
			true, LevelWarn, []string{"warn:unit-unknown:contest-harness"}},
		{"full", 0, func(r *shared.VMReading) {
			r.Host.Disk.Free, r.Host.Disk.Available = 40, 0
			r.Host.Memory.Available = 500
		}, true, LevelProblem, []string{"warn:memory:", "problem:disk:/"}},
	}
	for _, c := range cases {
		r := vmReading(now.Add(-c.age))
		if c.change != nil {
			c.change(&r)
		}
		v := judgeVM(r, defaultThresholds, now)
		got := reasonKeys(v.Reasons)
		if v.Online != c.online || v.Level != c.level || len(got) != len(c.want) {
			t.Fatalf("%s = online %v %s %v", c.name, v.Online, v.Level, got)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%s = %v, want %v", c.name, got, c.want)
			}
		}
	}
	if v := judgeVM(vmReading(now.Add(-2*time.Hour)), defaultThresholds, now); *v.Reasons[0].Value != 120 || *v.Reasons[0].Limit != 60 {
		t.Fatalf("lost reason = %+v", v.Reasons[0])
	}
	if v := judgeVM(shared.VMReading{}, defaultThresholds, now); v.Enabled || v.Level != LevelOK || len(v.Reasons) != 0 {
		t.Fatalf("off = %+v", v)
	}
}

func TestVMRoute(t *testing.T) {
	f := newFixture(t, "")
	path := "/api/server-status/vm"
	for _, p := range []string{path, path + "/history"} {
		testutil.Expect(t, testutil.Do(f.anonymous, http.MethodGet, p, ""), http.StatusUnauthorized)
		testutil.Expect(t, testutil.Do(f.other, http.MethodGet, p, ""), http.StatusForbidden)
	}
	if v := decode[VM](t, testutil.Body(t, f.owner, http.MethodGet, path, "", http.StatusOK)); v.Enabled || v.Thresholds.CPU.Warn != 85 {
		t.Fatalf("without WatchVM = %+v", v)
	}
	if body := testutil.Body(t, f.owner, http.MethodGet, path+"/history", "", http.StatusOK); body != "[]" {
		t.Fatalf("history without WatchVM = %q", body)
	}
	var from time.Time
	history := func(_ context.Context, since time.Time) ([]shared.VMSample, error) {
		from = since
		r := vmReading(f.now)
		return []shared.VMSample{{At: 1, Host: *r.Host}, {At: 2, Host: shared.VMHost{}}}, nil
	}
	f.s.WatchVM(func(context.Context) (shared.VMReading, error) { return vmReading(f.now), nil }, history)
	if v := decode[VM](t, testutil.Body(t, f.owner, http.MethodGet, path, "", http.StatusOK)); !v.Online || v.Container == nil {
		t.Fatalf("watched = %+v", v)
	}
	samples := decode[[]Sample](t, testutil.Body(t, f.owner, http.MethodGet, path+"/history", "", http.StatusOK))
	if !from.Equal(f.now.Add(-24*time.Hour)) || len(samples) != 2 || *samples[0].CPU != 40 || *samples[0].Memory != 75 ||
		*samples[0].Disk != 50 || samples[1].CPU != nil || samples[1].Memory != nil || samples[1].Disk != nil {
		t.Fatalf("history from %v = %+v", from, samples)
	}
	f.s.WatchVM(func(context.Context) (shared.VMReading, error) { return shared.VMReading{}, errors.New("db") }, history)
	testutil.Expect(t, testutil.Do(f.owner, http.MethodGet, path, ""), http.StatusInternalServerError)
}
