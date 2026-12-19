package linkstatus

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"dashboard/internal/store"
	"dashboard/internal/testutil"
)

// site answers by path and counts the requests per path and method.
type site struct {
	*httptest.Server
	mu   sync.Mutex
	hits map[string]int
}

func newSite(t *testing.T) *site {
	t.Helper()
	s := &site{hits: map[string]int{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits[r.Method+" "+r.URL.Path]++
		s.mu.Unlock()
		switch r.URL.Path {
		case "/ok":
			w.WriteHeader(http.StatusOK)
		case "/no-head":
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			_, _ = w.Write([]byte("body"))
		case "/login":
			w.WriteHeader(http.StatusUnauthorized)
		case "/moved":
			http.Redirect(w, r, "/missing", http.StatusFound)
		case "/broken":
			w.WriteHeader(http.StatusBadGateway)
		case "/slow":
			select {
			case <-time.After(2 * time.Second):
			case <-r.Context().Done():
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *site) count(key string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[key]
}

type link struct {
	uid     int64
	url     string
	monitor bool
}

func setup(t *testing.T, links func(a, b int64) []link) (*Monitor, http.Handler, http.Handler) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	a := testutil.AddUser(t, db, "a", "a@example.com")
	b := testutil.AddUser(t, db, "b", "b@example.com")
	for i, l := range links(a, b) {
		if _, err := db.Exec(`INSERT INTO links (user_id, position, title, url, monitor) VALUES (?, ?, 't', ?, ?)`, l.uid, i, l.url, l.monitor); err != nil {
			t.Fatal(err)
		}
	}
	m := New(db)
	m.client.Timeout = 300 * time.Millisecond
	mux := http.NewServeMux()
	m.Register(mux, testutil.Authed)
	return m, testutil.AsUser(mux, a), testutil.AsUser(mux, b)
}

func results(t *testing.T, h http.Handler) map[string]Result {
	t.Helper()
	var list []Result
	if err := json.Unmarshal([]byte(testutil.Body(t, h, http.MethodGet, "/api/links/status", "", http.StatusOK)), &list); err != nil {
		t.Fatal(err)
	}
	out := map[string]Result{}
	for _, r := range list {
		out[r.URL] = r
	}
	return out
}

func TestChecksJudgeTheAnswer(t *testing.T) {
	s := newSite(t)
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refused := "http://" + closed.Addr().String() + "/"
	closed.Close()
	m, a, _ := setup(t, func(a, _ int64) []link {
		out := []link{{a, refused, true}}
		for _, p := range []string{"/ok", "/no-head", "/login", "/moved", "/broken", "/missing", "/slow"} {
			out = append(out, link{a, s.URL + p, true})
		}
		return out
	})
	m.checkDue(context.Background())

	got := results(t, a)
	for path, want := range map[string]struct {
		up   bool
		code int
		err  string
	}{
		"/ok":      {true, 200, ""},
		"/no-head": {true, 200, ""}, // HEAD refused, GET answered
		"/login":   {true, 401, ""}, // alive behind a login
		"/moved":   {true, 302, ""}, // the redirect is the answer; it is not followed
		"/broken":  {false, 502, ""},
		"/missing": {false, 404, ""},
		"/slow":    {false, 0, "timeout"},
	} {
		r, ok := got[s.URL+path]
		if !ok || r.Up != want.up || r.Code != want.code || r.Error != want.err || r.CheckedAt == 0 {
			t.Errorf("%s = %+v (found %v), want %+v", path, r, ok, want)
		}
	}
	if r := got[refused]; r.Up || r.Code != 0 || r.Error != "refused" {
		t.Errorf("closed port = %+v", r)
	}
	// GET only after a refused HEAD; /missing once by its own fallback, never through /moved.
	if s.count("GET /ok") != 0 || s.count("GET /no-head") != 1 || s.count("GET /missing") != 1 || s.count("HEAD /missing") != 1 {
		t.Errorf("hits = %v", s.hits)
	}
}

func TestOncePerIntervalOnlyMonitoredAndOwnLinks(t *testing.T) {
	s := newSite(t)
	ok, other, off := s.URL+"/ok", s.URL+"/ok?b", s.URL+"/ok?off"
	m, a, b := setup(t, func(a, b int64) []link {
		return []link{{a, ok, true}, {b, ok, true}, {b, other, true}, {a, off, false}}
	})
	now := time.Now()
	m.now = func() time.Time { return now }

	m.checkDue(context.Background())
	m.checkDue(context.Background())
	if n := s.count("HEAD /ok"); n != 2 { // ok shared by both accounts once, other once, off never
		t.Fatalf("HEAD /ok asked %d times, want 2", n)
	}
	if got := results(t, a); len(got) != 1 || !got[ok].Up {
		t.Fatalf("account a sees %v, want only its monitored link", got)
	}
	if got := results(t, b); len(got) != 2 {
		t.Fatalf("account b sees %v", got)
	}

	now = now.Add(interval)
	m.checkDue(context.Background())
	if n := s.count("HEAD /ok"); n != 4 {
		t.Fatalf("after the interval HEAD /ok asked %d times, want 4", n)
	}

	// A link that is gone takes its result along.
	if _, err := m.db.Exec(`DELETE FROM links WHERE url = ?`, other); err != nil {
		t.Fatal(err)
	}
	m.checkDue(context.Background())
	m.mu.Lock()
	_, kept := m.results[other]
	m.mu.Unlock()
	if kept {
		t.Fatal("result of a removed link kept")
	}
}
