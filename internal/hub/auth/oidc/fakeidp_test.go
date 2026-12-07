package oidc

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeIdP is an in-process OIDC issuer served over httptest TLS with a private
// CA. It speaks just enough of the protocol for the Hub: discovery, an
// authorization endpoint that redirects straight back (no user interface), a
// token endpoint that checks the PKCE verifier and the client secret, and a
// key set. Fields guarded by mu can be changed between sign-ins.
type fakeIdP struct {
	t   *testing.T
	srv *httptest.Server
	key *rsa.PrivateKey

	// CAFile is the path of a PEM file with the private CA that signed the
	// server certificate.
	CAFile string
	// ClientID and ClientSecret are what the token endpoint accepts.
	ClientID, ClientSecret string

	mu sync.Mutex
	// Claims are added to the ID token of the next sign-ins (on top of iss,
	// sub, aud, exp, iat and nonce).
	claims map[string]any
	// Subject is the sub claim.
	subject string
	// OmitIDToken makes the token endpoint answer without an id_token.
	omitIDToken bool
	// WrongNonce makes the ID token carry another nonce than the request.
	wrongNonce bool
	// RefreshToken is returned by the token endpoint when not empty.
	refreshToken string
	// TokenDelay delays the token endpoint.
	tokenDelay time.Duration
	// DiscoveryDelay delays the discovery document.
	discoveryDelay time.Duration
	// FailToken makes the token endpoint answer 500.
	failToken bool
	// NoBrowserSession makes a prompt=none authorization answer
	// login_required: the person has no session at the IdP.
	noBrowserSession bool
	// TokenURL, when not empty, replaces the token endpoint of the discovery
	// document.
	tokenURL string

	// The device grant (RFC 8628). noDevice leaves the device authorization
	// endpoint out of the discovery document; deviceURL, when not empty,
	// replaces it. deviceRefuse makes the device endpoint answer
	// unauthorized_client. deviceAnswers are the answers of the token
	// endpoint to the polls of a device code, in order, the last one
	// repeated: "pending", "slow_down", "access_denied", "expired_token",
	// "error" (500) or "ok" (the person signed in). badIDToken breaks the
	// signature of the ID token of an "ok" answer.
	noDevice     bool
	deviceURL    string
	deviceRefuse bool
	// devicePad, when set, is appended to the address (padURI) or to the
	// complete address of the device answer.
	devicePad, deviceCompletePad string
	deviceAnswers                []string
	badIDToken                   bool
	// basicOnly names only client_secret_basic in the discovery document and
	// refuses a client secret in the form.
	basicOnly bool
	// UserInfo answers userInfo plus sub, which is the subject unless
	// userInfoSub is set.
	userInfo    map[string]any
	userInfoSub string

	// Recorded: the form of the last device request, the device codes, the
	// polls of the token endpoint with a device code, the tokens of the last
	// "ok" answer (the access token of the last code exchange), and the
	// UserInfo requests with the bearer token of the last one.
	deviceForm  url.Values
	devices     map[string][]string
	devicePolls int
	// pollAuthHeader: a device poll carried an Authorization header.
	pollAuthHeader bool
	issued         []string
	userInfoHits   int
	userInfoToken  string

	codes     map[string]authRequest
	tokenHits int
}

// deviceGrantType is the grant type of a device token request.
const deviceGrantType = "urn:ietf:params:oauth:grant-type:device_code"

// fakeUserCode is the sign-in code of every device request.
const fakeUserCode = "WDJB-MJHT"

type authRequest struct {
	nonce, challenge, redirectURI string
}

func newFakeIdP(t *testing.T) *fakeIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIdP{
		t: t, key: key, ClientID: "minion", ClientSecret: "s3cret-for-tests",
		subject: "user-1", refreshToken: "rt-default", codes: map[string]authRequest{}, claims: map[string]any{},
		devices: map[string][]string{},
	}
	ca, caKey := newCA(t)
	leaf := newLeaf(t, ca, caKey)
	f.CAFile = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(f.CAFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw}), 0o600); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", f.discovery)
	mux.HandleFunc("GET /authorize", f.authorize)
	mux.HandleFunc("POST /token", f.token)
	mux.HandleFunc("GET /jwks", f.jwks)
	mux.HandleFunc("POST /device", f.device)
	mux.HandleFunc("GET /userinfo", f.userinfo)
	f.srv = httptest.NewUnstartedServer(mux)
	f.srv.TLS = &tls.Config{Certificates: []tls.Certificate{leaf}, MinVersion: tls.VersionTLS12}
	f.srv.StartTLS()
	t.Cleanup(f.srv.Close)
	return f
}

// Issuer is the issuer URL.
func (f *fakeIdP) Issuer() string { return f.srv.URL }

func (f *fakeIdP) set(fn func(f *fakeIdP)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *fakeIdP) discovery(w http.ResponseWriter, _ *http.Request) {
	f.mu.Lock()
	d := f.discoveryDelay
	f.mu.Unlock()
	time.Sleep(d)
	f.mu.Lock()
	tokenURL, noDevice, deviceURL, basicOnly := f.tokenURL, f.noDevice, f.deviceURL, f.basicOnly
	f.mu.Unlock()
	if tokenURL == "" {
		tokenURL = f.Issuer() + "/token"
	}
	doc := map[string]any{
		"issuer":                                f.Issuer(),
		"authorization_endpoint":                f.Issuer() + "/authorize",
		"token_endpoint":                        tokenURL,
		"jwks_uri":                              f.Issuer() + "/jwks",
		"userinfo_endpoint":                     f.Issuer() + "/userinfo",
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"code_challenge_methods_supported":      []string{"S256"},
	}
	if basicOnly {
		doc["token_endpoint_auth_methods_supported"] = []string{"client_secret_basic"}
	}
	if !noDevice {
		if deviceURL == "" {
			deviceURL = f.Issuer() + "/device"
		}
		doc["device_authorization_endpoint"] = deviceURL
	}
	writeJSON(w, doc)
}

func (f *fakeIdP) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("client_id") != f.ClientID || q.Get("response_type") != "code" ||
		q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" ||
		q.Get("state") == "" || q.Get("nonce") == "" || q.Get("redirect_uri") == "" {
		http.Error(w, "bad authorization request", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	noSession := f.noBrowserSession
	f.mu.Unlock()
	if q.Get("prompt") == "none" && noSession {
		u, _ := url.Parse(q.Get("redirect_uri"))
		v := u.Query()
		v.Set("error", "login_required")
		v.Set("state", q.Get("state"))
		u.RawQuery = v.Encode()
		http.Redirect(w, r, u.String(), http.StatusFound)
		return
	}
	code := randomHex()
	f.mu.Lock()
	f.codes[code] = authRequest{nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirectURI: q.Get("redirect_uri")}
	f.mu.Unlock()
	u, _ := url.Parse(q.Get("redirect_uri"))
	v := u.Query()
	v.Set("code", code)
	v.Set("state", q.Get("state"))
	u.RawQuery = v.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (f *fakeIdP) token(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.tokenHits++
	delay, fail := f.tokenDelay, f.failToken
	f.mu.Unlock()
	time.Sleep(delay)
	if fail {
		http.Error(w, "boom", http.StatusInternalServerError)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	id, secret, ok := r.BasicAuth()
	f.mu.Lock()
	basicOnly := f.basicOnly
	f.mu.Unlock()
	if !ok && (!basicOnly || f.ClientSecret == "") {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if u, err := url.QueryUnescape(id); err == nil {
		id = u
	}
	if u, err := url.QueryUnescape(secret); err == nil {
		secret = u
	}
	if id != f.ClientID || secret != f.ClientSecret {
		w.WriteHeader(http.StatusUnauthorized)
		writeJSON(w, map[string]string{"error": "invalid_client"})
		return
	}
	if r.PostForm.Get("grant_type") == deviceGrantType {
		if r.Header.Get("Authorization") != "" {
			f.mu.Lock()
			f.pollAuthHeader = true
			f.mu.Unlock()
		}
		f.deviceToken(w, r.PostForm.Get("device_code"))
		return
	}
	f.mu.Lock()
	req, found := f.codes[r.PostForm.Get("code")]
	delete(f.codes, r.PostForm.Get("code")) // a code is single use
	f.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if !found || r.PostForm.Get("redirect_uri") != req.redirectURI ||
		base64.RawURLEncoding.EncodeToString(sum[:]) != req.challenge {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "invalid_grant"})
		return
	}
	f.mu.Lock()
	at := "at-" + randomHex()
	f.issued = []string{at}
	resp := map[string]any{"access_token": at, "token_type": "Bearer", "expires_in": 300}
	if f.refreshToken != "" {
		resp["refresh_token"] = f.refreshToken
	}
	if !f.omitIDToken {
		nonce := req.nonce
		if f.wrongNonce {
			nonce = "another-nonce"
		}
		resp["id_token"] = f.signIDToken(nonce, f.subject, f.claims)
	}
	f.mu.Unlock()
	writeJSON(w, resp)
}

// clientAuthenticated reports whether the request carries the client id and
// secret, in the Authorization header or in the form.
func (f *fakeIdP) clientAuthenticated(r *http.Request) bool {
	id, secret, ok := r.BasicAuth()
	if !ok && (!f.basicOnly || f.ClientSecret == "") {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	return id == f.ClientID && secret == f.ClientSecret && (!f.basicOnly || r.PostForm.Get("client_secret") == "")
}

// device is the device authorization endpoint. Like a provider with a
// confidential client it requires the client secret.
func (f *fakeIdP) device(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deviceForm = r.PostForm
	if !f.clientAuthenticated(r) {
		w.WriteHeader(http.StatusUnauthorized)
		writeJSON(w, map[string]string{"error": "invalid_client"})
		return
	}
	if f.deviceRefuse {
		w.WriteHeader(http.StatusBadRequest)
		writeJSON(w, map[string]string{"error": "unauthorized_client", "error_description": "details about the client"})
		return
	}
	code := "dc-" + randomHex()
	answers := f.deviceAnswers
	if len(answers) == 0 {
		answers = []string{"ok"}
	}
	f.devices[code] = append([]string(nil), answers...)
	writeJSON(w, map[string]any{
		"device_code": code, "user_code": fakeUserCode,
		"verification_uri":          f.Issuer() + "/activate" + f.devicePad,
		"verification_uri_complete": f.Issuer() + "/activate?user_code=" + fakeUserCode + f.deviceCompletePad,
		"expires_in":                600, "interval": 1,
	})
}

// deviceToken answers a poll of the token endpoint with a device code.
func (f *fakeIdP) deviceToken(w http.ResponseWriter, code string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.devicePolls++
	answers, ok := f.devices[code]
	if !ok {
		jsonError(w, http.StatusBadRequest, "invalid_grant", "")
		return
	}
	answer := answers[0]
	if len(answers) > 1 {
		f.devices[code] = answers[1:]
	}
	switch answer {
	case "pending":
		jsonError(w, http.StatusBadRequest, "authorization_pending", "")
	case "slow_down", "access_denied", "expired_token":
		jsonError(w, http.StatusBadRequest, answer, "details about the person")
	case "error":
		http.Error(w, "boom", http.StatusInternalServerError)
	default:
		at, rt := "at-"+randomHex(), "rt-"+randomHex()
		resp := map[string]any{"access_token": at, "token_type": "Bearer", "expires_in": 300, "refresh_token": rt}
		f.issued = []string{at, rt}
		if !f.omitIDToken {
			idt := f.signIDToken("", f.subject, f.claims)
			if f.badIDToken {
				idt = idt[:len(idt)-4] + "AAAA"
			}
			resp["id_token"] = idt
			f.issued = append(f.issued, idt)
		}
		writeJSON(w, resp)
	}
}

// userinfo is the UserInfo endpoint. It accepts the access token of the last
// device answer or code exchange.
func (f *fakeIdP) userinfo(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.userInfoHits++
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	f.userInfoToken = token
	if !ok || len(f.issued) == 0 || token != f.issued[0] {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	sub := f.subject
	if f.userInfoSub != "" {
		sub = f.userInfoSub
	}
	answer := map[string]any{"sub": sub}
	for k, v := range f.userInfo {
		answer[k] = v
	}
	writeJSON(w, answer)
}

func (f *fakeIdP) jwks(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k1",
		"n": b64(f.key.N.Bytes()), "e": b64(big.NewInt(int64(f.key.E)).Bytes()),
	}}})
}

// signIDToken returns a signed RS256 ID token. The caller holds mu.
func (f *fakeIdP) signIDToken(nonce, sub string, extra map[string]any) string {
	return f.signWith(f.key, map[string]any{"iss": f.Issuer(), "aud": f.ClientID}, nonce, sub, extra)
}

func (f *fakeIdP) signWith(key *rsa.PrivateKey, base map[string]any, nonce, sub string, extra map[string]any) string {
	claims := map[string]any{"sub": sub, "nonce": nonce,
		"iat": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix()}
	for k, v := range base {
		claims[k] = v
	}
	for k, v := range extra {
		claims[k] = v
	}
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": "k1"})
	payload, _ := json.Marshal(claims)
	signing := b64(header) + "." + b64(payload)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		f.t.Fatal(err)
	}
	return signing + "." + b64(sig)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func randomHex() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return b64(b)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func newCA(t *testing.T) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Minion test private CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key
}

func newLeaf(t *testing.T, ca *x509.Certificate, caKey *ecdsa.PrivateKey) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "idp.test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, DNSNames: []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}
