package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"dashboard/internal/testutil"
)

// useMailImageNet points the image fetcher at loopback (the test server's port and 80) and
// restores it afterwards. IP literals resolve to themselves, every name to 127.0.0.1.
func useMailImageNet(t *testing.T, port string) {
	t.Helper()
	savedNet, savedClient := mailImageNet, mailImageClient
	mailImageNet = mailImageNetwork{
		resolver: imapNetwork{
			lookup: func(_ context.Context, host string) ([]net.IPAddr, error) {
				if ip := net.ParseIP(host); ip != nil {
					return []net.IPAddr{{IP: ip}}, nil
				}
				return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
			},
			allowed: netip.Addr.IsLoopback,
		},
		ports: map[string]bool{port: true, "80": true},
	}
	mailImageClient = mailImageNet.client()
	t.Cleanup(func() { mailImageNet, mailImageClient = savedNet, savedClient })
}

func getMailImage(target string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/mail/image?url="+url.QueryEscape(target), nil)
	rec := httptest.NewRecorder()
	(&server{}).getMailImage(rec, req, 1)
	return rec
}

func TestMailImageProxy(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" || !strings.Contains(r.Header.Get("User-Agent"), "dashboard-mail-image") {
			http.Error(w, "leaked request headers", 400)
			return
		}
		switch r.URL.Path {
		case "/a.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("\x89PNG\r\n\x1a\npixels"))
		case "/jpg":
			w.Header().Set("Content-Type", "image/jpg")
			_, _ = w.Write([]byte("jpeg"))
		case "/svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte(`<svg onload="alert(1)"/>`))
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<script>alert(1)</script>"))
		case "/redirect":
			http.Redirect(w, r, "/a.png", http.StatusFound)
		case "/to-private":
			http.Redirect(w, r, "http://10.0.0.1/a.png", http.StatusFound)
		case "/to-port":
			http.Redirect(w, r, "http://127.0.0.1:1/a.png", http.StatusFound)
		case "/missing":
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	base, _ := url.Parse(upstream.URL)
	useMailImageNet(t, base.Port())

	for _, path := range []string{"/a.png", "/redirect"} {
		rec := getMailImage(upstream.URL + path)
		testutil.Expect(t, rec, http.StatusOK)
		if rec.Header().Get("Content-Type") != "image/png" || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") ||
			rec.Body.String() != "\x89PNG\r\n\x1a\npixels" {
			t.Fatalf("%s: headers %v body %q", path, rec.Header(), rec.Body.String())
		}
	}
	if rec := getMailImage(upstream.URL + "/jpg"); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("jpg alias: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	// Not a raster image, or not there: nothing of the upstream body is passed on.
	for _, path := range []string{"/svg", "/page", "/missing"} {
		rec := getMailImage(upstream.URL + path)
		testutil.Expect(t, rec, http.StatusBadGateway)
		if strings.Contains(rec.Body.String(), "alert") {
			t.Fatalf("%s: upstream body passed on", path)
		}
	}
	// Redirects to a non-public address or another port are refused like the URL itself.
	for _, target := range []string{
		upstream.URL + "/to-private", upstream.URL + "/to-port", "http://10.0.0.1/a.png", "http://[::ffff:10.0.0.1]/a.png",
		"http://127.0.0.1:1/a.png", "ftp://example.com/a.png", "javascript:alert(1)", "http://u:p@example.com/a.png", "/a.png", "",
	} {
		if rec := getMailImage(target); rec.Code != http.StatusBadRequest {
			t.Errorf("%q: status %d, want 400", target, rec.Code)
		}
	}
}

func TestMailImageRouteRequiresSession(t *testing.T) {
	s, _ := newTestServer(t, t.TempDir()+"/d.db")
	rec := httptest.NewRecorder()
	s.routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/mail/image?url=https%3A%2F%2Fexample.com%2Fa.png", nil))
	testutil.Expect(t, rec, http.StatusUnauthorized)
}
