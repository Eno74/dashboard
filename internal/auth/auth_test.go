package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dashboard/internal/oauth"
	"dashboard/internal/ratelimit"
	"dashboard/internal/shared"
	"dashboard/internal/store"
	"dashboard/internal/testutil"
)

// newTestServer returns a sign-in server on a fresh database and a handler signed in as sub-a.
func newTestServer(t *testing.T, path string) (*Server, http.Handler) {
	t.Helper()
	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	google, tokens := testutil.OAuth(t)
	s := New(db, google, tokens, func(int64) {})
	return s, withSession(s.routes(), signInForTest(t, s, "sub-a", "a@example.com"))
}

// routes registers this package's routes as cmd/server does.
func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	s.Register(mux, ratelimit.New(20, time.Minute))
	return mux
}

func signInForTest(t *testing.T, s *Server, sub, email string) string {
	t.Helper()
	token, err := s.signIn(context.Background(), sub, email, oauth.TokenResponse{}, "")
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func withSession(h http.Handler, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie(SessionCookie); err != nil {
			r.AddCookie(&http.Cookie{Name: SessionCookie, Value: token})
		}
		h.ServeHTTP(w, r)
	})
}

func beginLogin(t *testing.T, s *Server) (*http.Cookie, url.Values) {
	t.Helper()
	rec := testutil.Do(s.routes(), "GET", "/api/auth/login", "")
	testutil.Expect(t, rec, 303)
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("login must not be cached")
	}
	u, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return testutil.ResponseCookie(t, rec, oauthCookieName), u.Query()
}

func callbackRequest(s *Server, cookie *http.Cookie, query url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/api/auth/callback?"+query.Encode(), nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	s.routes().ServeHTTP(rec, req)
	return rec
}

func assertLoginResult(t *testing.T, rec *httptest.ResponseRecorder, result string) {
	t.Helper()
	testutil.Expect(t, rec, 303)
	if rec.Header().Get("Location") != "/?login="+result+"#/dashboard" {
		t.Fatal("wrong login result redirect")
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("callback must not be cached")
	}
	testutil.AssertAuthCookie(t, testutil.ResponseCookie(t, rec, oauthCookieName), -1)
}

func TestLoginPKCEAndCookie(t *testing.T) {
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	t.Setenv("GOOGLE_AUTH_URL", "https://accounts.test/auth")
	cookie, q := beginLogin(t, s)
	testutil.AssertAuthCookie(t, cookie, 600)
	for key, want := range map[string]string{
		"client_id": "cid", "redirect_uri": "https://dash.test/api/auth/callback", "response_type": "code",
		"scope": "openid email " + calendarScope, "access_type": "offline", "prompt": "select_account consent", "code_challenge_method": "S256",
	} {
		if q.Get(key) != want {
			t.Errorf("login parameter %s mismatch", key)
		}
	}
	state, verifier, ok := strings.Cut(cookie.Value, ".")
	if !ok || state != q.Get("state") {
		t.Fatal("OAuth state mismatch")
	}
	hash := sha256.Sum256([]byte(verifier))
	if q.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(hash[:]) {
		t.Fatal("PKCE challenge mismatch")
	}
	for _, token := range []string{state, verifier} {
		decoded, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil || len(decoded) != 32 {
			t.Fatal("OAuth randomness must be 32 bytes")
		}
	}
}

func TestCallbackSuccessAndCalendarConsent(t *testing.T) {
	for _, consent := range []bool{true, false} {
		name := "with calendar"
		if !consent {
			name = "without calendar"
		}
		t.Run(name, func(t *testing.T) {
			s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
			cookie, q := beginLogin(t, s)
			var verified atomic.Bool
			token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = r.ParseForm()
				hash := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
				valid := r.Method == "POST" && r.Form.Get("grant_type") == "authorization_code" && r.Form.Get("code") == "test-code" && r.Form.Get("client_id") == "cid" && r.Form.Get("client_secret") == "csecret" && r.Form.Get("redirect_uri") == "https://dash.test/api/auth/callback" && base64.RawURLEncoding.EncodeToString(hash[:]) == q.Get("code_challenge")
				verified.Store(valid)
				scope := "openid email"
				if consent {
					scope += " " + calendarScope
				}
				shared.WriteJSON(w, 200, oauth.TokenResponse{AccessToken: "test-access", RefreshToken: "test-refresh", ExpiresIn: 3600, Scope: scope})
			}))
			defer token.Close()
			userinfo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer test-access" {
					http.Error(w, "invalid authorization", 401)
					return
				}
				_, _ = w.Write([]byte(`{"sub":"sub-a","email":"a@example.com","email_verified":true}`))
			}))
			defer userinfo.Close()
			t.Setenv("GOOGLE_TOKEN_URL", token.URL)
			t.Setenv("GOOGLE_USERINFO_URL", userinfo.URL)
			rec := callbackRequest(s, cookie, url.Values{"state": {q.Get("state")}, "code": {"test-code"}})
			assertLoginResult(t, rec, "ok")
			if !verified.Load() {
				t.Fatal("authorization code exchange parameters mismatch")
			}
			session := testutil.ResponseCookie(t, rec, SessionCookie)
			testutil.AssertAuthCookie(t, session, int(sessionTTL.Seconds()))
			h := withSession(s.routes(), session.Value)
			me := testutil.Do(h, "GET", "/api/auth/me", "")
			testutil.Expect(t, me, 200)
			if strings.TrimSpace(me.Body.String()) != `{"id":1,"email":"a@example.com"}` {
				t.Fatal("signed-in account mismatch")
			}
			if me.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("account must not be cached")
			}
			var sealed []byte
			err := s.db.QueryRow(`SELECT refresh_token FROM google_tokens WHERE user_id = 1`).Scan(&sealed)
			if !consent {
				if err != sql.ErrNoRows {
					t.Fatal("calendar permission not granted but token saved")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if bytes.Contains(sealed, []byte("test-refresh")) {
					t.Fatal("refresh token stored as plaintext")
				}
				plain, err := s.tokens.OpenGoogle(1, sealed)
				if err != nil || plain != "test-refresh" {
					t.Fatal("stored refresh token cannot be decrypted")
				}
			}
		})
	}
}

func TestCallbackRejectsInvalidStateWithoutExchange(t *testing.T) {
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	var calls atomic.Int32
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(500) }))
	defer token.Close()
	t.Setenv("GOOGLE_TOKEN_URL", token.URL)
	cookie, q := beginLogin(t, s)
	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
		query  url.Values
		result string
	}{
		{"mismatch", cookie, url.Values{"state": {"wrong"}, "code": {"test-code"}}, "failed"},
		{"missing cookie", nil, url.Values{"state": {q.Get("state")}, "code": {"test-code"}}, "failed"},
		{"malformed cookie", &http.Cookie{Name: oauthCookieName, Value: "bad"}, url.Values{"state": {"bad"}, "code": {"test-code"}}, "failed"},
		{"missing code", cookie, url.Values{"state": {q.Get("state")}}, "failed"},
		{"denied", cookie, url.Values{"error": {"access_denied"}}, "denied"},
		{"other error", cookie, url.Values{"error": {"server_error"}}, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := callbackRequest(s, tc.cookie, tc.query)
			assertLoginResult(t, rec, tc.result)
			for _, c := range rec.Result().Cookies() {
				if c.Name == SessionCookie {
					t.Fatal("failed callback set session")
				}
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatal("invalid callback reached token server")
	}
}

func TestCallbackRejectsUpstreamFailures(t *testing.T) {
	for _, tc := range []struct {
		name                string
		tokenStatus         int
		tokenBody, userBody string
	}{
		{"unverified email", 200, `{"access_token":"test-access"}`, `{"sub":"sub-a","email":"a@example.com","email_verified":false}`},
		{"missing identity", 200, `{"access_token":"test-access"}`, `{"email":"a@example.com","email_verified":true}`},
		{"missing access token", 200, `{}`, `{}`},
		{"token failure", 500, "private upstream detail", `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
			token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.tokenStatus)
				_, _ = w.Write([]byte(tc.tokenBody))
			}))
			defer token.Close()
			userinfo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(tc.userBody)) }))
			defer userinfo.Close()
			t.Setenv("GOOGLE_TOKEN_URL", token.URL)
			t.Setenv("GOOGLE_USERINFO_URL", userinfo.URL)
			cookie, q := beginLogin(t, s)
			rec := callbackRequest(s, cookie, url.Values{"state": {q.Get("state")}, "code": {"test-code"}})
			assertLoginResult(t, rec, "failed")
			if strings.Contains(rec.Body.String()+rec.Header().Get("Location"), "private upstream detail") {
				t.Fatal("upstream response leaked")
			}
			for _, c := range rec.Result().Cookies() {
				if c.Name == SessionCookie {
					t.Fatal("failed callback set session")
				}
			}
		})
	}
}

func TestCallbackCreatesOnlyAllowedAccounts(t *testing.T) {
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	s.allowedEmails = map[string]bool{"new@example.com": true}
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"test-access"}`))
	}))
	defer token.Close()
	var userBody string
	userinfo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(userBody)) }))
	defer userinfo.Close()
	t.Setenv("GOOGLE_TOKEN_URL", token.URL)
	t.Setenv("GOOGLE_USERINFO_URL", userinfo.URL)
	for _, tc := range []struct{ name, user, result string }{
		{"stranger", `{"sub":"sub-x","email":"x@example.com","email_verified":true}`, "failed"},
		{"allowed email", `{"sub":"sub-n","email":"New@Example.com","email_verified":true}`, "ok"},
		// sub-a exists already (newTestServer signed it in) and is not on the list.
		{"existing account", `{"sub":"sub-a","email":"a@example.com","email_verified":true}`, "ok"},
	} {
		userBody = tc.user
		cookie, q := beginLogin(t, s)
		assertLoginResult(t, callbackRequest(s, cookie, url.Values{"state": {q.Get("state")}, "code": {"test-code"}}), tc.result)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM users WHERE google_sub = 'sub-x'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("stranger account created: %d %v", n, err)
	}
}

func TestSessionsLogoutExpiryAndRenewal(t *testing.T) {
	for _, action := range []string{"logout", "expired", "renew", "fresh"} {
		t.Run(action, func(t *testing.T) {
			s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
			token := signInForTest(t, s, "sub-a", "a@example.com")
			h := withSession(s.routes(), token)
			hash := sha256.Sum256([]byte(token))
			expires := time.Now().Add(sessionTTL).UnixMilli()
			switch action {
			case "logout":
				rec := testutil.Do(h, "POST", "/api/auth/logout", "")
				testutil.Expect(t, rec, 204)
				testutil.AssertAuthCookie(t, testutil.ResponseCookie(t, rec, SessionCookie), -1)
				if rec.Header().Get("Cache-Control") != "no-store" {
					t.Fatal("logout must not be cached")
				}
			case "expired":
				expires = time.Now().Add(-time.Second).UnixMilli()
			case "renew":
				expires = time.Now().Add(10 * 24 * time.Hour).UnixMilli()
			}
			if action != "logout" {
				if _, err := s.db.Exec(`UPDATE sessions SET expires_at = ? WHERE token_hash = ?`, expires, hash[:]); err != nil {
					t.Fatal(err)
				}
			}
			rec := testutil.Do(h, "GET", "/api/auth/me", "")
			if action == "logout" || action == "expired" {
				testutil.Expect(t, rec, 401)
				var count int
				if err := s.db.QueryRow(`SELECT COUNT(*) FROM sessions WHERE token_hash = ?`, hash[:]).Scan(&count); err != nil {
					t.Fatal(err)
				}
				if count != 0 {
					t.Fatal("invalid session not deleted")
				}
			} else {
				testutil.Expect(t, rec, 200)
				var renewed int64
				if err := s.db.QueryRow(`SELECT expires_at FROM sessions WHERE token_hash = ?`, hash[:]).Scan(&renewed); err != nil {
					t.Fatal(err)
				}
				if action == "renew" {
					testutil.AssertAuthCookie(t, testutil.ResponseCookie(t, rec, SessionCookie), int(sessionTTL.Seconds()))
					if renewed < time.Now().Add(sessionTTL-time.Minute).UnixMilli() {
						t.Fatal("session not extended")
					}
				} else if renewed != expires || len(rec.Result().Cookies()) != 0 {
					t.Fatal("fresh session unnecessarily renewed")
				}
			}
		})
	}
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	rec := testutil.Do(s.routes(), "POST", "/api/auth/logout", "")
	testutil.Expect(t, rec, 204)
	testutil.AssertAuthCookie(t, testutil.ResponseCookie(t, rec, SessionCookie), -1)
}

func TestSignInRotatesSessionAndCalendarGrant(t *testing.T) {
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	previous := signInForTest(t, s, "sub-a", "a@example.com")
	tok := oauth.TokenResponse{Scope: calendarScope, RefreshToken: "test-refresh"}
	session, err := s.signIn(context.Background(), "sub-a", "updated@example.com", tok, previous)
	if err != nil {
		t.Fatal(err)
	}
	testutil.Expect(t, testutil.Do(withSession(s.routes(), previous), "GET", "/api/auth/me", ""), 401)
	rec := testutil.Do(withSession(s.routes(), session), "GET", "/api/auth/me", "")
	testutil.Expect(t, rec, 200)
	if !strings.Contains(rec.Body.String(), "updated@example.com") {
		t.Fatal("account email not updated")
	}
	var hash []byte
	sessionHash := sha256.Sum256([]byte(session))
	if err := s.db.QueryRow(`SELECT token_hash FROM sessions WHERE token_hash = ?`, sessionHash[:]).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if len(hash) != sha256.Size || bytes.Equal(hash, []byte(session)) {
		t.Fatal("session not stored as SHA-256")
	}
	var forgotten []int64
	s.forgetCalendar = func(uid int64) { forgotten = append(forgotten, uid) }
	if _, err := s.signIn(context.Background(), "sub-a", "a@example.com", oauth.TokenResponse{Scope: calendarScope}, ""); err != nil {
		t.Fatal(err)
	}
	if len(forgotten) != 1 || forgotten[0] != 1 {
		t.Fatal("sign-in retained stale calendar access token")
	}
	var sealed []byte
	if err := s.db.QueryRow(`SELECT refresh_token FROM google_tokens WHERE user_id = 1`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if plain, err := s.tokens.OpenGoogle(1, sealed); err != nil || plain != "test-refresh" {
		t.Fatal("missing replacement refresh token erased existing grant")
	}
	if _, err := s.tokens.OpenGoogle(2, sealed); err == nil {
		t.Fatal("ciphertext accepted for another account")
	}
	if _, err := s.signIn(context.Background(), "sub-a", "a@example.com", oauth.TokenResponse{Scope: "openid email"}, ""); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM google_tokens`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("declining calendar consent retained grant")
	}
}

func TestSessionRenewalStopsAtMaxAge(t *testing.T) {
	s, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	token := signInForTest(t, s, "sub-b", "b@example.com")
	hash := sha256.Sum256([]byte(token))
	now := shared.NowMillis()
	day := (24 * time.Hour).Milliseconds()
	// Created 89 days ago, 1 day left: renewal may only reach the 90-day cap.
	if _, err := s.db.Exec(`UPDATE sessions SET created_at = ?, expires_at = ? WHERE token_hash = ?`, now-89*day, now+day, hash[:]); err != nil {
		t.Fatal(err)
	}
	b := withSession(s.routes(), token)
	testutil.Expect(t, testutil.Do(b, "GET", "/api/auth/me", ""), 200)
	var expires int64
	if err := s.db.QueryRow(`SELECT expires_at FROM sessions WHERE token_hash = ?`, hash[:]).Scan(&expires); err != nil {
		t.Fatal(err)
	}
	if expires > now+day+time.Minute.Milliseconds() {
		t.Fatalf("session renewed past max age: %d days left", (expires-now)/day)
	}
	// Past the cap the session is gone.
	if _, err := s.db.Exec(`UPDATE sessions SET expires_at = ? WHERE token_hash = ?`, now-1, hash[:]); err != nil {
		t.Fatal(err)
	}
	testutil.Expect(t, testutil.Do(b, "GET", "/api/auth/me", ""), 401)
	testutil.Expect(t, testutil.Do(h, "GET", "/api/auth/me", ""), 200)
}

func TestLogoutAllEndsOnlyThisAccountsSessions(t *testing.T) {
	s, a := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	a2 := withSession(s.routes(), signInForTest(t, s, "sub-a", "a@example.com"))
	b := withSession(s.routes(), signInForTest(t, s, "sub-b", "b@example.com"))
	rec := testutil.Do(a, "POST", "/api/auth/logout-all", "")
	testutil.Expect(t, rec, 204)
	testutil.AssertAuthCookie(t, testutil.ResponseCookie(t, rec, SessionCookie), -1)
	testutil.Expect(t, testutil.Do(a, "GET", "/api/auth/me", ""), 401)
	testutil.Expect(t, testutil.Do(a2, "GET", "/api/auth/me", ""), 401)
	testutil.Expect(t, testutil.Do(b, "GET", "/api/auth/me", ""), 200)
}
