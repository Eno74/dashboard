package main

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dashboard/internal/testutil"
)

// Every route answers 403, no-store, to a request without an allowed tailnet login, and the
// routes the packages register get their account from the login like cmd/server's own.
func TestRoutesNeedAnAllowedLogin(t *testing.T) {
	s, a := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/todos"}, {"GET", "/api/links"}, {"GET", "/api/memo/sections"}, {"GET", "/api/timetable"}, {"GET", "/api/timetable/2026-2"},
		{"GET", "/api/timetable-settings"}, {"GET", "/api/calendar/events"}, {"GET", "/api/auth/me"},
		{"POST", "/api/todos"}, {"PATCH", "/api/todos/1"}, {"DELETE", "/api/todos/1"}, {"PUT", "/api/links"}, {"POST", "/api/memo/sections"},
		{"PATCH", "/api/memo/sections/1"}, {"DELETE", "/api/memo/sections/1"}, {"PUT", "/api/timetable/2026-2"}, {"PUT", "/api/timetable-settings"},
		{"GET", "/api/theme"}, {"PUT", "/api/theme"},
		{"GET", "/api/quota"},
		{"GET", "/api/calendar/connect"}, {"GET", "/api/calendar/callback"},
		{"POST", "/api/calendar/events"}, {"PATCH", "/api/calendar/events/abc"}, {"DELETE", "/api/calendar/events/abc"},
		{"GET", "/api/mail/gmail"}, {"GET", "/api/mail/gmail/connect"}, {"GET", "/api/mail/gmail/callback"}, {"GET", "/api/mail/gmail/1/inbox"},
		{"GET", "/api/mail/gmail/1/messages/abc"}, {"DELETE", "/api/mail/gmail/1"},
		{"GET", "/api/mail/microsoft"}, {"GET", "/api/mail/microsoft/connect"}, {"GET", "/api/mail/microsoft/callback"},
		{"GET", "/api/mail/microsoft/messages/abc"},
		{"DELETE", "/api/mail/microsoft"}, {"POST", "/api/mail/imap"}, {"POST", "/api/mail/imap/messages/1"},
		{"GET", "/api/mail/image?url=https%3A%2F%2Fexample.com%2Fa.png"},
		{"GET", "/api/meals?dorm=invalid"}, {"GET", "/api/layout"},
		// The former login and Discord routes are gone, for the owner too.
		{"GET", "/api/auth/login"}, {"GET", "/api/auth/callback"}, {"POST", "/api/auth/logout"},
		{"POST", "/api/discord/interactions"}, {"POST", "/api/discord/contest/interactions"},
	} {
		rec := testutil.Do(s.routes(), tc.method, tc.path, `{}`)
		testutil.Expect(t, rec, http.StatusForbidden)
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s: not no-store", tc.method, tc.path)
		}
		if strings.HasPrefix(tc.path, "/api/auth/l") || strings.HasPrefix(tc.path, "/api/auth/c") || strings.HasPrefix(tc.path, "/api/discord/") {
			testutil.Expect(t, testutil.Do(a, tc.method, tc.path, `{}`), http.StatusNotFound)
		}
	}
	if got := testutil.Body(t, a, "GET", "/api/auth/me", "", http.StatusOK); got != `{"id":1,"email":"a@example.com"}` {
		t.Fatalf("me = %s", got)
	}
	// Resources without account data reach their own validators.
	testutil.Expect(t, testutil.Do(a, "GET", "/api/meals?dorm=invalid", ""), 400)
	testutil.Expect(t, testutil.Do(a, "GET", "/api/layout", ""), 410)
}

// The calendar and mail OAuth callbacks store the grant for the account of the tailnet login that
// returns from the consent: a valid consent reaches the token endpoint once.
func TestOAuthCallbacksUseTheLogin(t *testing.T) {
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
	for prefix, cookieName := range map[string]string{"/api/calendar": "__Host-dashboard_calendar_oauth",
		"/api/mail/gmail": "__Host-dashboard_gmail_oauth", "/api/mail/microsoft": "__Host-dashboard_ms_oauth"} {
		rec := testutil.Do(h, "GET", prefix+"/connect", "")
		testutil.Expect(t, rec, http.StatusSeeOther)
		cookie := testutil.ResponseCookie(t, rec, cookieName)
		u, err := url.Parse(rec.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		callback := prefix + "/callback?" + url.Values{"code": {"c"}, "state": {u.Query().Get("state")}}.Encode()
		for _, allowed := range []bool{false, true} {
			req := httptest.NewRequest("GET", callback, nil)
			req.AddCookie(cookie)
			rec := httptest.NewRecorder()
			want := http.StatusSeeOther
			if allowed {
				h.ServeHTTP(rec, req)
			} else {
				want = http.StatusForbidden
				s.routes().ServeHTTP(rec, req)
			}
			testutil.Expect(t, rec, want)
			if want := map[bool]int32{false: 0, true: 1}[allowed]; exchanges.Load() != want {
				t.Fatalf("%s allowed %v: %d token exchanges", prefix, allowed, exchanges.Load())
			}
		}
		exchanges.Store(0)
	}
}

func TestAccountResourceIsolation(t *testing.T) {
	s, a := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	testutil.Expect(t, testutil.Do(a, "POST", "/api/todos", `{"title":"a todo"}`), 201)
	testutil.Expect(t, testutil.Do(a, "PUT", "/api/links", `[{"title":"a link","url":"https://example.com/a"}]`), 204)
	testutil.Expect(t, testutil.Do(a, "POST", "/api/memo/sections", `{"name":"a memo"}`), 201)
	testutil.Expect(t, testutil.Do(a, "PUT", "/api/timetable/2026-2", `[{"course":"a course","day":1,"start":"09:00","end":"10:00","room":"","professor":""}]`), 204)
	b := asLogin(s.routes(), "b@example.com")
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
		b := asLogin(s.routes(), "b@example.com")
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

// Each bot is on with its own settings and registers only its own command under its own
// application; the status bot never carries /contest.
func TestDiscordBots(t *testing.T) {
	puts := make(chan string, 4)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		puts <- r.Method + " " + r.URL.Path + " " + r.Header.Get("Authorization") + " " + string(body)
	}))
	t.Cleanup(api.Close)
	t.Setenv("DISCORD_API_BASE_URL", api.URL)
	shared := map[string]string{"DISCORD_GUILD_ID": "3", "DISCORD_OWNER_USER_ID": "4"}
	status := map[string]string{"DISCORD_BOT_TOKEN": "test-status-token", "DISCORD_APP_ID": "1", "DISCORD_CHANNEL_ID": "2"}
	contest := map[string]string{"DISCORD_CONTEST_BOT_TOKEN": "test-contest-token", "DISCORD_CONTEST_APP_ID": "5", "DISCORD_CONTEST_CHANNEL_ID": "6"}
	const (
		statusPut  = `PUT /applications/1/guilds/3/commands Bot test-status-token [{"name":"status"`
		contestPut = `PUT /applications/5/guilds/3/commands Bot test-contest-token [{"name":"contest"`
	)
	for _, tc := range []struct {
		name            string
		env             []map[string]string
		status, contest bool
		puts            []string
	}{
		{"both off", nil, false, false, nil},
		{"status bot only", []map[string]string{shared, status}, true, false, []string{statusPut}},
		// The old contest channel setting alone does not send contests through the status bot.
		{"status bot and a contest channel", []map[string]string{shared, status, {"DISCORD_CONTEST_CHANNEL_ID": "6"}}, true, false, []string{statusPut}},
		{"contest bot only", []map[string]string{shared, contest}, false, true, []string{contestPut}},
		{"both", []map[string]string{shared, status, contest}, true, true, []string{statusPut, contestPut}},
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
			s.startDiscord("https://dash.example.com/api/calendar/callback")
			if (s.statusBot != nil) != tc.status || (s.contestBot != nil) != tc.contest {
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
		})
	}
	select {
	case put := <-puts:
		t.Fatalf("unexpected registration %s", put)
	default:
	}
}

func TestDashboardPage(t *testing.T) {
	if got := dashboardPage("https://dash.example.com/api/calendar/callback", "/server"); got != "https://dash.example.com/#/server" {
		t.Fatalf("status page = %q", got)
	}
	if got := dashboardPage("https://dash.example.com/api/calendar/callback", "/hackathons/progress"); got != "https://dash.example.com/#/hackathons/progress" {
		t.Fatalf("harness page = %q", got)
	}
}
