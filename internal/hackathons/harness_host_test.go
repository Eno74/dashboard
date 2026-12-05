package hackathons

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// hostDoc is the export's host value: one core whose counters stand at total and idle, the
// container in state.
func hostDoc(total, idle uint64, state string) map[string]any {
	return map[string]any{
		"uptime":    3600.5,
		"cpu":       map[string]any{"cores": 1, "total": total, "idle": idle, "load": []float64{0.5, 0.25, 0.1}},
		"memory":    map[string]any{"total": 6 << 30, "available": 5 << 30, "swap_total": 0, "swap_free": 0},
		"disk":      map[string]any{"total": 100 << 30, "free": 88 << 30, "available": 85 << 30},
		"container": map[string]any{"state": state, "health": "", "started_at": 1_796_400_000},
	}
}

// The host comes with the document and with the error form, survives a broken contest list and a
// failed ssh, and its CPU use is the share of the counters' growth between two close readings.
func TestHarnessHostPulls(t *testing.T) {
	f, h := newFakeHarness(t, false)
	ctx := context.Background()
	read := func() (pct *float64, state string, at int64, errCode string) {
		t.Helper()
		r, err := f.s.VMReading(ctx)
		if err != nil || !r.Enabled || r.Host == nil || r.ReceivedAt == nil {
			t.Fatalf("reading = %+v, %v", r, err)
		}
		if r.Error != nil {
			errCode = *r.Error
		}
		return r.Host.CPU.Percent, r.Host.Container.State, *r.ReceivedAt, errCode
	}

	if r, err := f.s.VMReading(ctx); err != nil || r.Host != nil || r.ReceivedAt != nil || r.AttemptedAt != nil {
		t.Fatalf("before any pull = %+v, %v", r, err)
	}
	doc := harnessFixture(t)
	doc["host"] = hostDoc(1000, 800, "running")
	f.export(doc, 0)
	f.pull(0)
	if pct, state, _, _ := read(); pct != nil || state != "running" {
		t.Fatalf("first = %v %s", pct, state)
	}
	if v := readView(t, h); v.Snapshot == nil {
		t.Fatal("snapshot with a host refused")
	}

	doc["host"] = hostDoc(2000, 1550, "running")
	f.export(doc, 0)
	f.pull(5 * time.Minute)
	if pct, _, _, _ := read(); pct == nil || *pct != 25 {
		t.Fatalf("5 minutes later = %v", pct)
	}

	f.export(map[string]any{"version": 1, "error": "container_unavailable", "host": hostDoc(3000, 2400, "exited")}, 1)
	f.pull(5 * time.Minute)
	if pct, state, at, code := read(); pct == nil || *pct != 15 || state != "exited" || at != f.clock.UnixMilli() ||
		code != "remote:container_unavailable" {
		t.Fatalf("error form = %v %s %d %s", pct, state, at, code)
	}
	received := f.clock.UnixMilli()

	f.export(nil, 255)
	f.pull(5 * time.Minute)
	if _, state, at, code := read(); state != "exited" || at != received || code != "ssh_failed" {
		t.Fatalf("after ssh failed = %s %d %s", state, at, code)
	}

	// A broken contest list keeps the host; a broken host keeps the snapshot.
	bad := harnessFixture(t)
	firstEntry(bad)["url"] = "javascript:alert(1)"
	bad["host"] = hostDoc(4000, 3000, "running")
	f.export(bad, 0)
	f.pull(5 * time.Minute)
	if pct, state, at, code := read(); pct == nil || *pct != 40 || state != "running" || at != f.clock.UnixMilli() ||
		code != "invalid:entries[0].url" {
		t.Fatalf("broken list = %v %s %d %s", pct, state, at, code)
	}
	received = f.clock.UnixMilli()
	doc["host"] = map[string]any{"cpu": map[string]any{"cores": 0, "total": 1, "idle": 0, "load": []float64{0, 0, 0}}}
	f.export(doc, 0)
	f.pull(5 * time.Minute)
	if _, _, at, code := read(); at != received || code != "" {
		t.Fatalf("broken host = %d %q", at, code)
	}

	// After a reboot the counters start again: no CPU use.
	doc["host"] = hostDoc(4100, 3050, "running")
	f.export(doc, 0)
	f.pull(time.Minute)
	doc["host"] = hostDoc(100, 90, "running")
	f.export(doc, 0)
	f.pull(5 * time.Minute)
	if pct, _, _, _ := read(); pct != nil {
		t.Fatalf("after reboot = %v", *pct)
	}

	// Every stored reading is a chart sample, oldest first; a week later only the new one is kept.
	samples, err := f.s.VMHistory(ctx, time.Time{})
	if err != nil || len(samples) != 6 || samples[0].At >= samples[5].At || samples[1].Host.CPU.Percent == nil || *samples[1].Host.CPU.Percent != 25 {
		t.Fatalf("history = %+v, %v", samples, err)
	}
	if recent, err := f.s.VMHistory(ctx, f.clock.Add(-time.Minute)); err != nil || len(recent) != 1 {
		t.Fatalf("last minute = %+v, %v", recent, err)
	}
	f.export(doc, 0)
	f.pull(8 * 24 * time.Hour)
	if samples, err := f.s.VMHistory(ctx, time.Time{}); err != nil || len(samples) != 1 || samples[0].At != f.clock.UnixMilli() {
		t.Fatalf("after a week = %+v, %v", samples, err)
	}
}

func TestHarnessHostRefused(t *testing.T) {
	good := hostDoc(10, 5, "running")
	if host, fail := parseHarnessHost(encode(t, good)); fail != nil || *host.UptimeSeconds != 3600.5 ||
		*host.Container.StartedAt != 1_796_400_000_000 || host.Disk.Available != 85<<30 {
		t.Fatalf("good = %+v %v", host, fail)
	}
	if host, fail := parseHarnessHost(json.RawMessage(`{"uptime":null,"cpu":null,"memory":null,"disk":null,"container":null}`)); fail != nil ||
		host.CPU != nil || host.Container != nil {
		t.Fatalf("all null = %+v %v", host, fail)
	}
	with := func(part string, value any) map[string]any {
		doc := hostDoc(10, 5, "running")
		doc[part] = value
		return doc
	}
	for _, c := range []struct {
		doc  any
		code string
	}{
		{map[string]any{"uptime": 1, "hostname": "vm"}, "invalid:host"},
		{[]int{1}, "invalid:host"},
		{with("uptime", -1), "invalid:host.uptime"},
		{with("cpu", map[string]any{"cores": 1, "total": 1, "idle": 2, "load": []float64{0, 0, 0}}), "invalid:host.cpu"},
		{with("cpu", map[string]any{"cores": 1, "total": 2, "idle": 1, "load": []float64{0, 0}}), "invalid:host.cpu"},
		{with("cpu", map[string]any{"cores": 1, "total": -2, "idle": 1, "load": []float64{0, 0, 0}}), "invalid:host"},
		{with("memory", map[string]any{"total": 1, "available": 2, "swap_total": 0, "swap_free": 0}), "invalid:host.memory"},
		{with("disk", map[string]any{"total": 10, "free": 5, "available": 6}), "invalid:host.disk"},
		{with("container", map[string]any{"state": "Running", "health": "", "started_at": nil}), "invalid:host.container"},
		{with("container", map[string]any{"state": "running", "health": "ok\u202e", "started_at": nil}), "invalid:host.container"},
		{with("container", map[string]any{"state": "running", "health": "", "started_at": -5}), "invalid:host.container"},
		{with("container", map[string]any{"state": "running", "health": "", "image": "x"}), "invalid:host"},
	} {
		host, fail := parseHarnessHost(encode(t, c.doc))
		if fail == nil || fail.code != c.code {
			t.Fatalf("%s: host %+v, failure %v, want %s", strings.TrimSpace(string(encode(t, c.doc))), host, fail, c.code)
		}
	}
}
