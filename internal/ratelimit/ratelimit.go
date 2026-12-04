// Package ratelimit limits public endpoints per client.
package ratelimit

import (
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"dashboard/internal/shared"
)

// serverIP is the bind address host. cloudflared and tailscale serve run on ser8 itself,
// so their proxied requests arrive from this address or loopback.
const serverIP = "100.88.225.5"

// rateLimiterMaxKeys bounds memory; when reached, expired windows are dropped first.
const rateLimiterMaxKeys = 10000

// Limiter allows at most limit requests per client per fixed window.
type Limiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	now    func() time.Time
	hits   map[string]rateWindow
}

type rateWindow struct {
	start time.Time
	n     int
}

func New(limit int, window time.Duration) *Limiter {
	return &Limiter{limit: limit, window: window, now: time.Now, hits: map[string]rateWindow{}}
}

// allow records one request for key and reports whether it is within the limit,
// and if not, how long until the window resets.
func (l *Limiter) allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	w, ok := l.hits[key]
	if !ok || now.Sub(w.start) >= l.window {
		if !ok && len(l.hits) >= rateLimiterMaxKeys {
			for k, old := range l.hits {
				if now.Sub(old.start) >= l.window {
					delete(l.hits, k)
				}
			}
			if len(l.hits) >= rateLimiterMaxKeys {
				// Every slot is live: treat unknown clients as one shared bucket rather than grow.
				key = ""
				if w, ok = l.hits[key]; ok && now.Sub(w.start) < l.window {
					return l.count(key, w, now)
				}
			}
		}
		w = rateWindow{start: now}
	}
	return l.count(key, w, now)
}

func (l *Limiter) count(key string, w rateWindow, now time.Time) (bool, time.Duration) {
	if w.n >= l.limit {
		return false, w.start.Add(l.window).Sub(now)
	}
	w.n++
	l.hits[key] = w
	return true, 0
}

// Wrap answers 429 with Retry-After once the client's window is used up, else calls h.
func (l *Limiter) Wrap(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !l.Accept(w, clientIP(r)) {
			return
		}
		h(w, r)
	}
}

// Accept enforces the window for an authenticated identity or network client.
func (l *Limiter) Accept(w http.ResponseWriter, key string) bool {
	if ok, wait := l.allow(key); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return false
	}
	return true
}

// clientIP is the address requests are limited by. CF-Connecting-IP is trusted only on
// connections from ser8 itself (cloudflared); any other peer, including tailnet clients
// connecting directly, is identified by its socket address. Requests through tailscale
// serve carry no CF-Connecting-IP and share the ser8 address as one key.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if cf := r.Header.Get("CF-Connecting-IP"); cf != "" && (host == serverIP || shared.IsLoopback(host)) {
		if ip := net.ParseIP(cf); ip != nil {
			return ip.String()
		}
	}
	return host
}
