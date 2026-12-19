package auth

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"dashboard/internal/store"
	"dashboard/internal/testutil"
)

// newTestServer returns a server on a fresh database that lets logins in.
func newTestServer(t *testing.T, logins string) *Server {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "d.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	t.Setenv(loginsEnv, logins)
	s, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// me asks /api/auth/me through the gate with the given Tailscale-User-Login headers.
func me(s *Server, logins ...string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	s.Register(mux)
	req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	for _, login := range logins {
		req.Header.Add(loginHeader, login)
	}
	rec := httptest.NewRecorder()
	s.Gate(mux).ServeHTTP(rec, req)
	return rec
}

func TestNewNeedsALogin(t *testing.T) {
	for _, logins := range []string{"", " , "} {
		t.Setenv(loginsEnv, logins)
		if _, err := New(nil); err == nil {
			t.Errorf("%q: started without an allowed login", logins)
		}
	}
}

// Only a request with exactly one allow-listed login gets in, on the API and on static files alike.
func TestOnlyAllowedLoginsGetIn(t *testing.T) {
	s := newTestServer(t, "owner@example.com, Second@Example.com")
	static := s.Gate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	for name, logins := range map[string][]string{
		"no header":      nil,
		"empty":          {""},
		"stranger":       {"stranger@example.com"},
		"prefix":         {"owner@example.com.evil.test"},
		"two headers":    {"owner@example.com", "owner@example.com"},
		"list in header": {"owner@example.com, stranger@example.com"},
	} {
		rec := me(s, logins...)
		if rec.Code != http.StatusForbidden || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: /api/auth/me = %d", name, rec.Code)
		}
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		for _, login := range logins {
			req.Header.Add(loginHeader, login)
		}
		rec = httptest.NewRecorder()
		static.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: static = %d", name, rec.Code)
		}
	}
	var users int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users); err != nil || users != 0 {
		t.Fatalf("refused logins made %d accounts (%v)", users, err)
	}
	for _, login := range []string{"owner@example.com", "OWNER@example.com", "second@example.com"} {
		testutil.Expect(t, me(s, login), http.StatusOK)
	}
}

// A login keeps the account Google sign-in made for the same address, whatever its case; a login
// without one gets a new account once.
func TestLoginKeepsItsAccount(t *testing.T) {
	s := newTestServer(t, "owner@example.com,new@example.com")
	owner := testutil.AddUser(t, s.db, "google-sub-1", "Owner@Example.com")
	if got := me(s, "owner@example.com").Body.String(); got != `{"id":1,"email":"Owner@Example.com"}`+"\n" || owner != 1 {
		t.Fatalf("owner = %s", got)
	}
	for range 2 {
		if got := me(s, "New@example.com").Body.String(); got != `{"id":2,"email":"new@example.com"}`+"\n" {
			t.Fatalf("new login = %s", got)
		}
	}
	var users int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users); err != nil || users != 2 {
		t.Fatalf("%d accounts (%v)", users, err)
	}
}
