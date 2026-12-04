package discord

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Fake IDs and token: nothing here is a real Discord value.
const (
	testToken   = "test-bot-token"
	testAppID   = "100000000000000001"
	testChannel = "100000000000000002"
	testGuild   = "100000000000000003"
	testOwner   = "100000000000000004"
	testOther   = "100000000000000005"
)

var testNow = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

// newBot loads a bot from the environment with a fresh key pair and returns the signing key.
func newBot(t *testing.T, baseURL string) (*Bot, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(tokenEnv, testToken)
	t.Setenv(publicKeyEnv, hex.EncodeToString(pub))
	t.Setenv(appIDEnv, testAppID)
	t.Setenv(channelEnv, testChannel)
	t.Setenv(guildEnv, testGuild)
	t.Setenv(ownerEnv, testOwner)
	t.Setenv(baseURLEnv, baseURL)
	b := Load()
	if b == nil {
		t.Fatal("bot off with every setting")
	}
	b.now = func() time.Time { return testNow }
	return b, priv
}

func TestLoadOff(t *testing.T) {
	b, _ := newBot(t, "")
	if b.baseURL != defaultBaseURL {
		t.Fatalf("base URL = %q", b.baseURL)
	}
	for _, tc := range []struct {
		name  string
		unset []string
		set   map[string]string
	}{
		{name: "nothing set", unset: settingEnvs},
		{name: "token missing", unset: []string{tokenEnv}},
		{name: "owner not an ID", set: map[string]string{ownerEnv: "owner"}},
		{name: "channel with a path", set: map[string]string{channelEnv: "1/../2"}},
		{name: "short public key", set: map[string]string{publicKeyEnv: "abcd"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			newBot(t, "")
			for _, name := range tc.unset {
				t.Setenv(name, "")
			}
			for name, v := range tc.set {
				t.Setenv(name, v)
			}
			if Load() != nil {
				t.Fatal("bot on")
			}
		})
	}
}

// signed builds an interaction request signed with key at ts.
func signed(key ed25519.PrivateKey, ts time.Time, body string) *http.Request {
	stamp := strconv.FormatInt(ts.Unix(), 10)
	req := httptest.NewRequest(http.MethodPost, "/api/discord/interactions", strings.NewReader(body))
	req.Header.Set("X-Signature-Ed25519", hex.EncodeToString(ed25519.Sign(key, []byte(stamp+body))))
	req.Header.Set("X-Signature-Timestamp", stamp)
	return req
}

func serve(b *Bot, status func() string, req *http.Request) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	b.Register(mux, Answers{Status: status, Contest: func(id string) string { return "contest:" + id }})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

const ping = `{"type":1}`

// Discord pings the endpoint when the URL is saved and checks that a bad signature gets 401.
func TestInteractionSignature(t *testing.T) {
	b, key := newBot(t, "")
	_, otherKey, _ := ed25519.GenerateKey(nil)
	status := func() string { t.Fatal("status read"); return "" }

	rec := serve(b, status, signed(key, testNow, ping))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"type":1}` {
		t.Fatalf("ping = %d %s", rec.Code, rec.Body)
	}

	tampered := signed(key, testNow, ping)
	tampered.Body = io.NopCloser(strings.NewReader(`{"type":2}`))
	noSignature := signed(key, testNow, ping)
	noSignature.Header.Del("X-Signature-Ed25519")
	noTimestamp := signed(key, testNow, ping)
	noTimestamp.Header.Del("X-Signature-Timestamp")
	badHex := signed(key, testNow, ping)
	badHex.Header.Set("X-Signature-Ed25519", "zz"+badHex.Header.Get("X-Signature-Ed25519")[2:])
	shifted := signed(key, testNow, ping)
	shifted.Header.Set("X-Signature-Timestamp", strconv.FormatInt(testNow.Unix()+1, 10))
	for name, req := range map[string]*http.Request{
		"other key":        signed(otherKey, testNow, ping),
		"tampered body":    tampered,
		"no signature":     noSignature,
		"no timestamp":     noTimestamp,
		"non-hex":          badHex,
		"timestamp edited": shifted,
		"replayed later":   signed(key, testNow.Add(-signatureWindow-time.Second), ping),
		"from the future":  signed(key, testNow.Add(signatureWindow+time.Second), ping),
	} {
		if rec := serve(b, status, req); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d, want 401", name, rec.Code)
		}
	}
	// A signed request still has to be an interaction.
	if rec := serve(b, status, signed(key, testNow, `{"type":3}`)); rec.Code != http.StatusBadRequest {
		t.Errorf("component interaction = %d", rec.Code)
	}
	if rec := serve(b, status, signed(key, testNow, `not json`)); rec.Code != http.StatusBadRequest {
		t.Errorf("malformed = %d", rec.Code)
	}
}

type response struct {
	Type int `json:"type"`
	Data struct {
		Content         string              `json:"content"`
		Flags           int                 `json:"flags"`
		AllowedMentions map[string][]string `json:"allowed_mentions"`
	} `json:"data"`
}

func commandBody(name, member, user string) string {
	in := map[string]any{"type": 2, "data": map[string]string{"name": name}}
	if member != "" {
		in["member"] = map[string]any{"user": map[string]string{"id": member}}
	}
	if user != "" {
		in["user"] = map[string]string{"id": user}
	}
	body, _ := json.Marshal(in)
	return string(body)
}

// Only the owner reads the status; everyone else gets a refusal only they see.
func TestStatusCommandOwnerOnly(t *testing.T) {
	b, key := newBot(t, "")
	reads := 0
	status := func() string { reads++; return "🟢 서버 정상" }
	for _, tc := range []struct {
		name, body, want string
		reads            int
	}{
		{"owner in the guild", commandBody("status", testOwner, ""), "🟢 서버 정상", 1},
		{"owner in a DM", commandBody("status", "", testOwner), "🟢 서버 정상", 1},
		{"another member", commandBody("status", testOther, ""), refusal, 0},
		// A guild interaction's user is the member's; a top-level user field cannot stand in for it.
		{"member posing with user", commandBody("status", testOther, testOwner), refusal, 0},
		{"no user", commandBody("status", "", ""), refusal, 0},
		{"owner, unknown command", commandBody("reboot", testOwner, ""), unknown, 0},
	} {
		reads = 0
		rec := serve(b, status, signed(key, testNow, tc.body))
		var got response
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", tc.name, rec.Code, rec.Body)
		}
		if got.Type != responseMessage || got.Data.Content != tc.want || got.Data.Flags != flagEphemeral || reads != tc.reads {
			t.Errorf("%s = %+v, status read %d times", tc.name, got, reads)
		}
		if p, ok := got.Data.AllowedMentions["parse"]; !ok || len(p) != 0 {
			t.Errorf("%s mentions = %v", tc.name, got.Data.AllowedMentions)
		}
	}
}

// /contest is owner-only too and passes the id option, trimmed, to the contest answer.
func TestContestCommand(t *testing.T) {
	b, key := newBot(t, "")
	status := func() string { t.Fatal("status read"); return "" }
	withOption := func(user string, options any) string {
		body, _ := json.Marshal(map[string]any{"type": 2, "member": map[string]any{"user": map[string]string{"id": user}},
			"data": map[string]any{"name": "contest", "options": options}})
		return string(body)
	}
	for _, tc := range []struct{ name, body, want string }{
		{"list", commandBody("contest", testOwner, ""), "contest:"},
		{"one", withOption(testOwner, []map[string]any{{"name": "id", "type": 3, "value": " data-challenge "}}), "contest:data-challenge"},
		{"number value", withOption(testOwner, []map[string]any{{"name": "id", "type": 4, "value": 7}}), "contest:"},
		{"other option", withOption(testOwner, []map[string]any{{"name": "x", "type": 3, "value": "a"}}), "contest:"},
		{"another member", withOption(testOther, []map[string]any{{"name": "id", "type": 3, "value": "a"}}), refusal},
	} {
		rec := serve(b, status, signed(key, testNow, tc.body))
		var got response
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Data.Content != tc.want || got.Data.Flags != flagEphemeral {
			t.Errorf("%s = %d %s", tc.name, rec.Code, rec.Body)
		}
	}
}

// Post and RegisterCommands send the bot token to the API and report only the status on failure.
func TestRESTCalls(t *testing.T) {
	type call struct{ method, path, auth, body string }
	var calls []call
	fail := false
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls = append(calls, call{r.Method, r.URL.Path, r.Header.Get("Authorization"), string(body)})
		if fail {
			http.Error(w, `{"message":"401: Unauthorized `+testToken+`"}`, http.StatusUnauthorized)
		}
	}))
	defer api.Close()
	b, _ := newBot(t, api.URL)

	if err := b.Post(context.Background(), "<@123> "+strings.Repeat("가", maxContent)); err != nil {
		t.Fatal(err)
	}
	if err := b.RegisterCommands(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatalf("calls = %+v", calls)
	}
	post, put := calls[0], calls[1]
	if post.method != http.MethodPost || post.path != "/channels/"+testChannel+"/messages" || post.auth != "Bot "+testToken {
		t.Fatalf("post = %+v", post)
	}
	var msg struct {
		Content         string              `json:"content"`
		AllowedMentions map[string][]string `json:"allowed_mentions"`
	}
	if err := json.Unmarshal([]byte(post.body), &msg); err != nil || len([]rune(msg.Content)) != maxContent ||
		!strings.HasPrefix(msg.Content, "<@123> ") || msg.AllowedMentions["parse"] == nil {
		t.Fatalf("message = %+v %v", msg, err)
	}
	if put.method != http.MethodPut || put.path != "/applications/"+testAppID+"/guilds/"+testGuild+"/commands" || put.auth != "Bot "+testToken {
		t.Fatalf("register = %+v", put)
	}
	var cmds []command
	if err := json.Unmarshal([]byte(put.body), &cmds); err != nil || len(cmds) != 2 || cmds[0].Name != "status" || cmds[0].Type != 1 ||
		cmds[1].Name != "contest" || len(cmds[1].Options) != 1 || cmds[1].Options[0].Name != "id" || cmds[1].Options[0].Required {
		t.Fatalf("commands = %s", put.body)
	}

	fail = true
	err := b.Post(context.Background(), "hi")
	if err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), testToken) {
		t.Fatalf("failed post = %v", err)
	}
}

// Contest messages go to DISCORD_CONTEST_CHANNEL_ID when it is a Discord ID, else to the alert channel.
func TestPostContestChannel(t *testing.T) {
	var paths []string
	api := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { paths = append(paths, r.URL.Path) }))
	defer api.Close()
	const contestChannel = "100000000000000006"
	for _, tc := range []struct{ env, want string }{
		{"", testChannel},
		{"not-an-id", testChannel},
		{contestChannel, contestChannel},
	} {
		t.Setenv(contestChannelEnv, tc.env)
		b, _ := newBot(t, api.URL)
		paths = nil
		if err := b.PostContest(context.Background(), "hi"); err != nil {
			t.Fatal(err)
		}
		if len(paths) != 1 || paths[0] != "/channels/"+tc.want+"/messages" {
			t.Errorf("%q: paths = %v", tc.env, paths)
		}
	}
}
