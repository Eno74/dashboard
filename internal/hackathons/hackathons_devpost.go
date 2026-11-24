package hackathons

import (
	"context"
	"encoding/json"
	"html"
	"log"
	"regexp"
	"strconv"
	"strings"
	"time"

	"dashboard/internal/shared"
)

const (
	devpostDefaultBase = "https://devpost.com"
	devpostPerPage     = 40
	devpostMaxPages    = 3
)

var (
	devpostTagRe    = regexp.MustCompile(`<[^>]*>`)
	devpostDayYear  = regexp.MustCompile(`^(\d{1,2}), (\d{4})$`)
	devpostNonZero  = regexp.MustCompile(`[1-9]`)
	devpostAnyDigit = regexp.MustCompile(`[0-9]`)
)

type devpostPage struct {
	// A pointer so a missing or null array (structure change) is told apart from an empty page.
	Hackathons *[]devpostHackathon `json:"hackathons"`
	Meta       struct {
		TotalCount int `json:"total_count"`
		PerPage    int `json:"per_page"`
	} `json:"meta"`
}

type devpostHackathon struct {
	ID                    int64  `json:"id"`
	Title                 string `json:"title"`
	URL                   string `json:"url"`
	OrganizationName      string `json:"organization_name"`
	SubmissionPeriodDates string `json:"submission_period_dates"`
	Themes                []struct {
		Name string `json:"name"`
	} `json:"themes"`
	PrizeAmount string `json:"prize_amount"`
	InviteOnly  bool   `json:"invite_only"`
}

// fetchDevpost reads up to devpostMaxPages pages of open and upcoming online hackathons,
// earliest deadline first. A later page failing keeps the pages already read.
func fetchDevpost(ctx context.Context, base string) ([]Hackathon, error) {
	out := []Hackathon{}
	seen := map[string]bool{}
	read := 0
	for page := 1; page <= devpostMaxPages; page++ {
		u := base + "/api/hackathons?challenge_type[]=online&status[]=upcoming&status[]=open&order_by=deadline&per_page=" +
			strconv.Itoa(devpostPerPage) + "&page=" + strconv.Itoa(page)
		body, err := fetchHackathonBody(ctx, "devpost", u, "application/json")
		var p devpostPage
		if err == nil {
			if json.Unmarshal(body, &p) != nil || p.Hackathons == nil {
				log.Printf("devpost: bad body (page %d)", page)
				err = errHackathonUpstream
			}
		}
		if err != nil {
			if page == 1 {
				return nil, err
			}
			break
		}
		for _, item := range *p.Hackathons {
			if h, ok := item.hackathon(); ok && !seen[h.ID] {
				seen[h.ID] = true
				out = append(out, h)
			}
		}
		read += len(*p.Hackathons)
		perPage := p.Meta.PerPage
		if perPage <= 0 || perPage > devpostPerPage {
			perPage = devpostPerPage
		}
		if len(*p.Hackathons) < perPage || p.Meta.TotalCount > 0 && read >= p.Meta.TotalCount {
			break
		}
	}
	return out, nil
}

// hackathon maps the item; ok is false for invite-only items and unreadable ones.
func (d devpostHackathon) hackathon() (Hackathon, bool) {
	title := strings.TrimSpace(d.Title)
	if d.InviteOnly || d.ID <= 0 || title == "" || !isHTTPSURL(d.URL) {
		return Hackathon{}, false
	}
	start, end, ok := parseDevpostPeriod(d.SubmissionPeriodDates)
	if !ok {
		return Hackathon{}, false
	}
	tags := []string{}
	for _, t := range d.Themes {
		if name := strings.TrimSpace(t.Name); name != "" {
			tags = append(tags, name)
		}
	}
	return Hackathon{
		ID:         "devpost:" + strconv.FormatInt(d.ID, 10),
		Source:     "devpost",
		Title:      title,
		URL:        d.URL,
		Host:       strings.TrimSpace(d.OrganizationName),
		Online:     true,
		Places:     []HackathonPlace{},
		Fields:     hackathonOnlyFields(),
		Tags:       tags,
		Prize:      devpostPrize(d.PrizeAmount),
		PeriodKind: "submission",
		Start:      &start,
		End:        end,
	}, true
}

// devpostPrize turns the prize HTML ("$<span data-currency-value>100,000</span>") into
// plain text; an amount of zero is no prize.
func devpostPrize(s string) string {
	text := strings.Join(strings.Fields(html.UnescapeString(devpostTagRe.ReplaceAllString(s, ""))), " ")
	if devpostAnyDigit.MatchString(text) && !devpostNonZero.MatchString(text) {
		return ""
	}
	return text
}

// parseDevpostPeriod parses "Oct 30 - Dec 04, 2026", "Nov 11 - 30, 2026",
// "Dec 15, 2026 - Jan 10, 2027" and "Nov 20, 2026" into YYYY-MM-DD start and end.
func parseDevpostPeriod(s string) (string, string, bool) {
	s = strings.Join(strings.Fields(s), " ")
	from, to, ranged := strings.Cut(s, " - ")
	if !ranged {
		d, err := time.Parse("Jan 2, 2006", s)
		if err != nil {
			return "", "", false
		}
		return d.Format(shared.DateLayout), d.Format(shared.DateLayout), true
	}
	start, startErr := time.Parse("Jan 2, 2006", from)
	if startErr != nil {
		md, err := time.Parse("Jan 2", from)
		if err != nil {
			return "", "", false
		}
		start = md
	}
	end, err := time.Parse("Jan 2, 2006", to)
	if err != nil {
		m := devpostDayYear.FindStringSubmatch(to)
		if m == nil {
			return "", "", false
		}
		day, _ := strconv.Atoi(m[1])
		year, _ := strconv.Atoi(m[2])
		end = time.Date(year, start.Month(), day, 0, 0, 0, 0, time.UTC)
		if end.Day() != day {
			return "", "", false
		}
	}
	if startErr != nil {
		// The start carries no year: it is the end's year, or the year before across New Year.
		year := end.Year()
		if start.Month() > end.Month() {
			year--
		}
		day := start.Day()
		start = time.Date(year, start.Month(), day, 0, 0, 0, 0, time.UTC)
		if start.Day() != day {
			return "", "", false
		}
	}
	if end.Before(start) {
		return "", "", false
	}
	return start.Format(shared.DateLayout), end.Format(shared.DateLayout), true
}
