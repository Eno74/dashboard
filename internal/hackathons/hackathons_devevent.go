package hackathons

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"log"
	"regexp"
	"strconv"
	"strings"
	"time"

	"dashboard/internal/shared"
)

const deveventDefaultBase = "https://raw.githubusercontent.com"

var (
	deveventMonthHeading = regexp.MustCompile("^## `(\\d{2})년 (\\d{1,2})월`\\s*$")
	// The title is greedy so link text may itself contain brackets ("[2회차] ...").
	deveventItemLine = regexp.MustCompile(`^- __\[(.*)\]\((\S+)\)__\s*$`)
	deveventTag      = regexp.MustCompile("`([^`]*)`")
	deveventPoint    = regexp.MustCompile(`^(\d{1,2})\.\s*(\d{1,2})(?:\s*\([^)]*\))?(?:\s+(\d{1,2}):(\d{2}))?$`)
)

// deveventItem collects one top-level list entry and its "- key: value" sub-bullets.
type deveventItem struct {
	title, url, host   string
	tags               []string
	apply, event       string
	year, headingMonth int
}

// fetchDevEvent reads the brave-people/Dev-Event README and keeps the 대회 entries
// of its month sections.
func fetchDevEvent(ctx context.Context, base string) ([]Hackathon, error) {
	body, err := fetchHackathonBody(ctx, "devevent", base+"/brave-people/Dev-Event/master/README.md", "text/plain")
	if err != nil {
		return nil, err
	}
	items, err := parseDevEvent(body)
	if err != nil {
		log.Printf("devevent: %v", err)
		return nil, errHackathonUpstream
	}
	return items, nil
}

// parseDevEvent parses the README month sections (## `YY년 M월`) up to the first other
// "## " heading. Entries that cannot be read are skipped; only a README without any
// month section is an error, since that means the structure changed.
func parseDevEvent(body []byte) ([]Hackathon, error) {
	out := []Hackathon{}
	seen := map[string]bool{}
	var cur *deveventItem
	flush := func() {
		if cur == nil {
			return
		}
		if h, ok := cur.hackathon(); ok && !seen[h.ID] {
			seen[h.ID] = true
			out = append(out, h)
		}
		cur = nil
	}

	sections := 0
	year, month := 0, 0
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Buffer(make([]byte, 64<<10), maxHackathonBody)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), " \t\r")
		if strings.HasPrefix(line, "## ") {
			flush()
			m := deveventMonthHeading.FindStringSubmatch(line)
			if m == nil {
				if sections > 0 {
					break
				}
				continue
			}
			yy, _ := strconv.Atoi(m[1])
			month, _ = strconv.Atoi(m[2])
			year = 2000 + yy
			if month >= 1 && month <= 12 {
				sections++
			} else {
				year = 0
			}
			continue
		}
		if year == 0 {
			continue
		}
		if strings.HasPrefix(line, "- ") {
			flush()
			if m := deveventItemLine.FindStringSubmatch(line); m != nil {
				cur = &deveventItem{
					title:        strings.TrimSpace(m[1]),
					url:          m[2],
					year:         year,
					headingMonth: month,
				}
			}
			continue
		}
		trimmed := strings.TrimSpace(line)
		if cur == nil || trimmed == line || !strings.HasPrefix(trimmed, "- ") {
			continue
		}
		key, value, ok := strings.Cut(strings.TrimPrefix(trimmed, "- "), ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(key) {
		case "분류":
			for _, m := range deveventTag.FindAllStringSubmatch(value, -1) {
				cur.tags = append(cur.tags, strings.TrimSpace(m[1]))
			}
		case "주최":
			cur.host = value
		case "접수":
			cur.apply = value
		case "일시":
			cur.event = value
		}
	}
	flush()
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if sections == 0 {
		return nil, errors.New("no month section")
	}
	return out, nil
}

// hackathon maps the entry; ok is false for non-대회 entries and unreadable ones.
func (it *deveventItem) hackathon() (Hackathon, bool) {
	if it.title == "" || !isHTTPSURL(it.url) {
		return Hackathon{}, false
	}
	h := Hackathon{
		ID:     "devevent:" + it.url,
		Source: "devevent",
		Title:  it.title,
		URL:    it.url,
		Host:   it.host,
		Places: []HackathonPlace{},
		Fields: hackathonOnlyFields(),
		Tags:   []string{},
	}
	contest := false
	for _, tag := range it.tags {
		switch {
		case tag == "대회":
			contest = true
		case tag == "온라인":
			h.Online = true
		case strings.HasPrefix(tag, "오프라인"):
			if place, ok := strings.CutPrefix(strings.Replace(tag, "오프라인 (", "오프라인(", 1), "오프라인("); ok {
				if place = strings.TrimSpace(strings.TrimSuffix(place, ")")); place != "" {
					h.Places = append(h.Places, koreanPlace(place))
				}
			}
		case tag == "무료":
			h.Free = new(true)
		case tag == "유료":
			h.Free = new(false)
		case tag != "":
			h.Tags = append(h.Tags, tag)
		}
	}
	if !contest {
		return Hackathon{}, false
	}
	// 접수 (application window) is what matters for joining; 일시 only when it is missing.
	period := it.apply
	h.PeriodKind = "apply"
	if period == "" {
		period = it.event
		h.PeriodKind = "event"
	}
	start, end, ok := it.period(period)
	if !ok {
		return Hackathon{}, false
	}
	h.Start = &start
	h.End = end
	return h, true
}

// period parses "M. DD(요일) [HH:MM] [~ M. DD(요일) [HH:MM]]"; a single point is both start and end.
func (it *deveventItem) period(s string) (string, string, bool) {
	if s == "" {
		return "", "", false
	}
	from, to, ranged := strings.Cut(s, "~")
	start, startAt, ok := it.point(from, 0)
	if !ok {
		return "", "", false
	}
	if !ranged {
		return start, start, true
	}
	end, _, ok := it.point(to, 0)
	if !ok {
		return "", "", false
	}
	// Sections group entries by end month, so a long window may start in the previous year.
	endAt, _ := hackathonEnd(end)
	if endAt.Before(startAt) {
		start, startAt, _ = it.point(from, -1)
	}
	// A date-only end lasts the whole day, so "10:00 ~ same day" is a valid range.
	if endAt.Before(startAt) {
		return "", "", false
	}
	return start, end, true
}

// point parses one date with optional time. The year comes from the section heading,
// shifted by one when the month is more than half a year away from the heading month.
// The returned instant is the point's start (midnight for a date) for ordering checks.
func (it *deveventItem) point(s string, yearShift int) (string, time.Time, bool) {
	m := deveventPoint.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return "", time.Time{}, false
	}
	month, _ := strconv.Atoi(m[1])
	day, _ := strconv.Atoi(m[2])
	year := it.year + yearShift
	switch {
	case month > it.headingMonth+6:
		year--
	case month < it.headingMonth-6:
		year++
	}
	d := time.Date(year, time.Month(month), day, 0, 0, 0, 0, shared.Seoul)
	if month < 1 || month > 12 || d.Day() != day {
		return "", time.Time{}, false
	}
	if m[3] == "" {
		return d.Format(shared.DateLayout), d, true
	}
	hour, _ := strconv.Atoi(m[3])
	minute, _ := strconv.Atoi(m[4])
	if hour > 24 || minute > 59 || hour == 24 && minute != 0 {
		return "", time.Time{}, false
	}
	t := d.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute)
	return t.Format(time.RFC3339), t, true
}
