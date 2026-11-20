package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message/charset"
)

// Read-only IMAP inbox summaries (Naver and any other IMAP server). The browser sends the
// app password with every request; it lives only in memory while the request is handled.
// Nothing here may log the host, username, password, envelope data or server responses.

const maxImapRequestBody = 8 << 10

// imapTimeout bounds lookup, connect, TLS, login and all commands together.
const imapTimeout = 20 * time.Second

var (
	errMailHostNotAllowed = errors.New("mail host not allowed")
	errImapLoginRejected  = errors.New("imap login rejected")
)

// ImapMailRequest is the POST /api/mail/imap body; see docs/data-model.md.
type ImapMailRequest struct {
	Host     string `json:"host"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// imapNetwork is how IMAP targets are resolved, checked and reached.
// Tests swap imapNet to reach an in-process server; production stays on port 993, public addresses only.
type imapNetwork struct {
	lookup  func(ctx context.Context, host string) ([]net.IPAddr, error)
	allowed func(netip.Addr) bool
	port    uint16
	roots   *x509.CertPool // nil: system roots
}

var imapNet = imapNetwork{lookup: net.DefaultResolver.LookupIPAddr, allowed: publicMailAddr, port: 993}

// nonPublicPrefixes are special-purpose ranges the netip predicates do not cover.
var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), // includes broadcast 255.255.255.255
	netip.MustParsePrefix("::/96"),       // IPv4-compatible (deprecated) and unspecified/loopback
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001::/32"), // Teredo embeds an IPv4 address
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),   // 6to4 embeds an IPv4 address
	netip.MustParsePrefix("fec0::/10"),   // deprecated site-local
	netip.MustParsePrefix("100::/64"),    // discard-only
	netip.MustParsePrefix("2001:2::/48"), // benchmarking
}

// publicMailAddr reports whether a is a public unicast address an IMAP request may reach.
func publicMailAddr(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() ||
		a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsInterfaceLocalMulticast() ||
		a.IsMulticast() || a.IsUnspecified() {
		return false
	}
	for _, p := range nonPublicPrefixes {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// resolve returns the address to dial; every resolved address must be allowed,
// so a host cannot mix a public address with an internal one.
func (n imapNetwork) resolve(ctx context.Context, host string) (netip.Addr, error) {
	addrs, err := n.lookup(ctx, host)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			return netip.Addr{}, errMailHostNotAllowed
		}
		return netip.Addr{}, err
	}
	if len(addrs) == 0 {
		return netip.Addr{}, errMailHostNotAllowed
	}
	var first netip.Addr
	for i, addr := range addrs {
		ip, ok := netip.AddrFromSlice(addr.IP)
		if !ok || !n.allowed(ip.Unmap()) {
			return netip.Addr{}, errMailHostNotAllowed
		}
		if i == 0 {
			first = ip.Unmap()
		}
	}
	return first, nil
}

// connect dials the checked address directly (no second lookup, so DNS rebinding cannot
// swap it) and verifies the certificate against host.
func (n imapNetwork) connect(ctx context.Context, host string) (net.Conn, error) {
	ip, err := n.resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	dialer := net.Dialer{Timeout: imapTimeout}
	raw, err := dialer.DialContext(ctx, "tcp", netip.AddrPortFrom(ip, n.port).String())
	if err != nil {
		return nil, err
	}
	conn := tls.Client(raw, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, RootCAs: n.roots})
	if err := conn.HandshakeContext(ctx); err != nil {
		_ = raw.Close()
		return nil, err
	}
	return conn, nil
}

// deadlineConn keeps every deadline at or before limit: imapclient resets read and write
// deadlines around each response, which would otherwise lift the request deadline.
type deadlineConn struct {
	net.Conn
	limit time.Time
}

func (c deadlineConn) clamp(t time.Time) time.Time {
	if t.IsZero() || t.After(c.limit) {
		return c.limit
	}
	return t
}

func (c deadlineConn) SetDeadline(t time.Time) error      { return c.Conn.SetDeadline(c.clamp(t)) }
func (c deadlineConn) SetReadDeadline(t time.Time) error  { return c.Conn.SetReadDeadline(c.clamp(t)) }
func (c deadlineConn) SetWriteDeadline(t time.Time) error { return c.Conn.SetWriteDeadline(c.clamp(t)) }

func (s *server) postImapMailBox(w http.ResponseWriter, r *http.Request, _ int64) {
	req, ok := readImapMailRequest(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), imapTimeout)
	defer cancel()
	conn, err := imapNet.connect(ctx, req.Host)
	if errors.Is(err, errMailHostNotAllowed) {
		http.Error(w, "mail host not allowed", http.StatusBadRequest)
		return
	}
	if err != nil {
		log.Print("imap mail: upstream failure")
		http.Error(w, "mail upstream error", http.StatusBadGateway)
		return
	}
	deadline, _ := ctx.Deadline()
	bounded := deadlineConn{Conn: conn, limit: deadline}
	_ = bounded.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	box, err := readImapInbox(bounded, req.Username, req.Password)
	if errors.Is(err, errImapLoginRejected) {
		log.Print("imap mail: login rejected")
		http.Error(w, "mail login failed", http.StatusForbidden)
		return
	}
	if err != nil {
		log.Print("imap mail: upstream failure")
		http.Error(w, "mail upstream error", http.StatusBadGateway)
		return
	}
	writeMailBox(w, box)
}

func readImapMailRequest(w http.ResponseWriter, r *http.Request) (ImapMailRequest, bool) {
	var req ImapMailRequest
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		http.Error(w, "body must be application/json", http.StatusUnsupportedMediaType)
		return req, false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxImapRequestBody))
	dec.DisallowUnknownFields()
	err := dec.Decode(&req)
	if err == nil && dec.Decode(&struct{}{}) != io.EOF {
		err = errors.New("trailing data")
	}
	req.Host = strings.ToLower(strings.TrimSpace(req.Host))
	if err != nil || !validMailHost(req.Host) || !validImapCredential(req.Username, 320) || !validImapCredential(req.Password, 1024) {
		http.Error(w, "invalid mail request", http.StatusBadRequest)
		return req, false
	}
	return req, true
}

// validMailHost accepts a lowercase DNS host name with at least two labels; IP literals are refused.
func validMailHost(host string) bool {
	if len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return false
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	// An all-digit last label is never a TLD; refusing it keeps numeric address forms out.
	return strings.ContainsFunc(labels[len(labels)-1], func(c rune) bool { return c < '0' || c > '9' })
}

func validImapCredential(v string, maxBytes int) bool {
	return len(v) > 0 && len(v) <= maxBytes && !strings.ContainsAny(v, "\r\n\x00")
}

// readImapInbox logs in and reads the newest INBOX summaries without changing anything:
// STATUS before EXAMINE (read-only select), and FETCH of UID, FLAGS and ENVELOPE only,
// so no \Seen flag is ever set.
func readImapInbox(conn net.Conn, username, password string) (MailBox, error) {
	// go-message/charset (golang.org/x/text) decodes EUC-KR, ks_c_5601-1987 and other
	// legacy charsets in encoded words, common in Korean mail.
	c := imapclient.New(conn, &imapclient.Options{WordDecoder: &mime.WordDecoder{CharsetReader: charset.Reader}})
	defer c.Close()
	if err := c.WaitGreeting(); err != nil {
		return MailBox{}, err
	}
	if err := c.Login(username, password).Wait(); err != nil {
		var imapErr *imap.Error
		if errors.As(err, &imapErr) && imapErr.Type == imap.StatusResponseTypeNo {
			return MailBox{}, errImapLoginRejected
		}
		return MailBox{}, err
	}

	box := MailBox{Messages: []MailMessage{}}
	// The unread count is optional: a server refusing STATUS still yields the messages.
	if status, err := c.Status("INBOX", &imap.StatusOptions{NumUnseen: true}).Wait(); err == nil && status.NumUnseen != nil {
		unread := int(*status.NumUnseen)
		box.Unread = &unread
	}
	selected, err := c.Select("INBOX", &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return MailBox{}, err
	}
	if n := selected.NumMessages; n > 0 {
		first := uint32(1)
		if n > mailMessageLimit {
			first = n - mailMessageLimit + 1
		}
		var seq imap.SeqSet
		seq.AddRange(first, n)
		fetched, err := c.Fetch(seq, &imap.FetchOptions{UID: true, Flags: true, Envelope: true}).Collect()
		if err != nil {
			return MailBox{}, err
		}
		sort.Slice(fetched, func(i, j int) bool { return fetched[i].SeqNum > fetched[j].SeqNum })
		for _, msg := range fetched {
			if msg.UID == 0 || len(box.Messages) == mailMessageLimit {
				continue
			}
			box.Messages = append(box.Messages, imapMessage(msg))
		}
	}
	_ = c.Logout().Wait()
	return box, nil
}

func imapMessage(msg *imapclient.FetchMessageBuffer) MailMessage {
	m := MailMessage{ID: strconv.FormatUint(uint64(msg.UID), 10), Unread: true}
	for _, flag := range msg.Flags {
		if strings.EqualFold(string(flag), string(imap.FlagSeen)) {
			m.Unread = false
		}
	}
	if env := msg.Envelope; env != nil {
		m.Subject = env.Subject
		m.Date = mailDate(env.Date)
		if len(env.From) > 0 {
			from := env.From[0]
			if m.From = strings.TrimSpace(from.Name); m.From == "" {
				m.From = from.Addr()
			}
		}
	}
	return m
}
