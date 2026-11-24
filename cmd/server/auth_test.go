package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dashboard/internal/shared"
	"dashboard/internal/testutil"
)

func responseCookie(t *testing.T, rec *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	t.Fatalf("missing %s cookie", name)
	return nil
}

func assertAuthCookie(t *testing.T, cookie *http.Cookie, maxAge int) {
	t.Helper()
	if cookie.Path != "/" || !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Domain != "" || cookie.MaxAge != maxAge {
		t.Fatal("incorrect authentication cookie attributes")
	}
}

func beginLogin(t *testing.T, s *server) (*http.Cookie, url.Values) {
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
	return responseCookie(t, rec, oauthCookieName), u.Query()
}

func callbackRequest(s *server, cookie *http.Cookie, query url.Values) *httptest.ResponseRecorder {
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
	assertAuthCookie(t, responseCookie(t, rec, oauthCookieName), -1)
}

func TestLoginPKCEAndCookie(t *testing.T) {
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	t.Setenv("GOOGLE_AUTH_URL", "https://accounts.test/auth")
	cookie, q := beginLogin(t, s)
	assertAuthCookie(t, cookie, 600)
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
				shared.WriteJSON(w, 200, googleTokenResponse{AccessToken: "test-access", RefreshToken: "test-refresh", ExpiresIn: 3600, Scope: scope})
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
			session := responseCookie(t, rec, sessionCookieName)
			assertAuthCookie(t, session, int(sessionTTL.Seconds()))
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
				testutil.Expect(t, getCalendar(h, ""), 403)
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if bytes.Contains(sealed, []byte("test-refresh")) {
					t.Fatal("refresh token stored as plaintext")
				}
				plain, err := s.auth.open(1, sealed)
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
				if c.Name == sessionCookieName {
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
				if c.Name == sessionCookieName {
					t.Fatal("failed callback set session")
				}
			}
		})
	}
}

func TestCallbackCreatesOnlyAllowedAccounts(t *testing.T) {
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	s.auth.allowedEmails = map[string]bool{"new@example.com": true}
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
				assertAuthCookie(t, responseCookie(t, rec, sessionCookieName), -1)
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
					assertAuthCookie(t, responseCookie(t, rec, sessionCookieName), int(sessionTTL.Seconds()))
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
	assertAuthCookie(t, responseCookie(t, rec, sessionCookieName), -1)
}

func TestAccountRoutesRequireSession(t *testing.T) {
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	for _, path := range []string{"/api/todos", "/api/links", "/api/memo/sections", "/api/timetable", "/api/timetable/2026-2", "/api/timetable-settings", "/api/calendar/events", "/api/auth/me"} {
		t.Run(path, func(t *testing.T) { testutil.Expect(t, testutil.Do(s.routes(), "GET", path, ""), 401) })
	}
	for _, tc := range []struct{ method, path string }{{"POST", "/api/todos"}, {"PATCH", "/api/todos/1"}, {"DELETE", "/api/todos/1"}, {"PUT", "/api/links"}, {"POST", "/api/memo/sections"}, {"PATCH", "/api/memo/sections/1"}, {"DELETE", "/api/memo/sections/1"}, {"PUT", "/api/timetable/2026-2"}, {"PUT", "/api/timetable-settings"}} {
		testutil.Expect(t, testutil.Do(s.routes(), tc.method, tc.path, `{}`), 401)
	}
	// Public resources still reach their own validators without a session.
	testutil.Expect(t, testutil.Do(s.routes(), "GET", "/api/meals?dorm=invalid", ""), 400)
	testutil.Expect(t, testutil.Do(s.routes(), "GET", "/api/layout", ""), 410)
}

func TestSignInRotatesSessionAndCalendarGrant(t *testing.T) {
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	previous := signInForTest(t, s, "sub-a", "a@example.com")
	tok := googleTokenResponse{Scope: calendarScope, RefreshToken: "test-refresh"}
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
	s.tokens.put(1, "cached-access", time.Now().Add(time.Hour))
	if _, err := s.signIn(context.Background(), "sub-a", "a@example.com", googleTokenResponse{Scope: calendarScope}, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.tokens.get(1); ok {
		t.Fatal("sign-in retained stale access token")
	}
	var sealed []byte
	if err := s.db.QueryRow(`SELECT refresh_token FROM google_tokens WHERE user_id = 1`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if plain, err := s.auth.open(1, sealed); err != nil || plain != "test-refresh" {
		t.Fatal("missing replacement refresh token erased existing grant")
	}
	if _, err := s.auth.open(2, sealed); err == nil {
		t.Fatal("ciphertext accepted for another account")
	}
	if _, err := s.signIn(context.Background(), "sub-a", "a@example.com", googleTokenResponse{Scope: "openid email"}, ""); err != nil {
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

func TestAccountResourceIsolation(t *testing.T) {
	s, a := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	testutil.Expect(t, testutil.Do(a, "POST", "/api/todos", `{"title":"a todo"}`), 201)
	testutil.Expect(t, testutil.Do(a, "PUT", "/api/links", `[{"title":"a link","url":"https://example.com/a"}]`), 204)
	testutil.Expect(t, testutil.Do(a, "POST", "/api/memo/sections", `{"name":"a memo"}`), 201)
	testutil.Expect(t, testutil.Do(a, "PUT", "/api/timetable/2026-2", `[{"course":"a course","day":1,"start":"09:00","end":"10:00","room":"","professor":""}]`), 204)
	b := withSession(s.routes(), signInForTest(t, s, "sub-b", "b@example.com"))
	for _, path := range []string{"/api/todos", "/api/links", "/api/memo/sections", "/api/timetable", "/api/timetable/2026-2"} {
		rec := testutil.Do(b, "GET", path, "")
		testutil.Expect(t, rec, 200)
		if strings.TrimSpace(rec.Body.String()) != "[]" {
			t.Fatalf("account data leaked at %s", path)
		}
	}
	for _, tc := range []struct{ method, path, body string }{
		{"PATCH", "/api/todos/1", `{"done":true}`}, {"DELETE", "/api/todos/1", ""},
		{"PATCH", "/api/memo/sections/1", `{"body":"overwritten"}`}, {"DELETE", "/api/memo/sections/1", ""},
	} {
		testutil.Expect(t, testutil.Do(b, tc.method, tc.path, tc.body), 404)
	}
	testutil.Expect(t, testutil.Do(b, "PUT", "/api/links", `[{"title":"b link","url":"https://example.com/b"}]`), 204)
	testutil.Expect(t, testutil.Do(b, "PUT", "/api/timetable/2026-2", `[]`), 204)
	testutil.Expect(t, testutil.Do(b, "POST", "/api/memo/sections", `{"name":"b memo"}`), 201)
	for path, marker := range map[string]string{"/api/todos": "a todo", "/api/links": "a link", "/api/memo/sections": "a memo", "/api/timetable/2026-2": "a course"} {
		rec := testutil.Do(a, "GET", path, "")
		testutil.Expect(t, rec, 200)
		if !strings.Contains(rec.Body.String(), marker) {
			t.Fatalf("account A changed at %s", path)
		}
	}
	var sections []MemoSection
	rec := testutil.Do(b, "GET", "/api/memo/sections", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &sections); err != nil {
		t.Fatal(err)
	}
	if len(sections) != 1 || sections[0].Position != 0 {
		t.Fatal("memo positions are not account scoped")
	}
}

// This is the pre-account schema, retained independently of the embedded schema.
const legacyAccountSchema = `
CREATE TABLE IF NOT EXISTS todos (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  title TEXT NOT NULL,
  done INTEGER NOT NULL DEFAULT 0 CHECK (done IN (0, 1))
) STRICT;
CREATE TABLE IF NOT EXISTS links (
  position INTEGER PRIMARY KEY,
  title TEXT NOT NULL,
  url TEXT NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS memo_sections (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL,
  body TEXT NOT NULL DEFAULT '',
  position INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS timetable_entries (
  id INTEGER PRIMARY KEY,
  semester TEXT NOT NULL,
  course TEXT NOT NULL,
  day INTEGER NOT NULL CHECK (day BETWEEN 1 AND 7),
  start_time TEXT NOT NULL,
  end_time TEXT NOT NULL,
  room TEXT NOT NULL DEFAULT '',
  professor TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX IF NOT EXISTS timetable_entries_semester ON timetable_entries (semester);
`

func TestLegacyMigrationRemainsUnownedAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(legacyAccountSchema + `
INSERT INTO todos (title) VALUES ('deleted'), ('legacy todo');
DELETE FROM todos WHERE id = 1;
INSERT INTO links (position, title, url) VALUES (0, 'legacy link', 'https://example.com');
INSERT INTO memo_sections (name, body, position, updated_at) VALUES ('legacy memo', 'legacy body', 0, 1);
INSERT INTO timetable_entries (semester, course, day, start_time, end_time) VALUES ('2026-2', 'legacy course', 1, '09:00', '10:00');
CREATE TABLE layout (value TEXT);
INSERT INTO layout VALUES ('untouched');
`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for reopen := range 2 {
		s, a := newTestServer(t, path)
		b := withSession(s.routes(), signInForTest(t, s, "sub-b", "b@example.com"))
		for resource, marker := range map[string]string{"/api/todos": "legacy todo", "/api/links": "legacy link", "/api/memo/sections": "legacy memo", "/api/timetable/2026-2": "legacy course"} {
			for _, h := range []http.Handler{a, b} {
				rec := testutil.Do(h, "GET", resource, "")
				testutil.Expect(t, rec, 200)
				if strings.Contains(rec.Body.String(), marker) {
					t.Fatalf("legacy resource visible to account: %s", resource)
				}
			}
		}
		for _, table := range []string{"todos", "links", "memo_sections", "timetable_entries"} {
			var count int
			if err := s.db.QueryRow("SELECT COUNT(*) FROM " + table + " WHERE user_id IS NULL").Scan(&count); err != nil || count != 1 {
				t.Fatalf("legacy rows in %s: count=%d err=%v", table, count, err)
			}
		}
		if reopen == 0 {
			rec := testutil.Do(a, "POST", "/api/todos", `{"title":"new todo"}`)
			testutil.Expect(t, rec, 201)
			var todo Todo
			if err := json.Unmarshal(rec.Body.Bytes(), &todo); err != nil {
				t.Fatal(err)
			}
			if todo.ID != 3 {
				t.Fatal("autoincrement sequence not preserved")
			}
		}
		var layout string
		if err := s.db.QueryRow(`SELECT value FROM layout`).Scan(&layout); err != nil || layout != "untouched" {
			t.Fatal("legacy layout was changed")
		}
		var count int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name IN ('links_legacy', 'timetable_entries_semester')`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatal("obsolete migration objects retained")
		}
		if err := s.db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLoadAuthConfig(t *testing.T) {
	for _, key := range []string{"GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "GOOGLE_REDIRECT_URL", "DASHBOARD_TOKEN_KEY"} {
		t.Setenv(key, "")
	}
	if _, err := loadAuthConfig(); err == nil || err.Error() != "missing GOOGLE_CLIENT_ID, GOOGLE_CLIENT_SECRET, GOOGLE_REDIRECT_URL, DASHBOARD_TOKEN_KEY" {
		t.Fatal("missing config not reported by name")
	}
	t.Setenv("GOOGLE_CLIENT_ID", "cid")
	t.Setenv("GOOGLE_CLIENT_SECRET", "csecret")
	t.Setenv("GOOGLE_REDIRECT_URL", "https://dash.test/api/auth/callback")
	t.Setenv("DASHBOARD_TOKEN_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if _, err := loadAuthConfig(); err != nil {
		t.Fatal(err)
	}
	for _, redirect := range []string{"http://dash.test/api/auth/callback", "https:///api/auth/callback", "https://dash.test/wrong", "https://user:secret@dash.test/api/auth/callback"} {
		t.Run("invalid redirect", func(t *testing.T) {
			t.Setenv("GOOGLE_REDIRECT_URL", redirect)
			if _, err := loadAuthConfig(); err == nil || strings.Contains(err.Error(), redirect) {
				t.Fatal("invalid redirect accepted or disclosed")
			}
		})
	}
	for _, key := range []string{"not-base64", base64.StdEncoding.EncodeToString(make([]byte, 31)), base64.StdEncoding.EncodeToString(make([]byte, 33))} {
		t.Run("invalid key", func(t *testing.T) {
			t.Setenv("DASHBOARD_TOKEN_KEY", key)
			if _, err := loadAuthConfig(); err == nil || err.Error() != "DASHBOARD_TOKEN_KEY must be base64 of 32 random bytes" {
				t.Fatal("invalid key accepted or disclosed")
			}
		})
	}
}
