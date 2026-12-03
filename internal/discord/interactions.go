package discord

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"

	"dashboard/internal/shared"
)

const (
	statusCommand = "status"

	// maxInteractionBody bounds what an unauthenticated caller can make the server read.
	maxInteractionBody = 64 << 10
	// signatureWindow is how far X-Signature-Timestamp may be from the server clock: a captured
	// request stops replaying after it.
	signatureWindow = 5 * time.Minute

	interactionPing    = 1
	interactionCommand = 2
	responsePong       = 1
	responseMessage    = 4 // CHANNEL_MESSAGE_WITH_SOURCE
	flagEphemeral      = 64

	refusal = "이 명령은 서버 소유자만 쓸 수 있습니다."
	unknown = "모르는 명령입니다."
)

// interaction is the part of Discord's interaction payload the bot reads.
type interaction struct {
	Type int `json:"type"`
	Data struct {
		Name string `json:"name"`
	} `json:"data"`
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

// Register adds POST /api/discord/interactions, the application's Interactions Endpoint URL. It
// has no session: every request must carry Discord's signature. status writes the /status answer.
func (b *Bot) Register(mux *http.ServeMux, status func() string) {
	mux.HandleFunc("POST /api/discord/interactions", b.interactions(status))
}

// interactions answers 401 to a request without a valid signature, a PONG to Discord's PING and
// /status to the owner (DISCORD_OWNER_USER_ID). Everyone else gets a refusal only they see.
// Every answer is ephemeral: the summary names the server's services.
func (b *Bot) interactions(status func() string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxInteractionBody))
		if err != nil {
			http.Error(w, "unreadable interaction", http.StatusBadRequest)
			return
		}
		if !b.verify(r.Header.Get("X-Signature-Ed25519"), r.Header.Get("X-Signature-Timestamp"), body) {
			http.Error(w, "invalid request signature", http.StatusUnauthorized)
			return
		}
		var in interaction
		if err := json.Unmarshal(body, &in); err != nil {
			http.Error(w, "malformed interaction", http.StatusBadRequest)
			return
		}
		switch in.Type {
		case interactionPing:
			shared.WriteJSON(w, http.StatusOK, map[string]int{"type": responsePong})
		case interactionCommand:
			switch {
			case in.userID() != b.ownerID:
				reply(w, refusal)
			case in.Data.Name != statusCommand:
				reply(w, unknown)
			default:
				reply(w, status())
			}
		default:
			http.Error(w, "unsupported interaction", http.StatusBadRequest)
		}
	}
}

// verify checks Discord's Ed25519 signature over timestamp + body with the application's public key.
func (b *Bot) verify(signature, timestamp string, body []byte) bool {
	sig, err := hex.DecodeString(signature)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return false
	}
	sec, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return false
	}
	if d := b.now().Sub(time.Unix(sec, 0)); d > signatureWindow || d < -signatureWindow {
		return false
	}
	msg := make([]byte, 0, len(timestamp)+len(body))
	msg = append(append(msg, timestamp...), body...)
	return ed25519.Verify(b.publicKey, msg, sig)
}

func reply(w http.ResponseWriter, content string) {
	shared.WriteJSON(w, http.StatusOK, map[string]any{
		"type": responseMessage,
		"data": map[string]any{"content": clip(content), "flags": flagEphemeral, "allowed_mentions": noMentions},
	})
}
