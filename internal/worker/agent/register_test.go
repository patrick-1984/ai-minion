package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/qr"
	"github.com/patrick-1984/ai-minion/internal/testutil/hubcert"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// --- in-process Hub of the register mode ------------------------------------

// stubRegHub is an in-process Hub made of the shared transport package, as the
// Hub's connect endpoint uses it for the register mode. Each register
// connection is handed to the test after the handshake (next), which scripts
// the Hub's frames. With a code it also serves enroll_code and answers the
// exchange with codeAnswer (nil: the answer is lost). Its TLS certificate is issued for another host
// name, so no dial to it is verified TLS.
type stubRegHub struct {
	t    *testing.T
	srv  *httptest.Server
	addr string

	mu         sync.Mutex
	hub        *hubcert.Hub // replace it to answer with another root
	hellos     []transport.WorkerHello
	code       []byte // CPace password of enroll_code; nil: not served
	codeAnswer any
	// oldHub leaves out the register check header (a Hub before it);
	// regOff refuses a register check hello with registration_disabled.
	oldHub, regOff bool

	conns    chan *regHubConn
	connects atomic.Int32
}

func newStubRegHub(t *testing.T) *stubRegHub {
	t.Helper()
	h := &stubRegHub{t: t, hub: hubcert.New(t), conns: make(chan *regHubConn, 8)}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+transport.ConnectPath, h.serve)
	srv := httptest.NewUnstartedServer(mux)
	_ = srv.Listener.Close()
	srv.Listener = l
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{wrongNameCert(t)}, MinVersion: tls.VersionTLS13}
	srv.StartTLS()
	h.srv, h.addr = srv, l.Addr().String()
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})
	return h
}

func (h *stubRegHub) url() string { return "https://" + h.addr }

func (h *stubRegHub) root() *hubcert.Hub {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.hub
}

func (h *stubRegHub) expect() identity.FingerprintMatcher {
	return identity.MatcherOf(h.root().Root.Fingerprint())
}

func (h *stubRegHub) seenHellos() []transport.WorkerHello {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]transport.WorkerHello(nil), h.hellos...)
}

func (h *stubRegHub) serve(w http.ResponseWriter, r *http.Request) {
	h.connects.Add(1)
	h.mu.Lock()
	oldHub, regOff := h.oldHub, h.regOff
	h.mu.Unlock()
	if !oldHub {
		w.Header().Set(transport.HeaderRegisterCheck, "1")
	}
	raw, err := transport.Accept(w, r)
	if err != nil {
		return
	}
	h.mu.Lock()
	hc := h.hub.Config()
	op := h.hub.Op
	code, answer := h.code, h.codeAnswer
	h.mu.Unlock()
	hc.Timeout = 30 * time.Second
	hc.Admit = func(wh transport.WorkerHello) error {
		h.mu.Lock()
		h.hellos = append(h.hellos, wh)
		h.mu.Unlock()
		if !oldHub && regOff && slices.Contains(wh.Features, proto.FeatureRegisterCheck) {
			return proto.NewError(proto.CodeRegistrationDisabled, "Self-registration is not enabled on this Hub.")
		}
		return nil
	}
	if code != nil {
		hc.EnrollCode = func(transport.WorkerHello) ([]byte, error) { return bytes.Clone(code), nil }
	}
	res, err := transport.HubHandshake(raw, hc)
	if err != nil {
		return
	}
	if res.Worker.Mode == transport.ModeEnrollCode {
		if answer != nil { // nil: the answer is lost
			_ = proto.WriteFrame(res.Channel, proto.StreamFrameLimit, answer)
		}
		_ = res.Channel.Close()
		return
	}
	c := &regHubConn{t: h.t, res: res, op: op, done: make(chan struct{})}
	h.conns <- c
	<-c.done
	_ = res.Channel.Close()
}

// next returns the next register connection after its handshake.
func (h *stubRegHub) next(t *testing.T) *regHubConn {
	t.Helper()
	select {
	case c := <-h.conns:
		return c
	case <-time.After(10 * time.Second):
		t.Fatal("no register connection")
		return nil
	}
}

// regHubConn is one register connection on the Hub side.
type regHubConn struct {
	t    *testing.T
	res  *transport.HubResult
	op   *identity.Key // the operational key of the Hub of the connection
	once sync.Once
	done chan struct{}
}

// revoke sends a revoke signed by op for this connection's handshake.
func (c *regHubConn) revoke(op *identity.Key) {
	c.t.Helper()
	sig, err := op.Sign(identity.PurposeRevoke, c.res.TranscriptHash[:])
	if err != nil {
		c.t.Fatal(err)
	}
	c.send(map[string]any{"type": proto.TypeRevoke, "sig": identity.B64(sig)})
}

func (c *regHubConn) send(v any) {
	c.t.Helper()
	if err := proto.WriteFrame(c.res.Channel, proto.StreamFrameLimit, v); err != nil {
		c.t.Errorf("send %T: %v", v, err)
	}
}

func (c *regHubConn) pending(f proto.RegisterPending) {
	f.Type = proto.TypeRegisterPending
	c.send(f)
}

func (c *regHubConn) refuse(code proto.Code, reason string) {
	e := proto.NewError(code, "refused")
	if reason != "" {
		e.Details, _ = json.Marshal(map[string]string{"reason": reason})
	}
	c.send(e.Frame())
	c.close()
}

func (c *regHubConn) welcome() {
	c.send(map[string]any{
		"type": proto.TypeWelcome, "worker_id": "w-build-box", "name": "build-box", "owner": "alice", "owner_id": "u-alice",
		"kind": "private", "pending": false, "proto_min": "1.0", "proto_max": "1.0",
	})
	c.close()
}

// read returns the next frame the Worker sent.
func (c *regHubConn) read() json.RawMessage {
	c.t.Helper()
	_ = c.res.Channel.SetReadDeadline(time.Now().Add(10 * time.Second))
	body, err := proto.ReadFrame(c.res.Channel, proto.StreamFrameLimit)
	if err != nil {
		c.t.Fatalf("read the Worker's frame: %v", err)
	}
	return body
}

func (c *regHubConn) close() { c.once.Do(func() { close(c.done) }) }

// --- the Worker under test --------------------------------------------------

var (
	regNonce     = bytes.Repeat([]byte{7}, 32)
	regNonceText = base64.RawURLEncoding.EncodeToString(regNonce)
	otherNonce   = bytes.Repeat([]byte{9}, 32)
)

func deviceFrame(requestID string, code string) proto.RegisterPending {
	return proto.RegisterPending{RequestID: requestID, RequestNonce: regNonceText, State: proto.RegisterAwaitingLogin,
		SignIn: &proto.RegisterSignIn{Method: proto.SignInDevice, VerificationURI: "https://idp.example/device",
			VerificationURIComplete: "https://idp.example/device?user_code=" + code, UserCode: code, ExpiresIn: 600}}
}

// pageFrame and approvalFrame are frames of the Hub at hub, whose pages are
// at that address.
func pageFrame(hub, requestID string) proto.RegisterPending {
	return proto.RegisterPending{RequestID: requestID, RequestNonce: regNonceText, State: proto.RegisterAwaitingLogin,
		SignIn: &proto.RegisterSignIn{Method: proto.SignInPage, URL: hub + "/register/" + requestID}}
}

func approvalFrame(hub, requestID string) proto.RegisterPending {
	return proto.RegisterPending{RequestID: requestID, RequestNonce: regNonceText, State: proto.RegisterAwaitingApproval,
		Identity: "alice@example.com", ApproveURL: hub + "/register/" + requestID,
		ProviderName: "Example ID", RequestExpiresAt: "2026-12-22T10:00:00.000Z"}
}

func (w *codeWorker) registerer(t *testing.T, hubURL string, opts ...func(*RegisterConfig)) *Registerer {
	t.Helper()
	cfg := RegisterConfig{
		Enrollment: w.enr, HubURL: hubURL, Name: "build-box", Logger: slogTo(w.logs),
		Backoff: &transport.Backoff{Initial: time.Millisecond, Max: time.Millisecond},
	}
	for _, o := range opts {
		o(&cfg)
	}
	r, err := NewRegisterer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func expecting(m identity.FingerprintMatcher) func(*RegisterConfig) {
	return func(c *RegisterConfig) { c.ExpectHub = m }
}

// trustingTLS pretends that every dial was verified TLS to the configured
// host: the test Hub has no certificate this computer trusts.
func trustingTLS(c *RegisterConfig) {
	c.directVerified = func(transport.DialFacts) bool { return true }
}

type regRun struct {
	res RegisterResult
	err error
}

func startRegister(r *Registerer) (<-chan regRun, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan regRun, 1)
	go func() {
		res, err := r.Run(ctx)
		done <- regRun{res, err}
	}()
	return done, cancel
}

func waitRun(t *testing.T, done <-chan regRun) regRun {
	t.Helper()
	select {
	case out := <-done:
		return out
	case <-time.After(15 * time.Second):
		t.Fatal("the registration did not end")
		return regRun{}
	}
}

// waitView waits until the status shows a view that ok accepts.
func waitView(t *testing.T, st *RegistrationStatus, ok func(RegistrationView) bool) RegistrationView {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		ch := st.Changed()
		if v, has := st.Current(); has && ok(v) {
			return v
		}
		select {
		case <-ch:
		case <-deadline:
			v, _ := st.Current()
			t.Fatalf("the status never showed the expected view; it shows %+v", v)
		}
	}
}

func inState(state string) func(RegistrationView) bool {
	return func(v RegistrationView) bool { return v.State == state }
}

func (w *codeWorker) registerRecord(t *testing.T) (store.RegisterResume, bool) {
	t.Helper()
	r, ok, err := w.enr.LoadRegisterResume(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return r, ok
}

func (w *codeWorker) enrolled(t *testing.T) Enrollment {
	t.Helper()
	enr, ok, err := w.enr.Load(context.Background())
	if err != nil || !ok {
		t.Fatalf("not enrolled: %v", err)
	}
	return enr
}

func qrOf(t *testing.T, text string) [][]bool {
	t.Helper()
	c, err := qr.Encode(text)
	if err != nil {
		t.Fatal(err)
	}
	return c.Matrix()
}

// --- TestWorkerRegister -----------------------------------------------------

// The device sign-in: the first contact with the fingerprint the person gave;
// the status shows the provider's address, the sign-in code and the QR code
// of the address with the code; the record is written; then the account, the
// confirmation code and the approval address; a welcome is committed with
// hub_check fingerprint and ends the record and the view.
func TestWorkerRegisterDeviceSignIn(t *testing.T) {
	h := newStubRegHub(t)
	w := newCodeWorker(t, "")
	r := w.registerer(t, h.url(), expecting(h.expect()))
	done, cancel := startRegister(r)
	defer cancel()

	c := h.next(t)
	c.pending(deviceFrame("req-1", "WDJB-MJHT"))
	v := waitView(t, r.Status(), inState(proto.RegisterAwaitingLogin))
	if v.Method != proto.SignInDevice || v.Address != "https://idp.example/device" ||
		v.AddressComplete != "https://idp.example/device?user_code=WDJB-MJHT" || v.SignInCode != "WDJB-MJHT" || v.SignInExpiresAt == "" {
		t.Fatalf("device sign-in view %+v", v)
	}
	if !slices.EqualFunc(v.QR, qrOf(t, v.AddressComplete), slices.Equal) {
		t.Error("the QR code is not the one of the address with the sign-in code")
	}
	rec, ok := w.registerRecord(t)
	root := h.root().Root.Public()
	if !ok || rec.HubURL != h.url() || !bytes.Equal(rec.RootPub, root) || rec.Basis != store.RegisterBasisFingerprint ||
		rec.RequestID != "req-1" || !bytes.Equal(rec.Nonce, regNonce) || rec.State != store.RegisterAwaitingLogin || rec.Serial < 1 {
		t.Fatalf("record %+v", rec)
	}
	if strings.Contains(w.logs.String(), "WDJB-MJHT") {
		t.Error("the sign-in code is in the log")
	}

	c.pending(approvalFrame(h.url(), "req-1"))
	v = waitView(t, r.Status(), inState(proto.RegisterAwaitingApproval))
	key, err := w.enr.LoadKey()
	if err != nil {
		t.Fatal(err)
	}
	want, _ := identity.ConfirmCode(root, key.Public(), regNonce)
	if v.Account != "alice@example.com" || v.ConfirmationCode != want || v.ApproveURL != h.url()+"/register/req-1" || v.SignInCode != "" {
		t.Fatalf("approval view %+v (code %s)", v, want)
	}
	// D7: the provider and the request deadline pass through.
	if v.ProviderName != "Example ID" || v.RequestExpiresAt != "2026-12-22T10:00:00.000Z" {
		t.Fatalf("approval metadata %+v", v)
	}
	if rec, _ := w.registerRecord(t); rec.State != store.RegisterAwaitingApproval {
		t.Fatalf("record %+v", rec)
	}

	c.welcome()
	out := waitRun(t, done)
	if out.err != nil || out.res.Resumed || out.res.Enrollment.WorkerID != "w-build-box" {
		t.Fatalf("run %+v, %v", out.res, out.err)
	}
	enr := w.enrolled(t)
	if !bytes.Equal(enr.Pin.Pub, root) || enr.Check() != store.HubCheckFingerprint || enr.HubURL != h.url() ||
		enr.HubCheckAnchor != string(fingerprintOfPub(root)) {
		t.Fatalf("enrollment %+v", enr)
	}
	if _, ok := w.registerRecord(t); ok {
		t.Error("the record outlived the commit")
	}
	if _, ok := r.Status().Current(); ok {
		t.Error("the view outlived the commit")
	}
	hellos := h.seenHellos()
	if len(hellos) != 1 || hellos[0].Mode != transport.ModeRegister || hellos[0].PairingID != "" || hellos[0].Name != "build-box" ||
		!proto.HasFeature(hellos[0].Features, proto.FeatureRegister) {
		t.Fatalf("hellos %+v", hellos)
	}
}

// The Hub changes the sign-in to its page while the connection waits: the
// status shows the Hub address and its QR code. A first contact over verified
// TLS stores the enrollment with hub_check tls.
func TestWorkerRegisterChangeToPage(t *testing.T) {
	h := newStubRegHub(t)
	w := newCodeWorker(t, "")
	r := w.registerer(t, h.url(), trustingTLS)
	done, cancel := startRegister(r)
	defer cancel()

	c := h.next(t)
	c.pending(deviceFrame("req-1", "WDJB-MJHT"))
	waitView(t, r.Status(), func(v RegistrationView) bool { return v.Method == proto.SignInDevice })
	c.pending(pageFrame(h.url(), "req-1"))
	v := waitView(t, r.Status(), func(v RegistrationView) bool { return v.Method == proto.SignInPage })
	if v.State != proto.RegisterAwaitingLogin || v.Address != h.url()+"/register/req-1" || v.SignInCode != "" || v.AddressComplete != "" {
		t.Fatalf("page view %+v", v)
	}
	if !slices.EqualFunc(v.QR, qrOf(t, v.Address), slices.Equal) {
		t.Error("the QR code is not the one of the Hub page")
	}
	if rec, _ := w.registerRecord(t); rec.Basis != store.RegisterBasisTLS {
		t.Fatalf("record %+v", rec)
	}
	c.pending(approvalFrame(h.url(), "req-1"))
	waitView(t, r.Status(), inState(proto.RegisterAwaitingApproval))
	c.welcome()
	if out := waitRun(t, done); out.err != nil {
		t.Fatal(out.err)
	}
	if enr := w.enrolled(t); enr.Check() != store.HubCheckTLS {
		t.Fatalf("enrollment %+v", enr)
	}
}

// With several providers the Hub asks which one: the status lists them, a
// provider the Hub does not offer is refused, and the choice goes to the Hub
// as register.choose.
func TestWorkerRegisterProviderChoice(t *testing.T) {
	h := newStubRegHub(t)
	w := newCodeWorker(t, "")
	r := w.registerer(t, h.url(), expecting(h.expect()))
	if err := r.Status().Choose("corp"); !errors.Is(err, ErrNoProviderChoice) {
		t.Fatalf("a choice nobody asked for: %v", err)
	}
	done, cancel := startRegister(r)
	defer cancel()

	c := h.next(t)
	provs := []proto.RegisterProvider{{ID: "default", Name: "Example ID"}, {ID: "corp", Name: "Corp ID"}}
	c.pending(proto.RegisterPending{RequestID: "req-1", RequestNonce: regNonceText, State: proto.RegisterAwaitingLogin, Providers: provs})
	v := waitView(t, r.Status(), func(v RegistrationView) bool { return len(v.Providers) > 0 })
	if !slices.Equal(v.Providers, provs) || v.Method != "" {
		t.Fatalf("choice view %+v", v)
	}
	if err := r.Status().Choose("other"); !errors.Is(err, ErrUnknownProvider) {
		t.Fatalf("an unknown provider: %v", err)
	}
	if err := r.Status().Choose("corp"); err != nil {
		t.Fatal(err)
	}
	var f proto.RegisterChoose
	if err := json.Unmarshal(c.read(), &f); err != nil || f.Type != proto.TypeRegisterChoose || f.ProviderID != "corp" {
		t.Fatalf("the Worker sent %+v, %v", f, err)
	}
	c.pending(deviceFrame("req-1", "WDJB-MJHT"))
	waitView(t, r.Status(), func(v RegistrationView) bool { return v.Method == proto.SignInDevice && len(v.Providers) == 0 })
	c.pending(approvalFrame(h.url(), "req-1"))
	waitView(t, r.Status(), inState(proto.RegisterAwaitingApproval))
	c.welcome()
	if out := waitRun(t, done); out.err != nil {
		t.Fatal(out.err)
	}
}

// A refused sign-in is shown with its reason, and the next connection shows
// the new sign-in of the same request; a dropped connection is opened again.
func TestWorkerRegisterRefusedSignIn(t *testing.T) {
	h := newStubRegHub(t)
	w := newCodeWorker(t, "")
	r := w.registerer(t, h.url(), expecting(h.expect()))
	done, cancel := startRegister(r)
	defer cancel()

	c := h.next(t)
	c.pending(deviceFrame("req-1", "WDJB-MJHT"))
	waitView(t, r.Status(), inState(proto.RegisterAwaitingLogin))
	c.refuse(proto.CodeSignInRefused, proto.SignInRefusedDomain)
	c = h.next(t)
	c.pending(deviceFrame("req-1", "KQXW-PLMN"))
	v := waitView(t, r.Status(), func(v RegistrationView) bool { return v.SignInCode == "KQXW-PLMN" })
	if v.Refused != proto.SignInRefusedDomain {
		t.Fatalf("view after the refusal %+v", v)
	}
	c.close() // the connection drops
	c = h.next(t)
	c.pending(approvalFrame(h.url(), "req-1"))
	if v := waitView(t, r.Status(), inState(proto.RegisterAwaitingApproval)); v.Refused != "" {
		t.Fatalf("approval view %+v", v)
	}
	c.welcome()
	if out := waitRun(t, done); out.err != nil {
		t.Fatal(out.err)
	}
	if n := len(h.seenHellos()); n != 3 {
		t.Fatalf("%d connections", n)
	}
}

// A restart continues the registration of the record: the view shows its
// state and confirmation code at once, the reconnect accepts only the recorded
// root, and every answer of the Hub by Worker key is handled: the state, a
// welcome (also one whose reply was lost before), rejected, the signed revoke,
// expired.
func TestWorkerRegisterResume(t *testing.T) {
	// waiting returns a Worker whose registration waits for approval at h,
	// after a restart.
	waiting := func(t *testing.T, h *stubRegHub) *codeWorker {
		t.Helper()
		w := newCodeWorker(t, "")
		r := w.registerer(t, h.url(), expecting(h.expect()))
		done, cancel := startRegister(r)
		c := h.next(t)
		c.pending(approvalFrame(h.url(), "req-1"))
		waitView(t, r.Status(), inState(proto.RegisterAwaitingApproval))
		cancel()
		c.close()
		if out := waitRun(t, done); !errors.Is(out.err, context.Canceled) {
			t.Fatalf("stopped run: %v", out.err)
		}
		w.close(t)
		return newCodeWorker(t, w.dir)
	}

	// A record made over verified TLS does not lift the Hub page address
	// check of a later dial whose certificate is not verified.
	t.Run("page address after a dial without verified TLS", func(t *testing.T) {
		h := newStubRegHub(t)
		first := newCodeWorker(t, "")
		r := first.registerer(t, h.url(), trustingTLS)
		done, cancel := startRegister(r)
		c := h.next(t)
		c.pending(approvalFrame(h.url(), "req-1"))
		waitView(t, r.Status(), inState(proto.RegisterAwaitingApproval))
		cancel()
		c.close()
		waitRun(t, done)
		if rec, _ := first.registerRecord(t); rec.Basis != store.RegisterBasisTLS {
			t.Fatalf("record %+v", rec)
		}
		first.close(t)
		w := newCodeWorker(t, first.dir)
		r = w.registerer(t, h.url())
		done, cancel = startRegister(r)
		defer cancel()
		h.next(t).pending(approvalFrame("https://other.example", "req-1"))
		if out := waitRun(t, done); !errors.Is(out.err, errRegisterPageOrigin) {
			t.Fatalf("run: %v", out.err)
		}
	})

	t.Run("state, then welcome", func(t *testing.T) {
		h := newStubRegHub(t)
		w := waiting(t, h)
		r := w.registerer(t, h.url()) // no fingerprint: the record's root decides
		done, cancel := startRegister(r)
		defer cancel()
		key, _ := w.enr.LoadKey()
		want, _ := identity.ConfirmCode(h.root().Root.Public(), key.Public(), regNonce)
		c := h.next(t)
		if v, _ := r.Status().Current(); v.State != proto.RegisterAwaitingApproval || v.ConfirmationCode != want {
			t.Fatalf("view before the Hub answered %+v", v)
		}
		c.pending(approvalFrame(h.url(), "req-1"))
		waitView(t, r.Status(), func(v RegistrationView) bool { return v.Account != "" })
		c.welcome()
		out := waitRun(t, done)
		if out.err != nil || !out.res.Resumed {
			t.Fatalf("run %+v, %v", out.res, out.err)
		}
		if enr := w.enrolled(t); enr.Check() != store.HubCheckFingerprint {
			t.Fatalf("enrollment %+v", enr)
		}
	})

	t.Run("welcome at once", func(t *testing.T) {
		h := newStubRegHub(t)
		w := waiting(t, h)
		done, cancel := startRegister(w.registerer(t, h.url()))
		defer cancel()
		h.next(t).welcome()
		if out := waitRun(t, done); out.err != nil {
			t.Fatal(out.err)
		}
		w.enrolled(t)
	})

	t.Run("a new request", func(t *testing.T) {
		// The Hub knows nothing of the request any more: it answers with a
		// new one, whose sign-in is shown and written to the record.
		h := newStubRegHub(t)
		w := waiting(t, h)
		r := w.registerer(t, h.url())
		done, cancel := startRegister(r)
		defer cancel()
		c := h.next(t)
		c.pending(deviceFrame("req-2", "KQXW-PLMN"))
		v := waitView(t, r.Status(), inState(proto.RegisterAwaitingLogin))
		if v.SignInCode != "KQXW-PLMN" || v.ConfirmationCode != "" {
			t.Fatalf("view %+v", v)
		}
		if rec, _ := w.registerRecord(t); rec.RequestID != "req-2" || rec.State != store.RegisterAwaitingLogin ||
			rec.Basis != store.RegisterBasisFingerprint {
			t.Fatalf("record %+v", rec)
		}
		c.close()
		cancel()
		waitRun(t, done)
	})

	for _, tc := range []struct {
		name   string
		answer func(c *regHubConn)
		want   error
		state  string
	}{
		{"rejected", func(c *regHubConn) { c.refuse(proto.CodeRegistrationRejected, "") }, &proto.Error{Code: proto.CodeRegistrationRejected}, RegistrationRejected},
		{"expired", func(c *regHubConn) { c.refuse(proto.CodeRegistrationExpired, "") }, &proto.Error{Code: proto.CodeRegistrationExpired}, RegistrationExpired},
		{"revoke", func(c *regHubConn) {
			c.revoke(c.op)
			c.close()
		}, errRegisterKeyRevoked, RegistrationStopped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newStubRegHub(t)
			w := waiting(t, h)
			r := w.registerer(t, h.url())
			done, cancel := startRegister(r)
			defer cancel()
			tc.answer(h.next(t))
			out := waitRun(t, done)
			var pe *proto.Error
			if want, ok := tc.want.(*proto.Error); ok {
				if !errors.As(out.err, &pe) || pe.Code != want.Code {
					t.Fatalf("run: %v", out.err)
				}
			} else if !errors.Is(out.err, tc.want) {
				t.Fatalf("run: %v", out.err)
			}
			if _, ok := w.registerRecord(t); ok {
				t.Error("the record outlived the Hub's final answer")
			}
			if v, _ := r.Status().Current(); v.State != tc.state || v.Error == "" {
				t.Errorf("view %+v", v)
			}
			if _, ok, _ := w.enr.Load(context.Background()); ok {
				t.Error("enrolled")
			}
		})
	}

	// A revoke that the operational key of the connection did not sign for
	// this handshake ends nothing: the record stays and the Worker connects
	// again.
	t.Run("unsigned revoke", func(t *testing.T) {
		h := newStubRegHub(t)
		w := waiting(t, h)
		r := w.registerer(t, h.url())
		done, cancel := startRegister(r)
		defer cancel()
		c := h.next(t)
		c.revoke(hubcert.New(t).Op)
		c.close()
		h.next(t).close() // the Worker connected again
		cancel()
		if out := waitRun(t, done); errors.Is(out.err, errRegisterKeyRevoked) {
			t.Fatalf("run: %v", out.err)
		}
		if _, ok := w.registerRecord(t); !ok {
			t.Error("the record was deleted by an unsigned revoke")
		}
	})

	t.Run("another root", func(t *testing.T) {
		h := newStubRegHub(t)
		w := waiting(t, h)
		h.mu.Lock()
		h.hub = hubcert.New(t)
		h.mu.Unlock()
		r := w.registerer(t, h.url())
		out := waitRun(t, func() <-chan regRun { d, _ := startRegister(r); return d }())
		if !errors.Is(out.err, transport.ErrResumeRootMismatch) {
			t.Fatalf("run: %v", out.err)
		}
		if rec, ok := w.registerRecord(t); !ok || rec.State != store.RegisterAwaitingApproval {
			t.Fatalf("the record was not kept: %+v", rec)
		}
		if v, _ := r.Status().Current(); v.State != RegistrationStopped {
			t.Errorf("view %+v", v)
		}
	})

	t.Run("another Hub address", func(t *testing.T) {
		h := newStubRegHub(t)
		w := waiting(t, h)
		_, err := w.registerer(t, "https://hub.other.example").Run(context.Background())
		if !errors.Is(err, ErrRegisterResumeOtherHub) || !strings.Contains(err.Error(), "--replace") {
			t.Fatalf("run: %v", err)
		}
	})
}

// A first contact that can authenticate the Hub neither by verified TLS nor
// by a fingerprint sends nothing and points to an invitation code.
func TestWorkerRegisterUnverifiedHub(t *testing.T) {
	h := newStubRegHub(t)
	w := newCodeWorker(t, "")
	r := w.registerer(t, h.url())
	_, err := r.Run(context.Background())
	if !errors.Is(err, ErrRegisterHubUnverified) || !strings.Contains(err.Error(), "invitation code") ||
		!strings.Contains(err.Error(), "--hub-fingerprint") || !strings.Contains(err.Error(), "Hub identity") {
		t.Fatalf("run: %v", err)
	}
	if n := len(h.seenHellos()); n != 0 {
		t.Fatalf("%d hellos sent", n)
	}
	if _, ok := w.registerRecord(t); ok {
		t.Error("a record was written")
	}
	if v, _ := r.Status().Current(); v.State != RegistrationStopped {
		t.Errorf("view %+v", v)
	}
}

// A Hub authenticated by its key (--hub-fingerprint) whose page address is
// not at the Hub address the Worker checked: nothing is shown and the
// registration stops with the next step (owner decision of 2026-12-06). Over
// verified TLS such an address is shown (MINION_PUBLIC_URL).
func TestWorkerRegisterHubPageOnTheCheckedAddress(t *testing.T) {
	for _, tc := range []struct {
		name  string
		opt   func(*stubRegHub) func(*RegisterConfig)
		shown bool
	}{
		{"by the Hub's key", func(h *stubRegHub) func(*RegisterConfig) { return expecting(h.expect()) }, false},
		{"by a verified certificate", func(*stubRegHub) func(*RegisterConfig) { return trustingTLS }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newStubRegHub(t)
			w := newCodeWorker(t, "")
			r := w.registerer(t, h.url(), tc.opt(h))
			done, cancel := startRegister(r)
			defer cancel()
			c := h.next(t)
			c.pending(pageFrame("https://other.example", "req-1"))
			v := waitView(t, r.Status(), func(v RegistrationView) bool {
				return v.State == RegistrationStopped || v.Method == proto.SignInPage
			})
			if tc.shown {
				if v.Address != "https://other.example/register/req-1" {
					t.Fatalf("view %+v", v)
				}
				return
			}
			if v.Address != "" || !strings.Contains(v.Error, "MINION_PUBLIC_URL") {
				t.Fatalf("view %+v", v)
			}
			if run := waitRun(t, done); !errors.Is(run.err, errRegisterPageOrigin) {
				t.Fatalf("run: %v", run.err)
			}
		})
	}
	for raw, want := range map[string]string{
		"https://Hub.Example:443/x": "https://hub.example", "wss://hub.example:8443": "https://hub.example:8443",
		"http://[::1]:80/": "http://[::1]", "https://[::1]:8443": "https://[::1]:8443", "nonsense": "",
	} {
		if got := browserOrigin(raw); got != want {
			t.Errorf("browserOrigin(%q) = %q, want %q", raw, got, want)
		}
	}
}

// A Hub whose key is not the one given (--hub-fingerprint) gets no request:
// the handshake fails, nothing is recorded and no sign-in address is shown.
func TestWorkerRegisterOtherHubKey(t *testing.T) {
	h := newStubRegHub(t)
	w := newCodeWorker(t, "")
	other, err := identity.ParseFingerprintInput(string(fingerprintOfPub(bytes.Repeat([]byte{3}, 32))))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r := w.registerer(t, h.url(), expecting(other))
	if _, err := r.Run(ctx); err == nil {
		t.Fatal("registered at a Hub with another key")
	}
	if _, ok := w.registerRecord(t); ok {
		t.Error("a record was written")
	}
	if v, ok := r.Status().Current(); ok && (v.Address != "" || v.SignInCode != "") {
		t.Errorf("a sign-in was shown: %+v", v)
	}
}

// The code of a pre-registration is answered with register.pending in place
// of welcome: the enrolment resume record becomes the record of the
// registration with the basis code, the result names the account and the
// confirmation code, and the registration then waits in the mode register
// against the same root and commits with hub_check code.
func TestWorkerRegisterAfterCodeExchange(t *testing.T) {
	h := newStubRegHub(t)
	code := identity.NewPairingCode()
	h.mu.Lock()
	h.code = code.Password()
	h.codeAnswer = func() proto.RegisterPending {
		f := approvalFrame(h.url(), "req-pre")
		f.Type = proto.TypeRegisterPending
		f.RequestNonce = base64.RawURLEncoding.EncodeToString(otherNonce)
		return f
	}()
	h.mu.Unlock()
	w := newCodeWorker(t, "")
	res, err := w.enroller(t, h.url()).Enroll(context.Background(), code)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := w.enr.LoadKey()
	root := h.root().Root.Public()
	want, _ := identity.ConfirmCode(root, key.Public(), otherNonce)
	if v := res.Registration; v == nil || v.State != proto.RegisterAwaitingApproval || v.Account != "alice@example.com" ||
		v.ConfirmationCode != want || v.ApproveURL != h.url()+"/register/req-pre" {
		t.Fatalf("result %+v", res)
	}
	if _, ok := w.record(t); ok {
		t.Error("the enrolment resume record was kept")
	}
	rec, ok := w.registerRecord(t)
	if !ok || rec.Basis != store.RegisterBasisCode || !bytes.Equal(rec.RootPub, root) || rec.RequestID != "req-pre" ||
		rec.State != store.RegisterAwaitingApproval || rec.HubURL != h.url() {
		t.Fatalf("record %+v", rec)
	}
	if _, ok, _ := w.enr.Load(context.Background()); ok {
		t.Fatal("enrolled before the approval")
	}
	hellos := h.seenHellos()
	if len(hellos) != 1 || hellos[0].Mode != transport.ModeEnrollCode ||
		!proto.HasFeature(hellos[0].Features, proto.FeatureRegister) {
		t.Fatalf("hellos %+v", hellos)
	}

	r := w.registerer(t, h.url())
	done, cancel := startRegister(r)
	defer cancel()
	c := h.next(t)
	if v, _ := r.Status().Current(); v.ConfirmationCode != want {
		t.Fatalf("view %+v", v)
	}
	if hs := h.seenHellos(); hs[len(hs)-1].Mode != transport.ModeRegister {
		t.Fatalf("hello %+v", hs[len(hs)-1])
	}
	c.welcome()
	if out := waitRun(t, done); out.err != nil || !out.res.Resumed {
		t.Fatalf("run %+v, %v", out.res, out.err)
	}
	if enr := w.enrolled(t); enr.Check() != store.HubCheckCode || !bytes.Equal(enr.Pin.Pub, root) {
		t.Fatalf("enrollment %+v", enr)
	}
}

// TestWorkerRegisterOnePendingHub: a Worker profile has one pending Hub
// across the registration and the invitation code resume records (follow-ups
// A11, C15). Two registrations that run at the same time on one profile do
// not overwrite each other's record; a record another run wrote is not
// deleted; a code exchange that waits at another Hub stops a registration
// before it sends anything, and the reverse.
func TestWorkerRegisterOnePendingHub(t *testing.T) {
	ctx := context.Background()
	t.Run("two registrations at the same time", func(t *testing.T) {
		h1, h2 := newStubRegHub(t), newStubRegHub(t)
		a := newCodeWorker(t, "")
		b := newCodeWorker(t, a.dir)
		ra := a.registerer(t, h1.url(), expecting(h1.expect()))
		rb := b.registerer(t, h2.url(), expecting(h2.expect()))
		doneA, cancelA := startRegister(ra)
		defer cancelA()
		doneB, cancelB := startRegister(rb)
		defer cancelB()
		ca, cb := h1.next(t), h2.next(t)
		ca.pending(approvalFrame(h1.url(), "req-a"))
		waitView(t, ra.Status(), inState(proto.RegisterAwaitingApproval))
		cb.pending(approvalFrame(h2.url(), "req-b"))
		if out := waitRun(t, doneB); !errors.Is(out.err, ErrPendingHubChanged) {
			t.Fatalf("second run: %v", out.err)
		}
		rec, ok := a.registerRecord(t)
		if !ok || rec.RequestID != "req-a" || rec.HubURL != h1.url() {
			t.Fatalf("record = %+v, %v", rec, ok)
		}
		// A deletion by a run that observed another record keeps it.
		gen, _, _, _, err := a.enr.Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		stale := rec
		stale.RequestID = "req-b"
		if err := a.enr.DeleteRegisterResumeIf(ctx, gen, stale); err != nil {
			t.Fatal(err)
		}
		if _, ok := a.registerRecord(t); !ok {
			t.Fatal("a record of another run was deleted")
		}
		cancelA()
		ca.close()
		cb.close()
		waitRun(t, doneA)
	})

	// Also at the same address: the code authenticated a root that a
	// registration by TLS must not replace.
	for name, addr := range map[string]func(h *stubRegHub) string{
		"code exchange at another Hub":      func(*stubRegHub) string { return "https://other.example" },
		"code exchange at the same address": func(h *stubRegHub) string { return h.url() },
	} {
		t.Run(name, func(t *testing.T) {
			h := newStubRegHub(t)
			w := newCodeWorker(t, "")
			root := bytes.Repeat([]byte{3}, 32)
			if err := w.st.SaveEnrollResume(ctx, store.EnrollResume{HubURL: addr(h), PairingID: identity.NewPairingCode().PairingID(),
				RootPub: root, Serial: 1, CertSHA256: bytes.Repeat([]byte{4}, 32)}); err != nil {
				t.Fatal(err)
			}
			done, cancel := startRegister(w.registerer(t, h.url(), trustingTLS))
			defer cancel()
			if out := waitRun(t, done); !errors.Is(out.err, ErrEnrollResumeOtherHub) {
				t.Fatalf("run: %v", out.err)
			}
			if n := len(h.seenHellos()); n != 0 {
				t.Errorf("%d hellos sent", n)
			}
		})
	}

	t.Run("registration at another Hub", func(t *testing.T) {
		w := newCodeWorker(t, "")
		reg := store.RegisterResume{HubURL: "https://other.example", RootPub: bytes.Repeat([]byte{3}, 32), Serial: 1,
			CertSHA256: bytes.Repeat([]byte{4}, 32), Basis: store.RegisterBasisTLS, RequestID: "req-1", Nonce: regNonce,
			State: store.RegisterAwaitingApproval}
		if err := w.st.SaveRegisterResume(ctx, reg); err != nil {
			t.Fatal(err)
		}
		if _, err := w.enroller(t, "https://hub.example").Enroll(ctx, identity.NewPairingCode()); !errors.Is(err, ErrRegisterResumeOtherHub) {
			t.Fatalf("enroll: %v", err)
		}
		// The guard of the code exchange's record refuses another root.
		gen, _, _, _, err := w.enr.Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		er := store.EnrollResume{HubURL: "https://other.example", PairingID: identity.NewPairingCode().PairingID(),
			RootPub: bytes.Repeat([]byte{5}, 32), Serial: 1, CertSHA256: bytes.Repeat([]byte{4}, 32)}
		if err := w.enr.SaveEnrollResumeIfLive(ctx, gen, er, nil); !errors.Is(err, store.ErrEnrollResumeOtherRoot) {
			t.Fatalf("save: %v", err)
		}
		// A pre-registration code does not replace a registration that
		// waits for another request at the same Hub.
		conv := reg
		conv.Basis, conv.RequestID = store.RegisterBasisCode, "req-2"
		if err := w.enr.RegisterFromEnrollResumeIfLive(ctx, gen, er, conv, nil); !errors.Is(err, ErrPendingHubChanged) {
			t.Fatalf("convert: %v", err)
		}
	})
}

// lostCodeAnswer runs a code exchange with h whose answer is lost: the
// Worker keeps only the enrolment resume record.
func lostCodeAnswer(t *testing.T, h *stubRegHub) *codeWorker {
	t.Helper()
	code := identity.NewPairingCode()
	h.mu.Lock()
	h.code = code.Password()
	h.mu.Unlock()
	w := newCodeWorker(t, "")
	if _, err := w.enroller(t, h.url(), oneAttempt).Enroll(context.Background(), code); err == nil {
		t.Fatal("enrolled without an answer")
	}
	if _, ok := w.record(t); !ok {
		t.Fatal("the enrolment resume record was not kept")
	}
	return w
}

func resumingCode(c *RegisterConfig) { c.ResumeCodeExchange = true }

// The answer of a pre-registration's code is lost and the Worker restarts
// without the code (flow 4.3): the registration reconnects in the mode
// register against the root that the code authenticated, the Hub answers by
// the Worker key, the enrolment resume record turns into the registration
// resume record, and the welcome commits with hub_check code.
func TestPreRegistrationWorkerAfterLostAnswer(t *testing.T) {
	h := newStubRegHub(t)
	w := lostCodeAnswer(t, h)
	root := h.root().Root.Public()

	r := w.registerer(t, h.url(), resumingCode)
	done, cancel := startRegister(r)
	defer cancel()
	c := h.next(t)
	if hs := h.seenHellos(); hs[len(hs)-1].Mode != transport.ModeRegister {
		t.Fatalf("hello %+v", hs[len(hs)-1])
	}
	c.pending(approvalFrame(h.url(), "req-pre"))
	waitView(t, r.Status(), inState(proto.RegisterAwaitingApproval))
	if rec, ok := w.registerRecord(t); !ok || rec.Basis != store.RegisterBasisCode || !bytes.Equal(rec.RootPub, root) ||
		rec.RequestID != "req-pre" {
		t.Fatalf("record %+v", rec)
	}
	if _, ok := w.record(t); ok {
		t.Error("the enrolment resume record was kept beside the registration")
	}
	c.welcome()
	if out := waitRun(t, done); out.err != nil || !out.res.Resumed {
		t.Fatalf("run %+v, %v", out.res, out.err)
	}
	if enr := w.enrolled(t); enr.Check() != store.HubCheckCode || !bytes.Equal(enr.Pin.Pub, root) {
		t.Fatalf("enrollment %+v", enr)
	}
}

// A registration continued from the enrolment resume record of a code
// exchange: the Hub's end of the request before and after the record was
// converted deletes what is left; a Hub without a request of the key stops
// the run without a sign-in and keeps the record for the code; a fresh
// registration does not read that record at all.
func TestPreRegistrationWorkerRecoveryEnds(t *testing.T) {
	t.Run("rejected before the conversion", func(t *testing.T) {
		h := newStubRegHub(t)
		w := lostCodeAnswer(t, h)
		r := w.registerer(t, h.url(), resumingCode)
		done, cancel := startRegister(r)
		defer cancel()
		h.next(t).refuse(proto.CodeRegistrationRejected, "")
		if out := waitRun(t, done); out.err == nil {
			t.Fatal("run ended without an error")
		}
		if _, ok := w.record(t); ok {
			t.Error("the enrolment resume record was kept")
		}
		if _, ok := w.registerRecord(t); ok {
			t.Error("a registration record was written")
		}
	})
	// Another code exchange with the same Hub replaced the record while the
	// recovery waited for the Hub: the delayed rejection of the first
	// request leaves the newer record alone (v0.33.1, e4 followups 12).
	t.Run("rejected after another exchange replaced the record", func(t *testing.T) {
		h := newStubRegHub(t)
		w := lostCodeAnswer(t, h)
		r := w.registerer(t, h.url(), resumingCode)
		done, cancel := startRegister(r)
		defer cancel()
		c := h.next(t)
		newer, _ := w.record(t)
		newer.PairingID = identity.NewPairingCode().PairingID()
		if err := w.st.SaveEnrollResume(context.Background(), newer); err != nil {
			t.Fatal(err)
		}
		c.refuse(proto.CodeRegistrationRejected, "")
		if out := waitRun(t, done); out.err == nil {
			t.Fatal("run ended without an error")
		}
		if got, ok := w.record(t); !ok || got.PairingID != newer.PairingID {
			t.Errorf("the newer enrolment resume record = %+v, %v", got, ok)
		}
	})
	t.Run("expired after the conversion", func(t *testing.T) {
		h := newStubRegHub(t)
		w := lostCodeAnswer(t, h)
		r := w.registerer(t, h.url(), resumingCode)
		done, cancel := startRegister(r)
		defer cancel()
		c := h.next(t)
		c.pending(approvalFrame(h.url(), "req-pre"))
		waitView(t, r.Status(), inState(proto.RegisterAwaitingApproval))
		c.refuse(proto.CodeRegistrationExpired, "")
		if out := waitRun(t, done); out.err == nil {
			t.Fatal("run ended without an error")
		}
		if _, ok := w.record(t); ok {
			t.Error("the enrolment resume record came back")
		}
		if _, ok := w.registerRecord(t); ok {
			t.Error("the registration record was kept")
		}
	})
	// The converted request ended while the Worker was away (offline past
	// the approval deadline): the Hub offers a fresh request by key, which
	// the trust of the old code does not cover. The run stops without a
	// sign-in and deletes the ended record, so that a new code can be used
	// (v0.33.1, e4 followups 11).
	t.Run("ended while the Worker was away, after the conversion", func(t *testing.T) {
		h := newStubRegHub(t)
		w := lostCodeAnswer(t, h)
		r := w.registerer(t, h.url(), resumingCode)
		done, cancel := startRegister(r)
		h.next(t).pending(approvalFrame(h.url(), "req-pre"))
		waitView(t, r.Status(), inState(proto.RegisterAwaitingApproval))
		cancel()
		waitRun(t, done)
		saved, ok := w.registerRecord(t)
		if !ok || saved.RequestID != "req-pre" {
			t.Fatalf("record %+v", saved)
		}
		for _, f := range []proto.RegisterPending{deviceFrame("req-new", "ABCD-EFGH"), approvalFrame(h.url(), "req-other")} {
			if err := w.st.SaveRegisterResume(context.Background(), saved); err != nil {
				t.Fatal(err)
			}
			r := w.registerer(t, h.url())
			done, cancel := startRegister(r)
			h.next(t).pending(f)
			out := waitRun(t, done)
			cancel()
			if !errors.Is(out.err, errCodeRequestEnded) {
				t.Fatalf("run after %s: %v", f.RequestID, out.err)
			}
			if _, ok := w.registerRecord(t); ok {
				t.Fatalf("the ended record was kept after %s", f.RequestID)
			}
			if v, ok := r.Status().Current(); !ok || v.State != RegistrationStopped || v.Account != "" {
				t.Fatalf("view %+v", v)
			}
		}
	})
	t.Run("no request at the Hub", func(t *testing.T) {
		h := newStubRegHub(t)
		w := lostCodeAnswer(t, h)
		r := w.registerer(t, h.url(), resumingCode)
		done, cancel := startRegister(r)
		defer cancel()
		h.next(t).pending(deviceFrame("req-new", "ABCD-EFGH"))
		if out := waitRun(t, done); !errors.Is(out.err, errNoCodeRequest) {
			t.Fatalf("run: %v", out.err)
		}
		if _, ok := w.record(t); !ok {
			t.Error("the enrolment resume record was not kept")
		}
		if _, ok := w.registerRecord(t); ok {
			t.Error("a registration record was written")
		}
	})
	t.Run("registration switched off at the Hub", func(t *testing.T) {
		h := newStubRegHub(t)
		w := lostCodeAnswer(t, h)
		r := w.registerer(t, h.url(), resumingCode)
		done, cancel := startRegister(r)
		defer cancel()
		h.next(t).refuse(proto.CodeRegistrationDisabled, "")
		if out := waitRun(t, done); !errors.Is(out.err, errNoCodeRequest) {
			t.Fatalf("run: %v", out.err)
		}
		if _, ok := w.record(t); !ok {
			t.Error("the enrolment resume record was not kept")
		}
	})
	// The Hub repeats an approval address at another origin than the one
	// the Worker dialled (unverified TLS): the code-bound request keeps
	// waiting without it and the welcome commits.
	t.Run("approval address at another origin", func(t *testing.T) {
		h := newStubRegHub(t)
		w := lostCodeAnswer(t, h)
		r := w.registerer(t, h.url(), resumingCode)
		done, cancel := startRegister(r)
		defer cancel()
		c := h.next(t)
		c.pending(approvalFrame("https://other.example", "req-pre"))
		if v := waitView(t, r.Status(), inState(proto.RegisterAwaitingApproval)); v.ApproveURL != "" {
			t.Fatalf("view %+v", v)
		}
		c.welcome()
		if out := waitRun(t, done); out.err != nil {
			t.Fatalf("run: %v", out.err)
		}
	})
	t.Run("a fresh registration", func(t *testing.T) {
		h := newStubRegHub(t)
		w := lostCodeAnswer(t, h)
		n := len(h.seenHellos())
		if _, err := w.registerer(t, h.url()).Run(context.Background()); !errors.Is(err, ErrEnrollResumeOtherHub) {
			t.Fatalf("run: %v", err)
		}
		if len(h.seenHellos()) != n {
			t.Error("the registration used the root of the code exchange")
		}
		if _, ok := w.record(t); !ok {
			t.Error("the enrolment resume record was not kept")
		}
	})
}

// The service continues a code exchange whose answer was lost: with only the
// enrolment resume record it waits for the request of its key and commits the
// welcome, without the code.
func TestPreRegistrationServiceAfterLostAnswer(t *testing.T) {
	h := newStubRegHub(t)
	w := lostCodeAnswer(t, h)
	s := Settings{Logger: slogTo(w.logs)}
	s.Name = "build-box"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan bool, 1)
	go func() {
		done <- connectorDeps{}.autoRegister(ctx, s, h.url(), identity.FingerprintMatcher{}, w.enr, nil, nil)
	}()
	c := h.next(t)
	if hs := h.seenHellos(); hs[len(hs)-1].Mode != transport.ModeRegister {
		t.Fatalf("hello %+v", hs[len(hs)-1])
	}
	c.pending(approvalFrame(h.url(), "req-pre"))
	c.welcome()
	select {
	case had := <-done:
		if !had {
			t.Fatal("the service did not continue the registration")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the registration did not end")
	}
	if enr := w.enrolled(t); enr.Check() != store.HubCheckCode {
		t.Fatalf("enrollment %+v", enr)
	}
}

// The approval address of a pre-registration's code comes from the outer
// connection, which the code did not authenticate: at another address than
// the one the Worker dialled, it is not shown (owner decision of
// 2026-12-06). The request is bound to the Worker key already: it is kept
// and waits.
func TestPreRegistrationWorkerApprovalAddress(t *testing.T) {
	h := newStubRegHub(t)
	code := identity.NewPairingCode()
	h.mu.Lock()
	h.code = code.Password()
	h.codeAnswer = func() proto.RegisterPending {
		f := approvalFrame("https://other.example", "req-pre")
		f.Type = proto.TypeRegisterPending
		return f
	}()
	h.mu.Unlock()
	w := newCodeWorker(t, "")
	res, err := w.enroller(t, h.url()).Enroll(context.Background(), code)
	if err != nil || res.Registration == nil || res.Registration.ApproveURL != "" ||
		res.Registration.State != proto.RegisterAwaitingApproval {
		t.Fatalf("enroll = %+v, %v", res, err)
	}
	if rec, ok := w.registerRecord(t); !ok || rec.RequestID != "req-pre" || rec.Basis != store.RegisterBasisCode {
		t.Errorf("registration record %+v, %v", rec, ok)
	}
	if _, ok := w.record(t); ok {
		t.Error("the enrolment resume record was kept")
	}
}

// A first install that stopped after the Hub had the Worker key and before
// the settings named the Hub: the service takes the Hub address from the
// record of the registration that waits, before the conversion (the
// enrolment resume record of the code exchange) and after it (the
// registration resume record); nothing without such a record, and nothing
// once the Worker is enrolled (v0.33.1, e4 followups 5).
func TestPreRegistrationServiceHubFromRecord(t *testing.T) {
	ctx := context.Background()
	h := newStubRegHub(t)
	w := lostCodeAnswer(t, h)
	if u, ok := pendingRegistrationHub(ctx, w.enr); !ok || u != h.url() {
		t.Fatalf("before the conversion = %q, %v", u, ok)
	}
	r := w.registerer(t, h.url(), resumingCode)
	done, cancel := startRegister(r)
	defer cancel()
	c := h.next(t)
	c.pending(approvalFrame(h.url(), "req-pre"))
	waitView(t, r.Status(), inState(proto.RegisterAwaitingApproval))
	if _, ok := w.record(t); ok {
		t.Fatal("the enrolment resume record was kept beside the registration")
	}
	if u, ok := pendingRegistrationHub(ctx, w.enr); !ok || u != h.url() {
		t.Fatalf("after the conversion = %q, %v", u, ok)
	}
	c.welcome()
	if out := waitRun(t, done); out.err != nil {
		t.Fatalf("run: %v", out.err)
	}
	if u, ok := pendingRegistrationHub(ctx, w.enr); ok {
		t.Fatalf("enrolled = %q", u)
	}
	if u, ok := pendingRegistrationHub(ctx, newCodeWorker(t, "").enr); ok {
		t.Fatalf("no record = %q", u)
	}
}

// The Hub address that a Worker recovered from the record of its waiting
// registration is saved as the setting server: after the approval the record
// is gone, and the next restart still connects to that Hub instead of
// starting in Solo mode. A server that is set, also an empty one (Solo), is
// kept and nothing is recovered (v0.33.1 gate, finding 6).
func TestPreRegistrationServiceKeepsTheRecoveredHub(t *testing.T) {
	ctx := context.Background()
	h := newStubRegHub(t)
	w := lostCodeAnswer(t, h)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	settings := func(flags config.MapSource) Settings {
		f, err := config.LoadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		return Settings{Logger: slogTo(w.logs), Resolver: &config.Resolver{Registry: config.Default, Role: config.ScopeWorker,
			Flags: flags, File: f, LookupEnv: func(string) (string, bool) { return "", false }}}
	}

	if u, ok := recoverRegistrationHub(ctx, settings(config.MapSource{config.KeyServer: ""}), w.enr); ok {
		t.Fatalf("recovered %q although the server is set empty (Solo)", u)
	}
	if u, ok := recoverRegistrationHub(ctx, settings(nil), w.enr); !ok || u != h.url() {
		t.Fatalf("recovered = %q, %v", u, ok)
	}
	// The approval commits the enrollment and ends the record.
	r := w.registerer(t, h.url(), resumingCode)
	done, cancel := startRegister(r)
	defer cancel()
	c := h.next(t)
	c.pending(approvalFrame(h.url(), "req-pre"))
	waitView(t, r.Status(), inState(proto.RegisterAwaitingApproval))
	c.welcome()
	if out := waitRun(t, done); out.err != nil {
		t.Fatalf("run: %v", out.err)
	}
	// The next start: no record, and the config file names the Hub.
	s := settings(nil)
	if _, ok := recoverRegistrationHub(ctx, s, w.enr); ok {
		t.Fatal("recovered from an enrolled Worker")
	}
	hub, err := config.ResolveWorkerHub(s.Resolver)
	if err != nil || hub.Server != h.url() {
		t.Fatalf("the server after a restart = %q, %v", hub.Server, err)
	}
}
