package discord

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"dashboard/internal/shared"
)

// The owner's messages in a contest thread, read from the gateway (gateway.go): each one is
// sent to that contest as an `answer` command with its text, as the 답하기 modal does. Only the
// owner's own messages count (no bots, webhooks or other users), only in a thread the bot opened
// for a contest (contest_threads), and a message starting with "//" is the owner's note. The bot
// marks the message ⏳ while the VM works, then ✅, or ❌ with the VM's message. The session's
// replies keep arriving as thread alerts after the pull that a successful command starts.

const (
	// threadIntro ends the first message in a new contest thread while the gateway is on.
	threadIntro = "💬 여기 그냥 쓰면 세션에 전달돼요"

	maxThreadText = 4000 // characters, the command's limit
	threadRate    = 6    // owner messages per threadWindow
	threadWindow  = time.Minute
	// threadQueue holds the owner's messages waiting for the VM; one command runs at a time.
	threadQueue = 8
	// threadSeen is how many handled message ids are remembered, so a resumed session's
	// redelivery does not run a command twice in this process (the request_id covers restarts).
	threadSeen = 256
	// threadExecTimeout bounds one command; the VM call itself stops at 90 seconds.
	threadExecTimeout = 120 * time.Second
	// threadDropReplies bounds the replies to the messages still queued at shutdown.
	threadDropReplies = 3 * time.Second

	notePrefix        = "//"
	tooLong           = "너무 길어요(4000자)"
	attachmentsUnread = "첨부는 아직 못 읽어요"
	rateLimited       = "조금 천천히 보내 주세요. 1분에 6개까지 전달해요."
	queueFull         = "앞의 메시지를 처리하는 중이에요. 잠시 뒤 다시 보내 주세요."
	restarting        = "재시작 중이라 못 보냈어요, 다시 보내주세요"
)

// threadMessage is the part of a MESSAGE_CREATE event the bot reads.
type threadMessage struct {
	ID        string `json:"id"`
	ChannelID string `json:"channel_id"`
	GuildID   string `json:"guild_id"`
	Type      int    `json:"type"` // 0 default, 19 reply
	WebhookID string `json:"webhook_id"`
	Author    struct {
		ID  string `json:"id"`
		Bot bool   `json:"bot"`
	} `json:"author"`
	Content     string            `json:"content"`
	Attachments []json.RawMessage `json:"attachments"`
}

type threadInbox struct {
	bot   *Bot
	queue chan threadItem
	// notices carries the queue-full replies to run's notice sender.
	notices chan threadMessage
	now     func() time.Time

	// Owned by offer (the gateway's read loop).
	fullWarned time.Time

	// Owned by run.
	seen        map[string]bool
	seenOrder   []string
	windowStart time.Time
	windowCount int
	warned      bool
}

// threadItem is a queued owner message and the contest its thread belongs to.
type threadItem struct {
	m       threadMessage
	contest string
}

func newThreadInbox(b *Bot) *threadInbox {
	return &threadInbox{bot: b, queue: make(chan threadItem, threadQueue), notices: make(chan threadMessage, 1), now: time.Now, seen: map[string]bool{}}
}

// fromOwner reports whether m is the owner's own message in the bot's guild.
func (in *threadInbox) fromOwner(m *threadMessage) bool {
	b := in.bot
	return m.Author.ID == b.ownerID && !m.Author.Bot && m.WebhookID == "" && m.GuildID == b.guildID &&
		(m.Type == 0 || m.Type == 19) && snowflakeRE.MatchString(m.ID) && snowflakeRE.MatchString(m.ChannelID)
}

// offer queues a MESSAGE_CREATE event's message when it is the owner's in a contest thread and
// not a note. It never blocks the gateway's read loop for long: with the queue full the owner
// hears so, once per threadWindow.
func (in *threadInbox) offer(raw json.RawMessage) {
	var m threadMessage
	if json.Unmarshal(raw, &m) != nil || !in.fromOwner(&m) || strings.HasPrefix(strings.TrimSpace(m.Content), notePrefix) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var contest string
	err := in.bot.panel.db.QueryRowContext(ctx, "SELECT contest_id FROM contest_threads WHERE thread_id=? AND nonce<>?", m.ChannelID, threadClosing).Scan(&contest)
	if err != nil || !contestKey.MatchString(contest) {
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			log.Printf("discord contest thread message: thread lookup failed")
		}
		return
	}
	select {
	case in.queue <- threadItem{m, contest}:
	default:
		if now := in.now(); now.Sub(in.fullWarned) >= threadWindow {
			in.fullWarned = now
			select {
			case in.notices <- m:
			default:
			}
		}
	}
}

// run handles the queued messages one at a time until ctx ends, then tells the owner which
// queued messages were not sent.
func (in *threadInbox) run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-in.notices:
				in.say(context.WithoutCancel(ctx), m, queueFull)
			}
		}
	})
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case item := <-in.queue:
			in.handle(context.WithoutCancel(ctx), item.m, item.contest)
		}
	}
	in.drop(ctx)
}

// drop empties the queue at shutdown, answering each message not sent (best effort, within
// threadDropReplies in all) and logging how many there were.
func (in *threadInbox) drop(ctx context.Context) {
	reply, cancel := context.WithTimeout(context.WithoutCancel(ctx), threadDropReplies)
	defer cancel()
	n := 0
	for {
		select {
		case item := <-in.queue:
			if in.seen[item.m.ID] {
				continue
			}
			n++
			if reply.Err() == nil {
				in.say(reply, item.m, restarting)
			}
		default:
			if n > 0 {
				log.Printf("discord contest thread messages: %d not sent (shutting down)", n)
			}
			return
		}
	}
}

// handle sends one owner message to contest. A message already handled is left alone.
func (in *threadInbox) handle(ctx context.Context, m threadMessage, contest string) {
	b := in.bot
	if !in.first(m.ID) {
		return
	}
	text := strings.TrimSpace(m.Content)
	if text == "" && len(m.Attachments) == 0 {
		return
	}
	if !in.allow() {
		if !in.warned {
			in.warned = true
			in.say(ctx, m, rateLimited)
		}
		return
	}
	if len(m.Attachments) > 0 {
		in.say(ctx, m, attachmentsUnread)
	}
	if text == "" {
		return
	}
	if utf8.RuneCountInString(text) > maxThreadText {
		in.say(ctx, m, tooLong)
		return
	}
	in.react(ctx, m, "⏳", true)
	execCtx, cancel := context.WithTimeout(ctx, threadExecTimeout)
	result := b.execute(execCtx, shared.Command{RequestID: messageUUID(m.ID), ID: contest, Action: "answer", Text: text, By: "discord:" + m.Author.ID})
	cancel()
	if result.OK {
		in.react(ctx, m, "✅", true)
	} else {
		in.react(ctx, m, "❌", true)
		in.say(ctx, m, result.Message+" ("+result.Code+")")
	}
	in.react(ctx, m, "⏳", false)
}

// messageUUID is the command's request_id for a Discord message: the same message, delivered
// again after a resume or a restart, is the same request.
func messageUUID(messageID string) string { return pressUUID("discord-message:" + messageID) }

// first records id and reports whether it was new.
func (in *threadInbox) first(id string) bool {
	if in.seen[id] {
		return false
	}
	if len(in.seenOrder) == threadSeen {
		delete(in.seen, in.seenOrder[0])
		in.seenOrder = in.seenOrder[1:]
	}
	in.seen[id] = true
	in.seenOrder = append(in.seenOrder, id)
	return true
}

// allow counts a message against threadRate per threadWindow.
func (in *threadInbox) allow() bool {
	now := in.now()
	if now.Sub(in.windowStart) >= threadWindow {
		in.windowStart, in.windowCount, in.warned = now, 0, false
	}
	if in.windowCount >= threadRate {
		return false
	}
	in.windowCount++
	return true
}

// say replies to m in its thread, escaped and without mentions.
func (in *threadInbox) say(ctx context.Context, m threadMessage, text string) {
	body, err := json.Marshal(map[string]any{
		"content":           escapeMarkup.Replace(cut(text, 1900)),
		"allowed_mentions":  map[string]any{"parse": []string{}, "replied_user": false},
		"message_reference": map[string]any{"message_id": m.ID, "fail_if_not_exists": false},
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if err := in.bot.call(ctx, http.MethodPost, "/channels/"+m.ChannelID+"/messages", body, nil); err != nil {
		log.Printf("discord contest thread reply: %v", err)
	}
}

// react adds (or removes) the bot's emoji reaction on m.
func (in *threadInbox) react(ctx context.Context, m threadMessage, emoji string, add bool) {
	method := http.MethodPut
	if !add {
		method = http.MethodDelete
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	path := "/channels/" + m.ChannelID + "/messages/" + m.ID + "/reactions/" + url.PathEscape(emoji) + "/@me"
	if err := in.bot.call(ctx, method, path, nil, nil); err != nil {
		log.Printf("discord contest thread reaction: %v", err)
	}
}
