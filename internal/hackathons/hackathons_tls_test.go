package hackathons

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func newTestCert(t *testing.T, tmpl *x509.Certificate, parent *testCA) *testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl.SerialNumber = big.NewInt(time.Now().UnixNano())
	tmpl.NotBefore = time.Now().Add(-time.Hour)
	tmpl.NotAfter = time.Now().Add(time.Hour)
	signer, signerKey := tmpl, key
	if parent != nil {
		signer, signerKey = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, signer, &key.PublicKey, signerKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &testCA{cert, key}
}

func newTestCA(t *testing.T, name string, parent *testCA) *testCA {
	return newTestCert(t, &x509.Certificate{
		Subject: pkix.Name{CommonName: name}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign,
	}, parent)
}

// leafOnlyServer serves TLS with a leaf for 127.0.0.1 signed by issuer and sends only the
// leaf (plus extra), naming aiaURL as its CA Issuers URL.
func leafOnlyServer(t *testing.T, issuer *testCA, aiaURL string, ip string, extra ...*x509.Certificate) *httptest.Server {
	t.Helper()
	leaf := newTestCert(t, &x509.Certificate{
		Subject: pkix.Name{CommonName: "leaf"}, IPAddresses: []net.IP{net.ParseIP(ip)},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature,
		IssuingCertificateURL: []string{aiaURL},
	}, issuer)
	chain := [][]byte{leaf.cert.Raw}
	for _, c := range extra {
		chain = append(chain, c.Raw)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: chain, PrivateKey: leaf.key}}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

// issuerServer serves cert's DER and counts requests.
func issuerServer(t *testing.T, cert *x509.Certificate) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write(cert.Raw)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func getVia(t *testing.T, client *http.Client, u string) error {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, u, nil)
	resp, err := client.Do(req)
	if err == nil {
		resp.Body.Close()
	}
	return err
}

func TestHackathonTransportCompletesChain(t *testing.T) {
	root := newTestCA(t, "root", nil)
	inter := newTestCA(t, "intermediate", root)
	roots := x509.NewCertPool()
	roots.AddCert(root.cert)
	oldRoots, oldAny := hackathonRoots, issuerAllowAnyAddress
	hackathonRoots, issuerAllowAnyAddress = roots, true
	t.Cleanup(func() { hackathonRoots, issuerAllowAnyAddress = oldRoots, oldAny })

	newClient := func() *http.Client { return &http.Client{Timeout: 5 * time.Second, Transport: newHackathonTransport()} }

	t.Run("missing intermediate is downloaded once", func(t *testing.T) {
		aia, hits := issuerServer(t, inter.cert)
		srv := leafOnlyServer(t, inter, aia.URL+"/inter.crt", "127.0.0.1")
		for range 2 {
			if err := getVia(t, newClient(), srv.URL); err != nil {
				t.Fatal(err)
			}
		}
		if hits.Load() != 1 {
			t.Errorf("issuer fetched %d times, want 1", hits.Load())
		}
	})

	t.Run("full chain needs no download", func(t *testing.T) {
		aia, hits := issuerServer(t, inter.cert)
		srv := leafOnlyServer(t, inter, aia.URL+"/full.crt", "127.0.0.1", inter.cert)
		if err := getVia(t, newClient(), srv.URL); err != nil {
			t.Fatal(err)
		}
		if hits.Load() != 0 {
			t.Errorf("issuer fetched %d times, want 0", hits.Load())
		}
	})

	t.Run("issuer from an untrusted root is refused", func(t *testing.T) {
		otherRoot := newTestCA(t, "other root", nil)
		otherInter := newTestCA(t, "other intermediate", otherRoot)
		aia, _ := issuerServer(t, otherInter.cert)
		u := aia.URL + "/other.crt"
		srv := leafOnlyServer(t, otherInter, u, "127.0.0.1")
		if err := getVia(t, newClient(), srv.URL); err == nil {
			t.Fatal("untrusted chain accepted")
		}
		if _, ok := issuerCache.Load(u); ok {
			t.Error("issuer of a refused chain was cached")
		}
	})

	t.Run("wrong server name is refused", func(t *testing.T) {
		aia, _ := issuerServer(t, inter.cert)
		srv := leafOnlyServer(t, inter, aia.URL+"/name.crt", "127.0.0.2")
		if err := getVia(t, newClient(), srv.URL); err == nil {
			t.Fatal("leaf for another address accepted")
		}
	})

	t.Run("unreachable issuer fails", func(t *testing.T) {
		srv := leafOnlyServer(t, inter, "http://127.0.0.1:1/none.crt", "127.0.0.1")
		if err := getVia(t, newClient(), srv.URL); err == nil {
			t.Fatal("chain without issuer accepted")
		}
	})
}

func TestIssuerAddressAllowed(t *testing.T) {
	cases := map[string]bool{
		"203.0.113.10:80":    true,
		"[2001:db8::1]:443":  true,
		"203.0.113.10:8080":  false,
		"127.0.0.1:80":       false,
		"10.0.0.5:80":        false,
		"192.168.1.2:443":    false,
		"100.88.225.5:80":    false, // tailnet
		"169.254.169.254:80": false,
		"[::1]:80":           false,
		"[fe80::1]:80":       false,
		"0.0.0.0:80":         false,
	}
	for addr, want := range cases {
		if got := issuerAddressAllowed(addr); got != want {
			t.Errorf("issuerAddressAllowed(%q) = %v, want %v", addr, got, want)
		}
	}
}
