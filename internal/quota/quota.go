// Package quota receives prefiltered observations from the local scheduled sender.
// The HTTP side never opens a file, contacts a provider or starts a command.
package quota

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"dashboard/internal/shared"
)

const (
	socketName = "@dashboard-quota/v1"
	maxPacket  = 4096
	freshMS    = 10 * 60_000
)

var windows = map[string]int64{"codex": 10080, "claude5h": 300, "claude7d": 10080}

type reading struct {
	ObservedAt    int64    `json:"observedAt"`
	ResetsAt      int64    `json:"resetsAt,omitempty"`
	WindowMinutes int64    `json:"windowMinutes,omitempty"`
	UsedPercent   *float64 `json:"usedPercent,omitempty"` // zero is a reading, null is not
}

type Server struct {
	owner, host string
	v4, v6      netip.Addr
	sender      uint32
	mu          sync.Mutex
	latest      map[string]reading
}

// Load has no defaults. A broken optional feed must not take the dashboard down.
func Load() *Server {
	owner := strings.TrimSpace(os.Getenv("DASHBOARD_QUOTA_EMAIL"))
	if owner == "" {
		return nil
	}
	local, err := net.InterfaceAddrs()
	if err == nil {
		if s := configure(owner, os.Getenv("DASHBOARD_QUOTA_HOST"), os.Getenv("DASHBOARD_QUOTA_DEVICE"), os.Getenv("DASHBOARD_QUOTA_SENDER_UID"), local); s != nil {
			return s
		}
	}
	log.Print("quota disabled: invalid owner, host, device or sender configuration")
	return nil
}

func configure(owner, host, device, uid string, local []net.Addr) *Server {
	sender, err := strconv.ParseUint(uid, 10, 32)
	if err != nil || sender == 0 || int(sender) == os.Geteuid() || owner == "" || strings.ContainsAny(owner, ", \t\r\n") ||
		!strings.HasSuffix(host, ".ts.net") || strings.ContainsAny(host, "/:@ \t\r\n") {
		return nil
	}
	s := &Server{owner: owner, host: host, sender: uint32(sender), latest: make(map[string]reading)}
	v4 := netip.MustParsePrefix("100.64.0.0/10")
	v6 := netip.MustParsePrefix("fd7a:115c:a1e0::/48")
	for raw := range strings.SplitSeq(device, ",") {
		ip, err := netip.ParseAddr(strings.TrimSpace(raw))
		if err != nil {
			return nil
		}
		switch {
		case v4.Contains(ip) && !s.v4.IsValid():
			s.v4 = ip
		case v6.Contains(ip) && !s.v6.IsValid():
			s.v6 = ip
		default:
			return nil
		}
	}
	// A server-side HTTP client reaching Serve is the server device, not its caller.
	for _, addr := range local {
		prefix, err := netip.ParsePrefix(addr.String())
		if err != nil || prefix.Addr() == s.v4 || prefix.Addr() == s.v6 {
			return nil
		}
	}
	return s
}

// Register must be behind the same trusted Serve listener and account gate as the
// rest of the dashboard. Host and Fetch Metadata alone never authenticate a peer.
func (s *Server) Register(mux *http.ServeMux, authed func(func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc) {
	mux.HandleFunc("/api/quota", authed(func(w http.ResponseWriter, r *http.Request, _ int64) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		if s == nil || !s.allowed(r) {
			http.NotFound(w, r)
			return
		}
		shared.WriteJSON(w, http.StatusOK, s.snapshot(time.Now().UnixMilli()))
	}))
}

func (s *Server) allowed(r *http.Request) bool {
	one := func(key, want string) bool {
		v := r.Header.Values(key)
		return len(v) == 1 && v[0] == want
	}
	login := r.Header.Values("Tailscale-User-Login")
	ips := r.Header.Values("X-Forwarded-For")
	if r.Method != http.MethodGet || r.RequestURI != "/api/quota" || r.Host != s.host ||
		len(login) != 1 || !strings.EqualFold(login[0], s.owner) || len(ips) != 1 ||
		len(r.Header.Values("Tailscale-Funnel-Request")) != 0 ||
		!one("X-Forwarded-Host", s.host) || !one("X-Forwarded-Proto", "https") ||
		!one("Sec-Fetch-Site", "same-origin") || !one("Sec-Fetch-Mode", "same-origin") || !one("Sec-Fetch-Dest", "empty") ||
		(len(r.Header.Values("Origin")) != 0 && !one("Origin", "https://"+s.host)) {
		return false
	}
	ip, err := netip.ParseAddr(ips[0])
	return err == nil && (ip == s.v4 || ip == s.v6)
}

func (s *Server) snapshot(now int64) map[string]reading {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]reading, len(s.latest))
	for key, row := range s.latest {
		if row.ObservedAt > now {
			continue
		}
		if now >= row.ResetsAt || now-row.ObservedAt >= freshMS {
			row = reading{ObservedAt: row.ObservedAt}
		}
		out[key] = row
	}
	return out
}

func (s *Server) ingest(packet []byte, now int64) {
	var rows map[string]json.RawMessage
	if len(packet) > maxPacket || json.Unmarshal(packet, &rows) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, minutes := range windows {
		var row reading
		raw, ok := rows[key]
		if !ok || json.Unmarshal(raw, &row) != nil || row.UsedPercent == nil || *row.UsedPercent < 0 || *row.UsedPercent > 100 ||
			row.WindowMinutes != minutes || row.ObservedAt <= s.latest[key].ObservedAt || row.ObservedAt > now ||
			row.ResetsAt <= row.ObservedAt || row.ResetsAt-row.ObservedAt > minutes*60_000 {
			continue
		}
		s.latest[key] = row
	}
}

// Run owns a Linux abstract socket: no shared home directory, network listener
// or socket file. The sender verifies the listener UID before sending anything.
func (s *Server) Run(ctx context.Context) {
	if s == nil {
		return
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socketName, Net: "unix"})
	if err != nil {
		log.Print("quota receiver unavailable")
		return
	}
	defer listener.Close()
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	defer stop()
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return
		}
		s.receive(conn)
	}
}

func (s *Server) receive(conn *net.UnixConn) {
	defer conn.Close()
	raw, err := conn.SyscallConn()
	if err != nil {
		return
	}
	trusted := false
	err = raw.Control(func(fd uintptr) {
		cred, err := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		trusted = err == nil && cred.Uid == s.sender
	})
	if err != nil || !trusted || conn.SetReadDeadline(time.Now().Add(time.Second)) != nil {
		return
	}
	packet, err := io.ReadAll(io.LimitReader(conn, maxPacket+1))
	if err == nil {
		s.ingest(packet, time.Now().UnixMilli())
	}
}
