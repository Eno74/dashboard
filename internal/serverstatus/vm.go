package serverstatus

import (
	"context"
	"net/http"
	"time"

	"dashboard/internal/shared"
)

// The contest VM (docs/architecture.md '서버 상태'): not read here but carried by the contest
// harness export every 5 minutes (internal/hackathons), which main.go hands in through WatchVM.
// It has a verdict of its own and does not change ser8's, its alerts or /status.

const (
	// vmStaleAfter is how old the latest reading may be while the VM counts as online (three
	// pulls); past it the VM is a warning, past vmLostAfter a problem.
	vmStaleAfter = 15 * time.Minute
	vmLostAfter  = time.Hour
	// vmContainer is the harness container the export reports.
	vmContainer = "contest-harness"
)

// VM is GET /api/server-status/vm. Enabled is false when the harness pull is off; the rest is then
// empty. Online: the latest reading is at most vmStaleAfter old. Error is the latest pull's failure
// code. The figures are the latest reading's, null when the VM could not read them.
type VM struct {
	Enabled     bool         `json:"enabled"`
	Level       Level        `json:"level"`
	Reasons     []Reason     `json:"reasons"`
	Online      bool         `json:"online"`
	ReceivedAt  *int64       `json:"receivedAt"`
	AttemptedAt *int64       `json:"attemptedAt"`
	Error       *string      `json:"error"`
	Uptime      *float64     `json:"uptimeSeconds"`
	CPU         *VMCPU       `json:"cpu"`
	Memory      *Memory      `json:"memory"`
	Disk        *Disk        `json:"disk"`
	Container   *VMContainer `json:"container"`
}

// VMCPU: Percent is the use between the last two readings (about 5 minutes), null without two.
type VMCPU struct {
	Cores   int        `json:"cores"`
	Percent *float64   `json:"percent"`
	Load    [3]float64 `json:"load"`
}

// VMContainer is the harness container: State as the services table writes it ("running
// (healthy)", "exited", "not-found"), StartedAt its last start.
type VMContainer struct {
	Name      string `json:"name"`
	State     string `json:"state"`
	Up        bool   `json:"up"`
	StartedAt *int64 `json:"startedAt"`
}

// WatchVM gives the status routes the contest VM's reading. Call it before serving.
func (s *Server) WatchVM(read func(context.Context) (shared.VMReading, error)) {
	s.vm = read
}

func (s *Server) getVM(w http.ResponseWriter, r *http.Request) {
	var reading shared.VMReading
	if s.vm != nil {
		var err error
		if reading, err = s.vm(r.Context()); err != nil {
			shared.InternalError(w, "read contest vm", err)
			return
		}
	}
	shared.WriteJSON(w, http.StatusOK, judgeVM(reading, s.limits, s.now()))
}

// judgeVM turns a reading into the page's view and its verdict: no reading for vmStaleAfter is a
// warning and for vmLostAfter (or never) a problem, the container down a problem and unreadable a
// warning, and CPU, memory and the root disk are held to ser8's thresholds.
func judgeVM(r shared.VMReading, t Thresholds, now time.Time) VM {
	v := VM{Enabled: r.Enabled, Level: LevelOK, Reasons: []Reason{}}
	if !r.Enabled {
		return v
	}
	v.ReceivedAt, v.AttemptedAt, v.Error = r.ReceivedAt, r.AttemptedAt, r.Error
	if r.ReceivedAt == nil {
		v.Reasons = append(v.Reasons, Reason{Level: LevelProblem, Metric: "stale"})
	} else {
		age := now.Sub(time.UnixMilli(*r.ReceivedAt))
		minutes := float64(int(age.Minutes()))
		switch {
		case age > vmLostAfter:
			limit := vmLostAfter.Minutes()
			v.Reasons = append(v.Reasons, Reason{Level: LevelProblem, Metric: "stale", Value: &minutes, Limit: &limit})
		case age > vmStaleAfter:
			limit := vmStaleAfter.Minutes()
			v.Reasons = append(v.Reasons, Reason{Level: LevelWarn, Metric: "stale", Value: &minutes, Limit: &limit})
		default:
			v.Online = true
		}
	}
	if h := r.Host; h != nil {
		v.Uptime = h.UptimeSeconds
		if c := h.CPU; c != nil {
			v.CPU = &VMCPU{Cores: c.Cores, Load: c.Load}
			if c.Percent != nil {
				percent := round1(*c.Percent)
				v.CPU.Percent = &percent
				v.Reasons = appendOver(v.Reasons, "cpu", "", percent, t.CPU)
			}
		}
		if m := h.Memory; m != nil {
			used := m.Total - m.Available
			v.Memory = &Memory{Total: m.Total, Used: used, Percent: percentOf(used, m.Total),
				SwapTotal: m.SwapTotal, SwapUsed: m.SwapTotal - m.SwapFree}
			v.Reasons = appendOver(v.Reasons, "memory", "", v.Memory.Percent, t.Memory)
		}
		if d := h.Disk; d != nil {
			used := d.Total - d.Free
			v.Disk = &Disk{Mount: "/", Total: d.Total, Used: used, Percent: percentOf(used, used+d.Available)}
			v.Reasons = appendOver(v.Reasons, "disk", "/", v.Disk.Percent, t.Disk)
		}
		if c := h.Container; c == nil {
			v.Reasons = append(v.Reasons, Reason{Level: LevelWarn, Metric: "unit-unknown", Name: vmContainer})
		} else {
			state := c.State
			if c.Health != "" {
				state += " (" + c.Health + ")"
			}
			v.Container = &VMContainer{Name: vmContainer, State: state, Up: c.State == "running" && c.Health != "unhealthy",
				StartedAt: c.StartedAt}
			if !v.Container.Up {
				v.Reasons = append(v.Reasons, Reason{Level: LevelProblem, Metric: "unit", Name: vmContainer})
			}
		}
	}
	v.Level = worst(v.Reasons)
	return v
}
