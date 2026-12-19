package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dashboard/internal/testutil"
)

// newStaticServer builds a web dir with the layout of a Vite/WXT build plus a
// secret file beside it, and returns the handler serving that dir.
func newStaticServer(t *testing.T) (http.Handler, string) {
	t.Helper()
	parent := t.TempDir()
	web := filepath.Join(parent, "dist")
	files := map[string]string{
		"index.html":      "<!doctype html><title>home</title>",
		"sw.js":           "self.addEventListener('fetch',()=>{})",
		"assets/app.js":   "console.log(1)",
		"assets/app.css":  "body{}",
		"assets/logo.svg": "<svg/>",
		".env":            "SECRET",
	}
	for name, content := range files {
		p := filepath.Join(web, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(parent, "secret.txt"), []byte("OUTSIDE"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, h := newTestServer(t, filepath.Join(parent, "d.db"))
	s.webDir = web
	return h, web
}

func TestStaticServesHomepageAndFiles(t *testing.T) {
	h, _ := newStaticServer(t)

	for _, tc := range []struct{ target, typ, body string }{
		{"/", "text/html; charset=utf-8", "<title>home</title>"},
		{"/index.html", "text/html; charset=utf-8", "<title>home</title>"},
		{"/sw.js", "text/javascript; charset=utf-8", "addEventListener"},
		{"/assets/app.js", "text/javascript; charset=utf-8", "console.log"},
		{"/assets/app.css", "text/css; charset=utf-8", "body{}"},
		{"/assets/logo.svg", "image/svg+xml", "<svg/>"},
	} {
		rec := testutil.Do(h, "GET", tc.target, "")
		testutil.Expect(t, rec, http.StatusOK)
		if got := rec.Header().Get("Content-Type"); got != tc.typ {
			t.Errorf("%s content-type = %q, want %q", tc.target, got, tc.typ)
		}
		if rec.Header().Get("X-Frame-Options") != "DENY" || rec.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Errorf("%s lacks anti-framing/nosniff headers", tc.target)
		}
		if !strings.Contains(rec.Body.String(), tc.body) {
			t.Errorf("%s body = %q", tc.target, rec.Body.String())
		}
	}

	head := testutil.Do(h, "HEAD", "/", "")
	testutil.Expect(t, head, http.StatusOK)
	if head.Body.Len() != 0 {
		t.Fatalf("HEAD returned a body: %q", head.Body.String())
	}
}

func TestStaticMissingAndUnsafePathsAre404(t *testing.T) {
	h, _ := newStaticServer(t)

	for _, target := range []string{
		"/missing.js",
		"/assets/missing.js",
		"/assets",
		"/assets/",
		"/.env",
		"/%2e%2eenv",
		"/../secret.txt",
		"/..%2fsecret.txt",
		"/%2e%2e/secret.txt",
		"/assets/..%2f..%2fsecret.txt",
		"/assets/%2e%2e/%2e%2e/secret.txt",
		"/assets%5c..%5c..%5csecret.txt",
		"/index.html%00",
	} {
		rec := testutil.Do(h, "GET", target, "")
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404 (body %q)", target, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "OUTSIDE") || strings.Contains(rec.Body.String(), "SECRET") {
			t.Errorf("GET %s leaked a file", target)
		}
	}
}

func TestStaticRejectsWrites(t *testing.T) {
	h, _ := newStaticServer(t)
	testutil.Expect(t, testutil.Do(h, "POST", "/", "{}"), http.StatusMethodNotAllowed)
	testutil.Expect(t, testutil.Do(h, "PUT", "/assets/app.js", "x"), http.StatusMethodNotAllowed)
}

func TestStaticDoesNotShadowOrLeakIntoAPI(t *testing.T) {
	h, _ := newStaticServer(t)

	// Real API routes still answer; they never return the homepage.
	rec := testutil.Do(h, "GET", "/api/links", "")
	testutil.Expect(t, rec, http.StatusOK)
	if strings.Contains(rec.Body.String(), "<title>") {
		t.Fatalf("API returned homepage: %s", rec.Body.String())
	}
	testutil.Expect(t, testutil.Do(h, "POST", "/api/todos", `{"title":"a"}`), http.StatusCreated)

	// Unknown API paths are 404, not index.html, for every spelling.
	for _, target := range []string{"/api", "/api/", "/api/nothing", "/api/todos/x/y", "/api/../index.html"} {
		rec := testutil.Do(h, "GET", target, "")
		if strings.Contains(rec.Body.String(), "<title>home</title>") {
			t.Errorf("GET %s returned the homepage", target)
		}
	}
	testutil.Expect(t, testutil.Do(h, "GET", "/api/nothing", ""), http.StatusNotFound)
	testutil.Expect(t, testutil.Do(h, "GET", "/api", ""), http.StatusNotFound)
	testutil.Expect(t, testutil.Do(h, "POST", "/api/unknown/x", "{}"), http.StatusNotFound)
}

func TestStaticAbsentWebDirKeepsAPIWorking(t *testing.T) {
	s, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	s.webDir = filepath.Join(t.TempDir(), "does-not-exist")

	testutil.Expect(t, testutil.Do(h, "GET", "/", ""), http.StatusNotFound)
	testutil.Expect(t, testutil.Do(h, "GET", "/sw.js", ""), http.StatusNotFound)
	testutil.Expect(t, testutil.Do(h, "GET", "/api/links", ""), http.StatusOK)
	testutil.Expect(t, testutil.Do(h, "GET", "/api/todos", ""), http.StatusOK)
}

// Without an allowed tailnet login nothing is served: not the homepage, not a file, not the API.
func TestEverythingNeedsAnAllowedLogin(t *testing.T) {
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	_, s.webDir = newStaticServer(t)
	for name, h := range map[string]http.Handler{"no login": s.routes(), "stranger": asLogin(s.routes(), "stranger@example.com")} {
		for _, target := range []string{"/", "/sw.js", "/assets/app.js", "/api/auth/me", "/api/todos", "/api/meals?dorm=invalid", "/api/layout", "/api/nothing"} {
			rec := testutil.Do(h, "GET", target, "")
			if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "home") {
				t.Errorf("%s: GET %s = %d", name, target, rec.Code)
			}
		}
	}
	testutil.Expect(t, testutil.Do(asLogin(s.routes(), "b@example.com"), "GET", "/", ""), http.StatusOK)
}

func doOrigin(h http.Handler, method, target, body, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Host = "dash.tailnet.ts.net"
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestCrossOriginWritesRejected(t *testing.T) {
	h, _ := newStaticServer(t)
	const self = "https://dash.tailnet.ts.net"
	const todo = `{"title":"a"}`

	// Same HTTPS origin is allowed. Without Origin, only a browser-marked same-origin request is.
	testutil.Expect(t, doOrigin(h, "POST", "/api/todos", todo, self), http.StatusCreated)
	testutil.Expect(t, doOrigin(h, "POST", "/api/todos", todo, ""), http.StatusForbidden)
	testutil.Expect(t, testutil.Do(h, "POST", "/api/todos", todo), http.StatusCreated)
	testutil.Expect(t, doOrigin(h, "PUT", "/api/links", `[]`, self), http.StatusNoContent)

	// Everything else with an Origin is rejected for every unsafe method.
	for _, origin := range []string{
		"https://evil.example",
		"http://dash.tailnet.ts.net", // plain HTTP is not the HTTPS origin
		"https://dash.tailnet.ts.net:8443",
		"https://dash.tailnet.ts.net.evil.example",
		"https://evil.example/https://dash.tailnet.ts.net",
		"null",
		"moz-extension://abc",
	} {
		for _, c := range []struct{ method, target string }{
			{"POST", "/api/todos"},
			{"PUT", "/api/links"},
			{"PATCH", "/api/todos/1"},
			{"DELETE", "/api/todos/1"},
		} {
			rec := doOrigin(h, c.method, c.target, todo, origin)
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s %s Origin %q = %d, want 403", c.method, c.target, origin, rec.Code)
			}
		}
	}

	// Rejected writes changed nothing: only the two accepted todos exist.
	rec := doOrigin(h, "GET", "/api/todos", "", "https://evil.example")
	testutil.Expect(t, rec, http.StatusOK)
	if got := strings.Count(rec.Body.String(), `"title"`); got != 2 {
		t.Fatalf("todos = %s", rec.Body.String())
	}
}

// The tailnet identity comes with every request of the owner's browser, so another site's page
// must not read the API through it: only the dashboard's own pages and navigations may.
func TestCrossSiteAPIReadsRejected(t *testing.T) {
	h, _ := newStaticServer(t)
	get := func(target, site, mode string) int {
		req := httptest.NewRequest("GET", target, nil)
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
			req.Header.Set("Sec-Fetch-Mode", mode)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	for _, tc := range []struct {
		target, site, mode string
		want               int
	}{
		{"/api/todos", "same-origin", "cors", http.StatusOK},
		{"/api/todos", "none", "navigate", http.StatusOK}, // typed into the address bar
		{"/api/todos", "", "", http.StatusOK},             // not a browser
		{"/api/todos", "cross-site", "cors", http.StatusForbidden},
		{"/api/todos", "cross-site", "no-cors", http.StatusForbidden}, // <img>, <script>
		{"/api/todos", "same-site", "no-cors", http.StatusForbidden},  // another tailnet service
		{"/api/mail/image?url=https%3A%2F%2Fexample.com%2Fa.png", "cross-site", "no-cors", http.StatusForbidden},
		// A provider returning to an OAuth callback is a navigation from another site.
		{"/api/calendar/callback?error=access_denied", "cross-site", "navigate", http.StatusSeeOther},
		{"/", "cross-site", "navigate", http.StatusOK},
		{"/assets/app.js", "cross-site", "no-cors", http.StatusOK},
	} {
		if got := get(tc.target, tc.site, tc.mode); got != tc.want {
			t.Errorf("GET %s from %s (%s) = %d, want %d", tc.target, tc.site, tc.mode, got, tc.want)
		}
	}
}
