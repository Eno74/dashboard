package main

import (
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"
)

// serveOn serves 204 on a loopback port to connections from sockets owned by uid, and returns the address.
func serveOn(t *testing.T, uid uint32) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })}
	go func() { _ = srv.Serve(&serveListener{Listener: ln, uid: uid}) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

// A connection from a socket of the trusted uid is served; one of any other uid is closed before
// its request is read, whatever headers it sends.
func TestOnlyTheTrustedPeerIsServed(t *testing.T) {
	own := uint32(os.Getuid())
	ask := func(addr string) (string, error) {
		conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: dash.test\r\nTailscale-User-Login: owner@example.com\r\nConnection: close\r\n\r\n"); err != nil {
			return "", err
		}
		answer, err := io.ReadAll(conn)
		return string(answer), err
	}
	if answer, err := ask(serveOn(t, own)); err != nil || len(answer) < 12 || answer[:12] != "HTTP/1.1 204" {
		t.Fatalf("trusted peer: %q %v", answer, err)
	}
	// The refusing server may reset the connection before or after the request is written.
	if answer, _ := ask(serveOn(t, own+1)); answer != "" {
		t.Fatalf("other peer was answered: %q", answer)
	}
}

func TestPeerUID(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	if uid, state := peerUID(server); state != peerOpen || uid != uint32(os.Getuid()) {
		t.Fatalf("peer uid = %d %v, want %d", uid, state, os.Getuid())
	}
	// A peer that closed its socket has no owner to trust: the kernel lists the half-closed
	// socket under uid 0 until the server closes its end.
	client.Close()
	buf := make([]byte, 1)
	if _, err := server.Read(buf); err != io.EOF {
		t.Fatalf("read after the peer closed: %v", err)
	}
	if uid, state := peerUID(server); state != peerClosed {
		t.Fatalf("closed peer: uid %d state %v, want peerClosed", uid, state)
	}
	server.Close()
}
