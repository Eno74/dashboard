package serverstatus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"dashboard/internal/store"
	"dashboard/internal/testutil"
)

// machine is a fake /proc, /sys, statfs and systemctl the collector reads instead of the real ones.
type machine struct {
	t     *testing.T
	proc  string
	sys   string
	units map[string]map[string]string // `systemctl show` properties by unit name; user units as "user:<name>"
	fail  bool                         // systemctl exits with an error
	calls [][]string
	// reports are the status reports by account; an account without one does not answer.
	reports map[string]string
}

func newMachine(t *testing.T) *machine {
	t.Helper()
	m := &machine{t: t, proc: t.TempDir(), sys: t.TempDir(), units: map[string]map[string]string{}, reports: map[string]string{}}
	m.write(m.proc, "uptime", "93784.52 1000.00\n")
	m.write(m.proc, "loadavg", "0.50 0.40 0.30 2/400 1234\n")
	m.write(m.proc, "meminfo", "MemTotal:       16000000 kB\nMemFree:  1000000 kB\nMemAvailable:   4000000 kB\nSwapTotal:  2000000 kB\nSwapFree:   1500000 kB\n")
	m.write(m.proc, "self/mounts", strings.Join([]string{
		"/dev/mapper/vg-root / ext4 rw,relatime 0 0",
		"proc /proc proc rw 0 0",
		"/dev/nvme0n1p2 /boot ext4 rw 0 0",
		"/dev/nvme0n1p2 /mnt/bind\\040copy ext4 rw 0 0",
		"/dev/loop0 /snap/core squashfs ro 0 0",
		"tmpfs /run tmpfs rw 0 0",
	}, "\n")+"\n")
	m.cpu(0, 0)
	m.net(1000, 2000)
	m.write(m.sys, "class/hwmon/hwmon0/name", "k10temp\n")
	m.write(m.sys, "class/hwmon/hwmon0/temp1_input", "55250\n")
	m.write(m.sys, "class/hwmon/hwmon0/temp1_label", "Tctl\n")
	m.write(m.sys, "class/hwmon/hwmon1/name", "nvme\n")
	m.write(m.sys, "class/hwmon/hwmon1/temp1_input", "41850\n")
	// A switched-off sensor fails to read and is skipped.
	m.write(m.sys, "class/hwmon/hwmon2/name", "iwlwifi_1\n")
	m.write(m.sys, "class/hwmon/hwmon2/temp1_input", "")
	m.process("1", "systemd", "0", "12000 kB")
	m.process("2", "kthreadd", "0", "")
	m.process("300", "big", "1000", "900000 kB")
	m.process("301", "small", "1003", "1000 kB")
	m.process("302", "vaultd", "1004", "50000 kB")
	return m
}

func (m *machine) write(dir, name, content string) {
	m.t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		m.t.Fatal(err)
	}
}

// cpu writes /proc/stat with busy and idle ticks on each of two cores.
func (m *machine) cpu(busy, idle uint64) {
	line := func(name string, n uint64) string {
		return fmt.Sprintf("%s %d 0 0 %d 0 0 0 0 0 0\n", name, busy*n, idle*n)
	}
	m.write(m.proc, "stat", line("cpu", 2)+line("cpu0", 1)+line("cpu1", 1)+"intr 1 2 3\nbtime 1700000000\n")
}

func (m *machine) net(rx, tx uint64) {
	m.write(m.proc, "net/dev", "Inter-|   Receive\n face |bytes    packets\n"+
		fmt.Sprintf("    lo: 999 1 0 0 0 0 0 0 999 1 0 0 0 0 0 0\n  eth0: %d 10 0 0 0 0 0 0 %d 10 0 0 0 0 0 0\n", rx, tx)+
		"  wlan0: 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n")
}

func (m *machine) process(pid, name, uid, rss string) {
	status := fmt.Sprintf("Name:\t%s\nState:\tS (sleeping)\nUid:\t%s\t%s\t%s\t%s\n", name, uid, uid, uid, uid)
	if rss != "" {
		status += "VmRSS:\t   " + rss + "\n"
	}
	m.write(m.proc, pid+"/status", status)
	// The command line holds a secret the listing must never show.
	m.write(m.proc, pid+"/cmdline", name+"\x00--token=hunter2\x00")
}

func (m *machine) statfs(path string, st *syscall.Statfs_t) error {
	switch path {
	case "/":
		// 100 blocks of 4096: 70 used, 25 free for users, 5 reserved.
		*st = syscall.Statfs_t{Bsize: 4096, Blocks: 100, Bfree: 30, Bavail: 25}
	case "/boot":
		*st = syscall.Statfs_t{Bsize: 1024, Blocks: 1000, Bfree: 900, Bavail: 900}
	default:
		return errors.New("unexpected statfs " + path)
	}
	return nil
}

func (m *machine) systemctl(_ context.Context, user bool, args []string) ([]byte, error) {
	m.calls = append(m.calls, append([]string{fmt.Sprint(user)}, args...))
	if m.fail {
		return nil, errors.New("systemctl failed")
	}
	i := slices.Index(args, "--")
	if i < 0 || !slices.Contains(args, "--timestamp=unix") {
		m.t.Fatalf("systemctl args %q", args)
	}
	var out strings.Builder
	for _, name := range args[i+1:] {
		key := name
		if user {
			key = "user:" + name
		}
		props, ok := m.units[key]
		if !ok {
			props = map[string]string{"Id": name, "LoadState": "not-found", "ActiveState": "inactive", "SubState": "dead", "StateChangeTimestamp": ""}
		}
		for k, v := range props {
			fmt.Fprintf(&out, "%s=%s\n", k, v)
		}
		out.WriteString("\n")
	}
	return []byte(out.String()), nil
}

func running(id string, since int64) map[string]string {
	return map[string]string{"Id": id, "LoadState": "loaded", "ActiveState": "active", "SubState": "running",
		"StateChangeTimestamp": fmt.Sprintf("@%d", since), "Triggers": ""}
}

type fixture struct {
	s            *Server
	m            *machine
	now          time.Time
	owner, other http.Handler
	anonymous    http.Handler
}

func newFixture(t *testing.T, units string) *fixture {
	t.Helper()
	t.Setenv(ownerEnv, "Owner@Example.com ")
	t.Setenv(unitsEnv, units)
	db, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	f := &fixture{m: newMachine(t), now: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)}
	f.s = Load(db)
	f.s.src = source{proc: f.m.proc, sys: f.m.sys, gpuIDs: filepath.Join(f.m.sys, "amdgpu.ids"), statfs: f.m.statfs, systemctl: f.m.systemctl, report: f.m.report,
		lookupUID: func(uid string) string {
			if name, ok := map[string]string{"0": "root", "1000": "alice"}[uid]; ok {
				return name
			}
			return uid
		}}
	f.s.now = func() time.Time { return f.now }
	mux := http.NewServeMux()
	f.s.Register(mux, testutil.Authed)
	f.owner = testutil.AsUser(mux, testutil.AddUser(t, db, "sub-o", "owner@example.com"))
	f.other = testutil.AsUser(mux, testutil.AddUser(t, db, "sub-b", "b@example.com"))
	f.anonymous = mux
	return f
}

// tick advances the clock a minute and collects.
func (f *fixture) tick() *Status {
	f.now = f.now.Add(time.Minute)
	return f.s.collect(context.Background())
}

func decode[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return v
}

// Only the status owner reads anything; the status waits for the first reading.
func TestOwnerOnly(t *testing.T) {
	f := newFixture(t, "")
	for _, path := range []string{"/api/server-status", "/api/server-status/history", "/api/server-status/processes"} {
		testutil.Expect(t, testutil.Do(f.anonymous, http.MethodGet, path, ""), http.StatusForbidden)
		testutil.Expect(t, testutil.Do(f.other, http.MethodGet, path, ""), http.StatusForbidden)
	}
	testutil.Expect(t, testutil.Do(f.owner, http.MethodGet, "/api/server-status", ""), http.StatusServiceUnavailable)
	f.tick()
	testutil.Expect(t, testutil.Do(f.owner, http.MethodGet, "/api/server-status", ""), http.StatusOK)
}

func TestNobodyWithoutOwner(t *testing.T) {
	f := newFixture(t, "")
	f.s.owner = ""
	f.tick()
	testutil.Expect(t, testutil.Do(f.owner, http.MethodGet, "/api/server-status", ""), http.StatusForbidden)
}

// The figures of two readings a minute apart: CPU and network averaged over the minute.
func TestReading(t *testing.T) {
	f := newFixture(t, "")
	first := f.tick()
	if first.CPU.Percent != nil || first.Network[0].RxRate != nil {
		t.Fatalf("first reading has averages: cpu %v, net %+v", first.CPU.Percent, first.Network[0])
	}
	f.m.cpu(30, 70) // 30 busy of 100 ticks per core since the baseline
	f.m.net(1000+6000, 2000+120)
	f.tick()

	st := decode[Status](t, testutil.Body(t, f.owner, http.MethodGet, "/api/server-status", "", http.StatusOK))
	if st.CPU.Percent == nil || *st.CPU.Percent != 30 || !slices.Equal(st.CPU.Cores, []float64{30, 30}) {
		t.Fatalf("cpu = %v %v", st.CPU.Percent, st.CPU.Cores)
	}
	if st.CPU.Load == nil || *st.CPU.Load != [3]float64{0.5, 0.4, 0.3} {
		t.Fatalf("load = %v", st.CPU.Load)
	}
	if st.Uptime == nil || *st.Uptime != 93784 {
		t.Fatalf("uptime = %v", st.Uptime)
	}
	want := Memory{Total: 16000000 * 1024, Used: 12000000 * 1024, Percent: 75, SwapTotal: 2000000 * 1024, SwapUsed: 500000 * 1024}
	if st.Memory == nil || *st.Memory != want {
		t.Fatalf("memory = %+v", st.Memory)
	}
	// Each device once (the bind mount repeats /boot's), only real filesystems; used / (used + available).
	if len(st.Disks) != 2 || st.Disks[0] != (Disk{Mount: "/", Total: 409600, Used: 286720, Percent: 73.7}) ||
		st.Disks[1] != (Disk{Mount: "/boot", Total: 1024000, Used: 102400, Percent: 10}) {
		t.Fatalf("disks = %+v", st.Disks)
	}
	// Loopback and idle interfaces are left out; rates are per second over the minute.
	if len(st.Network) != 1 || st.Network[0].Name != "eth0" || *st.Network[0].RxRate != 100 || *st.Network[0].TxRate != 2 {
		t.Fatalf("network = %+v", st.Network)
	}
	if !slices.Equal(st.Temperatures, []Sensor{{"k10temp Tctl", 55.3}, {"nvme", 41.9}}) {
		t.Fatalf("temperatures = %+v", st.Temperatures)
	}
	if st.Level != LevelOK || len(st.Reasons) != 0 || len(st.Unavailable) != 0 || st.Thresholds != defaultThresholds {
		t.Fatalf("verdict = %s %+v, unavailable %v", st.Level, st.Reasons, st.Unavailable)
	}
}

// A section that cannot be read is named and left empty; the rest still shows.
func TestUnreadableSections(t *testing.T) {
	f := newFixture(t, "")
	_ = os.Remove(filepath.Join(f.m.proc, "meminfo"))
	_ = os.RemoveAll(filepath.Join(f.m.sys, "class"))
	st := f.tick()
	if st.Memory != nil || len(st.Temperatures) != 0 || !slices.Equal(st.Unavailable, []string{"memory", "temperatures"}) {
		t.Fatalf("memory %v, temperatures %v, unavailable %v", st.Memory, st.Temperatures, st.Unavailable)
	}
	if len(st.Disks) != 2 {
		t.Fatalf("disks = %+v", st.Disks)
	}
}

// One sample a minute from the second reading on; a week-old sample goes, the day shows oldest first.
func TestHistory(t *testing.T) {
	f := newFixture(t, "")
	ctx := context.Background()
	old := f.now.Add(-8 * 24 * time.Hour).UnixMilli()
	yesterday := f.now.Add(-30 * time.Hour).UnixMilli()
	for _, at := range []int64{old, yesterday} {
		if _, err := f.s.db.Exec(`INSERT INTO server_samples (at, cpu, memory, disk) VALUES (?, 1, 2, 3)`, at); err != nil {
			t.Fatal(err)
		}
	}
	f.tick()
	f.m.cpu(50, 50)
	f.tick()
	f.m.cpu(70, 130)
	f.tick()
	var count int
	if err := f.s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM server_samples WHERE at = ?`, old).Scan(&count); err != nil || count != 0 {
		t.Fatalf("week-old sample kept: %d %v", count, err)
	}
	samples := decode[[]Sample](t, testutil.Body(t, f.owner, http.MethodGet, "/api/server-status/history", "", http.StatusOK))
	if len(samples) != 2 || samples[0].At >= samples[1].At {
		t.Fatalf("samples = %+v", samples)
	}
	if *samples[0].CPU != 50 || *samples[1].CPU != 20 || *samples[1].Memory != 75 || *samples[1].Disk != 73.7 {
		t.Fatalf("samples = %v %v %v %v", *samples[0].CPU, *samples[1].CPU, *samples[1].Memory, *samples[1].Disk)
	}
}

// The biggest processes by resident memory with owner and name only, kernel threads left out.
func TestProcesses(t *testing.T) {
	f := newFixture(t, "")
	body := testutil.Body(t, f.owner, http.MethodGet, "/api/server-status/processes", "", http.StatusOK)
	if strings.Contains(body, "hunter2") || strings.Contains(body, "kthreadd") {
		t.Fatalf("processes leak: %s", body)
	}
	got := decode[[]Process](t, body)
	want := []Process{{"alice", "big", 900000 * 1024}, {"1004", "vaultd", 50000 * 1024}, {"root", "systemd", 12000 * 1024}, {"1003", "small", 1000 * 1024}}
	if !slices.Equal(got, want) {
		t.Fatalf("processes = %+v", got)
	}
	if top, err := f.s.topProcesses(2); err != nil || len(top) != 2 || top[1].Command != "vaultd" {
		t.Fatalf("top 2 = %+v %v", top, err)
	}
}

func TestParseUnits(t *testing.T) {
	got := parseUnits(" web=web.service, user:tunneld ,vault=proc:vaultd,runner.timer,, -bad, =x, a=, proc:has space, proc:waytoolongprocessname, web.service, web=web.service," +
		"user:apps/notes, study=podman:apps/study, podman:apps/web.1, podman:study, podman:Apps/x, podman:apps/-x, user:apps/, user:/x, podman:apps/a/b, proc:a/b")
	want := []unitSpec{
		{key: "web.service", name: "web", kind: systemUnit, target: "web.service"},
		{key: "user:tunneld", name: "tunneld", kind: userUnit, target: "tunneld"},
		{key: "proc:vaultd", name: "vault", kind: procUnit, target: "vaultd"},
		{key: "runner.timer", name: "runner.timer", kind: systemUnit, target: "runner.timer"},
		{key: "user:apps/notes", name: "notes", kind: reportUnit, account: "apps", target: "notes"},
		{key: "podman:apps/study", name: "study", kind: containerUnit, account: "apps", target: "study"},
		{key: "podman:apps/web.1", name: "web.1", kind: containerUnit, account: "apps", target: "web.1"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("units = %+v", got)
	}
}

func unitNamed(t *testing.T, st *Status, name string) Unit {
	t.Helper()
	for _, u := range st.Units {
		if u.Name == name {
			return u
		}
	}
	t.Fatalf("no unit %s in %+v", name, st.Units)
	return Unit{}
}

// Watched services: system and user units in one systemctl call each, a timer's last run, a process;
// first sightings take systemd's time, a change is stored with the reading that saw it.
func TestUnits(t *testing.T) {
	f := newFixture(t, "web=web.service,user:tunnel,runner.timer,missing.service,vault=proc:vaultd,gone=proc:nothere")
	since := f.now.Add(-48 * time.Hour).Unix()
	f.m.units["web.service"] = running("web.service", since)
	f.m.units["user:tunnel"] = running("tunnel.service", since)
	timer := running("runner.timer", since)
	timer["SubState"], timer["Triggers"] = "waiting", "runner.service"
	f.m.units["runner.timer"] = timer
	f.m.units["runner.service"] = map[string]string{"Id": "runner.service", "ActiveState": "failed"}

	st := f.tick()
	// The fourth call reads the backup's units.
	if len(f.m.calls) != 4 || f.m.calls[0][0] != "false" || f.m.calls[2][0] != "true" {
		t.Fatalf("systemctl calls = %q", f.m.calls)
	}
	web := unitNamed(t, st, "web")
	if web.Up == nil || !*web.Up || web.State != "active (running)" || *web.ChangedAt != since*1000 {
		t.Fatalf("web = %+v", web)
	}
	if tunnel := unitNamed(t, st, "tunnel"); tunnel.Up == nil || !*tunnel.Up {
		t.Fatalf("tunnel = %+v", tunnel)
	}
	if r := unitNamed(t, st, "runner.timer"); !*r.Up || !r.LastRunFailed || r.State != "active (waiting)" {
		t.Fatalf("runner = %+v", r)
	}
	if m := unitNamed(t, st, "missing.service"); *m.Up || m.State != "not-found" || *m.ChangedAt != f.now.UnixMilli() {
		t.Fatalf("missing = %+v", m)
	}
	if v := unitNamed(t, st, "vault"); !*v.Up || v.State != "running" {
		t.Fatalf("vault = %+v", v)
	}
	if g := unitNamed(t, st, "gone"); *g.Up || g.State != "not running" {
		t.Fatalf("gone = %+v", g)
	}
	if st.Level != LevelProblem || len(st.Reasons) != 3 ||
		st.Reasons[0] != (Reason{Level: LevelWarn, Metric: "unit-run", Name: "runner.timer"}) ||
		st.Reasons[1] != (Reason{Level: LevelProblem, Metric: "unit", Name: "missing.service"}) ||
		st.Reasons[2] != (Reason{Level: LevelProblem, Metric: "unit", Name: "gone"}) {
		t.Fatalf("verdict = %s %+v", st.Level, st.Reasons)
	}

	// web goes down: one change at this reading; an unchanged service stores nothing.
	f.m.units["web.service"]["ActiveState"], f.m.units["web.service"]["SubState"] = "failed", "failed"
	f.m.units["web.service"]["StateChangeTimestamp"] = "@0"
	st = f.tick()
	if web := unitNamed(t, st, "web"); *web.Up || *web.ChangedAt != f.now.UnixMilli() {
		t.Fatalf("web down = %+v", web)
	}
	var rows int
	if err := f.s.db.QueryRow(`SELECT COUNT(*) FROM server_unit_changes`).Scan(&rows); err != nil || rows != 7 {
		t.Fatalf("changes = %d %v", rows, err)
	}

	// systemctl fails: unknown, not down, and the stored change stays.
	f.m.fail = true
	downAt := f.now.UnixMilli()
	st = f.tick()
	if web := unitNamed(t, st, "web"); web.Up != nil || web.State != "unknown" || *web.ChangedAt != downAt {
		t.Fatalf("web unknown = %+v", web)
	}
	if !slices.Contains(st.Unavailable, "units") || st.Reasons[0] != (Reason{Level: LevelWarn, Metric: "unit-unknown", Name: "web"}) {
		t.Fatalf("unknown verdict = %+v, unavailable %v", st.Reasons, st.Unavailable)
	}

	// A restarted server reads the last changes back from the database.
	f.m.fail = false
	f.s.unitLast = nil
	st = f.tick()
	if web := unitNamed(t, st, "web"); *web.ChangedAt != downAt {
		t.Fatalf("web after restart = %+v", web)
	}
}

// Old changes go, but each service keeps its latest even when it is older.
func TestUnitChangesPruned(t *testing.T) {
	f := newFixture(t, "")
	ctx := context.Background()
	day := 24 * time.Hour.Milliseconds()
	now := f.now.UnixMilli()
	for _, c := range []struct {
		unit string
		at   int64
	}{{"a", now - 200*day}, {"a", now - 100*day}, {"b", now - 200*day}, {"a", now - day}} {
		if _, err := f.s.db.Exec(`INSERT INTO server_unit_changes (unit, at, up, state) VALUES (?, ?, 1, 'x')`, c.unit, c.at); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.s.storeUnitChange(ctx, "c", now, true, "x"); err != nil {
		t.Fatal(err)
	}
	rows, err := f.s.db.Query(`SELECT unit, at FROM server_unit_changes ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var unit string
		var at int64
		if err := rows.Scan(&unit, &at); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%s@%d", unit, (now-at)/day))
	}
	if !slices.Equal(got, []string{"b@200", "a@1", "c@0"}) {
		t.Fatalf("kept = %v", got)
	}
}

func TestJudge(t *testing.T) {
	pct := func(v float64) *float64 { return &v }
	st := &Status{
		CPU:          CPU{Percent: pct(84.9)},
		Memory:       &Memory{Percent: 85},
		Disks:        []Disk{{Mount: "/", Percent: 95}, {Mount: "/boot", Percent: 10}},
		Temperatures: []Sensor{{"k10temp Tctl", 80}},
	}
	level, reasons := Judge(st, defaultThresholds)
	want := []Reason{
		{Level: LevelWarn, Metric: "memory", Value: pct(85), Limit: pct(85)},
		{Level: LevelProblem, Metric: "disk", Name: "/", Value: pct(95), Limit: pct(95)},
		{Level: LevelWarn, Metric: "temperature", Name: "k10temp Tctl", Value: pct(80), Limit: pct(80)},
	}
	if level != LevelProblem || len(reasons) != len(want) {
		t.Fatalf("judge = %s %+v", level, reasons)
	}
	for i := range want {
		r, w := reasons[i], want[i]
		if r.Level != w.Level || r.Metric != w.Metric || r.Name != w.Name || *r.Value != *w.Value || *r.Limit != *w.Limit {
			t.Fatalf("reason %d = %+v, want %+v", i, r, w)
		}
	}
	if level, reasons := Judge(&Status{CPU: CPU{Percent: pct(90)}}, defaultThresholds); level != LevelWarn || len(reasons) != 1 {
		t.Fatalf("cpu 90 = %s %+v", level, reasons)
	}
	if level, _ := Judge(&Status{}, defaultThresholds); level != LevelOK {
		t.Fatalf("empty = %s", level)
	}
}

func TestLoadThresholds(t *testing.T) {
	t.Setenv("DASHBOARD_STATUS_CPU", " 70, 90 ")
	t.Setenv("DASHBOARD_STATUS_MEMORY", "90,80")
	t.Setenv("DASHBOARD_STATUS_DISK", "NaN,90")
	t.Setenv("DASHBOARD_STATUS_TEMPERATURE", "75")
	got := loadThresholds()
	want := defaultThresholds
	want.CPU = Limit{Warn: 70, Problem: 90}
	if got != want {
		t.Fatalf("thresholds = %+v", got)
	}
}
