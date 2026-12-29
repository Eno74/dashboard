// Package serverstatus watches the machine the dashboard runs on (ser8): CPU, memory, disks,
// the graphics card, network, temperatures and the services listed in DASHBOARD_STATUS_UNITS. A collector reads
// /proc, /sys, statfs, `systemctl show` and the status reports of other accounts (reports.go)
// once a minute (no sudo, no ssh), keeps the latest reading in memory, stores a sample a minute
// for the 24-hour charts (pruned after 7 days) and records every service going up or down. Judge
// (judge.go) is the one place that decides ok, warn or problem. Only the status owner
// (DASHBOARD_STATUS_EMAIL) may read any of it: process owners and service names describe the server.
package serverstatus

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"dashboard/internal/shared"
)

const (
	ownerEnv = "DASHBOARD_STATUS_EMAIL"
	unitsEnv = "DASHBOARD_STATUS_UNITS"

	// interval is the collection period; each CPU, network and graphics card use figure is the average over it.
	interval = time.Minute
	// firstDelay is the gap between the start-up baseline and the first reading with CPU use.
	firstDelay = 10 * time.Second
	// keepSamples is how long the chart samples stay in the database.
	keepSamples = 7 * 24 * time.Hour
	// historyWindow is how far back GET /api/server-status/history goes.
	historyWindow = 24 * time.Hour
	// keepChanges is how long service state changes stay; each service's latest change is kept anyway.
	keepChanges = 90 * 24 * time.Hour
	// topProcesses is how many processes GET /api/server-status/processes lists.
	topProcesses = 10
)

// Server collects the readings and answers the status routes.
type Server struct {
	db     *sql.DB
	owner  string // lowercase DASHBOARD_STATUS_EMAIL; "": nobody sees the status
	units  []unitSpec
	limits Thresholds
	// processLimit is the resident memory in bytes above which one process is a problem.
	processLimit float64
	orcaURLs     []string // any of them answering means Orca runs; none: not checked
	orcaClient   *http.Client
	src          source
	now          func() time.Time
	page         string   // the dashboard's #/server address for alert and /status links; set by SendAlerts
	alerts       *alerter // nil: no alerts
	// vm and vmHistory read the contest VM (vm.go); nil: no VM. Set by WatchVM.
	vm        func(context.Context) (shared.VMReading, error)
	vmHistory func(context.Context, time.Time) ([]shared.VMSample, error)

	mu     sync.Mutex
	latest *Status

	// Collector state, touched only by collect (one goroutine).
	prevCPU  []cpuTimes
	prevNet  map[string]netCounters
	prevAt   time.Time
	gpuDir   string // the graphics card's device directory, "" without one; found again at each reading
	gpuBusy  busySamples
	unitLast map[string]unitRecord // by unitSpec.key; nil until loaded from the database

	loadSince time.Time // first reading of the current stretch above loadLimit; zero below it
	orcaFails int       // readings in a row without an answer from Orca
}

// source is where the readings come from; tests point it at fixture files and fake commands.
type source struct {
	proc      string // normally /proc
	sys       string // normally /sys
	gpuIDs    string // libdrm's names of AMD graphics cards
	statfs    func(path string, st *syscall.Statfs_t) error
	systemctl func(ctx context.Context, user bool, args []string) ([]byte, error)
	lookupUID func(uid string) string
	report    func(ctx context.Context, account string) ([]byte, error) // an account's status report
}

// Load reads the settings once. Malformed entries are skipped with a log line naming the
// variable, so a typo leaves the dashboard running without that check.
func Load(db *sql.DB) *Server {
	s := &Server{
		db:     db,
		owner:  strings.ToLower(strings.TrimSpace(os.Getenv(ownerEnv))),
		units:  parseUnits(os.Getenv(unitsEnv)),
		limits: loadThresholds(),

		processLimit: loadProcessLimit(),
		orcaURLs:     parseOrcaURLs(os.Getenv(orcaURLsEnv)),
		orcaClient:   newOrcaClient(),
		src: source{
			proc:      "/proc",
			sys:       "/sys",
			gpuIDs:    "/usr/share/libdrm/amdgpu.ids",
			statfs:    syscall.Statfs,
			systemctl: runSystemctl,
			lookupUID: lookupUser,
			report:    dialReport,
		},
		now: time.Now,
	}
	if s.owner == "" {
		log.Printf("%s is unset; nobody sees the server status", ownerEnv)
	}
	return s
}

// Register adds the status routes to mux behind authed, the caller's session check.
func (s *Server) Register(mux *http.ServeMux, authed func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	mux.HandleFunc("GET /api/server-status", authed(s.ownerOnly(s.getStatus)))
	mux.HandleFunc("GET /api/server-status/history", authed(s.ownerOnly(s.getHistory)))
	mux.HandleFunc("GET /api/server-status/processes", authed(s.ownerOnly(s.getProcesses)))
	mux.HandleFunc("GET /api/server-status/vm", authed(s.ownerOnly(s.getVM)))
	mux.HandleFunc("GET /api/server-status/vm/history", authed(s.ownerOnly(s.getVMHistory)))
}

// Run collects a baseline at once, the first full reading firstDelay later, then one every
// interval, sampling the graphics card in between. It never returns.
func (s *Server) Run() {
	ctx := context.Background()
	s.collect(ctx)
	s.sampleFor(firstDelay)
	for {
		s.collect(ctx)
		s.sampleFor(interval)
	}
}

// ownerOnly answers 403 to every account but the status owner.
func (s *Server) ownerOnly(h func(http.ResponseWriter, *http.Request)) func(http.ResponseWriter, *http.Request, int64) {
	return func(w http.ResponseWriter, r *http.Request, uid int64) {
		var email string
		if err := s.db.QueryRowContext(r.Context(), `SELECT email FROM users WHERE id = ?`, uid).Scan(&email); err != nil {
			shared.InternalError(w, "read server status user", err)
			return
		}
		if s.owner == "" || strings.ToLower(email) != s.owner {
			http.Error(w, "server status is for the status owner", http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

func (s *Server) getStatus(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	latest := s.latest
	s.mu.Unlock()
	if latest == nil {
		http.Error(w, "server status not collected yet", http.StatusServiceUnavailable)
		return
	}
	shared.WriteJSON(w, http.StatusOK, latest)
}

func (s *Server) getHistory(w http.ResponseWriter, r *http.Request) {
	samples, err := s.history(r.Context(), s.now().Add(-historyWindow))
	if err != nil {
		shared.InternalError(w, "read server samples", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, samples)
}

func (s *Server) getProcesses(w http.ResponseWriter, _ *http.Request) {
	list, err := s.topProcesses(topProcesses)
	if err != nil {
		log.Printf("server status processes: %v", err)
		http.Error(w, "processes unavailable", http.StatusInternalServerError)
		return
	}
	shared.WriteJSON(w, http.StatusOK, list)
}

// collect takes one reading: the figures, the services and the verdict. The reading replaces
// the latest one; one with a CPU figure (all but the start-up baseline) is also stored as a sample.
func (s *Server) collect(ctx context.Context) *Status {
	now := s.now()
	st := s.readMachine(now)
	units, reporters, err := s.readUnits(ctx)
	if err != nil {
		log.Printf("server status units: %v", err)
		st.Unavailable = append(st.Unavailable, "units")
	}
	st.Units = s.trackUnits(ctx, units, now)
	st.Reporters = reporters
	if st.Backup, err = s.readBackup(ctx, now); err != nil {
		log.Printf("server status backup: %v", err)
		st.Unavailable = append(st.Unavailable, "backup")
	}
	s.readFreezeSigns(ctx, st, now)
	st.Thresholds = s.limits
	st.Level, st.Reasons = Judge(st, s.limits)

	s.mu.Lock()
	s.latest = st
	s.mu.Unlock()

	if st.CPU.Percent != nil {
		if err := s.storeSample(ctx, st); err != nil {
			log.Printf("server status sample: %v", err)
		}
	}
	if s.alerts != nil {
		s.alerts.observe(ctx, st, now)
	}
	return st
}
