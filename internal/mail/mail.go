// Package mail serves inbox summaries and opened message bodies of Gmail, Microsoft (Outlook/M365)
// and IMAP accounts, and the remote images of an opened mail. Everything is read-only.
package mail

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/emersion/go-message/charset"

	"dashboard/internal/oauth"
	"dashboard/internal/ratelimit"
)

// Shared response shapes of the mail providers (mail_gmail.go, mail_microsoft.go, mail_imap.go).
// Every provider is read-only: inbox summaries with a short preview, and the body of one message
// only when it is opened; never state changes. Bodies are passed through, never stored or logged.

// maxUpstreamBody bounds a provider response without a message body: tokens, userinfo, summaries, errors.
const maxUpstreamBody = 4 << 20

// upstreamClient sends every Google and Microsoft request of this package.
var upstreamClient = &http.Client{Timeout: 15 * time.Second}

// Server serves /api/mail/*.
type Server struct {
	db     *sql.DB
	google *oauth.Google
	tokens oauth.Sealer
	// sessionUser resolves the session cookie for the OAuth callbacks, which redirect instead of answering 401.
	sessionUser func(*http.Request) (int64, bool)

	microsoft   *microsoftConfig // nil: Microsoft mail not configured
	msTokens    oauth.AccessTokens[int64]
	gmailTokens oauth.AccessTokens[gmailKey]
}

// New reads the Microsoft client (MICROSOFT_*); without it only Microsoft mail is off.
func New(db *sql.DB, google *oauth.Google, tokens oauth.Sealer, sessionUser func(*http.Request) (int64, bool)) *Server {
	return &Server{db: db, google: google, tokens: tokens, sessionUser: sessionUser, microsoft: loadMicrosoftConfig()}
}

// Register adds the mail routes. authed checks the session; the OAuth callbacks, which resolve the
// session themselves, count against signInLimit, the limit sign-in uses.
func (s *Server) Register(mux *http.ServeMux, authed func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc, signInLimit *ratelimit.Limiter) {
	// Gmail inbox summaries and opened message bodies of any connected Google account
	mux.HandleFunc("GET /api/mail/gmail", authed(s.listGmailAccounts))
	mux.HandleFunc("GET /api/mail/gmail/connect", authed(s.connectGmailMail))
	mux.HandleFunc("GET /api/mail/gmail/callback", signInLimit.Wrap(s.gmailMailCallback))
	mux.HandleFunc("GET /api/mail/gmail/{id}/inbox", authed(s.getGmailInbox))
	mux.HandleFunc("GET /api/mail/gmail/{id}/messages/{message}", authed(s.getGmailMessage))
	mux.HandleFunc("DELETE /api/mail/gmail/{id}", authed(s.disconnectGmailMail))
	// Microsoft (Outlook/M365) inbox summary and opened message bodies
	mux.HandleFunc("GET /api/mail/microsoft", authed(s.getMicrosoftMailBox))
	mux.HandleFunc("GET /api/mail/microsoft/messages/{message}", authed(s.getMicrosoftMessage))
	mux.HandleFunc("DELETE /api/mail/microsoft", authed(s.disconnectMicrosoftMail))
	mux.HandleFunc("GET /api/mail/microsoft/connect", authed(s.connectMicrosoftMail))
	mux.HandleFunc("GET /api/mail/microsoft/callback", signInLimit.Wrap(s.microsoftMailCallback))
	// IMAP inbox summary and opened message bodies; each request opens an outbound connection, so both share one per-client limit
	imapLimit := ratelimit.New(30, time.Minute)
	mux.HandleFunc("POST /api/mail/imap", imapLimit.Wrap(authed(s.postImapMailBox)))
	mux.HandleFunc("POST /api/mail/imap/messages/{uid}", imapLimit.Wrap(authed(s.postImapMessage)))
	// Remote images of an opened mail, fetched for the browser so the sender sees no cookie, referrer or client address
	mailImageLimit := ratelimit.New(600, time.Minute)
	mux.HandleFunc("GET /api/mail/image", mailImageLimit.Wrap(authed(s.getMailImage)))
}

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

// mailPreviewRunes caps MailMessage.Preview; the full body is sent only as MailBody, when a message is opened.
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

// MailBody is the full body of one opened message; see docs/data-model.md.
type MailBody struct {
	// ContentType is "html" or "text".
	ContentType string `json:"contentType"`
	Content     string `json:"content"`
	// Images are the inline images an HTML body references as cid:<contentId>.
	Images []MailImage `json:"images"`
}

// MailImage is one inline image of an HTML body; Data is sent as standard base64.
type MailImage struct {
	ContentID   string `json:"contentId"`
	ContentType string `json:"contentType"`
	Data        []byte `json:"data"`
}

const (
	// mailBodyMaxBytes caps MailBody.Content; a longer body is cut at a character boundary.
	mailBodyMaxBytes = 4 << 20
	// maxMailBodyUpstream bounds one provider response carrying a message body or its inline images.
	maxMailBodyUpstream = 16 << 20
	// mailInlineImageLimit and mailInlineBytesMax bound the inline images of one body.
	mailInlineImageLimit = 30
	mailInlineBytesMax   = 8 << 20
)

// mailImageTypes are the raster image types shown in a mail; SVG is never one (it can carry script).
var mailImageTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "image/avif": true, "image/bmp": true,
}

// mailImageType returns the normalized media type when it is one of mailImageTypes, else "".
func mailImageType(contentType string) string {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if mediaType == "image/jpg" {
		mediaType = "image/jpeg"
	}
	if err != nil || !mailImageTypes[mediaType] {
		return ""
	}
	return mediaType
}

// mailContentID is a Content-ID without its angle brackets; "" when it is unusable.
func mailContentID(raw string) string {
	id := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(raw), "<"), ">")
	if id == "" || len(id) > 256 || strings.ContainsFunc(id, func(r rune) bool { return r <= ' ' || r == 0x7f || r == '"' }) {
		return ""
	}
	return id
}

// mailImages collects the inline images of one body within mailInlineImageLimit and mailInlineBytesMax,
// keeping only those the HTML references.
type mailImages struct {
	html  string // lowercased HTML body
	list  []MailImage
	bytes int
}

func newMailImages(html string) *mailImages {
	return &mailImages{html: strings.ToLower(html)}
}

// wants reports whether an image of this raw Content-ID, type and size may still be added,
// so providers fetch nothing that add would drop.
func (m *mailImages) wants(rawContentID, contentType string, size int) bool {
	id := strings.ToLower(mailContentID(rawContentID))
	return id != "" && mailImageType(contentType) != "" && len(m.list) < mailInlineImageLimit && m.bytes+size <= mailInlineBytesMax &&
		(strings.Contains(m.html, "cid:"+id) || strings.Contains(m.html, "cid:"+strings.ReplaceAll(id, "@", "%40")))
}

func (m *mailImages) add(rawContentID, contentType string, data []byte) {
	if len(data) == 0 || !m.wants(rawContentID, contentType, len(data)) {
		return
	}
	m.list = append(m.list, MailImage{ContentID: mailContentID(rawContentID), ContentType: mailImageType(contentType), Data: data})
	m.bytes += len(data)
}

// writeMailBody is the one exit of every body endpoint; the content (valid UTF-8 from charsetText or
// upstream JSON) is cut to mailBodyMaxBytes at a character boundary. Text bodies carry no images.
func writeMailBody(w http.ResponseWriter, body MailBody) {
	if body.ContentType != "html" {
		body.ContentType = "text"
		body.Images = nil
	}
	if body.Images == nil {
		body.Images = []MailImage{}
	}
	if len(body.Content) > mailBodyMaxBytes {
		cut := mailBodyMaxBytes
		for cut > 0 && !utf8.RuneStart(body.Content[cut]) {
			cut--
		}
		body.Content = body.Content[:cut]
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

// charsetText converts body from its MIME charset; an unknown charset is read as UTF-8.
// Invalid UTF-8 (including a character cut off at the end) is dropped.
func charsetText(body []byte, label string) string {
	switch label = strings.ToLower(strings.TrimSpace(label)); label {
	case "", "utf-8", "utf8", "us-ascii":
	default:
		if r, err := charset.Reader(label, bytes.NewReader(body)); err == nil {
			// A cut-off final character ends decoding; what was decoded is kept.
			body, _ = io.ReadAll(r)
		}
	}
	return strings.ToValidUTF8(string(body), "")
}
