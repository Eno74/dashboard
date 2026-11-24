package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"io"
	"log"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message/charset"
)

// Read-only IMAP inbox summaries and message bodies (Naver and any other IMAP server). The browser
// sends the app password with every request; it lives only in memory while the request is handled.
// The inbox reads the first imapPreviewBytes of one text part per message, for the preview; an
// opened message reads its one text part (up to imapBodyBytes), never its attachments.
// Nothing here may log the host, username, password, envelope data, bodies or server responses.

const maxImapRequestBody = 8 << 10

// imapTimeout bounds lookup, connect, TLS, login and all commands together.
const imapTimeout = 20 * time.Second

var (
	errMailHostNotAllowed  = errors.New("mail host not allowed")
	errImapLoginRejected   = errors.New("imap login rejected")
	errImapMessageNotFound = errors.New("imap message not found")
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

func (s *Server) postImapMailBox(w http.ResponseWriter, r *http.Request, _ int64) {
	var box MailBox
	if serveImap(w, r, func(conn net.Conn, req ImapMailRequest) (err error) {
		box, err = readImapInbox(conn, req.Username, req.Password)
		return err
	}) {
		writeMailBox(w, box)
	}
}

// postImapMessage serves the body of the INBOX message {uid}; the body is ImapMailRequest, as for the inbox.
func (s *Server) postImapMessage(w http.ResponseWriter, r *http.Request, _ int64) {
	n, err := strconv.ParseUint(r.PathValue("uid"), 10, 32)
	if err != nil || n == 0 {
		http.Error(w, "invalid message id", http.StatusBadRequest)
		return
	}
	var body MailBody
	if serveImap(w, r, func(conn net.Conn, req ImapMailRequest) (err error) {
		body, err = readImapMessage(conn, req.Username, req.Password, imap.UID(n))
		return err
	}) {
		writeMailBody(w, body)
	}
}

// serveImap reads the request, connects and runs read on the deadline-bounded connection. It answers
// every failure itself; true means read succeeded and the caller writes the result.
func serveImap(w http.ResponseWriter, r *http.Request, read func(conn net.Conn, req ImapMailRequest) error) bool {
	req, ok := readImapMailRequest(w, r)
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), imapTimeout)
	defer cancel()
	conn, err := imapNet.connect(ctx, req.Host)
	if errors.Is(err, errMailHostNotAllowed) {
		http.Error(w, "mail host not allowed", http.StatusBadRequest)
		return false
	}
	if err != nil {
		log.Print("imap mail: upstream failure")
		http.Error(w, "mail upstream error", http.StatusBadGateway)
		return false
	}
	deadline, _ := ctx.Deadline()
	bounded := deadlineConn{Conn: conn, limit: deadline}
	_ = bounded.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	err = read(bounded, req)
	switch {
	case err == nil:
		return true
	case errors.Is(err, errImapLoginRejected):
		log.Print("imap mail: login rejected")
		http.Error(w, "mail login failed", http.StatusForbidden)
	case errors.Is(err, errImapMessageNotFound):
		http.Error(w, "mail not found", http.StatusNotFound)
	default:
		log.Print("imap mail: upstream failure")
		http.Error(w, "mail upstream error", http.StatusBadGateway)
	}
	return false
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

// imapLogin greets and logs in; a NO to LOGIN is errImapLoginRejected.
func imapLogin(conn net.Conn, username, password string) (*imapclient.Client, error) {
	// go-message/charset (golang.org/x/text) decodes EUC-KR, ks_c_5601-1987 and other
	// legacy charsets in encoded words, common in Korean mail.
	c := imapclient.New(conn, &imapclient.Options{WordDecoder: &mime.WordDecoder{CharsetReader: charset.Reader}})
	if err := c.WaitGreeting(); err != nil {
		_ = c.Close()
		return nil, err
	}
	if err := c.Login(username, password).Wait(); err != nil {
		_ = c.Close()
		var imapErr *imap.Error
		if errors.As(err, &imapErr) && imapErr.Type == imap.StatusResponseTypeNo {
			return nil, errImapLoginRejected
		}
		return nil, err
	}
	return c, nil
}

// readImapInbox logs in and reads the newest INBOX summaries without changing anything:
// STATUS before EXAMINE (read-only select), FETCH of UID, FLAGS and ENVELOPE, then
// BODYSTRUCTURE and a BODY.PEEK partial of one text part per message for the preview,
// so no \Seen flag is ever set.
func readImapInbox(conn net.Conn, username, password string) (MailBox, error) {
	c, err := imapLogin(conn, username, password)
	if err != nil {
		return MailBox{}, err
	}
	defer c.Close()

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
		var uids imap.UIDSet
		for _, msg := range fetched {
			if msg.UID != 0 {
				uids.AddNum(msg.UID)
			}
		}
		previews := imapPreviews(c, uids)
		for _, msg := range fetched {
			if msg.UID == 0 || len(box.Messages) == mailMessageLimit {
				continue
			}
			m := imapMessage(msg)
			m.Preview = previews[msg.UID]
			box.Messages = append(box.Messages, m)
		}
	}
	_ = c.Logout().Wait()
	return box, nil
}

// imapPreviewBytes is how much of one body part a preview reads (BODY.PEEK partial fetch).
const imapPreviewBytes = 4096

// imapBodyBytes is how much of the body part an opened message reads: enough transfer-encoded
// bytes (base64 adds a third plus line breaks) for mailBodyMaxBytes of content.
const imapBodyBytes = 6 << 20

// imapTextPart is the body part a preview or an opened message is read from.
type imapTextPart struct {
	path     []int
	html     bool
	encoding string
	charset  string
}

// readImapMessage logs in and reads the body of the INBOX message uid without changing anything:
// EXAMINE (read-only select), UID FETCH of BODYSTRUCTURE, then BODY.PEEK of its text/html part
// (else its text/plain part), so no \Seen flag is set. Attachments are never fetched.
// A UID that is not in INBOX is errImapMessageNotFound.
func readImapMessage(conn net.Conn, username, password string, uid imap.UID) (MailBody, error) {
	c, err := imapLogin(conn, username, password)
	if err != nil {
		return MailBody{}, err
	}
	defer c.Close()
	if _, err := c.Select("INBOX", &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
		return MailBody{}, err
	}
	uids := imap.UIDSetNum(uid)
	structures, err := c.Fetch(uids, &imap.FetchOptions{BodyStructure: &imap.FetchItemBodyStructure{Extended: true}}).Collect()
	if err != nil {
		return MailBody{}, err
	}
	i := slices.IndexFunc(structures, func(msg *imapclient.FetchMessageBuffer) bool { return msg.UID == uid && msg.BodyStructure != nil })
	if i < 0 {
		return MailBody{}, errImapMessageNotFound
	}
	body := MailBody{ContentType: "text"}
	part, ok := imapBodyPart(structures[i].BodyStructure, true)
	if !ok {
		_ = c.Logout().Wait()
		return body, nil
	}
	section := &imap.FetchItemBodySection{Part: part.path, Peek: true, Partial: &imap.SectionPartial{Size: imapBodyBytes}}
	cmd := c.Fetch(uids, &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{section}})
	var raw []byte
	for msg := cmd.Next(); msg != nil; msg = cmd.Next() {
		var got imap.UID
		var data []byte
		for item := msg.Next(); item != nil; item = msg.Next() {
			switch item := item.(type) {
			case imapclient.FetchItemDataUID:
				got = item.UID
			case imapclient.FetchItemDataBodySection:
				if item.Literal != nil && item.Literal.Size() <= imapBodyBytes && item.MatchCommand(section) {
					data = make([]byte, item.Literal.Size())
					if _, err := io.ReadFull(item.Literal, data); err != nil {
						data = nil
					}
				}
			}
		}
		if got == uid && data != nil {
			raw = data
		}
	}
	if err := cmd.Close(); err != nil {
		return MailBody{}, err
	}
	if raw == nil {
		return MailBody{}, errImapMessageNotFound
	}
	if part.html {
		body.ContentType = "html"
	}
	body.Content = imapPartDecode(raw, part)
	if part.html {
		body.Images = imapInlineImages(c, uids, uid, structures[i].BodyStructure, body.Content)
	}
	_ = c.Logout().Wait()
	return body, nil
}

// imapInlineImages reads the image parts with a Content-ID that the HTML references, with BODY.PEEK
// in one UID FETCH. A failure only leaves the images out.
func imapInlineImages(c *imapclient.Client, uids imap.UIDSet, uid imap.UID, bs imap.BodyStructure, html string) []MailImage {
	images := newMailImages(html)
	type inline struct {
		section            *imap.FetchItemBodySection
		id, kind, encoding string
	}
	var wanted []inline
	budget := 0
	bs.Walk(func(path []int, part imap.BodyStructure) bool {
		single, ok := part.(*imap.BodyStructureSinglePart)
		if !ok {
			return true
		}
		// Base64 carries three bytes in four; count the decoded size against the budget.
		size := int(single.Size) * 3 / 4
		kind := strings.ToLower(single.Type) + "/" + strings.ToLower(single.Subtype)
		if len(wanted) < mailInlineImageLimit && images.wants(single.ID, kind, budget+size) {
			budget += size
			wanted = append(wanted, inline{
				section: &imap.FetchItemBodySection{Part: slices.Clone(path), Peek: true},
				id:      single.ID, kind: kind, encoding: strings.ToLower(single.Encoding),
			})
		}
		return false
	})
	if len(wanted) == 0 {
		return nil
	}
	sections := make([]*imap.FetchItemBodySection, len(wanted))
	for i, w := range wanted {
		sections[i] = w.section
	}
	cmd := c.Fetch(uids, &imap.FetchOptions{BodySection: sections})
	// Encoded parts are at most a third larger than their decoded bytes, plus line breaks; the total
	// read stays within that bound whatever sizes the server declared in BODYSTRUCTURE.
	remaining := int64(mailInlineBytesMax * 3 / 2)
	for msg := cmd.Next(); msg != nil; msg = cmd.Next() {
		var got imap.UID
		found := map[int][]byte{}
		for item := msg.Next(); item != nil; item = msg.Next() {
			switch item := item.(type) {
			case imapclient.FetchItemDataUID:
				got = item.UID
			case imapclient.FetchItemDataBodySection:
				if item.Literal == nil || item.Literal.Size() > remaining {
					continue
				}
				remaining -= item.Literal.Size()
				for i, w := range wanted {
					if item.MatchCommand(w.section) {
						raw := make([]byte, item.Literal.Size())
						if _, err := io.ReadFull(item.Literal, raw); err == nil {
							found[i] = raw
						}
						break
					}
				}
			}
		}
		if got != uid {
			continue
		}
		for i, w := range wanted {
			if data, ok := imapTransferDecode(found[i], w.encoding); ok {
				images.add(w.id, w.kind, data)
			}
		}
	}
	if cmd.Close() != nil {
		return nil
	}
	return images.list
}

// imapPreviews reads the start of each message's text part, keyed by UID. It never fails the
// request: any FETCH or decode failure only leaves those previews empty. Bodies are read with
// BODY.PEEK only, so no \Seen flag is set.
func imapPreviews(c *imapclient.Client, uids imap.UIDSet) map[imap.UID]string {
	if len(uids) == 0 {
		return nil
	}
	// Keep envelope results even if BODYSTRUCTURE is malformed, and use stable UIDs
	// so an EXPUNGE between commands cannot switch the messages being previewed.
	structures, err := c.Fetch(uids, &imap.FetchOptions{BodyStructure: &imap.FetchItemBodyStructure{Extended: true}}).Collect()
	if err != nil {
		return nil
	}
	parts := make(map[imap.UID]imapTextPart, len(structures))
	// Messages whose text part has the same path share one UID FETCH.
	type group struct {
		path []int
		uids imap.UIDSet
	}
	var groups []group
	for _, msg := range structures {
		if msg.UID == 0 || msg.BodyStructure == nil {
			continue
		}
		part, ok := imapBodyPart(msg.BodyStructure, false)
		if !ok {
			continue
		}
		parts[msg.UID] = part
		i := slices.IndexFunc(groups, func(g group) bool { return slices.Equal(g.path, part.path) })
		if i < 0 {
			i = len(groups)
			groups = append(groups, group{path: part.path})
		}
		groups[i].uids.AddNum(msg.UID)
	}
	previews := make(map[imap.UID]string, len(parts))
	for _, g := range groups {
		section := &imap.FetchItemBodySection{Part: g.path, Peek: true, Partial: &imap.SectionPartial{Size: imapPreviewBytes}}
		cmd := c.Fetch(g.uids, &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{section}})
		for msg := cmd.Next(); msg != nil; msg = cmd.Next() {
			var uid imap.UID
			var raw []byte
			for item := msg.Next(); item != nil; item = msg.Next() {
				switch item := item.(type) {
				case imapclient.FetchItemDataUID:
					uid = item.UID
				case imapclient.FetchItemDataBodySection:
					if item.Literal != nil && item.Literal.Size() <= imapPreviewBytes && item.MatchCommand(section) {
						raw = make([]byte, item.Literal.Size())
						if _, err := io.ReadFull(item.Literal, raw); err != nil {
							raw = nil
						}
					}
				}
			}
			if part, ok := parts[uid]; ok && raw != nil {
				previews[uid] = mailPreview(imapPartText(raw, part))
			}
		}
		if err := cmd.Close(); err != nil {
			for uid := range parts {
				if g.uids.Contains(uid) {
					delete(previews, uid)
				}
			}
		}
	}
	return previews
}

// imapBodyPart picks the first leaf of the preferred text subtype (html when preferHTML, else
// plain), else the first leaf of the other one, skipping attachments.
func imapBodyPart(bs imap.BodyStructure, preferHTML bool) (imapTextPart, bool) {
	var selected imapTextPart
	bs.Walk(func(path []int, part imap.BodyStructure) bool {
		if selected.path != nil && selected.html == preferHTML {
			return false
		}
		if d := part.Disposition(); d != nil && strings.EqualFold(d.Value, "attachment") {
			return false
		}
		single, ok := part.(*imap.BodyStructureSinglePart)
		if !ok {
			return true
		}
		if !strings.EqualFold(single.Type, "text") {
			return false
		}
		isHTML := strings.EqualFold(single.Subtype, "html")
		if (!isHTML && !strings.EqualFold(single.Subtype, "plain")) || (selected.path != nil && isHTML != preferHTML) {
			return false
		}
		selected = imapTextPart{path: slices.Clone(path), html: isHTML, encoding: strings.ToLower(single.Encoding), charset: single.Params["charset"]}
		return true
	})
	return selected, selected.path != nil
}

// imapPartText decodes the (possibly cut-off) start of a body part into plain text.
func imapPartText(raw []byte, part imapTextPart) string {
	text := imapPartDecode(raw, part)
	if part.html {
		text = htmlToText(text)
	}
	return text
}

// imapPartDecode undoes the transfer encoding and charset of a (possibly cut-off) body part;
// an unknown transfer encoding reads as empty.
func imapPartDecode(raw []byte, part imapTextPart) string {
	body, ok := imapTransferDecode(raw, part.encoding)
	if !ok {
		return ""
	}
	return charsetText(body, part.charset)
}

// imapTransferDecode undoes a (possibly cut-off) part's transfer encoding; false for an unknown one.
func imapTransferDecode(raw []byte, encoding string) ([]byte, bool) {
	switch encoding {
	case "base64":
		// Decode returns the bytes from complete quanta even if the last one is cut off.
		body := make([]byte, base64.StdEncoding.DecodedLen(len(raw)))
		n, _ := base64.StdEncoding.Decode(body, raw)
		return body[:n], true
	case "quoted-printable":
		// A cut-off or malformed escape ends decoding; what was decoded is kept.
		body, _ := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(raw)))
		return body, true
	case "", "7bit", "8bit", "binary":
		return raw, true
	}
	return nil, false
}

// A '>' within a quoted attribute does not close its tag. Drop unfinished attributes, too.
const htmlTagEnd = `(?:[^"'<>]|"[^"]*(?:"|\z)|'[^']*(?:'|\z))*(?:>|\z)`

var (
	// htmlHidden matches content that is never shown: comments, script, style and head,
	// including one left unterminated by the partial fetch.
	htmlHidden = regexp.MustCompile(`(?is)<!--.*?(?:-->|\z)|<script\b.*?(?:</script\s*>|\z)|<style\b.*?(?:</style\s*>|\z)|<head\b.*?(?:</head\s*>|\z)`)
	htmlBreak  = regexp.MustCompile(`(?i)</?(?:address|article|aside|blockquote|br|caption|center|dd|details|dialog|div|dl|dt|fieldset|figcaption|figure|footer|form|h[1-6]|header|hr|li|main|nav|ol|p|pre|section|table|tbody|td|th|thead|tr|ul)\b` + htmlTagEnd)
	htmlTag    = regexp.MustCompile(`(?i)(?:</?[a-z][a-z0-9:-]*|<!)` + htmlTagEnd)
)

// htmlToText reduces an HTML fragment to its visible text for a preview.
func htmlToText(s string) string {
	s = htmlHidden.ReplaceAllString(s, " ")
	s = htmlBreak.ReplaceAllString(s, " ")
	s = htmlTag.ReplaceAllString(s, "")
	return html.UnescapeString(s)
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
			m.FromAddress = from.Addr()
			if m.From = strings.TrimSpace(from.Name); m.From == "" {
				m.From = m.FromAddress
			}
		}
	}
	return m
}
