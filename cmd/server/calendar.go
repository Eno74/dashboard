package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultGoogleTokenURL        = "https://oauth2.googleapis.com/token"
	defaultGoogleCalendarBaseURL = "https://www.googleapis.com/calendar/v3"
	defaultCalendarDays          = 14
	maxCalendarDays              = 60
	calendarMaxResults           = "250"
	calendarTokenSkew            = time.Minute
	maxCalendarUpstreamBody      = 4 << 20
	untitledEvent                = "(제목 없음)"
)

var googleClient = &http.Client{Timeout: 15 * time.Second}

// CalendarEvent is the read-only event shape served to the web client.
// Timed events use RFC 3339; all-day events use YYYY-MM-DD with an exclusive end.
type CalendarEvent struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Start    string `json:"start"`
	End      string `json:"end"`
	AllDay   bool   `json:"allDay"`
	Location string `json:"location,omitempty"`
}

type googleEventTime struct {
	DateTime string `json:"dateTime"`
	Date     string `json:"date"`
}

type googleEventsResponse struct {
	Items []struct {
		ID       string          `json:"id"`
		Status   string          `json:"status"`
		Summary  string          `json:"summary"`
		Location string          `json:"location"`
		Start    googleEventTime `json:"start"`
		End      googleEventTime `json:"end"`
	} `json:"items"`
}

// googleToken caches the OAuth access token in memory only.
var googleToken struct {
	mu      sync.Mutex
	value   string
	expires time.Time
}

var errCalendarUpstream = errors.New("calendar upstream failure")

func envOr(key, fallback string) string {
	if v := strings.TrimRight(os.Getenv(key), "/"); v != "" {
		return v
	}
	return fallback
}

// accessToken returns a cached access token or refreshes it with the refresh token.
func accessToken(r *http.Request, clientID, clientSecret, refreshToken string) (string, error) {
	googleToken.mu.Lock()
	defer googleToken.mu.Unlock()
	if googleToken.value != "" && time.Now().Before(googleToken.expires) {
		return googleToken.value, nil
	}

	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {clientID},
		"client_secret": {clientSecret},
		"refresh_token": {refreshToken},
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, envOr("GOOGLE_TOKEN_URL", defaultGoogleTokenURL), strings.NewReader(form.Encode()))
	if err != nil {
		return "", errCalendarUpstream
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := googleClient.Do(req)
	if err != nil {
		return "", errCalendarUpstream
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errCalendarUpstream
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxCalendarUpstreamBody)).Decode(&out); err != nil || out.AccessToken == "" {
		return "", errCalendarUpstream
	}
	googleToken.value = out.AccessToken
	googleToken.expires = time.Now().Add(time.Duration(out.ExpiresIn)*time.Second - calendarTokenSkew)
	return out.AccessToken, nil
}

// listCalendarEvents serves upcoming primary-calendar events (read-only).
// Source: the Google Calendar API when GOOGLE_CLIENT_ID, GOOGLE_CLIENT_SECRET and
// GOOGLE_REFRESH_TOKEN are all set (overrides: GOOGLE_TOKEN_URL, GOOGLE_CALENDAR_BASE_URL);
// otherwise a Google Calendar secret iCal address in GOOGLE_CALENDAR_ICS_URL (see ical.go).
func listCalendarEvents(w http.ResponseWriter, r *http.Request) {
	days := defaultCalendarDays
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxCalendarDays {
			http.Error(w, "invalid days", http.StatusBadRequest)
			return
		}
		days = n
	}

	clientID := os.Getenv("GOOGLE_CLIENT_ID")
	clientSecret := os.Getenv("GOOGLE_CLIENT_SECRET")
	refreshToken := os.Getenv("GOOGLE_REFRESH_TOKEN")
	if clientID == "" || clientSecret == "" || refreshToken == "" {
		if icsURL := os.Getenv("GOOGLE_CALENDAR_ICS_URL"); icsURL != "" {
			serveICSCalendar(w, r, icsURL, days)
			return
		}
		http.Error(w, "calendar not configured", http.StatusServiceUnavailable)
		return
	}

	token, err := accessToken(r, clientID, clientSecret, refreshToken)
	if err != nil {
		http.Error(w, "calendar upstream error", http.StatusBadGateway)
		return
	}

	now := time.Now()
	q := url.Values{
		"singleEvents": {"true"},
		"orderBy":      {"startTime"},
		"timeMin":      {now.Format(time.RFC3339)},
		"timeMax":      {now.AddDate(0, 0, days).Format(time.RFC3339)},
		"maxResults":   {calendarMaxResults},
	}
	endpoint := envOr("GOOGLE_CALENDAR_BASE_URL", defaultGoogleCalendarBaseURL) + "/calendars/primary/events?" + q.Encode()
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		http.Error(w, "calendar upstream error", http.StatusBadGateway)
		return
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := googleClient.Do(req)
	if err != nil {
		http.Error(w, "calendar upstream error", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusUnauthorized {
			googleToken.mu.Lock()
			googleToken.value = ""
			googleToken.mu.Unlock()
		}
		http.Error(w, "calendar upstream error", http.StatusBadGateway)
		return
	}
	var in googleEventsResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxCalendarUpstreamBody)).Decode(&in); err != nil {
		http.Error(w, "calendar upstream error", http.StatusBadGateway)
		return
	}

	events := make([]CalendarEvent, 0, len(in.Items))
	for _, it := range in.Items {
		if it.Status == "cancelled" {
			continue
		}
		ev := CalendarEvent{ID: it.ID, Title: it.Summary, Location: it.Location}
		if ev.Title == "" {
			ev.Title = untitledEvent
		}
		switch {
		case it.Start.DateTime != "" && it.End.DateTime != "":
			ev.Start, ev.End = it.Start.DateTime, it.End.DateTime
		case it.Start.Date != "" && it.End.Date != "":
			ev.Start, ev.End, ev.AllDay = it.Start.Date, it.End.Date, true
		default:
			continue
		}
		events = append(events, ev)
	}
	sort.SliceStable(events, func(i, j int) bool { return eventLess(events[i], events[j]) })

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(events)
}

// eventLess groups events by their Asia/Seoul calendar day, all-day events
// first within a day, then timed events by start instant. Invalid starts sort
// last and retain their input order, as do events with equivalent starts.
func eventLess(a, b CalendarEvent) bool {
	loc := loadICSZone("Asia/Seoul")
	layoutA, layoutB := time.RFC3339, time.RFC3339
	if a.AllDay {
		layoutA = outDateLayout
	}
	if b.AllDay {
		layoutB = outDateLayout
	}
	ta, errA := time.ParseInLocation(layoutA, a.Start, loc)
	tb, errB := time.ParseInLocation(layoutB, b.Start, loc)
	if errA != nil || errB != nil {
		return errA == nil && errB != nil
	}
	ya, ma, da := ta.In(loc).Date()
	yb, mb, db := tb.In(loc).Date()
	dayA, dayB := ya*10000+int(ma)*100+da, yb*10000+int(mb)*100+db
	if dayA != dayB {
		return dayA < dayB
	}
	if a.AllDay != b.AllDay {
		return a.AllDay
	}
	return ta.Before(tb)
}
