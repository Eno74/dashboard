package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func calendarSession(t *testing.T, s *server, sub, refresh string) http.Handler {
	t.Helper()
	token, err := s.signIn(context.Background(), sub, sub+"@example.com", googleTokenResponse{RefreshToken: refresh, Scope: calendarScope}, "")
	if err != nil {
		t.Fatal(err)
	}
	return withSession(s.routes(), token)
}

func setCalendarEnv(t *testing.T, tokenURL, baseURL string) http.Handler {
	t.Helper()
	t.Setenv("GOOGLE_TOKEN_URL", tokenURL)
	t.Setenv("GOOGLE_CALENDAR_BASE_URL", baseURL)
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	return calendarSession(t, s, "sub-a", "rtoken")
}

func getCalendar(h http.Handler, query string) *httptest.ResponseRecorder {
	return do(h, http.MethodGet, "/api/calendar/events"+query, "")
}

func TestCalendarNotConnected(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	expect(t, getCalendar(h, ""), http.StatusForbidden)
}

func TestCalendarInvalidDays(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	for _, q := range []string{"?days=0", "?days=61", "?days=abc"} {
		if rec := getCalendar(h, q); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400", q, rec.Code)
		}
	}
}

func TestCalendarEventsMappingAndTokenReuse(t *testing.T) {
	var tokenCalls int32
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&tokenCalls, 1)
		_ = r.ParseForm()
		if r.Method != http.MethodPost || r.PostForm.Get("grant_type") != "refresh_token" ||
			r.PostForm.Get("client_id") != "cid" || r.PostForm.Get("client_secret") != "csecret" ||
			r.PostForm.Get("refresh_token") != "rtoken" {
			http.Error(w, "bad token request", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"tok123","expires_in":3600}`))
	}))
	defer token.Close()

	var lastQuery atomic.Value
	var lastAuth atomic.Value
	var lastPath atomic.Value
	cal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastQuery.Store(map[string][]string(r.URL.Query()))
		lastAuth.Store(r.Header.Get("Authorization"))
		lastPath.Store(r.URL.Path)
		_, _ = w.Write([]byte(`{"items":[
			{"id":"b","status":"confirmed","summary":"Lecture","location":"Room 1","start":{"dateTime":"2026-11-16T09:00:00+09:00"},"end":{"dateTime":"2026-11-16T10:00:00+09:00"}},
			{"id":"c","status":"cancelled","summary":"Gone","start":{"dateTime":"2026-11-16T11:00:00+09:00"},"end":{"dateTime":"2026-11-16T12:00:00+09:00"}},
			{"id":"a","status":"confirmed","start":{"date":"2026-11-16"},"end":{"date":"2026-11-17"}},
			{"id":"utc","status":"confirmed","summary":"Early","start":{"dateTime":"2026-11-15T23:30:00Z"},"end":{"dateTime":"2026-11-16T00:00:00Z"}}
		]}`))
	}))
	defer cal.Close()
	h := setCalendarEnv(t, token.URL, cal.URL)

	var events []CalendarEvent
	for range 2 {
		rec := getCalendar(h, "?days=7")
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Fatalf("content type = %q", ct)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &events); err != nil {
			t.Fatal(err)
		}
	}
	if n := atomic.LoadInt32(&tokenCalls); n != 1 {
		t.Fatalf("token endpoint calls = %d, want 1", n)
	}
	if got := lastAuth.Load().(string); got != "Bearer tok123" {
		t.Fatalf("Authorization = %q", got)
	}
	if got := lastPath.Load().(string); got != "/calendars/primary/events" {
		t.Fatalf("path = %q", got)
	}
	q := lastQuery.Load().(map[string][]string)
	if q["singleEvents"][0] != "true" || q["orderBy"][0] != "startTime" || q["maxResults"][0] != "250" || q["timeMin"][0] == "" || q["timeMax"][0] == "" {
		t.Fatalf("unexpected upstream query: %v", q)
	}

	if len(events) != 3 {
		t.Fatalf("events = %+v, want 3 (cancelled skipped)", events)
	}
	allDay, early, timed := events[0], events[1], events[2]
	if allDay.ID != "a" || !allDay.AllDay || allDay.Title != "(제목 없음)" || allDay.Start != "2026-11-16" || allDay.End != "2026-11-17" {
		t.Fatalf("all-day event = %+v", allDay)
	}
	if early.ID != "utc" || early.AllDay || early.Start != "2026-11-15T23:30:00Z" || early.End != "2026-11-16T00:00:00Z" {
		t.Fatalf("early UTC event = %+v", early)
	}
	if timed.ID != "b" || timed.AllDay || timed.Title != "Lecture" || timed.Location != "Room 1" || timed.Start != "2026-11-16T09:00:00+09:00" {
		t.Fatalf("timed event = %+v", timed)
	}
}

func TestCalendarEmptyIsArray(t *testing.T) {
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"t","expires_in":3600}`))
	}))
	defer token.Close()
	cal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer cal.Close()
	h := setCalendarEnv(t, token.URL, cal.URL)
	rec := getCalendar(h, "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("status = %d body = %q, want 200 []", rec.Code, rec.Body.String())
	}
}

func TestCalendarUpstreamErrorDoesNotExposeResponse(t *testing.T) {
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"t","expires_in":3600}`))
	}))
	defer token.Close()
	cal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private upstream detail", http.StatusInternalServerError)
	}))
	defer cal.Close()
	h := setCalendarEnv(t, token.URL, cal.URL)
	rec := getCalendar(h, "")
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "private upstream detail") {
		t.Fatalf("status = %d body = %q", rec.Code, rec.Body.String())
	}
}

func TestEventLessSeoulDayAndInstant(t *testing.T) {
	// Equal ranks must compare equivalent; every lower rank must sort first.
	// UTC dates can differ from the Seoul day used for all-day precedence.
	cases := []struct {
		name   string
		start  string
		allDay bool
		rank   int
	}{
		{"previous day", "2026-11-15T23:30:00+09:00", false, 0},
		{"all day", "2026-11-16", true, 1},
		{"same all day", "2026-11-16", true, 1},
		{"midnight UTC", "2026-11-15T15:00:00Z", false, 2},
		{"midnight KST", "2026-11-16T00:00:00+09:00", false, 2},
		{"early UTC", "2026-11-15T23:30:00Z", false, 3},
		{"morning KST", "2026-11-16T09:00:00+09:00", false, 4},
		{"late morning UTC", "2026-11-16T01:00:00Z", false, 5},
		{"late KST", "2026-11-16T23:30:00+09:00", false, 6},
		{"next all day", "2026-11-17", true, 7},
		{"next midnight UTC", "2026-11-16T15:00:00Z", false, 8},
		{"empty", "", false, 9},
		{"short", "bad", false, 9},
		{"invalid timestamp", "2026-11-16Tinvalid", false, 9},
		{"invalid day", "2026-02-30", true, 9},
		{"timestamp marked all day", "2026-11-16T09:00:00+09:00", true, 9},
		{"date marked timed", "2026-11-16", false, 9},
	}
	for _, zone := range []*time.Location{
		time.UTC,
		time.FixedZone("test-west", -8*60*60),
		time.FixedZone("test-east", 14*60*60),
	} {
		t.Run(zone.String(), func(t *testing.T) {
			previous := time.Local
			time.Local = zone
			t.Cleanup(func() { time.Local = previous })
			for _, a := range cases {
				for _, b := range cases {
					got := eventLess(
						CalendarEvent{Start: a.start, AllDay: a.allDay},
						CalendarEvent{Start: b.start, AllDay: b.allDay},
					)
					if want := a.rank < b.rank; got != want {
						t.Errorf("eventLess(%s, %s) = %t, want %t", a.name, b.name, got, want)
					}
				}
			}
		})
	}
}

func TestCalendarAccountTokensAreIsolated(t *testing.T) {
	var callsA, callsB atomic.Int32
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.Form.Get("refresh_token") {
		case "refresh-a":
			callsA.Add(1)
			writeJSON(w, 200, googleTokenResponse{AccessToken: "access-a", ExpiresIn: 3600})
		case "refresh-b":
			callsB.Add(1)
			writeJSON(w, 200, googleTokenResponse{AccessToken: "access-b", ExpiresIn: 3600})
		default:
			http.Error(w, "wrong account", 400)
		}
	}))
	defer token.Close()
	cal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer access-")
		_, _ = w.Write([]byte(`{"items":[{"id":"` + id + `","start":{"date":"2026-11-16"},"end":{"date":"2026-11-17"}}]}`))
	}))
	defer cal.Close()
	t.Setenv("GOOGLE_TOKEN_URL", token.URL)
	t.Setenv("GOOGLE_CALENDAR_BASE_URL", cal.URL)
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	a, b := calendarSession(t, s, "sub-a", "refresh-a"), calendarSession(t, s, "sub-b", "refresh-b")
	for _, tc := range []struct {
		h  http.Handler
		id string
	}{{a, "a"}, {a, "a"}, {b, "b"}} {
		rec := getCalendar(tc.h, "")
		expect(t, rec, 200)
		if !strings.Contains(rec.Body.String(), `"id":"`+tc.id+`"`) {
			t.Fatal("calendar account mismatch")
		}
	}
	if callsA.Load() != 1 || callsB.Load() != 1 {
		t.Fatal("tokens were not cached separately")
	}
}

func TestCalendarRefreshFailures(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		body       string
		want, rows int
	}{
		{"invalid grant", 400, `{"error":"invalid_grant"}`, 403, 0},
		{"unauthorized grant", 401, `{"error":"invalid_grant"}`, 403, 0},
		{"upstream", 500, "private upstream detail", 502, 1},
		{"other bad request", 400, `{"error":"other"}`, 502, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer token.Close()
			t.Setenv("GOOGLE_TOKEN_URL", token.URL)
			s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
			h := calendarSession(t, s, "sub-a", "refresh-a")
			rec := getCalendar(h, "")
			expect(t, rec, tc.want)
			if strings.Contains(rec.Body.String(), "private upstream detail") {
				t.Fatal("upstream detail leaked")
			}
			var count int
			if err := s.db.QueryRow(`SELECT COUNT(*) FROM google_tokens`).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count != tc.rows {
				t.Fatalf("token rows = %d, want %d", count, tc.rows)
			}
		})
	}
}

func TestCalendarUnreadableTokenDisconnects(t *testing.T) {
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	h := calendarSession(t, s, "sub-a", "refresh-a")
	if _, err := s.db.Exec(`UPDATE google_tokens SET refresh_token = ?`, s.auth.seal(999, "refresh-a")); err != nil {
		t.Fatal(err)
	}
	expect(t, getCalendar(h, ""), 403)
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM google_tokens`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("unreadable token retained")
	}
}

func TestCalendarUnauthorizedDropsAccessToken(t *testing.T) {
	var calls atomic.Int32
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		writeJSON(w, 200, googleTokenResponse{AccessToken: "access-a", ExpiresIn: 3600})
	}))
	defer token.Close()
	cal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "private upstream detail", 401) }))
	defer cal.Close()
	h := setCalendarEnv(t, token.URL, cal.URL)
	for range 2 {
		rec := getCalendar(h, "")
		expect(t, rec, 502)
		if strings.Contains(rec.Body.String(), "private upstream detail") {
			t.Fatal("upstream detail leaked")
		}
	}
	if calls.Load() != 2 {
		t.Fatal("unauthorized access token was reused")
	}
}
