package discord

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// A bot's Discord gateway connection (docs/architecture.md '디스코드 봇'). Each bot gets its
// interactions (slash commands, button presses) on it, which need no intent, and answers them
// through the REST API (interactions.go). With DISCORD_CONTEST_GATEWAY=1 the contest bot also
// identifies with GUILDS, GUILD_MESSAGES and the privileged MESSAGE_CONTENT intent and reads the
// messages in its guild, so the owner can answer a contest by writing in its thread
// (thread_messages.go, '공모전 스레드에 쓰기'). The connection keeps the heartbeat, resumes the
// session after a drop and reconnects with backoff. The log has state changes only: no message,
// no token.

const (
	gatewayEnv = "DISCORD_CONTEST_GATEWAY"
	// GUILDS | GUILD_MESSAGES | MESSAGE_CONTENT
	threadIntents = 1<<0 | 1<<9 | 1<<15
	// maxInteractions is how many interactions a bot answers at once; more are dropped.
	maxInteractions = 8
	// maxGatewayMessage bounds one gateway event; a personal guild's GUILD_CREATE is far smaller.
	maxGatewayMessage = 8 << 20
	gatewayHelloWait  = 20 * time.Second

	opDispatch       = 0
	opHeartbeat      = 1
	opIdentify       = 2
	opResume         = 6
	opReconnect      = 7
	opInvalidSession = 9
	opHello          = 10
	opHeartbeatACK   = 11
)

// gatewayStops are the close codes after which reconnecting cannot help: the settings or the
// Developer Portal need the owner.
var gatewayStops = map[int]string{
	4004: "authentication failed",
	4010: "invalid shard",
	4011: "sharding required",
	4012: "invalid API version",
	4013: "invalid intents",
	4014: "disallowed intents: turn on MESSAGE CONTENT INTENT",
}

type gatewayPayload struct {
	Op int             `json:"op"`
	D  json.RawMessage `json:"d"`
	S  *int64          `json:"s"`
	T  string          `json:"t"`
}

type gateway struct {
	bot          *Bot
	name         string        // in log lines
	inbox        *threadInbox  // nil: the bot does not read thread messages
	interactions *interactions // nil: interactions are ignored
	slots        chan struct{} // one per interaction being answered
	work         sync.WaitGroup
	// Waits before reconnecting: minBackoff after a session that stayed up stableAfter, doubling
	// with each failure in a row up to maxBackoff. After a non-resumable invalid session the wait
	// is between invalidMin and invalidMax instead, as Discord asks.
	minBackoff, maxBackoff time.Duration
	stableAfter            time.Duration
	invalidMin, invalidMax time.Duration
	// identifyLimit bounds new sessions per 24 hours, under Discord's 1000 a day.
	identifyLimit int
	identifies    []time.Time // when each new session in the last 24 hours identified

	url       string // from GET /gateway/bot, read once
	sessionID string // "" : identify on the next connection
	resumeURL string
	seq       atomic.Int64 // last dispatch sequence, -1 for none
}

var (
	errInvalidSession = errors.New("invalid session")
	errIdentifyLimit  = errors.New("identify limit")
)

// StartGateway connects the bot to the Discord gateway, where it gets its commands and button
// presses and answers them with answers. With DISCORD_CONTEST_GATEWAY=1 the contest bot also
// reads its guild's messages: the owner's messages in a contest thread then reach that contest
// as `answer`. Call it after EnableCommands and KeepPanel. It returns a channel closed once the
// connection has stopped after ctx ended.
func (b *Bot) StartGateway(ctx context.Context, answers Answers) <-chan struct{} {
	if b.app == &contestApp && strings.TrimSpace(os.Getenv(gatewayEnv)) == "1" {
		if b.threadInput = b.execute != nil && b.panel != nil; !b.threadInput {
			log.Printf("discord contest thread messages off: contest commands are off")
		}
	}
	g := newGateway(b, newInteractions(answers))
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := b.receiveOnGateway(ctx); err != nil {
			log.Printf("%s: Interactions Endpoint URL not removed (%v): clear it in the Developer Portal, or commands and buttons stay unanswered", g.name, err)
		}
		g.run(ctx)
	}()
	return done
}

// receiveOnGateway removes the application's Interactions Endpoint URL: while one is set Discord
// posts the interactions there (the dashboard's former public address) instead of sending them
// on the gateway.
func (b *Bot) receiveOnGateway(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	return b.call(ctx, http.MethodPatch, "/applications/@me", []byte(`{"interactions_endpoint_url":null}`), nil)
}

// newGateway is b's connection; it reads thread messages when b.threadInput is set and answers
// interactions with i (nil: none).
func newGateway(b *Bot, i *interactions) *gateway {
	g := &gateway{bot: b, interactions: i, slots: make(chan struct{}, maxInteractions), minBackoff: time.Second, maxBackoff: 2 * time.Minute,
		stableAfter: time.Minute, invalidMin: time.Second, invalidMax: 5 * time.Second, identifyLimit: 900}
	if b != nil {
		g.name = b.app.name + " gateway"
		if b.threadInput {
			g.inbox = newThreadInbox(b)
		}
	}
	g.seq.Store(-1)
	return g
}

// intents are the events the bot identifies for: interactions need none.
func (g *gateway) intents() int {
	if g.inbox != nil {
		return threadIntents
	}
	return 0
}

// run keeps a session until ctx ends or Discord refuses the settings.
func (g *gateway) run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	defer g.work.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if g.inbox != nil {
		wg.Go(func() { g.inbox.run(ctx) })
	}
	backoff := g.minBackoff
	for {
		readyAt, err := g.session(ctx)
		if ctx.Err() != nil {
			log.Printf("%s: stopped", g.name)
			return
		}
		if errors.Is(err, errIdentifyLimit) {
			log.Printf("%s: stopped: %d new sessions in 24 hours; restart the server to try again", g.name, g.identifyLimit)
			return
		}
		var closed *wsCloseError
		if errors.As(err, &closed) {
			if reason, ok := gatewayStops[closed.code]; ok {
				log.Printf("%s: stopped: %v (%s)", g.name, err, reason)
				return
			}
			if closed.code == 4007 || closed.code == 4009 { // invalid seq, session timed out
				g.forget()
			}
		}
		var wait time.Duration
		wait, backoff = g.nextWait(backoff, readyAt, time.Now(), err)
		log.Printf("%s: disconnected: %v; reconnecting in %s", g.name, err, wait.Round(time.Millisecond))
		select {
		case <-ctx.Done():
			log.Printf("%s: stopped", g.name)
			return
		case <-time.After(wait):
		}
	}
}

// nextWait is how long to wait before the next connection after one that ended with err, and
// the backoff after that. A session counts as good only once it stayed up stableAfter, so a
// connection that is accepted and then drops at once keeps backing off.
func (g *gateway) nextWait(backoff time.Duration, readyAt, now time.Time, err error) (wait, next time.Duration) {
	if !readyAt.IsZero() && now.Sub(readyAt) >= g.stableAfter {
		backoff = g.minBackoff
	}
	wait = backoff/2 + rand.N(backoff/2+1)
	if errors.Is(err, errInvalidSession) {
		wait = g.invalidMin + rand.N(g.invalidMax-g.invalidMin+1)
	}
	return wait, min(backoff*2, g.maxBackoff)
}

// identifyAllowed drops identifies older than 24 hours and reports whether another fits.
func (g *gateway) identifyAllowed(now time.Time) bool {
	kept := g.identifies[:0]
	for _, at := range g.identifies {
		if now.Sub(at) < 24*time.Hour {
			kept = append(kept, at)
		}
	}
	g.identifies = kept
	return len(kept) < g.identifyLimit
}

// forget drops the session so the next connection identifies.
func (g *gateway) forget() {
	g.sessionID, g.resumeURL = "", ""
	g.seq.Store(-1)
}

// session runs one connection: hello, identify or resume, then events until it drops. readyAt
// is when Discord accepted the session (READY or RESUMED), zero if it did not.
func (g *gateway) session(ctx context.Context) (readyAt time.Time, err error) {
	target, resuming := g.resumeURL, g.sessionID != "" && g.resumeURL != ""
	if !resuming {
		g.forget()
		if !g.identifyAllowed(time.Now()) {
			return readyAt, errIdentifyLimit
		}
		if target, err = g.gatewayURL(ctx); err != nil {
			return readyAt, err
		}
	}
	conn, err := dialWebSocket(ctx, target+"/?v=10&encoding=json")
	if err != nil {
		return readyAt, err
	}
	// 1000 on shutdown ends the session; 4000 on a drop keeps it resumable.
	stop := context.AfterFunc(ctx, func() { conn.close(1000) })
	defer stop()
	beat := make(chan struct{}, 1)
	done := make(chan struct{})
	var wg sync.WaitGroup
	defer func() { close(done); wg.Wait() }()
	defer conn.close(4000)

	_ = conn.conn.SetReadDeadline(time.Now().Add(gatewayHelloWait))
	raw, err := conn.readMessage(maxGatewayMessage)
	if err != nil {
		return readyAt, err
	}
	var hello gatewayPayload
	var helloData struct {
		Interval int64 `json:"heartbeat_interval"`
	}
	if json.Unmarshal(raw, &hello) != nil || hello.Op != opHello || json.Unmarshal(hello.D, &helloData) != nil || helloData.Interval <= 0 {
		return readyAt, errors.New("no hello")
	}
	interval := time.Duration(helloData.Interval) * time.Millisecond
	var acked atomic.Bool
	acked.Store(true)
	wg.Go(func() { g.heartbeat(conn, interval, &acked, beat, done) })

	if resuming {
		err = g.send(conn, opResume, map[string]any{"token": g.bot.token, "session_id": g.sessionID, "seq": g.seq.Load()})
	} else {
		g.identifies = append(g.identifies, time.Now())
		err = g.send(conn, opIdentify, map[string]any{"token": g.bot.token, "intents": g.intents(),
			"properties": map[string]string{"os": "linux", "browser": "dashboard", "device": "dashboard"}})
	}
	if err != nil {
		return readyAt, errors.New("send failed")
	}
	log.Printf("%s: connected (resume %t)", g.name, resuming)
	for {
		// Discord answers every heartbeat, so a silent connection is a dead one.
		_ = conn.conn.SetReadDeadline(time.Now().Add(2*interval + 10*time.Second))
		raw, err := conn.readMessage(maxGatewayMessage)
		if err != nil {
			return readyAt, err
		}
		var p gatewayPayload
		if json.Unmarshal(raw, &p) != nil {
			return readyAt, errors.New("unreadable event")
		}
		if p.S != nil {
			g.seq.Store(*p.S)
		}
		switch p.Op {
		case opDispatch:
			switch p.T {
			case "READY":
				var r struct {
					SessionID string `json:"session_id"`
					ResumeURL string `json:"resume_gateway_url"`
				}
				if json.Unmarshal(p.D, &r) != nil || r.SessionID == "" || len(r.SessionID) > 128 || !g.validURL(r.ResumeURL) {
					return readyAt, errors.New("unreadable READY")
				}
				g.sessionID, g.resumeURL, readyAt = r.SessionID, strings.TrimRight(r.ResumeURL, "/"), time.Now()
				log.Printf("%s: ready", g.name)
			case "RESUMED":
				readyAt = time.Now()
				log.Printf("%s: resumed", g.name)
			case "MESSAGE_CREATE":
				if g.inbox != nil {
					g.inbox.offer(p.D)
				}
			case "INTERACTION_CREATE":
				g.interact(ctx, p.D)
			}
		case opHeartbeat:
			select {
			case beat <- struct{}{}:
			default:
			}
		case opHeartbeatACK:
			acked.Store(true)
		case opReconnect:
			return readyAt, errors.New("reconnect requested")
		case opInvalidSession:
			var resumable bool
			_ = json.Unmarshal(p.D, &resumable)
			if !resumable {
				g.forget()
				return readyAt, errInvalidSession
			}
			return readyAt, errors.New("invalid session (resumable)")
		}
	}
}

// interact answers an interaction off the read loop: an answer may wait on the REST API, and
// Discord wants it within 3 seconds.
func (g *gateway) interact(ctx context.Context, raw json.RawMessage) {
	if g.interactions == nil {
		return
	}
	select {
	case g.slots <- struct{}{}:
	default:
		log.Printf("%s: interaction dropped: %d are being answered", g.name, maxInteractions)
		return
	}
	g.work.Go(func() {
		defer func() { <-g.slots }()
		g.bot.interact(ctx, raw, g.interactions)
	})
}

// heartbeat sends op 1 every interval (the first after a random part of it) and when Discord
// asks on beat. A periodic beat whose ACK has not come by the next one closes the connection; a
// beat Discord asked for does not take part, so its ACK cannot race the periodic check.
func (g *gateway) heartbeat(conn *wsConn, interval time.Duration, acked *atomic.Bool, beat, done <-chan struct{}) {
	timer := time.NewTimer(rand.N(interval))
	defer timer.Stop()
	for {
		select {
		case <-done:
			return
		case <-beat:
		case <-timer.C:
			if !acked.Load() {
				conn.close(4000)
				return
			}
			acked.Store(false)
			timer.Reset(interval)
		}
		var seq any
		if s := g.seq.Load(); s >= 0 {
			seq = s
		}
		if g.send(conn, opHeartbeat, seq) != nil {
			conn.close(4000)
			return
		}
	}
}

func (g *gateway) send(conn *wsConn, op int, d any) error {
	body, err := json.Marshal(map[string]any{"op": op, "d": d})
	if err != nil {
		return err
	}
	return conn.writeText(body)
}

// gatewayURL reads the gateway address from GET /gateway/bot once.
func (g *gateway) gatewayURL(ctx context.Context) (string, error) {
	if g.url != "" {
		return g.url, nil
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var answer struct {
		URL string `json:"url"`
	}
	if err := g.bot.call(ctx, http.MethodGet, "/gateway/bot", nil, &answer); err != nil {
		return "", err
	}
	if !g.validURL(answer.URL) {
		return "", errors.New("unreadable gateway url")
	}
	g.url = strings.TrimRight(answer.URL, "/")
	return g.url, nil
}

// validURL accepts a wss gateway address; ws only when the API itself is plain http (tests).
func (g *gateway) validURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return false
	}
	return u.Scheme == "wss" || (u.Scheme == "ws" && strings.HasPrefix(g.bot.baseURL, "http://"))
}
