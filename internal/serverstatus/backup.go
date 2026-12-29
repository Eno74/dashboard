package serverstatus

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"time"
)

const (
	// backupService runs the server's nightly backup to the contest VM; backupTimer starts it.
	backupService = "ser8-backup.service"
	backupTimer   = "ser8-backup.timer"
	// backupStale is how old the last successful backup may get before the verdict is warn: one
	// nightly run may fail.
	backupStale = 36 * time.Hour
	// systemdTime is how systemctl prints a timer's next run even with --timestamp=unix (runSystemctl
	// sets TZ=UTC).
	systemdTime = "Mon 2006-01-02 15:04:05 MST"
)

// BackupResult is how the latest backup run stands.
type BackupResult string

const (
	BackupSuccess BackupResult = "success"
	BackupFailed  BackupResult = "failed"
	BackupRunning BackupResult = "running"
	BackupNone    BackupResult = "none" // no run known
)

// Backup is the machine's own backup. Times are Unix ms, null when unknown: SucceededAt and
// FailedAt are the ends of the last successful and the last failed run, StartedAt the start of the
// one running now, NextAt the timer's next run.
type Backup struct {
	Result      BackupResult `json:"result"`
	StartedAt   *int64       `json:"startedAt"`
	SucceededAt *int64       `json:"succeededAt"`
	FailedAt    *int64       `json:"failedAt"`
	NextAt      *int64       `json:"nextAt"`
}

// readBackup reads the backup's units and stores the end of its latest run, because systemd
// forgets it at a reboot. It is nil on a machine without the backup. When systemctl fails, the
// stored ends are returned with the error.
func (s *Server) readBackup(ctx context.Context, now time.Time) (*Backup, error) {
	blocks, err := s.show(ctx, false, []string{"LoadState", "ActiveState", "Result", "ExecMainStartTimestamp",
		"ExecMainExitTimestamp", "InactiveEnterTimestamp", "NextElapseUSecRealtime"}, []string{backupService, backupTimer})
	if err == nil && blocks[0]["LoadState"] != "loaded" {
		return nil, nil
	}
	b := &Backup{}
	row := s.db.QueryRowContext(ctx, `SELECT succeeded_at, failed_at FROM server_backup`)
	if dbErr := row.Scan(&b.SucceededAt, &b.FailedAt); dbErr != nil && !errors.Is(dbErr, sql.ErrNoRows) {
		log.Printf("server status backup: %v", dbErr)
	}
	if err == nil {
		if b.applyShow(blocks[0], blocks[1], now) {
			if _, dbErr := s.db.ExecContext(ctx, `INSERT INTO server_backup (id, succeeded_at, failed_at) VALUES (1, ?, ?)
				ON CONFLICT (id) DO UPDATE SET succeeded_at = excluded.succeeded_at, failed_at = excluded.failed_at`,
				b.SucceededAt, b.FailedAt); dbErr != nil {
				log.Printf("server status backup: %v", dbErr)
			}
		}
	} else if b.SucceededAt == nil && b.FailedAt == nil {
		return nil, err
	}
	switch {
	case b.StartedAt != nil:
		b.Result = BackupRunning
	case b.SucceededAt == nil && b.FailedAt == nil:
		b.Result = BackupNone
	case b.FailedAt == nil || (b.SucceededAt != nil && *b.SucceededAt >= *b.FailedAt):
		b.Result = BackupSuccess
	default:
		b.Result = BackupFailed
	}
	return b, err
}

// applyShow adds what systemd knows to the stored ends and reports whether it knew a newer end.
// Without a run since boot systemd still says Result=success, so only a run with an end time counts.
func (b *Backup) applyShow(service, timer map[string]string, now time.Time) bool {
	if next, err := time.Parse(systemdTime, timer["NextElapseUSecRealtime"]); err == nil && next.After(now) {
		at := next.UnixMilli()
		b.NextAt = &at
	}
	state := service["ActiveState"]
	if state != "inactive" && state != "failed" {
		at := unixMillis(service["ExecMainStartTimestamp"])
		if at == 0 {
			at = now.UnixMilli()
		}
		b.StartedAt = &at
		return false
	}
	end := unixMillis(service["ExecMainExitTimestamp"])
	last := &b.SucceededAt
	if state == "failed" || service["Result"] != "success" {
		last = &b.FailedAt
		if end == 0 { // failed before its command ran
			end = unixMillis(service["InactiveEnterTimestamp"])
		}
	}
	if end == 0 || (*last != nil && **last >= end) {
		return false
	}
	*last = &end
	return true
}
