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

// peerState is what peerUID found at the other end of a connection.
type peerState int

const (
	// peerElsewhere: no socket on this machine has the connection's pair; the peer is another machine.
	peerElsewhere peerState = iota
	// peerClosed: the peer's socket is on this machine but its process already closed it. tailscale
	// serve does this when the browser cancels a request while serve is still connecting for it.
	peerClosed
	// peerOpen: an established socket a process holds; its uid is known.
	peerOpen
)

func (l *serveListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		uid, state := peerUID(conn)
		if state == peerOpen && uid == l.uid {
			return conn, nil
		}
		_ = conn.Close()
		// A peer that gave up before the connection was accepted sends nothing; only strangers are worth a line.
		if state == peerClosed {
			continue
		}
		now := time.Now().Unix()
		if last := l.refusedAt.Load(); now-last >= 60 && l.refusedAt.CompareAndSwap(last, now) {
			if state == peerOpen {
				log.Printf("refused a connection from uid %d on this machine: not tailscale serve", uid)
			} else {
				log.Printf("refused a connection that is not from this machine: not tailscale serve")
			}
		}
	}
}
