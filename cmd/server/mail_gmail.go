package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultGmailBaseURL = "https://gmail.googleapis.com/gmail/v1"
	gmailUpstreamError  = "mail upstream error"
	// gmailFetchWorkers bounds concurrent per-message metadata requests.
	gmailFetchWorkers = 5
)

var gmailIDPattern = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)

// errGmailScope means the stored grant lacks the Gmail scope; the token stays (calendar may use it).
var errGmailScope = errors.New("gmail scope not granted")

// errGmailUpstream is any other upstream failure (status, decode, malformed id).
var errGmailUpstream = errors.New("gmail upstream error")

type gmailMessage struct {
	ID           string   `json:"id"`
	LabelIDs     []string `json:"labelIds"`
	InternalDate string   `json:"internalDate"`
	Payload      struct {
		Headers []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"headers"`
	} `json:"payload"`
}

// getGmailBox serves the newest inbox messages of the signed-in Google account (read-only).
func (s *server) getGmailBox(w http.ResponseWriter, r *http.Request, uid int64) {
	ctx := r.Context()
	token, err := s.calendarAccessToken(ctx, uid)
	if errors.Is(err, errCalendarNotConnected) {
		http.Error(w, mailNotConnected, http.StatusForbidden)
		return
	}
	if err != nil {
		http.Error(w, gmailUpstreamError, http.StatusBadGateway)
		return
	}
	var email string
	if err := s.db.QueryRowContext(ctx, `SELECT email FROM users WHERE id = ?`, uid).Scan(&email); err != nil {
		http.Error(w, gmailUpstreamError, http.StatusBadGateway)
		return
	}
	base := envOr("GOOGLE_GMAIL_BASE_URL", defaultGmailBaseURL)

	var label struct {
		MessagesUnread int `json:"messagesUnread"`
	}
	if err := s.gmailGet(ctx, uid, token, base+"/users/me/labels/INBOX", &label); err != nil {
		s.gmailFail(w, err)
		return
	}
	var list struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	q := url.Values{"labelIds": {"INBOX"}, "maxResults": {strconv.Itoa(mailMessageLimit)}}
	if err := s.gmailGet(ctx, uid, token, base+"/users/me/messages?"+q.Encode(), &list); err != nil {
		s.gmailFail(w, err)
		return
	}
	ids := make([]string, 0, len(list.Messages))
	for _, m := range list.Messages {
		if !gmailIDPattern.MatchString(m.ID) {
			http.Error(w, gmailUpstreamError, http.StatusBadGateway)
			return
		}
		ids = append(ids, m.ID)
	}
	if len(ids) > mailMessageLimit {
		ids = ids[:mailMessageLimit]
	}

	messages := make([]MailMessage, len(ids))
	errs := make([]error, len(ids))
	sem := make(chan struct{}, gmailFetchWorkers)
	var wg sync.WaitGroup
	meta := url.Values{"format": {"metadata"}, "metadataHeaders": {"From", "Subject"}}.Encode()
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			var m gmailMessage
			if err := s.gmailGet(ctx, uid, token, base+"/users/me/messages/"+id+"?"+meta, &m); err != nil {
				errs[i] = err
				return
			}
			messages[i] = gmailToMail(id, email, m)
		}(i, id)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			s.gmailFail(w, err)
			return
		}
	}
	unread := label.MessagesUnread
	writeMailBox(w, MailBox{Unread: &unread, Messages: messages})
}

func (s *server) gmailFail(w http.ResponseWriter, err error) {
	if errors.Is(err, errGmailScope) {
		http.Error(w, mailNotConnected, http.StatusForbidden)
		return
	}
	http.Error(w, gmailUpstreamError, http.StatusBadGateway)
}

// gmailGet fetches one Gmail API resource into out, mapping failures to errGmailScope or errGmailUpstream.
func (s *server) gmailGet(ctx context.Context, uid int64, token, endpoint string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return errGmailUpstream
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := googleClient.Do(req)
	if err != nil {
		return errGmailUpstream
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusForbidden && insufficientScope(resp.Body):
		return errGmailScope
	default:
		if resp.StatusCode == http.StatusUnauthorized {
			s.tokens.drop(uid)
		}
		log.Printf("gmail: upstream status %d", resp.StatusCode)
		return errGmailUpstream
	}
	if json.NewDecoder(io.LimitReader(resp.Body, maxCalendarUpstreamBody)).Decode(out) != nil {
		return errGmailUpstream
	}
	return nil
}

func gmailToMail(id, email string, m gmailMessage) MailMessage {
	var from, subject string
	for _, h := range m.Payload.Headers {
		switch strings.ToLower(h.Name) {
		case "from":
			if from == "" {
				from = gmailSender(h.Value)
			}
		case "subject":
			if subject == "" {
				subject = gmailDecode(h.Value)
			}
		}
	}
	var received time.Time
	if ms, err := strconv.ParseInt(m.InternalDate, 10, 64); err == nil && ms > 0 {
		received = time.UnixMilli(ms).UTC()
	}
	unread := false
	for _, l := range m.LabelIDs {
		if l == "UNREAD" {
			unread = true
			break
		}
	}
	return MailMessage{
		ID:      id,
		From:    from,
		Subject: subject,
		Date:    mailDate(received),
		Unread:  unread,
		URL:     httpsOrEmpty("https://mail.google.com/mail/?authuser=" + url.QueryEscape(email) + "#all/" + id),
	}
}

// gmailSender returns the display name of a From header, else its address, else the raw value.
func gmailSender(raw string) string {
	if addr, err := mail.ParseAddress(raw); err == nil {
		if addr.Name != "" {
			return addr.Name
		}
		return addr.Address
	}
	return strings.TrimSpace(gmailDecode(raw))
}

func gmailDecode(raw string) string {
	dec := mime.WordDecoder{}
	if out, err := dec.DecodeHeader(raw); err == nil {
		return strings.TrimSpace(out)
	}
	return strings.TrimSpace(raw)
}
