package main

import (
	"crypto/ed25519"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dashboard/internal/testutil"
)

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

// The routes the auth, calendar and mail packages register keep the session check (and no-store)
// that cmd/server gives every account route.
func TestPackageRoutesRequireSession(t *testing.T) {
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	for _, tc := range []struct{ method, path string }{
		{"POST", "/api/calendar/events"}, {"PATCH", "/api/calendar/events/abc"}, {"DELETE", "/api/calendar/events/abc"},
		{"GET", "/api/mail/gmail"}, {"GET", "/api/mail/gmail/connect"}, {"GET", "/api/mail/gmail/1/inbox"},
		{"GET", "/api/mail/gmail/1/messages/abc"}, {"DELETE", "/api/mail/gmail/1"},
		{"GET", "/api/mail/microsoft"}, {"GET", "/api/mail/microsoft/connect"}, {"GET", "/api/mail/microsoft/messages/abc"},
		{"DELETE", "/api/mail/microsoft"}, {"POST", "/api/mail/imap"}, {"POST", "/api/mail/imap/messages/1"},
		{"GET", "/api/mail/image?url=https%3A%2F%2Fexample.com%2Fa.png"},
	} {
		rec := testutil.Do(s.routes(), tc.method, tc.path, `{}`)
		testutil.Expect(t, rec, http.StatusUnauthorized)
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s: not no-store", tc.method, tc.path)
		}
	}
}

// The mail OAuth callbacks redirect instead of answering 401, so they look the session up through
// auth themselves: a valid consent without the session cookie must never reach the token endpoint.
func TestMailCallbacksNeedTheSession(t *testing.T) {
	var exchanges atomic.Int32
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		exchanges.Add(1)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer token.Close()
	t.Setenv("GOOGLE_TOKEN_URL", token.URL)
	t.Setenv("MICROSOFT_CLIENT_ID", "ms-cid")
	t.Setenv("MICROSOFT_CLIENT_SECRET", "ms-secret")
	t.Setenv("MICROSOFT_REDIRECT_URL", "https://dash.test/api/mail/microsoft/callback")
	t.Setenv("MICROSOFT_AUTH_BASE_URL", token.URL)
	s, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	for provider, cookieName := range map[string]string{"gmail": "__Host-dashboard_gmail_oauth", "microsoft": "__Host-dashboard_ms_oauth"} {
		rec := testutil.Do(h, "GET", "/api/mail/"+provider+"/connect", "")
		testutil.Expect(t, rec, http.StatusSeeOther)
		cookie := testutil.ResponseCookie(t, rec, cookieName)
		u, err := url.Parse(rec.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		callback := "/api/mail/" + provider + "/callback?" + url.Values{"code": {"c"}, "state": {u.Query().Get("state")}}.Encode()
		for _, signedIn := range []bool{false, true} {
			req := httptest.NewRequest("GET", callback, nil)
			req.AddCookie(cookie)
			rec := httptest.NewRecorder()
			if signedIn {
				h.ServeHTTP(rec, req)
			} else {
				s.routes().ServeHTTP(rec, req)
			}
			testutil.Expect(t, rec, http.StatusSeeOther)
			if want := map[bool]int32{false: 0, true: 1}[signedIn]; exchanges.Load() != want {
				t.Fatalf("%s signed in %v: %d token exchanges", provider, signedIn, exchanges.Load())
			}
		}
		exchanges.Store(0)
	}
}

// Sign-in and the mail OAuth callbacks share one per-client limit, as when they were one package.
func TestSignInLimitIsSharedWithMailCallbacks(t *testing.T) {
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	h := s.routes()
	paths := []string{"/api/auth/login", "/api/auth/callback", "/api/mail/gmail/callback", "/api/mail/microsoft/callback"}
	for i := range 20 {
		if rec := testutil.Do(h, "GET", paths[i%len(paths)], ""); rec.Code == http.StatusTooManyRequests {
			t.Fatalf("request %d limited", i)
		}
	}
	for _, path := range paths {
		testutil.Expect(t, testutil.Do(h, "GET", path, ""), http.StatusTooManyRequests)
	}
}

// The contest runner token and the session cookie each open only their own routes, through the
// real session check and origin guard.
func TestRunnerTokenAndSessionStayApart(t *testing.T) {
	const token = "test-runner-token-0123456789abcdef"
	t.Setenv("DASHBOARD_RUNNER_TOKEN", token)
	s, signedIn := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	runner := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		s.routes().ServeHTTP(rec, req)
		return rec
	}
	// A session without the token is refused on the runner routes.
	testutil.Expect(t, testutil.Do(signedIn, "GET", "/api/runner/contests?status=pending", ""), http.StatusUnauthorized)
	testutil.Expect(t, testutil.Do(signedIn, "PUT", "/api/runner/briefs", `{}`), http.StatusUnauthorized)
	testutil.Expect(t, testutil.Do(signedIn, "PUT", "/api/runner/status", `{}`), http.StatusUnauthorized)
	// The token is refused everywhere else.
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/contest-marks"}, {"GET", "/api/contest-briefs"}, {"POST", "/api/contest-briefs/requests"}, {"GET", "/api/contest-runner"},
		{"GET", "/api/hackathons"}, {"GET", "/api/todos"}, {"GET", "/api/auth/me"}, {"GET", "/api/stocks-summary"}, {"GET", "/api/server-status"},
	} {
		testutil.Expect(t, runner(tc.method, tc.path, `{}`), http.StatusUnauthorized)
	}
	// The runner's own write passes the origin guard without Origin or cookie.
	testutil.Expect(t, runner("GET", "/api/runner/contests?status=pending", ""), http.StatusOK)
	testutil.Expect(t, runner("PUT", "/api/runner/briefs", `{}`), http.StatusBadRequest)
	testutil.Expect(t, runner("PUT", "/api/runner/status", `{}`), http.StatusBadRequest)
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

// Discord's interactions need neither a session nor an Origin: each bot's route exists only while
// that bot is on and answers by signature alone. Each bot registers only its own command under its
// own application; the status bot never carries /contest. Alerts link to the sign-in origin.
func TestDiscordBots(t *testing.T) {
	puts := make(chan string, 4)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		puts <- r.Method + " " + r.URL.Path + " " + r.Header.Get("Authorization") + " " + string(body)
	}))
	t.Cleanup(api.Close)
	t.Setenv("DISCORD_API_BASE_URL", api.URL)
	// Fake settings: the keys are any 32 bytes, so no request can be signed for them.
	shared := map[string]string{"DISCORD_GUILD_ID": "3", "DISCORD_OWNER_USER_ID": "4"}
	status := map[string]string{"DISCORD_BOT_TOKEN": "test-status-token", "DISCORD_APP_PUBLIC_KEY": strings.Repeat("ab", 32),
		"DISCORD_APP_ID": "1", "DISCORD_CHANNEL_ID": "2"}
	contest := map[string]string{"DISCORD_CONTEST_BOT_TOKEN": "test-contest-token", "DISCORD_CONTEST_APP_PUBLIC_KEY": strings.Repeat("cd", 32),
		"DISCORD_CONTEST_APP_ID": "5", "DISCORD_CONTEST_CHANNEL_ID": "6"}
	const (
		statusPut  = `PUT /applications/1/guilds/3/commands Bot test-status-token [{"name":"status"`
		contestPut = `PUT /applications/5/guilds/3/commands Bot test-contest-token [{"name":"contest"`
	)
	for _, tc := range []struct {
		name                    string
		env                     []map[string]string
		statusCode, contestCode int
		puts                    []string
	}{
		{"both off", nil, http.StatusNotFound, http.StatusNotFound, nil},
		{"status bot only", []map[string]string{shared, status}, http.StatusUnauthorized, http.StatusNotFound, []string{statusPut}},
		// The old contest channel setting alone does not send contests through the status bot.
		{"status bot and a contest channel", []map[string]string{shared, status, {"DISCORD_CONTEST_CHANNEL_ID": "6"}},
			http.StatusUnauthorized, http.StatusNotFound, []string{statusPut}},
		{"contest bot only", []map[string]string{shared, contest}, http.StatusNotFound, http.StatusUnauthorized, []string{contestPut}},
		{"both", []map[string]string{shared, status, contest}, http.StatusUnauthorized, http.StatusUnauthorized, []string{statusPut, contestPut}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, env := range []map[string]string{shared, status, contest} {
				for name := range env {
					t.Setenv(name, "")
				}
			}
			for _, env := range tc.env {
				for name, v := range env {
					t.Setenv(name, v)
				}
			}
			s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
			s.startDiscord("https://dash.example.com/api/auth/callback")
			if (s.statusBot != nil) != (tc.statusCode != http.StatusNotFound) || (s.contestBot != nil) != (tc.contestCode != http.StatusNotFound) {
				t.Fatalf("status bot %v, contest bot %v", s.statusBot != nil, s.contestBot != nil)
			}
			var got []string
			for range tc.puts {
				select {
				case put := <-puts:
					got = append(got, put)
				case <-time.After(5 * time.Second):
					t.Fatalf("command registrations = %q", got)
				}
			}
			slices.Sort(got)
			for i, want := range tc.puts {
				if !strings.HasPrefix(got[i], want) || strings.Count(got[i], `"name":"contest"`)+strings.Count(got[i], `"name":"status"`) != 1 {
					t.Errorf("registration %d = %s", i, got[i])
				}
			}
			routes := s.routes()
			for path, want := range map[string]int{"/api/discord/interactions": tc.statusCode, "/api/discord/contest/interactions": tc.contestCode} {
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"type":1}`))
				rec := httptest.NewRecorder()
				routes.ServeHTTP(rec, req)
				if rec.Code != want {
					t.Errorf("%s = %d, want %d", path, rec.Code, want)
				}
			}
		})
	}
	select {
	case put := <-puts:
		t.Fatalf("unexpected registration %s", put)
	default:
	}
}

// The contest bot's panel is drawn by the contests package: the owner's signed button press
// redraws it in place with the harness view (the pull is off here) and the dashboard link.
func TestContestPanelWiring(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			fmt.Fprint(w, `{"id":"700"}`)
		}
	}))
	t.Cleanup(api.Close)
	for name, v := range map[string]string{"DISCORD_API_BASE_URL": api.URL, "DISCORD_GUILD_ID": "3", "DISCORD_OWNER_USER_ID": "4",
		"DISCORD_CONTEST_BOT_TOKEN": "test-contest-token", "DISCORD_CONTEST_APP_PUBLIC_KEY": hex.EncodeToString(pub),
		"DISCORD_CONTEST_APP_ID": "5", "DISCORD_CONTEST_CHANNEL_ID": "6",
		"DISCORD_BOT_TOKEN": "", "DISCORD_APP_PUBLIC_KEY": "", "DISCORD_APP_ID": "", "DISCORD_CHANNEL_ID": ""} {
		t.Setenv(name, v)
	}
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	s.startDiscord("https://dash.example.com/api/auth/callback")

	body := `{"id":"800","type":3,"data":{"custom_id":"panel:attention","component_type":2},"message":{"id":"700"},"member":{"user":{"id":"4"}}}`
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	req := httptest.NewRequest(http.MethodPost, "/api/discord/contest/interactions", strings.NewReader(body))
	req.Header.Set("X-Signature-Ed25519", hex.EncodeToString(ed25519.Sign(key, []byte(stamp+body))))
	req.Header.Set("X-Signature-Timestamp", stamp)
	rec := httptest.NewRecorder()
	s.routes().ServeHTTP(rec, req)
	var got struct {
		Type int `json:"type"`
		Data struct {
			Embeds []struct {
				URL         string `json:"url"`
				Description string `json:"description"`
			} `json:"embeds"`
			Components []struct {
				Components []struct {
					CustomID string `json:"custom_id"`
					Style    int    `json:"style"`
					URL      string `json:"url"`
				} `json:"components"`
			} `json:"components"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Type != 7 || len(got.Data.Embeds) != 1 || len(got.Data.Components) != 2 {
		t.Fatalf("press = %d %s", rec.Code, rec.Body)
	}
	page := "https://dash.example.com/#/hackathons/progress"
	views, tools := got.Data.Components[0].Components, got.Data.Components[1].Components
	if got.Data.Embeds[0].Description != "공모전 하네스 연동이 꺼져 있습니다." || got.Data.Embeds[0].URL != page ||
		views[1].CustomID != "panel:attention" || views[1].Style != 1 || tools[len(tools)-1].URL != page {
		t.Fatalf("panel = %s", rec.Body)
	}
}

func TestDashboardPage(t *testing.T) {
	if got := dashboardPage("https://dash.example.com/api/auth/callback", "/server"); got != "https://dash.example.com/#/server" {
		t.Fatalf("status page = %q", got)
	}
	if got := dashboardPage("https://dash.example.com/api/auth/callback", "/hackathons/progress"); got != "https://dash.example.com/#/hackathons/progress" {
		t.Fatalf("harness page = %q", got)
	}
}
