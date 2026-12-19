package customapi

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"syscall"
	"time"

	"dashboard/internal/shared"
)

const (
	// fetchTimeout bounds one upstream request from dialing to the last byte of the answer.
	fetchTimeout = 10 * time.Second
	// maxAnswer is the largest answer (after decompression) the widget gets.
	maxAnswer = 1 << 20
	// failureTTL is how long a failed fetch is answered from the cache before trying again.
	failureTTL   = 30 * time.Second
	maxRedirects = 3
	userAgent    = "dashboard-custom-api/1 (+custom API widget of a personal dashboard)"
	// reasonHeader carries a fixed word for a 502: what went wrong upstream, never its text.
	reasonHeader = "X-Dashboard-Reason"
)

var errRedirect = errors.New("redirect to another host")

func newClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// Tailnet and internal hosts are allowed and reached directly.
	transport.Proxy = nil
	transport.ResponseHeaderTimeout = fetchTimeout
	return &http.Client{
		Transport: transport,
		Timeout:   fetchTimeout,
		// The headers may carry a key: follow redirects on the same origin only, so they never
		// reach a host the account did not name.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects || req.URL.Scheme != via[0].URL.Scheme || req.URL.Host != via[0].URL.Host {
				return errRedirect
			}
			return nil
		},
	}
}

// answer is the cached result of one fetch of a source.
type answer struct {
	updatedAt int64 // the source version it was fetched for
	fetchedAt time.Time
	body      json.RawMessage
	reason    string // set when the fetch failed
}

type answerCache struct {
	mu      sync.Mutex
	entries map[int64]*cacheEntry
}

// cacheEntry serializes the fetches of one source, so concurrent widgets wait for one request.
type cacheEntry struct {
	mu     sync.Mutex
	answer *answer
}

func newAnswerCache() *answerCache { return &answerCache{entries: map[int64]*cacheEntry{}} }

func (c *answerCache) entry(id int64) *cacheEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[id]
	if !ok {
		e = &cacheEntry{}
		c.entries[id] = e
	}
	return e
}

func (c *answerCache) drop(id int64) {
	c.mu.Lock()
	delete(c.entries, id)
	c.mu.Unlock()
}

// fresh reports whether a cached answer may be served for src at now.
func (a *answer) fresh(src *row, now time.Time) bool {
	if a == nil || a.updatedAt != src.UpdatedAt {
		return false
	}
	ttl := time.Duration(src.TTLSeconds) * time.Second
	if a.reason != "" {
		ttl = min(ttl, failureTTL)
	}
	return now.Sub(a.fetchedAt) < ttl
}

// data answers the source's JSON as {fetchedAt, data}, from the cache within its refresh
// interval. A failed fetch is 502 with a reason word in X-Dashboard-Reason.
func (s *Server) data(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	src, err := s.load(r.Context(), uid, id)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		shared.InternalError(w, "custom api data", err)
		return
	}
	e := s.cache.entry(id)
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.answer.fresh(&src, s.now()) {
		if !s.limiter.Accept(w, "user:"+strconv.FormatInt(uid, 10)) {
			return
		}
		e.answer = s.fetch(r.Context(), &src)
	}
	a := e.answer
	if a.reason != "" {
		w.Header().Set(reasonHeader, a.reason)
		http.Error(w, "custom api upstream failed", http.StatusBadGateway)
		return
	}
	shared.WriteJSON(w, http.StatusOK, struct {
		FetchedAt int64           `json:"fetchedAt"`
		Data      json.RawMessage `json:"data"`
	}{a.fetchedAt.UnixMilli(), a.body})
}

// fetch asks the source's URL once with its headers. Only a 2xx JSON answer up to maxAnswer is kept.
func (s *Server) fetch(ctx context.Context, src *row) *answer {
	// The request outlives a closed tab: its answer goes to the cache for the next one.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), fetchTimeout)
	defer cancel()
	out := &answer{updatedAt: src.UpdatedAt}
	defer func() { out.fetchedAt = s.now() }()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.URL, nil)
	if err != nil {
		out.reason = "network"
		return out
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	for _, h := range src.values {
		req.Header.Set(h.Name, h.Value)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		out.reason = failure(err)
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		out.reason = "status-" + strconv.Itoa(resp.StatusCode)
		return out
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		out.reason = failure(err)
		return out
	}
	if len(body) > maxAnswer {
		out.reason = "too-large"
		return out
	}
	if !json.Valid(body) {
		out.reason = "not-json"
		return out
	}
	out.body = body
	return out
}

// failure names the kind of a failed request without its text, which carries the URL.
func failure(err error) string {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var netErr net.Error
	var record tls.RecordHeaderError
	switch {
	case errors.Is(err, errRedirect):
		return "redirect"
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
