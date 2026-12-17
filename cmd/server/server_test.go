package main

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dashboard/internal/auth"
	"dashboard/internal/calendar"
	"dashboard/internal/hackathons"
	"dashboard/internal/mail"
	"dashboard/internal/oauth"
	"dashboard/internal/serverstatus"
	"dashboard/internal/shared"
	"dashboard/internal/stockslink"
	"dashboard/internal/store"
	"dashboard/internal/testutil"
)

func newTestServer(t *testing.T, path string) (*server, http.Handler) {
	t.Helper()
	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	google, tokens := testutil.OAuth(t)
	s := &server{db: db, hackathons: hackathons.New(db), serverStatus: serverstatus.Load(db)}
	if s.stocksLink, err = stockslink.Load(db); err != nil {
		t.Fatal(err)
	}
	s.calendar = calendar.New(db, google, tokens)
	s.auth = auth.New(db, google, tokens, s.calendar.Forget)
	s.mail = mail.New(db, google, tokens, s.auth.SessionUser)
	return s, withSession(s.routes(), signInForTest(t, s, "sub-a", "a@example.com"))
}

// Stocks live in the separate service: the old stocks routes are gone, the page learns the service's
// origin and only the stocks owner gets the service's summary.
func TestStocksLiveInTheService(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"asOf":"2026-11-27T06:30:00Z","weather":"clear","items":[]}`))
	}))
	t.Cleanup(upstream.Close)
	t.Setenv("DASHBOARD_STOCKS_EMAIL", "owner@example.com")
	t.Setenv("DASHBOARD_STOCKS_URL", upstream.URL)
	t.Setenv("DASHBOARD_STOCKS_SUMMARY_TOKEN", "test-summary-token-0123456789abcdef")
	s, other := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	owner := withSession(s.routes(), signInForTest(t, s, "sub-o", "owner@example.com"))
	testutil.Expect(t, testutil.Do(owner, http.MethodGet, "/api/stocks/watchlist", ""), http.StatusNotFound)
	if got := testutil.Body(t, other, http.MethodGet, "/api/stocks-link", "", http.StatusOK); got != `{"url":"`+upstream.URL+`"}` {
		t.Fatalf("link = %s", got)
	}
	testutil.Expect(t, testutil.Do(s.routes(), http.MethodGet, "/api/stocks-summary", ""), http.StatusUnauthorized)
	testutil.Expect(t, testutil.Do(other, http.MethodGet, "/api/stocks-summary", ""), http.StatusForbidden)
	testutil.Expect(t, testutil.Do(owner, http.MethodGet, "/api/stocks-summary", ""), http.StatusOK)
}

// signInForTest stores the account and a 30-day session as a Google sign-in does, and returns the session token.
func signInForTest(t *testing.T, s *server, sub, email string) string {
	t.Helper()
	var uid int64
	if err := s.db.QueryRow(`INSERT INTO users (google_sub, email, created_at) VALUES (?, ?, 0) ON CONFLICT (google_sub) DO UPDATE SET email = excluded.email RETURNING id`, sub, email).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	token := oauth.RandomToken()
	hash := sha256.Sum256([]byte(token))
	now := shared.NowMillis()
	if _, err := s.db.Exec(`INSERT INTO sessions (token_hash, user_id, expires_at, created_at) VALUES (?, ?, ?, ?)`, hash[:], uid, now+(30*24*time.Hour).Milliseconds(), now); err != nil {
		t.Fatal(err)
	}
	return token
}

func withSession(h http.Handler, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie(auth.SessionCookie); err != nil {
			r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: token})
		}
		h.ServeHTTP(w, r)
	})
}

func TestTodosPersistAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.db")
	s, h := newTestServer(t, path)

	rec := testutil.Do(h, "POST", "/api/todos", `{"title":"a"}`)
	testutil.Expect(t, rec, http.StatusCreated)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"id":1,"title":"a","done":false}` {
		t.Fatalf("create body = %s", got)
	}
	testutil.Expect(t, testutil.Do(h, "POST", "/api/todos", `{"title":"b","done":true}`), http.StatusCreated)
	testutil.Expect(t, testutil.Do(h, "PATCH", "/api/todos/1", `{"done":true}`), http.StatusOK)
	testutil.Expect(t, testutil.Do(h, "DELETE", "/api/todos/2", ""), http.StatusNoContent)
	_ = s.db.Close()

	_, h = newTestServer(t, path)
	rec = testutil.Do(h, "GET", "/api/todos", "")
	testutil.Expect(t, rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `[{"id":1,"title":"a","done":true}]` {
		t.Fatalf("todos after reopen = %s", got)
	}
	// Deleted IDs are never reused.
	rec = testutil.Do(h, "POST", "/api/todos", `{"title":"c"}`)
	if !strings.Contains(rec.Body.String(), `"id":3`) {
		t.Fatalf("id reused: %s", rec.Body.String())
	}
}

func TestTodoErrors(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	testutil.Expect(t, testutil.Do(h, "POST", "/api/todos", `{`), http.StatusBadRequest)
	testutil.Expect(t, testutil.Do(h, "POST", "/api/todos", `{"title":"  "}`), http.StatusBadRequest)
	testutil.Expect(t, testutil.Do(h, "PATCH", "/api/todos/x", `{}`), http.StatusBadRequest)
	testutil.Expect(t, testutil.Do(h, "PATCH", "/api/todos/99", `{"done":true}`), http.StatusNotFound)
	testutil.Expect(t, testutil.Do(h, "DELETE", "/api/todos/x", ""), http.StatusBadRequest)
	testutil.Expect(t, testutil.Do(h, "DELETE", "/api/todos/99", ""), http.StatusNotFound)
}

func TestLinksReplaceOrderAndPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.db")
	s, h := newTestServer(t, path)

	rec := testutil.Do(h, "GET", "/api/links", "")
	testutil.Expect(t, rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `[]` {
		t.Fatalf("empty links = %s", got)
	}

	testutil.Expect(t, testutil.Do(h, "PUT", "/api/links", `[{"title":"B","url":"https://b.example"},{"title":"A","url":"http://a.example/x"}]`), http.StatusNoContent)
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/links", `[{"title":"Z","url":"https://z.example","home":false},{"title":"A","url":"https://a.example"}]`), http.StatusNoContent)
	_ = s.db.Close()

	_, h = newTestServer(t, path)
	rec = testutil.Do(h, "GET", "/api/links", "")
	// A link sent without home stays a start-screen shortcut.
	want := `[{"title":"Z","url":"https://z.example","home":false,"icon":""},{"title":"A","url":"https://a.example","home":true,"icon":""}]`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Fatalf("links after reopen = %s", got)
	}

	testutil.Expect(t, testutil.Do(h, "PUT", "/api/links", `[]`), http.StatusNoContent)
	if got := strings.TrimSpace(testutil.Do(h, "GET", "/api/links", "").Body.String()); got != `[]` {
		t.Fatalf("links after clearing = %s", got)
	}
}

func TestLinksInvalidInputKeepsExisting(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/links", `[{"title":"A","url":"https://a.example"}]`), http.StatusNoContent)

	for _, body := range []string{
		`{`,
		`null`,
		`{"title":"A"}`,
		`[{"title":"","url":"https://a.example"}]`,
		`[{"title":"A","url":"javascript:alert(1)"}]`,
		`[{"title":"A","url":"https://user:pw@a.example"}]`,
		`[{"title":"A","url":"/relative"}]`,
		`[{"title":"ok","url":"https://ok.example"},{"title":"bad","url":"ftp://x"}]`,
	} {
		testutil.Expect(t, testutil.Do(h, "PUT", "/api/links", body), http.StatusBadRequest)
	}

	got := strings.TrimSpace(testutil.Do(h, "GET", "/api/links", "").Body.String())
	if got != `[{"title":"A","url":"https://a.example","home":true,"icon":""}]` {
		t.Fatalf("links changed by rejected PUT: %s", got)
	}
}

// pngIcon is a data: URL of a real n×n PNG.
func pngIcon(t *testing.T, n int) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, n, n))); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestLinkIcons(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	icon := pngIcon(t, 96)
	list := func() string {
		t.Helper()
		return strings.TrimSpace(testutil.Body(t, h, "GET", "/api/links", "", http.StatusOK))
	}
	link := func(title, url, icon string) string {
		return `{"title":"` + title + `","url":"` + url + `","home":true,"icon":"` + icon + `"}`
	}

	testutil.Expect(t, testutil.Do(h, "PUT", "/api/links", `[`+link("A", "https://a.example", icon)+`,`+link("B", "https://b.example", "")+`]`), http.StatusNoContent)
	if got, want := list(), `[`+link("A", "https://a.example", icon)+`,`+link("B", "https://b.example", "")+`]`; got != want {
		t.Fatalf("links with icon = %s", got)
	}

	// A client from before custom icons sends no icon (here after reordering):
	// each link keeps the icon saved for its URL.
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/links", `[{"title":"B","url":"https://b.example"},{"title":"A2","url":"https://a.example"}]`), http.StatusNoContent)
	if got, want := list(), `[`+link("B", "https://b.example", "")+`,`+link("A2", "https://a.example", icon)+`]`; got != want {
		t.Fatalf("links after icon-less PUT = %s", got)
	}

	// An explicit "" goes back to the site favicon.
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/links", `[`+link("A", "https://a.example", "")+`]`), http.StatusNoContent)
	if got, want := list(), `[`+link("A", "https://a.example", "")+`]`; got != want {
		t.Fatalf("links after reverting icon = %s", got)
	}

	// Removing a link removes its icon: re-adding the URL without an icon finds none.
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/links", `[`+link("A", "https://a.example", icon)+`]`), http.StatusNoContent)
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/links", `[]`), http.StatusNoContent)
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/links", `[{"title":"A","url":"https://a.example"}]`), http.StatusNoContent)
	if got, want := list(), `[`+link("A", "https://a.example", "")+`]`; got != want {
		t.Fatalf("re-added link = %s", got)
	}

	svg := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	large := pngIcon(t, 2048) // a blank PNG compresses well; pad it past the cap
	largeBytes, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(large, "data:image/png;base64,"))
	large = "data:image/png;base64," + base64.StdEncoding.EncodeToString(append(largeBytes, make([]byte, 64<<10)...))
	for name, bad := range map[string]string{
		"svg":            svg,
		"svg as png":     "data:image/png;base64," + strings.TrimPrefix(svg, "data:image/svg+xml;base64,"),
		"png as jpeg":    "data:image/jpeg;base64," + strings.TrimPrefix(icon, "data:image/png;base64,"),
		"too large":      large,
		"not base64":     "data:image/png;base64,%%%",
		"not a data URL": "https://a.example/icon.png",
		"empty payload":  "data:image/png;base64,",
	} {
		rec := testutil.Do(h, "PUT", "/api/links", `[`+link("X", "https://x.example", bad)+`]`)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", name, rec.Code)
		}
	}
	if got, want := list(), `[`+link("A", "https://a.example", "")+`]`; got != want {
		t.Fatalf("links changed by rejected icons = %s", got)
	}
}

// Links saved before the home and icon columns existed stay start-screen shortcuts with the site favicon.
func TestLinksHomeMigrationKeepsShortcuts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
CREATE TABLE links (
  id       INTEGER PRIMARY KEY,
  user_id  INTEGER,
  position INTEGER NOT NULL,
  title    TEXT    NOT NULL,
  url      TEXT    NOT NULL,
  UNIQUE (user_id, position)
) STRICT;
INSERT INTO links (user_id, position, title, url) VALUES (NULL, 0, 'old', 'https://old.example');
`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, _ := newTestServer(t, path)
	var home int
	if err := s.db.QueryRow(`SELECT home FROM links WHERE title = 'old'`).Scan(&home); err != nil || home != 1 {
		t.Fatalf("migrated link home = %d, err = %v", home, err)
	}
	var icon []byte
	if err := s.db.QueryRow(`SELECT icon FROM links WHERE title = 'old'`).Scan(&icon); err != nil || icon != nil {
		t.Fatalf("migrated link icon = %v, err = %v", icon, err)
	}
	if _, err := s.db.Exec(`INSERT INTO links (user_id, position, title, url, home) VALUES (NULL, 1, 'bad', 'https://bad.example', 2)`); err == nil {
		t.Fatal("home outside 0 and 1 accepted")
	}
}
