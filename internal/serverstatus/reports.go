package serverstatus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os/user"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Another account's user units and rootless Podman containers are out of the dashboard's reach:
// that account's user manager and Podman answer only to it. Its status reporter
// (deploy/status-report/report.py, a user service of that account) answers instead: it listens on
// the abstract unix socket "@dashboard-status/<account>", answers only the reader accounts it was
// installed for, and writes one JSON report per connection, read fresh from its own
// `systemctl --user show` and `podman ps --all`. Abstract sockets need no shared directory or
// root; both ends check the other's uid with SO_PEERCRED, so another local account can neither
// read the report nor pass off its own.

const (
	reportSocketPrefix = "@dashboard-status/"
	reportTimeout      = 5 * time.Second
	maxReportBytes     = 1 << 20
	// reportVersion is the report format report.py writes.
	reportVersion = 1
)

// Reporter is one account whose watched services come from its status reporter. Answered is false
// when it did not answer this reading (not running, wrong uid, malformed report): its services are
// then unknown and Judge counts a problem.
type Reporter struct {
	Account  string `json:"account"`
	Answered bool   `json:"answered"`
}

// report is what report.py writes. Units holds `systemctl --user show` properties (Id, LoadState,
// ActiveState, SubState, StateChangeTimestamp, Triggers) of the account's loaded units; Units or
// Containers is null when that command failed there.
type report struct {
	Version    int                 `json:"version"`
	Units      []map[string]string `json:"units"`
	Containers []reportContainer   `json:"containers"`
}

// reportContainer is one container of `podman ps --all`: name, state (running, exited…), health
// from its health check ("" without one) and the last start and exit (Unix ms, 0 when never).
type reportContainer struct {
	Name      string `json:"name"`
	State     string `json:"state"`
	Health    string `json:"health"`
	StartedAt int64  `json:"startedAt"`
	ExitedAt  int64  `json:"exitedAt"`
}

func parseReport(data []byte) (*report, error) {
	var rep report
	if err := json.Unmarshal(data, &rep); err != nil {
		return nil, fmt.Errorf("malformed report: %w", err)
	}
	if rep.Version != reportVersion {
		return nil, fmt.Errorf("report version %d, want %d", rep.Version, reportVersion)
	}
	return &rep, nil
}

// readReport fills the readings at indexes, the watched services of account, from its report and
// says whether the reporter answered. Without an answer they are unknown; a section the reporter
// could not read leaves its services unknown too.
func (s *Server) readReport(ctx context.Context, account string, indexes []int, readings []unitReading) (bool, error) {
	data, err := s.src.report(ctx, account)
	var rep *report
	if err == nil {
		rep, err = parseReport(data)
	}
	if err != nil {
		for _, i := range indexes {
			readings[i].state = stateUnknown
		}
		return false, err
	}
	units := make(map[string]map[string]string, len(rep.Units))
	for _, b := range rep.Units {
		units[b["Id"]] = b
	}
	containers := make(map[string]reportContainer, len(rep.Containers))
	for _, c := range rep.Containers {
		containers[c.Name] = c
	}
	var errs []error
	for _, i := range indexes {
		r := &readings[i]
		switch {
		case r.spec.kind == reportUnit && rep.Units == nil, r.spec.kind == containerUnit && rep.Containers == nil:
			r.state = stateUnknown
			errs = append(errs, fmt.Errorf("%s not read there", r.spec.key))
		case r.spec.kind == reportUnit:
			id := withUnitSuffix(r.spec.target)
			b, ok := units[id]
			if !ok {
				// Only loaded units are reported: one that is missing does not exist or is not running.
				b = map[string]string{"Id": id, "LoadState": "not-found"}
			}
			if timer := applyShow(r, b); timer != "" {
				r.lastRunFailed = units[timer]["ActiveState"] == "failed"
			}
		default:
			c, ok := containers[r.spec.target]
			applyContainer(r, c, ok)
		}
	}
	return true, errors.Join(errs...)
}

// applyContainer sets r from a container: up while running and not unhealthy, since its last
// start or exit.
func applyContainer(r *unitReading, c reportContainer, found bool) {
	if !found {
		r.state = "not-found"
		return
	}
	r.state = c.State
	if c.Health != "" {
		r.state += " (" + c.Health + ")"
	}
	r.up = c.State == "running" && c.Health != "unhealthy"
	if c.State == "running" {
		r.since = max(c.StartedAt, 0)
	} else {
		r.since = max(c.ExitedAt, 0)
	}
}

// unitSuffixes are the unit types; a user unit named without one is a service, as for systemctl.
var unitSuffixes = []string{".service", ".socket", ".timer", ".path", ".target", ".mount", ".automount", ".swap", ".slice", ".scope", ".device"}

func withUnitSuffix(name string) string {
	for _, suffix := range unitSuffixes {
		if strings.HasSuffix(name, suffix) {
			return name
		}
	}
	return name + ".service"
}

// dialReport asks account's status reporter for its report.
func dialReport(ctx context.Context, account string) ([]byte, error) {
	u, err := user.Lookup(account)
	if err != nil {
		return nil, err
	}
	uid, err := strconv.ParseUint(u.Uid, 10, 32)
	if err != nil {
		return nil, fmt.Errorf("uid %q: %w", u.Uid, err)
	}
	return readSocket(ctx, reportSocketPrefix+account, uint32(uid))
}

// readSocket reads everything the unix socket at address sends, if the process listening there
// runs as uid.
func readSocket(ctx context.Context, address string, uid uint32) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, reportTimeout)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", address)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	raw, err := conn.(*net.UnixConn).SyscallConn()
	if err != nil {
		return nil, err
	}
	var cred *syscall.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return nil, err
	}
	if credErr != nil {
		return nil, credErr
	}
	if cred.Uid != uid {
		return nil, fmt.Errorf("%s is held by uid %d, not %d", address, cred.Uid, uid)
	}
	data, err := io.ReadAll(io.LimitReader(conn, maxReportBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxReportBytes {
		return nil, fmt.Errorf("report over %d bytes", maxReportBytes)
	}
	if len(data) == 0 {
		return nil, errors.New("closed without a report: the reporter does not list this account as a reader")
	}
	return data, nil
}
