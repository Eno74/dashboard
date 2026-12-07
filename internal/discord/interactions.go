package discord

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"dashboard/internal/ratelimit"
	"dashboard/internal/shared"
)

const (
	statusCommand   = "status"
	contestCommand  = "contest"
	contestIDOption = "id"
	// maxOptionValue bounds the text option read from an interaction.
	maxOptionValue = 200

	// maxInteractionBody bounds what an unauthenticated caller can make the server read.
	maxInteractionBody = 64 << 10
	// signatureWindow is how far X-Signature-Timestamp may be from the server clock: a captured
	// request stops replaying after it, and until then its interaction id is remembered.
	signatureWindow = 5 * time.Minute

	interactionPing      = 1
	interactionCommand   = 2
	interactionComponent = 3 // a button press
	responsePong         = 1
	responseMessage      = 4 // CHANNEL_MESSAGE_WITH_SOURCE
	responseUpdate       = 7 // UPDATE_MESSAGE: redraws the message the button is on
	flagEphemeral        = 64

	refusal       = "이 명령은 서버 소유자만 쓸 수 있습니다."
	buttonRefusal = "권한 없음: 서버 소유자만 누를 수 있습니다."
	unknown       = "모르는 명령입니다."
)

// interaction is the part of Discord's interaction payload the bot reads.
type interaction struct {
	ChannelID string `json:"channel_id"`
	ID        string `json:"id"`
	Type      int    `json:"type"`
	Data      struct {
		Components []struct {
			Components []struct {
				CustomID string `json:"custom_id"`
				Value    string `json:"value"`
			} `json:"components"`
		} `json:"components"`
		Name     string `json:"name"`      // command
		CustomID string `json:"custom_id"` // button
		Options  []struct {
			Name  string          `json:"name"`
			Value json.RawMessage `json:"value"`
		} `json:"options"`
	} `json:"data"`
	// Message is the message a pressed button is on.
	Message *struct {
		ID string `json:"id"`
	} `json:"message"`
	// Member is set in a guild, User in a direct message.
	Member *struct {
		User discordUser `json:"user"`
	} `json:"member"`
	User *discordUser `json:"user"`
}

type discordUser struct {
	ID string `json:"id"`
}

func (in *interaction) userID() string {
	if in.Member != nil {
		return in.Member.User.ID
	}
	if in.User != nil {
		return in.User.ID
	}
	return ""
}

// option is the trimmed text of the named string option, "" when it is absent or not a string.
func (in *interaction) option(name string) string {
	for _, o := range in.Data.Options {
		var v string
		if o.Name == name && json.Unmarshal(o.Value, &v) == nil && len(v) <= maxOptionValue {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// Answers write the slash command answers; main.go passes the feature packages' texts in. A bot
// only calls the answer of a command its application owns.
type Answers struct {
	Status  func() string          // /status (status bot)
	Contest func(id string) string // /contest [id] (contest bot); id "" asks for the list
}

// Register adds the application's Interactions Endpoint URL: POST /api/discord/interactions for
// the status bot, POST /api/discord/contest/interactions for the contest bot. It has no session:
// every request must carry Discord's signature made with this application's key, and limit counts
// signed requests per Discord user.
func (b *Bot) Register(mux *http.ServeMux, limit *ratelimit.Limiter, answers Answers) {
	ipLimit := ratelimit.New(600, time.Minute)
	mux.HandleFunc("POST "+b.app.path, ipLimit.Wrap(b.interactions(answers, limit)))
}

// owns reports whether name is one of the application's commands.
func (b *Bot) owns(name string) bool {
	for _, c := range b.app.commands {
		if c.Name == name {
			return true
		}
	}
	return false
}

// interactions answers 401 to a request without a valid signature or one already answered, a
// PONG to Discord's PING, the application's commands and its panel's buttons. Only the owner
// (DISCORD_OWNER_USER_ID) gets answers; everyone else gets a refusal only they see. The status
// bot's answers are only the owner's to see too (they name the server's services); the contest
// bot answers in the channel and redraws its panel in place.
func (b *Bot) interactions(answers Answers, limit *ratelimit.Limiter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxInteractionBody))
		if err != nil {
			http.Error(w, "unreadable interaction", http.StatusBadRequest)
			return
		}
		now := b.now()
		signedAt, ok := b.verify(now, r.Header.Get("X-Signature-Ed25519"), r.Header.Get("X-Signature-Timestamp"), body)
		if !ok {
			http.Error(w, "invalid request signature", http.StatusUnauthorized)
			return
		}
		var in interaction
		if err := json.Unmarshal(body, &in); err != nil {
			http.Error(w, "malformed interaction", http.StatusBadRequest)
			return
		}
		switch {
		case in.Type == interactionPing:
			shared.WriteJSON(w, http.StatusOK, map[string]int{"type": responsePong})
			return
		case in.Type != interactionCommand && !(in.Type == 5 && b.execute != nil) && (in.Type != interactionComponent || b.panel == nil):
			http.Error(w, "unsupported interaction", http.StatusBadRequest)
			return
		case !snowflakeRE.MatchString(in.ID):
			http.Error(w, "malformed interaction", http.StatusBadRequest)
			return
		case !limit.Accept(w, in.userID()):
			return
		case !b.seen.first(in.ID, signedAt.Add(signatureWindow), now):
			http.Error(w, "interaction already answered", http.StatusUnauthorized)
			return
		}
		if in.Type == interactionCommand {
			b.command(w, &in, answers)
		} else if b.execute != nil && (in.Type == 5 || strings.HasPrefix(in.Data.CustomID, "act:")) {
			b.commandPress(w, &in)
		} else {
			b.button(w, &in)
		}
	}
}

func (b *Bot) command(w http.ResponseWriter, in *interaction, answers Answers) {
	private := !b.app.publicAnswers
	switch name := in.Data.Name; {
	case in.userID() != b.ownerID:
		reply(w, refusal, true)
	case !b.owns(name):
		reply(w, unknown, true)
	case name == statusCommand:
		reply(w, answers.Status(), private)
	case name == contestCommand:
		reply(w, answers.Contest(in.option(contestIDOption)), private)
	}
}

// button answers a press on one of the panel's buttons by redrawing the message it is on.
func (b *Bot) button(w http.ResponseWriter, in *interaction) {
	if target, ok := strings.CutPrefix(in.Data.CustomID, autoStartPrefix); ok && b.setAutoStart != nil {
		b.autoStartPress(w, in, target)
		return
	}
	view, ok := b.app.panelAction(in.Data.CustomID)
	switch {
	case !ok || in.Message == nil:
		http.Error(w, "unknown button", http.StatusBadRequest)
	case in.userID() != b.ownerID:
		reply(w, buttonRefusal, true)
	default:
		body, err := b.panel.press(view, in.Message.ID)
		if err != nil {
			shared.InternalError(w, "discord panel", err)
			return
		}
		shared.WriteJSON(w, http.StatusOK, map[string]any{"type": responseUpdate, "data": json.RawMessage(body)})
	}
}

// autoStartPress sets auto-start to target ("on" or "off", the state the button names) and redraws
// the message in its view.
func (b *Bot) autoStartPress(w http.ResponseWriter, in *interaction, target string) {
	switch {
	case (target != "on" && target != "off") || in.Message == nil:
		http.Error(w, "unknown button", http.StatusBadRequest)
		return
	case in.userID() != b.ownerID:
		reply(w, buttonRefusal, true)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := b.setAutoStart(ctx, target == "on"); err != nil {
		shared.InternalError(w, "contest auto-start", err)
		return
	}
	body, err := b.panel.show("", in.Message.ID)
	if err != nil {
		shared.InternalError(w, "discord panel", err)
		return
	}
	shared.WriteJSON(w, http.StatusOK, map[string]any{"type": responseUpdate, "data": json.RawMessage(body)})
}

// verify checks Discord's Ed25519 signature over timestamp + body with the application's public
// key, and returns the signing time.
func (b *Bot) verify(now time.Time, signature, timestamp string, body []byte) (time.Time, bool) {
	sig, err := hex.DecodeString(signature)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return time.Time{}, false
	}
	sec, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	at := time.Unix(sec, 0)
	if d := now.Sub(at); d > signatureWindow || d < -signatureWindow {
		return time.Time{}, false
	}
	msg := make([]byte, 0, len(timestamp)+len(body))
	msg = append(append(msg, timestamp...), body...)
	return at, ed25519.Verify(b.publicKey, msg, sig)
}

// replay remembers the ids of the interactions answered until their signature stops being
// accepted, so a captured request is answered once.
type replay struct {
	mu    sync.Mutex
	until map[string]time.Time
}

// first records id until then and reports whether it is new. Only signed requests reach it, so
// the map holds no more than Discord sent in the last 10 minutes.
func (r *replay) first(id string, until, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for seen, end := range r.until {
		if now.After(end) {
			delete(r.until, seen)
		}
	}
	if _, ok := r.until[id]; ok {
		return false
	}
	r.until[id] = until
	return true
}

// reply answers with a message in the channel; an ephemeral one only the user who asked sees.
func reply(w http.ResponseWriter, content string, ephemeral bool) {
	data := map[string]any{"content": cut(content, maxContent), "allowed_mentions": noMentions}
	if ephemeral {
		data["flags"] = flagEphemeral
	}
	shared.WriteJSON(w, http.StatusOK, map[string]any{"type": responseMessage, "data": data})
}
