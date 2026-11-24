package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"time"
)

// GET /api/mail/image?url=<http(s) URL>: a remote image of an opened mail, fetched by the server so
// the browser sends the sender no cookies, referrer or address. Only public addresses on ports 80 and
// 443 are reached (each redirect and each dial is checked), only raster image types are passed on,
// and the answer is sandboxed so it can never run as a page. Nothing here may log the URL.

const (
	mailImageMaxBytes  = 10 << 20
	mailImageTimeout   = 15 * time.Second
	mailImageRedirects = 3
	maxMailImageURL    = 4096
)

var errMailImageURL = errors.New("mail image url not allowed")

// mailImageNetwork is how image hosts are resolved, checked and reached.
// Tests swap it to reach an in-process server; production stays on public addresses, ports 80 and 443.
type mailImageNetwork struct {
	resolver imapNetwork // lookup, allowed and roots; its port is unused
	ports    map[string]bool
}

var mailImageNet = mailImageNetwork{
	resolver: imapNetwork{lookup: net.DefaultResolver.LookupIPAddr, allowed: publicMailAddr},
	ports:    map[string]bool{"80": true, "443": true},
}

var mailImageClient = mailImageNet.client()

// client dials only checked addresses (no second lookup, so DNS rebinding cannot swap them),
// never uses a proxy or cookie jar, and drops the Referer Go adds on redirects.
func (n mailImageNetwork) client() *http.Client {
	dialer := &net.Dialer{Timeout: mailImageTimeout}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil || !n.ports[port] {
				return nil, errMailImageURL
			}
			ip, err := n.resolver.resolve(ctx, host)
			if err != nil {
				return nil, err
			}
			return dialer.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), port))
		},
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: n.resolver.roots},
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  10 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		// Images are one-shot and hosts are chosen by mail senders: no idle connection outlives its request.
		DisableKeepAlives: true,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   mailImageTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= mailImageRedirects || !n.allowedURL(req.URL) {
				return errMailImageURL
			}
			req.Header.Del("Referer")
			return nil
		},
	}
}

// allowedURL accepts an absolute http(s) URL without credentials on an allowed port.
func (n mailImageNetwork) allowedURL(u *url.URL) bool {
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return false
	}
	return u.Port() == "" || n.ports[u.Port()]
}

func (s *Server) getMailImage(w http.ResponseWriter, r *http.Request, _ int64) {
	raw := r.URL.Query().Get("url")
	u, err := url.Parse(raw)
	if len(raw) > maxMailImageURL || err != nil || !mailImageNet.allowedURL(u) {
		http.Error(w, "invalid image url", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), mailImageTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		http.Error(w, "invalid image url", http.StatusBadRequest)
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; dashboard-mail-image)")
	req.Header.Set("Accept", "image/avif,image/webp,image/png,image/jpeg,image/gif;q=0.9,image/*;q=0.8")
	resp, err := mailImageClient.Do(req)
	if errors.Is(err, errMailImageURL) || errors.Is(err, errMailHostNotAllowed) {
		http.Error(w, "image host not allowed", http.StatusBadRequest)
		return
	}
	if err != nil {
		log.Print("mail image: upstream unavailable")
		http.Error(w, "image unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	contentType := mailImageType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || contentType == "" || resp.ContentLength > mailImageMaxBytes {
		http.Error(w, "image unavailable", http.StatusBadGateway)
		return
	}
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, max-age=86400")
	// A body without Content-Length is cut at the limit; a cut image only renders partly.
	_, _ = io.Copy(w, io.LimitReader(resp.Body, mailImageMaxBytes))
}
