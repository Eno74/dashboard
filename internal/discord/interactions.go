package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"strings"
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

	// maxInteractionToken bounds the token read from an interaction; it goes into the callback's path.
	maxInteractionToken = 1024
	// interactionsPerUser is how many interactions a minute one Discord user gets answered.
	interactionsPerUser = 60

	interactionCommand   = 2
	interactionComponent = 3 // a button press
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
	Token     string `json:"token"` // answers this interaction for 15 minutes; never logged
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

// owns reports whether name is one of the application's commands.
func (b *Bot) owns(name string) bool {
	for _, c := range b.app.commands {
		if c.Name == name {
			return true
		}
	}
	return false
}

// interactions answer what arrives on one bot's gateway connection.
type interactions struct {
	answers Answers
	limit   *ratelimit.Limiter // per Discord user
}

func newInteractions(answers Answers) *interactions {
	return &interactions{answers: answers, limit: ratelimit.New(interactionsPerUser, time.Minute)}
}

// interact answers one INTERACTION_CREATE event through the interaction's callback. An
// interaction the bot does not answer (unsupported, malformed, over the limit, a failure) gets
// no callback and Discord shows the user that the application did not respond; the log has the
// status only.
func (b *Bot) interact(ctx context.Context, raw json.RawMessage, i *interactions) {
	var in interaction
	if json.Unmarshal(raw, &in) != nil || in.Token == "" || len(in.Token) > maxInteractionToken {
		log.Printf("%s: unreadable interaction", b.app.name)
		return
	}
	var w answerWriter
	b.answer(&w, &in, i)
	if w.status != http.StatusOK {
		log.Printf("%s: interaction not answered (status %d)", b.app.name, w.status)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if err := b.call(ctx, http.MethodPost, "/interactions/"+in.ID+"/"+url.PathEscape(in.Token)+"/callback", w.body.Bytes(), nil); err != nil {
		log.Printf("%s: interaction answer: %v", b.app.name, err)
	}
}

// answerWriter keeps what the handlers below write: with status 200 the body is the interaction
// response Discord's callback takes.
type answerWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (w *answerWriter) Header() http.Header {
	if w.header == nil {
		w.header = http.Header{}
	}
	return w.header
}

func (w *answerWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *answerWriter) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	return w.body.Write(p)
}

// answer writes the interaction response to the application's commands and its panel's buttons,
// or an error status to an interaction it does not answer. Only the owner (DISCORD_OWNER_USER_ID)
// gets answers; everyone else gets a refusal only they see. The status bot's answers are only the
// owner's to see too (they name the server's services); the contest bot answers in the channel
// and redraws its panel in place.
func (b *Bot) answer(w http.ResponseWriter, in *interaction, i *interactions) {
	switch {
	case in.Type != interactionCommand && !(in.Type == 5 && b.execute != nil) && (in.Type != interactionComponent || b.panel == nil):
		http.Error(w, "unsupported interaction", http.StatusBadRequest)
		return
	case !snowflakeRE.MatchString(in.ID):
		http.Error(w, "malformed interaction", http.StatusBadRequest)
		return
	case !i.limit.Accept(w, in.userID()):
		return
	}
	if in.Type == interactionCommand {
		b.command(w, in, i.answers)
	} else if b.execute != nil && (in.Type == 5 || strings.HasPrefix(in.Data.CustomID, "act:")) {
		b.commandPress(w, in)
	} else {
		b.button(w, in)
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

// reply answers with a message in the channel; an ephemeral one only the user who asked sees.
func reply(w http.ResponseWriter, content string, ephemeral bool) {
	data := map[string]any{"content": cut(content, maxContent), "allowed_mentions": noMentions}
	if ephemeral {
		data["flags"] = flagEphemeral
	}
	shared.WriteJSON(w, http.StatusOK, map[string]any{"type": responseMessage, "data": data})
}
