// Package githubrepos serves a read-only summary of chosen public GitHub repositories
// (GET /api/github/repos): latest release, open pull request and issue counts, recent commits.
package githubrepos

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"dashboard/internal/shared"
)

const (
	DefaultBase = "https://api.github.com"
	// MaxRepos is how many repositories one request may name.
	MaxRepos = 10
	// Without a token GitHub allows 60 requests an hour per address and a summary costs 4,
	// so ten repositories fit only when each is fetched about once an hour.
	anonymousTTL = time.Hour
	tokenTTL     = 5 * time.Minute
	failureTTL   = 5 * time.Minute
	commitCount  = 5
	// maxEntries bounds the in-memory cache; the least recently requested repositories go first.
	maxEntries   = 200
	fetchTimeout = 20 * time.Second
	maxBody      = 2 << 20
	maxMessage   = 200
)

// Error values of Report.Error.
const (
	ErrNotFound    = "not_found"
	ErrRateLimited = "rate_limited"
	ErrUpstream    = "upstream"
)

type Release struct {
	Tag  string `json:"tag"`
	Name string `json:"name"`
	URL  string `json:"url"`
	// PublishedAt is RFC 3339.
	PublishedAt string `json:"publishedAt"`
}

type Commit struct {
	SHA string `json:"sha"`
	// Message is the first line of the commit message.
	Message string `json:"message"`
	Author  string `json:"author"`
	URL     string `json:"url"`
	// At is the committer date, RFC 3339.
	At string `json:"at"`
}

type Summary struct {
	// Name is the repository's full name as GitHub spells it.
	Name        string `json:"name"`
	URL         string `json:"url"`
	Description string `json:"description"`
	OpenIssues  int    `json:"openIssues"`
	OpenPulls   int    `json:"openPulls"`
	// Release is the latest published non-prerelease release, null when there is none.
	Release *Release `json:"release"`
	Commits []Commit `json:"commits"`
}

// Report is one requested repository: its last good summary (null if none yet) and the
// outcome of the latest fetch.
type Report struct {
	Repo    string   `json:"repo"`
	Summary *Summary `json:"summary"`
	// FetchedAt is the Unix milliseconds of Summary, 0 when Summary is null.
	FetchedAt int64  `json:"fetchedAt"`
	Error     string `json:"error"`
}

type entry struct {
	mu        sync.Mutex
	summary   *Summary
	fetchedAt time.Time
	checkedAt time.Time
	err       string
	usedAt    time.Time
}

// Server keeps summaries in memory; nothing is stored in SQLite.
type Server struct {
	client  *http.Client
	now     func() time.Time
	mu      sync.Mutex
	entries map[string]*entry
	// blockedUntil is when GitHub's rate limit resets; no request is sent before it.
	blockedUntil time.Time
}

func New() *Server {
	return &Server{
		client:  &http.Client{Timeout: 15 * time.Second},
		now:     time.Now,
		entries: map[string]*entry{},
	}
}

func (s *Server) Register(mux *http.ServeMux, authed func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	mux.HandleFunc("GET /api/github/repos", authed(s.getRepos))
}

var (
	ownerRE = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	nameRE  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

// ValidRepo reports whether s is an "owner/name" GitHub repository name.
func ValidRepo(s string) bool {
	owner, name, ok := strings.Cut(s, "/")
	return ok && ownerRE.MatchString(owner) && nameRE.MatchString(name) && name != "." && name != ".."
}

// parseRepos reads ?repos=a/b,c/d: 1..MaxRepos valid names, repeats (ignoring case) dropped.
func parseRepos(raw string) ([]string, bool) {
	var repos []string
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !ValidRepo(part) {
			return nil, false
		}
		key := strings.ToLower(part)
		if seen[key] {
			continue
		}
		seen[key] = true
		repos = append(repos, part)
	}
	return repos, len(repos) > 0 && len(repos) <= MaxRepos
}

// getRepos answers in request order. One repository failing does not fail the others:
// each report carries its own error next to its last good summary.
func (s *Server) getRepos(w http.ResponseWriter, r *http.Request, _ int64) {
	repos, ok := parseRepos(r.URL.Query().Get("repos"))
	if !ok {
		http.Error(w, "repos must be 1 to 10 owner/name entries", http.StatusBadRequest)
		return
	}
	// Detached from the request so a closed tab still leaves the fetched summaries cached.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), fetchTimeout)
	defer cancel()
	reports := make([]Report, len(repos))
	var wg sync.WaitGroup
	for i, repo := range repos {
		wg.Add(1)
		go func() {
			defer wg.Done()
			reports[i] = s.report(ctx, repo)
		}()
	}
	wg.Wait()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(reports)
}

func (s *Server) entryFor(key string) *entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[key]
	if e == nil {
		if len(s.entries) >= maxEntries {
			var oldestKey string
			var oldest time.Time
			for k, other := range s.entries {
				if oldestKey == "" || other.usedAt.Before(oldest) {
					oldestKey, oldest = k, other.usedAt
				}
			}
			delete(s.entries, oldestKey)
		}
		e = &entry{}
		s.entries[key] = e
	}
	e.usedAt = s.now()
	return e
}

func (s *Server) rateLimited() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now().Before(s.blockedUntil)
}

func (s *Server) block(until time.Time) {
	now := s.now()
	if limit := now.Add(time.Hour); until.After(limit) {
		until = limit
	}
	if !until.After(now) {
		until = now.Add(time.Minute)
	}
	s.mu.Lock()
	if until.After(s.blockedUntil) {
		s.blockedUntil = until
	}
	s.mu.Unlock()
}

// report returns the cached report, fetching when it is stale. The entry lock is held
// during the fetch so concurrent requests reach GitHub once per repository.
func (s *Server) report(ctx context.Context, repo string) Report {
	e := s.entryFor(strings.ToLower(repo))
	e.mu.Lock()
	defer e.mu.Unlock()
	token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	ttl := anonymousTTL
	if token != "" {
		ttl = tokenTTL
	}
	if e.err != "" && ttl > failureTTL {
		ttl = failureTTL
	}
	if e.checkedAt.IsZero() || s.now().Sub(e.checkedAt) >= ttl {
		if s.rateLimited() {
			e.err = ErrRateLimited
		} else {
			summary, err := s.fetch(ctx, repo, token)
			e.checkedAt = s.now()
			e.err = err
			if err == "" {
				e.summary = summary
				e.fetchedAt = e.checkedAt
			} else if err == ErrNotFound {
				e.summary = nil
				e.fetchedAt = time.Time{}
			}
		}
	}
	out := Report{Repo: repo, Summary: e.summary, Error: e.err}
	if e.summary != nil {
		out.FetchedAt = e.fetchedAt.UnixMilli()
	}
	return out
}

var errNotFound = errors.New("not found")

type upstreamError struct{ code string }

func (e upstreamError) Error() string { return e.code }

// get decodes one GitHub API answer into out and returns the response headers.
// 404 is errNotFound; a spent rate limit blocks further requests until it resets.
func (s *Server) get(ctx context.Context, base, path, token string, out any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return nil, upstreamError{ErrUpstream}
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "dashboard")
	if token != "" {
		// The token is never logged; the request error below is not either, since it names the URL only.
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		log.Printf("github repos: request failed")
		return nil, upstreamError{ErrUpstream}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return resp.Header, errNotFound
	case resp.StatusCode == http.StatusConflict:
		// An empty repository answers its commit list with 409.
		return resp.Header, errNotFound
	case resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode == http.StatusForbidden && (resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "")):
		s.block(resetTime(resp.Header, s.now()))
		log.Printf("github repos: rate limited (status %d)", resp.StatusCode)
		return resp.Header, upstreamError{ErrRateLimited}
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		log.Printf("github repos: status %d", resp.StatusCode)
		return resp.Header, upstreamError{ErrUpstream}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out); err != nil {
		log.Printf("github repos: bad body")
		return resp.Header, upstreamError{ErrUpstream}
	}
	return resp.Header, nil
}

// resetTime is when a spent limit allows requests again: Retry-After seconds, else
// X-RateLimit-Reset (Unix seconds), else one minute.
func resetTime(h http.Header, now time.Time) time.Time {
	if v, err := strconv.Atoi(h.Get("Retry-After")); err == nil && v > 0 {
		return now.Add(time.Duration(v) * time.Second)
	}
	if v, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil && v > 0 {
		return time.Unix(v, 0)
	}
	return now.Add(time.Minute)
}

var lastPageRE = regexp.MustCompile(`<[^>]*[?&]page=(\d+)[^>]*>;\s*rel="last"`)

// lastPage reads the page count from a Link header; 0 when there is no "last" link.
func lastPage(link string) int {
	m := lastPageRE.FindStringSubmatch(link)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// webURL keeps only links into github.com, the only links the widget renders.
func webURL(s string) string {
	if strings.HasPrefix(s, "https://github.com/") {
		return s
	}
	return ""
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	line = strings.TrimSpace(line)
	if utf8.RuneCountInString(line) > maxMessage {
		line = string([]rune(line)[:maxMessage]) + "…"
	}
	return line
}

// fetch builds a summary from four calls: the repository, its open pulls (counted by
// pages of one), its latest release and its recent commits. The error is a Report.Error value.
func (s *Server) fetch(ctx context.Context, repo, token string) (*Summary, string) {
	base := strings.TrimRight(shared.EnvOr("GITHUB_API_BASE_URL", DefaultBase), "/")
	owner, name, _ := strings.Cut(repo, "/")
	prefix := "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name)
	code := func(err error) string {
		var u upstreamError
		if errors.As(err, &u) {
			return u.code
		}
		return ErrUpstream
	}

	var info struct {
		FullName        string `json:"full_name"`
		HTMLURL         string `json:"html_url"`
		Description     string `json:"description"`
		OpenIssuesCount int    `json:"open_issues_count"`
	}
	if _, err := s.get(ctx, base, prefix, token, &info); err != nil {
		if errors.Is(err, errNotFound) {
			return nil, ErrNotFound
		}
		return nil, code(err)
	}

	var pulls []json.RawMessage
	header, err := s.get(ctx, base, prefix+"/pulls?state=open&per_page=1", token, &pulls)
	if err != nil {
		return nil, code(err)
	}
	openPulls := len(pulls)
	if n := lastPage(header.Get("Link")); n > 0 {
		openPulls = n
	}

	var release struct {
		TagName     string `json:"tag_name"`
		Name        string `json:"name"`
		HTMLURL     string `json:"html_url"`
		PublishedAt string `json:"published_at"`
	}
	var latest *Release
	if _, err := s.get(ctx, base, prefix+"/releases/latest", token, &release); err == nil {
		latest = &Release{Tag: release.TagName, Name: strings.TrimSpace(release.Name), URL: webURL(release.HTMLURL), PublishedAt: release.PublishedAt}
	} else if !errors.Is(err, errNotFound) {
		return nil, code(err)
	}

	var commits []struct {
		SHA     string `json:"sha"`
		HTMLURL string `json:"html_url"`
		Commit  struct {
			Message string `json:"message"`
			Author  struct {
				Name string `json:"name"`
			} `json:"author"`
			Committer struct {
				Date string `json:"date"`
			} `json:"committer"`
		} `json:"commit"`
		Author *struct {
			Login string `json:"login"`
		} `json:"author"`
	}
	if _, err := s.get(ctx, base, prefix+"/commits?per_page="+strconv.Itoa(commitCount), token, &commits); err != nil && !errors.Is(err, errNotFound) {
		return nil, code(err)
	}

	out := &Summary{
		Name:        info.FullName,
		URL:         webURL(info.HTMLURL),
		Description: strings.TrimSpace(info.Description),
		OpenIssues:  max(info.OpenIssuesCount-openPulls, 0),
		OpenPulls:   openPulls,
		Release:     latest,
		Commits:     make([]Commit, 0, len(commits)),
	}
	if out.Name == "" {
		out.Name = repo
	}
	for _, c := range commits {
		author := c.Commit.Author.Name
		if c.Author != nil && c.Author.Login != "" {
			author = c.Author.Login
		}
		out.Commits = append(out.Commits, Commit{SHA: c.SHA, Message: firstLine(c.Commit.Message), Author: author, URL: webURL(c.HTMLURL), At: c.Commit.Committer.Date})
	}
	return out, ""
}
