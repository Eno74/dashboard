package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"io"
	"log"
	"mime"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"dashboard/internal/shared"
)

// Gmail inbox summaries through a read-only Google grant (gmail.readonly). The inbox requests only
// headers, labels and Gmail's short snippet (format=metadata); one message's body (format=full,
// plus the inline images its HTML references) is read only when it is opened. Grants made earlier
// with gmail.metadata keep working for the inbox; Gmail sends no snippet for them, and their bodies
// answer 403 mailBodyNeedsReconnect until the Gmail is connected again.
// Any Google account may be connected, independent of the login account and DASHBOARD_ALLOWED_EMAILS.

const (
	gmailReadonlyScope   = "https://www.googleapis.com/auth/gmail.readonly"
	gmailOAuthCookieName = "__Host-dashboard_gmail_oauth"
	gmailCallbackPath    = "/api/mail/gmail/callback"
	defaultGmailBaseURL  = "https://gmail.googleapis.com/gmail/v1"
	gmailUpstreamError   = "mail upstream error"
	gmailNotFound        = "mail not found"
	gmailUnavailable     = "gmail unavailable"
	// gmailAccountLimit bounds the Gmail accounts one dashboard account may connect.
	gmailAccountLimit = 5
	// gmailFetchWorkers bounds concurrent per-message metadata requests.
	gmailFetchWorkers = 5
	// mailBodyNeedsReconnect answers a body request the stored grant cannot read.
	mailBodyNeedsReconnect = "mail body needs reconnect"
)

var (
	gmailIDPattern = regexp.MustCompile(`^[A-Za-z0-9]{1,64}$`)
	// gmailAccountPattern matches a Google account id (userinfo sub), the GmailAccount.id.
	gmailAccountPattern = regexp.MustCompile(`^[0-9]{1,64}$`)
)

var (
	// errGmailScope means the grant lacks the Gmail scope; the row stays.
	errGmailScope = errors.New("gmail scope not granted")
	// errGmailForbidden is any other 403 that is not a rate limit, such as format=full on a
	// gmail.metadata grant; the row stays.
	errGmailForbidden = errors.New("gmail request forbidden")
	// errGmailUpstream is any other upstream failure (status, decode, malformed id).
	errGmailUpstream      = errors.New("gmail upstream error")
	errGmailInvalidGrant  = errors.New("gmail refresh token rejected")
	errGmailNotConnected  = errors.New("gmail not connected")
	errGmailAccountsLimit = errors.New("gmail account limit reached")
	// googleReasonPattern is the shape of a loggable Google error reason code.
	googleReasonPattern = regexp.MustCompile(`^[A-Za-z0-9_.]+$`)
)

// GmailAccount is one connected Gmail; see docs/data-model.md.
type GmailAccount struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

type gmailKey struct {
	uid int64
	sub string
}

// gmailTokens keeps each connected Gmail's access token in memory only.
type gmailTokens struct {
	mu    sync.Mutex
	byKey map[gmailKey]accessToken
}

func (c *gmailTokens) get(k gmailKey) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	token := c.byKey[k]
	return token.value, token.value != "" && time.Now().Before(token.expires)
}

func (c *gmailTokens) put(k gmailKey, value string, expires time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byKey == nil {
		c.byKey = make(map[gmailKey]accessToken)
	}
	c.byKey[k] = accessToken{value, expires}
}

func (c *gmailTokens) drop(k gmailKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.byKey, k)
}

func gmailAAD(uid int64, sub string) []byte {
	return []byte("gmail_tokens:" + strconv.FormatInt(uid, 10) + ":" + sub)
}

// sealGmail encrypts a Gmail refresh token as nonce || ciphertext, like authConfig.seal.
func (c authConfig) sealGmail(uid int64, sub, plain string) []byte {
	nonce := make([]byte, c.tokenKey.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic("secure random source unavailable")
	}
	return c.tokenKey.Seal(nonce, nonce, []byte(plain), gmailAAD(uid, sub))
}

func (c authConfig) openGmail(uid int64, sub string, sealed []byte) (string, error) {
	n := c.tokenKey.NonceSize()
	if len(sealed) < n {
		return "", errors.New("invalid token ciphertext")
	}
	plain, err := c.tokenKey.Open(nil, sealed[:n], sealed[n:], gmailAAD(uid, sub))
	return string(plain), err
}

// gmailRedirectURL is the login redirect URL's origin with the Gmail callback path.
func (c authConfig) gmailRedirectURL() (string, bool) {
	u, err := url.Parse(c.redirectURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", false
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: gmailCallbackPath}).String(), true
}

// listGmailAccounts serves the Gmail accounts this account connected, in connection order.
func (s *server) listGmailAccounts(w http.ResponseWriter, r *http.Request, uid int64) {
	rows, err := s.db.QueryContext(r.Context(), `SELECT google_sub, email FROM gmail_tokens WHERE user_id = ? ORDER BY created_at, google_sub`, uid)
	if err != nil {
		shared.InternalError(w, "list gmail accounts", err)
		return
	}
	defer rows.Close()
	accounts := []GmailAccount{}
	for rows.Next() {
		var a GmailAccount
		if err := rows.Scan(&a.ID, &a.Email); err != nil {
			shared.InternalError(w, "list gmail accounts", err)
			return
		}
		accounts = append(accounts, a)
	}
	if err := rows.Err(); err != nil {
		shared.InternalError(w, "list gmail accounts", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, accounts)
}

func (s *server) connectGmailMail(w http.ResponseWriter, r *http.Request, _ int64) {
	redirectURI, ok := s.auth.gmailRedirectURL()
	if !ok {
		http.Error(w, gmailUnavailable, http.StatusServiceUnavailable)
		return
	}
	u, err := url.Parse(shared.EnvOr("GOOGLE_AUTH_URL", defaultGoogleAuthURL))
	if err != nil {
		http.Error(w, gmailUnavailable, http.StatusServiceUnavailable)
		return
	}
	state, verifier := randomToken(), randomToken()
	challenge := sha256.Sum256([]byte(verifier))
	q := u.Query()
	for key, value := range map[string]string{
		"client_id": s.auth.clientID, "redirect_uri": redirectURI,
		"response_type": "code", "scope": "openid email " + gmailReadonlyScope,
		"access_type": "offline", "prompt": "select_account consent", "state": state,
		"code_challenge": base64.RawURLEncoding.EncodeToString(challenge[:]), "code_challenge_method": "S256",
	} {
		q.Set(key, value)
	}
	u.RawQuery = q.Encode()
	authCookie(w, gmailOAuthCookieName, state+"."+verifier, int(oauthTTL.Seconds()))
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

func (s *server) gmailMailCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	authCookie(w, gmailOAuthCookieName, "", -1)
	redirect := func(result string) {
		http.Redirect(w, r, "/?mail="+result+"&provider=gmail#/mail", http.StatusSeeOther)
	}
	q := r.URL.Query()
	if reason := q.Get("error"); reason != "" {
		if reason == "access_denied" {
			redirect("denied")
		} else {
			redirect("failed")
		}
		return
	}
	redirectURI, ok := s.auth.gmailRedirectURL()
	if !ok {
		redirect("failed")
		return
	}
	cookie, err := r.Cookie(gmailOAuthCookieName)
	if err != nil {
		redirect("failed")
		return
	}
	state, verifier, ok := strings.Cut(cookie.Value, ".")
	stateBytes, stateErr := base64.RawURLEncoding.DecodeString(state)
	verifierBytes, verifierErr := base64.RawURLEncoding.DecodeString(verifier)
	if !ok || stateErr != nil || verifierErr != nil || len(stateBytes) != 32 || len(verifierBytes) != 32 || subtle.ConstantTimeCompare([]byte(state), []byte(q.Get("state"))) != 1 || q.Get("code") == "" {
		redirect("failed")
		return
	}
	uid, ok := s.sessionUser(r)
	if !ok {
		redirect("failed")
		return
	}
	tok, err := s.gmailTokenRequest(r.Context(), url.Values{
		"grant_type": {"authorization_code"}, "code": {q.Get("code")},
		"redirect_uri": {redirectURI}, "code_verifier": {verifier},
	})
	if err != nil {
		redirect("failed")
		return
	}
	granted := false
	for _, scope := range strings.Fields(tok.Scope) {
		if scope == gmailReadonlyScope {
			granted = true
			break
		}
	}
	if !granted || tok.RefreshToken == "" {
		log.Print("gmail mail: token exchange lacks scope or refresh token")
		redirect("failed")
		return
	}
	sub, email, err := gmailUserinfo(r.Context(), tok.AccessToken)
	if err != nil {
		redirect("failed")
		return
	}
	if err := s.saveGmailToken(r.Context(), uid, sub, email, tok.RefreshToken); err != nil {
		if errors.Is(err, errGmailAccountsLimit) {
			log.Print("gmail mail: account limit reached")
		} else {
			log.Print("gmail mail: database failure")
		}
		redirect("failed")
		return
	}
	s.gmailTokens.put(gmailKey{uid, sub}, tok.AccessToken, time.Now().Add(time.Duration(tok.ExpiresIn)*time.Second-calendarTokenSkew))
	redirect("ok")
}

// gmailUserinfo returns the verified Google account id and email behind an access token.
func gmailUserinfo(ctx context.Context, accessToken string) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, shared.EnvOr("GOOGLE_USERINFO_URL", defaultGoogleUserinfoURL), nil)
	if err != nil {
		return "", "", errGmailUpstream
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := googleClient.Do(req)
	if err != nil {
		log.Print("gmail mail: userinfo unavailable")
		return "", "", errGmailUpstream
	}
	defer resp.Body.Close()
	var user struct {
		Sub           string `json:"sub"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, maxCalendarUpstreamBody)).Decode(&user)
	if resp.StatusCode != http.StatusOK || decodeErr != nil || !gmailAccountPattern.MatchString(user.Sub) || user.Email == "" || !user.EmailVerified {
		log.Printf("gmail mail: invalid userinfo status %d", resp.StatusCode)
		return "", "", errGmailUpstream
	}
	return user.Sub, user.Email, nil
}

// gmailTokenRequest posts form (plus client credentials) to the Google token endpoint.
func (s *server) gmailTokenRequest(ctx context.Context, form url.Values) (googleTokenResponse, error) {
	form.Set("client_id", s.auth.clientID)
	form.Set("client_secret", s.auth.clientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, shared.EnvOr("GOOGLE_TOKEN_URL", defaultGoogleTokenURL), strings.NewReader(form.Encode()))
	if err != nil {
		return googleTokenResponse{}, errGmailUpstream
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := googleClient.Do(req)
	if err != nil {
		log.Print("gmail mail: token endpoint unavailable")
		return googleTokenResponse{}, errGmailUpstream
	}
	defer resp.Body.Close()
	var out struct {
		googleTokenResponse
		Error string `json:"error"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, maxCalendarUpstreamBody)).Decode(&out)
	if resp.StatusCode != http.StatusOK {
		if (resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized) && decodeErr == nil && out.Error == "invalid_grant" {
			return googleTokenResponse{}, errGmailInvalidGrant
		}
		log.Printf("gmail mail: token status %d", resp.StatusCode)
		return googleTokenResponse{}, errGmailUpstream
	}
	if decodeErr != nil || out.AccessToken == "" {
		log.Printf("gmail mail: invalid token response status %d", resp.StatusCode)
		return googleTokenResponse{}, errGmailUpstream
	}
	return out.googleTokenResponse, nil
}

// saveGmailToken upserts one Gmail grant; a new Gmail beyond gmailAccountLimit is refused.
func (s *server) saveGmailToken(ctx context.Context, uid int64, sub, email, refreshToken string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var others int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM gmail_tokens WHERE user_id = ? AND google_sub <> ?`, uid, sub).Scan(&others); err != nil {
		return err
	}
	if others >= gmailAccountLimit {
		return errGmailAccountsLimit
	}
	now := shared.NowMillis()
	if _, err := tx.ExecContext(ctx, `INSERT INTO gmail_tokens (user_id, google_sub, email, refresh_token, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id, google_sub) DO UPDATE SET email = excluded.email, refresh_token = excluded.refresh_token, updated_at = excluded.updated_at`,
		uid, sub, email, s.auth.sealGmail(uid, sub, refreshToken), now, now); err != nil {
		return err
	}
	return tx.Commit()
}

// disconnectGmail forgets a revoked or unreadable grant; it reports not connected on success.
func (s *server) disconnectGmail(ctx context.Context, k gmailKey) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM gmail_tokens WHERE user_id = ? AND google_sub = ?`, k.uid, k.sub); err != nil {
		return errGmailUpstream
	}
	s.gmailTokens.drop(k)
	return errGmailNotConnected
}

func (s *server) gmailAccessToken(ctx context.Context, k gmailKey, sealed []byte) (string, error) {
	if value, ok := s.gmailTokens.get(k); ok {
		return value, nil
	}
	refreshToken, err := s.auth.openGmail(k.uid, k.sub, sealed)
	if err != nil {
		return "", s.disconnectGmail(ctx, k)
	}
	tok, err := s.gmailTokenRequest(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}})
	if errors.Is(err, errGmailInvalidGrant) {
		return "", s.disconnectGmail(ctx, k)
	}
	if err != nil {
		return "", err
	}
	s.gmailTokens.put(k, tok.AccessToken, time.Now().Add(time.Duration(tok.ExpiresIn)*time.Second-calendarTokenSkew))
	return tok.AccessToken, nil
}

// gmailAccountKey reads the {id} path value; false has already answered 400.
func gmailAccountKey(w http.ResponseWriter, r *http.Request, uid int64) (gmailKey, bool) {
	sub := r.PathValue("id")
	if !gmailAccountPattern.MatchString(sub) {
		http.Error(w, "invalid gmail id", http.StatusBadRequest)
		return gmailKey{}, false
	}
	return gmailKey{uid, sub}, true
}

type gmailMessage struct {
	ID           string   `json:"id"`
	LabelIDs     []string `json:"labelIds"`
	InternalDate string   `json:"internalDate"`
	Snippet      string   `json:"snippet"`
	Payload      struct {
		Headers []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"headers"`
	} `json:"payload"`
}

// gmailMailToken resolves the {id} Gmail of this account and its access token; false has already answered.
func (s *server) gmailMailToken(w http.ResponseWriter, r *http.Request, uid int64) (k gmailKey, email, token string, ok bool) {
	k, ok = gmailAccountKey(w, r, uid)
	if !ok {
		return k, "", "", false
	}
	ctx := r.Context()
	var sealed []byte
	err := s.db.QueryRowContext(ctx, `SELECT email, refresh_token FROM gmail_tokens WHERE user_id = ? AND google_sub = ?`, k.uid, k.sub).Scan(&email, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, gmailNotFound, http.StatusNotFound)
		return k, "", "", false
	}
	if err != nil {
		shared.InternalError(w, "read gmail token", err)
		return k, "", "", false
	}
	token, err = s.gmailAccessToken(ctx, k, sealed)
	if errors.Is(err, errGmailNotConnected) {
		http.Error(w, mailNotConnected, http.StatusForbidden)
		return k, "", "", false
	}
	if err != nil {
		http.Error(w, gmailUpstreamError, http.StatusBadGateway)
		return k, "", "", false
	}
	return k, email, token, true
}

// getGmailInbox serves the newest inbox messages of one connected Gmail (read-only).
func (s *server) getGmailInbox(w http.ResponseWriter, r *http.Request, uid int64) {
	k, email, token, ok := s.gmailMailToken(w, r, uid)
	if !ok {
		return
	}
	ctx := r.Context()
	base := shared.EnvOr("GOOGLE_GMAIL_BASE_URL", defaultGmailBaseURL)

	var label struct {
		MessagesUnread int `json:"messagesUnread"`
	}
	if err := s.gmailGet(ctx, k, token, base+"/users/me/labels/INBOX", maxCalendarUpstreamBody, &label); err != nil {
		gmailFail(w, err)
		return
	}
	var list struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	q := url.Values{"labelIds": {"INBOX"}, "maxResults": {strconv.Itoa(mailMessageLimit)}}
	if err := s.gmailGet(ctx, k, token, base+"/users/me/messages?"+q.Encode(), maxCalendarUpstreamBody, &list); err != nil {
		gmailFail(w, err)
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
			if err := s.gmailGet(ctx, k, token, base+"/users/me/messages/"+id+"?"+meta, maxCalendarUpstreamBody, &m); err != nil {
				errs[i] = err
				return
			}
			messages[i] = gmailToMail(id, email, m)
		}(i, id)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			gmailFail(w, err)
			return
		}
	}
	unread := label.MessagesUnread
	writeMailBox(w, MailBox{Unread: &unread, Messages: messages})
}

// gmailPart is one MIME part of a format=full message; body.data is base64url of the part
// after its transfer encoding, still in its charset. Attachments come only as attachmentId.
type gmailPart struct {
	MimeType string `json:"mimeType"`
	Filename string `json:"filename"`
	Headers  []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"headers"`
	Body struct {
		Data         string `json:"data"`
		AttachmentID string `json:"attachmentId"`
		Size         int    `json:"size"`
	} `json:"body"`
	Parts []gmailPart `json:"parts"`
}

// gmailAttachmentPattern matches a Gmail attachment id (base64url, long).
var gmailAttachmentPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// getGmailMessage serves the body of one message of a connected Gmail (read-only, format=full),
// with the inline images its HTML references. A grant that cannot read bodies (an older
// gmail.metadata consent) answers 403 mailBodyNeedsReconnect.
func (s *server) getGmailMessage(w http.ResponseWriter, r *http.Request, uid int64) {
	id := r.PathValue("message")
	if !gmailIDPattern.MatchString(id) {
		http.Error(w, "invalid message id", http.StatusBadRequest)
		return
	}
	k, _, token, ok := s.gmailMailToken(w, r, uid)
	if !ok {
		return
	}
	var m struct {
		Payload gmailPart `json:"payload"`
	}
	base := shared.EnvOr("GOOGLE_GMAIL_BASE_URL", defaultGmailBaseURL) + "/users/me/messages/" + id
	if err := s.gmailGet(r.Context(), k, token, base+"?format=full", maxMailBodyUpstream, &m); err != nil {
		if errors.Is(err, errGmailScope) || errors.Is(err, errGmailForbidden) {
			http.Error(w, mailBodyNeedsReconnect, http.StatusForbidden)
			return
		}
		gmailFail(w, err)
		return
	}
	body := gmailBody(m.Payload)
	if body.ContentType == "html" {
		images := newMailImages(body.Content)
		for _, p := range gmailInlineParts(&m.Payload) {
			cid := gmailPartHeader(p, "Content-ID")
			if !images.wants(cid, p.MimeType, p.Body.Size) {
				continue
			}
			encoded := p.Body.Data
			if encoded == "" && len(p.Body.AttachmentID) <= 2048 && gmailAttachmentPattern.MatchString(p.Body.AttachmentID) {
				var attachment struct {
					Data string `json:"data"`
				}
				// An image that cannot be read stays a broken image; the body is still served.
				if s.gmailGet(r.Context(), k, token, base+"/attachments/"+p.Body.AttachmentID, maxMailBodyUpstream, &attachment) == nil {
					encoded = attachment.Data
				}
			}
			if data, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(encoded, "=")); err == nil {
				images.add(cid, p.MimeType, data)
			}
		}
		body.Images = images.list
	}
	writeMailBody(w, body)
}

// gmailInlineParts lists the image parts that carry a Content-ID, whatever their disposition.
func gmailInlineParts(root *gmailPart) []*gmailPart {
	var out []*gmailPart
	var walk func(p *gmailPart)
	walk = func(p *gmailPart) {
		if strings.HasPrefix(strings.ToLower(p.MimeType), "image/") && gmailPartHeader(p, "Content-ID") != "" {
			out = append(out, p)
		}
		for i := range p.Parts {
			walk(&p.Parts[i])
		}
	}
	walk(root)
	return out
}

// gmailBody decodes the first text/html part, else the first text/plain part, skipping attachments.
func gmailBody(root gmailPart) MailBody {
	var htmlPart, plainPart *gmailPart
	var walk func(p *gmailPart)
	walk = func(p *gmailPart) {
		if htmlPart != nil || p.Filename != "" {
			return
		}
		if d, _, _ := mime.ParseMediaType(gmailPartHeader(p, "Content-Disposition")); d == "attachment" {
			return
		}
		switch mediaType := strings.ToLower(p.MimeType); {
		case mediaType == "text/html" && p.Body.Data != "":
			htmlPart = p
		case mediaType == "text/plain" && p.Body.Data != "" && plainPart == nil:
			plainPart = p
		case strings.HasPrefix(mediaType, "multipart/"):
			for i := range p.Parts {
				walk(&p.Parts[i])
			}
		}
	}
	walk(&root)
	part, contentType := htmlPart, "html"
	if part == nil {
		part, contentType = plainPart, "text"
	}
	if part == nil {
		return MailBody{ContentType: "text"}
	}
	data, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(part.Body.Data, "="))
	if err != nil {
		return MailBody{ContentType: "text"}
	}
	_, params, _ := mime.ParseMediaType(gmailPartHeader(part, "Content-Type"))
	return MailBody{ContentType: contentType, Content: charsetText(data, params["charset"])}
}

func gmailPartHeader(p *gmailPart, name string) string {
	for _, h := range p.Headers {
		if strings.EqualFold(h.Name, name) {
			return h.Value
		}
	}
	return ""
}

// disconnectGmailMail forgets one connected Gmail; an unknown id is already gone.
func (s *server) disconnectGmailMail(w http.ResponseWriter, r *http.Request, uid int64) {
	k, ok := gmailAccountKey(w, r, uid)
	if !ok {
		return
	}
	if _, err := s.db.ExecContext(r.Context(), `DELETE FROM gmail_tokens WHERE user_id = ? AND google_sub = ?`, k.uid, k.sub); err != nil {
		shared.InternalError(w, "delete gmail token", err)
		return
	}
	s.gmailTokens.drop(k)
	w.WriteHeader(http.StatusNoContent)
}

func gmailFail(w http.ResponseWriter, err error) {
	if errors.Is(err, errGmailScope) {
		http.Error(w, mailNotConnected, http.StatusForbidden)
		return
	}
	http.Error(w, gmailUpstreamError, http.StatusBadGateway)
}

// gmailGet fetches one Gmail API resource of at most limit bytes into out, mapping failures to
// errGmailScope or errGmailUpstream.
func (s *server) gmailGet(ctx context.Context, k gmailKey, token, endpoint string, limit int64, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return errGmailUpstream
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := googleClient.Do(req)
	if err != nil {
		log.Print("gmail mail: api unavailable")
		return errGmailUpstream
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusForbidden:
		reasons := googleErrorReasons(resp.Body)
		switch {
		case slices.Contains(reasons, "insufficientPermissions") || slices.Contains(reasons, "ACCESS_TOKEN_SCOPE_INSUFFICIENT"):
			return errGmailScope
		case slices.ContainsFunc(reasons, func(r string) bool {
			r = strings.ToLower(r)
			return strings.Contains(r, "ratelimit") || strings.Contains(r, "limitexceeded") || strings.Contains(r, "quota")
		}):
			log.Printf("gmail mail: upstream status 403 (%s)", strings.Join(reasons, ","))
			return errGmailUpstream
		default:
			// Such as "forbidden" for format=full on a gmail.metadata grant.
			log.Printf("gmail mail: upstream status 403 (%s)", strings.Join(reasons, ","))
			return errGmailForbidden
		}
	default:
		if resp.StatusCode == http.StatusUnauthorized {
			s.gmailTokens.drop(k)
		}
		log.Printf("gmail mail: upstream status %d", resp.StatusCode)
		return errGmailUpstream
	}
	if json.NewDecoder(io.LimitReader(resp.Body, limit)).Decode(out) != nil {
		log.Printf("gmail mail: invalid response status %d", resp.StatusCode)
		return errGmailUpstream
	}
	return nil
}

// googleErrorReasons reads the reason codes of a Google API error body. Only codes (letters, digits,
// '_' and '.') are kept, so they may be logged; the messages are never read.
func googleErrorReasons(body io.Reader) []string {
	var failure struct {
		Error struct {
			Status string `json:"status"`
			Errors []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
			Details []struct {
				Reason string `json:"reason"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.NewDecoder(io.LimitReader(body, maxCalendarUpstreamBody)).Decode(&failure) != nil {
		return nil
	}
	var reasons []string
	add := func(r string) {
		if r != "" && len(r) <= 64 && googleReasonPattern.MatchString(r) && !slices.Contains(reasons, r) {
			reasons = append(reasons, r)
		}
	}
	for _, e := range failure.Error.Errors {
		add(e.Reason)
	}
	for _, d := range failure.Error.Details {
		add(d.Reason)
	}
	add(failure.Error.Status)
	return reasons
}

func gmailToMail(id, email string, m gmailMessage) MailMessage {
	var from, fromAddress, subject string
	for _, h := range m.Payload.Headers {
		switch strings.ToLower(h.Name) {
		case "from":
			if from == "" {
				from, fromAddress = gmailSender(h.Value)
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
	// Gmail's snippet is HTML-escaped plain text; a gmail.metadata grant sends none.
	return MailMessage{
		ID:          id,
		From:        from,
		FromAddress: fromAddress,
		Subject:     subject,
		Preview:     mailPreview(html.UnescapeString(m.Snippet)),
		Date:        mailDate(received),
		Unread:      unread,
		URL:         httpsOrEmpty("https://mail.google.com/mail/?authuser=" + url.QueryEscape(email) + "#all/" + id),
	}
}

// gmailSender returns the display name of a From header (else its address, else the raw
// value) and the parsed address ("" when the header does not parse).
func gmailSender(raw string) (string, string) {
	if addr, err := mail.ParseAddress(raw); err == nil {
		if addr.Name != "" {
			return addr.Name, addr.Address
		}
		return addr.Address, addr.Address
	}
	return strings.TrimSpace(gmailDecode(raw)), ""
}

func gmailDecode(raw string) string {
	dec := mime.WordDecoder{}
	if out, err := dec.DecodeHeader(raw); err == nil {
		return strings.TrimSpace(out)
	}
	return strings.TrimSpace(raw)
}
