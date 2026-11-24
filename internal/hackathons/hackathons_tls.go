package hackathons

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"sync"
	"syscall"
	"time"
)

// Some contest sites (All-Con) send only their own certificate, without the intermediate
// that links it to a trusted root. Browsers and Windows download the missing issuer from
// the certificate's Authority Information Access URL; Go on Linux does not, so every
// request failed. hackathonTransport does the same download, then verifies the chain
// against the system roots and the server name exactly as the default verifier does.

const maxIssuerCertBody = 64 << 10

// hackathonRoots is the trust store; nil means the system roots. Replaced in tests.
var hackathonRoots *x509.CertPool

// issuerClient fetches issuer certificates. CA Issuers URLs are plain http by design; what
// it returns is only ever used as an intermediate, so it cannot make an untrusted chain valid.
// The URL comes from a certificate not yet trusted, so only public addresses on ports 80
// and 443 are dialed and redirects are not followed.
var issuerClient = &http.Client{
	Timeout: 5 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
	Transport: &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout: 5 * time.Second,
			Control: func(_, address string, _ syscall.RawConn) error {
				if !issuerAddressAllowed(address) {
					return errors.New("issuer address not allowed")
				}
				return nil
			},
		}).DialContext,
	},
}

// issuerAllowAnyAddress lets tests fetch issuers from httptest servers on loopback.
var issuerAllowAnyAddress = false

func issuerAddressAllowed(address string) bool {
	if issuerAllowAnyAddress {
		return true
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil || (port != "80" && port != "443") {
		return false
	}
	ip := net.ParseIP(host)
	// 100.64.0.0/10 (shared address space) holds the tailnet, which IsPrivate does not cover.
	return ip != nil && ip.IsGlobalUnicast() && !ip.IsPrivate() && !sharedAddressSpace.Contains(ip)
}

var sharedAddressSpace = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// issuerCache keeps issuers by URL once a chain verified with them, so a source pays for
// the download once.
var issuerCache sync.Map // string -> *x509.Certificate

func newHackathonTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	// Direct HTTPS connections only; a proxied one (HTTPS_PROXY) keeps the default verifier.
	t.DialTLSContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		raw, err := dialer.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		conn := tls.Client(raw, &tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: host,
			NextProtos: []string{"http/1.1"},
			// Verification is not skipped: VerifyConnection runs it against the dialed
			// host. (ConnectionState.ServerName is empty for an IP address, so it is not used.)
			InsecureSkipVerify: true,
			VerifyConnection:   func(cs tls.ConnectionState) error { return verifyHackathonConn(ctx, cs, host) },
		})
		if err := conn.HandshakeContext(ctx); err != nil {
			raw.Close()
			return nil, err
		}
		return conn, nil
	}
	return t
}

func verifyHackathonConn(ctx context.Context, cs tls.ConnectionState, host string) error {
	if len(cs.PeerCertificates) == 0 || host == "" {
		return errors.New("tls: no peer certificate or host")
	}
	leaf := cs.PeerCertificates[0]
	inter := x509.NewCertPool()
	for _, c := range cs.PeerCertificates[1:] {
		inter.AddCert(c)
	}
	opts := x509.VerifyOptions{Roots: hackathonRoots, DNSName: host, Intermediates: inter}
	_, err := leaf.Verify(opts)
	var unknown x509.UnknownAuthorityError
	if err == nil || !errors.As(err, &unknown) {
		return err
	}
	// Only the issuer of the last certificate sent is missing. Real CA certificates name one
	// CA Issuers URL; only the first is tried.
	last := cs.PeerCertificates[len(cs.PeerCertificates)-1]
	if len(last.IssuingCertificateURL) == 0 {
		return err
	}
	u := last.IssuingCertificateURL[0]
	issuer, cached := loadIssuer(u)
	if !cached {
		if issuer = fetchIssuer(ctx, u); issuer == nil {
			return err
		}
	}
	inter.AddCert(issuer)
	if _, err = leaf.Verify(opts); err != nil {
		return err
	}
	if !cached {
		issuerCache.Store(u, issuer)
	}
	return nil
}

// loadIssuer returns the cached issuer of u unless it has expired.
func loadIssuer(u string) (*x509.Certificate, bool) {
	v, ok := issuerCache.Load(u)
	if !ok {
		return nil, false
	}
	cert := v.(*x509.Certificate)
	if time.Now().After(cert.NotAfter) {
		issuerCache.Delete(u)
		return nil, false
	}
	return cert, true
}

// fetchIssuer downloads the CA certificate at u; nil when it fails.
func fetchIssuer(ctx context.Context, u string) *x509.Certificate {
	parsed, err := url.Parse(u)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil
	}
	resp, err := issuerClient.Do(req)
	if err != nil {
		log.Printf("hackathons: issuer download failed")
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		log.Printf("hackathons: issuer download status %d", resp.StatusCode)
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxIssuerCertBody+1))
	if err != nil || len(body) > maxIssuerCertBody {
		log.Printf("hackathons: issuer download bad body")
		return nil
	}
	cert, err := x509.ParseCertificate(body) // CA Issuers serve DER (RFC 5280 4.2.2.1)
	if err != nil || !cert.IsCA {
		log.Printf("hackathons: issuer download not a CA certificate")
		return nil
	}
	return cert
}
