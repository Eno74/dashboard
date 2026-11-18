package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func newTestServer(t *testing.T, path string) (*server, http.Handler) {
	t.Helper()
	db, err := openDB(path)
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := &server{db: db, auth: testAuthConfig()}
	return s, withSession(s.routes(), signInForTest(t, s, "sub-a", "a@example.com"))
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

func do(h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	// What a browser sends with its own fetch; writes with a session cookie need it.
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func expect(t *testing.T, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, status, rec.Body.String())
	}
}

func TestTodosPersistAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.db")
	s, h := newTestServer(t, path)

	rec := do(h, "POST", "/api/todos", `{"title":"a"}`)
	expect(t, rec, http.StatusCreated)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"id":1,"title":"a","done":false}` {
		t.Fatalf("create body = %s", got)
	}
	expect(t, do(h, "POST", "/api/todos", `{"title":"b","done":true}`), http.StatusCreated)
	expect(t, do(h, "PATCH", "/api/todos/1", `{"done":true}`), http.StatusOK)
	expect(t, do(h, "DELETE", "/api/todos/2", ""), http.StatusNoContent)
	_ = s.db.Close()

	_, h = newTestServer(t, path)
	rec = do(h, "GET", "/api/todos", "")
	expect(t, rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `[{"id":1,"title":"a","done":true}]` {
		t.Fatalf("todos after reopen = %s", got)
	}
	// Deleted IDs are never reused.
	rec = do(h, "POST", "/api/todos", `{"title":"c"}`)
	if !strings.Contains(rec.Body.String(), `"id":3`) {
		t.Fatalf("id reused: %s", rec.Body.String())
	}
}

func TestTodoErrors(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	expect(t, do(h, "POST", "/api/todos", `{`), http.StatusBadRequest)
	expect(t, do(h, "POST", "/api/todos", `{"title":"  "}`), http.StatusBadRequest)
	expect(t, do(h, "PATCH", "/api/todos/x", `{}`), http.StatusBadRequest)
	expect(t, do(h, "PATCH", "/api/todos/99", `{"done":true}`), http.StatusNotFound)
	expect(t, do(h, "DELETE", "/api/todos/x", ""), http.StatusBadRequest)
	expect(t, do(h, "DELETE", "/api/todos/99", ""), http.StatusNotFound)
}

func TestLinksReplaceOrderAndPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.db")
	s, h := newTestServer(t, path)

	rec := do(h, "GET", "/api/links", "")
	expect(t, rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `[]` {
		t.Fatalf("empty links = %s", got)
	}

	expect(t, do(h, "PUT", "/api/links", `[{"title":"B","url":"https://b.example"},{"title":"A","url":"http://a.example/x"}]`), http.StatusNoContent)
	expect(t, do(h, "PUT", "/api/links", `[{"title":"Z","url":"https://z.example"},{"title":"A","url":"https://a.example"}]`), http.StatusNoContent)
	_ = s.db.Close()

	_, h = newTestServer(t, path)
	rec = do(h, "GET", "/api/links", "")
	want := `[{"title":"Z","url":"https://z.example"},{"title":"A","url":"https://a.example"}]`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Fatalf("links after reopen = %s", got)
	}

	expect(t, do(h, "PUT", "/api/links", `[]`), http.StatusNoContent)
	if got := strings.TrimSpace(do(h, "GET", "/api/links", "").Body.String()); got != `[]` {
		t.Fatalf("links after clearing = %s", got)
	}
}

func TestLinksInvalidInputKeepsExisting(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	expect(t, do(h, "PUT", "/api/links", `[{"title":"A","url":"https://a.example"}]`), http.StatusNoContent)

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
		expect(t, do(h, "PUT", "/api/links", body), http.StatusBadRequest)
	}

	got := strings.TrimSpace(do(h, "GET", "/api/links", "").Body.String())
	if got != `[{"title":"A","url":"https://a.example"}]` {
		t.Fatalf("links changed by rejected PUT: %s", got)
	}
}
