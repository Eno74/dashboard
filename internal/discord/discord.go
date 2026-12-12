// Package discord runs the dashboard's two Discord applications: the server status bot and the
// contest bot, each with its own token, name and icon. A bot posts messages to its channel through
// the REST API (bot token), registers its guild slash commands and answers them on its own HTTP
// Interactions endpoint whose requests it checks against its application's Ed25519 public key.
// The contest bot also keeps one panel message in its channel (panel.go). What the messages,
// answers and panel say is the caller's: main.go passes the server status and contest harness
// texts in. Bot tokens never leave this package and nothing here logs a token, a signature or a
// body.
package discord

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"dashboard/internal/shared"
)

const (
	// The owner's server and Discord user: both bots live in the same guild and answer the same owner.
	guildEnv = "DISCORD_GUILD_ID"
	ownerEnv = "DISCORD_OWNER_USER_ID"
	// baseURLEnv overrides the API address in tests.
	baseURLEnv     = "DISCORD_API_BASE_URL"
	defaultBaseURL = "https://discord.com/api/v10"

	requestTimeout = 10 * time.Second
	// uploadTimeout bounds a request that carries a file (up to 10 MB).
	uploadTimeout = 2 * time.Minute
	// maxContent is Discord's limit on a message's text, in characters.
	maxContent = 2000
	// flagSuppressEmbeds keeps a message from showing link previews (SUPPRESS_EMBEDS).
	flagSuppressEmbeds = 1 << 2
	// maxAnswer bounds what the bot reads of a Discord API answer.
	maxAnswer = 1 << 20
)

// app is one Discord application the dashboard runs as: the settings it reads, where Discord
// sends its interactions, the slash commands it owns and its panel's view buttons.
type app struct {
	key          string // its row in discord_panels
	name         string // in log lines
	envs         string // the pattern of its own settings, in log lines
	tokenEnv     string
	publicKeyEnv string
	appIDEnv     string
	channelEnv   string
	path         string // Interactions Endpoint URL path
	commands     []command
	// publicAnswers posts command answers in the channel; otherwise only the user who asked sees them.
	publicAnswers bool
	// views are the panel's view buttons, the first the default; none: the bot keeps no panel.
	views []panelView
}

var (
	// statusApp posts the server status alerts and answers /status only to the owner.
	statusApp = app{
		key: "status", name: "discord bot", envs: "DISCORD_*",
		tokenEnv: "DISCORD_BOT_TOKEN", publicKeyEnv: "DISCORD_APP_PUBLIC_KEY", appIDEnv: "DISCORD_APP_ID", channelEnv: "DISCORD_CHANNEL_ID",
		path:     "/api/discord/interactions",
		commands: []command{{Name: statusCommand, Type: 1, Description: "서버 상태 요약"}},
	}
	// contestApp posts the contest harness alerts, answers /contest in the channel and keeps the
	// harness panel. The view ids are the ones hackathons.HarnessPanel writes.
	contestApp = app{
		key: "contest", name: "discord contest bot", envs: "DISCORD_CONTEST_*",
		tokenEnv: "DISCORD_CONTEST_BOT_TOKEN", publicKeyEnv: "DISCORD_CONTEST_APP_PUBLIC_KEY", appIDEnv: "DISCORD_CONTEST_APP_ID",
		channelEnv: "DISCORD_CONTEST_CHANNEL_ID",
		path:       "/api/discord/contest/interactions",
		commands: []command{{Name: contestCommand, Type: 1, Description: "공모전 하네스: 게이트 통과·진행 중인 공모전, 또는 id 하나",
			Options: []commandOption{{Name: contestIDOption, Type: 3, Description: "공모전 id (비우면 목록)"}}}},
		publicAnswers: true,
		views:         []panelView{{"progress", "진행"}, {"attention", "확인 필요"}, {"soon", "마감 임박"}, {"passed", "통과 목록"}},
	}
)

// Discord IDs (snowflakes) are unsigned 64-bit integers written in decimal.
var snowflakeRE = regexp.MustCompile(`^[0-9]{1,20}$`)

// Bot holds the settings of one application the dashboard runs as.
type Bot struct {
	execute   func(context.Context, shared.Command) shared.CommandResult
	gateNonce string
	app       *app
	token     string
	publicKey ed25519.PublicKey
	appID     string
	channelID string
	guildID   string
	ownerID   string
	baseURL   string
	client    *http.Client
	uploads   *http.Client // for requests that carry a file
	now       func() time.Time

	panel *Panel  // set by KeepPanel; nil: button presses are refused
	seen  *replay // interactions already answered

	// Set by EnableAutoStart; nil: the panel has no auto-start switch.
	autoStart    func() bool
	setAutoStart func(context.Context, bool) error

	// threadInput is set by StartGateway: the owner's messages in a contest thread reach the contest.
	threadInput bool
	// closeDenied is set after the first refused thread archive (no Manage Threads), logged once.
	closeDenied atomic.Bool
}

// LoadStatus reads the server status bot's settings (DISCORD_BOT_TOKEN, DISCORD_APP_PUBLIC_KEY,
// DISCORD_APP_ID, DISCORD_CHANNEL_ID with DISCORD_GUILD_ID and DISCORD_OWNER_USER_ID).
func LoadStatus() *Bot { return load(&statusApp) }

// LoadContest reads the contest bot's settings (DISCORD_CONTEST_BOT_TOKEN,
// DISCORD_CONTEST_APP_PUBLIC_KEY, DISCORD_CONTEST_APP_ID, DISCORD_CONTEST_CHANNEL_ID with
// DISCORD_GUILD_ID and DISCORD_OWNER_USER_ID). With it off nothing about contests reaches Discord:
// the status bot does not stand in for it.
func LoadContest() *Bot { return load(&contestApp) }

// load reads a's settings once. With none of its own set the bot is off and load returns nil; a
// partial or malformed set also turns it off, logging only the variable names.
func load(a *app) *Bot {
	own := []string{a.tokenEnv, a.publicKeyEnv, a.appIDEnv, a.channelEnv}
	names := append(own, guildEnv, ownerEnv)
	values := make(map[string]string, len(names))
	var missing []string
	for _, name := range names {
		values[name] = strings.TrimSpace(os.Getenv(name))
		if values[name] == "" {
			missing = append(missing, name)
		}
	}
	ownSet := false
	for _, name := range own {
		ownSet = ownSet || values[name] != ""
	}
	switch {
	case !ownSet:
		log.Printf("%s off: %s settings are unset", a.name, a.envs)
		return nil
	case len(missing) > 0:
		log.Printf("%s off: %s unset", a.name, strings.Join(missing, ", "))
		return nil
	}
	for _, name := range []string{a.appIDEnv, a.channelEnv, guildEnv, ownerEnv} {
		if !snowflakeRE.MatchString(values[name]) {
			log.Printf("%s off: %s is not a Discord ID", a.name, name)
			return nil
		}
	}
	key, err := hex.DecodeString(values[a.publicKeyEnv])
	if err != nil || len(key) != ed25519.PublicKeySize {
		log.Printf("%s off: %s is not a hex Ed25519 public key", a.name, a.publicKeyEnv)
		return nil
	}
	return &Bot{
		app:       a,
		token:     values[a.tokenEnv],
		publicKey: key,
		appID:     values[a.appIDEnv],
		channelID: values[a.channelEnv],
		guildID:   values[guildEnv],
		ownerID:   values[ownerEnv],
		baseURL:   shared.EnvOr(baseURLEnv, defaultBaseURL),
		client:    &http.Client{Timeout: requestTimeout},
		uploads:   &http.Client{Timeout: uploadTimeout},
		now:       time.Now,
		seen:      &replay{until: map[string]time.Time{}},
	}
}

// noMentions keeps service names and other text from pinging anyone.
var noMentions = map[string][]string{"parse": {}}

// Post sends content to the bot's channel (DISCORD_CHANNEL_ID or DISCORD_CONTEST_CHANNEL_ID).
func (b *Bot) Post(ctx context.Context, content string) error {
	body, err := json.Marshal(map[string]any{"content": cut(content, maxContent), "allowed_mentions": noMentions})
	if err != nil {
		return err
	}
	return b.call(ctx, http.MethodPost, "/channels/"+b.channelID+"/messages", body, nil)
}

// command is one application command in the bulk overwrite request.
type command struct {
	Name        string          `json:"name"`
	Type        int             `json:"type"` // 1: slash command
	Description string          `json:"description"`
	Options     []commandOption `json:"options,omitempty"`
}

type commandOption struct {
	Name        string `json:"name"`
	Type        int    `json:"type"` // 3: string
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

// RegisterCommands overwrites the application's commands in DISCORD_GUILD_ID with its own. The
// overwrite is idempotent, so main.go runs it at every start; guild commands show up at once. It
// also drops a command the application no longer owns (the status bot's old /contest).
func (b *Bot) RegisterCommands(ctx context.Context) error {
	body, err := json.Marshal(b.app.commands)
	if err != nil {
		return err
	}
	return b.call(ctx, http.MethodPut, "/applications/"+b.appID+"/guilds/"+b.guildID+"/commands", body, nil)
}

// statusError is a Discord API answer outside 2xx. It retains the HTTP and Discord error codes. Discord's
// answer and the request (with its token header) stay out of the logs.
type statusError struct {
	discordCode int
	method      string
	code        int
}

func (e *statusError) Error() string { return fmt.Sprintf("discord %s: status %d", e.method, e.code) }

// isStatus reports whether err is a Discord answer with the given status code.
func isStatus(err error, code int) bool {
	var s *statusError
	return errors.As(err, &s) && s.code == code
}

// call sends one authenticated JSON request and decodes a successful answer into out (nil: ignored).
func (b *Bot) call(ctx context.Context, method, path string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, b.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("discord %s request: %w", method, err)
	}
	req.Header.Set("Content-Type", "application/json")
	return b.send(b.client, req, out)
}

// send adds the bot's authorization to req, sends it through client and decodes a successful
// answer into out (nil: ignored).
func (b *Bot) send(client *http.Client, req *http.Request, out any) error {
	method := req.Method
	req.Header.Set("Authorization", "Bot "+b.token)
	req.Header.Set("User-Agent", "DiscordBot (https://github.com/Eno74/dashboard, 1)")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("discord %s: unreachable", method)
	}
	defer resp.Body.Close()
	answer := io.LimitReader(resp.Body, maxAnswer)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		var failure struct{ Code int }
		_ = json.NewDecoder(answer).Decode(&failure)
		return &statusError{method: method, code: resp.StatusCode, discordCode: failure.Code}
	}
	if out != nil && json.NewDecoder(answer).Decode(out) != nil {
		return fmt.Errorf("discord %s: unreadable answer", method)
	}
	_, _ = io.Copy(io.Discard, answer)
	return nil
}

// cut shortens s to limit characters, ending it with "…" when it was longer.
func cut(s string, limit int) string {
	if len(s) <= limit {
		return s // a character is at least a byte
	}
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit-1]) + "…"
}
