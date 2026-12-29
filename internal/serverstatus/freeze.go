package serverstatus

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Signs that an account on this machine froze while CPU and memory look fine: tasks stuck at a
// cgroup's memory limit raise the load average without using the CPU, one process holds a lot of
// memory, and Orca no longer answers (docs/architecture.md '서버 상태').

const (
	processLimitEnv = "DASHBOARD_STATUS_PROCESS_GB"
	orcaURLsEnv     = "DASHBOARD_STATUS_ORCA_URLS"

	// loadLimit is the 1 minute load average that is a problem once it was exceeded for loadHold.
	loadLimit = 32.0
	loadHold  = 10 * time.Minute
	gib       = 1 << 30
	// defaultProcessLimit is the resident memory above which one process is a problem.
	defaultProcessLimit = 8.0 * gib
	// orcaTimeout is how long an address may take to answer; orcaConfirm is how many readings in a
	// row without any answer are a problem, so that a restart stays quiet.
	orcaTimeout = 5 * time.Second
	orcaConfirm = 3
)

// bigProcess is a process above the memory limit.
type bigProcess struct {
	pid string
	Process
}

// freezeSigns is what Judge needs of one reading beside the figures the page shows.
type freezeSigns struct {
	loadHeld     time.Duration // how long the 1 minute load has been above loadLimit
	processLimit float64       // bytes
	processes    []bigProcess  // above processLimit, largest first
	orcaFails    int           // readings in a row, this one included, in which no Orca address answered
}

// readFreezeSigns fills st.signs. An unreadable load neither ends nor starts a stretch above the limit.
func (s *Server) readFreezeSigns(ctx context.Context, st *Status, now time.Time) {
	if st.CPU.Load != nil {
		if st.CPU.Load[0] <= loadLimit {
			s.loadSince = time.Time{}
		} else if s.loadSince.IsZero() {
			s.loadSince = now
		}
	}
	if !s.loadSince.IsZero() {
		st.signs.loadHeld = now.Sub(s.loadSince)
	}

	st.signs.processLimit = s.processLimit
	var err error
	if st.signs.processes, err = s.processesOver(s.processLimit); err != nil {
		log.Printf("server status processes: %v", err)
		st.Unavailable = append(st.Unavailable, "processes")
	}

	if len(s.orcaURLs) > 0 {
		if s.orcaAnswers(ctx) {
			s.orcaFails = 0
		} else {
			s.orcaFails++
		}
		st.signs.orcaFails = s.orcaFails
	}
}

// processesOver lists the processes with more than limit bytes of resident memory, largest first.
func (s *Server) processesOver(limit float64) ([]bigProcess, error) {
	var over []bigProcess
	err := s.eachProcess(func(pid string, status map[string]string) {
		if memory := residentBytes(status); float64(memory) > limit {
			over = append(over, bigProcess{pid, Process{User: s.src.lookupUID(realUID(status)), Command: status["Name"], Memory: memory}})
		}
	})
	slices.SortStableFunc(over, func(a, b bigProcess) int { return cmp.Compare(b.Memory, a.Memory) })
	return over, err
}

// orcaAnswers reports whether any Orca address answers HTTP, whatever the status code. An open
// connection is not enough: the kernel accepts it for a process that is frozen.
func (s *Server) orcaAnswers(ctx context.Context) bool {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	answers := make(chan bool, len(s.orcaURLs))
	for _, address := range s.orcaURLs {
		go func() {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
			if err != nil {
				answers <- false
				return
			}
			resp, err := s.orcaClient.Do(req)
			if err == nil {
				resp.Body.Close()
			}
			answers <- err == nil
		}()
	}
	for range s.orcaURLs {
		if <-answers {
			return true
		}
	}
	return false
}

// newOrcaClient asks the addresses themselves: no proxy, no redirects, a new connection each time.
func newOrcaClient() *http.Client {
	return &http.Client{
		Timeout:       orcaTimeout,
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// parseOrcaURLs reads the comma separated addresses of DASHBOARD_STATUS_ORCA_URLS; none turns the check off.
func parseOrcaURLs(raw string) []string {
	var urls []string
	for i, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		u, err := url.Parse(entry)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			log.Printf("%s entry %d ignored: want http://host:port", orcaURLsEnv, i+1)
			continue
		}
		urls = append(urls, entry)
	}
	return urls
}

// loadProcessLimit reads DASHBOARD_STATUS_PROCESS_GB (GB of 1024³ bytes) as bytes.
func loadProcessLimit() float64 {
	raw := strings.TrimSpace(os.Getenv(processLimitEnv))
	if raw == "" {
		return defaultProcessLimit
	}
	gb, err := strconv.ParseFloat(raw, 64)
	if err != nil || !(gb > 0 && gb <= 1<<20) {
		log.Printf("%s ignored: want a number of GB above 0", processLimitEnv)
		return defaultProcessLimit
	}
	return gb * gib
}

// freezeReasons are the problems among the signs; each has an alert of its own (alerts.go).
func freezeReasons(st *Status) []Reason {
	reasons := []Reason{}
	add := func(metric, name string, value, limit *float64) {
		reasons = append(reasons, Reason{Level: LevelProblem, Metric: metric, Name: name, Value: value, Limit: limit})
	}
	if load := st.CPU.Load; load != nil && st.signs.loadHeld >= loadHold {
		value, limit := load[0], loadLimit
		add("load", "", &value, &limit)
	}
	if st.signs.orcaFails >= orcaConfirm {
		add("orca", "", nil, nil)
	}
	for _, p := range st.signs.processes {
		value, limit := float64(p.Memory), st.signs.processLimit
		add("process", fmt.Sprintf("%s (PID %s, %s)", p.Command, p.pid, p.User), &value, &limit)
	}
	return reasons
}
