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

func resetICSCache() {
	icsCache.mu.Lock()
	icsCache.url, icsCache.body, icsCache.fetched = "", nil, time.Time{}
	icsCache.mu.Unlock()
}

// clearCalendarEnv unsets every calendar source so a test selects exactly one.
func clearCalendarEnv(t *testing.T) {
	t.Helper()
	t.Setenv("GOOGLE_CLIENT_ID", "")
	t.Setenv("GOOGLE_CLIENT_SECRET", "")
	t.Setenv("GOOGLE_REFRESH_TOKEN", "")
	t.Setenv("GOOGLE_CALENDAR_ICS_URL", "")
}

// useICSURL points the handler at rawURL; plain http is allowed for httptest servers.
func useICSURL(t *testing.T, rawURL string) {
	t.Helper()
	clearCalendarEnv(t)
	resetICSCache()
	t.Cleanup(resetICSCache)
	prev := icsAllowInsecure
	icsAllowInsecure = true
	t.Cleanup(func() { icsAllowInsecure = prev })
	t.Setenv("GOOGLE_CALENDAR_ICS_URL", rawURL)
}

func useICSFeed(t *testing.T, body string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/calendar")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	useICSURL(t, srv.URL+"/secret/basic.ics")
}

func icsFeed(events ...string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//test//EN\r\n" + strings.Join(events, "") + "END:VCALENDAR\r\n"
}

func vevent(lines ...string) string {
	return "BEGIN:VEVENT\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VEVENT\r\n"
}

func getICSEvents(t *testing.T, query string) []CalendarEvent {
	t.Helper()
	rec := getCalendar(query)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content type = %q", ct)
	}
	var events []CalendarEvent
	if err := json.Unmarshal(rec.Body.Bytes(), &events); err != nil {
		t.Fatal(err)
	}
	return events
}

// utcDay returns UTC midnight n days from today plus hour hours.
func utcDay(n, hour int) time.Time {
	return time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, n).Add(time.Duration(hour) * time.Hour)
}

func icsUTC(t time.Time) string { return t.UTC().Format("20060102T150405Z") }

func TestICSAllDayAndTimedUTC(t *testing.T) {
	local := time.Now()
	allStart, allEnd := local.AddDate(0, 0, 3), local.AddDate(0, 0, 4)
	start := utcDay(1, 10)
	useICSFeed(t, icsFeed(
		vevent("UID:allday-1", "DTSTART;VALUE=DATE:"+allStart.Format("20060102"), "DTEND;VALUE=DATE:"+allEnd.Format("20060102")),
		vevent("UID:timed-1", "SUMMARY:Lecture", "LOCATION:Room 1", "DTSTART:"+icsUTC(start), "DTEND:"+icsUTC(start.Add(time.Hour))),
		vevent("UID:past-1", "SUMMARY:Past", "DTSTART:"+icsUTC(utcDay(-3, 10)), "DTEND:"+icsUTC(utcDay(-3, 11))),
		vevent("UID:far-1", "SUMMARY:Far", "DTSTART:"+icsUTC(utcDay(30, 10)), "DTEND:"+icsUTC(utcDay(30, 11))),
		vevent("UID:nostart", "SUMMARY:Broken"),
	))
	events := getICSEvents(t, "")
	if len(events) != 2 {
		t.Fatalf("events = %+v, want 2", events)
	}
	timed, allDay := events[0], events[1]
	if timed.ID != "timed-1" || timed.AllDay || timed.Title != "Lecture" || timed.Location != "Room 1" ||
		timed.Start != start.Format(time.RFC3339) || timed.End != start.Add(time.Hour).Format(time.RFC3339) {
		t.Fatalf("timed = %+v", timed)
	}
	if !strings.HasSuffix(timed.Start, "Z") {
		t.Fatalf("UTC start should keep Z: %q", timed.Start)
	}
	if allDay.ID != "allday-1" || !allDay.AllDay || allDay.Title != untitledEvent ||
		allDay.Start != allStart.Format("2006-01-02") || allDay.End != allEnd.Format("2006-01-02") {
		t.Fatalf("all-day = %+v", allDay)
	}
}

func TestICSDuration(t *testing.T) {
	start := utcDay(1, 10)
	allStart := time.Now().AddDate(0, 0, 4)
	useICSFeed(t, icsFeed(
		vevent("UID:d1", "SUMMARY:Timed", "DTSTART:"+icsUTC(start), "DURATION:PT1H30M"),
		vevent("UID:d2", "SUMMARY:Span", "DTSTART;VALUE=DATE:"+allStart.Format("20060102"), "DURATION:P2D"),
	))
	events := getICSEvents(t, "")
	if len(events) != 2 {
		t.Fatalf("events = %+v", events)
	}
	if want := start.Add(90 * time.Minute).Format(time.RFC3339); events[0].End != want {
		t.Fatalf("timed end = %q, want %q", events[0].End, want)
	}
	if want := allStart.AddDate(0, 0, 2).Format("2006-01-02"); !events[1].AllDay || events[1].End != want {
		t.Fatalf("all-day end = %+v, want %q", events[1], want)
	}
}

func TestICSTZID(t *testing.T) {
	seoul, err := time.LoadLocation("Asia/Seoul")
	if err != nil {
		t.Fatal(err)
	}
	d := time.Now().In(seoul).AddDate(0, 0, 2).Format("20060102")
	iso := time.Now().In(seoul).AddDate(0, 0, 2).Format("2006-01-02")
	useICSFeed(t, icsFeed(
		vevent("UID:kr", "SUMMARY:Seoul", "DTSTART;TZID=Asia/Seoul:"+d+"T090000", "DTEND;TZID=Asia/Seoul:"+d+"T103000"),
		vevent("UID:unk", "SUMMARY:Unknown", "DTSTART;TZID=Nowhere/Land:"+d+"T120000", "DTEND;TZID=Nowhere/Land:"+d+"T130000"),
	))
	events := getICSEvents(t, "")
	if len(events) != 2 {
		t.Fatalf("events = %+v", events)
	}
	byID := map[string]CalendarEvent{}
	for _, e := range events {
		byID[e.ID] = e
	}
	if e := byID["kr"]; e.Start != iso+"T09:00:00+09:00" || e.End != iso+"T10:30:00+09:00" {
		t.Fatalf("seoul event = %+v", e)
	}
	if e := byID["unk"]; e.Start != iso+"T12:00:00Z" || e.End != iso+"T13:00:00Z" {
		t.Fatalf("unknown-zone event should be UTC: %+v", e)
	}
}

func TestICSFloatingTimeUsesLocalZone(t *testing.T) {
	got, ok := parseICSTime(icsProp{params: map[string]string{}}, "20260101T090000")
	if !ok || got.date || !got.t.Equal(time.Date(2026, 1, 1, 9, 0, 0, 0, time.Local)) {
		t.Fatalf("floating = %+v ok=%v", got, ok)
	}
}

func TestICSWeeklyByDay(t *testing.T) {
	seoul, err := time.LoadLocation("Asia/Seoul")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	y, m, d := now.In(seoul).Date()
	dtstart := time.Date(y, m, d-28, 9, 0, 0, 0, seoul)
	useICSFeed(t, icsFeed(vevent(
		"UID:weekly",
		"SUMMARY:Class",
		"DTSTART;TZID=Asia/Seoul:"+dtstart.Format("20060102T150405"),
		"DTEND;TZID=Asia/Seoul:"+dtstart.Add(time.Hour).Format("20060102T150405"),
		"RRULE:FREQ=WEEKLY;BYDAY=MO,WE",
	)))

	var want []string
	windowEnd := now.AddDate(0, 0, defaultCalendarDays)
	for k := -1; k <= 16; k++ {
		c := time.Date(y, m, d+k, 9, 0, 0, 0, seoul)
		if (c.Weekday() == time.Monday || c.Weekday() == time.Wednesday) &&
			!c.Before(dtstart) && c.Before(windowEnd) && c.Add(time.Hour).After(now) {
			want = append(want, c.Format(time.RFC3339))
		}
	}
	if len(want) < 3 {
		t.Fatalf("test setup: only %d expected occurrences", len(want))
	}
	events := getICSEvents(t, "")
	if len(events) != len(want) {
		t.Fatalf("got %d events %+v, want %v", len(events), events, want)
	}
	for i, e := range events {
		if e.Start != want[i] || e.ID != "weekly_"+e.Start || e.Title != "Class" {
			t.Fatalf("event %d = %+v, want start %s", i, e, want[i])
		}
	}
}

func TestICSMonthlyByMonthDay(t *testing.T) {
	var target time.Time
	for k := 1; k <= 6; k++ {
		if c := utcDay(k, 10); c.Day() <= 28 {
			target = c
			break
		}
	}
	dtstart := time.Date(target.Year(), target.Month()-3, target.Day(), 10, 0, 0, 0, time.UTC)
	useICSFeed(t, icsFeed(vevent(
		"UID:monthly", "SUMMARY:Rent",
		"DTSTART:"+icsUTC(dtstart), "DTEND:"+icsUTC(dtstart.Add(time.Hour)),
		"RRULE:FREQ=MONTHLY;BYMONTHDAY="+strings.TrimLeft(target.Format("02"), "0"),
	)))
	events := getICSEvents(t, "")
	if len(events) != 1 || events[0].Start != target.Format(time.RFC3339) {
		t.Fatalf("events = %+v, want one at %s", events, target.Format(time.RFC3339))
	}
}

func TestICSIntervalCountUntil(t *testing.T) {
	start := utcDay(1, 10)
	useICSFeed(t, icsFeed(
		vevent("UID:every2", "SUMMARY:Every2", "DTSTART:"+icsUTC(start), "DTEND:"+icsUTC(start.Add(time.Hour)),
			"RRULE:FREQ=DAILY;INTERVAL=2;COUNT=3"),
		vevent("UID:until", "SUMMARY:Until", "DTSTART:"+icsUTC(start), "DTEND:"+icsUTC(start.Add(time.Hour)),
			"RRULE:FREQ=DAILY;UNTIL="+icsUTC(utcDay(3, 23))),
	))
	counts := map[string]int{}
	for _, e := range getICSEvents(t, "") {
		counts[e.Title]++
	}
	if counts["Every2"] != 3 || counts["Until"] != 3 {
		t.Fatalf("counts = %v, want Every2=3 Until=3", counts)
	}
}

func TestICSUnsupportedAndNeverMatchingRules(t *testing.T) {
	start := utcDay(1, 10)
	useICSFeed(t, icsFeed(
		vevent("UID:hourly", "SUMMARY:Hourly", "DTSTART:"+icsUTC(start), "DTEND:"+icsUTC(start.Add(time.Hour)),
			"RRULE:FREQ=HOURLY;COUNT=5"),
		vevent("UID:never", "SUMMARY:Never", "DTSTART:"+icsUTC(start), "DTEND:"+icsUTC(start.Add(time.Hour)),
			"RRULE:FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=30"),
	))
	events := getICSEvents(t, "")
	if len(events) != 1 || events[0].Title != "Hourly" || events[0].ID != "hourly" {
		t.Fatalf("events = %+v, want only the single Hourly occurrence", events)
	}
}

func TestICSExdate(t *testing.T) {
	start := utcDay(1, 10)
	useICSFeed(t, icsFeed(vevent(
		"UID:daily", "SUMMARY:Daily",
		"DTSTART:"+icsUTC(start), "DTEND:"+icsUTC(start.Add(time.Hour)),
		"RRULE:FREQ=DAILY;COUNT=4",
		"EXDATE:"+icsUTC(utcDay(2, 10)),
	)))
	events := getICSEvents(t, "")
	var got []string
	for _, e := range events {
		got = append(got, e.Start)
	}
	want := []string{utcDay(1, 10).Format(time.RFC3339), utcDay(3, 10).Format(time.RFC3339), utcDay(4, 10).Format(time.RFC3339)}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("starts = %v, want %v", got, want)
	}
}

func TestICSRecurrenceIDOverride(t *testing.T) {
	start := utcDay(1, 10)
	moved := utcDay(2, 15)
	useICSFeed(t, icsFeed(
		vevent("UID:standup", "SUMMARY:Standup", "DTSTART:"+icsUTC(start), "DTEND:"+icsUTC(start.Add(time.Hour)),
			"RRULE:FREQ=DAILY;COUNT=3"),
		vevent("UID:standup", "RECURRENCE-ID:"+icsUTC(utcDay(2, 10)), "SUMMARY:Moved",
			"DTSTART:"+icsUTC(moved), "DTEND:"+icsUTC(moved.Add(time.Hour))),
	))
	events := getICSEvents(t, "")
	if len(events) != 3 {
		t.Fatalf("events = %+v, want 3", events)
	}
	if events[0].Title != "Standup" || events[1].Title != "Moved" || events[2].Title != "Standup" {
		t.Fatalf("titles = %q %q %q", events[0].Title, events[1].Title, events[2].Title)
	}
	if events[1].Start != moved.Format(time.RFC3339) {
		t.Fatalf("override start = %q, want %q", events[1].Start, moved.Format(time.RFC3339))
	}
	ids := map[string]bool{}
	for _, e := range events {
		ids[e.ID] = true
	}
	if len(ids) != 3 {
		t.Fatalf("ids are not unique: %+v", events)
	}
}

func TestICSCancelledSkipped(t *testing.T) {
	start := utcDay(1, 10)
	useICSFeed(t, icsFeed(
		vevent("UID:gone", "SUMMARY:Gone", "STATUS:CANCELLED", "DTSTART:"+icsUTC(start), "DTEND:"+icsUTC(start.Add(time.Hour))),
		vevent("UID:kept", "SUMMARY:Kept", "STATUS:CONFIRMED", "DTSTART:"+icsUTC(start), "DTEND:"+icsUTC(start.Add(time.Hour))),
		vevent("UID:series", "SUMMARY:Series", "DTSTART:"+icsUTC(start), "DTEND:"+icsUTC(start.Add(time.Hour)),
			"RRULE:FREQ=DAILY;COUNT=2"),
		vevent("UID:series", "RECURRENCE-ID:"+icsUTC(utcDay(2, 10)), "STATUS:CANCELLED", "SUMMARY:Series",
			"DTSTART:"+icsUTC(utcDay(2, 10)), "DTEND:"+icsUTC(utcDay(2, 11))),
	))
	counts := map[string]int{}
	for _, e := range getICSEvents(t, "") {
		counts[e.Title]++
	}
	if counts["Gone"] != 0 || counts["Kept"] != 1 || counts["Series"] != 1 {
		t.Fatalf("counts = %v, want Kept=1 Series=1 Gone=0", counts)
	}
}

func TestICSFoldedLinesAndEscapedText(t *testing.T) {
	start := utcDay(1, 10)
	feed := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:fold\r\n" +
		"SUMMARY:Team\\, sync\\; a\\nb \\\\ end and a long title that is folded\r\n  across lines\r\n" +
		"LOCATION:Room 1\\, Build\r\n ing A\r\n" +
		"DTSTART:" + icsUTC(start) + "\r\nDTEND:" + icsUTC(start.Add(time.Hour)) + "\r\n" +
		"BEGIN:VALARM\r\nACTION:DISPLAY\r\nSUMMARY:Alarm text\r\nTRIGGER:-PT10M\r\nEND:VALARM\r\n" +
		"END:VEVENT\r\nEND:VCALENDAR\r\n"
	useICSFeed(t, feed)
	events := getICSEvents(t, "")
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	if want := "Team, sync; a\nb \\ end and a long title that is folded across lines"; events[0].Title != want {
		t.Fatalf("title = %q, want %q", events[0].Title, want)
	}
	if events[0].Location != "Room 1, Building A" {
		t.Fatalf("location = %q", events[0].Location)
	}
}

func TestICSNonHTTPSRejected(t *testing.T) {
	clearCalendarEnv(t)
	resetICSCache()
	t.Cleanup(resetICSCache)
	for _, u := range []string{"http://example.invalid/secret.ics", "ftp://example.invalid/secret.ics", "file:///etc/passwd", "https:///nohost.ics", "not a url"} {
		t.Setenv("GOOGLE_CALENDAR_ICS_URL", u)
		rec := getCalendar("")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%q: status = %d, want 503", u, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "example.invalid") {
			t.Fatalf("%q: response leaks url: %q", u, rec.Body.String())
		}
	}
}

func TestICSUpstreamErrorDoesNotExposeResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private-upstream-detail", http.StatusInternalServerError)
	}))
	defer srv.Close()
	useICSURL(t, srv.URL+"/secret/basic.ics")
	rec := getCalendar("")
	body := rec.Body.String()
	if rec.Code != http.StatusBadGateway || strings.Contains(body, "private-upstream-detail") ||
		strings.Contains(body, "secret/basic.ics") || strings.Contains(body, strings.TrimPrefix(srv.URL, "http://")) {
		t.Fatalf("status = %d body = %q", rec.Code, body)
	}
}

func TestICSNonCalendarBodyIsBadGateway(t *testing.T) {
	useICSFeed(t, "<html>private-login-page</html>")
	rec := getCalendar("")
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "private-login-page") {
		t.Fatalf("status = %d body = %q", rec.Code, rec.Body.String())
	}
}

func TestICSInvalidDays(t *testing.T) {
	useICSFeed(t, icsFeed())
	if rec := getCalendar("?days=61"); rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if rec := getCalendar(""); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("empty feed: status = %d body = %q", rec.Code, rec.Body.String())
	}
}

func TestICSFeedIsCached(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write([]byte(icsFeed()))
	}))
	defer srv.Close()
	useICSURL(t, srv.URL+"/secret/basic.ics")
	for range 3 {
		getICSEvents(t, "")
	}
	if n := atomic.LoadInt32(&hits); n != 1 {
		t.Fatalf("upstream hits = %d, want 1", n)
	}
}

func TestCalendarGoogleSourceWinsOverICS(t *testing.T) {
	var icsHits, calHits int32
	ics := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&icsHits, 1)
		_, _ = w.Write([]byte(icsFeed()))
	}))
	defer ics.Close()
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"t","expires_in":3600}`))
	}))
	defer token.Close()
	cal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calHits, 1)
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer cal.Close()

	useICSURL(t, ics.URL+"/secret/basic.ics")
	setCalendarEnv(t, token.URL, cal.URL) // sets the Google vars after useICSURL cleared them

	if rec := getCalendar(""); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if atomic.LoadInt32(&calHits) != 1 || atomic.LoadInt32(&icsHits) != 0 {
		t.Fatalf("google hits = %d, ics hits = %d; want 1 and 0", calHits, icsHits)
	}
}
