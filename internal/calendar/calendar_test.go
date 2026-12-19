package calendar

import (
	"encoding/json"
	"io"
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
	"dashboard/internal/store"
	"dashboard/internal/testutil"
)

// newTestServer returns a calendar server on a fresh database and a handler of account sub-a,
// which has no calendar grant.
func newTestServer(t *testing.T, path string) (*Server, http.Handler) {
	t.Helper()
	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	google, tokens := testutil.OAuth(t)
	s := New(db, google, tokens)
	return s, testutil.AsUser(s.routes(), testutil.AddUser(t, db, "sub-a", "a@example.com"))
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	s.Register(mux, testutil.Authed)
	return mux
}

// calendarSession stores the calendar grant refresh for account sub, as the consent does, and returns a
// handler of account sub.
func calendarSession(t *testing.T, s *Server, sub, refresh string) http.Handler {
	t.Helper()
	var uid int64
	if err := s.db.QueryRow(`INSERT INTO users (google_sub, email, created_at) VALUES (?, ?, 0) ON CONFLICT (google_sub) DO UPDATE SET email = excluded.email RETURNING id`, sub, sub+"@example.com").Scan(&uid); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO google_tokens (user_id, refresh_token, updated_at) VALUES (?, ?, 0) ON CONFLICT (user_id) DO UPDATE SET refresh_token = excluded.refresh_token`, uid, s.tokens.SealGoogle(uid, refresh)); err != nil {
		t.Fatal(err)
	}
	return testutil.AsUser(s.routes(), uid)
}

func setCalendarEnv(t *testing.T, tokenURL, baseURL string) http.Handler {
	t.Helper()
	t.Setenv("GOOGLE_TOKEN_URL", tokenURL)
	t.Setenv("GOOGLE_CALENDAR_BASE_URL", baseURL)
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	return calendarSession(t, s, "sub-a", "rtoken")
}

func getCalendar(h http.Handler, query string) *httptest.ResponseRecorder {
	return testutil.Do(h, http.MethodGet, "/api/calendar/events"+query, "")
}

func TestCalendarNotConnected(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	testutil.Expect(t, getCalendar(h, ""), http.StatusForbidden)
}

func TestCalendarInvalidDays(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	for _, q := range []string{"?days=0", "?days=61", "?days=abc", "?past=-1", "?past=63", "?past=x"} {
		if rec := getCalendar(h, q); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400", q, rec.Code)
		}
	}
}

func TestCalendarPastStartsAtSeoulMidnight(t *testing.T) {
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"tok","expires_in":3600}`))
	}))
	defer token.Close()
	var timeMin atomic.Value
	cal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		timeMin.Store(r.URL.Query().Get("timeMin"))
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer cal.Close()
	h := setCalendarEnv(t, token.URL, cal.URL)

	before := time.Now()
	testutil.Expect(t, getCalendar(h, "?days=60&past=40"), http.StatusOK)
	after := time.Now()
	got, err := time.Parse(time.RFC3339, timeMin.Load().(string))
	if err != nil {
		t.Fatal(err)
	}
	// The Seoul date may roll over between before and after.
	want := func(at time.Time) time.Time {
		y, m, d := at.In(shared.Seoul).Date()
		return time.Date(y, m, d-40, 0, 0, 0, 0, shared.Seoul)
	}
	if !got.Equal(want(before)) && !got.Equal(want(after)) {
		t.Fatalf("timeMin = %s, want Seoul midnight 40 days ago (%s)", got, want(before))
	}

	testutil.Expect(t, getCalendar(h, "?days=7"), http.StatusOK)
	got, err = time.Parse(time.RFC3339, timeMin.Load().(string))
	if err != nil || got.Before(after.Add(-time.Second)) {
		t.Fatalf("timeMin without past = %v (%v), want now", got, err)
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
	if q["singleEvents"][0] != "true" || q["orderBy"][0] != "startTime" || q["maxResults"][0] != "2500" ||
		q["fields"][0] != calendarFields || q["timeMin"][0] == "" || q["timeMax"][0] == "" {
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
			shared.WriteJSON(w, 200, oauth.TokenResponse{AccessToken: "access-a", ExpiresIn: 3600})
		case "refresh-b":
			callsB.Add(1)
			shared.WriteJSON(w, 200, oauth.TokenResponse{AccessToken: "access-b", ExpiresIn: 3600})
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
		testutil.Expect(t, rec, 200)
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
			testutil.Expect(t, rec, tc.want)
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
	if _, err := s.db.Exec(`UPDATE google_tokens SET refresh_token = ?`, s.tokens.SealGoogle(999, "refresh-a")); err != nil {
		t.Fatal(err)
	}
	testutil.Expect(t, getCalendar(h, ""), 403)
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
		shared.WriteJSON(w, 200, oauth.TokenResponse{AccessToken: "access-a", ExpiresIn: 3600})
	}))
	defer token.Close()
	cal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "private upstream detail", 401) }))
	defer cal.Close()
	h := setCalendarEnv(t, token.URL, cal.URL)
	for range 2 {
		rec := getCalendar(h, "")
		testutil.Expect(t, rec, 502)
		if strings.Contains(rec.Body.String(), "private upstream detail") {
			t.Fatal("upstream detail leaked")
		}
	}
	if calls.Load() != 2 {
		t.Fatal("unauthorized access token was reused")
	}
}

func TestCalendarWrites(t *testing.T) {
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"tok123","expires_in":3600}`))
	}))
	defer token.Close()
	type call struct{ method, path, body string }
	var calls []call
	cal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		calls = append(calls, call{r.Method, r.URL.EscapedPath(), string(raw)})
		if r.Header.Get("Authorization") != "Bearer tok123" {
			http.Error(w, "no auth", http.StatusUnauthorized)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/gone"):
			http.Error(w, "gone", http.StatusGone)
		case strings.HasSuffix(r.URL.Path, "/readonly"):
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":403,"errors":[{"reason":"insufficientPermissions"}],"status":"PERMISSION_DENIED"}}`))
		case strings.HasSuffix(r.URL.Path, "/quota"):
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":403,"errors":[{"reason":"rateLimitExceeded"}]}}`))
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			var in googleEventBody
			_ = json.Unmarshal(raw, &in)
			out := googleEvent{ID: "new1", Status: "confirmed", Location: in.Location}
			if in.Summary != nil {
				out.Summary = *in.Summary
			}
			if in.Start.Date != nil {
				out.Start.Date, out.End.Date = *in.Start.Date, *in.End.Date
			} else {
				out.Start.DateTime, out.End.DateTime = *in.Start.DateTime, *in.End.DateTime
			}
			if r.Method == http.MethodPost {
				w.WriteHeader(http.StatusOK)
			}
			_ = json.NewEncoder(w).Encode(out)
		}
	}))
	defer cal.Close()
	h := setCalendarEnv(t, token.URL, cal.URL)

	rec := doJSON(h, http.MethodPost, "/api/calendar/events", `{"title":"  Study ","start":"2026-11-20T09:00:00+09:00","end":"2026-11-20T10:30:00+09:00","allDay":false,"location":"Lib"}`)
	testutil.Expect(t, rec, http.StatusCreated)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"id":"new1","title":"Study","start":"2026-11-20T09:00:00+09:00","end":"2026-11-20T10:30:00+09:00","allDay":false,"location":"Lib"}` {
		t.Fatalf("created = %s", got)
	}
	if c := calls[0]; c.method != http.MethodPost || c.path != "/calendars/primary/events" ||
		c.body != `{"summary":"Study","location":"Lib","start":{"date":null,"dateTime":"2026-11-20T09:00:00+09:00"},"end":{"date":null,"dateTime":"2026-11-20T10:30:00+09:00"}}` {
		t.Fatalf("create call = %+v", c)
	}

	// Switching to all-day clears dateTime explicitly; a recurring instance id is kept as is.
	rec = doJSON(h, http.MethodPatch, "/api/calendar/events/abc_20261120T000000Z", `{"title":"Trip","start":"2026-11-21","end":"2026-11-23","allDay":true,"location":""}`)
	testutil.Expect(t, rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"id":"new1","title":"Trip","start":"2026-11-21","end":"2026-11-23","allDay":true}` {
		t.Fatalf("updated = %s", got)
	}
	if c := calls[1]; c.method != http.MethodPatch || c.path != "/calendars/primary/events/abc_20261120T000000Z" ||
		c.body != `{"summary":"Trip","location":"","start":{"date":"2026-11-21","dateTime":null},"end":{"date":"2026-11-23","dateTime":null}}` {
		t.Fatalf("update call = %+v", c)
	}

	// Moving an untitled event keeps it untitled instead of storing the placeholder.
	testutil.Expect(t, doJSON(h, http.MethodPatch, "/api/calendar/events/u1", `{"title":"(제목 없음)","start":"2026-11-21","end":"2026-11-22","allDay":true,"location":""}`), http.StatusOK)
	if c := calls[len(calls)-1]; c.body != `{"location":"","start":{"date":"2026-11-21","dateTime":null},"end":{"date":"2026-11-22","dateTime":null}}` {
		t.Fatalf("untitled move call = %+v", c)
	}

	testutil.Expect(t, testutil.Do(h, http.MethodDelete, "/api/calendar/events/abc", ""), http.StatusNoContent)
	if c := calls[3]; c.method != http.MethodDelete || c.path != "/calendars/primary/events/abc" {
		t.Fatalf("delete call = %+v", c)
	}

	testutil.Expect(t, testutil.Do(h, http.MethodDelete, "/api/calendar/events/gone", ""), http.StatusNotFound)
	testutil.Expect(t, testutil.Do(h, http.MethodDelete, "/api/calendar/events/readonly", ""), http.StatusForbidden)
	testutil.Expect(t, testutil.Do(h, http.MethodDelete, "/api/calendar/events/quota", ""), http.StatusBadGateway)

	sent := len(calls)
	for _, bad := range []string{
		`{"title":" ","start":"2026-11-21","end":"2026-11-22","allDay":true}`,
		`{"title":"X","start":"2026-11-22","end":"2026-11-22","allDay":true}`,
		`{"title":"X","start":"2026-11-21T10:00:00+09:00","end":"2026-11-21T09:00:00+09:00","allDay":false}`,
		`{"title":"X","start":"2026-11-21","end":"2026-11-22","allDay":false}`,
		`{"title":"X","start":"2026-11-21T10:00:00+09:00","end":"2026-11-21T11:00:00+09:00","allDay":true}`,
		`{"title":"` + strings.Repeat("가", 501) + `","start":"2026-11-21","end":"2026-11-22","allDay":true}`,
		`not json`,
	} {
		testutil.Expect(t, doJSON(h, http.MethodPost, "/api/calendar/events", bad), http.StatusBadRequest)
	}
	testutil.Expect(t, doJSON(h, http.MethodPatch, "/api/calendar/events/a.b", `{"title":"X","start":"2026-11-21","end":"2026-11-22","allDay":true}`), http.StatusBadRequest)
	// A JSON body sent as a form (text/plain) is refused.
	testutil.Expect(t, testutil.Do(h, http.MethodPost, "/api/calendar/events", `{"title":"X","start":"2026-11-21","end":"2026-11-22","allDay":true}`), http.StatusUnsupportedMediaType)
	testutil.Expect(t, testutil.Do(h, http.MethodDelete, "/api/calendar/events/a%2Fb", ""), http.StatusBadRequest)
	if len(calls) != sent {
		t.Fatalf("invalid input reached Google: %+v", calls[sent:])
	}
}

func TestCalendarWriteNotConnected(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	testutil.Expect(t, doJSON(h, http.MethodPost, "/api/calendar/events", `{"title":"X","start":"2026-11-21","end":"2026-11-22","allDay":true}`), http.StatusForbidden)
	testutil.Expect(t, testutil.Do(h, http.MethodDelete, "/api/calendar/events/abc", ""), http.StatusForbidden)
}

func doJSON(h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// consent starts the calendar consent as h and returns its state cookie and the consent URL's query.
func consent(t *testing.T, h http.Handler) (*http.Cookie, url.Values) {
	t.Helper()
	rec := testutil.Do(h, http.MethodGet, "/api/calendar/connect", "")
	testutil.Expect(t, rec, http.StatusSeeOther)
	u, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	cookie := testutil.ResponseCookie(t, rec, oauthCookieName)
	testutil.AssertAuthCookie(t, cookie, 600)
	return cookie, u.Query()
}

// comeBack answers the consent as Google does, with cookie (nil: none) and query.
func comeBack(t *testing.T, h http.Handler, cookie *http.Cookie, query url.Values) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/calendar/callback?"+query.Encode(), nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	testutil.Expect(t, rec, http.StatusSeeOther)
	if rec.Header().Get("Location") != "/#/dashboard" || testutil.ResponseCookie(t, rec, oauthCookieName).MaxAge != -1 {
		t.Fatalf("callback went to %q", rec.Header().Get("Location"))
	}
}

// The consent asks for the calendar only, with PKCE, at the configured redirect URL. Its callback
// stores the refresh token for the account that came back and the calendar reads with it at once;
// a callback with a wrong state, without the cookie, refused by the user or without the calendar
// scope or a refresh token stores nothing.
func TestCalendarConnect(t *testing.T) {
	var exchanges atomic.Int32
	answer := oauth.TokenResponse{AccessToken: "access-1", ExpiresIn: 3600, RefreshToken: "refresh-1", Scope: calendarScope}
	var form url.Values
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		exchanges.Add(1)
		_ = r.ParseForm()
		form = r.PostForm
		shared.WriteJSON(w, http.StatusOK, answer)
	}))
	defer token.Close()
	cal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer access-1" {
			http.Error(w, "no auth", http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `{"items":[]}`)
	}))
	defer cal.Close()
	t.Setenv("GOOGLE_TOKEN_URL", token.URL)
	t.Setenv("GOOGLE_CALENDAR_BASE_URL", cal.URL)
	s, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	rows := func() (n int) {
		t.Helper()
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM google_tokens`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	cookie, q := consent(t, h)
	for key, want := range map[string]string{
		"client_id": "cid", "redirect_uri": "https://dash.test/api/calendar/callback", "response_type": "code",
		"scope": calendarScope, "access_type": "offline", "prompt": "select_account consent", "code_challenge_method": "S256",
	} {
		if q.Get(key) != want {
			t.Fatalf("%s = %q, want %q", key, q.Get(key), want)
		}
	}
	code := url.Values{"code": {"auth-code"}, "state": {q.Get("state")}}
	comeBack(t, h, cookie, url.Values{"code": {"auth-code"}, "state": {"wrong-" + q.Get("state")}})
	comeBack(t, h, nil, code)
	comeBack(t, h, cookie, url.Values{"error": {"access_denied"}, "state": {q.Get("state")}})
	if exchanges.Load() != 0 || rows() != 0 {
		t.Fatalf("rejected callbacks: %d exchanges, %d grants", exchanges.Load(), rows())
	}
	for name, refused := range map[string]oauth.TokenResponse{
		"no calendar scope": {AccessToken: "access-1", ExpiresIn: 3600, RefreshToken: "refresh-1", Scope: "openid email"},
		"no refresh token":  {AccessToken: "access-1", ExpiresIn: 3600, Scope: calendarScope},
	} {
		answer = refused
		comeBack(t, h, cookie, code)
		if rows() != 0 {
			t.Fatalf("%s: grant stored", name)
		}
	}
	testutil.Expect(t, getCalendar(h, ""), http.StatusForbidden)

	answer = oauth.TokenResponse{AccessToken: "access-1", ExpiresIn: 3600, RefreshToken: "refresh-1", Scope: "openid " + calendarScope}
	comeBack(t, h, cookie, code)
	_, verifier, _ := strings.Cut(cookie.Value, ".")
	if form.Get("grant_type") != "authorization_code" || form.Get("code") != "auth-code" || form.Get("code_verifier") != verifier ||
		form.Get("redirect_uri") != "https://dash.test/api/calendar/callback" || form.Get("client_secret") != "csecret" {
		t.Fatal("token exchange lacks the code, verifier, redirect or client")
	}
	var uid int64
	var sealed []byte
	if err := s.db.QueryRow(`SELECT user_id, refresh_token FROM google_tokens`).Scan(&uid, &sealed); err != nil {
		t.Fatal(err)
	}
	if refresh, err := s.tokens.OpenGoogle(uid, sealed); err != nil || refresh != "refresh-1" || uid != 1 {
		t.Fatalf("stored grant of account %d: %v", uid, err)
	}
	// The access token of the exchange is used: no refresh on the first read.
	before := exchanges.Load()
	if rec := getCalendar(h, ""); rec.Code != http.StatusOK || exchanges.Load() != before {
		t.Fatalf("calendar after connect = %d, %d more token requests", rec.Code, exchanges.Load()-before)
	}
}
