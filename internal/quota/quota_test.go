package quota

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"dashboard/internal/testutil"
)

const (
	owner = "owner@example.com"
	host  = "monitor.example.ts.net"
	pc    = "100.64.0.10"
	pc6   = "fd7a:115c:a1e0::10"
)

func TestConfiguration(t *testing.T) {
	t.Setenv("DASHBOARD_QUOTA_EMAIL", "")
	if Load() != nil {
		t.Fatal("enabled by default")
	}
	_, server, _ := net.ParseCIDR("100.64.0.11/32")
	for _, bad := range []string{"", "127.0.0.1", "::1", "::ffff:" + pc, "100.64.0.11", pc + ",100.64.0.11", pc + ",", pc6 + "%lo"} {
		if configure(owner, host, bad, "12345", []net.Addr{server}) != nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, uid := range []string{"", "0", "-1", strconv.Itoa(os.Geteuid())} {
		if configure(owner, host, pc, uid, nil) != nil {
			t.Errorf("unsafe sender %q", uid)
		}
	}
	if configure(owner, "public.example.com", pc, "12345", nil) != nil {
		t.Fatal("accepted public host")
	}
}

func TestOnlyPinnedBrowserCanRead(t *testing.T) {
	s := configure(owner, host, pc+","+pc6, strconv.Itoa(os.Geteuid()+1), nil)
	now := time.Now().UnixMilli()
	s.ingest([]byte(fmt.Sprintf(`{"codex":{"observedAt":%d,"resetsAt":%d,"windowMinutes":10080,"usedPercent":24.5,"private":"omit"},"other":{}}`, now, now+60000)), now)
	request := func() *http.Request {
		r := httptest.NewRequest("GET", "/api/quota", nil)
		r.Host = host
		for name, value := range map[string]string{
			"Tailscale-User-Login": owner, "X-Forwarded-Host": host, "X-Forwarded-For": pc,
			"X-Forwarded-Proto": "https", "Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "same-origin", "Sec-Fetch-Dest": "empty",
		} {
			r.Header.Set(name, value)
		}
		return r
	}
	check := func(server *Server, r *http.Request, want int) {
		t.Helper()
		mux := http.NewServeMux()
		server.Register(mux, testutil.Authed)
		rec := httptest.NewRecorder()
		testutil.AsUser(mux, 1).ServeHTTP(rec, r)
		body := rec.Body.String()
		if rec.Code != want || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Access-Control-Allow-Origin") != "" ||
			strings.Contains(body, "24.5") != (want == 200) || strings.Contains(body, "private") || strings.Contains(body, "other") || (want != 200 && strings.Contains(body, "observedAt")) {
			t.Fatalf("got %d %s, want %d", rec.Code, body, want)
		}
	}
	check(nil, request(), 404)
	check(s, request(), 200)
	r := request()
	r.Header.Set("X-Forwarded-For", pc6)
	check(s, r, 200)
	for key, bad := range map[string]string{
		"Tailscale-User-Login": "other@example.com", "X-Forwarded-Host": "public.example.com", "X-Forwarded-Proto": "http",
		"X-Forwarded-For": "100.64.0.11", "Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "image",
	} {
		r := request()
		r.Header.Set(key, bad)
		check(s, r, 404)
		r.Header.Del(key)
		check(s, r, 404)
		r = request()
		r.Header.Add(key, r.Header.Get(key))
		check(s, r, 404)
	}
	for _, change := range []func(*http.Request){
		func(r *http.Request) { r.Host = "public.example.com" },
		func(r *http.Request) { r.Header.Set("Origin", "https://public.example.com") },
		func(r *http.Request) { r.Header.Set("X-Forwarded-For", pc+", 100.64.0.11") },
		func(r *http.Request) { r.Header.Set("Tailscale-Funnel-Request", "?1") },
		func(r *http.Request) { r.Method = "HEAD" },
		func(r *http.Request) { r.Method = "POST" },
		func(r *http.Request) { r.RequestURI = "/api/quota?debug=1" },
		func(r *http.Request) { r.RequestURI = "/api/%71uota" },
	} {
		r := request()
		change(r)
		check(s, r, 404)
	}
}

func TestIndependentExpiryAndReplay(t *testing.T) {
	s := &Server{latest: make(map[string]reading)}
	s.ingest([]byte(`{"codex":{"observedAt":100,"resetsAt":900000,"windowMinutes":10080,"usedPercent":0},"claude5h":{"observedAt":101,"resetsAt":200,"windowMinutes":300,"usedPercent":100}}`), 102)
	for _, bad := range []string{
		`{"observedAt":100,"resetsAt":200,"windowMinutes":10080,"usedPercent":30}`,
		`{"observedAt":99,"resetsAt":200,"windowMinutes":10080,"usedPercent":90}`,
		`{"observedAt":103,"resetsAt":200,"windowMinutes":10080,"usedPercent":50}`,
		`{"observedAt":101,"resetsAt":200,"windowMinutes":10080,"usedPercent":null}`,
		`{"observedAt":101,"resetsAt":200,"windowMinutes":10080,"usedPercent":101}`,
		`{"observedAt":101,"resetsAt":200,"windowMinutes":300,"usedPercent":5}`,
		`{"observedAt":101,"resetsAt":101,"windowMinutes":10080,"usedPercent":5}`,
		`{"observedAt":101,"resetsAt":999999999,"windowMinutes":10080,"usedPercent":5}`,
	} {
		s.ingest([]byte(`{"codex":`+bad+`}`), 102)
	}
	before := s.snapshot(199)
	if len(before) != 2 || *before["codex"].UsedPercent != 0 || *before["claude5h"].UsedPercent != 100 {
		t.Fatal("lost partial or boundary readings")
	}
	if v := s.snapshot(200)["claude5h"]; v != (reading{ObservedAt: 101}) {
		t.Fatal("reset reading leaked")
	}
	if s.snapshot(600099)["codex"].UsedPercent == nil || s.snapshot(600100)["codex"] != (reading{ObservedAt: 100}) {
		t.Fatal("expiry changed by replay")
	}
}

func TestLocalSenderCredentialsAndPacketLimit(t *testing.T) {
	l, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: "@"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	const valid = `{"claude7d":{"observedAt":100,"resetsAt":200,"windowMinutes":10080,"usedPercent":5}}`
	for _, tc := range []struct {
		uid    int
		packet string
		want   int
	}{
		{os.Geteuid() + 1, valid, 0}, {os.Geteuid(), valid[:20], 0},
		{os.Geteuid(), valid + strings.Repeat(" ", maxPacket), 0}, {os.Geteuid(), valid, 1},
	} {
		client, err := net.DialUnix("unix", nil, l.Addr().(*net.UnixAddr))
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.Write([]byte(tc.packet))
		client.Close()
		if err != nil {
			t.Fatal(err)
		}
		conn, err := l.AcceptUnix()
		if err != nil {
			t.Fatal(err)
		}
		s := &Server{sender: uint32(tc.uid), latest: make(map[string]reading)}
		s.receive(conn)
		if len(s.latest) != tc.want {
			t.Fatalf("accepted %d readings, want %d", len(s.latest), tc.want)
		}
	}
}
