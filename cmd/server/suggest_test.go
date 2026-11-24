package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"dashboard/internal/testutil"
)

func TestSearchSuggestions(t *testing.T) {
	requests := 0
	var gotQuery url.Values
	body := `["날씨",["날씨"," 날씨 서울 ","","a","b","c","d","e","f","g"],[],{"google:suggestsubtypes":[]}]`
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		gotQuery = r.URL.Query()
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	defer srv.Close()
	t.Setenv("GOOGLE_SUGGEST_URL", srv.URL)
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))

	rec := testutil.Do(h, "GET", "/api/search/suggest?q="+url.QueryEscape(" 날씨 "), "")
	testutil.Expect(t, rec, http.StatusOK)
	if gotQuery.Get("q") != "날씨" || gotQuery.Get("client") != "firefox" || gotQuery.Get("oe") != "utf-8" {
		t.Errorf("upstream query = %v", gotQuery)
	}
	var got []string
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, "|") != "날씨|날씨 서울|a|b|c|d|e|f" {
		t.Errorf("suggestions = %q", got)
	}

	// An empty query answers [] without asking Google.
	before := requests
	rec = testutil.Do(h, "GET", "/api/search/suggest?q=+", "")
	testutil.Expect(t, rec, http.StatusOK)
	if strings.TrimSpace(rec.Body.String()) != "[]" || requests != before {
		t.Errorf("empty query: body %q, upstream calls %d", rec.Body.String(), requests-before)
	}

	testutil.Expect(t, testutil.Do(h, "GET", "/api/search/suggest?q="+strings.Repeat("가", maxSuggestQuery+1), ""), http.StatusBadRequest)

	body = `<html>sorry</html>`
	testutil.Expect(t, testutil.Do(h, "GET", "/api/search/suggest?q=x", ""), http.StatusBadGateway)
	status = http.StatusTooManyRequests
	testutil.Expect(t, testutil.Do(h, "GET", "/api/search/suggest?q=x", ""), http.StatusBadGateway)
}
