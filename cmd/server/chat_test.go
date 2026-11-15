package main

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChatUpstreamErrorDoesNotExposeResponse(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "private upstream detail", http.StatusBadGateway)
	}))
	defer upstream.Close()
	t.Setenv("DEPLOY_API_KEY", "test-key")
	t.Setenv("DEPLOY_BASE_URL", upstream.URL)
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previous)
	req := httptest.NewRequest(http.MethodPost, "/api/chat", strings.NewReader(`{"messages":[{"role":"user","content":"hello"}]}`))
	rec := httptest.NewRecorder()
	chat(rec, req)
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "private upstream detail") || strings.Contains(logs.String(), "private upstream detail") {
		t.Fatalf("upstream detail leaked or unexpected status: %d", rec.Code)
	}
}
