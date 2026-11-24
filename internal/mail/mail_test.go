package mail

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dashboard/internal/ratelimit"
	"dashboard/internal/store"
	"dashboard/internal/testutil"
)

// newTestServer returns a mail server on a fresh database and a handler signed in as sub-a.
func newTestServer(t *testing.T, path string) (*Server, http.Handler) {
	t.Helper()
	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	google, tokens := testutil.OAuth(t)
	s := New(db, google, tokens, testutil.SessionUser)
	return s, testutil.AsUser(s.routes(), testutil.AddUser(t, db, "sub-a", "a@example.com"))
}

// routes registers this package's routes as cmd/server does, with the test session check.
func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	s.Register(mux, testutil.Authed, ratelimit.New(20, time.Minute))
	return mux
}

func TestWriteMailBodyCutsAtCharacterBoundary(t *testing.T) {
	rec := httptest.NewRecorder()
	// "한" is three bytes and straddles the limit.
	writeMailBody(rec, MailBody{ContentType: "unknown", Content: strings.Repeat("a", mailBodyMaxBytes-1) + "한글"})
	var got MailBody
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.ContentType != "text" || len(got.Content) != mailBodyMaxBytes-1 || strings.ContainsRune(got.Content, '\uFFFD') {
		t.Fatalf("content type %q, %d bytes", got.ContentType, len(got.Content))
	}
}
