package hackathons

import (
	"bytes"
	"context"
	"errors"
	"html"
	"log"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"dashboard/internal/shared"
)

const (
	wevityDefaultBase = "https://www.wevity.com"
	// wevityPages is how many 15-row list pages (latest-listed first) are read.
	wevityPages    = 8
	wevityMaxItems = 250
)

var (
	wevityLink  = regexp.MustCompile(`<a href="[^"]*[?&]ix=(\d+)[^"]*">([^<]*)`)
	wevityField = regexp.MustCompile(`<div class="sub-tit">([^<]*)</div>`)
	wevityHost  = regexp.MustCompile(`<div class="organ">([^<]*)</div>`)
	wevityDay   = regexp.MustCompile(`<div class="day">\s*D-(\d+|[Dd]ay)\b`)
)

// fetchWevity reads the first wevityPages pages of the 접수중 list concurrently. Only page 1
// failing fails the source; the list has no dates, so ends come from the D-N counters.
func fetchWevity(ctx context.Context, base string) ([]Hackathon, error) {
	now := hackathonNow()
	pages := make([][]Hackathon, wevityPages)
	var firstErr error
	var wg sync.WaitGroup
	for i := range wevityPages {
		wg.Go(func() {
			u := base + "/?c=find&s=1&gub=1&gbn=list&mode=ing&gp=" + strconv.Itoa(i+1)
			body, err := fetchHackathonBody(ctx, "wevity", u, "text/html")
			if err == nil {
				pages[i], err = parseWevity(body, now)
				if err != nil {
					log.Printf("wevity: page %d: %v", i+1, err)
					err = errHackathonUpstream
				}
			}
			if i == 0 {
				firstErr = err
			}
		})
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	out := []Hackathon{}
	seen := map[string]bool{}
	for _, page := range pages {
		for _, h := range page {
			if !seen[h.ID] && len(out) < wevityMaxItems {
				seen[h.ID] = true
				out = append(out, h)
			}
		}
	}
	return out, nil
}

// parseWevity reads the rows of ul.list; a page without it means the structure changed.
func parseWevity(body []byte, now time.Time) ([]Hackathon, error) {
	_, block, ok := bytes.Cut(body, []byte(`<ul class="list">`))
	if !ok {
		return nil, errors.New("no list block")
	}
	block, _, _ = bytes.Cut(block, []byte(`</ul>`))
	out := []Hackathon{}
	for _, row := range bytes.Split(block, []byte(`<li`))[1:] {
		if h, ok := wevityRow(string(row), now); ok {
			out = append(out, h)
		}
	}
	return out, nil
}

// wevityRow maps one row; ok is false for the header row, closed rows and unreadable ones.
func wevityRow(row string, now time.Time) (Hackathon, bool) {
	link := wevityLink.FindStringSubmatch(row)
	day := wevityDay.FindStringSubmatch(row)
	if link == nil || day == nil {
		return Hackathon{}, false
	}
	title := strings.TrimSpace(html.UnescapeString(link[2]))
	if title == "" {
		return Hackathon{}, false
	}
	days := 0
	if n, err := strconv.Atoi(day[1]); err == nil {
		days = n
	}
	local := now.In(shared.Seoul)
	end := time.Date(local.Year(), local.Month(), local.Day()+days, 0, 0, 0, 0, shared.Seoul)

	tags := []string{}
	fields := []string{}
	if m := wevityField.FindStringSubmatch(row); m != nil {
		text := strings.TrimSpace(html.UnescapeString(m[1]))
		text = strings.TrimSpace(strings.TrimPrefix(text, "분야 :"))
		for name := range strings.SplitSeq(text, ",") {
			if name = strings.TrimSpace(name); name != "" {
				tags = append(tags, name)
				if f := contestFieldOf(name); f != "" {
					fields = append(fields, f)
				}
			}
		}
	}
	host := ""
	if m := wevityHost.FindStringSubmatch(row); m != nil {
		host = strings.TrimSpace(html.UnescapeString(m[1]))
	}
	ix := link[1]
	return Hackathon{
		ID:         "wevity:" + ix,
		Source:     "wevity",
		Title:      title,
		URL:        wevityDefaultBase + "/?c=find&s=1&gub=1&gbn=view&ix=" + ix,
		Host:       host,
		Tags:       tags,
		Fields:     contestFields(fields, hackathonTitle.MatchString(title)),
		Targets:    []string{},
		Others:     []HackathonAlias{},
		End:        end.Format(shared.DateLayout),
		PeriodKind: "apply",
		Places:     []HackathonPlace{},
	}, true
}
