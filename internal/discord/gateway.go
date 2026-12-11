package discord

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// The contest bot's Discord gateway connection (docs/architecture.md '공모전 스레드에 쓰기'): with
// DISCORD_CONTEST_GATEWAY=1 it reads the messages in its guild so the owner can answer a contest
// by writing in its thread (thread_messages.go). It identifies with GUILDS, GUILD_MESSAGES and
// the privileged MESSAGE_CONTENT intent, keeps the heartbeat, resumes the session after a drop
// and reconnects with backoff. The log has state changes only: no message, no token.

const (
	gatewayEnv = "DISCORD_CONTEST_GATEWAY"
	// GUILDS | GUILD_MESSAGES | MESSAGE_CONTENT
	gatewayIntents = 1<<0 | 1<<9 | 1<<15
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
	bot   *Bot
	inbox *threadInbox
	// Waits before reconnecting: the first after a session that got READY or RESUMED, doubling
	// with each failure in a row up to the last.
	minBackoff, maxBackoff time.Duration

	url       string // from GET /gateway/bot, read once
	sessionID string // "" : identify on the next connection
	resumeURL string
	seq       atomic.Int64 // last dispatch sequence, -1 for none
}

// StartGateway connects the contest bot to the Discord gateway when DISCORD_CONTEST_GATEWAY=1:
// the owner's messages in a contest thread then reach that contest as `answer`. Call it after
// EnableCommands and KeepPanel. It returns a channel closed once the connection has stopped after
// ctx ended, or nil when the gateway is off.
func (b *Bot) StartGateway(ctx context.Context) <-chan struct{} {
	if b.app != &contestApp || strings.TrimSpace(os.Getenv(gatewayEnv)) != "1" {
		return nil
	}
	if b.execute == nil || b.panel == nil {
		log.Printf("discord contest gateway off: contest commands are off")
		return nil
	}
	b.threadInput = true
	g := newGateway(b)
	done := make(chan struct{})
	go func() {
		defer close(done)
		g.run(ctx)
	}()
	return done
}

func newGateway(b *Bot) *gateway {
	g := &gateway{bot: b, inbox: newThreadInbox(b), minBackoff: time.Second, maxBackoff: 2 * time.Minute}
	g.seq.Store(-1)
	return g
}

// run keeps a session until ctx ends or Discord refuses the settings.
func (g *gateway) run(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	wg.Go(func() { g.inbox.run(ctx) })
	backoff := g.minBackoff
	for {
		ready, err := g.session(ctx)
		if ctx.Err() != nil {
			log.Printf("discord contest gateway: stopped")
			return
		}
		var closed *wsCloseError
		if errors.As(err, &closed) {
			if reason, ok := gatewayStops[closed.code]; ok {
				log.Printf("discord contest gateway: stopped: %v (%s)", err, reason)
				return
			}
			if closed.code == 4007 || closed.code == 4009 { // invalid seq, session timed out
				g.forget()
			}
		}
		if ready {
			backoff = g.minBackoff
		}
		wait := backoff/2 + rand.N(backoff/2+1)
		log.Printf("discord contest gateway: disconnected: %v; reconnecting in %s", err, wait.Round(time.Millisecond))
		select {
		case <-ctx.Done():
			log.Printf("discord contest gateway: stopped")
			return
		case <-time.After(wait):
		}
		backoff = min(backoff*2, g.maxBackoff)
	}
}

// forget drops the session so the next connection identifies.
func (g *gateway) forget() {
	g.sessionID, g.resumeURL = "", ""
	g.seq.Store(-1)
}

// session runs one connection: hello, identify or resume, then events until it drops. ready
// reports whether Discord accepted the session (READY or RESUMED).
func (g *gateway) session(ctx context.Context) (ready bool, err error) {
	target, resuming := g.resumeURL, g.sessionID != "" && g.resumeURL != ""
	if !resuming {
		g.forget()
		if target, err = g.gatewayURL(ctx); err != nil {
			return false, err
		}
	}
	conn, err := dialWebSocket(ctx, target+"/?v=10&encoding=json")
	if err != nil {
		return false, err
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
		return false, err
	}
	var hello gatewayPayload
	var helloData struct {
		Interval int64 `json:"heartbeat_interval"`
	}
	if json.Unmarshal(raw, &hello) != nil || hello.Op != opHello || json.Unmarshal(hello.D, &helloData) != nil || helloData.Interval <= 0 {
		return false, errors.New("no hello")
	}
	interval := time.Duration(helloData.Interval) * time.Millisecond
	var acked atomic.Bool
	acked.Store(true)
	wg.Go(func() { g.heartbeat(conn, interval, &acked, beat, done) })

	if resuming {
		err = g.send(conn, opResume, map[string]any{"token": g.bot.token, "session_id": g.sessionID, "seq": g.seq.Load()})
	} else {
		err = g.send(conn, opIdentify, map[string]any{"token": g.bot.token, "intents": gatewayIntents,
			"properties": map[string]string{"os": "linux", "browser": "dashboard", "device": "dashboard"}})
	}
	if err != nil {
		return false, errors.New("send failed")
	}
	log.Printf("discord contest gateway: connected (resume %t)", resuming)
	for {
		// Discord answers every heartbeat, so a silent connection is a dead one.
		_ = conn.conn.SetReadDeadline(time.Now().Add(2*interval + 10*time.Second))
		raw, err := conn.readMessage(maxGatewayMessage)
		if err != nil {
			return ready, err
		}
		var p gatewayPayload
		if json.Unmarshal(raw, &p) != nil {
			return ready, errors.New("unreadable event")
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
					return ready, errors.New("unreadable READY")
				}
				g.sessionID, g.resumeURL, ready = r.SessionID, strings.TrimRight(r.ResumeURL, "/"), true
				log.Printf("discord contest gateway: ready")
			case "RESUMED":
				ready = true
				log.Printf("discord contest gateway: resumed")
			case "MESSAGE_CREATE":
				g.inbox.offer(p.D)
			}
		case opHeartbeat:
			select {
			case beat <- struct{}{}:
			default:
			}
		case opHeartbeatACK:
			acked.Store(true)
		case opReconnect:
			return ready, errors.New("reconnect requested")
		case opInvalidSession:
			var resumable bool
			_ = json.Unmarshal(p.D, &resumable)
			if !resumable {
				g.forget()
			}
			return ready, fmt.Errorf("invalid session (resumable %t)", resumable)
		}
	}
}

// heartbeat sends op 1 every interval (the first after a random part of it) and when Discord
// asks on beat. A beat whose ACK has not come by the next one closes the connection.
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
			timer.Reset(interval)
		}
		acked.Store(false)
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
