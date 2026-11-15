package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func resetGoogleToken() {
	googleToken.mu.Lock()
	googleToken.value = ""
	googleToken.expires = time.Time{}
	googleToken.mu.Unlock()
}

func setCalendarEnv(t *testing.T, tokenURL, baseURL string) {
	t.Helper()
	resetGoogleToken()
	t.Cleanup(resetGoogleToken)
	t.Setenv("GOOGLE_CLIENT_ID", "cid")
	t.Setenv("GOOGLE_CLIENT_SECRET", "csecret")
	t.Setenv("GOOGLE_REFRESH_TOKEN", "rtoken")
	t.Setenv("GOOGLE_TOKEN_URL", tokenURL)
	t.Setenv("GOOGLE_CALENDAR_BASE_URL", baseURL)
}

func getCalendar(query string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/calendar/events"+query, nil)
	rec := httptest.NewRecorder()
	listCalendarEvents(rec, req)
	return rec
}

func TestCalendarNotConfigured(t *testing.T) {
	resetGoogleToken()
	t.Setenv("GOOGLE_CLIENT_ID", "")
	t.Setenv("GOOGLE_CLIENT_SECRET", "")
	t.Setenv("GOOGLE_REFRESH_TOKEN", "")
	t.Setenv("GOOGLE_CALENDAR_ICS_URL", "")
	if rec := getCalendar(""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
}

func TestCalendarInvalidDays(t *testing.T) {
	for _, q := range []string{"?days=0", "?days=61", "?days=abc"} {
		if rec := getCalendar(q); rec.Code != http.StatusBadRequest {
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
	setCalendarEnv(t, token.URL, cal.URL)

	var events []CalendarEvent
	for range 2 {
		rec := getCalendar("?days=7")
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
	setCalendarEnv(t, token.URL, cal.URL)
	rec := getCalendar("")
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
	setCalendarEnv(t, token.URL, cal.URL)
	rec := getCalendar("")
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
