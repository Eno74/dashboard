package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"dashboard/internal/testutil"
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
			testutil.Expect(t, postImap(tc.contentType, tc.body), tc.status)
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
	testutil.Expect(t, rec, http.StatusBadRequest)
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
		testutil.Expect(t, rec, tc.status)
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("Cache-Control = %q, want no-store", got)
		}
	}
}

// fakeImap is a scripted IMAP server over TLS with five INBOX messages and their text parts.
type fakeImap struct {
	password string
	// failPreviews answers the BODYSTRUCTURE fetch with NO.
	failPreviews atomic.Bool
	mu           sync.Mutex
	commands     []string
	// served lists the "uid part" body sections the fake sent.
	served []string
	// replaced overrides fakeImapParts entries.
	replaced map[string]string
	// structures overrides fakeImapStructures entries by index.
	replacedStructures map[int]string
}

// replacePart serves raw for "uid part" instead of its fakeImapParts entry.
func (f *fakeImap) replacePart(key, raw string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.replaced == nil {
		f.replaced = map[string]string{}
	}
	f.replaced[key] = raw
}

func (f *fakeImap) part(key string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if raw, ok := f.replaced[key]; ok {
		return raw, true
	}
	raw, ok := fakeImapParts[key]
	return raw, ok
}

// replaceStructure serves structure as the BODYSTRUCTURE of UID uid.
func (f *fakeImap) replaceStructure(uid int, structure string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.replacedStructures == nil {
		f.replacedStructures = map[int]string{}
	}
	f.replacedStructures[uid-11] = structure
}

func (f *fakeImap) structures() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := slices.Clone(fakeImapStructures)
	for i, s := range f.replacedStructures {
		out[i] = s
	}
	return out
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

func (f *fakeImap) markServed(uid uint32, part string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.served = append(f.served, strconv.FormatUint(uint64(uid), 10)+" "+part)
}

func (f *fakeImap) servedParts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.served...)
}

// fakeImapStructures is the BODYSTRUCTURE of messages 1..5 (UID 11..15).
var fakeImapStructures = []string{
	// quoted-printable UTF-8 text/plain
	`("text" "plain" ("charset" "utf-8") NIL NIL "quoted-printable" 60 2 NIL NIL NIL NIL)`,
	// base64 EUC-KR text/plain
	`("text" "plain" ("charset" "euc-kr") NIL NIL "base64" 24 3 NIL NIL NIL NIL)`,
	// HTML only
	`("text" "html" ("charset" "utf-8") NIL NIL "7bit" 220 1 NIL NIL NIL NIL)`,
	// multipart/alternative: the text/plain part 1 wins over the HTML part 2
	`(("text" "plain" ("charset" "us-ascii") NIL NIL "7bit" 17 1 NIL NIL NIL NIL)("text" "html" ("charset" "us-ascii") NIL NIL "7bit" 17 1 NIL NIL NIL NIL) "alternative" ("boundary" "b1") NIL NIL NIL)`,
	// attachments only, one of them text/plain
	`(("text" "plain" ("charset" "utf-8") NIL NIL "7bit" 15 1 NIL ("attachment" ("filename" "notes.txt")) NIL NIL)("application" "pdf" ("name" "a.pdf") NIL NIL "base64" 100 NIL ("attachment" ("filename" "a.pdf")) NIL NIL) "mixed" ("boundary" "b2") NIL NIL NIL)`,
}

// fakeImapParts maps "uid part" to the raw (transfer-encoded) body part.
var fakeImapParts = map[string]string{
	"11 1": "Caf=C3=A9 menu =E2=80=94 soup & bread =\r\ntoday\r\n",
	// "안녕 메일" in EUC-KR, then a final quantum cut off by the partial fetch
	"12 1": "vsiz5yC4\r\n3sDP\r\nuN7",
	"13 1": `<html><head><title>Hidden title</title><style>p{color:red}</style></head><body><script>alert("x")</script><p>Hello&nbsp;<b>wor</b>ld</p><div>Line&amp;two</div><!-- hidden --></body></html>`,
	"14 1": "Plain part wins\r\n",
	"14 2": "<p>HTML loses</p>",
	"15 1": "attached notes",
}

var fakePeekPattern = regexp.MustCompile(`BODY\.PEEK\[([0-9.]+)\](?:<0\.([0-9]+)>)?`)

// fakeUIDs expands an IMAP UID set such as "11:13,15".
func fakeUIDs(set string) []uint32 {
	var uids []uint32
	for _, r := range strings.Split(set, ",") {
		lo, hi, isRange := strings.Cut(r, ":")
		if !isRange {
			hi = lo
		}
		a, errA := strconv.ParseUint(lo, 10, 32)
		b, errB := strconv.ParseUint(hi, 10, 32)
		if errA != nil || errB != nil {
			return nil
		}
		for u := min(a, b); u <= max(a, b); u++ {
			uids = append(uids, uint32(u))
		}
	}
	return uids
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
			write("* 5 EXISTS", "* 0 RECENT", `* FLAGS (\Seen \Answered)`, "* OK [UIDVALIDITY 7] ok", tag+" OK [READ-ONLY] examined")
		case "FETCH":
			write(
				`* 1 FETCH (UID 11 FLAGS (\Seen) ENVELOPE ("Mon, 02 Nov 2026 09:00:00 +0900" "Oldest" (("Alice" NIL "alice" "example.com")) NIL NIL NIL NIL NIL NIL NIL))`,
				`* 2 FETCH (UID 12 FLAGS () ENVELOPE ("Tue, 03 Nov 2026 10:30:00 +0000" "`+subject+`" ((NIL NIL "bob" "example.org")) NIL NIL NIL NIL NIL NIL NIL))`,
				`* 3 FETCH (UID 13 FLAGS (\Recent) ENVELOPE (NIL "=?ks_c_5601-1987?B?uN7Azw==?=" (("=?UTF-8?Q?Caf=C3=A9?=" NIL "cafe" "example.net")) NIL NIL NIL NIL NIL NIL NIL))`,
				`* 4 FETCH (UID 14 FLAGS (\Seen) ENVELOPE (NIL "Alternative" NIL NIL NIL NIL NIL NIL NIL NIL))`,
				`* 5 FETCH (UID 15 FLAGS (\Seen) ENVELOPE (NIL "Attached" NIL NIL NIL NIL NIL NIL NIL NIL))`,
				tag+" OK fetch done",
			)
		case "UID":
			action, rest, _ := strings.Cut(strings.ToUpper(args), " ")
			set, items, _ := strings.Cut(rest, " ")
			if strings.Contains(strings.ToUpper(args), "BODYSTRUCTURE") {
				if f.failPreviews.Load() {
					write(tag + " NO no previews")
					continue
				}
				for i, structure := range f.structures() {
					write(fmt.Sprintf("* %d FETCH (UID %d BODYSTRUCTURE %s)", i+1, i+11, structure))
				}
				write(tag + " OK structure done")
				continue
			}
			matches := fakePeekPattern.FindAllStringSubmatch(items, -1)
			if action != "FETCH" || matches == nil {
				write(tag + " BAD expected peek")
				continue
			}
			for _, match := range matches {
				part, partial := match[1], match[2] != ""
				size, _ := strconv.Atoi(match[2])
				for _, uid := range fakeUIDs(set) {
					if raw, ok := f.part(fmt.Sprintf("%d %s", uid, part)); ok {
						origin := ""
						if partial {
							raw, origin = raw[:min(len(raw), size)], "<0>"
						}
						f.markServed(uid, part)
						write(fmt.Sprintf("* %d FETCH (UID %d BODY[%s]%s {%d}\r\n%s)", uid-10, uid, part, origin, len(raw), raw))
					}
				}
			}
			write(tag + " OK peek done")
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
	testutil.Expect(t, rec, http.StatusOK)

	var box MailBox
	if err := json.Unmarshal(rec.Body.Bytes(), &box); err != nil {
		t.Fatal(err)
	}
	if box.Unread == nil || *box.Unread != 2 {
		t.Fatalf("unread = %v, want 2", box.Unread)
	}
	date := func(s string) *string { return &s }
	want := []MailMessage{
		{ID: "15", Subject: "Attached"},
		{ID: "14", Subject: "Alternative", Preview: "Plain part wins"},
		{ID: "13", From: "Café", FromAddress: "cafe@example.net", Subject: "메일", Preview: "Hello world Line&two", Unread: true},
		{ID: "12", From: "bob@example.org", FromAddress: "bob@example.org", Subject: "안녕 메일", Preview: "안녕 메일", Date: date("2026-11-03T10:30:00Z"), Unread: true},
		{ID: "11", From: "Alice", FromAddress: "alice@example.com", Subject: "Oldest", Preview: "Café menu — soup & bread today", Date: date("2026-11-02T09:00:00+09:00")},
	}
	if len(box.Messages) != len(want) {
		t.Fatalf("messages = %+v", box.Messages)
	}
	for i, got := range box.Messages {
		w := want[i]
		if got.ID != w.ID || got.From != w.From || got.FromAddress != w.FromAddress || got.Subject != w.Subject || got.Preview != w.Preview || got.Unread != w.Unread || got.URL != "" ||
			(got.Date == nil) != (w.Date == nil) || (got.Date != nil && *got.Date != *w.Date) {
			t.Errorf("message %d = %+v (date %v), want %+v (date %v)", i, got, got.Date, w, w.Date)
		}
	}

	var examined, fetched, structure, peek bool
	for _, cmd := range fake.recorded() {
		upper := strings.ToUpper(cmd)
		switch {
		case strings.HasPrefix(upper, "SELECT"), strings.Contains(upper, "STORE"), strings.Contains(upper, "BODY["), strings.Contains(upper, "RFC822"):
			t.Errorf("state-changing command sent: %q", cmd)
		case strings.HasPrefix(upper, "EXAMINE INBOX"):
			examined = true
		case strings.HasPrefix(upper, "UID FETCH 11:15 ") && strings.Contains(upper, "BODYSTRUCTURE"):
			structure = true
		case strings.HasPrefix(upper, "UID FETCH "):
			peek = true
			if !strings.Contains(upper, "BODY.PEEK[1]<0.4096>") {
				t.Errorf("unexpected preview fetch: %q", cmd)
			}
		case strings.HasPrefix(upper, "FETCH"):
			fetched = true
			if !strings.HasPrefix(upper, "FETCH 1:5 ") || strings.Contains(upper, "BODY") {
				t.Errorf("unexpected envelope fetch: %q", cmd)
			}
			for _, item := range []string{"UID", "FLAGS", "ENVELOPE"} {
				if !strings.Contains(upper, item) {
					t.Errorf("fetch = %q, missing %s", cmd, item)
				}
			}
		}
	}
	if !examined || !fetched || !structure || !peek {
		t.Fatalf("expected EXAMINE, envelope/structure FETCH and partial UID FETCH: %q", fake.recorded())
	}
	if got := fake.servedParts(); !slices.Equal(got, []string{"11 1", "12 1", "13 1", "14 1"}) {
		t.Errorf("served %v; expected only the selected non-attachment parts", got)
	}
}

func TestImapPreviewFailureKeepsEnvelope(t *testing.T) {
	fake := startFakeImap(t, "right-pass")
	fake.failPreviews.Store(true)
	rec := postImap("application/json", imapBody(t, "example.com", "user@example.com", "right-pass"))
	testutil.Expect(t, rec, http.StatusOK)
	var box MailBox
	if err := json.Unmarshal(rec.Body.Bytes(), &box); err != nil {
		t.Fatal(err)
	}
	if len(box.Messages) != 5 || box.Messages[0].Subject != "Attached" || len(fake.servedParts()) != 0 {
		t.Fatal("optional preview failure changed the inbox")
	}
	for _, msg := range box.Messages {
		if msg.Preview != "" {
			t.Errorf("unexpected preview: %q", msg.Preview)
		}
	}
}

func TestHTMLToText(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"<HEAD>title</HEAD><!-- hidden --><p>One<br/>two &amp; th<b>ree</b></p>", "One two & three"},
		{"<script>private\nscript</script><div>four</div><style>truncated", "four"},
		{"five &lt; six<!-- truncated", "five < six"},
		{`<div title="quoted > value">7 < 8</div><img alt="unfinished`, "7 < 8"},
	} {
		if got := mailPreview(htmlToText(tc.input)); got != tc.want {
			t.Errorf("visible text = %q, want %q", got, tc.want)
		}
	}
}

func TestImapUnknownCharset(t *testing.T) {
	got := imapPartText([]byte("한\xff글"), imapTextPart{charset: "unknown-charset"})
	if got != "한글" {
		t.Errorf("invalid UTF-8 was not dropped: %q", got)
	}
}

func TestImapLoginRejected(t *testing.T) {
	fake := startFakeImap(t, "right-pass")
	rec := postImap("application/json", imapBody(t, "example.com", "user@example.com", "wrong-pass"))
	testutil.Expect(t, rec, http.StatusForbidden)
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
	testutil.Expect(t, rec, http.StatusBadGateway)
}

func TestMailTextDropsFormatCharacters(t *testing.T) {
	if got := mailPreview("pay\u202Egpj.exe\u2066 now\u200b!"); got != "paygpj.exe now!" {
		t.Errorf("preview = %q", got)
	}
	rec := httptest.NewRecorder()
	writeMailBox(rec, MailBox{Messages: []MailMessage{{From: "Bank\u202E", FromAddress: "a\u2067@b.example", Subject: "\u200eHi"}}})
	var box MailBox
	if err := json.Unmarshal(rec.Body.Bytes(), &box); err != nil {
		t.Fatal(err)
	}
	if m := box.Messages[0]; m.From != "Bank" || m.FromAddress != "a@b.example" || m.Subject != "Hi" {
		t.Errorf("message = %+v", m)
	}
}

func postImapMessage(uid, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/mail/imap/messages/"+uid, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.SetPathValue("uid", uid)
	rec := httptest.NewRecorder()
	(&server{}).postImapMessage(rec, req, 1)
	return rec
}

func TestImapMessageBody(t *testing.T) {
	fake := startFakeImap(t, "right-pass")
	// Far longer than a preview: the opened message gets all of it.
	long := "<p>" + strings.Repeat("긴 본문 ", 2000) + "</p><p>END</p>"
	fake.replacePart("13 1", long)
	creds := imapBody(t, "example.com", "user@example.com", "right-pass")
	for _, tc := range []struct {
		uid, part string
		want      MailBody
	}{
		{"13", "1", MailBody{ContentType: "html", Content: long}},
		// multipart/alternative: the HTML part 2 wins over the text/plain part 1
		{"14", "2", MailBody{ContentType: "html", Content: "<p>HTML loses</p>"}},
		// base64 EUC-KR text/plain, final quantum cut off
		{"12", "1", MailBody{ContentType: "text", Content: "안녕 메일"}},
		// attachments only: no body, and no attachment is fetched
		{"15", "", MailBody{ContentType: "text", Content: ""}},
	} {
		before := len(fake.servedParts())
		rec := postImapMessage(tc.uid, creds)
		testutil.Expect(t, rec, http.StatusOK)
		var got MailBody
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.ContentType != tc.want.ContentType || got.Content != tc.want.Content || len(got.Images) != 0 {
			t.Errorf("uid %s body = %+v, want %+v", tc.uid, got, tc.want)
		}
		served := fake.servedParts()[before:]
		if want := []string{tc.uid + " " + tc.part}; tc.part == "" && len(served) != 0 || tc.part != "" && !slices.Equal(served, want) {
			t.Errorf("uid %s served %v", tc.uid, served)
		}
	}
	var examined bool
	for _, cmd := range fake.recorded() {
		upper := strings.ToUpper(cmd)
		switch {
		case strings.HasPrefix(upper, "SELECT"), strings.Contains(upper, "STORE"), strings.Contains(upper, "BODY["), strings.Contains(upper, "RFC822"):
			t.Errorf("state-changing command sent: %q", cmd)
		case strings.HasPrefix(upper, "EXAMINE INBOX"):
			examined = true
		case strings.HasPrefix(upper, "UID FETCH ") && !strings.Contains(upper, "BODYSTRUCTURE") && !strings.Contains(upper, "BODY.PEEK[") ||
			strings.HasPrefix(upper, "FETCH"):
			t.Errorf("unexpected fetch: %q", cmd)
		}
	}
	if !examined {
		t.Fatalf("no EXAMINE: %q", fake.recorded())
	}

	testutil.Expect(t, postImapMessage("99", creds), http.StatusNotFound)
	testutil.Expect(t, postImapMessage("13", imapBody(t, "example.com", "user@example.com", "wrong-pass")), http.StatusForbidden)
	for _, uid := range []string{"0", "abc", "4294967296", "-1"} {
		testutil.Expect(t, postImapMessage(uid, creds), http.StatusBadRequest)
	}
}

func TestImapMessageInlineImages(t *testing.T) {
	fake := startFakeImap(t, "right-pass")
	// UID 14 as multipart/related: HTML, a referenced PNG, a referenced SVG and an unreferenced PNG.
	fake.replaceStructure(14, `(("text" "html" ("charset" "utf-8") NIL NIL "7bit" 40 1 NIL NIL NIL NIL)`+
		`("image" "png" ("name" "a.png") "<logo@x>" NIL "base64" 16 NIL ("inline" NIL) NIL NIL)`+
		`("image" "svg+xml" NIL "<vector>" NIL "base64" 16 NIL NIL NIL NIL)`+
		`("image" "png" NIL "<unused>" NIL "base64" 16 NIL NIL NIL NIL) "related" ("boundary" "b3") NIL NIL NIL)`)
	fake.replacePart("14 1", `<p><img src="cid:logo@x"><img src="cid:vector"></p>`)
	fake.replacePart("14 2", "iVBORw0KGgo=\r\n")
	fake.replacePart("14 3", "PHN2Zy8+")
	fake.replacePart("14 4", "iVBORw0KGgo=")
	rec := postImapMessage("14", imapBody(t, "example.com", "user@example.com", "right-pass"))
	testutil.Expect(t, rec, http.StatusOK)
	var got MailBody
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.ContentType != "html" || len(got.Images) != 1 || got.Images[0].ContentID != "logo@x" ||
		got.Images[0].ContentType != "image/png" || string(got.Images[0].Data) != "\x89PNG\r\n\x1a\n" {
		t.Fatalf("body = %+v", got)
	}
	if served := fake.servedParts(); !slices.Equal(served, []string{"14 1", "14 2"}) {
		t.Fatalf("served %v; want the HTML and the referenced PNG only", served)
	}
	for _, cmd := range fake.recorded() {
		if strings.Contains(strings.ToUpper(cmd), "BODY[") {
			t.Errorf("non-peek fetch: %q", cmd)
		}
	}
}
