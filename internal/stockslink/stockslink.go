// Package stockslink hands the stocks feature over to the separate stocks service. With
// DASHBOARD_STOCKS_URL set, GET /api/stocks-link tells the page where the service lives, so the
// stocks widget and the #/stocks pages move there, and GET /api/stocks-summary passes on the
// service's GET /api/summary to the stocks owner (DASHBOARD_STOCKS_EMAIL) for the summary card. The
// summary token (DASHBOARD_STOCKS_SUMMARY_TOKEN) is sent to the service only; no response or log
// carries it, and the browser never calls the service's API.
package stockslink

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"dashboard/internal/shared"
)

const (
	urlEnv      = "DASHBOARD_STOCKS_URL"
	tokenEnv    = "DASHBOARD_STOCKS_SUMMARY_TOKEN"
	ownerEnv    = "DASHBOARD_STOCKS_EMAIL"
	minTokenLen = 32

	// The service limits the token to 60 requests a minute; one fetch a minute serves every tab.
	summaryTTL     = time.Minute
	failureTTL     = 15 * time.Second
	summaryTimeout = 5 * time.Second
	maxSummaryBody = 256 << 10
	// maxItems is the contract's upper bound: the owner's first 20 watchlist symbols.
	maxItems = 20
)

// Weather values of the summary contract; anything else is passed on as null.
var weathers = map[string]bool{"clear": true, "partly": true, "rain": true}

// Server answers the hand-off routes.
type Server struct {
	db     *sql.DB
	url    string // service origin without a trailing slash; "": hand-off off
	owner  string // lowercase DASHBOARD_STOCKS_EMAIL; "": nobody sees the summary
	token  string // "": summary unconfigured (503)
	client *http.Client
	now    func() time.Time

	mu     sync.Mutex // one upstream fetch at a time; the others wait for its cached result
	cached *fetched
}

// fetched is one upstream result: a summary or the failure that is cached briefly.
type fetched struct {
	summary *Summary
	err     error
	until   time.Time
}

// Summary is GET /api/stocks-summary: the service's answer with only the contract's fields. AsOf
// (RFC 3339) is null when the service has no figure's time.
type Summary struct {
	AsOf    *string `json:"asOf"`
	Weather *string `json:"weather"`
	Items   []Item  `json:"items"`
}

// Item is one watchlist symbol of the summary. ChangeRate is in percent (1.71 = +1.71%). Unknown
// values are null, never 0.
type Item struct {
	Symbol     string   `json:"symbol"`
	Name       string   `json:"name"`
	Currency   string   `json:"currency"`
	Price      *float64 `json:"price"`
	ChangeRate *float64 `json:"changeRate"`
	Grade      *int     `json:"grade"`
}

// Load reads the hand-off settings once. An unset DASHBOARD_STOCKS_URL turns the hand-off off; a
// malformed one is an error, so a typo stops the server instead of silently keeping the old pages.
func Load(db *sql.DB) (*Server, error) {
	s := &Server{db: db, client: &http.Client{
		Timeout: summaryTimeout,
		// The token goes to the configured origin only: a redirect is a failed fetch, not followed.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, now: time.Now}
	raw := strings.TrimSpace(os.Getenv(urlEnv))
	if raw == "" {
		return s, nil
	}
	origin, err := parseOrigin(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", urlEnv, err)
	}
	s.url = origin
	s.owner = strings.ToLower(strings.TrimSpace(os.Getenv(ownerEnv)))
	// The service compares the token with surrounding spaces removed; so does this side.
	if token := strings.TrimSpace(os.Getenv(tokenEnv)); len(token) >= minTokenLen {
		s.token = token
	} else {
		log.Printf("%s is unset or shorter than %d characters; the stocks summary is off", tokenEnv, minTokenLen)
	}
	if s.owner == "" {
		log.Printf("%s is unset; nobody sees the stocks summary", ownerEnv)
	}
	return s, nil
}

// parseOrigin accepts an https origin such as https://stocks.example.com, or http on a loopback
// host (local previews and tests), and returns it without a trailing slash. The token travels to it,
// so plain http elsewhere is refused; the page navigates to it, so paths, queries and credentials are too.
func parseOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("not a URL")
	}
	secure := u.Scheme == "https" || (u.Scheme == "http" && shared.IsLoopback(u.Hostname()))
	if !secure || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", errors.New("want an https origin such as https://stocks.example.com")
	}
	return u.Scheme + "://" + u.Host, nil
}

// Enabled reports whether the stocks service took over (DASHBOARD_STOCKS_URL set).
func (s *Server) Enabled() bool { return s.url != "" }

// Register adds the hand-off routes to mux behind authed, the caller's session check.
func (s *Server) Register(mux *http.ServeMux, authed func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	mux.HandleFunc("GET /api/stocks-link", authed(s.getLink))
	mux.HandleFunc("GET /api/stocks-summary", authed(s.getSummary))
}

// getLink answers {"url": origin} with the hand-off on and {"url": null} with it off, for every account.
func (s *Server) getLink(w http.ResponseWriter, _ *http.Request, _ int64) {
	var link struct {
		URL *string `json:"url"`
	}
	if s.url != "" {
		link.URL = &s.url
	}
	shared.WriteJSON(w, http.StatusOK, link)
}

// getSummary passes on the service's summary to the stocks owner only: other accounts must not
// receive quotes (docs/architecture.md section 5).
func (s *Server) getSummary(w http.ResponseWriter, r *http.Request, uid int64) {
	if s.url == "" {
		http.NotFound(w, r)
		return
	}
	var email string
	if err := s.db.QueryRowContext(r.Context(), `SELECT email FROM users WHERE id = ?`, uid).Scan(&email); err != nil {
		shared.InternalError(w, "read stocks summary user", err)
		return
	}
	if s.owner == "" || strings.ToLower(email) != s.owner {
		http.Error(w, "stocks summary is for the stocks owner", http.StatusForbidden)
		return
	}
	if s.token == "" {
		http.Error(w, "stocks summary not configured", http.StatusServiceUnavailable)
		return
	}
	summary, err := s.summary(r.Context())
	if err != nil {
		http.Error(w, "stocks summary unavailable", http.StatusBadGateway)
		return
	}
	shared.WriteJSON(w, http.StatusOK, summary)
}

// summary returns the cached upstream result while it is fresh, else fetches it once.
func (s *Server) summary(ctx context.Context) (*Summary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.cached; c != nil && s.now().Before(c.until) {
		return c.summary, c.err
	}
	summary, err := s.fetch(ctx)
	if err != nil {
		// Only the failed step: the response body and the token stay out of the log.
		log.Printf("stocks summary: %v", err)
		s.cached = &fetched{err: err, until: s.now().Add(failureTTL)}
		return nil, err
	}
	s.cached = &fetched{summary: summary, until: s.now().Add(summaryTTL)}
	return summary, nil
}

func (s *Server) fetch(ctx context.Context) (*Summary, error) {
	// The request outlives a caller that gives up, so the waiting tabs still get its result; the
	// client's timeout bounds it.
	req, err := http.NewRequestWithContext(context.WithoutCancel(ctx), http.MethodGet, s.url+"/api/summary", nil)
	if err != nil {
		return nil, errors.New("build request")
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Accept", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		var timeout interface{ Timeout() bool }
		if errors.As(err, &timeout) && timeout.Timeout() {
			return nil, errors.New("request timed out")
		}
		return nil, errors.New("request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxSummaryBody))
		return nil, fmt.Errorf("upstream status %d", resp.StatusCode)
	}
	var body struct {
		AsOf    *string `json:"asOf"`
		Weather any     `json:"weather"`
		Items   []struct {
			Symbol     string   `json:"symbol"`
			Name       string   `json:"name"`
			Currency   string   `json:"currency"`
			Price      *float64 `json:"price"`
			ChangeRate *float64 `json:"changeRate"`
			Grade      *float64 `json:"grade"`
		} `json:"items"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxSummaryBody)).Decode(&body); err != nil {
		return nil, errors.New("malformed response")
	}
	if body.AsOf != nil {
		if _, err := time.Parse(time.RFC3339, *body.AsOf); err != nil {
			return nil, errors.New("malformed asOf")
		}
	}
	summary := &Summary{AsOf: body.AsOf, Items: []Item{}}
	if weather, ok := body.Weather.(string); ok && weathers[weather] {
		summary.Weather = &weather
	}
	for _, in := range body.Items {
		if len(summary.Items) == maxItems {
			break
		}
		// A row the card cannot place (no symbol, unknown currency) is left out.
		if in.Symbol == "" || (in.Currency != "KRW" && in.Currency != "USD") {
			continue
		}
		item := Item{Symbol: in.Symbol, Name: in.Name, Currency: in.Currency, Price: in.Price, ChangeRate: in.ChangeRate}
		if g := in.Grade; g != nil && *g == float64(int(*g)) && *g >= -2 && *g <= 2 {
			grade := int(*g)
			item.Grade = &grade
		}
		summary.Items = append(summary.Items, item)
	}
	return summary, nil
}
