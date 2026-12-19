// Package testutil holds the request helpers the server packages' tests share. Only tests import it.
package testutil

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"dashboard/internal/oauth"
)

// userHeader carries the account's uid from AsUser to Authed.
const userHeader = "X-Test-User"

// AddUser stores an account as the former Google sign-in did and returns its uid.
func AddUser(t *testing.T, db *sql.DB, sub, email string) int64 {
	t.Helper()
	var uid int64
	if err := db.QueryRow(`INSERT INTO users (google_sub, email, created_at) VALUES (?, ?, 0) RETURNING id`, sub, email).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	return uid
}

// OAuth is the test Google client (id "cid", secret "csecret", calendar callback
// https://dash.test/api/calendar/callback) and a token key of 32 bytes 0x07, loaded as the server loads them.
func OAuth(t *testing.T) (*oauth.Google, oauth.Sealer) {
	t.Helper()
	t.Setenv("GOOGLE_CLIENT_ID", "cid")
	t.Setenv("GOOGLE_CLIENT_SECRET", "csecret")
	t.Setenv("GOOGLE_REDIRECT_URL", "https://dash.test"+oauth.CalendarCallbackPath)
	t.Setenv("DASHBOARD_TOKEN_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x07}, 32)))
	google, tokens, err := oauth.Load()
	if err != nil {
		t.Fatal(err)
	}
	return google, tokens
}

// Authed stands in for auth.Server.Authed in a feature package's tests: like it, it marks the
// response no-store, then passes the uid AsUser set to h and answers 403 without one.
func Authed(h func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		uid, err := strconv.ParseInt(r.Header.Get(userHeader), 10, 64)
		if err != nil {
			http.Error(w, "tailnet login not allowed", http.StatusForbidden)
			return
		}
		h(w, r, uid)
	}
}

// AsUser sends every request to h as account uid, for routes wrapped with Authed.
func AsUser(h http.Handler, uid int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(userHeader) == "" {
			r.Header.Set(userHeader, strconv.FormatInt(uid, 10))
		}
		h.ServeHTTP(w, r)
	})
}

// Do sends one request to h as the browser's own fetch would.
func Do(h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	// What a browser sends with its own fetch; writes need it.
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func Expect(t *testing.T, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, status, rec.Body.String())
	}
}

// Body sends one request, checks its status and returns the trimmed response body.
func Body(t *testing.T, h http.Handler, method, target, in string, status int) string {
	t.Helper()
	rec := Do(h, method, target, in)
	Expect(t, rec, status)
	return strings.TrimSpace(rec.Body.String())
}

// ResponseCookie returns the cookie name the response sets.
func ResponseCookie(t *testing.T, rec *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	t.Fatalf("missing %s cookie", name)
	return nil
}

// AssertAuthCookie checks the attributes of an OAuth state cookie.
func AssertAuthCookie(t *testing.T, cookie *http.Cookie, maxAge int) {
	t.Helper()
	if cookie.Path != "/" || !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Domain != "" || cookie.MaxAge != maxAge {
		t.Fatal("incorrect authentication cookie attributes")
	}
}
