package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dashboard/internal/shared"
	"dashboard/internal/testutil"
)

const gmailTestRedirect = "https://dash.test/api/mail/gmail/callback"

// fakeGoogle serves the token, userinfo and Gmail API endpoints a Gmail connection uses.
type fakeGoogle struct {
	exchanges atomic.Int32
	refreshes atomic.Int32
	// codeScope is the scope list the authorization code exchange grants.
	codeScope string
	// userinfo is the JSON body of the userinfo endpoint.
	userinfo atomic.Value
	// refresh answers refresh_token grants; nil returns access token "t".
	refresh http.HandlerFunc
	gmail   http.HandlerFunc
}

func (f *fakeGoogle) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	if r.Method != http.MethodPost || r.PostForm.Get("client_id") != "cid" || r.PostForm.Get("client_secret") != "csecret" {
		http.Error(w, "bad token request", 400)
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		f.exchanges.Add(1)
		if r.PostForm.Get("code") != "auth-code" || r.PostForm.Get("redirect_uri") != gmailTestRedirect || r.PostForm.Get("code_verifier") == "" {
			http.Error(w, "bad token request", 400)
			return
		}
		shared.WriteJSON(w, 200, googleTokenResponse{AccessToken: "g-access", ExpiresIn: 3600, RefreshToken: "g-refresh", Scope: f.codeScope})
	case "refresh_token":
		f.refreshes.Add(1)
		if f.refresh != nil {
			f.refresh(w, r)
			return
		}
		shared.WriteJSON(w, 200, googleTokenResponse{AccessToken: "t", ExpiresIn: 3600})
	default:
		http.Error(w, "bad token request", 400)
	}
}

// gmailTestServer returns a server wired to f and a handler signed in as sub-a (uid).
func gmailTestServer(t *testing.T, f *fakeGoogle) (*server, http.Handler, int64) {
	t.Helper()
	if f.codeScope == "" {
		f.codeScope = "openid email " + gmailReadonlyScope
	}
	if f.userinfo.Load() == nil {
		f.userinfo.Store(`{"sub":"1234567890","email":"school@example.edu","email_verified":true}`)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", f.token)
	mux.HandleFunc("GET /userinfo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer g-access" {
			http.Error(w, "invalid authorization", 401)
			return
		}
		_, _ = w.Write([]byte(f.userinfo.Load().(string)))
	})
	mux.HandleFunc("/gmail/", func(w http.ResponseWriter, r *http.Request) {
		if f.gmail == nil {
			http.NotFound(w, r)
			return
		}
		r.URL.Path = strings.TrimPrefix(r.URL.Path, "/gmail")
		f.gmail(w, r)
	})
	upstream := httptest.NewServer(mux)
	t.Cleanup(upstream.Close)
	t.Setenv("GOOGLE_AUTH_URL", "https://accounts.test/auth")
	t.Setenv("GOOGLE_TOKEN_URL", upstream.URL+"/token")
	t.Setenv("GOOGLE_USERINFO_URL", upstream.URL+"/userinfo")
	t.Setenv("GOOGLE_GMAIL_BASE_URL", upstream.URL+"/gmail")
	s, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	var uid int64
	if err := s.db.QueryRow(`SELECT id FROM users WHERE google_sub = 'sub-a'`).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	return s, h, uid
}

func insertGmailToken(t *testing.T, s *server, uid int64, sub, email, refresh string) {
	t.Helper()
	if err := s.saveGmailToken(t.Context(), uid, sub, email, refresh); err != nil {
		t.Fatal(err)
	}
}

func gmailTokenCount(t *testing.T, s *server) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM gmail_tokens`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// storedGmailToken returns the email and decrypted refresh token of one row.
func storedGmailToken(t *testing.T, s *server, uid int64, sub string) (string, string) {
	t.Helper()
	var email string
	var sealed []byte
	if err := s.db.QueryRow(`SELECT email, refresh_token FROM gmail_tokens WHERE user_id = ? AND google_sub = ?`, uid, sub).Scan(&email, &sealed); err != nil {
		t.Fatal(err)
	}
	plain, err := s.auth.openGmail(uid, sub, sealed)
	if err != nil {
		t.Fatal("stored token not readable with AAD gmail_tokens:<uid>:<sub>")
	}
	return email, plain
}

func beginGmailConnect(t *testing.T, h http.Handler) (*http.Cookie, url.Values) {
	t.Helper()
	rec := testutil.Do(h, "GET", "/api/mail/gmail/connect", "")
	testutil.Expect(t, rec, 303)
	u, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return responseCookie(t, rec, gmailOAuthCookieName), u.Query()
}

func gmailCallback(h http.Handler, cookie *http.Cookie, query url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/api/mail/gmail/callback?"+query.Encode(), nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func assertGmailResult(t *testing.T, rec *httptest.ResponseRecorder, result string) {
	t.Helper()
	assertProviderMailResult(t, rec, "gmail", gmailOAuthCookieName, result)
}

// connectGmail runs connect and a successful-looking callback, returning the callback answer.
func connectGmail(t *testing.T, h http.Handler) *httptest.ResponseRecorder {
	t.Helper()
	cookie, q := beginGmailConnect(t, h)
	return gmailCallback(h, cookie, url.Values{"code": {"auth-code"}, "state": {q.Get("state")}})
}

func TestGmailConnectPKCEAndCookie(t *testing.T) {
	_, h, _ := gmailTestServer(t, &fakeGoogle{})
	rec := testutil.Do(h, "GET", "/api/mail/gmail/connect", "")
	testutil.Expect(t, rec, 303)
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("connect must not be cached")
	}
	u, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "accounts.test" || u.Path != "/auth" {
		t.Fatalf("authorize URL = %s", u.Redacted())
	}
	q := u.Query()
	cookie := responseCookie(t, rec, gmailOAuthCookieName)
	assertAuthCookie(t, cookie, int(oauthTTL.Seconds()))
	state, verifier, ok := strings.Cut(cookie.Value, ".")
	if !ok || q.Get("state") != state {
		t.Fatal("state not bound to cookie")
	}
	sum := sha256.Sum256([]byte(verifier))
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(sum[:]) {
		t.Fatal("PKCE challenge is not S256 of the verifier")
	}
	for key, want := range map[string]string{
		"client_id": "cid", "redirect_uri": gmailTestRedirect, "response_type": "code",
		"scope": "openid email https://www.googleapis.com/auth/gmail.readonly", "access_type": "offline", "prompt": "select_account consent",
	} {
		if q.Get(key) != want {
			t.Fatalf("%s = %q, want %q", key, q.Get(key), want)
		}
	}
	if q.Has("include_granted_scopes") {
		t.Fatal("login grants must not be merged into the Gmail grant")
	}
}

func TestGmailCallbackStoresOtherGoogleAccount(t *testing.T) {
	f := &fakeGoogle{}
	s, h, uid := gmailTestServer(t, f)
	if s.auth.allowedEmails["school@example.edu"] {
		t.Fatal("test account must not be allow-listed")
	}
	assertGmailResult(t, connectGmail(t, h), "ok")
	if f.exchanges.Load() != 1 {
		t.Fatal("code not exchanged once")
	}
	email, refresh := storedGmailToken(t, s, uid, "1234567890")
	if email != "school@example.edu" || refresh != "g-refresh" {
		t.Fatal("wrong Gmail grant stored")
	}
	if token, ok := s.gmailTokens.get(gmailKey{uid, "1234567890"}); !ok || token != "g-access" {
		t.Fatal("access token not cached")
	}
	var users, googleTokens int
	var loginEmail string
	if err := s.db.QueryRow(`SELECT COUNT(*), MAX(email) FROM users`).Scan(&users, &loginEmail); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM google_tokens`).Scan(&googleTokens); err != nil {
		t.Fatal(err)
	}
	if users != 1 || loginEmail != "a@example.com" || googleTokens != 0 {
		t.Fatal("Gmail connection changed the login account")
	}
}

func TestGmailCallbackFailures(t *testing.T) {
	f := &fakeGoogle{}
	s, h, _ := gmailTestServer(t, f)
	cookie, q := beginGmailConnect(t, h)
	assertGmailResult(t, gmailCallback(h, cookie, url.Values{"code": {"auth-code"}, "state": {"wrong-" + q.Get("state")}}), "failed")
	assertGmailResult(t, gmailCallback(h, nil, url.Values{"code": {"auth-code"}, "state": {q.Get("state")}}), "failed")
	// No session: redirect, not 401.
	assertGmailResult(t, gmailCallback(s.routes(), cookie, url.Values{"code": {"auth-code"}, "state": {q.Get("state")}}), "failed")
	assertGmailResult(t, gmailCallback(h, cookie, url.Values{"error": {"access_denied"}, "state": {q.Get("state")}}), "denied")
	assertGmailResult(t, gmailCallback(h, cookie, url.Values{"error": {"server_error"}, "state": {q.Get("state")}}), "failed")
	if f.exchanges.Load() != 0 {
		t.Fatal("token exchanged for a rejected callback")
	}
	if gmailTokenCount(t, s) != 0 {
		t.Fatal("token stored for a rejected callback")
	}
}

func TestGmailCallbackRejectsBadGrants(t *testing.T) {
	for name, f := range map[string]*fakeGoogle{
		"missing gmail scope": {codeScope: "openid email " + calendarScope},
		// The old metadata-only scope is no longer enough for a new connection.
		"metadata scope only": {codeScope: "openid email https://www.googleapis.com/auth/gmail.metadata"},
		"unverified email":    {},
		"non-numeric sub":     {},
	} {
		t.Run(name, func(t *testing.T) {
			switch name {
			case "unverified email":
				f.userinfo.Store(`{"sub":"1234567890","email":"school@example.edu","email_verified":false}`)
			case "non-numeric sub":
				f.userinfo.Store(`{"sub":"../x","email":"school@example.edu","email_verified":true}`)
			}
			s, h, _ := gmailTestServer(t, f)
			assertGmailResult(t, connectGmail(t, h), "failed")
			if gmailTokenCount(t, s) != 0 {
				t.Fatal("rejected grant stored")
			}
		})
	}
}

func TestGmailCallbackAccountLimitAndReconnect(t *testing.T) {
	f := &fakeGoogle{}
	s, h, uid := gmailTestServer(t, f)
	for i := 1; i <= gmailAccountLimit; i++ {
		insertGmailToken(t, s, uid, strconv.Itoa(i), "m"+strconv.Itoa(i)+"@example.com", "old")
	}
	if _, err := s.db.Exec(`UPDATE gmail_tokens SET created_at = 1 WHERE google_sub = '3'`); err != nil {
		t.Fatal(err)
	}
	assertGmailResult(t, connectGmail(t, h), "failed")
	if gmailTokenCount(t, s) != gmailAccountLimit {
		t.Fatal("sixth Gmail stored")
	}
	// Reconnecting an already connected Gmail replaces its token even at the limit.
	f.userinfo.Store(`{"sub":"3","email":"renamed@example.com","email_verified":true}`)
	assertGmailResult(t, connectGmail(t, h), "ok")
	if email, refresh := storedGmailToken(t, s, uid, "3"); email != "renamed@example.com" || refresh != "g-refresh" {
		t.Fatal("reconnect did not replace the token")
	}
	var created int64
	if err := s.db.QueryRow(`SELECT created_at FROM gmail_tokens WHERE google_sub = '3'`).Scan(&created); err != nil {
		t.Fatal(err)
	}
	if created != 1 || gmailTokenCount(t, s) != gmailAccountLimit {
		t.Fatal("reconnect must keep the row and its connection order")
	}
}

func TestGmailListOrder(t *testing.T) {
	s, h, uid := gmailTestServer(t, &fakeGoogle{})
	rec := testutil.Do(h, "GET", "/api/mail/gmail", "")
	testutil.Expect(t, rec, 200)
	if strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("empty list = %q", rec.Body.String())
	}
	insertGmailToken(t, s, uid, "222", "first@example.com", "r")
	insertGmailToken(t, s, uid, "111", "second@example.com", "r")
	if _, err := s.db.Exec(`UPDATE gmail_tokens SET created_at = CASE google_sub WHEN '222' THEN 1 ELSE 2 END`); err != nil {
		t.Fatal(err)
	}
	rec = testutil.Do(h, "GET", "/api/mail/gmail", "")
	testutil.Expect(t, rec, 200)
	var accounts []GmailAccount
	if err := json.Unmarshal(rec.Body.Bytes(), &accounts); err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 2 || accounts[0] != (GmailAccount{"222", "first@example.com"}) || accounts[1] != (GmailAccount{"111", "second@example.com"}) {
		t.Fatalf("accounts = %+v", accounts)
	}
	testutil.Expect(t, testutil.Do(s.routes(), "GET", "/api/mail/gmail", ""), 401)
}

func TestGmailInboxSuccess(t *testing.T) {
	f := &fakeGoogle{gmail: func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer t" {
			http.Error(w, "missing bearer token", 401)
			return
		}
		switch r.URL.Path {
		case "/users/me/labels/INBOX":
			_, _ = w.Write([]byte(`{"messagesUnread":7}`))
		case "/users/me/messages":
			if r.URL.Query().Get("labelIds") != "INBOX" || r.URL.Query().Get("maxResults") != "20" {
				http.Error(w, "list query mismatch", 400)
				return
			}
			_, _ = w.Write([]byte(`{"messages":[{"id":"aaa1"},{"id":"bbb2"}]}`))
		case "/users/me/messages/aaa1":
			if r.URL.Query().Get("format") != "metadata" || len(r.URL.Query()["metadataHeaders"]) != 2 {
				http.Error(w, "metadata query mismatch", 400)
				return
			}
			_, _ = w.Write([]byte(`{"id":"aaa1","labelIds":["INBOX","UNREAD"],"internalDate":"1700000000000","snippet":"Tom &amp; Jerry&#39;s   \n plan &lt;b&gt;","payload":{"headers":[{"name":"From","value":"Kim <kim@example.com>"},{"name":"Subject","value":"Hello"}]}}`))
		case "/users/me/messages/bbb2":
			_, _ = w.Write([]byte(`{"id":"bbb2","labelIds":["INBOX"],"payload":{"headers":[{"name":"From","value":"lee@example.com"},{"name":"Subject","value":"=?UTF-8?B?7JWI64WV?="}]}}`))
		default:
			http.NotFound(w, r)
		}
	}}
	s, h, uid := gmailTestServer(t, f)
	insertGmailToken(t, s, uid, "42", "a+b@example.com", "r1")
	rec := testutil.Do(h, http.MethodGet, "/api/mail/gmail/42/inbox", "")
	testutil.Expect(t, rec, http.StatusOK)
	var box MailBox
	if err := json.Unmarshal(rec.Body.Bytes(), &box); err != nil {
		t.Fatal(err)
	}
	if box.Unread == nil || *box.Unread != 7 || len(box.Messages) != 2 {
		t.Fatalf("box = %+v", box)
	}
	a, b := box.Messages[0], box.Messages[1]
	if a.ID != "aaa1" || a.From != "Kim" || a.FromAddress != "kim@example.com" || a.Subject != "Hello" || a.Preview != "Tom & Jerry's plan <b>" || !a.Unread || a.Date == nil || *a.Date != "2023-11-14T22:13:20Z" {
		t.Fatalf("first = %+v", a)
	}
	if a.URL != "https://mail.google.com/mail/?authuser=a%2Bb%40example.com#all/aaa1" {
		t.Fatalf("url = %q", a.URL)
	}
	// No snippet (a gmail.metadata grant) reads as an empty preview.
	if b.ID != "bbb2" || b.From != "lee@example.com" || b.FromAddress != "lee@example.com" || b.Subject != "안녕" || b.Preview != "" || b.Unread || b.Date != nil {
		t.Fatalf("second = %+v", b)
	}
	testutil.Expect(t, testutil.Do(h, http.MethodGet, "/api/mail/gmail/42/inbox", ""), http.StatusOK)
	if f.refreshes.Load() != 1 {
		t.Fatal("access token not cached between requests")
	}
}

func TestGmailInboxBadAndUnknownID(t *testing.T) {
	_, h, _ := gmailTestServer(t, &fakeGoogle{})
	testutil.Expect(t, testutil.Do(h, "GET", "/api/mail/gmail/abc/inbox", ""), 400)
	rec := testutil.Do(h, "GET", "/api/mail/gmail/777/inbox", "")
	testutil.Expect(t, rec, 404)
	if !strings.Contains(rec.Body.String(), gmailNotFound) {
		t.Fatalf("body = %q", rec.Body.String())
	}
	testutil.Expect(t, testutil.Do(h, "DELETE", "/api/mail/gmail/abc", ""), 400)
}

func TestGmailInboxInvalidGrantDeletesRow(t *testing.T) {
	f := &fakeGoogle{refresh: func(w http.ResponseWriter, r *http.Request) {
		shared.WriteJSON(w, 400, map[string]string{"error": "invalid_grant"})
	}}
	s, h, uid := gmailTestServer(t, f)
	insertGmailToken(t, s, uid, "42", "a@example.com", "r1")
	rec := testutil.Do(h, "GET", "/api/mail/gmail/42/inbox", "")
	testutil.Expect(t, rec, 403)
	if !strings.Contains(rec.Body.String(), mailNotConnected) {
		t.Fatalf("body = %q", rec.Body.String())
	}
	if gmailTokenCount(t, s) != 0 {
		t.Fatal("revoked grant kept")
	}
}

func TestGmailInboxUnreadableTokenDeletesRow(t *testing.T) {
	f := &fakeGoogle{}
	s, h, uid := gmailTestServer(t, f)
	if _, err := s.db.Exec(`INSERT INTO gmail_tokens (user_id, google_sub, email, refresh_token, created_at, updated_at) VALUES (?, '42', 'a@example.com', ?, 1, 1)`, uid, []byte("not a ciphertext")); err != nil {
		t.Fatal(err)
	}
	testutil.Expect(t, testutil.Do(h, "GET", "/api/mail/gmail/42/inbox", ""), 403)
	if gmailTokenCount(t, s) != 0 || f.refreshes.Load() != 0 {
		t.Fatal("unreadable grant kept or sent upstream")
	}
}

func TestGmailInsufficientScopeKeepsRow(t *testing.T) {
	f := &fakeGoogle{gmail: func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":403,"status":"PERMISSION_DENIED","errors":[{"reason":"insufficientPermissions"}]}}`))
	}}
	s, h, uid := gmailTestServer(t, f)
	insertGmailToken(t, s, uid, "42", "a@example.com", "r1")
	rec := testutil.Do(h, "GET", "/api/mail/gmail/42/inbox", "")
	testutil.Expect(t, rec, http.StatusForbidden)
	if !strings.Contains(rec.Body.String(), mailNotConnected) {
		t.Fatalf("body = %q", rec.Body.String())
	}
	if gmailTokenCount(t, s) != 1 {
		t.Fatal("insufficient scope removed the stored grant")
	}
}

func TestGmailInboxUpstreamFailure(t *testing.T) {
	for name, f := range map[string]*fakeGoogle{
		"status": {gmail: func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "private upstream detail", http.StatusInternalServerError)
		}},
		"bad id": {gmail: func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/users/me/labels/INBOX" {
				_, _ = w.Write([]byte(`{"messagesUnread":0}`))
				return
			}
			_, _ = w.Write([]byte(`{"messages":[{"id":"../x"}]}`))
		}},
		"refresh": {refresh: func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "private upstream detail", http.StatusInternalServerError)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			s, h, uid := gmailTestServer(t, f)
			insertGmailToken(t, s, uid, "42", "a@example.com", "r1")
			rec := testutil.Do(h, "GET", "/api/mail/gmail/42/inbox", "")
			if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "private upstream detail") {
				t.Fatalf("status = %d body = %q", rec.Code, rec.Body.String())
			}
			if gmailTokenCount(t, s) != 1 {
				t.Fatal("upstream failure removed the stored grant")
			}
		})
	}
}

func TestGmailInboxUnauthorizedDropsCachedToken(t *testing.T) {
	f := &fakeGoogle{gmail: func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "expired", http.StatusUnauthorized)
	}}
	s, h, uid := gmailTestServer(t, f)
	insertGmailToken(t, s, uid, "42", "a@example.com", "r1")
	testutil.Expect(t, testutil.Do(h, "GET", "/api/mail/gmail/42/inbox", ""), http.StatusBadGateway)
	if _, ok := s.gmailTokens.get(gmailKey{uid, "42"}); ok {
		t.Fatal("rejected access token kept")
	}
}

func TestGmailDisconnect(t *testing.T) {
	s, h, uid := gmailTestServer(t, &fakeGoogle{})
	insertGmailToken(t, s, uid, "42", "a@example.com", "r1")
	insertGmailToken(t, s, uid, "43", "b@example.com", "r2")
	s.gmailTokens.put(gmailKey{uid, "42"}, "cached", time.Now().Add(time.Hour))
	testutil.Expect(t, testutil.Do(h, "DELETE", "/api/mail/gmail/42", ""), 204)
	if gmailTokenCount(t, s) != 1 {
		t.Fatal("wrong rows deleted")
	}
	if _, ok := s.gmailTokens.get(gmailKey{uid, "42"}); ok {
		t.Fatal("cached access token kept")
	}
	testutil.Expect(t, testutil.Do(h, "DELETE", "/api/mail/gmail/42", ""), 204)
	testutil.Expect(t, testutil.Do(h, "GET", "/api/mail/gmail/42/inbox", ""), 404)
}

func TestGmailAccountIsolation(t *testing.T) {
	s, h, _ := gmailTestServer(t, &fakeGoogle{})
	other := signInForTest(t, s, "sub-b", "b@example.com")
	var otherUID int64
	if err := s.db.QueryRow(`SELECT id FROM users WHERE google_sub = 'sub-b'`).Scan(&otherUID); err != nil {
		t.Fatal(err)
	}
	insertGmailToken(t, s, otherUID, "999", "b-mail@example.com", "r")
	testutil.Expect(t, testutil.Do(h, "GET", "/api/mail/gmail/999/inbox", ""), 404)
	testutil.Expect(t, testutil.Do(h, "DELETE", "/api/mail/gmail/999", ""), 204)
	rec := testutil.Do(h, "GET", "/api/mail/gmail", "")
	testutil.Expect(t, rec, 200)
	if strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatal("another account's Gmail listed")
	}
	if gmailTokenCount(t, s) != 1 {
		t.Fatal("another account's Gmail deleted")
	}
	rec = testutil.Do(withSession(s.routes(), other), "GET", "/api/mail/gmail", "")
	testutil.Expect(t, rec, 200)
	if !strings.Contains(rec.Body.String(), `"999"`) {
		t.Fatal("owner lost its Gmail")
	}
}

func TestGmailMessageBody(t *testing.T) {
	b64 := func(s string) string { return base64.URLEncoding.EncodeToString([]byte(s)) }
	part := func(mimeType, contentType, data string) map[string]any {
		return map[string]any{"mimeType": mimeType, "headers": []map[string]string{{"name": "Content-Type", "value": contentType}}, "body": map[string]string{"data": data}}
	}
	long := strings.Repeat("line of a long mail\n", 3000) + "END"
	messages := map[string]any{
		// The HTML alternative (EUC-KR) wins over the plain one; the attachment is skipped.
		"aaa1": map[string]any{"payload": map[string]any{"mimeType": "multipart/mixed", "parts": []any{
			map[string]any{"mimeType": "multipart/alternative", "parts": []any{
				part("text/plain", "text/plain; charset=utf-8", b64("plain")),
				part("text/html", `text/html; charset="euc-kr"`, b64("<p>\xbe\xc8\xb3\xe7</p>")),
			}},
			map[string]any{"mimeType": "text/html", "filename": "a.html", "body": map[string]string{"attachmentId": "att"}},
		}}},
		"bbb2": map[string]any{"payload": part("text/plain", "text/plain; charset=utf-8", b64(long))},
		"ccc3": map[string]any{"payload": map[string]any{"mimeType": "multipart/mixed", "parts": []any{
			map[string]any{"mimeType": "application/pdf", "filename": "a.pdf", "body": map[string]string{"attachmentId": "att"}},
		}}},
	}
	f := &fakeGoogle{gmail: func(w http.ResponseWriter, r *http.Request) {
		id, ok := strings.CutPrefix(r.URL.Path, "/users/me/messages/")
		if r.Header.Get("Authorization") != "Bearer t" || !ok || r.URL.Query().Get("format") != "full" || messages[id] == nil {
			http.NotFound(w, r)
			return
		}
		shared.WriteJSON(w, 200, messages[id])
	}}
	s, h, uid := gmailTestServer(t, f)
	insertGmailToken(t, s, uid, "42", "a@example.com", "r1")
	for id, want := range map[string]MailBody{
		"aaa1": {ContentType: "html", Content: "<p>안녕</p>"},
		"bbb2": {ContentType: "text", Content: long},
		"ccc3": {ContentType: "text", Content: ""},
	} {
		rec := testutil.Do(h, "GET", "/api/mail/gmail/42/messages/"+id, "")
		testutil.Expect(t, rec, http.StatusOK)
		var got MailBody
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.ContentType != want.ContentType || got.Content != want.Content || len(got.Images) != 0 {
			t.Errorf("%s body = %.80q (%s), want %.80q (%s)", id, got.Content, got.ContentType, want.Content, want.ContentType)
		}
	}
	testutil.Expect(t, testutil.Do(h, "GET", "/api/mail/gmail/42/messages/a-b", ""), http.StatusBadRequest)
	testutil.Expect(t, testutil.Do(h, "GET", "/api/mail/gmail/777/messages/aaa1", ""), http.StatusNotFound)
	testutil.Expect(t, testutil.Do(h, "GET", "/api/mail/gmail/42/messages/zzz9", ""), http.StatusBadGateway)
}

// A gmail.metadata grant lists the inbox but Gmail refuses format=full with a plain "forbidden";
// the body asks for a reconnect while the list keeps working. A rate limit is not a reconnect.
func TestGmailMessageBodyNeedsReadonlyScope(t *testing.T) {
	for name, tc := range map[string]struct {
		failure string
		status  int
	}{
		"metadata grant":     {`{"error":{"code":403,"message":"Metadata scope doesn't allow format FULL","status":"PERMISSION_DENIED","errors":[{"message":"x","domain":"global","reason":"forbidden"}]}}`, http.StatusForbidden},
		"insufficient scope": {`{"error":{"code":403,"status":"PERMISSION_DENIED","errors":[{"reason":"insufficientPermissions"}]}}`, http.StatusForbidden},
		"rate limit":         {`{"error":{"code":403,"errors":[{"reason":"userRateLimitExceeded"}]}}`, http.StatusBadGateway},
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakeGoogle{gmail: func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/users/me/labels/INBOX":
					_, _ = w.Write([]byte(`{"messagesUnread":1}`))
				case r.URL.Path == "/users/me/messages":
					_, _ = w.Write([]byte(`{"messages":[{"id":"aaa1"}]}`))
				case r.URL.Query().Get("format") == "metadata":
					_, _ = w.Write([]byte(`{"id":"aaa1","labelIds":["INBOX"],"payload":{"headers":[{"name":"Subject","value":"Hi"}]}}`))
				default:
					w.WriteHeader(http.StatusForbidden)
					_, _ = w.Write([]byte(tc.failure))
				}
			}}
			s, h, uid := gmailTestServer(t, f)
			insertGmailToken(t, s, uid, "42", "a@example.com", "r1")
			testutil.Expect(t, testutil.Do(h, "GET", "/api/mail/gmail/42/inbox", ""), http.StatusOK)
			rec := testutil.Do(h, "GET", "/api/mail/gmail/42/messages/aaa1", "")
			testutil.Expect(t, rec, tc.status)
			if tc.status == http.StatusForbidden && !strings.Contains(rec.Body.String(), mailBodyNeedsReconnect) {
				t.Fatalf("body = %q", rec.Body.String())
			}
			if gmailTokenCount(t, s) != 1 {
				t.Fatal("grant removed")
			}
		})
	}
}

func TestGmailMessageInlineImages(t *testing.T) {
	png := "\x89PNG\r\n\x1a\nfake"
	b64 := func(s string) string { return base64.URLEncoding.EncodeToString([]byte(s)) }
	html := `<p>logo <img src="cid:logo@x"> and <img src="cid:inline2"></p>`
	message := map[string]any{"payload": map[string]any{"mimeType": "multipart/related", "parts": []any{
		map[string]any{"mimeType": "text/html", "headers": []map[string]string{{"name": "Content-Type", "value": "text/html; charset=utf-8"}}, "body": map[string]any{"data": b64(html)}},
		// Referenced, fetched through the attachments endpoint.
		map[string]any{"mimeType": "image/png", "filename": "logo.png", "headers": []map[string]string{{"name": "Content-ID", "value": "<logo@x>"}}, "body": map[string]any{"attachmentId": "att-1", "size": len(png)}},
		// Referenced, small enough to come inline.
		map[string]any{"mimeType": "image/gif", "headers": []map[string]string{{"name": "Content-ID", "value": "<inline2>"}}, "body": map[string]any{"data": b64("GIF89a"), "size": 6}},
		// Not referenced, and SVG: never fetched or sent.
		map[string]any{"mimeType": "image/svg+xml", "headers": []map[string]string{{"name": "Content-ID", "value": "<logo@x>"}}, "body": map[string]any{"attachmentId": "att-2", "size": 10}},
		map[string]any{"mimeType": "image/png", "headers": []map[string]string{{"name": "Content-ID", "value": "<unused>"}}, "body": map[string]any{"attachmentId": "att-3", "size": 10}},
	}}}
	var fetched []string
	f := &fakeGoogle{gmail: func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/users/me/messages/aaa1":
			shared.WriteJSON(w, 200, message)
		case "/users/me/messages/aaa1/attachments/att-1":
			fetched = append(fetched, "att-1")
			shared.WriteJSON(w, 200, map[string]any{"size": len(png), "data": b64(png)})
		default:
			fetched = append(fetched, r.URL.Path)
			http.NotFound(w, r)
		}
	}}
	s, h, uid := gmailTestServer(t, f)
	insertGmailToken(t, s, uid, "42", "a@example.com", "r1")
	rec := testutil.Do(h, "GET", "/api/mail/gmail/42/messages/aaa1", "")
	testutil.Expect(t, rec, http.StatusOK)
	var got MailBody
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.ContentType != "html" || len(got.Images) != 2 ||
		got.Images[0].ContentID != "logo@x" || got.Images[0].ContentType != "image/png" || string(got.Images[0].Data) != png ||
		got.Images[1].ContentID != "inline2" || got.Images[1].ContentType != "image/gif" || string(got.Images[1].Data) != "GIF89a" {
		t.Fatalf("images = %+v", got.Images)
	}
	if len(fetched) != 1 {
		t.Fatalf("fetched %v; want only the referenced raster attachment", fetched)
	}
}
