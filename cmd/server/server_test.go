package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"dashboard/internal/hackathons"
	"dashboard/internal/stocks"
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
	s := &server{db: db, auth: testAuthConfig(), stocks: stocks.New(db), hackathons: hackathons.New(db)}
	return s, withSession(s.routes(), signInForTest(t, s, "sub-a", "a@example.com"))
}

// The stocks routes sit behind the session check, then the stocks account check.
func TestStocksRoutesNeedSessionAndAccount(t *testing.T) {
	t.Setenv("DASHBOARD_STOCKS_EMAIL", "owner@example.com")
	s, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	testutil.Expect(t, testutil.Do(s.routes(), http.MethodGet, "/api/stocks/watchlist", ""), http.StatusUnauthorized)
	testutil.Expect(t, testutil.Do(h, http.MethodGet, "/api/stocks/watchlist", ""), http.StatusForbidden)
	owner := withSession(s.routes(), signInForTest(t, s, "sub-o", "owner@example.com"))
	testutil.Expect(t, testutil.Do(owner, http.MethodGet, "/api/stocks/watchlist", ""), http.StatusOK)
}

func testAuthConfig() authConfig {
	block, err := aes.NewCipher(bytes.Repeat([]byte{0x07}, 32))
	if err != nil {
		panic(err)
	}
	key, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return authConfig{clientID: "cid", clientSecret: "csecret", redirectURL: "https://dash.test/api/auth/callback", tokenKey: key}
}

func signInForTest(t *testing.T, s *server, sub, email string) string {
	t.Helper()
	token, err := s.signIn(context.Background(), sub, email, googleTokenResponse{}, "")
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func withSession(h http.Handler, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie(sessionCookieName); err != nil {
			r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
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
	testutil.Expect(t, testutil.Do(h, "PUT", "/api/links", `[{"title":"Z","url":"https://z.example"},{"title":"A","url":"https://a.example"}]`), http.StatusNoContent)
	_ = s.db.Close()

	_, h = newTestServer(t, path)
	rec = testutil.Do(h, "GET", "/api/links", "")
	want := `[{"title":"Z","url":"https://z.example"},{"title":"A","url":"https://a.example"}]`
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
	if got != `[{"title":"A","url":"https://a.example"}]` {
		t.Fatalf("links changed by rejected PUT: %s", got)
	}
}
