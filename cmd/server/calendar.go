package main

import (
	"context"
	"database/sql"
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
	dateLayout                   = "2006-01-02"
)

var googleClient = &http.Client{Timeout: 15 * time.Second}
var seoul = loadSeoul()

func loadSeoul() *time.Location {
	loc, err := time.LoadLocation("Asia/Seoul")
	if err != nil {
		return time.UTC
	}
	return loc
}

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

// accessTokens keeps each account's access token in memory only.
type accessTokens struct {
	mu     sync.Mutex
	byUser map[int64]accessToken
}

type accessToken struct {
	value   string
	expires time.Time
}

func (c *accessTokens) get(uid int64) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	token := c.byUser[uid]
	return token.value, token.value != "" && time.Now().Before(token.expires)
}

func (c *accessTokens) put(uid int64, value string, expires time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byUser == nil {
		c.byUser = make(map[int64]accessToken)
	}
	c.byUser[uid] = accessToken{value, expires}
}

func (c *accessTokens) drop(uid int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.byUser, uid)
}

var errCalendarUpstream = errors.New("calendar upstream failure")
var errCalendarNotConnected = errors.New("calendar not connected")

func envOr(key, fallback string) string {
	if v := strings.TrimRight(os.Getenv(key), "/"); v != "" {
		return v
	}
	return fallback
}

func (s *server) calendarAccessToken(ctx context.Context, uid int64) (string, error) {
	if value, ok := s.tokens.get(uid); ok {
		return value, nil
	}
	var sealed []byte
	err := s.db.QueryRowContext(ctx, `SELECT refresh_token FROM google_tokens WHERE user_id = ?`, uid).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errCalendarNotConnected
	}
	if err != nil {
		return "", errCalendarUpstream
	}
	refreshToken, err := s.auth.open(uid, sealed)
	if err != nil {
		return "", s.disconnectCalendar(ctx, uid)
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {s.auth.clientID},
		"client_secret": {s.auth.clientSecret},
		"refresh_token": {refreshToken},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, envOr("GOOGLE_TOKEN_URL", defaultGoogleTokenURL), strings.NewReader(form.Encode()))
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
		if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized {
			var failure struct {
				Error string `json:"error"`
			}
			if json.NewDecoder(io.LimitReader(resp.Body, maxCalendarUpstreamBody)).Decode(&failure) == nil && failure.Error == "invalid_grant" {
				return "", s.disconnectCalendar(ctx, uid)
			}
		}
		return "", errCalendarUpstream
	}
	var out googleTokenResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxCalendarUpstreamBody)).Decode(&out); err != nil || out.AccessToken == "" {
		return "", errCalendarUpstream
	}
	s.tokens.put(uid, out.AccessToken, time.Now().Add(time.Duration(out.ExpiresIn)*time.Second-calendarTokenSkew))
	return out.AccessToken, nil
}

func (s *server) disconnectCalendar(ctx context.Context, uid int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM google_tokens WHERE user_id = ?`, uid); err != nil {
		return errCalendarUpstream
	}
	s.tokens.drop(uid)
	return errCalendarNotConnected
}

// listCalendarEvents serves upcoming primary-calendar events (read-only).
func (s *server) listCalendarEvents(w http.ResponseWriter, r *http.Request, uid int64) {
	days := defaultCalendarDays
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxCalendarDays {
			http.Error(w, "invalid days", http.StatusBadRequest)
			return
		}
		days = n
	}

	token, err := s.calendarAccessToken(r.Context(), uid)
	if errors.Is(err, errCalendarNotConnected) {
		http.Error(w, "calendar not connected", http.StatusForbidden)
		return
	}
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
			s.tokens.drop(uid)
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
	loc := seoul
	layoutA, layoutB := time.RFC3339, time.RFC3339
	if a.AllDay {
		layoutA = dateLayout
	}
	if b.AllDay {
		layoutB = dateLayout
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
