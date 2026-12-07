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

// Login and logout hold the lock of the login file from reading it to writing
// or removing it: a logout waits while another command holds it, so that two
// overlapping commands cannot both sign out one key and leave another behind
// (v0.33.1, e4 followups 15).
func TestLoginLogoutWaitsForTheLockOfTheLoginFile(t *testing.T) {
	h := newLoginHub(t)
	file := filepath.Join(t.TempDir(), "login.json")
	deps := loginTestDeps(file, h.env())
	if code, out, errs := runLoginCmd(deps, "login", "--server", h.srv.URL); code != 0 {
		t.Fatalf("login: exit %d, %q %q", code, out, errs)
	}
	release, err := lockLoginFile(file, true)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() {
		code, _, _ := runLoginCmd(deps, "logout")
		done <- code
	}()
	select {
	case code := <-done:
		release()
		t.Fatalf("logout ran while another command held the lock (exit %d)", code)
	case <-time.After(300 * time.Millisecond):
	}
	if _, keys := h.state(); keys != 1 {
		t.Fatalf("valid keys while the lock is held = %d", keys)
	}
	release()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("logout: exit %d", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("logout did not go on after the lock was released")
	}
	if _, keys := h.state(); keys != 0 {
		t.Fatalf("valid keys after logout = %d", keys)
	}
}

// Signing in again to the same Hub, spelt another way (a trailing slash),
// keeps the command's TLS flags for the revocation of the earlier key: it is
// the same Hub, whose trust the flags name (v0.33.1 gate, finding 10).
func TestLoginAgainAtTheSameHubSpeltAnotherWayKeepsTheFlags(t *testing.T) {
	b := newLoginHubOwnCert(t)
	file := filepath.Join(t.TempDir(), "login.json")
	deps := loginTestDeps(file, map[string]string{})
	if code, out, errs := runLoginCmd(deps, "login", "--server", b.srv.URL, "--"+flagHubCAFile, b.caFile); code != 0 {
		t.Fatalf("first login: exit %d, %q %q", code, out, errs)
	}
	first := readSignIn(t, file)
	if code, out, errs := runLoginCmd(deps, "login", "--server", b.srv.URL+"/", "--"+flagHubCAFile, b.caFile); code != 0 {
		t.Fatalf("second login with a trailing slash: exit %d, %q %q", code, out, errs)
	}
	if b.valid(first.Key) {
		t.Fatal("the earlier key is still valid")
	}
	if second := readSignIn(t, file); second.Key == first.Key || !b.valid(second.Key) {
		t.Fatal("the new key was not kept")
	}
}

func TestSameLoginHub(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"https://hub.example", "https://hub.example/", true},
		{"https://Hub.Example", "HTTPS://hub.example", true},
		{"https://hub.example:443/", "https://hub.example", true},
		{"https://hub.example/minion", "https://hub.example/minion/", true},
		{"https://hub.example/a", "https://hub.example/b", false},
		{"https://hub.example", "https://hub.example:8443", false},
		{"https://hub.example", "https://other.example", false},
		{"https://[2001:db8::1]/", "https://[2001:DB8::1]", true},
		{"", "https://hub.example", false},
	} {
		if got := sameLoginHub(c.a, c.b); got != c.same {
			t.Errorf("sameLoginHub(%q, %q) = %v, want %v", c.a, c.b, got, c.same)
		}
	}
}
