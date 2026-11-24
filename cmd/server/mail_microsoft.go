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
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"dashboard/internal/shared"
)

// Microsoft (Outlook/M365) mail through Microsoft Graph, read-only (Mail.Read). The inbox selects only
// summary fields and Graph's short bodyPreview; one message's body is requested only when it is opened.

const (
	microsoftOAuthCookieName     = "__Host-dashboard_ms_oauth"
	microsoftMailScope           = "offline_access https://graph.microsoft.com/Mail.Read"
	microsoftMailNotConfigured   = "microsoft mail not configured"
	microsoftMailUpstreamError   = "mail upstream error"
	microsoftCallbackPath        = "/api/mail/microsoft/callback"
	defaultMicrosoftAuthBaseURL  = "https://login.microsoftonline.com"
	defaultMicrosoftGraphBaseURL = "https://graph.microsoft.com"
)

var (
	errMicrosoftNotConnected = errors.New("microsoft mail not connected")
	errMicrosoftUpstream     = errors.New("microsoft mail upstream failure")
	errMicrosoftInvalidGrant = errors.New("microsoft refresh token rejected")
	// graphMessageIDPattern matches a Graph message id (base64 in either alphabet).
	graphMessageIDPattern = regexp.MustCompile(`^[A-Za-z0-9+/=_-]{1,512}$`)
)

type microsoftConfig struct {
	clientID, clientSecret, redirectURL string
}

// loadMicrosoftConfig returns nil when Microsoft mail is not (correctly) configured;
// only mail is disabled then, never the whole server.
func loadMicrosoftConfig() *microsoftConfig {
	var missing []string
	for _, name := range []string{"MICROSOFT_CLIENT_ID", "MICROSOFT_CLIENT_SECRET", "MICROSOFT_REDIRECT_URL"} {
		if os.Getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) != 0 {
		log.Printf("microsoft mail disabled: missing %s", strings.Join(missing, ", "))
		return nil
	}
	c := &microsoftConfig{os.Getenv("MICROSOFT_CLIENT_ID"), os.Getenv("MICROSOFT_CLIENT_SECRET"), os.Getenv("MICROSOFT_REDIRECT_URL")}
	u, err := url.Parse(c.redirectURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Path != microsoftCallbackPath || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		log.Print("microsoft mail disabled: MICROSOFT_REDIRECT_URL must be an HTTPS URL with path " + microsoftCallbackPath)
		return nil
	}
	return c
}

func microsoftAAD(uid int64) []byte {
	return []byte("microsoft_tokens:" + strconv.FormatInt(uid, 10))
}

// sealMicrosoft encrypts a Microsoft refresh token as nonce || ciphertext, like authConfig.seal.
func (c authConfig) sealMicrosoft(uid int64, plain string) []byte {
	nonce := make([]byte, c.tokenKey.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic("secure random source unavailable")
	}
	return c.tokenKey.Seal(nonce, nonce, []byte(plain), microsoftAAD(uid))
}

func (c authConfig) openMicrosoft(uid int64, sealed []byte) (string, error) {
	n := c.tokenKey.NonceSize()
	if len(sealed) < n {
		return "", errors.New("invalid token ciphertext")
	}
	plain, err := c.tokenKey.Open(nil, sealed[:n], sealed[n:], microsoftAAD(uid))
	return string(plain), err
}

func microsoftAuthURL(endpoint string) string {
	return shared.EnvOr("MICROSOFT_AUTH_BASE_URL", defaultMicrosoftAuthBaseURL) + "/common/oauth2/v2.0/" + endpoint
}

func (s *server) connectMicrosoftMail(w http.ResponseWriter, r *http.Request, _ int64) {
	if s.microsoft == nil {
		http.Error(w, microsoftMailNotConfigured, http.StatusServiceUnavailable)
		return
	}
	state, verifier := randomToken(), randomToken()
	challenge := sha256.Sum256([]byte(verifier))
	u, err := url.Parse(microsoftAuthURL("authorize"))
	if err != nil {
		http.Error(w, microsoftMailNotConfigured, http.StatusServiceUnavailable)
		return
	}
	q := u.Query()
	for key, value := range map[string]string{
		"client_id": s.microsoft.clientID, "redirect_uri": s.microsoft.redirectURL,
		"response_type": "code", "response_mode": "query", "scope": microsoftMailScope,
		"state": state, "prompt": "select_account",
		"code_challenge": base64.RawURLEncoding.EncodeToString(challenge[:]), "code_challenge_method": "S256",
	} {
		q.Set(key, value)
	}
	u.RawQuery = q.Encode()
	authCookie(w, microsoftOAuthCookieName, state+"."+verifier, int(oauthTTL.Seconds()))
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

// sessionUser resolves the session cookie without answering 401, for redirect-only endpoints.
func (s *server) sessionUser(r *http.Request) (int64, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return 0, false
	}
	hash := sha256.Sum256([]byte(cookie.Value))
	var uid, expires int64
	err = s.db.QueryRowContext(r.Context(), `SELECT user_id, expires_at FROM sessions WHERE token_hash = ?`, hash[:]).Scan(&uid, &expires)
	return uid, err == nil && expires > shared.NowMillis()
}

func (s *server) microsoftMailCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	authCookie(w, microsoftOAuthCookieName, "", -1)
	redirect := func(result string) {
		http.Redirect(w, r, "/?mail="+result+"&provider=microsoft#/mail", http.StatusSeeOther)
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
	if s.microsoft == nil {
		redirect("failed")
		return
	}
	cookie, err := r.Cookie(microsoftOAuthCookieName)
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
	tok, err := s.microsoftTokenRequest(r.Context(), url.Values{
		"grant_type": {"authorization_code"}, "code": {q.Get("code")},
		"redirect_uri": {s.microsoft.redirectURL}, "code_verifier": {verifier},
	})
	if err != nil {
		redirect("failed")
		return
	}
	if tok.RefreshToken == "" {
		log.Print("microsoft mail: token exchange returned no refresh token")
		redirect("failed")
		return
	}
	if err := s.saveMicrosoftToken(r.Context(), uid, tok.RefreshToken); err != nil {
		log.Print("microsoft mail: database failure")
		redirect("failed")
		return
	}
	s.msTokens.put(uid, tok.AccessToken, time.Now().Add(time.Duration(tok.ExpiresIn)*time.Second-calendarTokenSkew))
	redirect("ok")
}

// microsoftTokenRequest posts form (plus client credentials and scope) to the token endpoint.
func (s *server) microsoftTokenRequest(ctx context.Context, form url.Values) (googleTokenResponse, error) {
	form.Set("client_id", s.microsoft.clientID)
	form.Set("client_secret", s.microsoft.clientSecret)
	form.Set("scope", microsoftMailScope)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, microsoftAuthURL("token"), strings.NewReader(form.Encode()))
	if err != nil {
		return googleTokenResponse{}, errMicrosoftUpstream
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := googleClient.Do(req)
	if err != nil {
		log.Print("microsoft mail: token endpoint unavailable")
		return googleTokenResponse{}, errMicrosoftUpstream
	}
	defer resp.Body.Close()
	var out struct {
		googleTokenResponse
		Error string `json:"error"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, maxCalendarUpstreamBody)).Decode(&out)
	if resp.StatusCode != http.StatusOK {
		if (resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized) && decodeErr == nil && out.Error == "invalid_grant" {
			return googleTokenResponse{}, errMicrosoftInvalidGrant
		}
		log.Printf("microsoft mail: token status %d", resp.StatusCode)
		return googleTokenResponse{}, errMicrosoftUpstream
	}
	if decodeErr != nil || out.AccessToken == "" {
		log.Printf("microsoft mail: invalid token response status %d", resp.StatusCode)
		return googleTokenResponse{}, errMicrosoftUpstream
	}
	return out.googleTokenResponse, nil
}

func (s *server) saveMicrosoftToken(ctx context.Context, uid int64, refreshToken string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO microsoft_tokens (user_id, refresh_token, updated_at) VALUES (?, ?, ?) ON CONFLICT (user_id) DO UPDATE SET refresh_token = excluded.refresh_token, updated_at = excluded.updated_at`, uid, s.auth.sealMicrosoft(uid, refreshToken), shared.NowMillis())
	return err
}

// disconnectMicrosoft forgets a revoked or unreadable grant; it reports not connected on success.
func (s *server) disconnectMicrosoft(ctx context.Context, uid int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM microsoft_tokens WHERE user_id = ?`, uid); err != nil {
		return errMicrosoftUpstream
	}
	s.msTokens.drop(uid)
	return errMicrosoftNotConnected
}

func (s *server) microsoftAccessToken(ctx context.Context, uid int64) (string, error) {
	if value, ok := s.msTokens.get(uid); ok {
		return value, nil
	}
	var sealed []byte
	err := s.db.QueryRowContext(ctx, `SELECT refresh_token FROM microsoft_tokens WHERE user_id = ?`, uid).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errMicrosoftNotConnected
	}
	if err != nil {
		return "", errMicrosoftUpstream
	}
	refreshToken, err := s.auth.openMicrosoft(uid, sealed)
	if err != nil {
		return "", s.disconnectMicrosoft(ctx, uid)
	}
	tok, err := s.microsoftTokenRequest(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}})
	if errors.Is(err, errMicrosoftInvalidGrant) {
		return "", s.disconnectMicrosoft(ctx, uid)
	}
	if err != nil {
		return "", err
	}
	// Microsoft rotates refresh tokens; a failed save keeps the previous one, which still works for a while.
	if tok.RefreshToken != "" && tok.RefreshToken != refreshToken {
		if err := s.saveMicrosoftToken(ctx, uid, tok.RefreshToken); err != nil {
			log.Print("microsoft mail: storing rotated token failed")
		}
	}
	s.msTokens.put(uid, tok.AccessToken, time.Now().Add(time.Duration(tok.ExpiresIn)*time.Second-calendarTokenSkew))
	return tok.AccessToken, nil
}

// microsoftGraphGet decodes one Graph response of at most limit bytes; a rejected access token is
// dropped so the next call refreshes.
func (s *server) microsoftGraphGet(ctx context.Context, uid int64, token, path string, query url.Values, limit int64, out any) error {
	u := shared.EnvOr("MICROSOFT_GRAPH_BASE_URL", defaultMicrosoftGraphBaseURL) + path
	if len(query) != 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return errMicrosoftUpstream
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := googleClient.Do(req)
	if err != nil {
		log.Print("microsoft mail: graph unavailable")
		return errMicrosoftUpstream
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusUnauthorized {
			s.msTokens.drop(uid)
		}
		log.Printf("microsoft mail: graph status %d", resp.StatusCode)
		return errMicrosoftUpstream
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, limit)).Decode(out); err != nil {
		log.Printf("microsoft mail: invalid graph response status %d", resp.StatusCode)
		return errMicrosoftUpstream
	}
	return nil
}

type graphMessage struct {
	ID      string `json:"id"`
	Subject string `json:"subject"`
	From    struct {
		EmailAddress struct {
			Name    string `json:"name"`
			Address string `json:"address"`
		} `json:"emailAddress"`
	} `json:"from"`
	ReceivedDateTime string `json:"receivedDateTime"`
	IsRead           bool   `json:"isRead"`
	WebLink          string `json:"webLink"`
	BodyPreview      string `json:"bodyPreview"`
}

func (m graphMessage) mail() MailMessage {
	from := m.From.EmailAddress.Name
	if from == "" {
		from = m.From.EmailAddress.Address
	}
	received, err := time.Parse(time.RFC3339, m.ReceivedDateTime)
	if err != nil {
		received = time.Time{}
	}
	return MailMessage{
		ID: m.ID, From: from, FromAddress: m.From.EmailAddress.Address, Subject: m.Subject, Preview: mailPreview(m.BodyPreview),
		Date: mailDate(received), Unread: !m.IsRead, URL: httpsOrEmpty(m.WebLink),
	}
}

// microsoftMailToken returns this account's Graph access token; false has already answered.
func (s *server) microsoftMailToken(w http.ResponseWriter, r *http.Request, uid int64) (string, bool) {
	if s.microsoft == nil {
		http.Error(w, microsoftMailNotConfigured, http.StatusServiceUnavailable)
		return "", false
	}
	token, err := s.microsoftAccessToken(r.Context(), uid)
	if errors.Is(err, errMicrosoftNotConnected) {
		http.Error(w, mailNotConnected, http.StatusForbidden)
		return "", false
	}
	if err != nil {
		http.Error(w, microsoftMailUpstreamError, http.StatusBadGateway)
		return "", false
	}
	return token, true
}

func (s *server) getMicrosoftMailBox(w http.ResponseWriter, r *http.Request, uid int64) {
	token, ok := s.microsoftMailToken(w, r, uid)
	if !ok {
		return
	}
	var folder struct {
		UnreadItemCount *int `json:"unreadItemCount"`
	}
	if err := s.microsoftGraphGet(r.Context(), uid, token, "/v1.0/me/mailFolders/inbox", url.Values{"$select": {"unreadItemCount"}}, maxCalendarUpstreamBody, &folder); err != nil {
		http.Error(w, microsoftMailUpstreamError, http.StatusBadGateway)
		return
	}
	var list struct {
		Value []graphMessage `json:"value"`
	}
	if err := s.microsoftGraphGet(r.Context(), uid, token, "/v1.0/me/mailFolders/inbox/messages", url.Values{
		"$top":     {strconv.Itoa(mailMessageLimit)},
		"$select":  {"id,subject,from,receivedDateTime,isRead,webLink,bodyPreview"},
		"$orderby": {"receivedDateTime desc"},
	}, maxCalendarUpstreamBody, &list); err != nil {
		http.Error(w, microsoftMailUpstreamError, http.StatusBadGateway)
		return
	}
	box := MailBox{Unread: folder.UnreadItemCount, Messages: make([]MailMessage, 0, min(len(list.Value), mailMessageLimit))}
	for _, m := range list.Value[:min(len(list.Value), mailMessageLimit)] {
		box.Messages = append(box.Messages, m.mail())
	}
	writeMailBox(w, box)
}

// getMicrosoftMessage serves the body of one message (Graph `body`) with the inline images its HTML
// references (Graph inline file attachments); other attachments are never requested.
func (s *server) getMicrosoftMessage(w http.ResponseWriter, r *http.Request, uid int64) {
	id := r.PathValue("message")
	if !graphMessageIDPattern.MatchString(id) {
		http.Error(w, "invalid message id", http.StatusBadRequest)
		return
	}
	token, ok := s.microsoftMailToken(w, r, uid)
	if !ok {
		return
	}
	var m struct {
		Body struct {
			ContentType string `json:"contentType"`
			Content     string `json:"content"`
		} `json:"body"`
	}
	if err := s.microsoftGraphGet(r.Context(), uid, token, "/v1.0/me/messages/"+url.PathEscape(id), url.Values{"$select": {"body"}}, maxMailBodyUpstream, &m); err != nil {
		http.Error(w, microsoftMailUpstreamError, http.StatusBadGateway)
		return
	}
	body := MailBody{ContentType: "text", Content: m.Body.Content}
	if strings.EqualFold(m.Body.ContentType, "html") {
		body.ContentType = "html"
		if strings.Contains(strings.ToLower(body.Content), "cid:") {
			body.Images = s.microsoftInlineImages(r.Context(), uid, token, id, body.Content)
		}
	}
	writeMailBody(w, body)
}

// microsoftInlineImages reads the message's inline file attachments; a failure only leaves the images out.
func (s *server) microsoftInlineImages(ctx context.Context, uid int64, token, id, html string) []MailImage {
	var list struct {
		Value []struct {
			ContentID    string `json:"contentId"`
			ContentType  string `json:"contentType"`
			ContentBytes []byte `json:"contentBytes"`
		} `json:"value"`
	}
	if s.microsoftGraphGet(ctx, uid, token, "/v1.0/me/messages/"+url.PathEscape(id)+"/attachments",
		url.Values{"$filter": {"isInline eq true"}}, maxMailBodyUpstream, &list) != nil {
		return nil
	}
	images := newMailImages(html)
	for _, a := range list.Value {
		images.add(a.ContentID, a.ContentType, a.ContentBytes)
	}
	return images.list
}

func (s *server) disconnectMicrosoftMail(w http.ResponseWriter, r *http.Request, uid int64) {
	if _, err := s.db.ExecContext(r.Context(), `DELETE FROM microsoft_tokens WHERE user_id = ?`, uid); err != nil {
		shared.InternalError(w, "delete microsoft token", err)
		return
	}
	s.msTokens.drop(uid)
	w.WriteHeader(http.StatusNoContent)
}
