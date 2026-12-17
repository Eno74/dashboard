package discord

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// A minimal RFC 6455 client for the Discord gateway: one text message at a time, no extensions
// (Discord's json encoding without compression), pings answered, close codes reported.

const (
	wsContinuation = 0x0
	wsText         = 0x1
	wsClose        = 0x8
	wsPing         = 0x9
	wsPong         = 0xA

	wsGUID         = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	wsDialTimeout  = 15 * time.Second
	wsWriteTimeout = 10 * time.Second
)

// wsCloseError is the peer's close frame; code 1005 when it carried none.
type wsCloseError struct{ code int }

func (e *wsCloseError) Error() string { return fmt.Sprintf("close %d", e.code) }

type wsConn struct {
	conn      net.Conn
	br        *bufio.Reader
	wmu       sync.Mutex
	closeOnce sync.Once
}

// dialWebSocket opens rawURL (ws or wss) and completes the opening handshake.
func dialWebSocket(ctx context.Context, rawURL string) (*wsConn, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, errors.New("websocket: bad url")
	}
	host := u.Host
	if u.Port() == "" {
		if u.Scheme == "wss" {
			host = net.JoinHostPort(u.Hostname(), "443")
		} else {
			host = net.JoinHostPort(u.Hostname(), "80")
		}
	}
	dialer := &net.Dialer{Timeout: wsDialTimeout}
	var conn net.Conn
	switch u.Scheme {
	case "wss":
		td := &tls.Dialer{NetDialer: dialer, Config: &tls.Config{ServerName: u.Hostname(), MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}}}
		conn, err = td.DialContext(ctx, "tcp", host)
	case "ws":
		conn, err = dialer.DialContext(ctx, "tcp", host)
	default:
		return nil, errors.New("websocket: bad scheme")
	}
	if err != nil {
		return nil, errors.New("websocket: unreachable")
	}
	// Shutdown during the handshake closes the connection instead of waiting out its deadline.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	c, err := handshake(ctx, conn, u)
	if !stop() && err == nil {
		err = ctx.Err()
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return c, nil
}

func handshake(ctx context.Context, conn net.Conn, u *url.URL) (*wsConn, error) {
	deadline := time.Now().Add(wsDialTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	var nonce [16]byte
	_, _ = rand.Read(nonce[:])
	key := base64.StdEncoding.EncodeToString(nonce[:])
	reqURL := *u
	reqURL.Scheme = map[string]string{"ws": "http", "wss": "https"}[u.Scheme]
	req, err := http.NewRequest(http.MethodGet, reqURL.String(), nil)
	if err != nil {
		return nil, errors.New("websocket: bad url")
	}
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Sec-WebSocket-Key", key)
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("User-Agent", "DiscordBot (https://github.com/Eno74/dashboard, 1)")
	if err := req.Write(conn); err != nil {
		return nil, errors.New("websocket: handshake failed")
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		return nil, errors.New("websocket: handshake failed")
	}
	resp.Body.Close()
	sum := sha1.Sum([]byte(key + wsGUID))
	if resp.StatusCode != http.StatusSwitchingProtocols ||
		!strings.EqualFold(resp.Header.Get("Upgrade"), "websocket") ||
		!headerHasToken(resp.Header.Get("Connection"), "upgrade") ||
		resp.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(sum[:]) ||
		resp.Header.Get("Sec-WebSocket-Extensions") != "" {
		return nil, fmt.Errorf("websocket: handshake status %d", resp.StatusCode)
	}
	_ = conn.SetDeadline(time.Time{})
	return &wsConn{conn: conn, br: br}, nil
}

func headerHasToken(v, token string) bool {
	for part := range strings.SplitSeq(v, ",") {
		if strings.EqualFold(strings.TrimSpace(part), token) {
			return true
		}
	}
	return false
}

// readMessage returns the next text message, at most limit bytes. It answers pings, skips pongs
// and returns a *wsCloseError when the peer closes.
func (c *wsConn) readMessage(limit int) ([]byte, error) {
	var msg []byte
	inMessage := false
	for {
		var head [2]byte
		if _, err := io.ReadFull(c.br, head[:]); err != nil {
			return nil, err
		}
		fin, op := head[0]&0x80 != 0, head[0]&0x0F
		if head[0]&0x70 != 0 || head[1]&0x80 != 0 {
			return nil, errors.New("websocket: bad frame")
		}
		n := uint64(head[1] & 0x7F)
		switch n {
		case 126:
			var ext [2]byte
			if _, err := io.ReadFull(c.br, ext[:]); err != nil {
				return nil, err
			}
			n = uint64(binary.BigEndian.Uint16(ext[:]))
		case 127:
			var ext [8]byte
			if _, err := io.ReadFull(c.br, ext[:]); err != nil {
				return nil, err
			}
			n = binary.BigEndian.Uint64(ext[:])
		}
		if op >= wsClose {
			if !fin || n > 125 {
				return nil, errors.New("websocket: bad control frame")
			}
			payload := make([]byte, n)
			if _, err := io.ReadFull(c.br, payload); err != nil {
				return nil, err
			}
			switch op {
			case wsPing:
				if err := c.write(wsPong, payload); err != nil {
					return nil, err
				}
			case wsClose:
				code := 1005
				if len(payload) >= 2 {
					code = int(binary.BigEndian.Uint16(payload[:2]))
				}
				return nil, &wsCloseError{code: code}
			case wsPong:
			default:
				return nil, errors.New("websocket: bad control frame")
			}
			continue
		}
		switch {
		case op == wsText && !inMessage:
			inMessage = true
		case op == wsContinuation && inMessage:
		default:
			return nil, errors.New("websocket: unexpected frame")
		}
		if n > uint64(limit-len(msg)) {
			return nil, errors.New("websocket: message too large")
		}
		start := len(msg)
		msg = append(msg, make([]byte, n)...)
		if _, err := io.ReadFull(c.br, msg[start:]); err != nil {
			return nil, err
		}
		if fin {
			return msg, nil
		}
	}
}

// write sends one masked frame.
func (c *wsConn) write(op byte, payload []byte) error {
	frame := make([]byte, 0, 14+len(payload))
	frame = append(frame, 0x80|op)
	switch n := len(payload); {
	case n <= 125:
		frame = append(frame, 0x80|byte(n))
	case n <= 0xFFFF:
		frame = append(frame, 0x80|126)
		frame = binary.BigEndian.AppendUint16(frame, uint16(n))
	default:
		frame = append(frame, 0x80|127)
		frame = binary.BigEndian.AppendUint64(frame, uint64(n))
	}
	var mask [4]byte
	_, _ = rand.Read(mask[:])
	frame = append(frame, mask[:]...)
	start := len(frame)
	frame = append(frame, payload...)
	for i := range payload {
		frame[start+i] ^= mask[i%4]
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
	_, err := c.conn.Write(frame)
	return err
}

func (c *wsConn) writeText(payload []byte) error { return c.write(wsText, payload) }

// close sends a close frame with code (best effort) and closes the connection. Later calls do
// nothing.
func (c *wsConn) close(code int) {
	c.closeOnce.Do(func() {
		_ = c.write(wsClose, binary.BigEndian.AppendUint16(nil, uint16(code)))
		c.conn.Close()
	})
}
