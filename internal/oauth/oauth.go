// Package oauth is what the calendar (internal/calendar) and mail (internal/mail) share: the
// Google OAuth client, the key that seals refresh tokens at rest, the PKCE state cookie and the
// in-memory access token cache.
//
// The Google client secret and the token key never leave this package. Callers get behaviour:
// a consent URL, a token request with the client credentials added, sealing and opening of one
// table's refresh tokens.
package oauth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"dashboard/internal/shared"
)

const (
	// stateTTL bounds how long a started consent may take.
	stateTTL = 10 * time.Minute
	// tokenSkew retires an access token this long before Google or Microsoft does.
	tokenSkew = time.Minute

	// CalendarCallbackPath is the path of GOOGLE_REDIRECT_URL, where Google returns the calendar consent.
	CalendarCallbackPath = "/api/calendar/callback"

	defaultGoogleAuthURL     = "https://accounts.google.com/o/oauth2/v2/auth"
	defaultGoogleTokenURL    = "https://oauth2.googleapis.com/token"
	defaultGoogleUserinfoURL = "https://openidconnect.googleapis.com/v1/userinfo"
)

var tokenClient = &http.Client{Timeout: 15 * time.Second}

// Google is the OAuth client the dashboard connects the calendar and Gmail with.
type Google struct {
	clientID, clientSecret, redirectURL string
}

// Load reads the Google client (GOOGLE_CLIENT_ID, GOOGLE_CLIENT_SECRET, GOOGLE_REDIRECT_URL) and the
// refresh token key (DASHBOARD_TOKEN_KEY). Errors name the variables, never their values.
func Load() (*Google, Sealer, error) {
	var missing []string
	for _, name := range []string{"GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "GOOGLE_REDIRECT_URL", "DASHBOARD_TOKEN_KEY"} {
		if os.Getenv(name) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) != 0 {
		return nil, Sealer{}, fmt.Errorf("missing %s", strings.Join(missing, ", "))
	}
	g := &Google{os.Getenv("GOOGLE_CLIENT_ID"), os.Getenv("GOOGLE_CLIENT_SECRET"), os.Getenv("GOOGLE_REDIRECT_URL")}
	u, err := url.Parse(g.redirectURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Path != CalendarCallbackPath || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, Sealer{}, errors.New("GOOGLE_REDIRECT_URL must be an HTTPS URL with path " + CalendarCallbackPath)
	}
	key, err := base64.StdEncoding.DecodeString(os.Getenv("DASHBOARD_TOKEN_KEY"))
	if err != nil || len(key) != 32 {
		return nil, Sealer{}, errors.New("DASHBOARD_TOKEN_KEY must be base64 of 32 random bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, Sealer{}, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, Sealer{}, err
	}
	return g, Sealer{aead}, nil
}

// RedirectURL is the calendar consent's callback URL (GOOGLE_REDIRECT_URL): the address the
// owner's browser reaches the dashboard at, with CalendarCallbackPath.
func (g *Google) RedirectURL() string { return g.redirectURL }

// AuthURL is Google's consent page for scope with offline access, returning to redirectURI with
// p's state and PKCE challenge.
func (g *Google) AuthURL(redirectURI, scope string, p PKCE) (string, error) {
	u, err := url.Parse(shared.EnvOr("GOOGLE_AUTH_URL", defaultGoogleAuthURL))
	if err != nil {
		return "", err
	}
	q := u.Query()
	for key, value := range map[string]string{
		"client_id": g.clientID, "redirect_uri": redirectURI,
		"response_type": "code", "scope": scope,
		"access_type": "offline", "prompt": "select_account consent", "state": p.State,
		"code_challenge": p.Challenge, "code_challenge_method": "S256",
	} {
		q.Set(key, value)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// PostToken posts form plus the client credentials to Google's token endpoint. The caller reads
// and closes the response.
func (g *Google) PostToken(ctx context.Context, form url.Values) (*http.Response, error) {
	form.Set("client_id", g.clientID)
	form.Set("client_secret", g.clientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, shared.EnvOr("GOOGLE_TOKEN_URL", defaultGoogleTokenURL), strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return tokenClient.Do(req)
}

// UserinfoURL is Google's OpenID Connect userinfo endpoint.
func UserinfoURL() string {
	return shared.EnvOr("GOOGLE_USERINFO_URL", defaultGoogleUserinfoURL)
}

// TokenResponse is the token endpoint answer of Google and Microsoft.
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

// Sealer encrypts refresh tokens at rest with AES-256-GCM as nonce || ciphertext. The additional
// data names the table and row, so a ciphertext copied to another account, Gmail or table does not open.
type Sealer struct {
	aead cipher.AEAD
}

func (s Sealer) seal(aad []byte, plain string) []byte {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic("secure random source unavailable")
	}
	return s.aead.Seal(nonce, nonce, []byte(plain), aad)
}

func (s Sealer) open(aad []byte, sealed []byte) (string, error) {
	n := s.aead.NonceSize()
	if len(sealed) < n {
		return "", errors.New("invalid token ciphertext")
	}
	plain, err := s.aead.Open(nil, sealed[:n], sealed[n:], aad)
	return string(plain), err
}

func googleAAD(uid int64) []byte {
	return []byte("google_tokens:" + strconv.FormatInt(uid, 10))
}

func gmailAAD(uid int64, sub string) []byte {
	return []byte("gmail_tokens:" + strconv.FormatInt(uid, 10) + ":" + sub)
}

func microsoftAAD(uid int64) []byte {
	return []byte("microsoft_tokens:" + strconv.FormatInt(uid, 10))
}

// SealGoogle seals the calendar grant's refresh token of google_tokens row uid.
func (s Sealer) SealGoogle(uid int64, plain string) []byte { return s.seal(googleAAD(uid), plain) }

// OpenGoogle opens a google_tokens refresh token sealed for uid.
func (s Sealer) OpenGoogle(uid int64, sealed []byte) (string, error) {
	return s.open(googleAAD(uid), sealed)
}

// SealGmail seals the refresh token of gmail_tokens row (uid, sub).
func (s Sealer) SealGmail(uid int64, sub, plain string) []byte {
	return s.seal(gmailAAD(uid, sub), plain)
}

// OpenGmail opens a gmail_tokens refresh token sealed for (uid, sub).
func (s Sealer) OpenGmail(uid int64, sub string, sealed []byte) (string, error) {
	return s.open(gmailAAD(uid, sub), sealed)
}

// SealMicrosoft seals the refresh token of microsoft_tokens row uid.
func (s Sealer) SealMicrosoft(uid int64, plain string) []byte {
	return s.seal(microsoftAAD(uid), plain)
}

// OpenMicrosoft opens a microsoft_tokens refresh token sealed for uid.
func (s Sealer) OpenMicrosoft(uid int64, sealed []byte) (string, error) {
	return s.open(microsoftAAD(uid), sealed)
}

func customAPIAAD(uid, id int64) []byte {
	return []byte("custom_apis:" + strconv.FormatInt(uid, 10) + ":" + strconv.FormatInt(id, 10))
}

// SealCustomAPI seals the request headers of custom_apis row id of account uid.
func (s Sealer) SealCustomAPI(uid, id int64, plain string) []byte {
	return s.seal(customAPIAAD(uid, id), plain)
}

// OpenCustomAPI opens custom_apis headers sealed for (uid, id).
func (s Sealer) OpenCustomAPI(uid, id int64, sealed []byte) (string, error) {
	return s.open(customAPIAAD(uid, id), sealed)
}

// RandomToken is 32 random bytes, base64url without padding.
func RandomToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("secure random source unavailable")
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// SetCookie sets a host-only, Secure, HttpOnly, SameSite=Lax cookie for the whole site; maxAge -1 deletes it.
func SetCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: maxAge})
}

// PKCE is one consent attempt: the state and S256 challenge go to the provider, the verifier stays in
// the state cookie until the callback.
type PKCE struct {
	State, Challenge string
	verifier         string
}

func NewPKCE() PKCE {
	state, verifier := RandomToken(), RandomToken()
	challenge := sha256.Sum256([]byte(verifier))
	return PKCE{State: state, Challenge: base64.RawURLEncoding.EncodeToString(challenge[:]), verifier: verifier}
}

// SetCookie stores the state and verifier in cookie name for stateTTL.
func (p PKCE) SetCookie(w http.ResponseWriter, name string) {
	SetCookie(w, name, p.State+"."+p.verifier, int(stateTTL.Seconds()))
}

// CallbackVerifier returns the PKCE verifier of cookie name when its state matches the callback's
// state parameter and the callback carries a code.
func CallbackVerifier(r *http.Request, name string) (string, bool) {
	cookie, err := r.Cookie(name)
	if err != nil {
		return "", false
	}
	q := r.URL.Query()
	state, verifier, ok := strings.Cut(cookie.Value, ".")
	stateBytes, stateErr := base64.RawURLEncoding.DecodeString(state)
	verifierBytes, verifierErr := base64.RawURLEncoding.DecodeString(verifier)
	if !ok || stateErr != nil || verifierErr != nil || len(stateBytes) != 32 || len(verifierBytes) != 32 || subtle.ConstantTimeCompare([]byte(state), []byte(q.Get("state"))) != 1 || q.Get("code") == "" {
		return "", false
	}
	return verifier, true
}

// AccessTokens keeps access tokens in memory only, keyed by account (and, for Gmail, connection).
type AccessTokens[K comparable] struct {
	mu    sync.Mutex
	byKey map[K]accessToken
}

type accessToken struct {
	value   string
	expires time.Time
}

// Get returns the cached token of k while it has not expired.
func (c *AccessTokens[K]) Get(k K) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	token := c.byKey[k]
	return token.value, token.value != "" && time.Now().Before(token.expires)
}

// Put caches value for k until a minute before expiresIn seconds from now.
func (c *AccessTokens[K]) Put(k K, value string, expiresIn int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byKey == nil {
		c.byKey = make(map[K]accessToken)
	}
	c.byKey[k] = accessToken{value, time.Now().Add(time.Duration(expiresIn)*time.Second - tokenSkew)}
}

func (c *AccessTokens[K]) Drop(k K) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.byKey, k)
}
