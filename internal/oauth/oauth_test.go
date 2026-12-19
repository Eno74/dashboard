package oauth

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

func setTestEnv(t *testing.T) {
	t.Helper()
	t.Setenv("GOOGLE_CLIENT_ID", "cid")
	t.Setenv("GOOGLE_CLIENT_SECRET", "csecret")
	t.Setenv("GOOGLE_REDIRECT_URL", "https://dash.test/api/calendar/callback")
	t.Setenv("DASHBOARD_TOKEN_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
}

func TestLoad(t *testing.T) {
	for _, key := range []string{"GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "GOOGLE_REDIRECT_URL", "DASHBOARD_TOKEN_KEY"} {
		t.Setenv(key, "")
	}
	if _, _, err := Load(); err == nil || err.Error() != "missing GOOGLE_CLIENT_ID, GOOGLE_CLIENT_SECRET, GOOGLE_REDIRECT_URL, DASHBOARD_TOKEN_KEY" {
		t.Fatal("missing config not reported by name")
	}
	setTestEnv(t)
	if _, _, err := Load(); err != nil {
		t.Fatal(err)
	}
	for _, redirect := range []string{"http://dash.test/api/calendar/callback", "https:///api/calendar/callback", "https://dash.test/api/auth/callback", "https://user:secret@dash.test/api/calendar/callback"} {
		t.Run("invalid redirect", func(t *testing.T) {
			t.Setenv("GOOGLE_REDIRECT_URL", redirect)
			if _, _, err := Load(); err == nil || strings.Contains(err.Error(), redirect) {
				t.Fatal("invalid redirect accepted or disclosed")
			}
		})
	}
	for _, key := range []string{"not-base64", base64.StdEncoding.EncodeToString(make([]byte, 31)), base64.StdEncoding.EncodeToString(make([]byte, 33))} {
		t.Run("invalid key", func(t *testing.T) {
			t.Setenv("DASHBOARD_TOKEN_KEY", key)
			if _, _, err := Load(); err == nil || err.Error() != "DASHBOARD_TOKEN_KEY must be base64 of 32 random bytes" {
				t.Fatal("invalid key accepted or disclosed")
			}
		})
	}
}

// Ciphertexts sealed by the server before the token code moved into this package (key: 32 bytes 0x07,
// uid 7, Gmail sub 1234567890). Rows already in google_tokens, gmail_tokens and microsoft_tokens must
// keep opening, or the next refresh would disconnect every account.
const (
	legacyGoogleSealed    = "05e6c3ac9b7319f2f54a26a9a434ae1d688a592edf3c092ce3926af518e8a5ee9443bccb84f655c9e119f8967664bfb1861e"
	legacyGmailSealed     = "2317e6c84f9bc86bef7dd3be928134ead470541b9d267b8e31a6b53a85e86254c3b80581ce0e23cbf3857f9f11e5630e02"
	legacyMicrosoftSealed = "480dbb5d6dcb3b49c046669f64125faaeeb18d0f4a058c89659a9b70b5b2e1a5a74380957f25682509fc38604e1c5179a00373e9d0"
)

func TestSealerOpensExistingRows(t *testing.T) {
	setTestEnv(t)
	_, s, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	decode := func(h string) []byte {
		b, err := hex.DecodeString(h)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, tc := range []struct {
		name string
		open func() (string, error)
		want string
	}{
		{"google", func() (string, error) { return s.OpenGoogle(7, decode(legacyGoogleSealed)) }, "fixture-google-refresh"},
		{"gmail", func() (string, error) { return s.OpenGmail(7, "1234567890", decode(legacyGmailSealed)) }, "fixture-gmail-refresh"},
		{"microsoft", func() (string, error) { return s.OpenMicrosoft(7, decode(legacyMicrosoftSealed)) }, "fixture-microsoft-refresh"},
	} {
		if got, err := tc.open(); err != nil || got != tc.want {
			t.Errorf("%s: existing ciphertext does not open", tc.name)
		}
	}
}

// A ciphertext opens only for the table and row it was sealed for.
func TestSealerBindsTableAndRow(t *testing.T) {
	setTestEnv(t)
	_, s, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	google, gmail, microsoft := s.SealGoogle(1, "r"), s.SealGmail(1, "42", "r"), s.SealMicrosoft(1, "r")
	for name, err := range map[string]error{
		"google, other account":     second(s.OpenGoogle(2, google)),
		"google as microsoft":       second(s.OpenMicrosoft(1, google)),
		"gmail, other connection":   second(s.OpenGmail(1, "43", gmail)),
		"gmail, other account":      second(s.OpenGmail(2, "42", gmail)),
		"gmail as google":           second(s.OpenGoogle(1, gmail)),
		"microsoft, other account":  second(s.OpenMicrosoft(2, microsoft)),
		"microsoft as google":       second(s.OpenGoogle(1, microsoft)),
		"truncated below the nonce": second(s.OpenGoogle(1, google[:5])),
	} {
		if err == nil {
			t.Errorf("%s: opened", name)
		}
	}
	for name, got := range map[string]string{"google": first(s.OpenGoogle(1, google)), "gmail": first(s.OpenGmail(1, "42", gmail)), "microsoft": first(s.OpenMicrosoft(1, microsoft))} {
		if got != "r" {
			t.Errorf("%s: round trip failed", name)
		}
	}
}

func first(s string, _ error) string   { return s }
func second(_ string, err error) error { return err }
