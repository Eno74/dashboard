package stockslink

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dashboard/internal/store"
	"dashboard/internal/testutil"
)

const testToken = "test-summary-token-0123456789abcdef"

// upstream stands in for the stocks service's GET /api/summary and counts the calls that carried the token.
type upstream struct {
	*httptest.Server
	calls  atomic.Int32
	status atomic.Int32
	body   atomic.Value // string
}

func newUpstream(t *testing.T, body string) *upstream {
	t.Helper()
	u := &upstream{}
	u.status.Store(http.StatusOK)
	u.body.Store(body)
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/summary" || r.Header.Get("Authorization") != "Bearer "+testToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		u.calls.Add(1)
		w.WriteHeader(int(u.status.Load()))
		_, _ = w.Write([]byte(u.body.Load().(string)))
	}))
	t.Cleanup(u.Close)
	return u
}

// fixture loads the hand-off from the environment over a fresh database with an owner and another account.
type fixture struct {
	s            *Server
	owner, other http.Handler
}

func newFixture(t *testing.T, env map[string]string) fixture {
	t.Helper()
	for key, value := range env {
		t.Setenv(key, value)
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s, err := Load(db)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux, testutil.Authed)
	return fixture{
		s: s,
		// The stored email's case differs from DASHBOARD_STOCKS_EMAIL's.
		owner: testutil.AsUser(mux, testutil.AddUser(t, db, "sub-o", "Owner@Example.com")),
		other: testutil.AsUser(mux, testutil.AddUser(t, db, "sub-b", "b@example.com")),
	}
}

func onEnv(u *upstream) map[string]string {
	return map[string]string{urlEnv: u.URL + "/", tokenEnv: testToken, ownerEnv: "owner@example.com"}
}

// captureLog sends the standard logger to a buffer for the test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &buf
}

func TestHandOffOff(t *testing.T) {
	f := newFixture(t, map[string]string{urlEnv: "", tokenEnv: testToken, ownerEnv: "owner@example.com"})
	if f.s.Enabled() {
		t.Fatal("enabled without DASHBOARD_STOCKS_URL")
	}
	if got := testutil.Body(t, f.owner, "GET", "/api/stocks-link", "", http.StatusOK); got != `{"url":null}` {
		t.Fatalf("link = %s", got)
	}
	testutil.Expect(t, testutil.Do(f.owner, "GET", "/api/stocks-summary", ""), http.StatusNotFound)
}

func TestLoadAcceptsOnlyAnOrigin(t *testing.T) {
	for _, raw := range []string{
		"javascript:alert(1)", "stocks.example.com", "ftp://stocks.example.com", "https://",
		"https://stocks.example.com/app", "https://stocks.example.com/?a=1", "https://stocks.example.com/#/x",
		"https://user:pass@stocks.example.com", "http://stocks.example.com", "http://192.0.2.1:8092",
	} {
		t.Setenv(urlEnv, raw)
		if _, err := Load(nil); err == nil {
			t.Errorf("Load accepted %q", raw)
		}
	}
	t.Setenv(urlEnv, " https://stocks.example.com/ ")
	s, err := Load(nil)
	if err != nil || s.url != "https://stocks.example.com" {
		t.Fatalf("url = %q, %v", s.url, err)
	}
}

// Quotes reach the stocks owner only; the other accounts get the link and a 403 that never calls the service.
func TestSummaryIsForTheOwnerOnly(t *testing.T) {
	u := newUpstream(t, `{"asOf":"2026-11-27T06:30:00Z","weather":"clear","items":[
		{"symbol":"000001","name":"예시전자","currency":"KRW","price":71200,"changeRate":1.71,"grade":2}]}`)
	f := newFixture(t, onEnv(u))
	want := `{"url":"` + u.URL + `"}`
	for _, h := range []http.Handler{f.owner, f.other} {
		if got := testutil.Body(t, h, "GET", "/api/stocks-link", "", http.StatusOK); got != want {
			t.Fatalf("link = %s, want %s", got, want)
		}
	}
	testutil.Expect(t, testutil.Do(f.other, "GET", "/api/stocks-summary", ""), http.StatusForbidden)
	if u.calls.Load() != 0 {
		t.Fatal("another account's request reached the stocks service")
	}
	got := testutil.Body(t, f.owner, "GET", "/api/stocks-summary", "", http.StatusOK)
	if want := `{"asOf":"2026-11-27T06:30:00Z","weather":"clear","items":[{"symbol":"000001","name":"예시전자","currency":"KRW","price":71200,"changeRate":1.71,"grade":2}]}`; got != want {
		t.Fatalf("summary = %s\nwant %s", got, want)
	}
	// Once cached, the other account is still refused.
	testutil.Expect(t, testutil.Do(f.other, "GET", "/api/stocks-summary", ""), http.StatusForbidden)

	// Without DASHBOARD_STOCKS_EMAIL nobody sees the summary, the owner of before included.
	f = newFixture(t, map[string]string{urlEnv: u.URL, tokenEnv: testToken, ownerEnv: ""})
	testutil.Expect(t, testutil.Do(f.owner, "GET", "/api/stocks-summary", ""), http.StatusForbidden)
}

func TestSummaryWithoutTokenIsUnconfigured(t *testing.T) {
	u := newUpstream(t, `{}`)
	env := onEnv(u)
	env[tokenEnv] = "too-short"
	f := newFixture(t, env)
	testutil.Expect(t, testutil.Do(f.owner, "GET", "/api/stocks-summary", ""), http.StatusServiceUnavailable)
	if got := testutil.Body(t, f.owner, "GET", "/api/stocks-link", "", http.StatusOK); got != `{"url":"`+u.URL+`"}` {
		t.Fatalf("link = %s", got)
	}
}

// A failing service is a 502 the card shows next to its link. Neither the response nor the log
// carries the token or the service's body, also on success.
func TestSummaryFailureKeepsTokenAndBodyOut(t *testing.T) {
	const private = "private-upstream-body"
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"unauthorized", http.StatusUnauthorized, private},
		{"rate limited", http.StatusTooManyRequests, private},
		{"server error", http.StatusInternalServerError, private},
		{"not json", http.StatusOK, private},
		{"bad asOf", http.StatusOK, `{"asOf":"` + private + `","items":[]}`},
		{"service summary off", http.StatusServiceUnavailable, private},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLog(t)
			u := newUpstream(t, tc.body)
			u.status.Store(int32(tc.status))
			f := newFixture(t, onEnv(u))
			rec := testutil.Do(f.owner, "GET", "/api/stocks-summary", "")
			testutil.Expect(t, rec, http.StatusBadGateway)
			for what, text := range map[string]string{"response": rec.Body.String(), "log": logs.String()} {
				if strings.Contains(text, testToken) || strings.Contains(text, private) {
					t.Fatalf("%s leaks the token or the service's body: %q", what, text)
				}
			}
		})
	}

	logs := captureLog(t)
	u := newUpstream(t, `{"asOf":"2026-11-27T06:30:00Z","weather":null,"items":[]}`)
	f := newFixture(t, onEnv(u))
	rec := testutil.Do(f.owner, "GET", "/api/stocks-summary", "")
	testutil.Expect(t, rec, http.StatusOK)
	if strings.Contains(rec.Body.String()+logs.String(), testToken) {
		t.Fatal("token leaked on success")
	}
}

func TestSummaryTimesOut(t *testing.T) {
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(slow.Close)
	t.Cleanup(func() { close(release) })
	f := newFixture(t, map[string]string{urlEnv: slow.URL, tokenEnv: testToken, ownerEnv: "owner@example.com"})
	f.s.client.Timeout = 50 * time.Millisecond
	logs := captureLog(t)
	testutil.Expect(t, testutil.Do(f.owner, "GET", "/api/stocks-summary", ""), http.StatusBadGateway)
	if !strings.Contains(logs.String(), "timed out") {
		t.Fatalf("log = %q", logs.String())
	}
}

// One fetch a minute serves every request; a failure is retried sooner.
func TestSummaryIsCached(t *testing.T) {
	u := newUpstream(t, `{"asOf":"2026-11-27T06:30:00Z","weather":"rain","items":[]}`)
	f := newFixture(t, onEnv(u))
	now := time.Date(2026, 11, 27, 6, 30, 0, 0, time.UTC)
	f.s.now = func() time.Time { return now }
	get := func(status int) {
		t.Helper()
		testutil.Expect(t, testutil.Do(f.owner, "GET", "/api/stocks-summary", ""), status)
	}

	get(http.StatusOK)
	get(http.StatusOK)
	if n := u.calls.Load(); n != 1 {
		t.Fatalf("calls = %d, want 1", n)
	}
	now = now.Add(summaryTTL)
	u.status.Store(http.StatusInternalServerError)
	get(http.StatusBadGateway)
	get(http.StatusBadGateway)
	if n := u.calls.Load(); n != 2 {
		t.Fatalf("calls = %d, want 2", n)
	}
	now = now.Add(failureTTL)
	u.status.Store(http.StatusOK)
	get(http.StatusOK)
	if n := u.calls.Load(); n != 3 {
		t.Fatalf("calls = %d, want 3", n)
	}
}

// Only the contract's fields and values pass: unknown weather and grades become null, unknown
// values stay null (not 0), rows the card cannot place are dropped, and at most 20 rows are kept.
func TestSummaryKeepsTheContract(t *testing.T) {
	rows := []string{
		`{"symbol":"","name":"no symbol","currency":"KRW","price":1}`,
		`{"symbol":"EX1","name":"euro","currency":"EUR","price":1}`,
		`{"symbol":"EX2","name":"EX2","currency":"USD","price":null,"changeRate":null,"grade":null}`,
		`{"symbol":"EX3","name":"Example","currency":"USD","price":12.5,"changeRate":null,"grade":3,"secret":"x"}`,
		`{"symbol":"EX4","name":"Half","currency":"USD","price":1,"changeRate":-0.5,"grade":1.5}`,
	}
	for i := range 25 {
		rows = append(rows, fmt.Sprintf(`{"symbol":"F%02d","name":"filler","currency":"KRW","price":100,"changeRate":0,"grade":-2}`, i))
	}
	u := newUpstream(t, `{"asOf":null,"weather":"partly-cloudy","extra":1,"items":[`+strings.Join(rows, ",")+`]}`)
	f := newFixture(t, onEnv(u))
	body := testutil.Body(t, f.owner, "GET", "/api/stocks-summary", "", http.StatusOK)
	var got struct {
		AsOf    *string          `json:"asOf"`
		Weather *string          `json:"weather"`
		Items   []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	if got.AsOf != nil || got.Weather != nil || strings.Contains(body, "extra") || strings.Contains(body, "secret") {
		t.Fatalf("summary = %s", body)
	}
	if len(got.Items) != maxItems || got.Items[0]["symbol"] != "EX2" || got.Items[1]["symbol"] != "EX3" || got.Items[2]["symbol"] != "EX4" {
		t.Fatalf("items = %v", got.Items)
	}
	ex2, ex3, ex4, filler := got.Items[0], got.Items[1], got.Items[2], got.Items[3]
	if ex2["price"] != nil || ex2["changeRate"] != nil || ex2["grade"] != nil {
		t.Fatalf("unknown values = %v", ex2)
	}
	if ex3["grade"] != nil || ex3["changeRate"] != nil || ex3["price"] != 12.5 || ex4["grade"] != nil || filler["grade"] != -2.0 || filler["changeRate"] != 0.0 {
		t.Fatalf("items = %v", got.Items[:4])
	}
}
