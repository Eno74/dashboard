package serverstatus

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"dashboard/internal/testutil"
)

// setBackup makes systemd know the backup's units; service overrides those of one that has not
// run since boot.
func (m *machine) setBackup(next string, service map[string]string) {
	m.units[backupService] = map[string]string{"LoadState": "loaded", "ActiveState": "inactive", "Result": "success",
		"ExecMainStartTimestamp": "", "ExecMainExitTimestamp": "", "InactiveEnterTimestamp": ""}
	maps.Copy(m.units[backupService], service)
	m.units[backupTimer] = map[string]string{"LoadState": "loaded", "ActiveState": "active", "Result": "success", "NextElapseUSecRealtime": next}
}

func unixStamp(t time.Time) string { return fmt.Sprintf("@%d", t.Unix()) }

func wantBackup(t *testing.T, step string, got *Backup, result BackupResult, started, succeeded, failed, next time.Time) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s: no backup", step)
	}
	if got.Result != result {
		t.Errorf("%s: result = %s, want %s", step, got.Result, result)
	}
	for _, f := range []struct {
		name string
		got  *int64
		want time.Time
	}{{"startedAt", got.StartedAt, started}, {"succeededAt", got.SucceededAt, succeeded}, {"failedAt", got.FailedAt, failed}, {"nextAt", got.NextAt, next}} {
		switch {
		case f.want.IsZero() && f.got != nil:
			t.Errorf("%s: %s = %d, want null", step, f.name, *f.got)
		case !f.want.IsZero() && (f.got == nil || *f.got != f.want.UnixMilli()):
			t.Errorf("%s: %s = %v, want %d", step, f.name, f.got, f.want.UnixMilli())
		}
	}
}

func TestBackup(t *testing.T) {
	f := newFixture(t, "")
	var never time.Time
	if st := f.tick(); st.Backup != nil || len(st.Unavailable) != 0 {
		t.Fatalf("machine without the units: %+v, unavailable %v", st.Backup, st.Unavailable)
	}

	// systemd's Result is "success" before the first run too.
	next := time.Date(2026, 12, 4, 19, 20, 0, 0, time.UTC)
	const nextText = "Fri 2026-12-04 19:20:00 UTC"
	f.m.setBackup(nextText, nil)
	st := f.tick()
	wantBackup(t, "no record", st.Backup, BackupNone, never, never, never, next)
	if st.Level != LevelOK {
		t.Fatalf("no record: %+v", st.Reasons)
	}

	// The timer keeps the elapsed time while its service runs.
	started := f.now.Add(-time.Minute)
	f.m.setBackup("Thu 2026-12-03 11:00:00 UTC", map[string]string{"ActiveState": "activating", "ExecMainStartTimestamp": unixStamp(started)})
	wantBackup(t, "running", f.tick().Backup, BackupRunning, started, never, never, never)

	ok := f.now
	f.m.setBackup(nextText, map[string]string{"ExecMainStartTimestamp": unixStamp(started), "ExecMainExitTimestamp": unixStamp(ok)})
	wantBackup(t, "success", f.tick().Backup, BackupSuccess, never, ok, never, next)

	// A reboot empties systemd's times; the stored success stays.
	f.m.setBackup(nextText, nil)
	wantBackup(t, "reboot", f.tick().Backup, BackupSuccess, never, ok, never, next)

	// A failed run keeps the last success, also after a reboot, and is no verdict of its own.
	failed := f.now
	f.m.setBackup(nextText, map[string]string{"ActiveState": "failed", "Result": "exit-code", "ExecMainExitTimestamp": unixStamp(failed)})
	st = f.tick()
	wantBackup(t, "failed", st.Backup, BackupFailed, never, ok, failed, next)
	if st.Level != LevelOK {
		t.Fatalf("one failed run: %+v", st.Reasons)
	}
	f.m.setBackup(nextText, nil)
	wantBackup(t, "failed, then reboot", f.tick().Backup, BackupFailed, never, ok, failed, next)

	f.m.fail = true
	st = f.tick()
	wantBackup(t, "systemctl fails", st.Backup, BackupFailed, never, ok, failed, never)
	if !slices.Contains(st.Unavailable, "backup") {
		t.Fatalf("unavailable = %v", st.Unavailable)
	}
	f.m.fail = false

	body := testutil.Body(t, f.owner, http.MethodGet, "/api/server-status", "", http.StatusOK)
	if !strings.Contains(body, fmt.Sprintf(`"backup":{"result":"failed","startedAt":null,"succeededAt":%d,"failedAt":%d,"nextAt":null}`, ok.UnixMilli(), failed.UnixMilli())) {
		t.Fatalf("body = %s", body)
	}
}

// Over 36 hours without a success is a warning on the page and in /status, but no alert: the
// contest VM alerts about backups itself.
func TestBackupStale(t *testing.T) {
	f := newFixture(t, "")
	var sent []string
	f.s.SendAlerts("", func(_ context.Context, text string) error {
		sent = append(sent, text)
		return nil
	})
	ok := f.now
	f.m.setBackup("", map[string]string{"ExecMainExitTimestamp": unixStamp(ok)})
	f.now = ok.Add(backupStale - time.Minute)
	if st := f.tick(); st.Level != LevelOK {
		t.Fatalf("at 36 hours: %+v", st.Reasons)
	}
	f.now = ok.Add(37 * time.Hour)
	var st *Status
	for range levelConfirm + 1 {
		st = f.tick()
	}
	if st.Level != LevelWarn || len(st.Reasons) != 1 || st.Reasons[0].Metric != "backup" || *st.Reasons[0].Value != 37 || *st.Reasons[0].Limit != 36 {
		t.Fatalf("after 37 hours: %s %+v", st.Level, st.Reasons)
	}
	if len(sent) != 0 {
		t.Fatalf("alerts = %q", sent)
	}
	if text := f.s.Summary(); !strings.Contains(text, "이유: 마지막 백업 성공 37시간 전 (기준 36시간)") {
		t.Fatalf("summary = %s", text)
	}
}
