// Package calendar reads and writes the primary Google Calendar an account connected, with the
// grant its consent stored (google_tokens).
package calendar

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"dashboard/internal/oauth"
	"dashboard/internal/shared"
)

const (
	defaultGoogleCalendarBaseURL = "https://www.googleapis.com/calendar/v3"
	defaultCalendarDays          = 14
	maxCalendarDays              = 60
	maxCalendarPast              = 62
	// Google's page maximum; with calendarFields the window (past and ahead) fits one page.
	calendarMaxResults      = "2500"
	calendarFields          = "items(id,status,summary,location,start,end)"
	maxCalendarUpstreamBody = 4 << 20
	untitledEvent           = "(제목 없음)"

	calendarScope = "https://www.googleapis.com/auth/calendar.events"
	// Grants given before calendar writes existed; they still read the calendar.
	calendarReadonlyScope = "https://www.googleapis.com/auth/calendar.events.readonly"
	oauthCookieName       = "__Host-dashboard_calendar_oauth"
	// afterConsent is where the callback returns: the calendar widget shows the events, or its
	// connect prompt again when the consent did not store a grant.
	afterConsent = "/#/dashboard"
)

var googleClient = &http.Client{Timeout: 15 * time.Second}

// Server serves /api/calendar/*.
type Server struct {
	db     *sql.DB
	google *oauth.Google
	tokens oauth.Sealer
	// access keeps each account's access token in memory only.
	access oauth.AccessTokens[int64]
}

func New(db *sql.DB, google *oauth.Google, tokens oauth.Sealer) *Server {
	return &Server{db: db, google: google, tokens: tokens}
}

func (s *Server) Register(mux *http.ServeMux, authed func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	mux.HandleFunc("GET /api/calendar/connect", authed(s.connect))
	mux.HandleFunc("GET "+oauth.CalendarCallbackPath, authed(s.callback))
	mux.HandleFunc("GET /api/calendar/events", authed(s.listCalendarEvents))
	mux.HandleFunc("POST /api/calendar/events", authed(s.createCalendarEvent))
	mux.HandleFunc("PATCH /api/calendar/events/{id}", authed(s.updateCalendarEvent))
	mux.HandleFunc("DELETE /api/calendar/events/{id}", authed(s.deleteCalendarEvent))
}

// connect sends the browser to Google's consent page for the calendar scope.
func (s *Server) connect(w http.ResponseWriter, r *http.Request, _ int64) {
	p := oauth.NewPKCE()
	u, err := s.google.AuthURL(s.google.RedirectURL(), calendarScope, p)
	if err != nil {
		http.Error(w, "calendar connect unavailable", http.StatusInternalServerError)
		return
	}
	p.SetCookie(w, oauthCookieName)
	http.Redirect(w, r, u, http.StatusSeeOther)
}

// callback stores the refresh token of a consent that granted the calendar as the account's
// grant, replacing an earlier one. Whatever happened, the browser returns to the dashboard; the
// log names the step that failed.
func (s *Server) callback(w http.ResponseWriter, r *http.Request, uid int64) {
	oauth.SetCookie(w, oauthCookieName, "", -1)
	defer http.Redirect(w, r, afterConsent, http.StatusSeeOther)
	q := r.URL.Query()
	if q.Get("error") != "" {
		return
	}
	verifier, ok := oauth.CallbackVerifier(r, oauthCookieName)
	if !ok {
		return
	}
	resp, err := s.google.PostToken(r.Context(), url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "redirect_uri": {s.google.RedirectURL()}, "code_verifier": {verifier}})
	if err != nil {
		log.Print("calendar connect: token exchange unavailable")
		return
	}
	var tok oauth.TokenResponse
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, maxCalendarUpstreamBody)).Decode(&tok)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || decodeErr != nil || tok.AccessToken == "" {
		log.Printf("calendar connect: token exchange status %d", resp.StatusCode)
		return
	}
	granted := false
	for _, scope := range strings.Fields(tok.Scope) {
		granted = granted || scope == calendarScope || scope == calendarReadonlyScope
	}
	if !granted || tok.RefreshToken == "" {
		log.Print("calendar connect: token exchange lacks scope or refresh token")
		return
	}
	if _, err := s.db.ExecContext(r.Context(), `INSERT INTO google_tokens (user_id, refresh_token, updated_at) VALUES (?, ?, ?) ON CONFLICT (user_id) DO UPDATE SET refresh_token = excluded.refresh_token, updated_at = excluded.updated_at`,
		uid, s.tokens.SealGoogle(uid, tok.RefreshToken), shared.NowMillis()); err != nil {
		log.Print("calendar connect: database failure")
		return
	}
	s.access.Put(uid, tok.AccessToken, tok.ExpiresIn)
}

// CalendarEvent is the event shape served to the web client.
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

type googleEvent struct {
	ID       string          `json:"id"`
	Status   string          `json:"status"`
	Summary  string          `json:"summary"`
	Location string          `json:"location"`
	Start    googleEventTime `json:"start"`
	End      googleEventTime `json:"end"`
}

type googleEventsResponse struct {
	Items []googleEvent `json:"items"`
}

// fromGoogle converts a Google event; false for cancelled events or unknown time shapes.
func fromGoogle(it googleEvent) (CalendarEvent, bool) {
	if it.Status == "cancelled" {
		return CalendarEvent{}, false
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
		return CalendarEvent{}, false
	}
	return ev, true
}

var errCalendarUpstream = errors.New("calendar upstream failure")
var errCalendarNotConnected = errors.New("calendar not connected")

func (s *Server) calendarAccessToken(ctx context.Context, uid int64) (string, error) {
	if value, ok := s.access.Get(uid); ok {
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
	refreshToken, err := s.tokens.OpenGoogle(uid, sealed)
	if err != nil {
		return "", s.disconnectCalendar(ctx, uid)
	}
	resp, err := s.google.PostToken(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}})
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
	var out oauth.TokenResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxCalendarUpstreamBody)).Decode(&out); err != nil || out.AccessToken == "" {
		return "", errCalendarUpstream
	}
	s.access.Put(uid, out.AccessToken, out.ExpiresIn)
	return out.AccessToken, nil
}

func (s *Server) disconnectCalendar(ctx context.Context, uid int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM google_tokens WHERE user_id = ?`, uid); err != nil {
		return errCalendarUpstream
	}
	s.access.Drop(uid)
	return errCalendarNotConnected
}

// listCalendarEvents serves primary-calendar events from now, or from the start of the Seoul
// day `past` days ago, until `days` days from now.
func (s *Server) listCalendarEvents(w http.ResponseWriter, r *http.Request, uid int64) {
	days, ok := queryInt(r, "days", defaultCalendarDays, 1, maxCalendarDays)
	if !ok {
		http.Error(w, "invalid days", http.StatusBadRequest)
		return
	}
	past, ok := queryInt(r, "past", -1, 0, maxCalendarPast)
	if !ok {
		http.Error(w, "invalid past", http.StatusBadRequest)
		return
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
	from := now
	if past >= 0 {
		y, m, d := now.In(shared.Seoul).Date()
		from = time.Date(y, m, d-past, 0, 0, 0, 0, shared.Seoul)
	}
	q := url.Values{
		"singleEvents": {"true"},
		"orderBy":      {"startTime"},
		"timeMin":      {from.Format(time.RFC3339)},
		"timeMax":      {now.AddDate(0, 0, days).Format(time.RFC3339)},
		"maxResults":   {calendarMaxResults},
		"fields":       {calendarFields},
	}
	endpoint := shared.EnvOr("GOOGLE_CALENDAR_BASE_URL", defaultGoogleCalendarBaseURL) + "/calendars/primary/events?" + q.Encode()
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
			s.access.Drop(uid)
		}
		// A grant without calendar scope (e.g. Gmail-only consent) must connect again.
		if resp.StatusCode == http.StatusForbidden && insufficientScope(resp.Body) {
			http.Error(w, "calendar not connected", http.StatusForbidden)
			return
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
		if ev, ok := fromGoogle(it); ok {
			events = append(events, ev)
		}
	}
	sort.SliceStable(events, func(i, j int) bool { return eventLess(events[i], events[j]) })

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(events)
}

// queryInt reads an optional integer query value in [lo, hi]; missing gives def.
func queryInt(r *http.Request, name string, def, lo, hi int) (int, bool) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		return 0, false
	}
	return n, true
}

// eventLess groups events by their Asia/Seoul calendar day, all-day events
// first within a day, then timed events by start instant. Invalid starts sort
// last and retain their input order, as do events with equivalent starts.
func eventLess(a, b CalendarEvent) bool {
	loc := shared.Seoul
	layoutA, layoutB := time.RFC3339, time.RFC3339
	if a.AllDay {
		layoutA = shared.DateLayout
	}
	if b.AllDay {
		layoutB = shared.DateLayout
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

const (
	maxCalendarWriteBody = 64 << 10
	maxEventTitleRunes   = 500
	maxEventPlaceRunes   = 1000
)

// Google event ids are base32hex; recurring instances append "_<timestamp>".
var calendarEventIDRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,1000}$`)

// CalendarEventInput is the body of event creation and update.
type CalendarEventInput struct {
	Title    string `json:"title"`
	Start    string `json:"start"`
	End      string `json:"end"`
	AllDay   bool   `json:"allDay"`
	Location string `json:"location"`
}

func validEventInput(in CalendarEventInput) bool {
	title := strings.TrimSpace(in.Title)
	if title == "" || utf8.RuneCountInString(title) > maxEventTitleRunes || utf8.RuneCountInString(in.Location) > maxEventPlaceRunes {
		return false
	}
	layout := time.RFC3339
	if in.AllDay {
		layout = shared.DateLayout
	}
	start, err := time.Parse(layout, in.Start)
	if err != nil {
		return false
	}
	end, err := time.Parse(layout, in.End)
	return err == nil && end.After(start)
}

// googleEventTimeOut sends the unused field as null so an update can switch
// between an all-day and a timed event.
type googleEventTimeOut struct {
	Date     *string `json:"date"`
	DateTime *string `json:"dateTime"`
}

type googleEventBody struct {
	// Summary is left out for the untitled placeholder so moving or editing an
	// untitled event does not store "(제목 없음)" as its title.
	Summary  *string            `json:"summary,omitempty"`
	Location string             `json:"location"`
	Start    googleEventTimeOut `json:"start"`
	End      googleEventTimeOut `json:"end"`
}

func toGoogle(in CalendarEventInput) googleEventBody {
	start, end := in.Start, in.End
	body := googleEventBody{Location: strings.TrimSpace(in.Location)}
	if title := strings.TrimSpace(in.Title); title != untitledEvent {
		body.Summary = &title
	}
	if in.AllDay {
		body.Start.Date, body.End.Date = &start, &end
	} else {
		body.Start.DateTime, body.End.DateTime = &start, &end
	}
	return body
}

func readEventInput(w http.ResponseWriter, r *http.Request) (CalendarEventInput, bool) {
	var in CalendarEventInput
	if mediaType, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); strings.TrimSpace(mediaType) != "application/json" {
		http.Error(w, "body must be application/json", http.StatusUnsupportedMediaType)
		return in, false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxCalendarWriteBody)).Decode(&in); err != nil || !validEventInput(in) {
		http.Error(w, "invalid event", http.StatusBadRequest)
		return in, false
	}
	return in, true
}

func eventIDFromPath(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if !calendarEventIDRe.MatchString(id) {
		http.Error(w, "invalid event id", http.StatusBadRequest)
		return "", false
	}
	return id, true
}

// insufficientScope reports whether a Google 403 means the stored grant lacks
// write access (granted before writes existed), as opposed to quota errors.
func insufficientScope(body io.Reader) bool {
	var failure struct {
		Error struct {
			Errors []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
			Details []struct {
				Reason string `json:"reason"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.NewDecoder(io.LimitReader(body, maxCalendarUpstreamBody)).Decode(&failure) != nil {
		return false
	}
	for _, e := range failure.Error.Errors {
		if e.Reason == "insufficientPermissions" {
			return true
		}
	}
	for _, d := range failure.Error.Details {
		if d.Reason == "ACCESS_TOKEN_SCOPE_INSUFFICIENT" {
			return true
		}
	}
	return false
}

// writeCalendar sends one write to the primary calendar and maps failures to
// 403 (connect again), 404 (event gone) or 502. On success it returns the
// response, which the caller closes.
func (s *Server) writeCalendar(w http.ResponseWriter, r *http.Request, uid int64, method, path string, body any) (*http.Response, bool) {
	token, err := s.calendarAccessToken(r.Context(), uid)
	if errors.Is(err, errCalendarNotConnected) {
		http.Error(w, "calendar not connected", http.StatusForbidden)
		return nil, false
	}
	if err != nil {
		http.Error(w, "calendar upstream error", http.StatusBadGateway)
		return nil, false
	}
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			shared.InternalError(w, "encode calendar event", err)
			return nil, false
		}
		reader = bytes.NewReader(encoded)
	}
	endpoint := shared.EnvOr("GOOGLE_CALENDAR_BASE_URL", defaultGoogleCalendarBaseURL) + "/calendars/primary/events" + path
	req, err := http.NewRequestWithContext(r.Context(), method, endpoint, reader)
	if err != nil {
		http.Error(w, "calendar upstream error", http.StatusBadGateway)
		return nil, false
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := googleClient.Do(req)
	if err != nil {
		http.Error(w, "calendar upstream error", http.StatusBadGateway)
		return nil, false
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp, true
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		s.access.Drop(uid)
		http.Error(w, "calendar upstream error", http.StatusBadGateway)
	case resp.StatusCode == http.StatusForbidden && insufficientScope(resp.Body):
		http.Error(w, "calendar not connected", http.StatusForbidden)
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		http.Error(w, "event not found", http.StatusNotFound)
	default:
		http.Error(w, "calendar upstream error", http.StatusBadGateway)
	}
	return nil, false
}

// respondEvent relays the event Google returned after a create or update.
func respondEvent(w http.ResponseWriter, resp *http.Response, status int) {
	defer resp.Body.Close()
	var out googleEvent
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxCalendarUpstreamBody)).Decode(&out); err != nil {
		http.Error(w, "calendar upstream error", http.StatusBadGateway)
		return
	}
	ev, ok := fromGoogle(out)
	if !ok {
		http.Error(w, "calendar upstream error", http.StatusBadGateway)
		return
	}
	shared.WriteJSON(w, status, ev)
}

func (s *Server) createCalendarEvent(w http.ResponseWriter, r *http.Request, uid int64) {
	in, ok := readEventInput(w, r)
	if !ok {
		return
	}
	if resp, ok := s.writeCalendar(w, r, uid, http.MethodPost, "", toGoogle(in)); ok {
		respondEvent(w, resp, http.StatusCreated)
	}
}

// updateCalendarEvent patches title, place and time only; other fields such as
// the description and attendees stay as they are. One recurring instance id
// changes only that occurrence.
func (s *Server) updateCalendarEvent(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := eventIDFromPath(w, r)
	if !ok {
		return
	}
	in, ok := readEventInput(w, r)
	if !ok {
		return
	}
	if resp, ok := s.writeCalendar(w, r, uid, http.MethodPatch, "/"+url.PathEscape(id), toGoogle(in)); ok {
		respondEvent(w, resp, http.StatusOK)
	}
}

func (s *Server) deleteCalendarEvent(w http.ResponseWriter, r *http.Request, uid int64) {
	id, ok := eventIDFromPath(w, r)
	if !ok {
		return
	}
	if resp, ok := s.writeCalendar(w, r, uid, http.MethodDelete, "/"+url.PathEscape(id), nil); ok {
		resp.Body.Close()
		w.WriteHeader(http.StatusNoContent)
	}
}
