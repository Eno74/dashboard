package githubrepos

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dashboard/internal/testutil"
)

// fakeGitHub answers like the GitHub REST API for octo/demo (release, 3 open pulls over
// pages of one, 2 commits) and octo/empty (no release, no commits); anything else is 404.
func fakeGitHub(t *testing.T, calls *atomic.Int32, auth *atomic.Value) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		auth.Store(r.Header.Get("Authorization"))
		if r.Header.Get("User-Agent") == "" {
			t.Errorf("request without User-Agent")
		}
		switch r.URL.Path {
		case "/repos/octo/demo":
			w.Write([]byte(`{"full_name":"Octo/demo","html_url":"https://github.com/Octo/demo","description":" A demo ","open_issues_count":7}`))
		case "/repos/octo/demo/pulls":
			w.Header().Set("Link", `<`+srv.URL+`/repositories/1/pulls?state=open&per_page=1&page=2>; rel="next", <`+srv.URL+`/repositories/1/pulls?state=open&per_page=1&page=3>; rel="last"`)
			w.Write([]byte(`[{"number":9}]`))
		case "/repos/octo/demo/releases/latest":
			w.Write([]byte(`{"tag_name":"v1.2.0","name":"Fast","html_url":"https://github.com/Octo/demo/releases/tag/v1.2.0","published_at":"2026-12-01T10:00:00Z"}`))
		case "/repos/octo/demo/commits":
			if r.URL.Query().Get("per_page") != "5" {
				t.Errorf("commits per_page = %q", r.URL.Query().Get("per_page"))
			}
			w.Write([]byte(`[
				{"sha":"abc","html_url":"https://github.com/Octo/demo/commit/abc","commit":{"message":"fix: thing\n\nlong body","author":{"name":"Ann"},"committer":{"date":"2026-12-19T09:00:00Z"}},"author":{"login":"ann"}},
				{"sha":"def","html_url":"javascript:alert(1)","commit":{"message":"init","author":{"name":"Bo"},"committer":{"date":"2026-12-18T09:00:00Z"}},"author":null}
			]`))
		case "/repos/octo/empty":
			w.Write([]byte(`{"full_name":"octo/empty","html_url":"https://github.com/octo/empty","description":null,"open_issues_count":0}`))
		case "/repos/octo/empty/pulls":
			w.Write([]byte(`[]`))
		case "/repos/octo/empty/commits":
			w.WriteHeader(http.StatusConflict)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) []Report {
	t.Helper()
	testutil.Expect(t, rec, http.StatusOK)
	var got []Report
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestRepos(t *testing.T) {
	var calls atomic.Int32
	var auth atomic.Value
	srv := fakeGitHub(t, &calls, &auth)
	t.Setenv("GITHUB_API_BASE_URL", srv.URL)
	t.Setenv("GITHUB_TOKEN", "")
	s := New()
	h := testutil.AsUser(testutil.Authed(s.getRepos), 1)

	got := decode(t, testutil.Do(h, "GET", "/api/github/repos?repos=octo/demo,octo/empty,octo/missing,OCTO/demo", ""))
	if len(got) != 3 || got[0].Repo != "octo/demo" || got[1].Repo != "octo/empty" || got[2].Repo != "octo/missing" {
		t.Fatalf("reports = %+v", got)
	}
	demo := got[0].Summary
	if demo == nil || got[0].Error != "" || got[0].FetchedAt == 0 {
		t.Fatalf("demo = %+v", got[0])
	}
	if demo.Name != "Octo/demo" || demo.Description != "A demo" || demo.OpenPulls != 3 || demo.OpenIssues != 4 {
		t.Errorf("demo summary = %+v", demo)
	}
	if demo.Release == nil || demo.Release.Tag != "v1.2.0" || demo.Release.PublishedAt != "2026-12-01T10:00:00Z" {
		t.Errorf("release = %+v", demo.Release)
	}
	if len(demo.Commits) != 2 || demo.Commits[0].Message != "fix: thing" || demo.Commits[0].Author != "ann" ||
		demo.Commits[1].Author != "Bo" || demo.Commits[1].URL != "" {
		t.Errorf("commits = %+v", demo.Commits)
	}
	if e := got[1]; e.Summary == nil || e.Summary.Release != nil || len(e.Summary.Commits) != 0 || e.Summary.OpenPulls != 0 {
		t.Errorf("empty = %+v", e)
	}
	if m := got[2]; m.Summary != nil || m.Error != ErrNotFound || m.FetchedAt != 0 {
		t.Errorf("missing = %+v", m)
	}
	if auth.Load() != "" {
		t.Errorf("Authorization sent without a token")
	}

	// Cached for an hour without a token, whatever the spelling.
	before := calls.Load()
	decode(t, testutil.Do(h, "GET", "/api/github/repos?repos=OCTO/Demo", ""))
	if calls.Load() != before {
		t.Errorf("cached repository reached upstream")
	}

	// With a token the summary is fresh for 5 minutes and the token goes in the header.
	t.Setenv("GITHUB_TOKEN", "test-token")
	now := time.Now()
	s.now = func() time.Time { return now.Add(6 * time.Minute) }
	decode(t, testutil.Do(h, "GET", "/api/github/repos?repos=octo/demo", ""))
	if calls.Load() == before || auth.Load() != "Bearer test-token" {
		t.Errorf("token refresh: calls %d→%d, auth %q", before, calls.Load(), auth.Load())
	}
}

func TestReposRateLimitKeepsLastSummary(t *testing.T) {
	var limited atomic.Bool
	var calls atomic.Int32
	reset := time.Now().Add(30 * time.Minute).Unix()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if limited.Load() {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset, 10))
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch {
		case r.URL.Path == "/repos/a/b":
			w.Write([]byte(`{"full_name":"a/b","html_url":"https://github.com/a/b","open_issues_count":1}`))
		case strings.HasSuffix(r.URL.Path, "/pulls"), strings.HasSuffix(r.URL.Path, "/commits"):
			w.Write([]byte(`[]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("GITHUB_API_BASE_URL", srv.URL)
	t.Setenv("GITHUB_TOKEN", "")
	s := New()
	h := testutil.AsUser(testutil.Authed(s.getRepos), 1)
	first := decode(t, testutil.Do(h, "GET", "/api/github/repos?repos=a/b", ""))
	if first[0].Summary == nil || first[0].Summary.OpenIssues != 1 {
		t.Fatalf("first = %+v", first[0])
	}

	limited.Store(true)
	now := time.Now()
	s.now = func() time.Time { return now.Add(2 * time.Hour) }
	got := decode(t, testutil.Do(h, "GET", "/api/github/repos?repos=a/b,c/d", ""))
	if got[0].Error != ErrRateLimited || got[0].Summary == nil || got[0].FetchedAt != first[0].FetchedAt {
		t.Errorf("limited a/b = %+v", got[0])
	}
	if got[1].Error != ErrRateLimited || got[1].Summary != nil {
		t.Errorf("limited c/d = %+v", got[1])
	}

	// Until the limit resets nothing more is sent.
	before := calls.Load()
	decode(t, testutil.Do(h, "GET", "/api/github/repos?repos=e/f", ""))
	if calls.Load() != before {
		t.Errorf("request sent while rate limited")
	}
}

func TestReposRejectsBadNames(t *testing.T) {
	h := testutil.AsUser(testutil.Authed(New().getRepos), 1)
	many := ""
	for i := range MaxRepos + 1 {
		many += "o/r" + strconv.Itoa(i) + ","
	}
	for _, q := range []string{"", "repos=", "repos=octo", "repos=octo/..", "repos=-octo/x", "repos=octo/a%2Fb", "repos=a/b/c", "repos=" + many} {
		testutil.Expect(t, testutil.Do(h, "GET", "/api/github/repos?"+q, ""), http.StatusBadRequest)
	}
}
