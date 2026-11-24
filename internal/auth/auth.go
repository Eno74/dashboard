// Package auth is Google sign-in and the session every other route is checked with.
package auth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"dashboard/internal/oauth"
	"dashboard/internal/ratelimit"
	"dashboard/internal/shared"
)

const (
	// SessionCookie holds the session token; the server stores only its SHA-256.
	SessionCookie     = "__Host-dashboard_session"
	oauthCookieName   = "__Host-dashboard_oauth"
	sessionTTL        = 30 * 24 * time.Hour
	sessionRenewBelow = 15 * 24 * time.Hour
	// sessionMaxAge bounds renewal, so a stolen or forgotten session cannot live forever.
	sessionMaxAge = 90 * 24 * time.Hour
	calendarScope = "https://www.googleapis.com/auth/calendar.events"
	// Grants given before calendar writes existed; they still read the calendar.
	calendarReadonlyScope = "https://www.googleapis.com/auth/calendar.events.readonly"
	// maxUpstreamBody bounds a token or userinfo response.
	maxUpstreamBody = 4 << 20
)

var googleClient = &http.Client{Timeout: 15 * time.Second}

// Server signs accounts in and resolves sessions.
type Server struct {
	db     *sql.DB
	google *oauth.Google
	tokens oauth.Sealer
	// allowedEmails (lowercase) may create a new account; existing accounts always sign in.
	allowedEmails map[string]bool
	// forgetCalendar drops the calendar's cached access token of an account whose grant sign-in replaced.
	forgetCalendar func(uid int64)
}

// New reads DASHBOARD_ALLOWED_EMAILS; sign-in stores the calendar grant sealed with tokens.
func New(db *sql.DB, google *oauth.Google, tokens oauth.Sealer, forgetCalendar func(uid int64)) *Server {
	s := &Server{db: db, google: google, tokens: tokens, allowedEmails: map[string]bool{}, forgetCalendar: forgetCalendar}
	for _, email := range strings.Split(os.Getenv("DASHBOARD_ALLOWED_EMAILS"), ",") {
		if email = strings.ToLower(strings.TrimSpace(email)); email != "" {
			s.allowedEmails[email] = true
		}
	}
	return s
}

// Register adds /api/auth/*; login and callback count against signInLimit.
func (s *Server) Register(mux *http.ServeMux, signInLimit *ratelimit.Limiter) {
	mux.HandleFunc("GET /api/auth/login", signInLimit.Wrap(s.login))
	mux.HandleFunc("GET /api/auth/callback", signInLimit.Wrap(s.callback))
	mux.HandleFunc("GET /api/auth/me", s.Authed(s.me))
	mux.HandleFunc("POST /api/auth/logout", s.logout)
	mux.HandleFunc("POST /api/auth/logout-all", s.Authed(s.logoutAll))
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p := oauth.NewPKCE()
	u, err := s.google.AuthURL(s.google.RedirectURL(), "openid email "+calendarScope, p)
	if err != nil {
		http.Error(w, "login unavailable", http.StatusInternalServerError)
		return
	}
	p.SetCookie(w, oauthCookieName)
	http.Redirect(w, r, u, http.StatusSeeOther)
}

func (s *Server) callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	oauth.SetCookie(w, oauthCookieName, "", -1)
	redirect := func(result string) { http.Redirect(w, r, "/?login="+result+"#/dashboard", http.StatusSeeOther) }
	q := r.URL.Query()
	if reason := q.Get("error"); reason != "" {
		if reason == "access_denied" {
			redirect("denied")
		} else {
			redirect("failed")
		}
		return
	}
	verifier, ok := oauth.CallbackVerifier(r, oauthCookieName)
	if !ok {
		redirect("failed")
		return
	}
	resp, err := s.google.PostToken(r.Context(), url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "redirect_uri": {s.google.RedirectURL()}, "code_verifier": {verifier}})
	if err != nil {
		log.Print("google sign-in: token exchange unavailable")
		redirect("failed")
		return
	}
	var tok oauth.TokenResponse
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, maxUpstreamBody)).Decode(&tok)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || decodeErr != nil || tok.AccessToken == "" {
		log.Printf("google sign-in: token exchange status %d", resp.StatusCode)
		redirect("failed")
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, oauth.UserinfoURL(), nil)
	if err != nil {
		redirect("failed")
		return
	}
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	resp, err = googleClient.Do(req)
	if err != nil {
		log.Print("google sign-in: userinfo unavailable")
		redirect("failed")
		return
	}
	var user struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
	}
	decodeErr = json.NewDecoder(io.LimitReader(resp.Body, maxUpstreamBody)).Decode(&user)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || decodeErr != nil || user.Sub == "" || user.Email == "" || !user.EmailVerified {
		log.Print("google sign-in: invalid userinfo")
		redirect("failed")
		return
	}
	allowed, err := s.mayCreateOrSignIn(r.Context(), user.Sub, user.Email)
	if err != nil {
		log.Print("google sign-in: database failure")
		redirect("failed")
		return
	}
	if !allowed {
		log.Print("google sign-in: account not allowed")
		redirect("failed")
		return
	}
	previous := ""
	if cookie, err := r.Cookie(SessionCookie); err == nil {
		previous = cookie.Value
	}
	session, err := s.signIn(r.Context(), user.Sub, user.Email, tok, previous)
	if err != nil {
		log.Print("google sign-in: database failure")
		redirect("failed")
		return
	}
	oauth.SetCookie(w, SessionCookie, session, int(sessionTTL.Seconds()))
	redirect("ok")
}

// mayCreateOrSignIn lets existing accounts in and only allow-listed emails create a new one,
// so a public OAuth app cannot be used to fill the server with strangers' data.
func (s *Server) mayCreateOrSignIn(ctx context.Context, sub, email string) (bool, error) {
	if s.allowedEmails[strings.ToLower(email)] {
		return true, nil
	}
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE google_sub = ?)`, sub).Scan(&exists)
	return exists, err
}

func (s *Server) signIn(ctx context.Context, sub, email string, tok oauth.TokenResponse, previous string) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var uid int64
	now := shared.NowMillis()
	if err = tx.QueryRowContext(ctx, `INSERT INTO users (google_sub, email, created_at) VALUES (?, ?, ?) ON CONFLICT (google_sub) DO UPDATE SET email = excluded.email RETURNING id`, sub, email, now).Scan(&uid); err != nil {
		return "", err
	}
	// Unowned legacy data must not be assigned by whoever signs in first.
	hasCalendar := false
	for _, scope := range strings.Fields(tok.Scope) {
		if scope == calendarScope || scope == calendarReadonlyScope {
			hasCalendar = true
			break
		}
	}
	if !hasCalendar {
		_, err = tx.ExecContext(ctx, `DELETE FROM google_tokens WHERE user_id = ?`, uid)
	} else if tok.RefreshToken != "" {
		_, err = tx.ExecContext(ctx, `INSERT INTO google_tokens (user_id, refresh_token, updated_at) VALUES (?, ?, ?) ON CONFLICT (user_id) DO UPDATE SET refresh_token = excluded.refresh_token, updated_at = excluded.updated_at`, uid, s.tokens.SealGoogle(uid, tok.RefreshToken), now)
	}
	if err != nil {
		return "", err
	}
	if previous != "" {
		hash := sha256.Sum256([]byte(previous))
		if _, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, hash[:]); err != nil {
			return "", err
		}
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, now); err != nil {
		return "", err
	}
	session := oauth.RandomToken()
	hash := sha256.Sum256([]byte(session))
	if _, err = tx.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at, created_at) VALUES (?, ?, ?, ?)`, hash[:], uid, now+sessionTTL.Milliseconds(), now); err != nil {
		return "", err
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	s.forgetCalendar(uid)
	return session, nil
}

// Authed resolves the session cookie and calls h with its account, or answers 401. It marks every
// response no-store and renews a session in its second half, up to sessionMaxAge after sign-in.
func (s *Server) Authed(h func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		cookie, err := r.Cookie(SessionCookie)
		if err != nil {
			http.Error(w, "login required", http.StatusUnauthorized)
			return
		}
		hash := sha256.Sum256([]byte(cookie.Value))
		var uid, expires, created int64
		err = s.db.QueryRowContext(r.Context(), `SELECT user_id, expires_at, created_at FROM sessions WHERE token_hash = ?`, hash[:]).Scan(&uid, &expires, &created)
		now := shared.NowMillis()
		if errors.Is(err, sql.ErrNoRows) || (err == nil && expires <= now) {
			if err == nil {
				_, _ = s.db.ExecContext(r.Context(), `DELETE FROM sessions WHERE token_hash = ?`, hash[:])
			}
			http.Error(w, "login required", http.StatusUnauthorized)
			return
		}
		if err != nil {
			shared.InternalError(w, "read session", err)
			return
		}
		renewed := min(now+sessionTTL.Milliseconds(), created+sessionMaxAge.Milliseconds())
		if expires-now < sessionRenewBelow.Milliseconds() && renewed > expires {
			if _, err = s.db.ExecContext(r.Context(), `UPDATE sessions SET expires_at = ? WHERE token_hash = ?`, renewed, hash[:]); err != nil {
				shared.InternalError(w, "renew session", err)
				return
			}
			oauth.SetCookie(w, SessionCookie, cookie.Value, int((renewed-now)/1000))
		}
		h(w, r, uid)
	}
}

// SessionUser resolves the session cookie without answering 401 or renewing, for redirect-only
// endpoints such as the mail OAuth callbacks.
func (s *Server) SessionUser(r *http.Request) (int64, bool) {
	cookie, err := r.Cookie(SessionCookie)
	if err != nil {
		return 0, false
	}
	hash := sha256.Sum256([]byte(cookie.Value))
	var uid, expires int64
	err = s.db.QueryRowContext(r.Context(), `SELECT user_id, expires_at FROM sessions WHERE token_hash = ?`, hash[:]).Scan(&uid, &expires)
	return uid, err == nil && expires > shared.NowMillis()
}

func (s *Server) me(w http.ResponseWriter, r *http.Request, uid int64) {
	var email string
	err := s.db.QueryRowContext(r.Context(), `SELECT email FROM users WHERE id = ?`, uid).Scan(&email)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "login required", http.StatusUnauthorized)
		return
	}
	if err != nil {
		shared.InternalError(w, "read account", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, struct {
		ID    int64  `json:"id"`
		Email string `json:"email"`
	}{uid, email})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if cookie, err := r.Cookie(SessionCookie); err == nil {
		hash := sha256.Sum256([]byte(cookie.Value))
		if _, err := s.db.ExecContext(r.Context(), `DELETE FROM sessions WHERE token_hash = ?`, hash[:]); err != nil {
			shared.InternalError(w, "delete session", err)
			return
		}
	}
	oauth.SetCookie(w, SessionCookie, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

// logoutAll ends every session of the account, on all devices.
func (s *Server) logoutAll(w http.ResponseWriter, r *http.Request, uid int64) {
	if _, err := s.db.ExecContext(r.Context(), `DELETE FROM sessions WHERE user_id = ?`, uid); err != nil {
		shared.InternalError(w, "delete sessions", err)
		return
	}
	oauth.SetCookie(w, SessionCookie, "", -1)
	w.WriteHeader(http.StatusNoContent)
}
