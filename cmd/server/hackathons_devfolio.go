package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const devfolioDefaultBase = "https://api.devfolio.co"

// devfolioQueries are the search types read, in order: open for applications, then
// not yet open. Sizes keep the two bodies (about 6 KB per item) well under maxHackathonBody.
var devfolioQueries = []struct {
	kind string
	size int
}{
	{"application_open", 100},
	{"upcoming", 50},
}

var devfolioSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

type devfolioPage struct {
	// Pointers so a missing hits array (structure change) is told apart from an empty one.
	Hits *struct {
		Hits *[]struct {
			Source devfolioHackathon `json:"_source"`
		} `json:"hits"`
	} `json:"hits"`
}

type devfolioHackathon struct {
	UUID     string          `json:"uuid"`
	Name     string          `json:"name"`
	Slug     string          `json:"slug"`
	StartsAt string          `json:"starts_at"`
	EndsAt   string          `json:"ends_at"`
	IsOnline bool            `json:"is_online"`
	City     *string         `json:"city"`
	Country  *string         `json:"country"`
	Private  bool            `json:"private"`
	HostedBy json.RawMessage `json:"hosted_by"`
	Themes   []struct {
		Name string `json:"name"`
	} `json:"themes"`
	Setting *struct {
		RegStartsAt *string `json:"reg_starts_at"`
		RegEndsAt   *string `json:"reg_ends_at"`
	} `json:"hackathon_setting"`
}

// fetchDevfolio reads Devfolio's public hackathon search: hackathons open for
// applications, then upcoming ones. A failing later query keeps the items already read.
func fetchDevfolio(ctx context.Context, base string) ([]Hackathon, error) {
	out := []Hackathon{}
	seen := map[string]bool{}
	for i, q := range devfolioQueries {
		body, err := devfolioSearch(ctx, base, q.kind, q.size)
		var p devfolioPage
		if err == nil {
			if json.Unmarshal(body, &p) != nil || p.Hits == nil || p.Hits.Hits == nil {
				log.Printf("devfolio: bad body (%s)", q.kind)
				err = errHackathonUpstream
			}
		}
		if err != nil {
			if i == 0 {
				return nil, err
			}
			break
		}
		for _, hit := range *p.Hits.Hits {
			if h, ok := hit.Source.hackathon(); ok && !seen[h.ID] {
				seen[h.ID] = true
				out = append(out, h)
			}
		}
	}
	return out, nil
}

// devfolioSearch posts one search query. fetchHackathonBody only sends GET, so the
// request is built here with the same headers, status check and body limit.
func devfolioSearch(ctx context.Context, base, kind string, size int) ([]byte, error) {
	payload, err := json.Marshal(map[string]any{"type": kind, "from": 0, "size": size})
	if err != nil {
		return nil, errHackathonUpstream
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/search/hackathons", bytes.NewReader(payload))
	if err != nil {
		return nil, errHackathonUpstream
	}
	req.Header.Set("User-Agent", hackathonUserAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	resp, err := hackathonClient.Do(req)
	if err != nil {
		log.Printf("devfolio: request failed (%s)", kind)
		return nil, errHackathonUpstream
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		log.Printf("devfolio: status %d (%s)", resp.StatusCode, kind)
		return nil, errHackathonUpstream
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxHackathonBody+1))
	if err != nil || len(body) > maxHackathonBody {
		log.Printf("devfolio: bad body (%s)", kind)
		return nil, errHackathonUpstream
	}
	return body, nil
}

// hackathon maps the item; ok is false for private items and unreadable ones. The
// registration window is the period when Devfolio gives one, else the event dates.
func (d devfolioHackathon) hackathon() (Hackathon, bool) {
	title := strings.TrimSpace(d.Name)
	slug := strings.TrimSpace(d.Slug)
	if d.Private || title == "" || !devfolioSlugRe.MatchString(slug) {
		return Hackathon{}, false
	}
	u := "https://" + slug + ".devfolio.co/"
	kind, startRaw, endRaw := "event", d.StartsAt, d.EndsAt
	if d.Setting != nil && d.Setting.RegEndsAt != nil && *d.Setting.RegEndsAt != "" {
		kind, startRaw, endRaw = "apply", "", *d.Setting.RegEndsAt
		if d.Setting.RegStartsAt != nil {
			startRaw = *d.Setting.RegStartsAt
		}
	}
	end, ok := devfolioTime(endRaw)
	if !ok {
		return Hackathon{}, false
	}
	var start *string
	if s, ok := devfolioTime(startRaw); ok {
		start = &s
	}
	locations := []string{}
	if !d.IsOnline {
		var parts []string
		for _, p := range []*string{d.City, d.Country} {
			if p != nil && strings.TrimSpace(*p) != "" {
				parts = append(parts, strings.TrimSpace(*p))
			}
		}
		if len(parts) > 0 {
			locations = append(locations, strings.Join(parts, ", "))
		}
	}
	tags := []string{}
	for _, t := range d.Themes {
		if name := strings.TrimSpace(t.Name); name != "" {
			tags = append(tags, name)
		}
	}
	id := strings.TrimSpace(d.UUID)
	if id == "" {
		id = slug
	}
	return Hackathon{
		ID:         "devfolio:" + id,
		Source:     "devfolio",
		Title:      title,
		URL:        u,
		Host:       devfolioHost(d.HostedBy),
		Online:     d.IsOnline,
		Locations:  locations,
		Tags:       tags,
		PeriodKind: kind,
		Start:      start,
		End:        end,
	}, true
}

// devfolioHost reads hosted_by, null in every item seen so far, as a name string or
// an object with a name.
func devfolioHost(raw json.RawMessage) string {
	var name string
	if json.Unmarshal(raw, &name) == nil {
		return strings.TrimSpace(name)
	}
	var obj struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return strings.TrimSpace(obj.Name)
	}
	return ""
}

// devfolioTime converts an RFC 3339 timestamp to +09:00.
func devfolioTime(s string) (string, bool) {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
	if err != nil {
		return "", false
	}
	return t.In(seoul).Format(time.RFC3339), true
}
