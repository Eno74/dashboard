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
	"sync/atomic"
	"testing"
	"time"

	"dashboard/internal/ratelimit"
)

// Fake IDs and tokens: nothing here is a real Discord value.
const (
	testGuild = "100000000000000003"
	testOwner = "100000000000000004"
	testOther = "100000000000000005"
)

// testSettings are each application's own fake settings.
var testSettings = map[*app]struct{ token, appID, channel string }{
	&statusApp:  {"test-bot-token", "100000000000000001", "100000000000000002"},
	&contestApp: {"test-contest-token", "100000000000000006", "100000000000000007"},
}

var testNow = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

// newBot loads a's bot from the environment with a fresh key pair and returns the signing key.
func newBot(t *testing.T, a *app, baseURL string) (*Bot, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	v := testSettings[a]
	t.Setenv(a.tokenEnv, v.token)
	t.Setenv(a.publicKeyEnv, hex.EncodeToString(pub))
	t.Setenv(a.appIDEnv, v.appID)
	t.Setenv(a.channelEnv, v.channel)
	t.Setenv(guildEnv, testGuild)
	t.Setenv(ownerEnv, testOwner)
	t.Setenv(baseURLEnv, baseURL)
	b := load(a)
	if b == nil {
		t.Fatalf("%s off with every setting", a.name)
	}
	b.now = func() time.Time { return testNow }
	return b, priv
}

// unsetOwn clears a's own settings, leaving the shared guild and owner.
func unsetOwn(t *testing.T, a *app) {
	for _, name := range []string{a.tokenEnv, a.publicKeyEnv, a.appIDEnv, a.channelEnv} {
		t.Setenv(name, "")
	}
}

func TestLoadOff(t *testing.T) {
	for _, a := range []*app{&statusApp, &contestApp} {
		b, _ := newBot(t, a, "")
		if b.baseURL != defaultBaseURL {
			t.Fatalf("%s base URL = %q", a.name, b.baseURL)
		}
		for _, tc := range []struct {
			name  string
			unset []string
			set   map[string]string
		}{
			{name: "nothing set", unset: []string{a.tokenEnv, a.publicKeyEnv, a.appIDEnv, a.channelEnv, guildEnv, ownerEnv}},
			{name: "token missing", unset: []string{a.tokenEnv}},
			{name: "channel missing", unset: []string{a.channelEnv}},
			{name: "guild missing", unset: []string{guildEnv}},
			{name: "owner not an ID", set: map[string]string{ownerEnv: "owner"}},
			{name: "channel with a path", set: map[string]string{a.channelEnv: "1/../2"}},
			{name: "app ID not an ID", set: map[string]string{a.appIDEnv: "app"}},
			{name: "short public key", set: map[string]string{a.publicKeyEnv: "abcd"}},
		} {
			t.Run(a.name+"/"+tc.name, func(t *testing.T) {
				newBot(t, a, "")
				for _, name := range tc.unset {
					t.Setenv(name, "")
				}
				for name, v := range tc.set {
					t.Setenv(name, v)
				}
				if load(a) != nil {
					t.Fatal("bot on")
				}
			})
		}
	}
}

// The bots are independent: the contest bot runs without the status bot and the other way
// round, and neither reads the other's settings. With the contest bot unset nothing stands in
// for it, even when the old DISCORD_CONTEST_CHANNEL_ID alone is still set.
func TestBotsIndependent(t *testing.T) {
	newBot(t, &contestApp, "")
	unsetOwn(t, &statusApp)
	if LoadStatus() != nil {
		t.Fatal("status bot on with only the contest settings")
	}
	if b := LoadContest(); b == nil || b.token != testSettings[&contestApp].token || b.channelID != testSettings[&contestApp].channel {
		t.Fatalf("contest bot = %+v", b)
	}

	newBot(t, &statusApp, "")
	unsetOwn(t, &contestApp)
	if LoadContest() != nil {
		t.Fatal("contest bot on with only the status settings")
	}
	t.Setenv(contestApp.channelEnv, testSettings[&contestApp].channel)
	if LoadContest() != nil {
		t.Fatal("contest bot on with only its channel")
	}
	if b := LoadStatus(); b == nil || b.token != testSettings[&statusApp].token {
		t.Fatalf("status bot = %+v", b)
	}
}

// signed builds an interaction request for b's endpoint signed with key at ts.
func signed(b *Bot, key ed25519.PrivateKey, ts time.Time, body string) *http.Request {
	stamp := strconv.FormatInt(ts.Unix(), 10)
	req := httptest.NewRequest(http.MethodPost, b.app.path, strings.NewReader(body))
	req.Header.Set("X-Signature-Ed25519", hex.EncodeToString(ed25519.Sign(key, []byte(stamp+body))))
	req.Header.Set("X-Signature-Timestamp", stamp)
	return req
}

// serve sends req to a mux holding every bot given, each answering with answers.
func serve(answers Answers, req *http.Request, bots ...*Bot) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	limit := ratelimit.New(1000, time.Minute)
	for _, b := range bots {
		b.Register(mux, limit, answers)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

var lastInteraction atomic.Int64

// interactionID is a fresh fake interaction id: Discord gives each interaction its own.
func interactionID() string {
	return strconv.FormatInt(200000000000000000+lastInteraction.Add(1), 10)
}

// noAnswers fails the test when a command is answered.
func noAnswers(t *testing.T) Answers {
	return Answers{
		Status:  func() string { t.Error("status read"); return "" },
		Contest: func(string) string { t.Error("contest read"); return "" },
	}
}

const ping = `{"type":1}`

// Discord pings the endpoint when the URL is saved and checks that a bad signature gets 401.
// Each application's endpoint checks its own key.
func TestInteractionSignature(t *testing.T) {
	for _, a := range []*app{&statusApp, &contestApp} {
		b, key := newBot(t, a, "")
		_, otherKey, _ := ed25519.GenerateKey(nil)
		answers := noAnswers(t)

		rec := serve(answers, signed(b, key, testNow, ping), b)
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"type":1}` {
			t.Fatalf("%s ping = %d %s", a.name, rec.Code, rec.Body)
		}

		tampered := signed(b, key, testNow, ping)
		tampered.Body = io.NopCloser(strings.NewReader(`{"type":2}`))
		noSignature := signed(b, key, testNow, ping)
		noSignature.Header.Del("X-Signature-Ed25519")
		noTimestamp := signed(b, key, testNow, ping)
		noTimestamp.Header.Del("X-Signature-Timestamp")
		badHex := signed(b, key, testNow, ping)
		badHex.Header.Set("X-Signature-Ed25519", "zz"+badHex.Header.Get("X-Signature-Ed25519")[2:])
		shifted := signed(b, key, testNow, ping)
		shifted.Header.Set("X-Signature-Timestamp", strconv.FormatInt(testNow.Unix()+1, 10))
		for name, req := range map[string]*http.Request{
			"other key":        signed(b, otherKey, testNow, ping),
			"tampered body":    tampered,
			"no signature":     noSignature,
			"no timestamp":     noTimestamp,
			"non-hex":          badHex,
			"timestamp edited": shifted,
			"replayed later":   signed(b, key, testNow.Add(-signatureWindow-time.Second), ping),
			"from the future":  signed(b, key, testNow.Add(signatureWindow+time.Second), ping),
		} {
			if rec := serve(answers, req, b); rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s = %d, want 401", a.name, name, rec.Code)
			}
		}
		// A signed request still has to be an interaction.
		if rec := serve(answers, signed(b, key, testNow, `{"type":3}`), b); rec.Code != http.StatusBadRequest {
			t.Errorf("%s component interaction = %d", a.name, rec.Code)
		}
		if rec := serve(answers, signed(b, key, testNow, `not json`), b); rec.Code != http.StatusBadRequest {
			t.Errorf("%s malformed = %d", a.name, rec.Code)
		}
	}
}

// With both bots on one server, a request signed by one application is refused on the other's
// endpoint, and each bot answers only its own command.
func TestSeparateApps(t *testing.T) {
	status, statusKey := newBot(t, &statusApp, "")
	contest, contestKey := newBot(t, &contestApp, "")
	if status.app.path == contest.app.path {
		t.Fatal("one endpoint for both apps")
	}
	onPath := func(req *http.Request, path string) *http.Request { req.URL.Path = path; return req }
	for name, req := range map[string]*http.Request{
		"status key on the contest endpoint": onPath(signed(status, statusKey, testNow, ping), contest.app.path),
		"contest key on the status endpoint": onPath(signed(contest, contestKey, testNow, ping), status.app.path),
	} {
		if rec := serve(noAnswers(t), req, status, contest); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d, want 401", name, rec.Code)
		}
	}

	answers := Answers{Status: func() string { return "status" }, Contest: func(id string) string { return "contest:" + id }}
	for _, tc := range []struct {
		name string
		req  *http.Request
		want string
	}{
		{"/status on the status bot", signed(status, statusKey, testNow, commandBody("status", testOwner, "")), "status"},
		{"/contest on the status bot", signed(status, statusKey, testNow, commandBody("contest", testOwner, "")), unknown},
		{"/contest on the contest bot", signed(contest, contestKey, testNow, commandBody("contest", testOwner, "")), "contest:"},
		{"/status on the contest bot", signed(contest, contestKey, testNow, commandBody("status", testOwner, "")), unknown},
	} {
		rec := serve(answers, tc.req, status, contest)
		var got response
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Data.Content != tc.want {
			t.Errorf("%s = %d %s", tc.name, rec.Code, rec.Body)
		}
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
	in := map[string]any{"id": interactionID(), "type": 2, "data": map[string]string{"name": name}}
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
	b, key := newBot(t, &statusApp, "")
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
		rec := serve(Answers{Status: status}, signed(b, key, testNow, tc.body), b)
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

// /contest is owner-only too, answers in the channel for everyone there (the refusal stays with
// the one who asked) and passes the id option, trimmed, to the contest answer.
func TestContestCommand(t *testing.T) {
	b, key := newBot(t, &contestApp, "")
	answers := Answers{Contest: func(id string) string { return "contest:" + id }}
	withOption := func(user string, options any) string {
		body, _ := json.Marshal(map[string]any{"id": interactionID(), "type": 2, "member": map[string]any{"user": map[string]string{"id": user}},
			"data": map[string]any{"name": "contest", "options": options}})
		return string(body)
	}
	for _, tc := range []struct {
		name, body, want string
		flags            int
	}{
		{"list", commandBody("contest", testOwner, ""), "contest:", 0},
		{"one", withOption(testOwner, []map[string]any{{"name": "id", "type": 3, "value": " data-challenge "}}), "contest:data-challenge", 0},
		{"number value", withOption(testOwner, []map[string]any{{"name": "id", "type": 4, "value": 7}}), "contest:", 0},
		{"other option", withOption(testOwner, []map[string]any{{"name": "x", "type": 3, "value": "a"}}), "contest:", 0},
		{"another member", withOption(testOther, []map[string]any{{"name": "id", "type": 3, "value": "a"}}), refusal, flagEphemeral},
	} {
		rec := serve(answers, signed(b, key, testNow, tc.body), b)
		var got response
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Type != responseMessage || got.Data.Content != tc.want ||
			got.Data.Flags != tc.flags || got.Data.AllowedMentions["parse"] == nil {
			t.Errorf("%s = %d %s", tc.name, rec.Code, rec.Body)
		}
	}
}

// Each bot posts to its own channel and registers only its own commands under its own application
// with its own token; a failure reports only the status.
func TestRESTCalls(t *testing.T) {
	type call struct{ method, path, auth, body string }
	var calls []call
	fail := false
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls = append(calls, call{r.Method, r.URL.Path, r.Header.Get("Authorization"), string(body)})
		if fail {
			http.Error(w, `{"message":"401: Unauthorized `+r.Header.Get("Authorization")+`"}`, http.StatusUnauthorized)
		}
	}))
	defer api.Close()

	for _, a := range []*app{&statusApp, &contestApp} {
		b, _ := newBot(t, a, api.URL)
		v := testSettings[a]
		calls, fail = nil, false
		if err := b.Post(context.Background(), "<@123> "+strings.Repeat("가", maxContent)); err != nil {
			t.Fatal(err)
		}
		if err := b.RegisterCommands(context.Background()); err != nil {
			t.Fatal(err)
		}
		if len(calls) != 2 {
			t.Fatalf("%s calls = %+v", a.name, calls)
		}
		post, put := calls[0], calls[1]
		if post.method != http.MethodPost || post.path != "/channels/"+v.channel+"/messages" || post.auth != "Bot "+v.token {
			t.Fatalf("%s post = %+v", a.name, post)
		}
		var msg struct {
			Content         string              `json:"content"`
			AllowedMentions map[string][]string `json:"allowed_mentions"`
		}
		if err := json.Unmarshal([]byte(post.body), &msg); err != nil || len([]rune(msg.Content)) != maxContent ||
			!strings.HasPrefix(msg.Content, "<@123> ") || msg.AllowedMentions["parse"] == nil {
			t.Fatalf("%s message = %+v %v", a.name, msg, err)
		}
		if put.method != http.MethodPut || put.path != "/applications/"+v.appID+"/guilds/"+testGuild+"/commands" || put.auth != "Bot "+v.token {
			t.Fatalf("%s register = %+v", a.name, put)
		}
		var cmds []command
		if err := json.Unmarshal([]byte(put.body), &cmds); err != nil || len(cmds) != 1 || cmds[0].Type != 1 {
			t.Fatalf("%s commands = %s", a.name, put.body)
		}
		switch a {
		case &statusApp:
			if cmds[0].Name != "status" {
				t.Fatalf("status bot commands = %s", put.body)
			}
		case &contestApp:
			if cmds[0].Name != "contest" || len(cmds[0].Options) != 1 || cmds[0].Options[0].Name != "id" || cmds[0].Options[0].Required {
				t.Fatalf("contest bot commands = %s", put.body)
			}
		}

		fail = true
		err := b.Post(context.Background(), "hi")
		if err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), v.token) {
			t.Fatalf("%s failed post = %v", a.name, err)
		}
	}
}
