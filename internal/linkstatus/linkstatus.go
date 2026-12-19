// Package linkstatus checks whether the saved links answer, for the status dots of the dashboard
// links widget. One monitor serves every account: it reads the distinct URLs of the links with
// monitor = 1, asks each at most once per interval (HEAD, then GET when HEAD is refused), a few
// at a time and one at a time per host, and keeps the latest result per URL in memory only.
// The server makes the requests, so tailnet and internal hosts are reachable too. Nothing of the
// answer is kept but its status code and how long the headers took; nothing is logged.
package linkstatus

import (
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"sort"
	"sync"
	"syscall"
	"time"

	"dashboard/internal/shared"
)

const (
	// interval is how often one URL is asked; a URL shared by several links or accounts is asked once.
	interval = 5 * time.Minute
	// tick is how often the monitor looks for due URLs (new links, finished intervals).
	tick = 30 * time.Second
	// timeout bounds one request from dialing to the response headers.
	timeout = 10 * time.Second
	// parallel is how many hosts are asked at the same time.
	parallel = 4
	// userAgent names the monitor to the sites it asks.
	userAgent = "dashboard-link-monitor/1 (+status dot of a personal dashboard)"
)

// Result is the latest check of one URL.
type Result struct {
	URL string `json:"url"`
	// Up: the site answered with a status below 400, or 401, 403 or 429 (alive behind a login or a rate limit).
	Up bool `json:"up"`
	// Code is the HTTP status, 0 when there was no answer.
	Code int `json:"code"`
	// Error says why there was no answer: "timeout", "dns", "refused", "tls" or "network"; "" when Code is set.
	Error string `json:"error"`
	// Ms is the time to the response headers (or to the failure) in milliseconds.
	Ms int64 `json:"ms"`
	// CheckedAt is when the check finished, Unix milliseconds.
	CheckedAt int64 `json:"checkedAt"`
}

// Monitor runs the checks and answers GET /api/links/status.
type Monitor struct {
	db     *sql.DB
	client *http.Client
	now    func() time.Time
	wake   chan struct{}

	mu      sync.Mutex
	results map[string]Result
}

// New makes a monitor over the links table. It checks nothing until Run.
func New(db *sql.DB) *Monitor {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	// One request per URL every few minutes: an idle connection would only sit there.
	transport.DisableKeepAlives = true
	transport.ResponseHeaderTimeout = timeout
	return &Monitor{
		db: db,
		client: &http.Client{
			Transport: transport,
			Timeout:   timeout,
			// A redirect is an answer: the site is up, wherever it sends the browser.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		now:     time.Now,
		wake:    make(chan struct{}, 1),
		results: map[string]Result{},
	}
}

// Register adds GET /api/links/status.
func (m *Monitor) Register(mux *http.ServeMux, authed func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	mux.HandleFunc("GET /api/links/status", authed(m.list))
}

// CheckSoon asks the monitor to look for due URLs now, after a links list was saved, so a new
// link gets its dot without waiting for the next tick. URLs checked within the interval are not
// asked again.
func (m *Monitor) CheckSoon() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Run checks the due URLs on start, every tick and after CheckSoon, until ctx ends.
func (m *Monitor) Run(ctx context.Context) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		m.checkDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.wake:
		}
	}
}

// list answers the latest results for the account's monitored links, in no particular order.
// A URL not checked yet is missing; so are the URLs of other accounts.
func (m *Monitor) list(w http.ResponseWriter, r *http.Request, uid int64) {
	urls, err := m.monitored(r.Context(), `SELECT DISTINCT url FROM links WHERE user_id = ? AND monitor = 1`, uid)
	if err != nil {
		shared.InternalError(w, "link status", err)
		return
	}
	out := []Result{}
	m.mu.Lock()
	for _, u := range urls {
		if res, ok := m.results[u]; ok {
			out = append(out, res)
		}
	}
	m.mu.Unlock()
	shared.WriteJSON(w, http.StatusOK, out)
}

func (m *Monitor) monitored(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := m.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// checkDue drops the results of URLs no link monitors any more and checks every monitored URL
// never checked or last checked an interval ago. Hosts are asked in parallel up to parallel,
// the URLs of one host one after another. It returns when every check finished.
func (m *Monitor) checkDue(ctx context.Context) {
	urls, err := m.monitored(ctx, `SELECT DISTINCT url FROM links WHERE monitor = 1`)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("link status: %v", err)
		}
		return
	}
	now := m.now()
	keep := make(map[string]bool, len(urls))
	byHost := map[string][]string{}
	m.mu.Lock()
	for _, u := range urls {
		keep[u] = true
		if res, ok := m.results[u]; ok && now.Sub(time.UnixMilli(res.CheckedAt)) < interval {
			continue
		}
		parsed, err := url.Parse(u)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			continue
		}
		byHost[parsed.Host] = append(byHost[parsed.Host], u)
	}
	for u := range m.results {
		if !keep[u] {
			delete(m.results, u)
		}
	}
	m.mu.Unlock()

	hosts := make([]string, 0, len(byHost))
	for host := range byHost {
		hosts = append(hosts, host)
	}
	sort.Strings(hosts)
	slots := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for _, host := range hosts {
		wg.Add(1)
		slots <- struct{}{}
		go func(urls []string) {
			defer func() { <-slots; wg.Done() }()
			for _, u := range urls {
				if ctx.Err() != nil {
					return
				}
				res := m.check(ctx, u)
				m.mu.Lock()
				m.results[u] = res
				m.mu.Unlock()
			}
		}(byHost[host])
	}
	wg.Wait()
}

// check asks one URL with HEAD and, when the answer is a refusal (400 or above), once more with
// GET: some servers do not implement HEAD. A GET's body is never read.
func (m *Monitor) check(ctx context.Context, u string) Result {
	res := m.ask(ctx, http.MethodHead, u)
	if res.Code >= 400 {
		res = m.ask(ctx, http.MethodGet, u)
	}
	return res
}

func (m *Monitor) ask(ctx context.Context, method, u string) Result {
	start := m.now()
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return Result{URL: u, Error: "network", CheckedAt: start.UnixMilli()}
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := m.client.Do(req)
	end := m.now()
	res := Result{URL: u, Ms: end.Sub(start).Milliseconds(), CheckedAt: end.UnixMilli()}
	if err != nil {
		res.Error = failure(err)
		return res
	}
	resp.Body.Close()
	res.Code = resp.StatusCode
	res.Up = up(resp.StatusCode)
	return res
}

func up(code int) bool {
	return code < 400 || code == http.StatusUnauthorized || code == http.StatusForbidden || code == http.StatusTooManyRequests
}

// failure names the kind of a failed request without its text, which carries addresses.
func failure(err error) string {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var netErr net.Error
	var record tls.RecordHeaderError
	switch {
	case errors.As(err, &dns):
		return "dns"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refused"
	case errors.As(err, &cert), errors.As(err, &record):
		return "tls"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "timeout"
	default:
		return "network"
	}
}
