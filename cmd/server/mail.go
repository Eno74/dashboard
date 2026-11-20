package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"time"
)

// Shared response shape of the mail providers (mail_gmail.go, mail_microsoft.go, mail_imap.go).
// Every provider is read-only: inbox summaries only, never bodies, never state changes.

const (
	// mailMessageLimit is how many newest inbox messages every provider returns.
	mailMessageLimit = 20
	mailNotConnected = "mail not connected"
)

// MailMessage is one inbox message summary; see docs/data-model.md.
type MailMessage struct {
	ID      string  `json:"id"`
	From    string  `json:"from"`
	Subject string  `json:"subject"`
	Date    *string `json:"date"`
	Unread  bool    `json:"unread"`
	URL     string  `json:"url"`
}

// MailBox is the inbox summary served by every mail endpoint: newest first, at most mailMessageLimit.
type MailBox struct {
	Unread   *int          `json:"unread"`
	Messages []MailMessage `json:"messages"`
}

// mailDate formats a receive time as RFC 3339; the zero time is unknown (null).
func mailDate(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := t.Format(time.RFC3339)
	return &s
}

// httpsOrEmpty keeps only absolute https links, so an upstream value cannot inject another scheme.
func httpsOrEmpty(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return ""
	}
	return u.String()
}

func writeMailBox(w http.ResponseWriter, box MailBox) {
	if box.Messages == nil {
		box.Messages = []MailMessage{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(box)
}
