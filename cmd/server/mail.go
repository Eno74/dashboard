package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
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
	ID          string  `json:"id"`
	From        string  `json:"from"`
	FromAddress string  `json:"fromAddress"`
	Subject     string  `json:"subject"`
	Preview     string  `json:"preview"`
	Date        *string `json:"date"`
	Unread      bool    `json:"unread"`
	URL         string  `json:"url"`
}

// mailPreviewRunes caps MailMessage.Preview; the rest of the body is never sent.
const mailPreviewRunes = 200

// mailPreview turns plain body text into the one-line preview: format characters (bidi overrides,
// zero-width) are dropped, control characters and runs of whitespace become one space, and the
// result is cut to mailPreviewRunes.
func mailPreview(text string) string {
	var b strings.Builder
	runes, space := 0, false
	for _, r := range text {
		if unicode.Is(unicode.Cf, r) || r == '\u034f' {
			continue
		}
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			space = b.Len() > 0
			continue
		}
		if space {
			if runes++; runes > mailPreviewRunes {
				break
			}
			b.WriteByte(' ')
			space = false
		}
		if runes++; runes > mailPreviewRunes {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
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

// withoutFormatChars drops Unicode format characters (bidi overrides and isolates, zero-width),
// so a sender cannot make its name, address or subject display in a misleading order.
func withoutFormatChars(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}

// writeMailBox is the one exit of every provider, so sender text is cleaned here once.
func writeMailBox(w http.ResponseWriter, box MailBox) {
	if box.Messages == nil {
		box.Messages = []MailMessage{}
	}
	for i := range box.Messages {
		m := &box.Messages[i]
		m.From, m.FromAddress, m.Subject = withoutFormatChars(m.From), withoutFormatChars(m.FromAddress), withoutFormatChars(m.Subject)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(box)
}
