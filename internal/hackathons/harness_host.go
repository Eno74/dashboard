package hackathons

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"regexp"
	"time"

	"dashboard/internal/shared"
)

// The export's "host" (docs/architecture.md '공모전 하네스'): the VM's uptime, CPU, memory, root disk
// and the harness container, read by the export program itself on every pull, in the document and
// in the error form alike, so the VM shows even when the harness does not answer. It is checked as
// strictly as the rest, but on its own: a broken host part is dropped and logged, and the
// snapshot still counts.

const (
	// harnessCPUGap is the longest gap between two readings whose CPU counters are compared.
	harnessCPUGap = 15 * time.Minute
	// keepHostSamples is how long each reading stays in harness_host_samples for the charts.
	keepHostSamples = 7 * 24 * time.Hour

	maxHostCores   = 4096
	maxHostUptime  = 1e10
	maxHostLoad    = 1e6
	maxHostStarted = 1e11 // Unix seconds
)

var (
	hostStateRe  = regexp.MustCompile(`^[a-z][a-z-]{0,31}$`)
	hostHealthRe = regexp.MustCompile(`^[a-z]{0,32}$`)
)

// parseHarnessHost validates the export's host value: nil for null, else every part null or whole.
// The failure names the part ("invalid:host.cpu").
func parseHarnessHost(raw json.RawMessage) (*shared.VMHost, *harnessFailure) {
	if raw == nil || string(raw) == "null" {
		return nil, nil
	}
	var in struct {
		Uptime *float64 `json:"uptime"`
		CPU    *struct {
			Cores int       `json:"cores"`
			Total uint64    `json:"total"`
			Idle  uint64    `json:"idle"`
			Load  []float64 `json:"load"`
		} `json:"cpu"`
		Memory *struct {
			Total     uint64 `json:"total"`
			Available uint64 `json:"available"`
			SwapTotal uint64 `json:"swap_total"`
			SwapFree  uint64 `json:"swap_free"`
		} `json:"memory"`
		Disk *struct {
			Total     uint64 `json:"total"`
			Free      uint64 `json:"free"`
			Available uint64 `json:"available"`
		} `json:"disk"`
		Container *struct {
			State     string `json:"state"`
			Health    string `json:"health"`
			StartedAt *int64 `json:"started_at"`
		} `json:"container"`
	}
	if strictJSON(raw, &in) != nil {
		return nil, failure("invalid:host")
	}
	host := &shared.VMHost{}
	if u := in.Uptime; u != nil {
		if *u < 0 || *u > maxHostUptime {
			return nil, failure("invalid:host.uptime")
		}
		host.UptimeSeconds = u
	}
	if c := in.CPU; c != nil {
		if c.Cores < 1 || c.Cores > maxHostCores || c.Idle > c.Total || len(c.Load) != 3 {
			return nil, failure("invalid:host.cpu")
		}
		cpu := &shared.VMCPU{Cores: c.Cores, Total: c.Total, Idle: c.Idle}
		for i, v := range c.Load {
			if v < 0 || v > maxHostLoad {
				return nil, failure("invalid:host.cpu")
			}
			cpu.Load[i] = v
		}
		host.CPU = cpu
	}
	if m := in.Memory; m != nil {
		if m.Total == 0 || m.Available > m.Total || m.SwapFree > m.SwapTotal {
			return nil, failure("invalid:host.memory")
		}
		host.Memory = &shared.VMMemory{Total: m.Total, Available: m.Available, SwapTotal: m.SwapTotal, SwapFree: m.SwapFree}
	}
	if d := in.Disk; d != nil {
		if d.Total == 0 || d.Free > d.Total || d.Available > d.Free {
			return nil, failure("invalid:host.disk")
		}
		host.Disk = &shared.VMDisk{Total: d.Total, Free: d.Free, Available: d.Available}
	}
	if c := in.Container; c != nil {
		if !hostStateRe.MatchString(c.State) || !hostHealthRe.MatchString(c.Health) ||
			(c.StartedAt != nil && (*c.StartedAt < 0 || *c.StartedAt > maxHostStarted)) {
			return nil, failure("invalid:host.container")
		}
		container := &shared.VMContainer{State: c.State, Health: c.Health}
		if c.StartedAt != nil && *c.StartedAt > 0 {
			ms := *c.StartedAt * 1000
			container.StartedAt = &ms
		}
		host.Container = container
	}
	return host, nil
}

// receiveHarnessHost stores the host part of one pull, if it has a valid one.
func (s *Server) receiveHarnessHost(ctx context.Context, raw json.RawMessage, now time.Time) {
	host, fail := parseHarnessHost(raw)
	if fail != nil {
		log.Printf("contest harness host: %s", fail.code)
		return
	}
	if host == nil {
		return
	}
	if err := s.storeHarnessHost(ctx, host, now); err != nil {
		log.Printf("contest harness host store: %v", err)
	}
}

// storeHarnessHost replaces the stored reading, with the CPU use since the reading before when
// that one is recent and its counters are not ahead (a reboot resets them).
func (s *Server) storeHarnessHost(ctx context.Context, host *shared.VMHost, now time.Time) error {
	if prev, at, err := s.readHarnessHost(ctx); err != nil {
		return err
	} else if prev != nil && prev.CPU != nil && host.CPU != nil && now.Sub(time.UnixMilli(at)) <= harnessCPUGap &&
		host.CPU.Total > prev.CPU.Total && host.CPU.Idle >= prev.CPU.Idle {
		total := host.CPU.Total - prev.CPU.Total
		idle := min(host.CPU.Idle-prev.CPU.Idle, total)
		percent := float64(total-idle) / float64(total) * 100
		host.CPU.Percent = &percent
	}
	body, err := json.Marshal(host)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := now.UnixMilli()
	if _, err = tx.ExecContext(ctx,
		`INSERT INTO harness_host (id, reading, received_at) VALUES (1, ?1, ?2)
		 ON CONFLICT (id) DO UPDATE SET reading = ?1, received_at = ?2`, string(body), at); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO harness_host_samples (at, reading) VALUES (?, ?)`, at, string(body)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM harness_host_samples WHERE at < ?`, now.Add(-keepHostSamples).UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

// VMHistory is every stored reading since from, oldest first, for the server status page's charts.
func (s *Server) VMHistory(ctx context.Context, from time.Time) ([]shared.VMSample, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT at, reading FROM harness_host_samples WHERE at >= ? ORDER BY at`, from.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	samples := []shared.VMSample{}
	for rows.Next() {
		var sample shared.VMSample
		var body string
		if err := rows.Scan(&sample.At, &body); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(body), &sample.Host); err != nil {
			return nil, err
		}
		samples = append(samples, sample)
	}
	return samples, rows.Err()
}

// readHarnessHost reads the stored reading and when it came; nil before the first.
func (s *Server) readHarnessHost(ctx context.Context) (*shared.VMHost, int64, error) {
	var body string
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT reading, received_at FROM harness_host WHERE id = 1`).Scan(&body, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	host := new(shared.VMHost)
	if err := json.Unmarshal([]byte(body), host); err != nil {
		return nil, 0, err
	}
	return host, at, nil
}

// VMReading is the VM as the latest pulls left it, for the server status page.
func (s *Server) VMReading(ctx context.Context) (shared.VMReading, error) {
	r := shared.VMReading{Enabled: s.harness != nil}
	host, at, err := s.readHarnessHost(ctx)
	if err != nil {
		return r, err
	}
	if host != nil {
		r.Host, r.ReceivedAt = host, &at
	}
	err = s.db.QueryRowContext(ctx, `SELECT attempted_at, error FROM harness_export WHERE id = 1`).Scan(&r.AttemptedAt, &r.Error)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return r, err
	}
	return r, nil
}
