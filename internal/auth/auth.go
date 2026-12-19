// Package auth names the account of every request from the tailnet identity `tailscale serve`
// adds. There is no login: the dashboard is reachable only through tailscale serve (cmd/server
// refuses every other connection), which removes a caller's own Tailscale-User-Login header and
// sets it to the login of the tailnet user whose device made the request.
package auth

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"strings"

	"dashboard/internal/shared"
)

const (
	// loginHeader is set by tailscale serve; a tagged device has none.
	loginHeader = "Tailscale-User-Login"
	loginsEnv   = "DASHBOARD_TAILNET_LOGINS"
	// subPrefix marks users.google_sub of an account made for a tailnet login. Accounts made by
	// the former Google sign-in keep their Google id there.
	subPrefix = "tailscale:"
	refusal   = "tailnet login not allowed"
)

// Server resolves a request's tailnet login to its account.
type Server struct {
	db *sql.DB
	// logins (lowercase) are the tailnet logins that may use the dashboard.
	logins map[string]bool
}

// New reads DASHBOARD_TAILNET_LOGINS, the comma-separated tailnet logins that may use the
// dashboard. It has no default: without one nobody could be let in.
func New(db *sql.DB) (*Server, error) {
	s := &Server{db: db, logins: map[string]bool{}}
	for _, login := range strings.Split(os.Getenv(loginsEnv), ",") {
		if login = strings.ToLower(strings.TrimSpace(login)); login != "" {
			s.logins[login] = true
		}
	}
	if len(s.logins) == 0 {
		return nil, errors.New("missing " + loginsEnv)
	}
	return s, nil
}

// Register adds /api/auth/me.
func (s *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/me", s.Authed(s.me))
}

// login is the request's tailnet login, lowercase, and whether it may use the dashboard.
func (s *Server) login(r *http.Request) (string, bool) {
	values := r.Header.Values(loginHeader)
	if len(values) != 1 {
		return "", false
	}
	login := strings.ToLower(strings.TrimSpace(values[0]))
	return login, s.logins[login]
}

// Gate answers 403 to every request, static files included, whose tailnet login is not allowed.
func (s *Server) Gate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.login(r); !ok {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, refusal, http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Authed calls h with the account of the request's tailnet login, or answers 403. It marks every
// response no-store.
func (s *Server) Authed(h func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		login, ok := s.login(r)
		if !ok {
			http.Error(w, refusal, http.StatusForbidden)
			return
		}
		uid, err := s.account(r.Context(), login)
		if err != nil {
			shared.InternalError(w, "read account", err)
			return
		}
		h(w, r, uid)
	}
}

// account is the account whose email is login: the one Google sign-in made for that address, or
// one made now, on the login's first request.
func (s *Server) account(ctx context.Context, login string) (int64, error) {
	var uid int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM users WHERE lower(email) = ? ORDER BY id LIMIT 1`, login).Scan(&uid)
	if !errors.Is(err, sql.ErrNoRows) {
		return uid, err
	}
	err = s.db.QueryRowContext(ctx, `INSERT INTO users (google_sub, email, created_at) VALUES (?, ?, ?) ON CONFLICT (google_sub) DO UPDATE SET email = excluded.email RETURNING id`,
		subPrefix+login, login, shared.NowMillis()).Scan(&uid)
	return uid, err
}

func (s *Server) me(w http.ResponseWriter, r *http.Request, uid int64) {
	var email string
	if err := s.db.QueryRowContext(r.Context(), `SELECT email FROM users WHERE id = ?`, uid).Scan(&email); err != nil {
		shared.InternalError(w, "read account", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, struct {
		ID    int64  `json:"id"`
		Email string `json:"email"`
	}{uid, email})
}
