package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	sessionCookieName = "__Host-dashboard_session"
	oauthCookieName   = "__Host-dashboard_oauth"
	sessionTTL        = 30 * 24 * time.Hour
	sessionRenewBelow = 15 * 24 * time.Hour
	// sessionMaxAge bounds renewal, so a stolen or forgotten session cannot live forever.
	sessionMaxAge = 90 * 24 * time.Hour
	oauthTTL      = 10 * time.Minute
	calendarScope = "https://www.googleapis.com/auth/calendar.events"
	// Grants given before calendar writes existed; they still read the calendar.
	calendarReadonlyScope    = "https://www.googleapis.com/auth/calendar.events.readonly"
	gmailScope               = "https://www.googleapis.com/auth/gmail.metadata"
	defaultGoogleAuthURL     = "https://accounts.google.com/o/oauth2/v2/auth"
	defaultGoogleUserinfoURL = "https://openidconnect.googleapis.com/v1/userinfo"
)

type authConfig struct {
	clientID, clientSecret, redirectURL string
	tokenKey                            cipher.AEAD
	// allowedEmails (lowercase) may create a new account; existing accounts always sign in.
	allowedEmails map[string]bool
}

func loadAuthConfig() (authConfig, error) {
	var c authConfig
	var missing []string
	for _, name := range []string{"GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "GOOGLE_REDIRECT_URL", "DASHBOARD_TOKEN_KEY"} {
		if os.Getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) != 0 {
		return c, fmt.Errorf("missing %s", strings.Join(missing, ", "))
	}
	c.clientID, c.clientSecret, c.redirectURL = os.Getenv("GOOGLE_CLIENT_ID"), os.Getenv("GOOGLE_CLIENT_SECRET"), os.Getenv("GOOGLE_REDIRECT_URL")
	c.allowedEmails = map[string]bool{}
	for _, email := range strings.Split(os.Getenv("DASHBOARD_ALLOWED_EMAILS"), ",") {
		if email = strings.ToLower(strings.TrimSpace(email)); email != "" {
			c.allowedEmails[email] = true
		}
	}
	u, err := url.Parse(c.redirectURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Path != "/api/auth/callback" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return authConfig{}, errors.New("GOOGLE_REDIRECT_URL must be an HTTPS URL with path /api/auth/callback")
	}
	key, err := base64.StdEncoding.DecodeString(os.Getenv("DASHBOARD_TOKEN_KEY"))
	if err != nil || len(key) != 32 {
		return authConfig{}, errors.New("DASHBOARD_TOKEN_KEY must be base64 of 32 random bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return authConfig{}, err
	}
	c.tokenKey, err = cipher.NewGCM(block)
	return c, err
}

func randomToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("secure random source unavailable")
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func authCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: maxAge})
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	state, verifier := randomToken(), randomToken()
	challenge := sha256.Sum256([]byte(verifier))
	u, err := url.Parse(envOr("GOOGLE_AUTH_URL", defaultGoogleAuthURL))
	if err != nil {
		http.Error(w, "login unavailable", http.StatusInternalServerError)
		return
	}
	q := u.Query()
	for key, value := range map[string]string{
		"client_id": s.auth.clientID, "redirect_uri": s.auth.redirectURL,
		"response_type": "code", "scope": "openid email " + calendarScope + " " + gmailScope,
		"access_type": "offline", "prompt": "select_account consent", "state": state,
		"code_challenge": base64.RawURLEncoding.EncodeToString(challenge[:]), "code_challenge_method": "S256",
	} {
		q.Set(key, value)
	}
	u.RawQuery = q.Encode()
	authCookie(w, oauthCookieName, state+"."+verifier, int(oauthTTL.Seconds()))
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

type googleTokenResponse struct {
	AccessToken  string `json:"access_token"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

func (s *server) callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	authCookie(w, oauthCookieName, "", -1)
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
	cookie, err := r.Cookie(oauthCookieName)
	if err != nil {
		redirect("failed")
		return
	}
	state, verifier, ok := strings.Cut(cookie.Value, ".")
	stateBytes, stateErr := base64.RawURLEncoding.DecodeString(state)
	verifierBytes, verifierErr := base64.RawURLEncoding.DecodeString(verifier)
	if !ok || stateErr != nil || verifierErr != nil || len(stateBytes) != 32 || len(verifierBytes) != 32 || subtle.ConstantTimeCompare([]byte(state), []byte(q.Get("state"))) != 1 || q.Get("code") == "" {
		redirect("failed")
		return
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "client_id": {s.auth.clientID}, "client_secret": {s.auth.clientSecret}, "redirect_uri": {s.auth.redirectURL}, "code_verifier": {verifier}}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, envOr("GOOGLE_TOKEN_URL", defaultGoogleTokenURL), strings.NewReader(form.Encode()))
	if err != nil {
		redirect("failed")
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := googleClient.Do(req)
	if err != nil {
		log.Print("google sign-in: token exchange unavailable")
		redirect("failed")
		return
	}
	var tok googleTokenResponse
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, maxCalendarUpstreamBody)).Decode(&tok)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || decodeErr != nil || tok.AccessToken == "" {
		log.Printf("google sign-in: token exchange status %d", resp.StatusCode)
		redirect("failed")
		return
	}
	req, err = http.NewRequestWithContext(r.Context(), http.MethodGet, envOr("GOOGLE_USERINFO_URL", defaultGoogleUserinfoURL), nil)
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
	decodeErr = json.NewDecoder(io.LimitReader(resp.Body, maxCalendarUpstreamBody)).Decode(&user)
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
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		previous = cookie.Value
	}
	session, err := s.signIn(r.Context(), user.Sub, user.Email, tok, previous)
	if err != nil {
		log.Print("google sign-in: database failure")
		redirect("failed")
		return
	}
	authCookie(w, sessionCookieName, session, int(sessionTTL.Seconds()))
	redirect("ok")
}

func (c authConfig) seal(uid int64, plain string) []byte {
	nonce := make([]byte, c.tokenKey.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic("secure random source unavailable")
	}
	return c.tokenKey.Seal(nonce, nonce, []byte(plain), []byte("google_tokens:"+strconv.FormatInt(uid, 10)))
}

func (c authConfig) open(uid int64, sealed []byte) (string, error) {
	n := c.tokenKey.NonceSize()
	if len(sealed) < n {
		return "", errors.New("invalid token ciphertext")
	}
	plain, err := c.tokenKey.Open(nil, sealed[:n], sealed[n:], []byte("google_tokens:"+strconv.FormatInt(uid, 10)))
	return string(plain), err
}

// mayCreateOrSignIn lets existing accounts in and only allow-listed emails create a new one,
// so a public OAuth app cannot be used to fill the server with strangers' data.
func (s *server) mayCreateOrSignIn(ctx context.Context, sub, email string) (bool, error) {
	if s.auth.allowedEmails[strings.ToLower(email)] {
		return true, nil
	}
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE google_sub = ?)`, sub).Scan(&exists)
	return exists, err
}

func (s *server) signIn(ctx context.Context, sub, email string, tok googleTokenResponse, previous string) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var uid int64
	now := nowMillis()
	if err = tx.QueryRowContext(ctx, `INSERT INTO users (google_sub, email, created_at) VALUES (?, ?, ?) ON CONFLICT (google_sub) DO UPDATE SET email = excluded.email RETURNING id`, sub, email, now).Scan(&uid); err != nil {
		return "", err
	}
	// Unowned legacy data must not be assigned by whoever signs in first.
	// The refresh token serves both calendar and Gmail; keep it while any of them is granted.
	hasGrant := false
	for _, scope := range strings.Fields(tok.Scope) {
		if scope == calendarScope || scope == calendarReadonlyScope || scope == gmailScope {
			hasGrant = true
			break
		}
	}
	if !hasGrant {
		_, err = tx.ExecContext(ctx, `DELETE FROM google_tokens WHERE user_id = ?`, uid)
	} else if tok.RefreshToken != "" {
		_, err = tx.ExecContext(ctx, `INSERT INTO google_tokens (user_id, refresh_token, updated_at) VALUES (?, ?, ?) ON CONFLICT (user_id) DO UPDATE SET refresh_token = excluded.refresh_token, updated_at = excluded.updated_at`, uid, s.auth.seal(uid, tok.RefreshToken), now)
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
	session := randomToken()
	hash := sha256.Sum256([]byte(session))
	if _, err = tx.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at, created_at) VALUES (?, ?, ?, ?)`, hash[:], uid, now+sessionTTL.Milliseconds(), now); err != nil {
		return "", err
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	s.tokens.drop(uid)
	return session, nil
}

func (s *server) authed(h func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil {
			http.Error(w, "login required", http.StatusUnauthorized)
			return
		}
		hash := sha256.Sum256([]byte(cookie.Value))
		var uid, expires, created int64
		err = s.db.QueryRowContext(r.Context(), `SELECT user_id, expires_at, created_at FROM sessions WHERE token_hash = ?`, hash[:]).Scan(&uid, &expires, &created)
		now := nowMillis()
		if errors.Is(err, sql.ErrNoRows) || (err == nil && expires <= now) {
			if err == nil {
				_, _ = s.db.ExecContext(r.Context(), `DELETE FROM sessions WHERE token_hash = ?`, hash[:])
			}
			http.Error(w, "login required", http.StatusUnauthorized)
			return
		}
		if err != nil {
			internalError(w, "read session", err)
			return
		}
		renewed := min(now+sessionTTL.Milliseconds(), created+sessionMaxAge.Milliseconds())
		if expires-now < sessionRenewBelow.Milliseconds() && renewed > expires {
			if _, err = s.db.ExecContext(r.Context(), `UPDATE sessions SET expires_at = ? WHERE token_hash = ?`, renewed, hash[:]); err != nil {
				internalError(w, "renew session", err)
				return
			}
			authCookie(w, sessionCookieName, cookie.Value, int((renewed-now)/1000))
		}
		h(w, r, uid)
	}
}

func (s *server) me(w http.ResponseWriter, r *http.Request, uid int64) {
	var email string
	err := s.db.QueryRowContext(r.Context(), `SELECT email FROM users WHERE id = ?`, uid).Scan(&email)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "login required", http.StatusUnauthorized)
		return
	}
	if err != nil {
		internalError(w, "read account", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		ID    int64  `json:"id"`
		Email string `json:"email"`
	}{uid, email})
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		hash := sha256.Sum256([]byte(cookie.Value))
		if _, err := s.db.ExecContext(r.Context(), `DELETE FROM sessions WHERE token_hash = ?`, hash[:]); err != nil {
			internalError(w, "delete session", err)
			return
		}
	}
	authCookie(w, sessionCookieName, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

// logoutAll ends every session of the account, on all devices.
func (s *server) logoutAll(w http.ResponseWriter, r *http.Request, uid int64) {
	if _, err := s.db.ExecContext(r.Context(), `DELETE FROM sessions WHERE user_id = ?`, uid); err != nil {
		internalError(w, "delete sessions", err)
		return
	}
	authCookie(w, sessionCookieName, "", -1)
	w.WriteHeader(http.StatusNoContent)
}
