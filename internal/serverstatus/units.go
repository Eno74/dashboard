package serverstatus

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Unit is one watched service in GET /api/server-status. Up is null when it could not be read
// (systemctl failed, or the account's status reporter did not answer). State is systemd's
// "active (running)", Podman's "running (healthy)" / "exited", "not-found", or "running" /
// "not running" for a process check. ChangedAt is when it last went up or down (Unix ms): systemd's time for the
// first sighting, then the reading that saw it change.
type Unit struct {
	Name          string `json:"name"`
	Up            *bool  `json:"up"`
	State         string `json:"state"`
	LastRunFailed bool   `json:"lastRunFailed"`
	ChangedAt     *int64 `json:"changedAt"`
}

// stateUnknown marks a service that could not be read this time.
const stateUnknown = "unknown"

type unitKind int

const (
	systemUnit    unitKind = iota // `systemctl show <unit>`
	userUnit                      // `systemctl --user show <unit>` of the account the dashboard runs as
	reportUnit                    // another account's user unit, from that account's status report
	containerUnit                 // another account's rootless Podman container, from its status report
	procUnit                      // a process with this name runs
)

// unitSpec is one entry of DASHBOARD_STATUS_UNITS, comma separated: "[label=]unit",
// "[label=]user:unit", "[label=]user:account/unit", "[label=]podman:account/container" or
// "[label=]proc:name".
type unitSpec struct {
	key     string // the entry without its label: the database key of its changes
	name    string // label, else the unit, container or process name
	kind    unitKind
	account string // the reporting account of a reportUnit or containerUnit
	target  string
}

// unitRecord is the last stored state of one watched service.
type unitRecord struct {
	up bool
	at int64
}

// unitReading is one service as read now; since is systemd's last state change (Unix ms), 0 when unknown.
type unitReading struct {
	spec          unitSpec
	up            bool
	state         string
	lastRunFailed bool
	since         int64
}

var (
	// systemd unit names: letters, digits and ":-_.\@"; never a leading '-' (an option to systemctl).
	unitNameRE = regexp.MustCompile(`^[A-Za-z0-9_.:@\\][A-Za-z0-9_.:@\\-]{0,254}$`)
	// the kernel's process name (comm) is at most 15 bytes.
	procNameRE = regexp.MustCompile(`^[^\s,=/]{1,15}$`)
	// login names as useradd accepts them by default.
	accountRE = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	// Podman container names.
	containerNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
)

func parseUnits(raw string) []unitSpec {
	var specs []unitSpec
	seen := map[string]bool{}
	for i, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		label, spec, hasLabel := strings.Cut(entry, "=")
		if !hasLabel {
			spec, label = label, ""
		}
		label, spec = strings.TrimSpace(label), strings.TrimSpace(spec)
		u := unitSpec{key: spec, kind: systemUnit, target: spec}
		valid := false
		if rest, ok := strings.CutPrefix(spec, "user:"); ok {
			u.kind, u.target = userUnit, rest
			if account, unit, other := strings.Cut(rest, "/"); other {
				u.kind, u.account, u.target = reportUnit, account, unit
			}
			valid = unitNameRE.MatchString(u.target) && (u.kind == userUnit || accountRE.MatchString(u.account))
		} else if rest, ok := strings.CutPrefix(spec, "podman:"); ok {
			account, name, _ := strings.Cut(rest, "/")
			u.kind, u.account, u.target = containerUnit, account, name
			valid = accountRE.MatchString(account) && containerNameRE.MatchString(name)
		} else if rest, ok := strings.CutPrefix(spec, "proc:"); ok {
			u.kind, u.target = procUnit, rest
			valid = procNameRE.MatchString(rest)
		} else {
			valid = unitNameRE.MatchString(spec)
		}
		if !valid || (hasLabel && label == "") || seen[u.key] {
			log.Printf("%s entry %d ignored: want [label=]unit, user:unit, user:account/unit, podman:account/container or proc:name, each once", unitsEnv, i+1)
			continue
		}
		seen[u.key] = true
		u.name = label
		if u.name == "" {
			u.name = u.target
		}
		specs = append(specs, u)
	}
	return specs
}

// readUnits reads every watched service: one `systemctl show` for the system units, one for the
// user units, one more for the services the watched timers start, one status report per other
// account (reports.go) and one /proc scan for processes.
func (s *Server) readUnits(ctx context.Context) ([]unitReading, []Reporter, error) {
	readings := make([]unitReading, len(s.units))
	var system, user []int
	var procs []int
	var accounts []string
	reported := map[string][]int{}
	for i, u := range s.units {
		readings[i].spec = u
		switch u.kind {
		case systemUnit:
			system = append(system, i)
		case userUnit:
			user = append(user, i)
		case reportUnit, containerUnit:
			if reported[u.account] == nil {
				accounts = append(accounts, u.account)
			}
			reported[u.account] = append(reported[u.account], i)
		case procUnit:
			procs = append(procs, i)
		}
	}
	var errs []error
	for _, group := range []struct {
		user    bool
		indexes []int
	}{{false, system}, {true, user}} {
		if len(group.indexes) == 0 {
			continue
		}
		if err := s.readSystemd(ctx, group.user, group.indexes, readings); err != nil {
			errs = append(errs, err)
			for _, i := range group.indexes {
				readings[i].state = stateUnknown
			}
		}
	}
	reporters := make([]Reporter, 0, len(accounts))
	for _, account := range accounts {
		answered, err := s.readReport(ctx, account, reported[account], readings)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s status report: %w", account, err))
		}
		reporters = append(reporters, Reporter{Account: account, Answered: answered})
	}
	if len(procs) > 0 {
		running, err := s.runningNames()
		if err != nil {
			errs = append(errs, err)
		}
		for _, i := range procs {
			switch {
			case err != nil:
				readings[i].state = stateUnknown
			case running[readings[i].spec.target]:
				readings[i].up, readings[i].state = true, "running"
			default:
				readings[i].state = "not running"
			}
		}
	}
	return readings, reporters, errors.Join(errs...)
}

func (s *Server) readSystemd(ctx context.Context, user bool, indexes []int, readings []unitReading) error {
	names := make([]string, len(indexes))
	for j, i := range indexes {
		names[j] = readings[i].spec.target
	}
	blocks, err := s.show(ctx, user, []string{"Id", "LoadState", "ActiveState", "SubState", "StateChangeTimestamp", "Triggers"}, names)
	if err != nil {
		return err
	}
	// The services the watched timers start: a failed last run is a warning.
	var triggered []string
	timerOf := map[int]int{} // index into triggered → index into readings
	for j, i := range indexes {
		if first := applyShow(&readings[i], blocks[j]); first != "" {
			timerOf[len(triggered)] = i
			triggered = append(triggered, first)
		}
	}
	if len(triggered) == 0 {
		return nil
	}
	runs, err := s.show(ctx, user, []string{"ActiveState"}, triggered)
	if err != nil {
		return err
	}
	for j, b := range runs {
		readings[timerOf[j]].lastRunFailed = b["ActiveState"] == "failed"
	}
	return nil
}

// applyShow sets r from one unit's `systemctl show` properties and returns the service the unit
// starts when it is a timer, else "".
func applyShow(r *unitReading, b map[string]string) string {
	r.up = b["LoadState"] == "loaded" && (b["ActiveState"] == "active" || b["ActiveState"] == "reloading")
	r.state = b["ActiveState"] + " (" + b["SubState"] + ")"
	if b["LoadState"] != "loaded" {
		r.state = b["LoadState"]
	}
	r.since = unixMillis(b["StateChangeTimestamp"])
	if strings.HasSuffix(b["Id"], ".timer") {
		if first, _, _ := strings.Cut(b["Triggers"], " "); unitNameRE.MatchString(first) {
			return first
		}
	}
	return ""
}

// show runs `systemctl show` for units and returns one property map per unit, in their order.
func (s *Server) show(ctx context.Context, user bool, props, units []string) ([]map[string]string, error) {
	args := []string{"show", "--timestamp=unix", "--no-pager", "-p", strings.Join(props, ","), "--"}
	out, err := s.src.systemctl(ctx, user, append(args, units...))
	if err != nil {
		return nil, err
	}
	blocks := parseShow(out)
	if len(blocks) != len(units) {
		return nil, fmt.Errorf("systemctl show: %d blocks for %d units", len(blocks), len(units))
	}
	return blocks, nil
}

// parseShow splits `systemctl show` output into its blank-line separated KEY=value blocks.
func parseShow(out []byte) []map[string]string {
	var blocks []map[string]string
	var cur map[string]string
	for line := range strings.Lines(string(out)) {
		line = strings.TrimRight(line, "\n")
		if line == "" {
			cur = nil
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if cur == nil {
			cur = map[string]string{}
			blocks = append(blocks, cur)
		}
		cur[key] = value
	}
	return blocks
}

// unixMillis reads a --timestamp=unix value ("@1764512345"); 0 when empty or malformed.
func unixMillis(v string) int64 {
	sec, err := strconv.ParseInt(strings.TrimPrefix(v, "@"), 10, 64)
	if err != nil || !strings.HasPrefix(v, "@") || sec <= 0 {
		return 0
	}
	return sec * 1000
}

// runningNames is the set of process names (comm) running now.
func (s *Server) runningNames() (map[string]bool, error) {
	names := map[string]bool{}
	err := s.eachProcess(func(_ string, status map[string]string) {
		names[status["Name"]] = true
	})
	return names, err
}

// runSystemctl runs systemctl with a minimal environment: the server's secrets stay in its own
// environment. User units need the runtime directory of the account's user manager (linger).
func runSystemctl(ctx context.Context, user bool, args []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	env := []string{"LC_ALL=C", "SYSTEMD_COLORS=0", "TZ=UTC"}
	if user {
		args = append([]string{"--user"}, args...)
		env = append(env, "XDG_RUNTIME_DIR="+filepath.Join("/run/user", strconv.Itoa(os.Getuid())))
	}
	cmd := exec.CommandContext(ctx, "systemctl", args...)
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		// systemctl's message names the unit or the bus, nothing secret.
		return nil, fmt.Errorf("systemctl: %v: %s", err, strings.TrimSpace(firstLine(stderr.String())))
	}
	return out, nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// trackUnits stores each service's first sighting and every change between up and down, and
// returns the services with the time of their last change.
func (s *Server) trackUnits(ctx context.Context, readings []unitReading, now time.Time) []Unit {
	if s.unitLast == nil {
		last, err := s.loadUnitRecords(ctx)
		if err != nil {
			log.Printf("server status unit changes: %v", err)
			last = map[string]unitRecord{}
		}
		s.unitLast = last
	}
	units := make([]Unit, 0, len(readings))
	for _, r := range readings {
		u := Unit{Name: r.spec.name, State: r.state, LastRunFailed: r.lastRunFailed}
		// An unreadable service keeps its stored state: a failed systemctl call is not a change.
		if r.state != stateUnknown {
			up := r.up
			u.Up = &up
			prev, known := s.unitLast[r.spec.key]
			if !known || prev.up != r.up {
				at := now.UnixMilli()
				// systemd knows when the state really changed, if that was after the last record.
				if r.since > prev.at && r.since <= at {
					at = r.since
				}
				if err := s.storeUnitChange(ctx, r.spec.key, at, r.up, r.state); err != nil {
					log.Printf("server status unit changes: %v", err)
				}
				s.unitLast[r.spec.key] = unitRecord{up: r.up, at: at}
			}
		}
		if rec, ok := s.unitLast[r.spec.key]; ok {
			at := rec.at
			u.ChangedAt = &at
		}
		units = append(units, u)
	}
	return units
}
