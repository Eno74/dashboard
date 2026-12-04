// Package discord is the dashboard's Discord bot: it posts messages to its channels through the
// REST API (bot token), registers its guild slash commands and answers them on an HTTP
// Interactions endpoint whose requests it checks against the application's Ed25519 public key.
// What the messages and answers say is the caller's: main.go passes the server status and contest
// harness texts in. The bot token never leaves this package and nothing here logs a token, a
// signature or a body.
package discord

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"dashboard/internal/shared"
)

const (
	tokenEnv     = "DISCORD_BOT_TOKEN"
	publicKeyEnv = "DISCORD_APP_PUBLIC_KEY"
	appIDEnv     = "DISCORD_APP_ID"
	channelEnv   = "DISCORD_CHANNEL_ID"
	guildEnv     = "DISCORD_GUILD_ID"
	ownerEnv     = "DISCORD_OWNER_USER_ID"
	// contestChannelEnv optionally sends the contest harness messages to their own channel.
	contestChannelEnv = "DISCORD_CONTEST_CHANNEL_ID"
	// baseURLEnv overrides the API address in tests.
	baseURLEnv     = "DISCORD_API_BASE_URL"
	defaultBaseURL = "https://discord.com/api/v10"

	requestTimeout = 10 * time.Second
	// maxContent is Discord's limit on a message's text, in characters.
	maxContent = 2000
)

var (
	settingEnvs = []string{tokenEnv, publicKeyEnv, appIDEnv, channelEnv, guildEnv, ownerEnv}
	// Discord IDs (snowflakes) are unsigned 64-bit integers written in decimal.
	snowflakeRE = regexp.MustCompile(`^[0-9]{1,20}$`)
)

// Bot holds the settings of the one application the dashboard runs as.
type Bot struct {
	token            string
	publicKey        ed25519.PublicKey
	appID            string
	channelID        string
	contestChannelID string // DISCORD_CONTEST_CHANNEL_ID, else channelID
	guildID          string
	ownerID          string
	baseURL          string
	client           *http.Client
	now              func() time.Time
}

// Load reads the DISCORD_* settings once. With none set the bot is off and Load returns nil; a
// partial or malformed set also turns it off, logging only the variable names.
func Load() *Bot {
	values := make(map[string]string, len(settingEnvs))
	var missing []string
	for _, name := range settingEnvs {
		values[name] = strings.TrimSpace(os.Getenv(name))
		if values[name] == "" {
			missing = append(missing, name)
		}
	}
	switch {
	case len(missing) == len(settingEnvs):
		log.Printf("discord bot off: DISCORD_* settings are unset")
		return nil
	case len(missing) > 0:
		log.Printf("discord bot off: %s unset", strings.Join(missing, ", "))
		return nil
	}
	for _, name := range []string{appIDEnv, channelEnv, guildEnv, ownerEnv} {
		if !snowflakeRE.MatchString(values[name]) {
			log.Printf("discord bot off: %s is not a Discord ID", name)
			return nil
		}
	}
	key, err := hex.DecodeString(values[publicKeyEnv])
	if err != nil || len(key) != ed25519.PublicKeySize {
		log.Printf("discord bot off: %s is not a hex Ed25519 public key", publicKeyEnv)
		return nil
	}
	contestChannel := strings.TrimSpace(os.Getenv(contestChannelEnv))
	if !snowflakeRE.MatchString(contestChannel) {
		if contestChannel != "" {
			log.Printf("discord: %s is not a Discord ID; contest messages go to %s", contestChannelEnv, channelEnv)
		}
		contestChannel = values[channelEnv]
	}
	return &Bot{
		token:            values[tokenEnv],
		publicKey:        key,
		appID:            values[appIDEnv],
		channelID:        values[channelEnv],
		contestChannelID: contestChannel,
		guildID:          values[guildEnv],
		ownerID:          values[ownerEnv],
		baseURL:          shared.EnvOr(baseURLEnv, defaultBaseURL),
		client:           &http.Client{Timeout: requestTimeout},
		now:              time.Now,
	}
}

// noMentions keeps service names and other text from pinging anyone.
var noMentions = map[string][]string{"parse": {}}

// Post sends content to the alert channel (DISCORD_CHANNEL_ID).
func (b *Bot) Post(ctx context.Context, content string) error {
	return b.postTo(ctx, b.channelID, content)
}

// PostContest sends content to the contest channel (DISCORD_CONTEST_CHANNEL_ID, else the alert channel).
func (b *Bot) PostContest(ctx context.Context, content string) error {
	return b.postTo(ctx, b.contestChannelID, content)
}

func (b *Bot) postTo(ctx context.Context, channel, content string) error {
	body, err := json.Marshal(map[string]any{"content": clip(content), "allowed_mentions": noMentions})
	if err != nil {
		return err
	}
	return b.call(ctx, http.MethodPost, "/channels/"+channel+"/messages", body)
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

// commands are the guild's slash commands; RegisterCommands replaces whatever was there.
var commands = []command{
	{Name: statusCommand, Type: 1, Description: "서버 상태 요약"},
	{Name: contestCommand, Type: 1, Description: "공모전 하네스: 게이트 통과·진행 중인 공모전, 또는 id 하나",
		Options: []commandOption{{Name: contestIDOption, Type: 3, Description: "공모전 id (비우면 목록)"}}},
}

// RegisterCommands overwrites the bot's commands in DISCORD_GUILD_ID with commands. The overwrite
// is idempotent, so main.go runs it at every start; guild commands show up at once.
func (b *Bot) RegisterCommands(ctx context.Context) error {
	body, err := json.Marshal(commands)
	if err != nil {
		return err
	}
	return b.call(ctx, http.MethodPut, "/applications/"+b.appID+"/guilds/"+b.guildID+"/commands", body)
}

// call sends one authenticated request. Errors carry the status code only: Discord's answer and
// the request (with its token header) stay out of the logs.
func (b *Bot) call(ctx context.Context, method, path string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, method, b.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("discord %s request: %w", method, err)
	}
	req.Header.Set("Authorization", "Bot "+b.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "DiscordBot (https://github.com/Eno74/dashboard, 1)")
	resp, err := b.client.Do(req)
	if err != nil {
		return fmt.Errorf("discord %s: unreachable", method)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("discord %s: status %d", method, resp.StatusCode)
	}
	return nil
}

// clip cuts content to Discord's message limit.
func clip(content string) string {
	if len(content) <= maxContent {
		return content // a character is at least a byte
	}
	runes := []rune(content)
	if len(runes) <= maxContent {
		return content
	}
	return string(runes[:maxContent-1]) + "…"
}
