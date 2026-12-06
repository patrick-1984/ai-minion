//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/oidc"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/hubid/hubidtest"
	"github.com/patrick-1984/ai-minion/internal/hub/server"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/testutil/hubstore"
	"github.com/patrick-1984/ai-minion/internal/transport"
	wagent "github.com/patrick-1984/ai-minion/internal/worker/agent"
	wstore "github.com/patrick-1984/ai-minion/internal/worker/store"
)

// TestCompatE2 holds the rows of the compatibility table for epic E2
// (self-registration; G11), against the Hub built from its own modules, a
// fake identity provider and the real Worker registration of this release:
//
//   - with a provider that allows the device grant for the Hub's application,
//     a Worker registers with the provider's device page: it shows the
//     provider's address and sign-in code, the Hub gets the sign-in from the
//     provider, the Worker shows the account and the confirmation code and
//     asks nothing, an admin approves, the Worker is welcomed, and it then
//     connects as every enrolled Worker does;
//   - when device login fails at the provider, the sign-in runs on the Hub
//     page (the Hub's own OIDC login), with the same result;
//   - on a Hub without OIDC with local accounts on, a local account signs in
//     on the Hub page;
//   - at a Hub older than E2 a registration fails at the first frame with
//     the message that the Hub must be updated;
//   - the three operations of the pairing requests answer unsupported_op.
func TestCompatE2(t *testing.T) {
	t.Run("device sign-in at the provider, then the Hub page when device login fails", func(t *testing.T) {
		idp := newE2IdP(t)
		h := startE2Hub(t, idp)

		w := newE2Worker(t, h)
		v := w.until(t, func(v wagent.RegistrationView) bool { return v.State == proto.RegisterAwaitingApproval })
		first := w.views()[0]
		if first.Method != proto.SignInDevice || first.Address != idp.url()+"/activate" || first.SignInCode != e2UserCode ||
			first.AddressComplete != idp.url()+"/activate?user_code="+e2UserCode {
			t.Fatalf("the sign-in shown = %+v", first)
		}
		if v.Account != "alice@example.com" || v.ConfirmationCode == "" || v.ApproveURL == "" {
			t.Fatalf("the request shown = %+v", v)
		}
		h.approve(t, w)
		w.registered(t, h)

		idp.set(func(f *e2IdP) { f.deviceFails = true })
		p := newE2Worker(t, h)
		page := p.until(t, func(v wagent.RegistrationView) bool {
			return v.State == proto.RegisterAwaitingLogin && v.Method == proto.SignInPage
		})
		if !strings.HasPrefix(page.Address, h.url()+"/register/") || page.SignInCode != "" {
			t.Fatalf("the Hub page shown = %+v", page)
		}
		h.signInOnThePage(t, path.Base(page.Address))
		v = p.until(t, func(v wagent.RegistrationView) bool { return v.State == proto.RegisterAwaitingApproval })
		if v.Account != "alice@example.com" || v.ConfirmationCode == "" {
			t.Fatalf("the request shown = %+v", v)
		}
		h.approve(t, p)
		p.registered(t, h)

		// The operations of the pairing requests are gone.
		for _, op := range []string{"pairing_requests_list", "pairing_request_admit", "pairing_request_reject"} {
			if code, body := h.op(t, op, map[string]any{}); code == http.StatusOK || errCodeOf(body) != proto.CodeUnsupportedOp {
				t.Errorf("%s = %d %s", op, code, body)
			}
		}
	})

	t.Run("a local account on a Hub without OIDC", func(t *testing.T) {
		t.Setenv("MINION_REGISTRATION_LOCAL_ACCOUNTS", "true")
		h := startE2Hub(t, nil)
		w := newE2Worker(t, h)
		page := w.until(t, func(v wagent.RegistrationView) bool {
			return v.State == proto.RegisterAwaitingLogin && v.Method == proto.SignInPage
		})
		form := url.Values{"username": {e2Admin}, "password": {e2AdminPW}}
		resp, err := e2Visitor(t).PostForm(page.Address+"/signin", form)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		v := w.until(t, func(v wagent.RegistrationView) bool { return v.State == proto.RegisterAwaitingApproval })
		if v.Account != e2Admin || v.ConfirmationCode == "" {
			t.Fatalf("the request shown = %+v", v)
		}
		h.approve(t, w)
		w.registered(t, h)
	})

	t.Run("at a Hub older than E2 a registration fails at the first frame", func(t *testing.T) {
		old := newConnHub(t)
		st, dir := e2WorkerState(t)
		r, err := wagent.NewRegisterer(wagent.RegisterConfig{
			Enrollment: wagent.NewEnrollments(st, dir), HubURL: old.url(), Name: "build-box",
			ExpectHub: identity.MatcherOf(old.service().Identity().Fingerprint()),
		})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := r.Run(ctx); !errors.Is(err, wagent.ErrHubWithoutRegistration) {
			t.Fatalf("a registration at an old Hub: %v", err)
		}
	})
}

const (
	e2Admin    = "root"
	e2AdminPW  = "compat-e2-admin-password-1"
	e2UserCode = "WDJB-MJHT"
)

// e2Hub is the Hub built from its own modules, with an admin session.
type e2Hub struct {
	addr    string
	fpr     identity.Fingerprint
	browser *http.Client
	csrf    string
}

// startE2Hub starts the Hub from its own modules. With idp it signs in
// through the fake provider, which may register Workers of example.com;
// without it the Hub has no OIDC provider.
func startE2Hub(t *testing.T, idp *e2IdP) *e2Hub {
	t.Helper()
	t.Setenv("MINION_ADMIN_USERNAME", e2Admin)
	t.Setenv("MINION_ADMIN_PASSWORD", e2AdminPW)
	if idp != nil {
		secret := filepath.Join(t.TempDir(), "client-secret")
		if err := os.WriteFile(secret, []byte("compat-e2-client-secret\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("MINION_OIDC_ISSUER", idp.url())
		t.Setenv("MINION_OIDC_CLIENT_ID", "minion-hub")
		t.Setenv("MINION_OIDC_CLIENT_SECRET_FILE", secret)
		t.Setenv("MINION_OIDC_CA_FILE", idp.caFile)
		t.Setenv("MINION_OIDC_REGISTRATION_DOMAINS", "example.com")
	}
	dir := hubstore.Dir(t)
	root := hubidtest.Provision(t, dir)
	fpr, err := identity.FingerprintOf(root)
	if err != nil {
		t.Fatal(err)
	}
	srv := server.New(&server.Config{DataDir: dir, Listen: "127.0.0.1:0", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))},
		server.DefaultRegistry.Clone())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()
	select {
	case <-srv.Started():
	case err := <-done:
		cancel()
		t.Fatalf("the Hub did not start: %v", err)
	case <-time.After(30 * time.Second):
		cancel()
		t.Fatal("the Hub did not start")
	}
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run returned %v after shutdown", err)
			}
		case <-time.After(30 * time.Second):
			t.Error("the Hub did not stop")
		}
	})
	h := &e2Hub{addr: srv.Addr(), fpr: fpr, browser: e2Visitor(t)}
	b, _ := json.Marshal(map[string]string{"username": e2Admin, "password": e2AdminPW})
	resp, err := h.browser.Post(h.url()+"/auth/login", "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var login struct {
		CSRF string `json:"csrf_token"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&login) != nil || login.CSRF == "" {
		t.Fatalf("admin login = %d", resp.StatusCode)
	}
	h.csrf = login.CSRF
	return h
}

func (h *e2Hub) url() string { return "https://" + h.addr }

// e2Visitor is a browser with its own cookies.
func e2Visitor(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar, Timeout: 30 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec // self-signed test Hub and provider
}

// op calls a catalog operation as the admin.
func (h *e2Hub) op(t *testing.T, op string, args any) (int, []byte) {
	t.Helper()
	b, _ := json.Marshal(args)
	req, _ := http.NewRequest(http.MethodPost, h.url()+"/api/v1/ops/"+op, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(session.CSRFHeader, h.csrf)
	resp, err := h.browser.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

// signInOnThePage signs alice in for the request on the Hub page, as her
// browser does, without a Hub session: the click on the registration page
// (its address as the Referer), the Hub's OIDC login with the purpose
// register, the provider, the callback.
func (h *e2Hub) signInOnThePage(t *testing.T, requestID string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, h.url()+oidc.RegisterStartPath(oidc.DefaultProviderID, requestID), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Referer", h.url()+"/register/"+requestID)
	resp, err := e2Visitor(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "Registration requested for alice@example.com") {
		t.Fatalf("the sign-in on the Hub page = %d %s", resp.StatusCode, body)
	}
}

// approve approves the request of w as the admin, who sees it with the
// fingerprint of w's key and approves it without the confirmation code.
func (h *e2Hub) approve(t *testing.T, w *e2Worker) {
	t.Helper()
	code, body := h.op(t, ops.OpRegistrationRequestList, map[string]any{})
	var list ops.RegistrationRequestListResult
	if code != http.StatusOK || json.Unmarshal(body, &list) != nil {
		t.Fatalf("registration_request_list = %d %s", code, body)
	}
	fp := string(w.key(t).Fingerprint())
	for _, r := range list.Requests {
		if r.WorkerFingerprint != fp {
			continue
		}
		code, body = h.op(t, ops.OpRegistrationRequestApprove, ops.RegistrationRequestApproveArgs{ID: r.ID, WorkerFingerprint: fp})
		if code != http.StatusOK {
			t.Fatalf("registration_request_approve = %d %s", code, body)
		}
		return
	}
	t.Fatalf("the request of the Worker is not listed: %s", body)
}

// e2Worker is a Worker of this release that registers.
type e2Worker struct {
	enr  *wagent.Enrollments
	reg  *wagent.Registerer
	done chan struct{}
	res  wagent.RegisterResult
	err  error

	mu   sync.Mutex
	seen []wagent.RegistrationView
}

func e2WorkerState(t *testing.T) (*wstore.Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := wstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, dir
}

// newE2Worker starts the registration of a new Worker at h. The person gave
// the Hub's fingerprint: the test Hub has no certificate this computer
// trusts.
func newE2Worker(t *testing.T, h *e2Hub) *e2Worker {
	t.Helper()
	st, dir := e2WorkerState(t)
	return runE2Registration(t, h, wagent.NewEnrollments(st, dir), identity.MatcherOf(h.fpr))
}

// runE2Registration starts the registration of the Worker state enr at h,
// with the Hub fingerprint expect the person gave (the zero value: none).
func runE2Registration(t *testing.T, h *e2Hub, enr *wagent.Enrollments, expect identity.FingerprintMatcher) *e2Worker {
	t.Helper()
	w := &e2Worker{enr: enr, done: make(chan struct{})}
	r, err := wagent.NewRegisterer(wagent.RegisterConfig{
		Enrollment: w.enr, HubURL: h.url(), Name: "build-box", ExpectHub: expect,
	})
	if err != nil {
		t.Fatal(err)
	}
	w.reg = r
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(func() {
		cancel()
		<-w.done
	})
	go func() {
		defer close(w.done)
		w.res, w.err = r.Run(ctx)
	}()
	go w.follow(ctx)
	return w
}

// follow records every view of the registration.
func (w *e2Worker) follow(ctx context.Context) {
	st := w.reg.Status()
	for {
		ch := st.Changed()
		if v, ok := st.Current(); ok {
			w.mu.Lock()
			if n := len(w.seen); n == 0 || !sameView(w.seen[n-1], v) {
				w.seen = append(w.seen, v)
			}
			w.mu.Unlock()
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return
		case <-w.done:
			return
		}
	}
}

func sameView(a, b wagent.RegistrationView) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func (w *e2Worker) views() []wagent.RegistrationView {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]wagent.RegistrationView(nil), w.seen...)
}

// until waits for a view that cond accepts and returns it.
func (w *e2Worker) until(t *testing.T, cond func(wagent.RegistrationView) bool) wagent.RegistrationView {
	t.Helper()
	var found wagent.RegistrationView
	eventually(t, "the registration to show the state", func() bool {
		for _, v := range w.views() {
			if cond(v) {
				found = v
				return true
			}
		}
		return false
	})
	return found
}

func (w *e2Worker) key(t *testing.T) *identity.Key {
	t.Helper()
	k, err := w.enr.LoadKey()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// registered waits for the end of the registration, which must be the
// welcome, and connects the Worker again as every enrolled Worker does.
func (w *e2Worker) registered(t *testing.T, h *e2Hub) {
	t.Helper()
	select {
	case <-w.done:
	case <-time.After(30 * time.Second):
		t.Fatal("the registration did not end after the approval")
	}
	if w.err != nil || w.res.Enrollment.WorkerID == "" || w.res.Enrollment.Owner != e2Admin {
		t.Fatalf("registration = %+v, %v", w.res, w.err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := transport.Dial(ctx, h.url())
	if err != nil {
		t.Fatal(err)
	}
	res, err := transport.WorkerHandshake(conn, transport.WorkerConfig{
		Key: w.key(t), Name: "build-box", Mode: transport.ModeConnect, Pin: w.res.Enrollment.Pin, Ops: []string{"send_text"}, Timeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatalf("connect handshake: %v", err)
	}
	defer func() { _ = res.Channel.Close() }()
	if typ, body := readFrame(t, res.Channel); typ != proto.TypeWelcome {
		t.Fatalf("connect answer = %s %s", typ, body)
	}
}

func errCodeOf(body []byte) proto.Code {
	var env struct {
		Error struct {
			Code proto.Code `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &env)
	return env.Error.Code
}

// e2IdP is a fake OpenID provider over TLS: discovery, an authorization
// endpoint that signs alice in at once, the token endpoint for the code and
// the device grant, the device authorization endpoint and the key set. Its
// ID tokens name alice@example.com, verified.
type e2IdP struct {
	srv    *httptest.Server
	key    *rsa.PrivateKey
	caFile string

	mu          sync.Mutex
	deviceFails bool
	// holdDevice keeps a device sign-in pending (nobody signed in yet).
	holdDevice bool
	nonces     map[string]string // authorization code -> nonce
	devices    map[string]bool
}

func newE2IdP(t *testing.T) *e2IdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &e2IdP{key: key, nonces: map[string]string{}, devices: map[string]bool{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", f.discovery)
	mux.HandleFunc("GET /authorize", f.authorize)
	mux.HandleFunc("POST /token", f.token)
	mux.HandleFunc("POST /device", f.device)
	mux.HandleFunc("GET /jwks", f.jwks)
	f.srv = httptest.NewTLSServer(mux)
	t.Cleanup(f.srv.Close)
	f.caFile = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(f.caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *e2IdP) url() string { return f.srv.URL }

func (f *e2IdP) set(fn func(*e2IdP)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *e2IdP) discovery(w http.ResponseWriter, _ *http.Request) {
	e2JSON(w, http.StatusOK, map[string]any{
		"issuer": f.url(), "authorization_endpoint": f.url() + "/authorize", "token_endpoint": f.url() + "/token",
		"jwks_uri": f.url() + "/jwks", "device_authorization_endpoint": f.url() + "/device",
		"id_token_signing_alg_values_supported": []string{"RS256"}, "response_types_supported": []string{"code"},
		"subject_types_supported": []string{"public"}, "code_challenge_methods_supported": []string{"S256"},
	})
}

func (f *e2IdP) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	code := e2Random()
	f.set(func(f *e2IdP) { f.nonces[code] = q.Get("nonce") })
	u, err := url.Parse(q.Get("redirect_uri"))
	if err != nil {
		http.Error(w, "bad redirect_uri", http.StatusBadRequest)
		return
	}
	v := u.Query()
	v.Set("code", code)
	v.Set("state", q.Get("state"))
	u.RawQuery = v.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (f *e2IdP) device(w http.ResponseWriter, _ *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deviceFails {
		e2JSON(w, http.StatusBadRequest, map[string]string{"error": "unauthorized_client"})
		return
	}
	code := "dc-" + e2Random()
	f.devices[code] = true
	e2JSON(w, http.StatusOK, map[string]any{
		"device_code": code, "user_code": e2UserCode, "verification_uri": f.url() + "/activate",
		"verification_uri_complete": f.url() + "/activate?user_code=" + e2UserCode, "expires_in": 600, "interval": 1,
	})
}

// token answers the code of a sign-in on the Hub page and, at the first
// poll, the device code: alice signed in.
func (f *e2IdP) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	var nonce string
	ok := false
	if r.PostForm.Get("grant_type") == "urn:ietf:params:oauth:grant-type:device_code" {
		if f.holdDevice {
			f.mu.Unlock()
			e2JSON(w, http.StatusBadRequest, map[string]string{"error": "authorization_pending"})
			return
		}
		ok = f.devices[r.PostForm.Get("device_code")]
		delete(f.devices, r.PostForm.Get("device_code"))
	} else {
		nonce, ok = f.nonces[r.PostForm.Get("code")]
		delete(f.nonces, r.PostForm.Get("code"))
	}
	f.mu.Unlock()
	if !ok {
		e2JSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		return
	}
	e2JSON(w, http.StatusOK, map[string]any{"access_token": "at-" + e2Random(), "token_type": "Bearer", "expires_in": 300,
		"id_token": f.idToken(nonce)})
}

func (f *e2IdP) jwks(w http.ResponseWriter, _ *http.Request) {
	e2JSON(w, http.StatusOK, map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k1",
		"n": e2B64(f.key.N.Bytes()), "e": e2B64(big.NewInt(int64(f.key.E)).Bytes()),
	}}})
}

// idToken is an RS256 ID token of alice for the Hub's client.
func (f *e2IdP) idToken(nonce string) string {
	claims := map[string]any{"iss": f.url(), "aud": "minion-hub", "sub": "alice-1", "email": "alice@example.com", "email_verified": true,
		"iat": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix()}
	if nonce != "" {
		claims["nonce"] = nonce
	}
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": "k1"})
	payload, _ := json.Marshal(claims)
	signing := e2B64(header) + "." + e2B64(payload)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, sum[:])
	if err != nil {
		panic(err)
	}
	return signing + "." + e2B64(sig)
}

func e2B64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func e2Random() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return e2B64(b)
}

func e2JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
