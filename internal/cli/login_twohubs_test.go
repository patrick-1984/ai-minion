package cli

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// newLoginHubOwnCert is newLoginHub with a certificate of its own, which the
// CA file of another test Hub does not accept (httptest servers share one).
func newLoginHubOwnCert(t *testing.T) *loginHub {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "hub-b.example"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: true,
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}, DNSNames: []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	h := &loginHub{keys: map[string]string{}}
	h.srv = httptest.NewUnstartedServer(http.HandlerFunc(h.serve))
	h.srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}
	h.srv.StartTLS()
	t.Cleanup(h.srv.Close)
	h.caFile = filepath.Join(t.TempDir(), "ca.pem")
	mustWrite(t, h.caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	h.view = api.CLISignInView{Method: api.CLISignInPage, URL: h.srv.URL + "/login/cli/s", Code: "K7QF-9XTM",
		ExpiresAt: ops.Timestamp(time.Now().Add(15 * time.Minute))}
	return h
}

// Signing in to another Hub signs out the earlier sign-in with the trust
// saved for the earlier Hub: the TLS flags of the command name the new Hub
// only (v0.33.1, e4 followups 16).
func TestLoginAgainAtAnotherHubKeepsTheTrustOfTheEarlierHub(t *testing.T) {
	a, b := newLoginHub(t), newLoginHubOwnCert(t)
	file := filepath.Join(t.TempDir(), "login.json")
	deps := loginTestDeps(file, a.env())
	if code, out, errs := runLoginCmd(deps, "login", "--server", a.srv.URL); code != 0 {
		t.Fatalf("login at A: exit %d, %q %q", code, out, errs)
	}
	first := readSignIn(t, file)
	if code, out, errs := runLoginCmd(deps, "login", "--server", b.srv.URL, "--"+flagHubCAFile, b.caFile); code != 0 {
		t.Fatalf("login at B: exit %d, %q %q", code, out, errs)
	}
	if a.valid(first.Key) {
		t.Fatal("the key of the earlier sign-in at A is still valid")
	}
	if got := readSignIn(t, file); got.HubURL != b.srv.URL {
		t.Fatalf("the login file names %q", got.HubURL)
	}
}
