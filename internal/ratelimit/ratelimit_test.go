package ratelimit

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRateLimiterWindow(t *testing.T) {
	now := time.Unix(0, 0)
	l := New(2, time.Minute)
	l.now = func() time.Time { return now }
	for i := range 2 {
		if ok, _ := l.allow("a"); !ok {
			t.Fatalf("request %d rejected", i)
		}
	}
	ok, wait := l.allow("a")
	if ok || wait != time.Minute {
		t.Fatalf("third request: ok=%v wait=%v", ok, wait)
	}
	if ok, _ := l.allow("b"); !ok {
		t.Fatal("other client limited")
	}
	now = now.Add(time.Minute)
	if ok, _ := l.allow("a"); !ok {
		t.Fatal("not reset after window")
	}
}

// Requests are counted by the connection's peer: no header picks the window.
func TestLimitedPerPeer(t *testing.T) {
	h := New(20, time.Minute).Wrap(func(w http.ResponseWriter, r *http.Request) {})
	get := func(remote, cf string) int {
		req := httptest.NewRequest("GET", "/api/mail/image", nil)
		req.RemoteAddr = remote
		req.Header.Set("CF-Connecting-IP", cf)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	for range 20 {
		if code := get("100.64.0.1:5000", "203.0.113.7"); code == 429 {
			t.Fatal("limited too early")
		}
	}
	if code := get("100.64.0.1:6000", "203.0.113.8"); code != 429 {
		t.Fatalf("21st request of the peer: %d", code)
	}
	if code := get("100.64.0.2:5000", "203.0.113.7"); code == 429 {
		t.Fatal("another peer limited")
	}
}
