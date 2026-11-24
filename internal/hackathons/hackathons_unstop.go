package hackathons

import (
	"context"
	"encoding/json"
	"log"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"dashboard/internal/shared"
)

const (
	unstopDefaultBase = "https://unstop.com"
	// The public search has no deadline sort, so every open hackathon (~180) is read
	// (page 1, then the rest in parallel) and sorted here. 60 items are ~0.7 MB.
	unstopPerPage  = 60
	unstopMaxPages = 5
	unstopMaxItems = 300
	unstopMaxTags  = 5
)

type unstopPage struct {
	Data struct {
		// A pointer so a missing or null array (structure change) is told apart from an empty
		// page; items are decoded one by one so one malformed item is skipped, not the page.
		Data     *[]json.RawMessage `json:"data"`
		LastPage int                `json:"last_page"`
	} `json:"data"`
}

type unstopItem struct {
	ID           int64  `json:"id"`
	Title        string `json:"title"`
	PublicURL    string `json:"public_url"`
	SeoURL       string `json:"seo_url"`
	Region       string `json:"region"`
	EndDate      string `json:"end_date"`
	RegnOpen     *int   `json:"regn_open"`
	IsPaid       *bool  `json:"isPaid"`
	Organisation struct {
		Name string `json:"name"`
	} `json:"organisation"`
	Address struct {
		City    string `json:"city"`
		State   string `json:"state"`
		Country *struct {
			Name string `json:"name"`
		} `json:"country"`
	} `json:"address_with_country_logo"`
	RegnRequirements struct {
		StartRegnDt string `json:"start_regn_dt"`
		EndRegnDt   string `json:"end_regn_dt"`
	} `json:"regnRequirements"`
	PaymentServices []struct {
		Amount   float64 `json:"amount"`
		Required int     `json:"required"`
	} `json:"payment_services"`
	Prizes []struct {
		Cash         *float64 `json:"cash"`
		CurrencyCode string   `json:"currencyCode"`
	} `json:"prizes"`
	Workfunction []struct {
		Name string `json:"name"`
	} `json:"workfunction"`
}

// fetchUnstop reads the open hackathons (up to unstopMaxPages pages) and returns the
// unstopMaxItems with the earliest deadline. A later page failing keeps the pages read.
func fetchUnstop(ctx context.Context, base string) ([]Hackathon, error) {
	first, err := fetchUnstopPage(ctx, base, 1)
	if err != nil {
		return nil, err
	}
	pages := [][]json.RawMessage{*first.Data.Data}
	if last := min(first.Data.LastPage, unstopMaxPages); last > 1 {
		rest := make([][]json.RawMessage, last-1)
		var wg sync.WaitGroup
		for i := range rest {
			wg.Go(func() {
				if p, err := fetchUnstopPage(ctx, base, i+2); err == nil {
					rest[i] = *p.Data.Data
				}
			})
		}
		wg.Wait()
		pages = append(pages, rest...)
	}

	now := hackathonNow()
	type entry struct {
		h   Hackathon
		end time.Time
	}
	var entries []entry
	seen := map[string]bool{}
	for _, raw := range pages {
		for _, r := range raw {
			var item unstopItem
			if json.Unmarshal(r, &item) != nil {
				continue
			}
			h, ok := item.hackathon()
			if !ok || seen[h.ID] {
				continue
			}
			end, ok := hackathonEnd(h.End)
			if !ok || !now.Before(end) {
				continue
			}
			seen[h.ID] = true
			entries = append(entries, entry{h, end})
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].end.Before(entries[j].end) })
	out := make([]Hackathon, 0, min(len(entries), unstopMaxItems))
	for _, e := range entries[:min(len(entries), unstopMaxItems)] {
		out = append(out, e.h)
	}
	return out, nil
}

func fetchUnstopPage(ctx context.Context, base string, page int) (unstopPage, error) {
	u := base + "/api/public/opportunity/search-result?opportunity=hackathons&oppstatus=open&per_page=" +
		strconv.Itoa(unstopPerPage) + "&page=" + strconv.Itoa(page)
	body, err := fetchHackathonBody(ctx, "unstop", u, "application/json")
	if err != nil {
		return unstopPage{}, err
	}
	var p unstopPage
	if json.Unmarshal(body, &p) != nil || p.Data.Data == nil {
		log.Printf("unstop: bad body (page %d)", page)
		return unstopPage{}, errHackathonUpstream
	}
	return p, nil
}

// hackathon maps the item; ok is false for closed registrations and unreadable items.
// The registration window is preferred; without it the opportunity's end date is used.
func (d unstopItem) hackathon() (Hackathon, bool) {
	title := strings.TrimSpace(d.Title)
	if d.ID <= 0 || title == "" || d.RegnOpen != nil && *d.RegnOpen == 0 {
		return Hackathon{}, false
	}
	link := d.SeoURL
	if !strings.HasPrefix(link, unstopDefaultBase+"/") {
		path := strings.TrimPrefix(strings.TrimSpace(d.PublicURL), "/")
		if path == "" || strings.Contains(path, "://") {
			return Hackathon{}, false
		}
		link = unstopDefaultBase + "/" + path
	}
	if !isHTTPSURL(link) {
		return Hackathon{}, false
	}
	kind := "apply"
	end, ok := unstopTime(d.RegnRequirements.EndRegnDt)
	var start *string
	if ok {
		if s, ok := unstopTime(d.RegnRequirements.StartRegnDt); ok && s <= end {
			start = &s
		}
	} else if end, ok = unstopTime(d.EndDate); ok {
		kind = "event"
	} else {
		return Hackathon{}, false
	}
	region := strings.ToLower(strings.TrimSpace(d.Region))
	places := []HackathonPlace{}
	if region == "offline" || region == "hybrid" {
		country := ""
		if d.Address.Country != nil {
			country = d.Address.Country.Name
		}
		if p, ok := fieldsPlace(d.Address.City, d.Address.State, country); ok {
			places = append(places, p)
		}
	}
	tags := []string{}
	for _, w := range d.Workfunction {
		if name := strings.TrimSpace(w.Name); name != "" && len(tags) < unstopMaxTags {
			tags = append(tags, name)
		}
	}
	return Hackathon{
		ID:         "unstop:" + strconv.FormatInt(d.ID, 10),
		Source:     "unstop",
		Title:      title,
		URL:        link,
		Host:       strings.TrimSpace(d.Organisation.Name),
		Online:     region == "online" || region == "hybrid",
		Places:     places,
		Free:       d.free(),
		Fields:     hackathonOnlyFields(),
		Tags:       tags,
		Prize:      d.prize(),
		PeriodKind: kind,
		Start:      start,
		End:        end,
	}, true
}

// free is nil when the item says nothing about a registration fee.
func (d unstopItem) free() *bool {
	paid := false
	for _, p := range d.PaymentServices {
		if p.Required != 0 && p.Amount > 0 {
			paid = true
		}
	}
	if paid || d.IsPaid != nil && *d.IsPaid {
		f := false
		return &f
	}
	if d.IsPaid == nil {
		return nil
	}
	f := true
	return &f
}

// prize sums the cash prizes per currency ("₹150,000"); in-kind prizes are not counted.
func (d unstopItem) prize() string {
	var order []string
	totals := map[string]float64{}
	for _, p := range d.Prizes {
		if p.Cash == nil || *p.Cash <= 0 {
			continue
		}
		code := strings.ToUpper(strings.TrimSpace(p.CurrencyCode))
		if _, ok := totals[code]; !ok {
			order = append(order, code)
		}
		totals[code] += *p.Cash
	}
	parts := make([]string, 0, len(order))
	for _, code := range order {
		symbol := code + " "
		switch code {
		case "INR":
			symbol = "₹"
		case "USD":
			symbol = "$"
		case "":
			symbol = ""
		}
		parts = append(parts, symbol+unstopGroupThousands(int64(math.Round(totals[code]))))
	}
	return strings.Join(parts, " + ")
}

// unstopGroupThousands formats n with comma thousands separators.
func unstopGroupThousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// unstopTime converts an RFC 3339 time ("2026-11-30T00:00:00+05:30") to Seoul time.
func unstopTime(s string) (string, bool) {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
	if err != nil {
		return "", false
	}
	return t.In(shared.Seoul).Format(time.RFC3339), true
}
