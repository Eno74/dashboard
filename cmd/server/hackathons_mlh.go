package main

import (
	"context"
	"encoding/json"
	"log"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	mlhDefaultBase = "https://www.mlh.com"
	// Requests per fetch across the current and (near the season boundary) next season.
	mlhMaxRequests = 3
	mlhMaxItems    = 150
)

// mlhPageScript opens the Inertia page object the season page embeds as JSON.
var mlhPageScript = regexp.MustCompile(`<script[^>]*\bdata-page="app"[^>]*>`)

type mlhPage struct {
	Props struct {
		// A pointer so a missing or null array (structure change) is told apart from an empty
		// season; items are decoded one by one so one odd item does not fail the page.
		UpcomingEvents *[]json.RawMessage `json:"upcomingEvents"`
	} `json:"props"`
	ScrollProps struct {
		UpcomingEvents struct {
			PageName string `json:"pageName"`
			NextPage *int   `json:"nextPage"`
		} `json:"upcomingEvents"`
	} `json:"scrollProps"`
}

type mlhEvent struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	StartsAt     string `json:"startsAt"`
	EndsAt       string `json:"endsAt"`
	URL          string `json:"url"`
	WebsiteURL   string `json:"websiteUrl"`
	Location     string `json:"location"`
	FormatType   string `json:"formatType"`
	CustomFields struct {
		UnderservedTypes []string `json:"underserved_types"`
		HackathonFocus   []string `json:"hackathon_focus"`
	} `json:"customFields"`
	VenueAddress struct {
		City    string `json:"city"`
		State   string `json:"state"`
		Country string `json:"country"`
	} `json:"venueAddress"`
	OrganizationName string `json:"organizationName"`
}

// fetchMLH reads the upcoming events of the current MLH season (Aug–Jul, named after the
// year it ends) and, in June and July, the first page of the next season. Only the current
// season's first page failing fails the source.
func fetchMLH(ctx context.Context, base string) ([]Hackathon, error) {
	now := hackathonNow()
	local := now.In(seoul)
	season := local.Year()
	if local.Month() >= time.August {
		season++
	}
	seasons := []int{season}
	if local.Month() == time.June || local.Month() == time.July {
		seasons = append(seasons, season+1)
	}
	out := []Hackathon{}
	seen := map[string]bool{}
	requests := 0
	for i, s := range seasons {
		// Leave a request for each later season.
		maxPages := mlhMaxRequests - requests - (len(seasons) - 1 - i)
		err := fetchMLHSeason(ctx, base, s, maxPages, now, &requests, seen, &out)
		if err != nil && i == 0 {
			return nil, err
		}
	}
	return out, nil
}

// fetchMLHSeason appends the season's ongoing and upcoming events to out, following the
// page's "next page" link for at most maxPages pages. An error is returned only when the
// first page fails; a later page failing keeps the pages already read.
func fetchMLHSeason(ctx context.Context, base string, season, maxPages int, now time.Time,
	requests *int, seen map[string]bool, out *[]Hackathon) error {
	pageURL := base + "/seasons/" + strconv.Itoa(season) + "/events"
	u := pageURL
	for page := 1; page <= maxPages && len(*out) < mlhMaxItems; page++ {
		*requests++
		p, err := fetchMLHPage(ctx, u)
		if err != nil {
			if page == 1 {
				return err
			}
			return nil
		}
		for _, raw := range *p.Props.UpcomingEvents {
			var e mlhEvent
			if json.Unmarshal(raw, &e) != nil {
				continue
			}
			h, ok := e.hackathon(base, now)
			if ok && !seen[h.ID] && len(*out) < mlhMaxItems {
				seen[h.ID] = true
				*out = append(*out, h)
			}
		}
		next := p.ScrollProps.UpcomingEvents.NextPage
		if next == nil || *next <= page {
			return nil
		}
		name := p.ScrollProps.UpcomingEvents.PageName
		if name == "" {
			name = "upcoming_page"
		}
		u = pageURL + "?" + url.QueryEscape(name) + "=" + strconv.Itoa(*next)
	}
	return nil
}

// fetchMLHPage reads one season page and decodes the Inertia page object embedded in it.
func fetchMLHPage(ctx context.Context, u string) (mlhPage, error) {
	body, err := fetchHackathonBody(ctx, "mlh", u, "text/html")
	if err != nil {
		return mlhPage{}, err
	}
	s := string(body)
	var p mlhPage
	loc := mlhPageScript.FindStringIndex(s)
	if loc == nil {
		log.Printf("mlh: page data missing")
		return mlhPage{}, errHackathonUpstream
	}
	data, _, closed := strings.Cut(s[loc[1]:], "</script>")
	if !closed || json.Unmarshal([]byte(data), &p) != nil || p.Props.UpcomingEvents == nil {
		log.Printf("mlh: bad page data")
		return mlhPage{}, errHackathonUpstream
	}
	return p, nil
}

// hackathon maps the event; ok is false for unreadable events and ones that have ended.
func (e mlhEvent) hackathon(base string, now time.Time) (Hackathon, bool) {
	title := strings.Join(strings.Fields(e.Name), " ")
	id := strings.TrimSpace(e.ID)
	if title == "" || id == "" {
		return Hackathon{}, false
	}
	link := strings.TrimSpace(e.WebsiteURL)
	if !isHTTPSURL(link) {
		// The event's page on MLH when the website is missing or not https.
		link = ""
		if b, err := url.Parse(base); err == nil && e.URL != "" {
			if ref, err := url.Parse(e.URL); err == nil {
				link = b.ResolveReference(ref).String()
			}
		}
		if !isHTTPSURL(link) {
			return Hackathon{}, false
		}
	}
	end, err := time.Parse(time.RFC3339, strings.TrimSpace(e.EndsAt))
	if err != nil || !end.After(now) {
		return Hackathon{}, false
	}
	var start *string
	if st, err := time.Parse(time.RFC3339, strings.TrimSpace(e.StartsAt)); err == nil {
		if st.After(end) {
			return Hackathon{}, false
		}
		v := st.In(seoul).Format(time.RFC3339)
		start = &v
	}

	format := strings.ToLower(strings.TrimSpace(e.FormatType))
	online := format == "digital" || strings.Contains(format, "hybrid")
	locations := []string{}
	if format != "digital" {
		if place := e.place(); place != "" {
			locations = append(locations, place)
		}
	}

	tags := []string{"MLH"}
	has := map[string]bool{"MLH": true}
	add := func(t string) {
		if t = strings.TrimSpace(t); t != "" && !has[t] {
			has[t] = true
			tags = append(tags, t)
		}
	}
	for _, t := range e.CustomFields.HackathonFocus {
		add(t)
	}
	for _, t := range e.CustomFields.UnderservedTypes {
		if strings.EqualFold(strings.TrimSpace(t), "High School Students Only") {
			t = "High School"
		}
		add(t)
	}

	return Hackathon{
		ID:         "mlh:" + id,
		Source:     "mlh",
		Title:      title,
		URL:        link,
		Host:       strings.TrimSpace(e.OrganizationName),
		Online:     online,
		Locations:  locations,
		Tags:       tags,
		PeriodKind: "event",
		Start:      start,
		End:        end.In(seoul).Format(time.RFC3339),
	}, true
}

// place is the venue as MLH shows it ("London, Ontario") with the country code appended
// ("London, Ontario, CA"), or the venue address parts when the display text is missing.
func (e mlhEvent) place() string {
	country := strings.TrimSpace(e.VenueAddress.Country)
	parts := []string{}
	if loc := strings.Join(strings.Fields(e.Location), " "); loc != "" {
		parts = append(parts, loc)
	} else {
		for _, p := range []string{e.VenueAddress.City, e.VenueAddress.State} {
			if p = strings.TrimSpace(p); p != "" {
				parts = append(parts, p)
			}
		}
	}
	if len(parts) == 0 {
		return country
	}
	if country != "" && !strings.HasSuffix(", "+parts[len(parts)-1], ", "+country) {
		parts = append(parts, country)
	}
	return strings.Join(parts, ", ")
}
