package main

import (
	"log"
	"net"
	"sync/atomic"
	"time"
)

// tailscaledUID is the account tailscaled, and so tailscale serve, runs as.
const tailscaledUID = 0

// serveListener accepts only the connections `tailscale serve` makes: a socket on this machine
// owned by uid (root, tailscaled). The server has no login: it trusts the Tailscale-User-Login
// header, which only tailscale serve sets from the caller's tailnet identity. Any other process
// that can reach the bind address (cloudflared and every other account on this machine, a tailnet
// device connecting to the port itself) could send that header, so its connection is closed
// before a byte of it is read.
type serveListener struct {
	net.Listener
	uid uint32
	// refusedAt is the Unix second of the last logged refusal: one line a minute at most.
	refusedAt atomic.Int64
}

func (l *serveListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if uid, ok := peerUID(conn); ok && uid == l.uid {
			return conn, nil
		}
		_ = conn.Close()
		now := time.Now().Unix()
		if last := l.refusedAt.Load(); now-last >= 60 && l.refusedAt.CompareAndSwap(last, now) {
			log.Printf("refused a connection that is not from tailscale serve")
		}
	}
}
