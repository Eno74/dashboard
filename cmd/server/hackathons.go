package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	hackathonCacheTTL   = time.Hour
	hackathonFailureTTL = 5 * time.Minute
	// Per-source fetch deadline (Devpost's pages included), below the web client's 10 s timeout.
	hackathonFetchTimeout = 8 * time.Second
	maxHackathonBody      = 2 << 20
	hackathonUserAgent    = "Mozilla/5.0 (compatible; dashboard/1.0)"
)

var hackathonClient = &http.Client{Timeout: 15 * time.Second}

// hackathonNow is replaced in tests to make cache ages and ended items deterministic.
var hackathonNow = time.Now

var errHackathonUpstream = errors.New("hackathon upstream failure")

// Hackathon is one open or upcoming contest (a hackathon or a contest of another field)
// served to the web client. Start and End are YYYY-MM-DD when the source gives no time (a
// date-only end lasts until 24:00 Asia/Seoul), otherwise RFC 3339 with +09:00. Fields holds
// contest fields ("hackathon", "it", "science", "idea", "design", "etc"), never empty.
type Hackathon struct {
	ID         string           `json:"id"`
	Source     string           `json:"source"`
	Title      string           `json:"title"`
	URL        string           `json:"url"`
	Host       string           `json:"host"`
	Online     bool             `json:"online"`
	Places     []HackathonPlace `json:"places"`
	Free       *bool            `json:"free"`
	Fields     []string         `json:"fields"`
	Tags       []string         `json:"tags"`
	Prize      string           `json:"prize"`
	PeriodKind string           `json:"periodKind"`
	Start      *string          `json:"start"`
	End        string           `json:"end"`
}

// hackathonOnlyFields is the fields of an item from a hackathon-only source.
func hackathonOnlyFields() []string { return []string{"hackathon"} }

// contestFields dedupes fields in order, adds "hackathon" when isHackathon, and falls back
// to "etc" so the result is never empty.
func contestFields(fields []string, isHackathon bool) []string {
	if isHackathon {
		fields = append(fields, "hackathon")
	}
	out := []string{}
	for _, f := range fields {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		out = append(out, "etc")
	}
	return out
}

// HackathonList is the merged list; Failed names sources whose last fetch failed.
type HackathonList struct {
	Items  []Hackathon `json:"items"`
	Failed []string    `json:"failed"`
}

// hackathonSource caches one upstream. Each source has its own lock so a slow
// upstream never delays the other source's cache hit.
type hackathonSource struct {
	name        string
	baseEnv     string
	defaultBase string
	fetch       func(ctx context.Context, base string) ([]Hackathon, error)

	mu        sync.Mutex
	base      string
	fetchedAt time.Time
	items     []Hackathon
	failed    bool
}

var hackathonSources = []*hackathonSource{
	{name: "devevent", baseEnv: "DEVEVENT_BASE_URL", defaultBase: deveventDefaultBase, fetch: fetchDevEvent},
	{name: "devpost", baseEnv: "DEVPOST_BASE_URL", defaultBase: devpostDefaultBase, fetch: fetchDevpost},
	{name: "devfolio", baseEnv: "DEVFOLIO_BASE_URL", defaultBase: devfolioDefaultBase, fetch: fetchDevfolio},
	{name: "unstop", baseEnv: "UNSTOP_BASE_URL", defaultBase: unstopDefaultBase, fetch: fetchUnstop},
	{name: "mlh", baseEnv: "MLH_BASE_URL", defaultBase: mlhDefaultBase, fetch: fetchMLH},
	{name: "contestkorea", baseEnv: "CONTESTKOREA_BASE_URL", defaultBase: contestkoreaDefaultBase, fetch: fetchContestKorea},
	{name: "linkareer", baseEnv: "LINKAREER_BASE_URL", defaultBase: linkareerDefaultBase, fetch: fetchLinkareer},
}

func resetHackathonCaches() {
	for _, src := range hackathonSources {
		src.mu.Lock()
		src.base = ""
		src.fetchedAt = time.Time{}
		src.items = nil
		src.failed = false
		src.mu.Unlock()
	}
}

// get returns the source's items and whether the last fetch succeeded. A failed fetch
// keeps the previous successful items. The lock is held during the fetch so concurrent
// requests reach the upstream once.
func (src *hackathonSource) get(ctx context.Context, now time.Time) ([]Hackathon, bool) {
	base := envOr(src.baseEnv, src.defaultBase)
	src.mu.Lock()
	defer src.mu.Unlock()
	ttl := hackathonCacheTTL
	if src.failed {
		ttl = hackathonFailureTTL
	}
	if src.base == base && !src.fetchedAt.IsZero() && now.Sub(src.fetchedAt) < ttl {
		return src.items, !src.failed
	}
	// Detached from the request: an impatient client must not cancel the fetch before its
	// outcome (success or failure) is cached, and the deadline stays below the web client's 10 s.
	fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hackathonFetchTimeout)
	defer cancel()
	items, err := src.fetch(fetchCtx, base)
	if src.base != base {
		// Items from another upstream are not "previous items" of this one.
		src.base = base
		src.items = nil
	}
	src.fetchedAt = now
	src.failed = err != nil
	if err == nil {
		src.items = items
	}
	return src.items, err == nil
}

// getHackathons serves hackathons/contests from every source in hackathonSources (read-only).
// Upstream base URLs: each source's *_BASE_URL.
func getHackathons(w http.ResponseWriter, r *http.Request, _ int64) {
	now := hackathonNow()
	type result struct {
		items []Hackathon
		ok    bool
	}
	results := make([]result, len(hackathonSources))
	var wg sync.WaitGroup
	for i, src := range hackathonSources {
		wg.Go(func() {
			items, ok := src.get(r.Context(), now)
			results[i] = result{items, ok}
		})
	}
	wg.Wait()

	var all []Hackathon
	failed := []string{}
	for i, res := range results {
		if !res.ok {
			failed = append(failed, hackathonSources[i].name)
		}
		all = append(all, res.items...)
	}
	if len(failed) == len(hackathonSources) && len(all) == 0 {
		http.Error(w, "hackathon upstreams failed", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(HackathonList{Items: mergeHackathons(all, now), Failed: failed})
}

// mergeHackathons drops ended items and sorts the rest by end, then title.
func mergeHackathons(all []Hackathon, now time.Time) []Hackathon {
	type entry struct {
		h   Hackathon
		end time.Time
	}
	entries := make([]entry, 0, len(all))
	for _, h := range all {
		end, ok := hackathonEnd(h.End)
		if !ok || !now.Before(end) {
			continue
		}
		entries = append(entries, entry{h, end})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if !entries[i].end.Equal(entries[j].end) {
			return entries[i].end.Before(entries[j].end)
		}
		return entries[i].h.Title < entries[j].h.Title
	})
	out := make([]Hackathon, len(entries))
	for i, e := range entries {
		out[i] = e.h
	}
	return out
}

// hackathonEnd is the instant an end value passes; a date-only end lasts the whole Seoul day.
func hackathonEnd(s string) (time.Time, bool) {
	if d, err := time.ParseInLocation(dateLayout, s, seoul); err == nil {
		return d.AddDate(0, 0, 1), true
	}
	t, err := time.Parse(time.RFC3339, s)
	return t, err == nil
}

// isHTTPSURL reports whether s is an absolute URL starting with a literal lowercase
// "https://" (the web client checks the same prefix) and has a host.
func isHTTPSURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && strings.HasPrefix(s, "https://") && u.Host != ""
}

// fetchHackathonBody GETs u and returns the body (at most maxHackathonBody bytes).
// Only the source name and a short reason are logged, never the body.
func fetchHackathonBody(ctx context.Context, source, u, accept string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, errHackathonUpstream
	}
	req.Header.Set("User-Agent", hackathonUserAgent)
	req.Header.Set("Accept", accept)
	resp, err := hackathonClient.Do(req)
	if err != nil {
		log.Printf("%s: request failed", source)
		return nil, errHackathonUpstream
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		log.Printf("%s: status %d", source, resp.StatusCode)
		return nil, errHackathonUpstream
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxHackathonBody+1))
	if err != nil || len(body) > maxHackathonBody {
		log.Printf("%s: bad body", source)
		return nil, errHackathonUpstream
	}
	return body, nil
}
