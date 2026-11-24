package mail

import (
	"crypto/sha256"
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

	"dashboard/internal/oauth"
	"dashboard/internal/shared"
	"dashboard/internal/testutil"
)

func setMicrosoftEnv(t *testing.T, authURL, graphURL string) {
	t.Helper()
	t.Setenv("MICROSOFT_CLIENT_ID", "ms-cid")
	t.Setenv("MICROSOFT_CLIENT_SECRET", "ms-secret")
	t.Setenv("MICROSOFT_REDIRECT_URL", "https://dash.test/api/mail/microsoft/callback")
	t.Setenv("MICROSOFT_AUTH_BASE_URL", authURL)
	t.Setenv("MICROSOFT_GRAPH_BASE_URL", graphURL)
}

// microsoftTestServer returns a configured server and a handler signed in as sub-a.
func microsoftTestServer(t *testing.T, authURL, graphURL string) (*Server, http.Handler, int64) {
	t.Helper()
	setMicrosoftEnv(t, authURL, graphURL)
	s, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	if s.microsoft = loadMicrosoftConfig(); s.microsoft == nil {
		t.Fatal("microsoft config not loaded")
	}
	var uid int64
	if err := s.db.QueryRow(`SELECT id FROM users WHERE google_sub = 'sub-a'`).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	return s, h, uid
}

func microsoftTokenCount(t *testing.T, s *Server) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM microsoft_tokens`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func storedMicrosoftToken(t *testing.T, s *Server, uid int64) string {
	t.Helper()
	var sealed []byte
	if err := s.db.QueryRow(`SELECT refresh_token FROM microsoft_tokens WHERE user_id = ?`, uid).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	plain, err := s.tokens.OpenMicrosoft(uid, sealed)
	if err != nil {
		t.Fatal("stored token not readable with AAD microsoft_tokens:<uid>")
	}
	return plain
}

func insertMicrosoftToken(t *testing.T, s *Server, uid int64, refresh string) {
	t.Helper()
	if err := s.saveMicrosoftToken(t.Context(), uid, refresh); err != nil {
		t.Fatal(err)
	}
}

func beginMicrosoftConnect(t *testing.T, h http.Handler) (*http.Cookie, url.Values) {
	t.Helper()
	rec := testutil.Do(h, "GET", "/api/mail/microsoft/connect", "")
	testutil.Expect(t, rec, 303)
	u, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return testutil.ResponseCookie(t, rec, microsoftOAuthCookieName), u.Query()
}

func microsoftCallback(h http.Handler, cookie *http.Cookie, query url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/api/mail/microsoft/callback?"+query.Encode(), nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func assertMailResult(t *testing.T, rec *httptest.ResponseRecorder, result string) {
	t.Helper()
	assertProviderMailResult(t, rec, "microsoft", microsoftOAuthCookieName, result)
}

// assertProviderMailResult checks an OAuth mail callback answer: redirect, no-store and cleared OAuth cookie.
func assertProviderMailResult(t *testing.T, rec *httptest.ResponseRecorder, provider, cookieName, result string) {
	t.Helper()
	testutil.Expect(t, rec, 303)
	if want := "/?mail=" + result + "&provider=" + provider + "#/mail"; rec.Header().Get("Location") != want {
		t.Fatalf("redirect = %q, want %q", rec.Header().Get("Location"), want)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("callback must not be cached")
	}
	testutil.AssertAuthCookie(t, testutil.ResponseCookie(t, rec, cookieName), -1)
}

func TestLoadMicrosoftConfig(t *testing.T) {
	setMicrosoftEnv(t, "", "")
	if loadMicrosoftConfig() == nil {
		t.Fatal("valid config rejected")
	}
	for _, redirect := range []string{"http://dash.test/api/mail/microsoft/callback", "https://dash.test/api/auth/callback", "https://dash.test/api/mail/microsoft/callback?x=1", "https://u@dash.test/api/mail/microsoft/callback", "https:///api/mail/microsoft/callback"} {
		t.Setenv("MICROSOFT_REDIRECT_URL", redirect)
		if loadMicrosoftConfig() != nil {
			t.Fatalf("%s accepted", redirect)
		}
	}
	t.Setenv("MICROSOFT_REDIRECT_URL", "https://dash.test/api/mail/microsoft/callback")
	t.Setenv("MICROSOFT_CLIENT_SECRET", "")
	if loadMicrosoftConfig() != nil {
		t.Fatal("missing secret accepted")
	}
}

func TestMicrosoftMailNotConfigured(t *testing.T) {
	s, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	if s.microsoft != nil {
		t.Fatal("test server must start unconfigured")
	}
	for _, path := range []string{"/api/mail/microsoft", "/api/mail/microsoft/connect"} {
		rec := testutil.Do(h, "GET", path, "")
		testutil.Expect(t, rec, 503)
		if !strings.Contains(rec.Body.String(), microsoftMailNotConfigured) {
			t.Fatalf("%s: body %q", path, rec.Body.String())
		}
	}
	testutil.Expect(t, testutil.Do(s.routes(), "GET", "/api/mail/microsoft", ""), 401)
}

func TestMicrosoftConnectPKCEAndCookie(t *testing.T) {
	_, h, _ := microsoftTestServer(t, "http://127.0.0.1:1", "http://127.0.0.1:1")
	rec := testutil.Do(h, "GET", "/api/mail/microsoft/connect", "")
	testutil.Expect(t, rec, 303)
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("connect must not be cached")
	}
	u, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "127.0.0.1:1" || u.Path != "/common/oauth2/v2.0/authorize" {
		t.Fatalf("authorize URL = %s", u.Redacted())
	}
	q := u.Query()
	cookie := testutil.ResponseCookie(t, rec, microsoftOAuthCookieName)
	testutil.AssertAuthCookie(t, cookie, 600)
	state, verifier, ok := strings.Cut(cookie.Value, ".")
	if !ok || q.Get("state") != state {
		t.Fatal("state not bound to cookie")
	}
	sum := sha256.Sum256([]byte(verifier))
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(sum[:]) {
		t.Fatal("PKCE challenge is not S256 of the verifier")
	}
	for key, want := range map[string]string{
		"client_id": "ms-cid", "redirect_uri": "https://dash.test/api/mail/microsoft/callback", "response_type": "code",
		"response_mode": "query", "scope": "offline_access https://graph.microsoft.com/Mail.Read", "prompt": "select_account",
	} {
		if q.Get(key) != want {
			t.Fatalf("%s = %q, want %q", key, q.Get(key), want)
		}
	}
}

func TestMicrosoftCallbackStoresToken(t *testing.T) {
	var exchanges atomic.Int32
	var verifier atomic.Value
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		exchanges.Add(1)
		_ = r.ParseForm()
		want := map[string]string{
			"grant_type": "authorization_code", "code": "auth-code", "client_id": "ms-cid", "client_secret": "ms-secret",
			"redirect_uri": "https://dash.test/api/mail/microsoft/callback", "scope": microsoftMailScope, "code_verifier": verifier.Load().(string),
		}
		for key, value := range want {
			if r.PostForm.Get(key) != value {
				http.Error(w, "bad token request", 400)
				return
			}
		}
		if r.Method != http.MethodPost || r.URL.Path != "/common/oauth2/v2.0/token" {
			http.Error(w, "bad token request", 400)
			return
		}
		shared.WriteJSON(w, 200, oauth.TokenResponse{AccessToken: "ms-access", ExpiresIn: 3600, RefreshToken: "ms-refresh"})
	}))
	defer auth.Close()
	s, h, uid := microsoftTestServer(t, auth.URL, "http://127.0.0.1:1")

	cookie, q := beginMicrosoftConnect(t, h)
	_, v, _ := strings.Cut(cookie.Value, ".")
	verifier.Store(v)
	assertMailResult(t, microsoftCallback(h, cookie, url.Values{"code": {"auth-code"}, "state": {q.Get("state")}}), "ok")
	if exchanges.Load() != 1 {
		t.Fatal("code not exchanged once")
	}
	if storedMicrosoftToken(t, s, uid) != "ms-refresh" {
		t.Fatal("wrong refresh token stored")
	}
	if token, ok := s.msTokens.Get(uid); !ok || token != "ms-access" {
		t.Fatal("access token not cached")
	}
}

func TestMicrosoftCallbackFailures(t *testing.T) {
	var exchanges atomic.Int32
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		exchanges.Add(1)
		shared.WriteJSON(w, 200, oauth.TokenResponse{AccessToken: "ms-access", ExpiresIn: 3600, RefreshToken: "ms-refresh"})
	}))
	defer auth.Close()
	s, h, _ := microsoftTestServer(t, auth.URL, "http://127.0.0.1:1")

	cookie, q := beginMicrosoftConnect(t, h)
	assertMailResult(t, microsoftCallback(h, cookie, url.Values{"code": {"auth-code"}, "state": {"wrong-" + q.Get("state")}}), "failed")
	assertMailResult(t, microsoftCallback(h, nil, url.Values{"code": {"auth-code"}, "state": {q.Get("state")}}), "failed")
	// No session: redirect, not 401.
	assertMailResult(t, microsoftCallback(s.routes(), cookie, url.Values{"code": {"auth-code"}, "state": {q.Get("state")}}), "failed")
	assertMailResult(t, microsoftCallback(h, cookie, url.Values{"error": {"access_denied"}, "state": {q.Get("state")}}), "denied")
	if exchanges.Load() != 0 {
		t.Fatal("token exchanged for a rejected callback")
	}
	if microsoftTokenCount(t, s) != 0 {
		t.Fatal("token stored for a rejected callback")
	}
}

func TestMicrosoftCallbackWithoutRefreshToken(t *testing.T) {
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		shared.WriteJSON(w, 200, oauth.TokenResponse{AccessToken: "ms-access", ExpiresIn: 3600})
	}))
	defer auth.Close()
	s, h, _ := microsoftTestServer(t, auth.URL, "http://127.0.0.1:1")
	cookie, q := beginMicrosoftConnect(t, h)
	assertMailResult(t, microsoftCallback(h, cookie, url.Values{"code": {"auth-code"}, "state": {q.Get("state")}}), "failed")
	if microsoftTokenCount(t, s) != 0 {
		t.Fatal("token stored without refresh token")
	}
}

func TestMicrosoftMailBoxMappingAndRotation(t *testing.T) {
	var refreshes atomic.Int32
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refreshes.Add(1)
		_ = r.ParseForm()
		if r.PostForm.Get("grant_type") != "refresh_token" || r.PostForm.Get("refresh_token") != "old-refresh" ||
			r.PostForm.Get("client_id") != "ms-cid" || r.PostForm.Get("client_secret") != "ms-secret" || r.PostForm.Get("scope") != microsoftMailScope {
			http.Error(w, "bad token request", 400)
			return
		}
		shared.WriteJSON(w, 200, oauth.TokenResponse{AccessToken: "ms-access", ExpiresIn: 3600, RefreshToken: "new-refresh"})
	}))
	defer auth.Close()
	graph := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ms-access" {
			http.Error(w, "unauthorized", 401)
			return
		}
		q := r.URL.Query()
		switch r.URL.Path {
		case "/v1.0/me/mailFolders/inbox":
			if q.Get("$select") != "unreadItemCount" {
				http.Error(w, "bad query", 400)
				return
			}
			_, _ = w.Write([]byte(`{"unreadItemCount":3}`))
		case "/v1.0/me/mailFolders/inbox/messages":
			if q.Get("$top") != "20" || q.Get("$orderby") != "receivedDateTime desc" || q.Get("$select") != "id,subject,from,receivedDateTime,isRead,webLink,bodyPreview" {
				http.Error(w, "bad query", 400)
				return
			}
			_, _ = w.Write([]byte(`{"value":[
				{"id":"m1","subject":"Hello","from":{"emailAddress":{"name":"Alice","address":"alice@example.com"}},"receivedDateTime":"2026-11-20T01:02:03Z","isRead":false,"webLink":"https://outlook.live.com/owa/?ItemID=m1","bodyPreview":"Hi team,\r\n\r\nSee   the\tnotes."},
				{"id":"m2","subject":null,"from":{"emailAddress":{"name":"","address":"bob@example.com"}},"receivedDateTime":"not a date","isRead":true,"webLink":"javascript:alert(1)"}
			]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer graph.Close()
	s, h, uid := microsoftTestServer(t, auth.URL, graph.URL)
	insertMicrosoftToken(t, s, uid, "old-refresh")

	for range 2 {
		rec := testutil.Do(h, "GET", "/api/mail/microsoft", "")
		testutil.Expect(t, rec, 200)
		var box MailBox
		if err := json.Unmarshal(rec.Body.Bytes(), &box); err != nil {
			t.Fatal(err)
		}
		if box.Unread == nil || *box.Unread != 3 || len(box.Messages) != 2 {
			t.Fatalf("box = %+v", box)
		}
		a, b := box.Messages[0], box.Messages[1]
		if a.ID != "m1" || a.From != "Alice" || a.FromAddress != "alice@example.com" || a.Subject != "Hello" || a.Preview != "Hi team, See the notes." || !a.Unread || a.URL != "https://outlook.live.com/owa/?ItemID=m1" || a.Date == nil {
			t.Fatalf("first message = %+v", a)
		}
		if when, err := time.Parse(time.RFC3339, *a.Date); err != nil || !when.Equal(time.Date(2026, 11, 20, 1, 2, 3, 0, time.UTC)) {
			t.Fatal("wrong date")
		}
		if b.ID != "m2" || b.From != "bob@example.com" || b.FromAddress != "bob@example.com" || b.Subject != "" || b.Preview != "" || b.Unread || b.URL != "" || b.Date != nil {
			t.Fatalf("second message = %+v", b)
		}
	}
	if refreshes.Load() != 1 {
		t.Fatal("access token not reused")
	}
	if storedMicrosoftToken(t, s, uid) != "new-refresh" {
		t.Fatal("rotated refresh token not saved")
	}
}

func TestMicrosoftMailBoxNotConnectedAndInvalidGrant(t *testing.T) {
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		shared.WriteJSON(w, 400, map[string]string{"error": "invalid_grant", "error_description": "private upstream detail"})
	}))
	defer auth.Close()
	s, h, uid := microsoftTestServer(t, auth.URL, "http://127.0.0.1:1")
	testutil.Expect(t, testutil.Do(h, "GET", "/api/mail/microsoft", ""), 403)

	insertMicrosoftToken(t, s, uid, "revoked")
	rec := testutil.Do(h, "GET", "/api/mail/microsoft", "")
	testutil.Expect(t, rec, 403)
	if !strings.Contains(rec.Body.String(), mailNotConnected) || strings.Contains(rec.Body.String(), "private upstream detail") {
		t.Fatalf("body %q", rec.Body.String())
	}
	if microsoftTokenCount(t, s) != 0 {
		t.Fatal("revoked token retained")
	}
}

func TestMicrosoftMailBoxUnreadableTokenDisconnects(t *testing.T) {
	s, h, uid := microsoftTestServer(t, "http://127.0.0.1:1", "http://127.0.0.1:1")
	// Sealed for another account: the AAD does not match.
	if _, err := s.db.Exec(`INSERT INTO microsoft_tokens (user_id, refresh_token, updated_at) VALUES (?, ?, 0)`, uid, s.tokens.SealMicrosoft(uid+1, "refresh")); err != nil {
		t.Fatal(err)
	}
	testutil.Expect(t, testutil.Do(h, "GET", "/api/mail/microsoft", ""), 403)
	if microsoftTokenCount(t, s) != 0 {
		t.Fatal("unreadable token retained")
	}
}

func TestMicrosoftMailBoxUpstreamFailures(t *testing.T) {
	var refreshes atomic.Int32
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refreshes.Add(1)
		shared.WriteJSON(w, 200, oauth.TokenResponse{AccessToken: "ms-access", ExpiresIn: 3600})
	}))
	defer auth.Close()
	graph := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private upstream detail", 401)
	}))
	defer graph.Close()
	s, h, uid := microsoftTestServer(t, auth.URL, graph.URL)
	insertMicrosoftToken(t, s, uid, "refresh")
	for range 2 {
		rec := testutil.Do(h, "GET", "/api/mail/microsoft", "")
		testutil.Expect(t, rec, 502)
		if strings.Contains(rec.Body.String(), "private upstream detail") {
			t.Fatal("upstream detail leaked")
		}
	}
	if refreshes.Load() != 2 {
		t.Fatal("rejected access token was reused")
	}
	if storedMicrosoftToken(t, s, uid) != "refresh" {
		t.Fatal("refresh token changed without rotation")
	}
}

func TestMicrosoftDisconnect(t *testing.T) {
	s, h, uid := microsoftTestServer(t, "http://127.0.0.1:1", "http://127.0.0.1:1")
	insertMicrosoftToken(t, s, uid, "refresh")
	s.msTokens.Put(uid, "ms-access", 3600)
	testutil.Expect(t, testutil.Do(h, "DELETE", "/api/mail/microsoft", ""), 204)
	if microsoftTokenCount(t, s) != 0 {
		t.Fatal("token not deleted")
	}
	if _, ok := s.msTokens.Get(uid); ok {
		t.Fatal("cached access token kept")
	}
	testutil.Expect(t, testutil.Do(h, "DELETE", "/api/mail/microsoft", ""), 204)
}

func TestMicrosoftMessageBody(t *testing.T) {
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		shared.WriteJSON(w, 200, oauth.TokenResponse{AccessToken: "ms-access", ExpiresIn: 3600})
	}))
	defer auth.Close()
	long := "<div>" + strings.Repeat("<p>paragraph</p>", 5000) + "END</div>"
	graph := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ms-access" || r.URL.Query().Get("$select") != "body" {
			http.Error(w, "bad request", 400)
			return
		}
		switch r.URL.EscapedPath() {
		case "/v1.0/me/messages/AAMk%2Fab+c=":
			shared.WriteJSON(w, 200, map[string]any{"body": map[string]string{"contentType": "html", "content": long}})
		case "/v1.0/me/messages/m2":
			shared.WriteJSON(w, 200, map[string]any{"body": map[string]string{"contentType": "text", "content": "plain\r\nbody"}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer graph.Close()
	s, h, uid := microsoftTestServer(t, auth.URL, graph.URL)
	insertMicrosoftToken(t, s, uid, "refresh")
	for path, want := range map[string]MailBody{
		"AAMk%2Fab+c=": {ContentType: "html", Content: long},
		"m2":           {ContentType: "text", Content: "plain\r\nbody"},
	} {
		rec := testutil.Do(h, "GET", "/api/mail/microsoft/messages/"+path, "")
		testutil.Expect(t, rec, 200)
		var got MailBody
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.ContentType != want.ContentType || got.Content != want.Content || len(got.Images) != 0 {
			t.Errorf("%s body = %.80q (%s)", path, got.Content, got.ContentType)
		}
	}
	testutil.Expect(t, testutil.Do(h, "GET", "/api/mail/microsoft/messages/bad%20id", ""), 400)
	testutil.Expect(t, testutil.Do(h, "GET", "/api/mail/microsoft/messages/gone", ""), 502)

	s.microsoft = nil
	testutil.Expect(t, testutil.Do(h, "GET", "/api/mail/microsoft/messages/m2", ""), 503)
}

func TestMicrosoftMessageInlineImages(t *testing.T) {
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		shared.WriteJSON(w, 200, oauth.TokenResponse{AccessToken: "ms-access", ExpiresIn: 3600})
	}))
	defer auth.Close()
	graph := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0/me/messages/m1":
			shared.WriteJSON(w, 200, map[string]any{"body": map[string]string{"contentType": "html", "content": `<img src="cid:image001.png@01D">`}})
		case "/v1.0/me/messages/m1/attachments":
			if r.URL.Query().Get("$filter") != "isInline eq true" {
				http.Error(w, "bad filter", 400)
				return
			}
			shared.WriteJSON(w, 200, map[string]any{"value": []map[string]any{
				{"contentId": "image001.png@01D", "contentType": "image/png", "contentBytes": []byte("png-bytes")},
				{"contentId": "image001.png@01D", "contentType": "image/svg+xml", "contentBytes": []byte("<svg/>")},
				{"contentId": "other", "contentType": "image/png", "contentBytes": []byte("unused")},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer graph.Close()
	s, h, uid := microsoftTestServer(t, auth.URL, graph.URL)
	insertMicrosoftToken(t, s, uid, "refresh")
	rec := testutil.Do(h, "GET", "/api/mail/microsoft/messages/m1", "")
	testutil.Expect(t, rec, 200)
	var got MailBody
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Images) != 1 || got.Images[0].ContentID != "image001.png@01D" || got.Images[0].ContentType != "image/png" || string(got.Images[0].Data) != "png-bytes" {
		t.Fatalf("images = %+v", got.Images)
	}
}
