package discord

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dashboard/internal/shared"
)

// fakeGateway accepts websocket connections on GET / and hands each to the test.
type fakeGateway struct {
	t     *testing.T
	conns chan *gatewayPeer
	// callbacks are the interaction answers the bot posted: "path body".
	callbacks chan string
}

// gatewayPeer is the server side of one connection.
type gatewayPeer struct {
	t    *testing.T
	conn net.Conn
	br   *bufio.Reader
}

func (f *fakeGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("v") != "10" || r.URL.Query().Get("encoding") != "json" || r.Header.Get("Sec-WebSocket-Version") != "13" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + wsGUID))
	conn, rw, err := w.(http.Hijacker).Hijack()
	if err != nil {
		f.t.Error(err)
		return
	}
	fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", base64.StdEncoding.EncodeToString(sum[:]))
	rw.Flush()
	f.conns <- &gatewayPeer{t: f.t, conn: conn, br: rw.Reader}
}

// startGateway serves the REST API and the gateway on one test server and runs a gateway for a
// contest bot against it, with short waits; setup (nil: none) changes it before it runs. stop
// ends the run and waits for it.
func startGateway(t *testing.T, result func(shared.Command) shared.CommandResult, setup func(*gateway)) (fg *fakeGateway, commands chan shared.Command, done chan struct{}, stop func()) {
	t.Helper()
	f := &threadAPI{}
	fg = &fakeGateway{t: t, conns: make(chan *gatewayPeer, 4), callbacks: make(chan string, 4)}
	mux := f.mux()
	mux.Handle("GET /{$}", fg)
	mux.HandleFunc("POST /interactions/{id}/{token}/callback", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		fg.callbacks <- r.URL.EscapedPath() + " " + string(body)
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	f.gatewayURL = "ws" + strings.TrimPrefix(srv.URL, "http")
	b, commands := threadBot(t, srv.URL, result)
	b.threadInput = true
	g := newGateway(b, newInteractions(Answers{Contest: func(id string) string { return "contest:" + id }}))
	g.minBackoff, g.maxBackoff = time.Millisecond, 4*time.Millisecond
	g.invalidMin, g.invalidMax = time.Millisecond, 2*time.Millisecond
	if setup != nil {
		setup(g)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done = make(chan struct{})
	go func() { defer close(done); g.run(ctx) }()
	stop = func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("gateway did not stop")
		}
		srv.Close()
	}
	t.Cleanup(stop)
	return fg, commands, done, stop
}

func (f *fakeGateway) next() *gatewayPeer {
	f.t.Helper()
	select {
	case p := <-f.conns:
		return p
	case <-time.After(5 * time.Second):
		f.t.Fatal("no connection")
		return nil
	}
}

func (p *gatewayPeer) frame(op byte, payload []byte) {
	p.t.Helper()
	head := []byte{0x80 | op}
	switch n := len(payload); {
	case n <= 125:
		head = append(head, byte(n))
	case n <= 0xFFFF:
		head = binary.BigEndian.AppendUint16(append(head, 126), uint16(n))
	default:
		head = binary.BigEndian.AppendUint64(append(head, 127), uint64(n))
	}
	if _, err := p.conn.Write(append(head, payload...)); err != nil {
		p.t.Fatal(err)
	}
}

func (p *gatewayPeer) send(op int, t string, s int64, d any) {
	p.t.Helper()
	m := map[string]any{"op": op, "d": d}
	if t != "" {
		m["t"], m["s"] = t, s
	}
	raw, _ := json.Marshal(m)
	p.frame(wsText, raw)
}

func (p *gatewayPeer) closeWith(code int) {
	p.frame(wsClose, binary.BigEndian.AppendUint16(nil, uint16(code)))
	p.conn.Close()
}

// recv reads the client's next frame, which must be masked.
func (p *gatewayPeer) recv() (byte, []byte) {
	p.t.Helper()
	_ = p.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var head [2]byte
	if _, err := io.ReadFull(p.br, head[:]); err != nil {
		p.t.Fatal(err)
	}
	if head[1]&0x80 == 0 {
		p.t.Fatal("client frame not masked")
	}
	n := int(head[1] & 0x7F)
	if n == 126 {
		var ext [2]byte
		io.ReadFull(p.br, ext[:])
		n = int(binary.BigEndian.Uint16(ext[:]))
	}
	var mask [4]byte
	io.ReadFull(p.br, mask[:])
	payload := make([]byte, n)
	if _, err := io.ReadFull(p.br, payload); err != nil {
		p.t.Fatal(err)
	}
	for i := range payload {
		payload[i] ^= mask[i%4]
	}
	return head[0] & 0x0F, payload
}

type clientPayload struct {
	Op int `json:"op"`
	D  struct {
		Token     string `json:"token"`
		Intents   int    `json:"intents"`
		SessionID string `json:"session_id"`
		Seq       int64  `json:"seq"`
	} `json:"-"`
	Raw json.RawMessage `json:"-"`
}

// expect reads client payloads, skipping heartbeats, until one with op.
func (p *gatewayPeer) expect(op int) clientPayload {
	p.t.Helper()
	for {
		kind, raw := p.recv()
		if kind != wsText {
			p.t.Fatalf("frame %d, want text", kind)
		}
		var c clientPayload
		var wire struct{ D json.RawMessage }
		if err := json.Unmarshal(raw, &c); err != nil || json.Unmarshal(raw, &wire) != nil {
			p.t.Fatalf("unreadable payload %s", raw)
		}
		_ = json.Unmarshal(wire.D, &c.D) // a heartbeat's d is a number or null
		c.Raw = raw
		if c.Op == op {
			return c
		}
		if c.Op != opHeartbeat {
			p.t.Fatalf("op %d, want %d", c.Op, op)
		}
	}
}

func (p *gatewayPeer) hello(intervalMS int) {
	p.send(opHello, "", 0, map[string]int{"heartbeat_interval": intervalMS})
}

func readyEvent(p *gatewayPeer, s int64, session string) {
	p.send(opDispatch, "READY", s, map[string]any{"session_id": session, "resume_gateway_url": "ws://" + p.conn.LocalAddr().String()})
}

func gatewayMessage(id string) map[string]any {
	var m map[string]any
	_ = json.Unmarshal(ownerMessage(id, "답 "+id, nil), &m)
	return m
}

func nextCommand(t *testing.T, commands chan shared.Command) shared.Command {
	t.Helper()
	select {
	case c := <-commands:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("no command")
		return shared.Command{}
	}
}

func TestGatewayResumeAndReconnect(t *testing.T) {
	fg, commands, done, _ := startGateway(t, okResult, nil)

	// First connection identifies with the three intents and gets a session.
	p := fg.next()
	p.hello(45000)
	id := p.expect(opIdentify)
	if id.D.Token != testSettings[&contestApp].token || id.D.Intents != threadIntents {
		t.Fatalf("identify %s", id.Raw)
	}
	readyEvent(p, 1, "session-1")
	p.send(opDispatch, "MESSAGE_CREATE", 2, gatewayMessage("5001"))
	if c := nextCommand(t, commands); c.RequestID != messageUUID("5001") || c.Text != "답 5001" {
		t.Fatalf("command %+v", c)
	}

	// Discord asks for a reconnect: the next connection resumes from the last sequence, and the
	// redelivered message does not run again.
	p.send(opReconnect, "", 0, nil)
	p = fg.next()
	p.hello(45000)
	resume := p.expect(opResume)
	if resume.D.SessionID != "session-1" || resume.D.Seq != 2 || resume.D.Token != testSettings[&contestApp].token {
		t.Fatalf("resume %s", resume.Raw)
	}
	p.send(opDispatch, "RESUMED", 3, nil)
	p.send(opDispatch, "MESSAGE_CREATE", 2, gatewayMessage("5001"))
	p.send(opDispatch, "MESSAGE_CREATE", 4, gatewayMessage("5002"))
	if c := nextCommand(t, commands); c.RequestID != messageUUID("5002") {
		t.Fatalf("redelivered message ran again: %+v", c)
	}

	// A dropped connection resumes too.
	p.conn.Close()
	p = fg.next()
	p.hello(45000)
	if resume := p.expect(opResume); resume.D.Seq != 4 {
		t.Fatalf("resume after drop %s", resume.Raw)
	}

	// An unresumable invalid session identifies again.
	p.send(opInvalidSession, "", 0, false)
	p = fg.next()
	p.hello(45000)
	p.expect(opIdentify)
	readyEvent(p, 1, "session-2")

	// A timed-out session (4009) identifies again as well.
	p.closeWith(4009)
	p = fg.next()
	p.hello(45000)
	p.expect(opIdentify)

	// Disallowed intents (the portal switch is off) stop the gateway for good.
	p.closeWith(4014)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("gateway kept running after 4014")
	}
	select {
	case <-fg.conns:
		t.Fatal("reconnected after 4014")
	default:
	}
}

func TestGatewayHeartbeat(t *testing.T) {
	fg, _, done, stop := startGateway(t, okResult, nil)

	// Without ACKs the connection is a zombie: the client closes it and resumes.
	p := fg.next()
	p.hello(40)
	p.expect(opIdentify)
	readyEvent(p, 7, "session-1")
	beat := p.expect(opHeartbeat)
	if string(beat.Raw) != `{"d":7,"op":1}` {
		t.Fatalf("heartbeat %s", beat.Raw)
	}
	p = fg.next()
	p.hello(40)
	p.expect(opResume)

	// With ACKs it keeps going; Discord's own heartbeat request is answered at once.
	p.send(opDispatch, "RESUMED", 8, nil)
	for range 3 {
		p.expect(opHeartbeat)
		p.send(opHeartbeatACK, "", 0, nil)
	}
	p.send(opHeartbeat, "", 0, nil)
	p.expect(opHeartbeat)
	p.send(opHeartbeatACK, "", 0, nil)

	// Shutdown closes with 1000.
	go stop()
	for {
		kind, payload := p.recv()
		if kind == wsClose {
			if code := binary.BigEndian.Uint16(payload); code != 1000 {
				t.Fatalf("close code %d", code)
			}
			break
		}
	}
	<-done
}

// A command arrives on the gateway and is answered through its interaction's callback; an
// interaction the bot does not answer gets none. A bot that reads no thread messages identifies
// without intents.
func TestGatewayInteractions(t *testing.T) {
	fg, _, _, _ := startGateway(t, okResult, func(g *gateway) { g.inbox = nil })
	p := fg.next()
	p.hello(45000)
	if id := p.expect(opIdentify); id.D.Intents != 0 {
		t.Fatalf("identify %s", id.Raw)
	}
	readyEvent(p, 1, "session-1")
	event := func(body, token string) map[string]any {
		var in map[string]any
		if err := json.Unmarshal([]byte(body), &in); err != nil {
			t.Fatal(err)
		}
		in["token"] = token
		return in
	}
	p.send(opDispatch, "INTERACTION_CREATE", 2, event(`{"type":1,"id":"7"}`, "ping-token"))
	command := event(commandBody("contest", testOwner, ""), "to/ken")
	p.send(opDispatch, "INTERACTION_CREATE", 3, command)
	select {
	case got := <-fg.callbacks:
		path, body, _ := strings.Cut(got, " ")
		var answer response
		if err := json.Unmarshal([]byte(body), &answer); err != nil || path != "/interactions/"+command["id"].(string)+"/to%2Fken/callback" ||
			answer.Type != responseMessage || answer.Data.Content != "contest:" {
			t.Fatalf("callback %s", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no callback")
	}
}

func TestGatewayWaits(t *testing.T) {
	g := newGateway(nil, nil)
	now := testNow
	within := func(name string, wait, lo, hi time.Duration) {
		t.Helper()
		if wait < lo || wait > hi {
			t.Errorf("%s: wait %s, want %s..%s", name, wait, lo, hi)
		}
	}
	dropped := errors.New("EOF")

	wait, next := g.nextWait(8*time.Second, time.Time{}, now, dropped)
	within("never ready", wait, 4*time.Second, 8*time.Second)
	if next != 16*time.Second {
		t.Errorf("never ready: next %s", next)
	}
	// Accepted but dropped within a minute: still backing off.
	wait, next = g.nextWait(8*time.Second, now.Add(-30*time.Second), now, dropped)
	within("short session", wait, 4*time.Second, 8*time.Second)
	if next != 16*time.Second {
		t.Errorf("short session: next %s", next)
	}
	// Up for a minute: back to the first wait.
	wait, next = g.nextWait(8*time.Second, now.Add(-time.Minute), now, dropped)
	within("stable session", wait, 500*time.Millisecond, time.Second)
	if next != 2*time.Second {
		t.Errorf("stable session: next %s", next)
	}
	if _, next = g.nextWait(2*time.Minute, time.Time{}, now, dropped); next != 2*time.Minute {
		t.Errorf("cap: next %s", next)
	}
	// A non-resumable invalid session waits 1-5 seconds whatever the backoff.
	for range 20 {
		wait, _ = g.nextWait(time.Second, time.Time{}, now, errInvalidSession)
		within("invalid session", wait, time.Second, 5*time.Second)
	}

	// Identifies older than a day no longer count.
	g.identifyLimit = 2
	g.identifies = []time.Time{now.Add(-25 * time.Hour), now.Add(-time.Hour)}
	if !g.identifyAllowed(now) || len(g.identifies) != 1 {
		t.Fatalf("identifies %v", g.identifies)
	}
	g.identifies = append(g.identifies, now)
	if g.identifyAllowed(now) {
		t.Fatal("identify allowed past the limit")
	}
}

func TestGatewayIdentifyLimit(t *testing.T) {
	fg, _, done, _ := startGateway(t, okResult, func(g *gateway) { g.identifyLimit = 2 })
	for range 2 {
		p := fg.next()
		p.hello(45000)
		p.expect(opIdentify)
		p.send(opInvalidSession, "", 0, false)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("gateway kept identifying past the limit")
	}
	select {
	case <-fg.conns:
		t.Fatal("connected past the identify limit")
	default:
	}
}
