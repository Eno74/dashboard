package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // zone database for TZID lookups on hosts without one
)

// Read-only Google Calendar "secret address in iCal format" source.
// The URL is a secret: it is never logged and never returned to clients,
// and neither is any upstream body.

const (
	icsCacheTTL     = 60 * time.Second
	maxICSBody      = 8 << 20
	maxICSPeriods   = 20000 // hard cap on recurrence periods walked per event
	icsDateLayout   = "20060102"
	icsLocalLayout  = "20060102T150405"
	icsUTCLayout    = "20060102T150405Z"
	outDateLayout   = "2006-01-02"
	maxICSRedirects = 5
)

var (
	errICSNotConfigured = errors.New("calendar ics url not usable")
	errICSInsecure      = errors.New("calendar ics redirect is not https")
)

// icsAllowInsecure lets tests use plain-http httptest servers. Never set in production code.
var icsAllowInsecure bool

var icsClient = &http.Client{
	Timeout: 15 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" && !icsAllowInsecure {
			return errICSInsecure
		}
		if len(via) >= maxICSRedirects {
			return errors.New("too many redirects")
		}
		return nil
	},
}

// icsCache holds the last raw feed in memory only.
var icsCache struct {
	mu      sync.Mutex
	url     string
	body    []byte
	fetched time.Time
}

var icsZones sync.Map // TZID -> *time.Location (successful lookups only)

// fetchICS returns the raw feed, reusing a copy fetched within icsCacheTTL.
// Errors carry no URL or upstream detail.
func fetchICS(ctx context.Context, rawURL string) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" || !(u.Scheme == "https" || (icsAllowInsecure && u.Scheme == "http")) {
		return nil, errICSNotConfigured
	}

	icsCache.mu.Lock()
	defer icsCache.mu.Unlock()
	if icsCache.body != nil && icsCache.url == rawURL && time.Since(icsCache.fetched) < icsCacheTTL {
		return icsCache.body, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, errCalendarUpstream
	}
	req.Header.Set("Accept", "text/calendar, text/plain")
	resp, err := icsClient.Do(req)
	if err != nil {
		return nil, errCalendarUpstream
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errCalendarUpstream
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxICSBody+1))
	if err != nil || len(body) > maxICSBody {
		return nil, errCalendarUpstream
	}
	icsCache.url, icsCache.body, icsCache.fetched = rawURL, body, time.Now()
	return body, nil
}

// serveICSCalendar answers GET /api/calendar/events from an iCal feed.
func serveICSCalendar(w http.ResponseWriter, r *http.Request, rawURL string, days int) {
	body, err := fetchICS(r.Context(), rawURL)
	if err != nil {
		if errors.Is(err, errICSNotConfigured) {
			http.Error(w, "calendar not configured", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, "calendar upstream error", http.StatusBadGateway)
		return
	}
	events, err := icsCalendarEvents(string(body), time.Now(), days)
	if err != nil {
		http.Error(w, "calendar upstream error", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(events)
}

// icsTime is a DTSTART/DTEND/EXDATE/RECURRENCE-ID value. All-day values are
// UTC midnight of the date; timed values carry their own zone.
type icsTime struct {
	t    time.Time
	date bool
}

type icsEvent struct {
	uid, summary, location, status, rrule string
	start, end                            icsTime
	hasStart, hasEnd                      bool
	duration                              time.Duration
	hasDuration                           bool
	exdates                               []icsTime
	recID                                 icsTime
	hasRecID                              bool

	// Derived by finalize.
	allDay bool
	days   int           // all-day span in days
	dur    time.Duration // timed span
}

type icsProp struct {
	name   string
	params map[string]string
	value  string
}

// icsCalendarEvents parses a feed and returns occurrences overlapping [now, now+days].
func icsCalendarEvents(body string, now time.Time, days int) ([]CalendarEvent, error) {
	evs, err := parseICS(body)
	if err != nil {
		return nil, err
	}
	win := newICSWindow(now, days)

	overrides := make(map[string][]*icsEvent)
	for _, e := range evs {
		if e.hasRecID {
			overrides[e.uid] = append(overrides[e.uid], e)
		}
	}

	out := make([]CalendarEvent, 0, len(evs))
	for _, e := range evs {
		if e.hasRecID {
			// An override replaces the matching occurrence; it is placed by its own times.
			if e.status != "CANCELLED" && win.overlaps(e.start.t, e.occEnd(e.start.t), e.allDay) {
				out = append(out, e.calendarEvent(e.start.t, e.uid+"_"+formatICSTime(e.recID)))
			}
			continue
		}
		if e.status == "CANCELLED" {
			continue
		}
		rule, ok := parseICSRule(e.rrule)
		if !ok {
			if win.overlaps(e.start.t, e.occEnd(e.start.t), e.allDay) {
				out = append(out, e.calendarEvent(e.start.t, e.uid))
			}
			continue
		}
		expandICSRule(e, rule, win, func(s time.Time) {
			if e.excluded(s) || overridden(overrides[e.uid], s) {
				return
			}
			if win.overlaps(s, e.occEnd(s), e.allDay) {
				ce := e.calendarEvent(s, "")
				ce.ID = e.uid + "_" + ce.Start
				out = append(out, ce)
			}
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return eventLess(out[i], out[j]) })
	return out, nil
}

func overridden(list []*icsEvent, s time.Time) bool {
	for _, o := range list {
		if matchesICSTime(o.recID, s) {
			return true
		}
	}
	return false
}

func (e *icsEvent) excluded(s time.Time) bool {
	for _, x := range e.exdates {
		if matchesICSTime(x, s) {
			return true
		}
	}
	return false
}

// matchesICSTime compares a reference value with an occurrence start.
func matchesICSTime(ref icsTime, s time.Time) bool {
	if ref.date {
		return ref.t.Format(icsDateLayout) == s.Format(icsDateLayout)
	}
	return ref.t.Equal(s)
}

func formatICSTime(v icsTime) string {
	if v.date {
		return v.t.Format(outDateLayout)
	}
	return v.t.Format(time.RFC3339)
}

func (e *icsEvent) occEnd(start time.Time) time.Time {
	if e.allDay {
		return start.AddDate(0, 0, e.days)
	}
	return start.Add(e.dur)
}

func (e *icsEvent) calendarEvent(start time.Time, id string) CalendarEvent {
	end := e.occEnd(start)
	ce := CalendarEvent{ID: id, Title: e.summary, Location: e.location, AllDay: e.allDay}
	if ce.Title == "" {
		ce.Title = untitledEvent
	}
	if e.allDay {
		ce.Start, ce.End = start.Format(outDateLayout), end.Format(outDateLayout)
	} else {
		ce.Start, ce.End = start.Format(time.RFC3339), end.Format(time.RFC3339)
	}
	return ce
}

// finalize derives the span and reports whether the event is usable.
func (e *icsEvent) finalize() bool {
	if !e.hasStart {
		return false
	}
	e.allDay = e.start.date
	var d time.Duration
	switch {
	case e.hasEnd:
		d = e.end.t.Sub(e.start.t)
	case e.hasDuration:
		d = e.duration
	case e.allDay:
		d = 24 * time.Hour
	}
	if d < 0 {
		d = 0
	}
	if e.allDay {
		e.days = int((d + 24*time.Hour - 1) / (24 * time.Hour))
		if e.days < 1 {
			e.days = 1
		}
	} else {
		e.dur = d
	}
	return true
}

func (e *icsEvent) span() time.Duration {
	if e.allDay {
		return time.Duration(e.days) * 24 * time.Hour
	}
	return e.dur
}

// ---- Window ----

type icsWindow struct {
	start, end        time.Time
	firstDay, lastDay time.Time // UTC midnight of the local first and last window dates
}

func newICSWindow(now time.Time, days int) icsWindow {
	end := now.AddDate(0, 0, days)
	y, m, d := now.Date()
	ey, em, ed := end.Date()
	return icsWindow{
		start:    now,
		end:      end,
		firstDay: time.Date(y, m, d, 0, 0, 0, 0, time.UTC),
		lastDay:  time.Date(ey, em, ed, 0, 0, 0, 0, time.UTC),
	}
}

// overlaps reports whether [s, e) intersects the window. All-day values are
// compared by calendar date.
func (w icsWindow) overlaps(s, e time.Time, allDay bool) bool {
	if allDay {
		return e.After(w.firstDay) && !s.After(w.lastDay)
	}
	if !s.Before(w.end) {
		return false
	}
	return !s.Before(w.start) || e.After(w.start)
}

// past reports whether an occurrence starting at s is after the window.
func (w icsWindow) past(s time.Time, allDay bool) bool {
	if allDay {
		return s.After(w.lastDay)
	}
	return !s.Before(w.end)
}

// ---- Parsing ----

// parseICS extracts VEVENTs. It fails when the body is not an iCalendar feed.
func parseICS(body string) ([]*icsEvent, error) {
	var events []*icsEvent
	var cur *icsEvent
	depth := 0 // nesting of components (e.g. VALARM) inside the current VEVENT
	sawCalendar := false

	for _, line := range unfoldICS(body) {
		p, ok := parseICSLine(line)
		if !ok {
			continue
		}
		switch p.name {
		case "BEGIN":
			v := strings.ToUpper(strings.TrimSpace(p.value))
			switch {
			case cur != nil:
				depth++
			case v == "VCALENDAR":
				sawCalendar = true
			case v == "VEVENT":
				cur, depth = &icsEvent{}, 0
			}
		case "END":
			if cur == nil {
				continue
			}
			if depth > 0 {
				depth--
				continue
			}
			if strings.EqualFold(strings.TrimSpace(p.value), "VEVENT") {
				if cur.finalize() {
					if cur.uid == "" {
						cur.uid = "ics-" + strconv.Itoa(len(events))
					}
					events = append(events, cur)
				}
				cur = nil
			}
		default:
			if cur != nil && depth == 0 {
				applyICSProp(cur, p)
			}
		}
	}
	if !sawCalendar {
		return nil, errCalendarUpstream
	}
	return events, nil
}

func applyICSProp(e *icsEvent, p icsProp) {
	switch p.name {
	case "UID":
		e.uid = strings.TrimSpace(p.value)
	case "SUMMARY":
		e.summary = unescapeICSText(p.value)
	case "LOCATION":
		e.location = unescapeICSText(p.value)
	case "STATUS":
		e.status = strings.ToUpper(strings.TrimSpace(p.value))
	case "RRULE":
		e.rrule = p.value
	case "DTSTART":
		if t, ok := parseICSTime(p, p.value); ok {
			e.start, e.hasStart = t, true
		}
	case "DTEND":
		if t, ok := parseICSTime(p, p.value); ok {
			e.end, e.hasEnd = t, true
		}
	case "DURATION":
		if d, ok := parseICSDuration(p.value); ok {
			e.duration, e.hasDuration = d, true
		}
	case "RECURRENCE-ID":
		if t, ok := parseICSTime(p, p.value); ok {
			e.recID, e.hasRecID = t, true
		}
	case "EXDATE":
		for _, v := range strings.Split(p.value, ",") {
			if t, ok := parseICSTime(p, v); ok {
				e.exdates = append(e.exdates, t)
			}
		}
	}
}

// unfoldICS joins folded lines (continuations start with a space or tab).
func unfoldICS(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var lines []string
	var cur strings.Builder
	have := false
	flush := func() {
		if have {
			lines = append(lines, cur.String())
			cur.Reset()
			have = false
		}
	}
	for _, l := range strings.Split(s, "\n") {
		if l == "" {
			continue
		}
		if (l[0] == ' ' || l[0] == '\t') && have {
			cur.WriteString(l[1:])
			continue
		}
		flush()
		cur.WriteString(l)
		have = true
	}
	flush()
	return lines
}

// parseICSLine splits "NAME;PARAM=v;PARAM2="q:uoted":value".
func parseICSLine(line string) (icsProp, bool) {
	i := strings.IndexAny(line, ":;")
	if i <= 0 {
		return icsProp{}, false
	}
	p := icsProp{name: strings.ToUpper(line[:i]), params: map[string]string{}}
	rest := line[i:]
	for len(rest) > 0 && rest[0] == ';' {
		rest = rest[1:]
		inQuote := false
		j := 0
		for ; j < len(rest); j++ {
			c := rest[j]
			if c == '"' {
				inQuote = !inQuote
			} else if !inQuote && (c == ';' || c == ':') {
				break
			}
		}
		seg := rest[:j]
		rest = rest[j:]
		if k := strings.IndexByte(seg, '='); k > 0 {
			p.params[strings.ToUpper(seg[:k])] = strings.Trim(seg[k+1:], `"`)
		}
	}
	if rest == "" || rest[0] != ':' {
		return icsProp{}, false
	}
	p.value = rest[1:]
	return p, true
}

// unescapeICSText handles \n, \N, \, \; and \\ in TEXT values.
func unescapeICSText(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && i+1 < len(s) {
			i++
			if s[i] == 'n' || s[i] == 'N' {
				b.WriteByte('\n')
			} else {
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// loadICSZone resolves a TZID; unknown zones are treated as UTC.
func loadICSZone(name string) *time.Location {
	if v, ok := icsZones.Load(name); ok {
		return v.(*time.Location)
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	icsZones.Store(name, loc)
	return loc
}

// parseICSTime parses DATE, UTC (Z), TZID and floating date-times.
// Floating times use the server's local zone.
func parseICSTime(p icsProp, v string) (icsTime, bool) {
	v = strings.TrimSpace(v)
	if strings.EqualFold(p.params["VALUE"], "DATE") || len(v) == 8 {
		t, err := time.ParseInLocation(icsDateLayout, v, time.UTC)
		return icsTime{t: t, date: true}, err == nil
	}
	if strings.HasSuffix(v, "Z") {
		t, err := time.Parse(icsUTCLayout, v)
		return icsTime{t: t.UTC()}, err == nil
	}
	loc := time.Local
	if tz := p.params["TZID"]; tz != "" {
		loc = loadICSZone(tz)
	}
	t, err := time.ParseInLocation(icsLocalLayout, v, loc)
	return icsTime{t: t}, err == nil
}

// parseICSDuration parses RFC 5545 durations such as P1DT2H30M or P2W.
func parseICSDuration(s string) (time.Duration, bool) {
	s = strings.TrimSpace(s)
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg = s[0] == '-'
		s = s[1:]
	}
	if !strings.HasPrefix(s, "P") {
		return 0, false
	}
	var d time.Duration
	num, hasNum, inTime := 0, false, false
	for _, c := range s[1:] {
		switch {
		case c >= '0' && c <= '9':
			num = num*10 + int(c-'0')
			hasNum = true
			if num > 1_000_000 {
				return 0, false
			}
			continue
		case c == 'T':
			inTime = true
			continue
		}
		if !hasNum {
			return 0, false
		}
		n := time.Duration(num)
		switch {
		case c == 'W' && !inTime:
			d += n * 7 * 24 * time.Hour
		case c == 'D' && !inTime:
			d += n * 24 * time.Hour
		case c == 'H' && inTime:
			d += n * time.Hour
		case c == 'M' && inTime:
			d += n * time.Minute
		case c == 'S' && inTime:
			d += n * time.Second
		default:
			return 0, false
		}
		num, hasNum = 0, false
	}
	if hasNum {
		return 0, false
	}
	if neg {
		d = -d
	}
	return d, true
}

// ---- Recurrence ----

type icsWeekday struct {
	ord int // 0 = every, n = nth from start, -n = nth from end
	wd  time.Weekday
}

type icsRule struct {
	freq       string
	interval   int
	count      int
	until      string
	byDay      []icsWeekday
	byMonthDay []int
	byMonth    []int
	wkst       time.Weekday
}

var icsWeekdays = map[string]time.Weekday{
	"SU": time.Sunday, "MO": time.Monday, "TU": time.Tuesday, "WE": time.Wednesday,
	"TH": time.Thursday, "FR": time.Friday, "SA": time.Saturday,
}

// parseICSRule parses the supported RRULE parts. Unsupported parts (BYSETPOS,
// BYWEEKNO, BYYEARDAY, ...) are ignored; an unsupported FREQ yields ok=false.
func parseICSRule(s string) (icsRule, bool) {
	if strings.TrimSpace(s) == "" {
		return icsRule{}, false
	}
	r := icsRule{interval: 1, wkst: time.Monday}
	for _, part := range strings.Split(s, ";") {
		k, v, found := strings.Cut(part, "=")
		if !found {
			continue
		}
		v = strings.ToUpper(strings.TrimSpace(v))
		switch strings.ToUpper(strings.TrimSpace(k)) {
		case "FREQ":
			r.freq = v
		case "INTERVAL":
			if n, err := strconv.Atoi(v); err == nil && n >= 1 {
				r.interval = n
			}
		case "COUNT":
			if n, err := strconv.Atoi(v); err == nil && n >= 1 {
				r.count = n
			}
		case "UNTIL":
			r.until = v
		case "WKST":
			if wd, ok := icsWeekdays[v]; ok {
				r.wkst = wd
			}
		case "BYDAY":
			for _, tok := range strings.Split(v, ",") {
				if len(tok) < 2 {
					continue
				}
				wd, ok := icsWeekdays[tok[len(tok)-2:]]
				if !ok {
					continue
				}
				ord := 0
				if pre := tok[:len(tok)-2]; pre != "" {
					n, err := strconv.Atoi(pre)
					if err != nil || n < -53 || n > 53 {
						continue
					}
					ord = n
				}
				r.byDay = append(r.byDay, icsWeekday{ord: ord, wd: wd})
			}
		case "BYMONTHDAY":
			for _, tok := range strings.Split(v, ",") {
				if n, err := strconv.Atoi(tok); err == nil && n != 0 && n >= -31 && n <= 31 {
					r.byMonthDay = append(r.byMonthDay, n)
				}
			}
		case "BYMONTH":
			for _, tok := range strings.Split(v, ",") {
				if n, err := strconv.Atoi(tok); err == nil && n >= 1 && n <= 12 {
					r.byMonth = append(r.byMonth, n)
				}
			}
		}
	}
	sort.Ints(r.byMonth)
	switch r.freq {
	case "DAILY", "WEEKLY", "MONTHLY", "YEARLY":
		return r, true
	}
	return icsRule{}, false
}

func daysIn(y int, m time.Month) int {
	return time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func (r icsRule) monthAllowed(m time.Month) bool {
	if len(r.byMonth) == 0 {
		return true
	}
	for _, v := range r.byMonth {
		if v == int(m) {
			return true
		}
	}
	return false
}

// dayAllowed filters a DAILY candidate.
func (r icsRule) dayAllowed(t time.Time) bool {
	if !r.monthAllowed(t.Month()) {
		return false
	}
	if len(r.byDay) > 0 {
		ok := false
		for _, bd := range r.byDay {
			if bd.wd == t.Weekday() {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if len(r.byMonthDay) > 0 {
		n := daysIn(t.Year(), t.Month())
		ok := false
		for _, v := range r.byMonthDay {
			if v == t.Day() || (v < 0 && n+v+1 == t.Day()) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// monthDays lists matching days of a month in ascending order. useByDay
// controls whether BYDAY (with optional ordinals) applies.
func (r icsRule) monthDays(y int, m time.Month, baseDay int, useByDay bool) []int {
	n := daysIn(y, m)
	var fromMD, fromBD []int
	hasMD := len(r.byMonthDay) > 0
	hasBD := useByDay && len(r.byDay) > 0
	if hasMD {
		for _, v := range r.byMonthDay {
			day := v
			if v < 0 {
				day = n + v + 1
			}
			if day >= 1 && day <= n {
				fromMD = append(fromMD, day)
			}
		}
	}
	if hasBD {
		first := int(time.Date(y, m, 1, 0, 0, 0, 0, time.UTC).Weekday())
		for day := 1; day <= n; day++ {
			wd := time.Weekday((first + day - 1) % 7)
			nth, fromEnd := (day-1)/7+1, -((n-day)/7 + 1)
			for _, bd := range r.byDay {
				if bd.wd == wd && (bd.ord == 0 || bd.ord == nth || bd.ord == fromEnd) {
					fromBD = append(fromBD, day)
					break
				}
			}
		}
	}
	var days []int
	switch {
	case hasMD && hasBD:
		for _, d := range fromMD {
			for _, b := range fromBD {
				if d == b {
					days = append(days, d)
					break
				}
			}
		}
	case hasMD:
		days = fromMD
	case hasBD:
		days = fromBD
	case baseDay <= n:
		days = []int{baseDay}
	}
	sort.Ints(days)
	out := days[:0]
	for i, d := range days {
		if i == 0 || d != days[i-1] {
			out = append(out, d)
		}
	}
	return out
}

// untilTime resolves UNTIL in the event's frame of reference.
func (r icsRule) untilTime(e *icsEvent) (time.Time, bool) {
	v := r.until
	if v == "" {
		return time.Time{}, false
	}
	loc := e.start.t.Location()
	var t time.Time
	var err error
	switch {
	case len(v) == 8:
		t, err = time.ParseInLocation(icsDateLayout, v, loc)
		if err != nil {
			return time.Time{}, false
		}
		if !e.allDay {
			y, m, d := t.Date()
			t = time.Date(y, m, d, 23, 59, 59, 0, loc)
		}
		return t, true
	case strings.HasSuffix(v, "Z"):
		t, err = time.Parse(icsUTCLayout, v)
	default:
		t, err = time.ParseInLocation(icsLocalLayout, v, loc)
	}
	if err != nil {
		return time.Time{}, false
	}
	if e.allDay {
		y, m, d := t.Date()
		t = time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	return t, true
}

// expandICSRule calls visit for every occurrence start in order, from DTSTART
// until COUNT/UNTIL, the end of the window, or the iteration cap. Occurrences
// before the window are visited too (they count toward COUNT) unless the rule
// has no COUNT, in which case whole periods before the window are skipped.
func expandICSRule(e *icsEvent, r icsRule, win icsWindow, visit func(time.Time)) {
	base := e.start.t
	loc := base.Location()
	y, mo, d := base.Date()
	hh, mi, ss := base.Clock()
	at := func(yy int, mm time.Month, dd int) time.Time {
		return time.Date(yy, mm, dd, hh, mi, ss, 0, loc)
	}
	until, hasUntil := r.untilTime(e)

	ref := win.start.Add(-e.span() - 48*time.Hour).In(loc)
	ry, rm, rd := ref.Date()
	baseDate := time.Date(y, mo, d, 0, 0, 0, 0, time.UTC)
	refDate := time.Date(ry, rm, rd, 0, 0, 0, 0, time.UTC)
	daysBetween := int(refDate.Sub(baseDate) / (24 * time.Hour))

	var cands func(i int) []time.Time
	var skip int
	switch r.freq {
	case "DAILY":
		cands = func(i int) []time.Time {
			t := at(y, mo, d+i*r.interval)
			if !r.dayAllowed(t) {
				return nil
			}
			return []time.Time{t}
		}
		skip = daysBetween / r.interval
	case "WEEKLY":
		wsOff := (int(base.Weekday()) - int(r.wkst) + 7) % 7
		offs := []int{wsOff}
		if len(r.byDay) > 0 {
			offs = offs[:0]
			seen := map[int]bool{}
			for _, bd := range r.byDay {
				off := (int(bd.wd) - int(r.wkst) + 7) % 7
				if !seen[off] {
					seen[off] = true
					offs = append(offs, off)
				}
			}
			sort.Ints(offs)
		}
		cands = func(i int) []time.Time {
			out := make([]time.Time, 0, len(offs))
			for _, off := range offs {
				t := at(y, mo, d-wsOff+i*r.interval*7+off)
				if r.monthAllowed(t.Month()) {
					out = append(out, t)
				}
			}
			return out
		}
		skip = daysBetween / (7 * r.interval)
	case "MONTHLY":
		cands = func(i int) []time.Time {
			m0 := y*12 + int(mo) - 1 + i*r.interval
			yy, mm := m0/12, time.Month(m0%12+1)
			if !r.monthAllowed(mm) {
				return nil
			}
			var out []time.Time
			for _, day := range r.monthDays(yy, mm, d, true) {
				out = append(out, at(yy, mm, day))
			}
			return out
		}
		skip = ((ry*12 + int(rm)) - (y*12 + int(mo))) / r.interval
	case "YEARLY":
		months := r.byMonth
		if len(months) == 0 {
			months = []int{int(mo)}
		}
		cands = func(i int) []time.Time {
			yy := y + i*r.interval
			var out []time.Time
			for _, m := range months {
				for _, day := range r.monthDays(yy, time.Month(m), d, len(r.byMonth) > 0) {
					out = append(out, at(yy, time.Month(m), day))
				}
			}
			return out
		}
		skip = (ry - y) / r.interval
	default:
		return
	}

	i := 0
	if r.count == 0 && skip > 1 {
		i = skip - 1
	}
	n := 0
	for iter := 0; iter < maxICSPeriods; iter, i = iter+1, i+1 {
		for _, c := range cands(i) {
			if c.Before(base) {
				continue
			}
			if hasUntil && c.After(until) {
				return
			}
			if win.past(c, e.allDay) {
				return
			}
			n++
			if r.count > 0 && n > r.count {
				return
			}
			visit(c)
		}
	}
}
