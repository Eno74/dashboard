package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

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
