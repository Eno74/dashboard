package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"dashboard/internal/shared"
)

const (
	defaultSuggestURL = "https://suggestqueries.google.com/complete/search"
	maxSuggestQuery   = 200
	maxSuggestions    = 8
)

var suggestClient = &http.Client{Timeout: 3 * time.Second}

// getSearchSuggestions relays Google's autocomplete for the search box (read-only).
// The query is neither stored nor logged; upstream URL: GOOGLE_SUGGEST_URL.
func getSearchSuggestions(w http.ResponseWriter, r *http.Request, _ int64) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) > maxSuggestQuery {
		http.Error(w, "invalid query", http.StatusBadRequest)
		return
	}
	suggestions := []string{}
	if q != "" {
		var ok bool
		if suggestions, ok = fetchSuggestions(r, q); !ok {
			http.Error(w, "suggest upstream failed", http.StatusBadGateway)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(suggestions)
}

func fetchSuggestions(r *http.Request, q string) ([]string, bool) {
	u, err := url.Parse(shared.EnvOr("GOOGLE_SUGGEST_URL", defaultSuggestURL))
	if err != nil {
		return nil, false
	}
	// client=firefox answers plain JSON: [query, [suggestion, ...], ...].
	u.RawQuery = url.Values{"client": {"firefox"}, "hl": {"ko"}, "ie": {"utf-8"}, "oe": {"utf-8"}, "q": {q}}.Encode()
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, false
	}
	resp, err := suggestClient.Do(req)
	if err != nil {
		// The error carries the URL, which contains the query.
		if r.Context().Err() == nil {
			log.Printf("search suggest: request failed")
		}
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		log.Printf("search suggest: status %d", resp.StatusCode)
		return nil, false
	}
	var body []json.RawMessage
	var list []string
	if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body) != nil ||
		len(body) < 2 || json.Unmarshal(body[1], &list) != nil {
		log.Printf("search suggest: bad body")
		return nil, false
	}
	out := make([]string, 0, min(len(list), maxSuggestions))
	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" && len(out) < maxSuggestions {
			out = append(out, s)
		}
	}
	return out, true
}
