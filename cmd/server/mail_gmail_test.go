package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func gmailTokenServer(t *testing.T) *httptest.Server {
	t.Helper()
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":"t","expires_in":3600}`))
	}))
	t.Cleanup(token.Close)
	return token
}

func gmailSetup(t *testing.T, gmail http.HandlerFunc) (*server, http.Handler) {
	t.Helper()
	upstream := httptest.NewServer(gmail)
	t.Cleanup(upstream.Close)
	t.Setenv("GOOGLE_TOKEN_URL", gmailTokenServer(t).URL)
	t.Setenv("GOOGLE_GMAIL_BASE_URL", upstream.URL)
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	session, err := s.signIn(context.Background(), "sub-a", "a+b@example.com", googleTokenResponse{RefreshToken: "rtoken", Scope: gmailScope}, "")
	if err != nil {
		t.Fatal(err)
	}
	return s, withSession(s.routes(), session)
}

func TestGmailBoxSuccess(t *testing.T) {
	_, h := gmailSetup(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer t" {
			t.Error("missing bearer token")
		}
		switch r.URL.Path {
		case "/users/me/labels/INBOX":
			_, _ = w.Write([]byte(`{"messagesUnread":7}`))
		case "/users/me/messages":
			if r.URL.Query().Get("labelIds") != "INBOX" || r.URL.Query().Get("maxResults") != "20" {
				t.Error("list query mismatch")
			}
			_, _ = w.Write([]byte(`{"messages":[{"id":"aaa1"},{"id":"bbb2"}]}`))
		case "/users/me/messages/aaa1":
			if r.URL.Query().Get("format") != "metadata" || len(r.URL.Query()["metadataHeaders"]) != 2 {
				t.Error("metadata query mismatch")
			}
			_, _ = w.Write([]byte(`{"id":"aaa1","labelIds":["INBOX","UNREAD"],"internalDate":"1700000000000","payload":{"headers":[{"name":"From","value":"Kim <kim@example.com>"},{"name":"Subject","value":"Hello"}]}}`))
		case "/users/me/messages/bbb2":
			_, _ = w.Write([]byte(`{"id":"bbb2","labelIds":["INBOX"],"payload":{"headers":[{"name":"From","value":"lee@example.com"},{"name":"Subject","value":"=?UTF-8?B?7JWI64WV?="}]}}`))
		default:
			http.NotFound(w, r)
		}
	})
	rec := do(h, http.MethodGet, "/api/mail/gmail", "")
	expect(t, rec, http.StatusOK)
	var box MailBox
	if err := json.Unmarshal(rec.Body.Bytes(), &box); err != nil {
		t.Fatal(err)
	}
	if box.Unread == nil || *box.Unread != 7 || len(box.Messages) != 2 {
		t.Fatalf("box = %+v", box)
	}
	a, b := box.Messages[0], box.Messages[1]
	if a.ID != "aaa1" || a.From != "Kim" || a.Subject != "Hello" || !a.Unread || a.Date == nil || *a.Date != "2023-11-14T22:13:20Z" {
		t.Fatalf("first = %+v", a)
	}
	if a.URL != "https://mail.google.com/mail/?authuser=a%2Bb%40example.com#all/aaa1" {
		t.Fatalf("url = %q", a.URL)
	}
	if b.ID != "bbb2" || b.From != "lee@example.com" || b.Subject != "안녕" || b.Unread || b.Date != nil {
		t.Fatalf("second = %+v", b)
	}
}

func TestGmailNotConnected(t *testing.T) {
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	rec := do(h, http.MethodGet, "/api/mail/gmail", "")
	expect(t, rec, http.StatusForbidden)
	if !strings.Contains(rec.Body.String(), mailNotConnected) {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestGmailInsufficientScopeKeepsToken(t *testing.T) {
	s, h := gmailSetup(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":403,"status":"PERMISSION_DENIED","errors":[{"reason":"insufficientPermissions"}]}}`))
	})
	rec := do(h, http.MethodGet, "/api/mail/gmail", "")
	expect(t, rec, http.StatusForbidden)
	if !strings.Contains(rec.Body.String(), mailNotConnected) {
		t.Fatalf("body = %q", rec.Body.String())
	}
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM google_tokens`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatal("insufficient scope removed the stored grant")
	}
}

func TestGmailUpstreamFailure(t *testing.T) {
	for name, gmail := range map[string]http.HandlerFunc{
		"status": func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "private upstream detail", http.StatusInternalServerError)
		},
		"bad id": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/users/me/labels/INBOX" {
				_, _ = w.Write([]byte(`{"messagesUnread":0}`))
				return
			}
			_, _ = w.Write([]byte(`{"messages":[{"id":"../x"}]}`))
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, h := gmailSetup(t, gmail)
			rec := do(h, http.MethodGet, "/api/mail/gmail", "")
			if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "private upstream detail") {
				t.Fatalf("status = %d body = %q", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestSignInKeepsGmailOnlyGrant(t *testing.T) {
	s, _ := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))
	if _, err := s.signIn(context.Background(), "sub-a", "a@example.com", googleTokenResponse{RefreshToken: "gmail-refresh", Scope: "openid email " + gmailScope}, ""); err != nil {
		t.Fatal(err)
	}
	var sealed []byte
	if err := s.db.QueryRow(`SELECT refresh_token FROM google_tokens WHERE user_id = 1`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if plain, err := s.auth.open(1, sealed); err != nil || plain != "gmail-refresh" {
		t.Fatal("gmail-only grant not stored")
	}
}
