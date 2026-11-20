package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func imapBody(t *testing.T, host, username, password string) string {
	t.Helper()
	b, err := json.Marshal(ImapMailRequest{Host: host, Username: username, Password: password})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func postImap(contentType, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/mail/imap", strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	(&server{}).postImapMailBox(rec, req, 1)
	return rec
}

// useImapNet swaps the package network for the test and restores it afterwards.
func useImapNet(t *testing.T, n imapNetwork) {
	t.Helper()
	saved := imapNet
	imapNet = n
	t.Cleanup(func() { imapNet = saved })
}

func lookupOnly(addrs ...string) func(context.Context, string) ([]net.IPAddr, error) {
	return func(context.Context, string) ([]net.IPAddr, error) {
		out := make([]net.IPAddr, 0, len(addrs))
		for _, a := range addrs {
			out = append(out, net.IPAddr{IP: net.ParseIP(a)})
		}
		return out, nil
	}
}

func TestImapRequestValidation(t *testing.T) {
	noNetwork := func(context.Context, string) ([]net.IPAddr, error) {
		t.Error("invalid request reached the network")
		return nil, errors.New("unreachable")
	}
	useImapNet(t, imapNetwork{lookup: noNetwork, allowed: publicMailAddr, port: 993})
	valid := imapBody(t, "imap.example.com", "user", "app-pass")
	cases := []struct {
		name        string
		contentType string
		body        string
		status      int
	}{
		{"no content type", "", valid, http.StatusUnsupportedMediaType},
		{"text body", "text/plain", valid, http.StatusUnsupportedMediaType},
		{"unknown field", "application/json", `{"host":"imap.example.com","username":"u","password":"p","port":143}`, http.StatusBadRequest},
		{"trailing data", "application/json", valid + `{}`, http.StatusBadRequest},
		{"not an object", "application/json", `null`, http.StatusBadRequest},
		{"crlf in password", "application/json", imapBody(t, "imap.example.com", "user", "pass\r\nA1 LOGOUT"), http.StatusBadRequest},
		{"nul in username", "application/json", imapBody(t, "imap.example.com", "us\x00er", "pass"), http.StatusBadRequest},
		{"empty password", "application/json", imapBody(t, "imap.example.com", "user", ""), http.StatusBadRequest},
		{"long username", "application/json", imapBody(t, "imap.example.com", strings.Repeat("u", 321), "pass"), http.StatusBadRequest},
		{"long password", "application/json", imapBody(t, "imap.example.com", "user", strings.Repeat("p", 1025)), http.StatusBadRequest},
		{"ipv4 literal", "application/json", imapBody(t, "1.2.3.4", "user", "pass"), http.StatusBadRequest},
		{"ipv6 literal", "application/json", imapBody(t, "::1", "user", "pass"), http.StatusBadRequest},
		{"bracketed ipv6", "application/json", imapBody(t, "[2001:db8::1]", "user", "pass"), http.StatusBadRequest},
		{"no dot", "application/json", imapBody(t, "localhost", "user", "pass"), http.StatusBadRequest},
		{"host with port", "application/json", imapBody(t, "imap.example.com:143", "user", "pass"), http.StatusBadRequest},
		{"numeric tld", "application/json", imapBody(t, "mail.123", "user", "pass"), http.StatusBadRequest},
		{"oversize body", "application/json", `{"host":"imap.example.com","username":"user","password":"pass"` + strings.Repeat(" ", maxImapRequestBody) + `}`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			expect(t, postImap(tc.contentType, tc.body), tc.status)
		})
	}
}

func TestValidMailHost(t *testing.T) {
	for _, tc := range []struct {
		host string
		want bool
	}{
		{"imap.naver.com", true},
		{"mail.example-1.org", true},
		{"xn--9n2bp8q.kr", true},
		{"a.b", true},
		{"-imap.example.com", false},
		{"imap-.example.com", false},
		{"imap..example.com", false},
		{"imap.example.com.", false},
		{"imap_x.example.com", false},
		{"IMAP.example.com", false},
		{"10.0.0.1", false},
		{"0x7f.1", false},
		{strings.Repeat("a", 64) + ".com", false},
		{strings.Repeat(strings.Repeat("a", 63)+".", 4) + "com", false},
	} {
		if got := validMailHost(tc.host); got != tc.want {
			t.Errorf("validMailHost(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}

func TestPublicMailAddr(t *testing.T) {
	for _, addr := range []string{"8.8.8.8", "1.1.1.1", "2606:4700::1111", "::ffff:8.8.8.8"} {
		if !publicMailAddr(netip.MustParseAddr(addr)) {
			t.Errorf("publicMailAddr(%s) = false, want true", addr)
		}
	}
	for _, addr := range []string{
		"10.1.2.3", "172.16.0.1", "192.168.0.1", "127.0.0.1", "100.64.0.1", "100.127.255.254",
		"0.1.2.3", "169.254.169.254", "192.0.0.8", "198.18.0.1", "224.0.0.1", "240.0.0.1",
		"255.255.255.255", "0.0.0.0", "::", "::1", "fc00::1", "fd12:3456::1", "fe80::1", "ff02::1",
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:100.64.0.1", "64:ff9b::a00:1", "2001:db8::1",
	} {
		if publicMailAddr(netip.MustParseAddr(addr)) {
			t.Errorf("publicMailAddr(%s) = true, want false", addr)
		}
	}
}

func TestImapResolveRejectsAnyNonPublicAddress(t *testing.T) {
	n := imapNetwork{allowed: publicMailAddr, port: 993}

	n.lookup = lookupOnly("8.8.8.8", "10.0.0.1")
	if _, err := n.resolve(context.Background(), "imap.example.com"); !errors.Is(err, errMailHostNotAllowed) {
		t.Fatalf("mixed resolution: err = %v, want errMailHostNotAllowed", err)
	}
	n.lookup = lookupOnly("::ffff:192.168.1.1")
	if _, err := n.resolve(context.Background(), "imap.example.com"); !errors.Is(err, errMailHostNotAllowed) {
		t.Fatalf("mapped private: err = %v, want errMailHostNotAllowed", err)
	}
	n.lookup = lookupOnly()
	if _, err := n.resolve(context.Background(), "imap.example.com"); !errors.Is(err, errMailHostNotAllowed) {
		t.Fatalf("no address: err = %v, want errMailHostNotAllowed", err)
	}
	n.lookup = func(context.Context, string) ([]net.IPAddr, error) {
		return nil, &net.DNSError{Err: "no such host", Name: "imap.example.com", IsNotFound: true}
	}
	if _, err := n.resolve(context.Background(), "imap.example.com"); !errors.Is(err, errMailHostNotAllowed) {
		t.Fatalf("nxdomain: err = %v, want errMailHostNotAllowed", err)
	}
	n.lookup = func(context.Context, string) ([]net.IPAddr, error) {
		return nil, &net.DNSError{Err: "server misbehaving", Name: "imap.example.com", IsTemporary: true}
	}
	if _, err := n.resolve(context.Background(), "imap.example.com"); err == nil || errors.Is(err, errMailHostNotAllowed) {
		t.Fatalf("dns failure: err = %v, want an upstream error", err)
	}
	n.lookup = lookupOnly("8.8.8.8", "2606:4700::1111")
	if ip, err := n.resolve(context.Background(), "imap.example.com"); err != nil || ip != netip.MustParseAddr("8.8.8.8") {
		t.Fatalf("public: ip = %v, err = %v, want 8.8.8.8", ip, err)
	}
}

func TestImapHandlerRejectsPrivateHost(t *testing.T) {
	useImapNet(t, imapNetwork{lookup: lookupOnly("203.0.114.1", "192.168.0.10"), allowed: publicMailAddr, port: 993})
	rec := postImap("application/json", imapBody(t, "imap.example.com", "user", "pass"))
	expect(t, rec, http.StatusBadRequest)
	if got := strings.TrimSpace(rec.Body.String()); got != "mail host not allowed" {
		t.Fatalf("body = %q", got)
	}
}

func TestImapRouteRequiresSession(t *testing.T) {
	s, h := newTestServer(t, filepath.Join(t.TempDir(), "imap.db"))
	body := imapBody(t, "127.0.0.1", "user", "pass")
	for _, tc := range []struct {
		h      http.Handler
		status int
	}{{s.routes(), http.StatusUnauthorized}, {h, http.StatusBadRequest}} {
		req := httptest.NewRequest(http.MethodPost, "/api/mail/imap", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		rec := httptest.NewRecorder()
		tc.h.ServeHTTP(rec, req)
		expect(t, rec, tc.status)
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("Cache-Control = %q, want no-store", got)
		}
	}
}

// fakeImap is a scripted IMAP server over TLS with three INBOX messages.
type fakeImap struct {
	password string
	mu       sync.Mutex
	commands []string
}

func (f *fakeImap) record(cmd string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, cmd)
}

func (f *fakeImap) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.commands...)
}

// startFakeImap serves the fake on loopback with httptest's certificate (valid for example.com)
// and points imapNet at it.
func startFakeImap(t *testing.T, password string) *fakeImap {
	t.Helper()
	certSource := httptest.NewUnstartedServer(http.NotFoundHandler())
	certSource.StartTLS()
	certs := certSource.TLS.Certificates
	roots := x509.NewCertPool()
	roots.AddCert(certSource.Certificate())
	certSource.Close()

	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: certs})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	f := &fakeImap{password: password}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(conn)
		}
	}()
	useImapNet(t, imapNetwork{
		lookup:  lookupOnly("127.0.0.1"),
		allowed: netip.Addr.IsLoopback,
		port:    uint16(ln.Addr().(*net.TCPAddr).Port),
		roots:   roots,
	})
	return f
}

func (f *fakeImap) serve(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	write := func(lines ...string) {
		for _, line := range lines {
			_, _ = io.WriteString(conn, line+"\r\n")
		}
	}
	subject := mime.BEncoding.Encode("UTF-8", "안녕 메일")
	write("* OK [CAPABILITY IMAP4rev1] fake ready")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		tag, cmd, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
		verb, args, _ := strings.Cut(cmd, " ")
		if strings.EqualFold(verb, "LOGIN") {
			f.record("LOGIN")
		} else {
			f.record(cmd)
		}
		switch strings.ToUpper(verb) {
		case "CAPABILITY":
			write("* CAPABILITY IMAP4rev1", tag+" OK done")
		case "LOGIN":
			if strings.Contains(args, f.password) {
				write(tag + " OK logged in")
			} else {
				write(tag + " NO [AUTHENTICATIONFAILED] invalid credentials")
			}
		case "STATUS":
			write("* STATUS INBOX (UNSEEN 2)", tag+" OK status done")
		case "EXAMINE":
			write("* 3 EXISTS", "* 0 RECENT", `* FLAGS (\Seen \Answered)`, "* OK [UIDVALIDITY 7] ok", tag+" OK [READ-ONLY] examined")
		case "FETCH":
			write(
				`* 1 FETCH (UID 11 FLAGS (\Seen) ENVELOPE ("Mon, 02 Nov 2026 09:00:00 +0900" "Oldest" (("Alice" NIL "alice" "example.com")) NIL NIL NIL NIL NIL NIL NIL))`,
				`* 2 FETCH (UID 12 FLAGS () ENVELOPE ("Tue, 03 Nov 2026 10:30:00 +0000" "`+subject+`" ((NIL NIL "bob" "example.org")) NIL NIL NIL NIL NIL NIL NIL))`,
				`* 3 FETCH (UID 13 FLAGS (\Recent) ENVELOPE (NIL "=?ks_c_5601-1987?B?uN7Azw==?=" (("=?UTF-8?Q?Caf=C3=A9?=" NIL "cafe" "example.net")) NIL NIL NIL NIL NIL NIL NIL))`,
				tag+" OK fetch done",
			)
		case "LOGOUT":
			write("* BYE bye", tag+" OK logged out")
			return
		default: // SELECT (read-write) and anything else the fake does not script
			write(tag + " BAD not scripted")
		}
	}
}

func TestImapInboxReadOnlySummary(t *testing.T) {
	fake := startFakeImap(t, "right-pass")
	rec := postImap("application/json; charset=utf-8", imapBody(t, "example.com", "user@example.com", "right-pass"))
	expect(t, rec, http.StatusOK)

	var box MailBox
	if err := json.Unmarshal(rec.Body.Bytes(), &box); err != nil {
		t.Fatal(err)
	}
	if box.Unread == nil || *box.Unread != 2 {
		t.Fatalf("unread = %v, want 2", box.Unread)
	}
	date := func(s string) *string { return &s }
	want := []MailMessage{
		{ID: "13", From: "Café", Subject: "메일", Date: nil, Unread: true},
		{ID: "12", From: "bob@example.org", Subject: "안녕 메일", Date: date("2026-11-03T10:30:00Z"), Unread: true},
		{ID: "11", From: "Alice", Subject: "Oldest", Date: date("2026-11-02T09:00:00+09:00"), Unread: false},
	}
	if len(box.Messages) != len(want) {
		t.Fatalf("messages = %+v", box.Messages)
	}
	for i, got := range box.Messages {
		w := want[i]
		if got.ID != w.ID || got.From != w.From || got.Subject != w.Subject || got.Unread != w.Unread || got.URL != "" ||
			(got.Date == nil) != (w.Date == nil) || (got.Date != nil && *got.Date != *w.Date) {
			t.Errorf("message %d = %+v (date %v), want %+v (date %v)", i, got, got.Date, w, w.Date)
		}
	}

	var examined, fetched bool
	for _, cmd := range fake.recorded() {
		upper := strings.ToUpper(cmd)
		switch {
		case strings.HasPrefix(upper, "SELECT"), strings.Contains(upper, "STORE"):
			t.Errorf("state-changing command sent: %q", cmd)
		case strings.HasPrefix(upper, "EXAMINE INBOX"):
			examined = true
		case strings.HasPrefix(upper, "FETCH"):
			fetched = true
			if !strings.HasPrefix(upper, "FETCH 1:3 ") || strings.Contains(upper, "BODY") || strings.Contains(upper, "RFC822") {
				t.Errorf("fetch = %q, want 1:3 with UID/FLAGS/ENVELOPE only", cmd)
			}
			for _, item := range []string{"UID", "FLAGS", "ENVELOPE"} {
				if !strings.Contains(upper, item) {
					t.Errorf("fetch = %q, missing %s", cmd, item)
				}
			}
		}
	}
	if !examined || !fetched {
		t.Fatalf("commands = %q, want EXAMINE INBOX and FETCH", fake.recorded())
	}
}

func TestImapLoginRejected(t *testing.T) {
	fake := startFakeImap(t, "right-pass")
	rec := postImap("application/json", imapBody(t, "example.com", "user@example.com", "wrong-pass"))
	expect(t, rec, http.StatusForbidden)
	if got := strings.TrimSpace(rec.Body.String()); got != "mail login failed" {
		t.Fatalf("body = %q", got)
	}
	for _, cmd := range fake.recorded() {
		if cmd != "LOGIN" && cmd != "CAPABILITY" {
			t.Fatalf("command after rejected login: %q", cmd)
		}
	}
}

func TestImapCertificateMustMatchHost(t *testing.T) {
	startFakeImap(t, "right-pass")
	// httptest's certificate is for example.com, not this host.
	rec := postImap("application/json", imapBody(t, "imap.example.net", "user@example.com", "right-pass"))
	expect(t, rec, http.StatusBadGateway)
}
