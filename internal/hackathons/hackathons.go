package hackathons

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"dashboard/internal/shared"
)

const (
	hackathonCacheTTL   = time.Hour
	hackathonFailureTTL = 5 * time.Minute
	// Per-source fetch deadline (Devpost's pages included), below the web client's 10 s timeout.
	hackathonFetchTimeout = 8 * time.Second
	maxHackathonBody      = 2 << 20
	hackathonUserAgent    = "Mozilla/5.0 (compatible; dashboard/1.0)"
)

// Its transport completes chains whose server leaves out the intermediate (hackathons_tls.go).
var hackathonClient = &http.Client{Timeout: 15 * time.Second, Transport: newHackathonTransport()}

// hackathonNow is replaced in tests to make cache ages and ended items deterministic.
var hackathonNow = time.Now

var errHackathonUpstream = errors.New("hackathon upstream failure")

// hackathonTitle marks a hackathon by its title (sources added after Contest Korea and Linkareer).
var hackathonTitle = regexp.MustCompile(`(?i)해커톤|hackathon`)

// Hackathon is one open or upcoming contest (a hackathon or a contest of another field)
// served to the web client. Start and End are YYYY-MM-DD when the source gives no time (a
// date-only end lasts until 24:00 Asia/Seoul), otherwise RFC 3339 with +09:00. Fields holds
// contest fields ("hackathon", "it", "science", "idea", "design", "etc"), never empty, or
// only "event" for a notice that is not a contest (isContestEvent).
// Targets is "teen", "university", "adult" in that order (empty when the source does not say).
// Others lists the same contest from other sources merged into this item. AddedAt is when the
// contest became new to the server (contestAddedAt; Unix ms, 0 when it was listed before
// tracking began); PreviousEnd is the end before a change within the last 14 days. Posted is
// when the source says the notice went up (Unix ms, 0 when it does not say); it is not served.
type Hackathon struct {
	ID          string           `json:"id"`
	Source      string           `json:"source"`
	Title       string           `json:"title"`
	URL         string           `json:"url"`
	Host        string           `json:"host"`
	Online      bool             `json:"online"`
	Places      []HackathonPlace `json:"places"`
	Free        *bool            `json:"free"`
	Fields      []string         `json:"fields"`
	Tags        []string         `json:"tags"`
	Prize       string           `json:"prize"`
	PeriodKind  string           `json:"periodKind"`
	Start       *string          `json:"start"`
	End         string           `json:"end"`
	Targets     []string         `json:"targets"`
	Others      []HackathonAlias `json:"others"`
	AddedAt     int64            `json:"addedAt"`
	PreviousEnd *string          `json:"previousEnd"`
	Posted      int64            `json:"-"`
}

// HackathonAlias is the same contest as listed by another source.
type HackathonAlias struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	URL    string `json:"url"`
}

// contestTargetOrder is the order of Hackathon.Targets.
var contestTargetOrder = []string{"teen", "university", "adult"}

// contestTargets maps the eligibility names a source lists (대학생, 일반인, 누구나, ...) to
// targets in contestTargetOrder; names it does not know are ignored.
func contestTargets(names []string) []string {
	has := map[string]bool{}
	for _, n := range names {
		if strings.Contains(n, "누구나") ||
			((strings.Contains(n, "제한없음") || strings.Contains(n, "제한 없음")) && !strings.Contains(n, "지역")) {
			for _, t := range contestTargetOrder {
				has[t] = true
			}
			continue
		}
		if strings.Contains(n, "대학") {
			has["university"] = true
		}
		if strings.Contains(n, "일반") || strings.Contains(n, "직장") {
			has["adult"] = true
		}
		for _, k := range []string{"초등", "중학", "고등", "청소년", "어린이", "유치원"} {
			if strings.Contains(n, k) {
				has["teen"] = true
				break
			}
		}
	}
	out := []string{}
	for _, t := range contestTargetOrder {
		if has[t] {
			out = append(out, t)
		}
	}
	return out
}

// contestFieldRules is checked in order: 웹툰 must match design before 웹 matches it.
var contestFieldRules = []struct {
	field    string
	keywords []string
}{
	{"science", []string{"과학", "공학"}},
	{"design", []string{"디자인", "사진", "영상", "UCC", "미술", "그림", "웹툰", "캐릭터", "만화"}},
	{"it", []string{"웹", "모바일", "IT", "소프트웨어", "게임"}},
	{"idea", []string{"기획", "아이디어", "마케팅", "광고", "네이밍", "슬로건", "창업"}},
}

// contestFieldOf is the field of a category name a source lists, "" when none matches.
func contestFieldOf(name string) string {
	for _, rule := range contestFieldRules {
		for _, k := range rule.keywords {
			if strings.Contains(name, k) {
				return rule.field
			}
		}
	}
	return ""
}

// hackathonOnlyFields is the fields of an item from a hackathon-only source.
func hackathonOnlyFields() []string { return []string{"hackathon"} }

var (
	// contestEventWord names a notice that is not a contest: a promotion (댓글·구독·퀴즈 이벤트),
	// a race, or a call for members (입주작가·참여기업·장학생·교육생 모집).
	contestEventWord = regexp.MustCompile(`(?i)이벤트|\bevent\b|댓글|구독|팔로우|퀴즈|인증샷|경품|마라톤|입주작가|참여기업|장학생|교육생|수강생|아카데미|서포터즈|기자단|체험단|홍보대사|레지던시`)
	// contestEntryWord names an entry competition; a title with one stays a contest
	// ("숏폼 공모전 이벤트" is a contest).
	contestEntryWord = regexp.MustCompile(`(?i)공모전|경진대회|해커톤|hackathon|콘테스트|contest|챌린지|challenge|어워즈|대회|콩쿠르|경연`)
)

// isContestEvent reports whether h is a promotion, race or call for members rather than a
// contest: its title names one (contestEventWord) and no entry competition. Hackathons never are.
func isContestEvent(h Hackathon) bool {
	if slices.Contains(h.Fields, "hackathon") {
		return false
	}
	return contestEventWord.MatchString(h.Title) && !contestEntryWord.MatchString(h.Title)
}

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
	{name: "thinkgood", baseEnv: "THINKGOOD_BASE_URL", defaultBase: thinkgoodDefaultBase, fetch: fetchThinkgood},
	{name: "allcon", baseEnv: "ALLCON_BASE_URL", defaultBase: allconDefaultBase, fetch: fetchAllcon},
	{name: "wevity", baseEnv: "WEVITY_BASE_URL", defaultBase: wevityDefaultBase, fetch: fetchWevity},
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

// get returns the source's items, whether the last fetch succeeded, and whether this call
// fetched them successfully (false for cache hits and failures). A failed fetch keeps the
// previous successful items. The lock is held during the fetch so concurrent requests reach
// the upstream once.
func (src *hackathonSource) get(ctx context.Context, now time.Time) (items []Hackathon, ok bool, fetched bool) {
	base := shared.EnvOr(src.baseEnv, src.defaultBase)
	src.mu.Lock()
	defer src.mu.Unlock()
	ttl := hackathonCacheTTL
	if src.failed {
		ttl = hackathonFailureTTL
	}
	if src.base == base && !src.fetchedAt.IsZero() && now.Sub(src.fetchedAt) < ttl {
		return src.items, !src.failed, false
	}
	// Detached from the request: an impatient client must not cancel the fetch before its
	// outcome (success or failure) is cached, and the deadline stays below the web client's 10 s.
	fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hackathonFetchTimeout)
	defer cancel()
	got, err := src.fetch(fetchCtx, base)
	if src.base != base {
		// Items from another upstream are not "previous items" of this one.
		src.base = base
		src.items = nil
	}
	src.fetchedAt = now
	src.failed = err != nil
	if err == nil {
		src.items = got
	}
	return src.items, err == nil, err == nil
}

// getHackathons serves hackathons/contests from every source in hackathonSources (read-only).
// Upstream base URLs: each source's *_BASE_URL. Freshly fetched lists are recorded in
// contest_seen after every upstream request is done (the single DB connection is never held
// during upstream requests), and AddedAt/PreviousEnd come from that table.
func (s *Server) getHackathons(w http.ResponseWriter, r *http.Request, _ int64) {
	now := hackathonNow()
	type result struct {
		items   []Hackathon
		ok      bool
		fetched bool
	}
	results := make([]result, len(hackathonSources))
	var wg sync.WaitGroup
	for i, src := range hackathonSources {
		wg.Go(func() {
			items, ok, fetched := src.get(r.Context(), now)
			results[i] = result{items, ok, fetched}
		})
	}
	wg.Wait()

	ctx := context.WithoutCancel(r.Context())
	for i, res := range results {
		if res.fetched {
			if err := s.recordContests(ctx, hackathonSources[i].name, res.items, now); err != nil {
				log.Printf("hackathons: seen: %v", err)
			}
		}
	}
	seen, err := s.contestsSeen(ctx, now)
	if err != nil {
		log.Printf("hackathons: seen: %v", err)
	}

	// all is a copy: setting AddedAt/PreviousEnd never touches the source caches.
	var all []Hackathon
	failed := []string{}
	for i, res := range results {
		if !res.ok {
			failed = append(failed, hackathonSources[i].name)
		}
		all = append(all, res.items...)
	}
	for i := range all {
		if c, ok := seen[all[i].ID]; ok {
			all[i].AddedAt = contestAddedAt(c.firstSeen, all[i])
			all[i].PreviousEnd = c.previousEnd
		} else {
			all[i].AddedAt = 0
			all[i].PreviousEnd = nil
		}
	}
	if len(failed) == len(hackathonSources) && len(all) == 0 {
		http.Error(w, "hackathon upstreams failed", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(HackathonList{Items: mergeHackathons(all, now), Failed: failed})
}

// mergeHackathons moves ends to a time the title gives (titleDeadline), merges the same
// contest from several sources (dedupeContests), drops ended items, marks events
// (isContestEvent), and sorts the rest by end, then title. Items that ended earlier today
// still take part in the merge: a source that closed a contest at 17:00 closes it for a
// source that only gives the day.
func mergeHackathons(all []Hackathon, now time.Time) []Hackathon {
	recent := make([]Hackathon, 0, len(all))
	for _, h := range all {
		// Sources may leave these nil; the JSON is always an array.
		if h.Targets == nil {
			h.Targets = []string{}
		}
		if h.Others == nil {
			h.Others = []HackathonAlias{}
		}
		h = titleDeadline(h)
		end, ok := hackathonEnd(h.End)
		if !ok || (!now.Before(end) && contestLastDay(end) != contestLastDay(now.Add(time.Nanosecond))) {
			continue
		}
		recent = append(recent, h)
	}
	type entry struct {
		h   Hackathon
		end time.Time
	}
	merged := dedupeContests(recent)
	entries := make([]entry, 0, len(merged))
	for _, h := range merged {
		if end, _ := hackathonEnd(h.End); now.Before(end) {
			if isContestEvent(h) {
				// A new slice: fields may share an array with the source caches.
				h.Fields = []string{"event"}
			}
			entries = append(entries, entry{h, end})
		}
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
	if d, err := time.ParseInLocation(shared.DateLayout, s, shared.Seoul); err == nil {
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
func fetchHackathonBody(ctx context.Context, source, u, accept string) ([]byte, error) {
	return hackathonRequest(ctx, source, http.MethodGet, u, accept, "", nil)
}

// hackathonRequest sends one request (body with contentType when contentType is not "") and
// returns the response body (at most maxHackathonBody bytes). Only the source name and a
// short reason are logged, never the body.
func hackathonRequest(ctx context.Context, source, method, u, accept, contentType string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
	if err != nil {
		return nil, errHackathonUpstream
	}
	req.Header.Set("User-Agent", hackathonUserAgent)
	req.Header.Set("Accept", accept)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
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
	out, err := io.ReadAll(io.LimitReader(resp.Body, maxHackathonBody+1))
	if err != nil || len(out) > maxHackathonBody {
		log.Printf("%s: bad body", source)
		return nil, errHackathonUpstream
	}
	return out, nil
}
