package workers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/ratelimit"
	"github.com/patrick-1984/ai-minion/internal/testutil/hubcert"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// fakeSignIn is the sign-in port of the tests: the providers are set by the
// test, and every device sign-in returns what the test sends on results.
type fakeSignIn struct {
	mu        sync.Mutex
	providers SignInProviders
	startErr  error
	starts    []string
	results   chan fakeResult
}

type fakeResult struct {
	who SignInIdentity
	err error
}

func (f *fakeSignIn) Providers(context.Context) (SignInProviders, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.providers, nil
}

func (f *fakeSignIn) StartDevice(_ context.Context, providerID string) (*DeviceSignIn, error) {
	f.mu.Lock()
	f.starts = append(f.starts, providerID)
	n, err := len(f.starts), f.startErr
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return &DeviceSignIn{
		VerificationURI: "https://idp.example/device", VerificationURIComplete: fmt.Sprintf("https://idp.example/device?code=CODE-%04d", n),
		UserCode: fmt.Sprintf("CODE-%04d", n), Expiry: time.Now().Add(10 * time.Minute),
		Await: func(ctx context.Context) (SignInIdentity, error) {
			select {
			case r := <-f.results:
				return r.who, r.err
			case <-ctx.Done():
				return SignInIdentity{}, ctx.Err()
			}
		},
	}, nil
}

func (f *fakeSignIn) started() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.starts)
}

func (f *fakeSignIn) set(p SignInProviders, startErr error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.providers, f.startErr = p, startErr
}

// signIn completes the running device sign-in.
func (f *fakeSignIn) signIn(t *testing.T, r fakeResult) {
	t.Helper()
	select {
	case f.results <- r:
	case <-time.After(10 * time.Second):
		t.Fatal("no device sign-in waits")
	}
}

var (
	aliceIdP = SignInIdentity{Issuer: "https://idp.example", Subject: "sub-alice", Email: "alice@example.com"}
	bobIdP   = SignInIdentity{Issuer: "https://idp.example", Subject: "sub-bob", Email: "bob@example.com"}
	oneIdP   = SignInProviders{Registering: []proto.RegisterProvider{{ID: "default", Name: "Example ID"}}, OIDC: true}
)

// regHub is a test Hub with self-registration on. Its store records the Hub
// root, so that a request can be filed and a rotation committed.
type regHub struct {
	*testHub
	regs   *Registrations
	signIn *fakeSignIn
	clock  *testClock
	fpr    identity.Fingerprint

	mu  sync.Mutex
	set config.HubRegistration
}

func newRegHub(t *testing.T, mutate func(*RegistrationOptions)) *regHub {
	t.Helper()
	h := newTestHub(t, nil)
	fpr := h.svc.Identity().Fingerprint()
	if err := h.st.CreateSealedIdentity(context.Background(), store.HubIdentityRow{Pub: h.hub.RootPub(), Fingerprint: fpr.String(), CreatedAt: 1},
		bytes.Repeat([]byte{1}, 32), 1, nil); err != nil {
		t.Fatal(err)
	}
	rh := &regHub{
		testHub: h, fpr: fpr, clock: &testClock{t: time.Now().Truncate(time.Millisecond)},
		signIn: &fakeSignIn{providers: oneIdP, results: make(chan fakeResult)},
		set:    config.HubRegistration{PendingDays: 7, MaxOpenPerIdentity: 5},
	}
	o := RegistrationOptions{
		SignIn: rh.signIn, Clock: rh.clock.Now, SweepInterval: time.Hour, Logger: textLogger(h.logs),
		Settings: func(context.Context) (config.HubRegistration, error) {
			rh.mu.Lock()
			defer rh.mu.Unlock()
			return rh.set, nil
		},
		BaseURL: func(*http.Request) string { return "https://hub.example/" },
	}
	if mutate != nil {
		mutate(&o)
	}
	regs, err := h.svc.EnableRegistration(o)
	if err != nil {
		t.Fatal(err)
	}
	rh.regs = regs
	return rh
}

func (h *regHub) settings(f func(*config.HubRegistration)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	f(&h.set)
}

// regWorker is the Worker side of one register connection.
type regWorker struct {
	t   *testing.T
	res *transport.WorkerResult
	err error
	rec *readRec
}

// connect runs the Worker side of a register handshake, as a Worker that
// checked the Hub's fingerprint.
func (h *regHub) connect(key *identity.Key, features ...string) *regWorker {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := transport.Dial(ctx, h.srv.URL)
	if err != nil {
		h.t.Fatal(err)
	}
	rec := &readRec{Conn: conn}
	res, err := transport.WorkerHandshake(rec, transport.WorkerConfig{
		Key: key, Name: "build-box", Mode: transport.ModeRegister, ExpectHub: identity.MatcherOf(h.fpr),
		Features: append([]string{proto.FeatureRegister}, features...), Facts: transport.WorkerFacts{OS: "linux", Arch: "amd64"}, Timeout: 10 * time.Second,
	})
	if err == nil {
		h.t.Cleanup(func() { _ = res.Channel.Close() })
	}
	return &regWorker{t: h.t, res: res, err: err, rec: rec}
}

// next reads the next frame the Hub sent inside the channel.
func (w *regWorker) next() (string, []byte) {
	w.t.Helper()
	if w.err != nil {
		w.t.Fatalf("the handshake failed: %v", w.err)
	}
	_ = w.res.Channel.SetReadDeadline(time.Now().Add(10 * time.Second))
	defer func() { _ = w.res.Channel.SetReadDeadline(time.Time{}) }()
	body, err := proto.ReadFrame(w.res.Channel, proto.StreamFrameLimit)
	if err != nil {
		w.t.Fatalf("reading the Hub's frame: %v", err)
	}
	typ, _ := proto.FrameType(body)
	return typ, body
}

func (w *regWorker) pending() proto.RegisterPending {
	w.t.Helper()
	typ, body := w.next()
	var f proto.RegisterPending
	if typ != proto.TypeRegisterPending || json.Unmarshal(body, &f) != nil {
		w.t.Fatalf("not a register.pending: %s", body)
	}
	if perr := f.Check(); perr != nil {
		w.t.Fatalf("register.pending %s does not check: %v", body, perr)
	}
	return f
}

func (w *regWorker) refused(code proto.Code) proto.ErrorFrame {
	w.t.Helper()
	typ, body := w.next()
	var f proto.ErrorFrame
	if typ != proto.TypeError || json.Unmarshal(body, &f) != nil || f.Code != code {
		w.t.Fatalf("answer %s, want the error %s", body, code)
	}
	return f
}

func (w *regWorker) welcome() Welcome {
	w.t.Helper()
	typ, body := w.next()
	var f Welcome
	if typ != proto.TypeWelcome || json.Unmarshal(body, &f) != nil {
		w.t.Fatalf("not a welcome: %s", body)
	}
	return f
}

// refusedBeforeKeyWork fails unless the Hub answered the hello with one error
// frame of the code and nothing else.
func (w *regWorker) refusedBeforeKeyWork(code proto.Code) {
	w.t.Helper()
	codeAttempt{err: w.err, rec: w.rec}.refusedBeforeKeyWork(w.t, code)
}

// gone fails unless the Hub ended the connection.
func (w *regWorker) gone() {
	w.t.Helper()
	_ = w.res.Channel.SetReadDeadline(time.Now().Add(10 * time.Second))
	if body, err := proto.ReadFrame(w.res.Channel, proto.StreamFrameLimit); err == nil {
		w.t.Fatalf("the connection is still served: %s", body)
	}
}

func (w *regWorker) close() { _ = w.res.Channel.Close() }

func (h *regHub) requests() []store.RegistrationRequestRow {
	h.t.Helper()
	rows, err := h.st.ListRegistrationRequests(context.Background(), "")
	if err != nil {
		h.t.Fatal(err)
	}
	return rows
}

func (h *regHub) request(id string) store.RegistrationRequestRow {
	h.t.Helper()
	r, err := h.st.RegistrationRequestByID(context.Background(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	return r
}

func (h *regHub) audited(action string) []audit.Entry {
	h.t.Helper()
	page, err := h.audit.List(context.Background(), audit.Filter{Action: action})
	if err != nil {
		h.t.Fatal(err)
	}
	return page.Events
}

// registrationAudits are the audit events of the registration requests.
func (h *regHub) registrationAudits() []audit.Entry {
	h.t.Helper()
	page, err := h.audit.List(context.Background(), audit.Filter{})
	if err != nil {
		h.t.Fatal(err)
	}
	var out []audit.Entry
	for _, e := range page.Events {
		if strings.HasPrefix(e.Action, "registration.") {
			out = append(out, e)
		}
	}
	return out
}

// file connects key, signs in as who with the device sign-in and returns the
// connection, which waits for approval, and its request.
func (h *regHub) file(key *identity.Key, who SignInIdentity) (*regWorker, proto.RegisterPending) {
	h.t.Helper()
	w := h.connect(key)
	w.pending()
	h.signIn.signIn(h.t, fakeResult{who: who})
	p := w.pending()
	if p.State != proto.RegisterAwaitingApproval {
		h.t.Fatalf("after the sign-in: %+v", p)
	}
	return w, p
}

// The device sign-in: the Worker shows the provider's address and code; the
// request is in memory only until the sign-in, then it is filed as a request
// that waits for approval, and the Worker is welcomed once it is a Worker.
func TestRegistrationServiceDeviceSignIn(t *testing.T) {
	h := newRegHub(t, nil)
	ctx := context.Background()
	key := newKey(t)
	w := h.connect(key)
	p := w.pending()
	if p.State != proto.RegisterAwaitingLogin || p.SignIn == nil || p.SignIn.Method != proto.SignInDevice ||
		p.SignIn.VerificationURI != "https://idp.example/device" || p.SignIn.UserCode != "CODE-0001" ||
		p.SignIn.VerificationURIComplete == "" || p.SignIn.ExpiresIn <= 0 || p.SignIn.ExpiresIn > 600 {
		t.Fatalf("the sign-in = %+v %+v", p, p.SignIn)
	}
	if got := h.signIn.started(); !slices.Equal(got, []string{"default"}) {
		t.Errorf("device sign-ins = %v", got)
	}
	// Invisible before the sign-in: no row, no list entry, no audit event.
	if rows := h.requests(); len(rows) != 0 {
		t.Errorf("stored before the sign-in: %+v", rows)
	}
	if list, err := h.regs.Requests(ctx); err != nil || len(list) != 0 {
		t.Errorf("listed before the sign-in: %+v, %v", list, err)
	}
	if ev := h.registrationAudits(); len(ev) != 0 {
		t.Errorf("audited before the sign-in: %+v", ev)
	}

	h.signIn.signIn(t, fakeResult{who: aliceIdP})
	a := w.pending()
	if a.State != proto.RegisterAwaitingApproval || a.RequestID != p.RequestID || a.RequestNonce != p.RequestNonce ||
		a.Identity != "alice@example.com" || a.ApproveURL != "https://hub.example/register/"+p.RequestID {
		t.Fatalf("after the sign-in = %+v", a)
	}
	row := h.request(p.RequestID)
	nonce, _ := base64.RawURLEncoding.DecodeString(p.RequestNonce)
	if row.State != store.RegistrationAwaitingApproval || !bytes.Equal(row.WorkerPub, key.Public()) || !bytes.Equal(row.Nonce, nonce) ||
		row.ProviderID != "default" || row.Issuer != aliceIdP.Issuer || row.Subject != aliceIdP.Subject || row.Email != aliceIdP.Email ||
		row.LocalUserID != "" || row.SignInMethod != store.RegistrationSignInDevice || row.Origin != store.RegistrationOriginClient ||
		row.RootID != h.fpr.String() || row.Name != "build-box" || row.OS != "linux" || row.Arch != "amd64" || row.SourceAddr == "" ||
		row.CreatedAt != store.UnixMS(h.clock.Now()) || row.ExpiresAt != row.CreatedAt+7*24*time.Hour.Milliseconds() {
		t.Fatalf("stored request = %+v", row)
	}
	// D7: the provider and the request's own deadline (not the sign-in code's).
	if a.ProviderName != "Example ID" || a.RequestExpiresAt != requestDeadline(time.UnixMilli(row.ExpiresAt)) {
		t.Errorf("provider and deadline = %q %q", a.ProviderName, a.RequestExpiresAt)
	}
	if p.RequestExpiresAt == "" || p.RequestExpiresAt == a.RequestExpiresAt {
		t.Errorf("sign-in frame deadline = %q (approval %q)", p.RequestExpiresAt, a.RequestExpiresAt)
	}
	if list, err := h.regs.Requests(ctx); err != nil || len(list) != 1 || list[0].ID != p.RequestID {
		t.Errorf("listed after the sign-in: %+v, %v", list, err)
	}
	// The Hub and the Worker compute the same confirmation code from public
	// values: the root the Worker authenticated, its key and the nonce.
	hubCode, err1 := identity.ConfirmCode(h.hub.RootPub(), row.WorkerPub, row.Nonce)
	workerCode, err2 := identity.ConfirmCode(w.res.Pin.Pub, key.Public(), nonce)
	if err1 != nil || err2 != nil || hubCode != workerCode {
		t.Errorf("confirmation codes %q %q (%v %v)", hubCode, workerCode, err1, err2)
	}
	ev := h.audited(AuditRegistrationRequest)
	if len(ev) != 1 || ev[0].Target != p.RequestID || ev[0].Actor != "worker:"+string(fingerprintOfPub(key.Public())) ||
		ev[0].Detail != "method=device provider=default" {
		t.Errorf("audit = %+v", ev)
	}
	raw, _ := json.Marshal(h.registrationAudits())
	if bytes.Contains(raw, []byte("alice@example.com")) {
		t.Error("the e-mail address reached the audit log")
	}

	// The approval makes the key a Worker: the waiting connection gets its
	// welcome.
	wr := h.enrol(key, alice.UserID, "build-box")
	h.regs.wake(hex.EncodeToString(key.Public()))
	if got := w.welcome(); got.WorkerID != wr.ID {
		t.Fatalf("welcome = %+v", got)
	}
}

// The limits apply after the hello and before any key work: the register rate
// limit by client address and the pending limits for a key without a request
// in memory. With no provider that may register, the Worker is told that
// self-registration is off.
func TestRegistrationServiceLimits(t *testing.T) {
	t.Run("rate limit", func(t *testing.T) {
		lim, err := ratelimit.New(ratelimit.Config{Policies: map[ratelimit.Policy]ratelimit.Spec{
			ratelimit.PolicyRegister: {IP: ratelimit.Bucket{Burst: 1, Interval: time.Hour}, Target: ratelimit.Bucket{Burst: 1, Interval: time.Hour}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		h := newRegHub(t, func(o *RegistrationOptions) { o.Limiter = lim })
		h.connect(newKey(t)).pending()
		h.connect(newKey(t)).refusedBeforeKeyWork(proto.CodeRateLimited)
	})

	for _, tc := range []struct {
		name string
		o    func(*RegistrationOptions)
	}{
		{"pending in total", func(o *RegistrationOptions) { o.MaxPending = 1 }},
		{"pending per client network", func(o *RegistrationOptions) { o.MaxPendingPerIP = 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newRegHub(t, tc.o)
			key := newKey(t)
			first := h.connect(key)
			p := first.pending()
			h.connect(newKey(t)).refusedBeforeKeyWork(proto.CodeRateLimited)
			// The key that holds the slot comes back to its request.
			first.close()
			if again := h.connect(key).pending(); again.RequestID != p.RequestID {
				t.Errorf("reconnect = %+v, want the request %s", again, p.RequestID)
			}
		})
	}

	// A filed request leaves the memory: its Worker comes back to it also
	// while new sign-ins fill the pending limits.
	t.Run("filed request at the limit", func(t *testing.T) {
		h := newRegHub(t, func(o *RegistrationOptions) { o.MaxPending = 1 })
		key := newKey(t)
		w, p := h.file(key, aliceIdP)
		w.close()
		h.connect(newKey(t)).pending()
		h.connect(newKey(t)).refusedBeforeKeyWork(proto.CodeRateLimited)
		if again := h.connect(key).pending(); again.RequestID != p.RequestID || again.State != proto.RegisterAwaitingApproval {
			t.Errorf("reconnect = %+v, want the filed request %s", again, p.RequestID)
		}
		// A request whose deadline passed needs a new sign-in: the limits
		// hold its key before the key work.
		h.clock.Advance(8 * 24 * time.Hour)
		h.connect(key).refusedBeforeKeyWork(proto.CodeRateLimited)
	})

	t.Run("mode not enabled", func(t *testing.T) {
		// Without EnableRegistration (a Hub without the registration
		// module) the Hub refuses the mode before any key work.
		h := &regHub{testHub: newTestHub(t, nil)}
		h.fpr = h.svc.Identity().Fingerprint()
		h.connect(newKey(t)).refusedBeforeKeyWork(proto.CodeInvalidArgument)
	})

	t.Run("self-registration off", func(t *testing.T) {
		h := newRegHub(t, nil)
		for _, provs := range []SignInProviders{{OIDC: true}, {}} {
			h.signIn.set(provs, nil)
			f := h.connect(newKey(t)).refused(proto.CodeRegistrationDisabled)
			if !strings.Contains(f.Message, "invitation code") {
				t.Errorf("message = %q", f.Message)
			}
		}
		// Local accounts apply only to a Hub without an OIDC provider.
		h.settings(func(s *config.HubRegistration) { s.LocalAccounts = true })
		h.signIn.set(SignInProviders{OIDC: true}, nil)
		h.connect(newKey(t)).refused(proto.CodeRegistrationDisabled)
		if n := h.regs.inMemory(); n != 0 {
			t.Errorf("%d requests in memory", n)
		}
	})

	// The check of a key renewal (A1-1): refused before the handshake while
	// registration is off for everyone, whatever its key; a stored request
	// is still answered to its Worker.
	t.Run("renewal check", func(t *testing.T) {
		h := newRegHub(t, nil)
		conn, facts, err := transport.DialInfo(context.Background(), h.srv.URL)
		if err != nil || !facts.RegisterCheck {
			t.Fatalf("the upgrade answer does not announce the check: %v %+v", err, facts)
		}
		_ = conn.Close()
		waiting := newKey(t)
		_, filed := h.file(waiting, aliceIdP)
		w := h.connect(newKey(t), proto.FeatureRegisterCheck)
		w.pending() // registration on: the check passes the admission
		w.close()
		h.signIn.set(SignInProviders{OIDC: true}, nil)
		h.connect(newKey(t), proto.FeatureRegisterCheck).refusedBeforeKeyWork(proto.CodeRegistrationDisabled)
		h.connect(waiting, proto.FeatureRegisterCheck).refusedBeforeKeyWork(proto.CodeRegistrationDisabled)
		if p := h.connect(waiting).pending(); p.RequestID != filed.RequestID || p.State != proto.RegisterAwaitingApproval {
			t.Errorf("the stored request = %+v", p)
		}
		// Local accounts on a Hub without a provider register: the check passes.
		h.settings(func(s *config.HubRegistration) { s.LocalAccounts = true })
		h.signIn.set(SignInProviders{}, nil)
		if w := h.connect(newKey(t), proto.FeatureRegisterCheck); w.err != nil {
			t.Errorf("local accounts: %v", w.err)
		}
	})
}

// inMemory is the number of requests in memory.
func (s *Registrations) inMemory() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.live)
}

// When device login is not available, or the device sign-in fails, the
// request changes to the sign-in on the Hub page, which gets its time anew;
// the page files it. A Hub without OIDC uses the page with local accounts.
func TestRegistrationServicePageMethod(t *testing.T) {
	ctx := context.Background()
	t.Run("device login not available", func(t *testing.T) {
		h := newRegHub(t, nil)
		h.signIn.set(oneIdP, ErrSignInUnavailable)
		w := h.connect(newKey(t))
		p := w.pending()
		if p.SignIn == nil || p.SignIn.Method != proto.SignInPage || p.SignIn.URL != "https://hub.example/register/"+p.RequestID {
			t.Fatalf("the sign-in = %+v", p.SignIn)
		}
		if err := h.regs.SignedIn(ctx, "no-such-request", aliceIdP); !errors.Is(err, ErrRegistrationNotWaiting) {
			t.Errorf("SignedIn(unknown) = %v", err)
		}
		who := aliceIdP
		who.ProviderID = "default"
		if err := h.regs.SignedIn(ctx, p.RequestID, who); err != nil {
			t.Fatal(err)
		}
		if a := w.pending(); a.State != proto.RegisterAwaitingApproval || a.RequestID != p.RequestID || a.Identity != "alice@example.com" {
			t.Fatalf("after the sign-in = %+v", a)
		}
		if row := h.request(p.RequestID); row.SignInMethod != store.RegistrationSignInPage || row.ProviderID != "default" {
			t.Errorf("stored request = %+v", row)
		}
		// Once filed, the request no longer waits for a page sign-in.
		if err := h.regs.SignedIn(ctx, p.RequestID, who); !errors.Is(err, ErrRegistrationNotWaiting) {
			t.Errorf("SignedIn(filed) = %v", err)
		}
	})

	t.Run("device sign-in fails", func(t *testing.T) {
		h := newRegHub(t, nil)
		w := h.connect(newKey(t))
		p := w.pending()
		h.clock.Advance(10 * time.Minute)
		h.signIn.signIn(t, fakeResult{err: errors.New("polling failed")})
		pg := w.pending()
		if pg.RequestID != p.RequestID || pg.SignIn == nil || pg.SignIn.Method != proto.SignInPage {
			t.Fatalf("after the failure = %+v", pg)
		}
		// 20 minutes after the start the page still waits: it got its 15
		// minutes anew.
		h.clock.Advance(10 * time.Minute)
		h.regs.Sweep(ctx)
		who := bobIdP
		who.ProviderID = "default"
		if err := h.regs.SignedIn(ctx, p.RequestID, who); err != nil {
			t.Fatal(err)
		}
		if a := w.pending(); a.State != proto.RegisterAwaitingApproval {
			t.Fatalf("after the sign-in = %+v", a)
		}
	})

	// A device sign-in whose time on the Hub ends while the provider's code
	// is still valid changes to the Hub page with its own time; the page's
	// time then ends the request.
	t.Run("the device sign-in's time is over", func(t *testing.T) {
		h := newRegHub(t, nil)
		w := h.connect(newKey(t))
		p := w.pending()
		if p.SignIn == nil || p.SignIn.Method != proto.SignInDevice {
			t.Fatalf("first = %+v", p)
		}
		h.clock.Advance(RegistrationLoginTTL)
		h.regs.Sweep(ctx)
		pg := w.pending()
		if pg.RequestID != p.RequestID || pg.SignIn == nil || pg.SignIn.Method != proto.SignInPage {
			t.Fatalf("after the device's time = %+v", pg)
		}
		h.clock.Advance(RegistrationLoginTTL)
		h.regs.Sweep(ctx)
		w.refused(proto.CodeRegistrationExpired)
		if rows := h.requests(); len(rows) != 0 {
			t.Errorf("stored: %+v", rows)
		}
	})

	t.Run("the page's time is over", func(t *testing.T) {
		h := newRegHub(t, nil)
		h.signIn.set(oneIdP, ErrSignInUnavailable)
		w := h.connect(newKey(t))
		p := w.pending()
		h.clock.Advance(RegistrationLoginTTL)
		h.regs.Sweep(ctx)
		w.refused(proto.CodeRegistrationExpired)
		if err := h.regs.SignedIn(ctx, p.RequestID, aliceIdP); !errors.Is(err, ErrRegistrationNotWaiting) {
			t.Errorf("SignedIn(expired) = %v", err)
		}
		if rows := h.requests(); len(rows) != 0 {
			t.Errorf("stored: %+v", rows)
		}
	})

	t.Run("the time ends while the filing waits", func(t *testing.T) {
		var h *regHub
		var late atomic.Bool
		h = newRegHub(t, func(o *RegistrationOptions) {
			read := o.Settings
			o.Settings = func(ctx context.Context) (config.HubRegistration, error) {
				if late.Load() {
					h.clock.Advance(RegistrationLoginTTL)
				}
				return read(ctx)
			}
		})
		h.signIn.set(oneIdP, ErrSignInUnavailable)
		w := h.connect(newKey(t))
		p := w.pending()
		late.Store(true)
		who := aliceIdP
		who.ProviderID = "default"
		if err := h.regs.SignedIn(ctx, p.RequestID, who); proto.CodeOf(err) != proto.CodeRegistrationExpired {
			t.Errorf("SignedIn(late) = %v", err)
		}
		w.refused(proto.CodeRegistrationExpired)
		if rows := h.requests(); len(rows) != 0 {
			t.Errorf("stored: %+v", rows)
		}
	})

	t.Run("local accounts", func(t *testing.T) {
		h := newRegHub(t, nil)
		h.svc.SetOwnerNames(func(_ context.Context, id string) string { return "name-of-" + id })
		h.signIn.set(SignInProviders{}, nil)
		h.settings(func(s *config.HubRegistration) { s.LocalAccounts = true })
		w := h.connect(newKey(t))
		p := w.pending()
		if p.SignIn == nil || p.SignIn.Method != proto.SignInPage {
			t.Fatalf("the sign-in = %+v", p.SignIn)
		}
		if err := h.regs.SignedIn(ctx, p.RequestID, SignInIdentity{LocalUserID: alice.UserID}); err != nil {
			t.Fatal(err)
		}
		if a := w.pending(); a.Identity != "name-of-"+alice.UserID {
			t.Fatalf("after the sign-in = %+v", a)
		}
		if row := h.request(p.RequestID); row.LocalUserID != alice.UserID || row.Issuer != "" || row.ProviderID != "" {
			t.Errorf("stored request = %+v", row)
		}
		if len(h.signIn.started()) != 0 {
			t.Errorf("device sign-ins = %v", h.signIn.started())
		}
		if ev := h.audited(AuditRegistrationRequest); len(ev) != 1 || ev[0].Detail != "method=page" {
			t.Errorf("audit = %+v", ev)
		}
	})
}

// A refused sign-in is told with its reason; nothing is stored, the refusal
// is audited, and the request keeps waiting: the next connection signs in
// again with a new code, with the same method. A refusal on the Hub page is
// told the same way.
func TestRegistrationServiceRefusals(t *testing.T) {
	for _, reason := range []string{proto.SignInRefusedDomain, proto.SignInRefusedEmailUnverified, proto.SignInRefusedAtProvider} {
		t.Run(reason, func(t *testing.T) {
			h := newRegHub(t, nil)
			key := newKey(t)
			w := h.connect(key)
			p := w.pending()
			h.signIn.signIn(t, fakeResult{err: fmt.Errorf("wrapped: %w", &SignInRefusedError{Reason: reason})})
			f := w.refused(proto.CodeSignInRefused)
			var d struct{ Reason string }
			if json.Unmarshal(f.Details, &d) != nil || d.Reason != reason {
				t.Errorf("details = %s", f.Details)
			}
			if rows := h.requests(); len(rows) != 0 {
				t.Errorf("stored: %+v", rows)
			}
			if ev := h.audited(AuditRegistrationSignInRefused); len(ev) != 1 || ev[0].Detail != "reason="+reason || ev[0].Target != p.RequestID {
				t.Errorf("audit = %+v", ev)
			}
			again := h.connect(key).pending()
			if again.RequestID != p.RequestID || again.SignIn == nil || again.SignIn.Method != proto.SignInDevice ||
				again.SignIn.UserCode == p.SignIn.UserCode {
				t.Errorf("the next connection = %+v %+v", again, again.SignIn)
			}
		})
	}

	// The policy is checked again once the filing holds the write lock: a
	// provider or domain change made meanwhile refuses the sign-in.
	t.Run("changed while filed", func(t *testing.T) {
		h := newRegHub(t, nil)
		key := newKey(t)
		w := h.connect(key)
		p := w.pending()
		who := aliceIdP
		who.Recheck = func(context.Context) error { return &SignInRefusedError{Reason: proto.SignInRefusedDomain} }
		h.signIn.signIn(t, fakeResult{who: who})
		f := w.refused(proto.CodeSignInRefused)
		var d struct{ Reason string }
		if json.Unmarshal(f.Details, &d) != nil || d.Reason != proto.SignInRefusedDomain {
			t.Errorf("details = %s", f.Details)
		}
		if rows := h.requests(); len(rows) != 0 {
			t.Errorf("stored: %+v", rows)
		}
		if ev := h.audited(AuditRegistrationSignInRefused); len(ev) != 1 || ev[0].Target != p.RequestID {
			t.Errorf("audit = %+v", ev)
		}
		if again := h.connect(key).pending(); again.RequestID != p.RequestID || again.SignIn == nil {
			t.Errorf("the next connection = %+v", again)
		}
	})

	t.Run("on the page", func(t *testing.T) {
		h := newRegHub(t, nil)
		h.signIn.set(oneIdP, ErrSignInUnavailable)
		key := newKey(t)
		w := h.connect(key)
		p := w.pending()
		if err := h.regs.SignInRefused(context.Background(), p.RequestID, proto.SignInRefusedDomain); err != nil {
			t.Fatal(err)
		}
		w.refused(proto.CodeSignInRefused)
		if again := h.connect(key).pending(); again.RequestID != p.RequestID || again.SignIn.Method != proto.SignInPage {
			t.Errorf("the next connection = %+v", again)
		}
	})
}

// With several providers the Worker is asked which one, and the device
// sign-in runs at the chosen one; a provider the Hub does not offer is
// refused.
func TestRegistrationServiceProviderChoice(t *testing.T) {
	h := newRegHub(t, nil)
	two := SignInProviders{Registering: []proto.RegisterProvider{{ID: "default", Name: "Example ID"}, {ID: "corp", Name: "Corp ID"}}, OIDC: true}
	h.signIn.set(two, nil)
	key := newKey(t)
	w := h.connect(key)
	p := w.pending()
	if p.State != proto.RegisterAwaitingLogin || p.SignIn != nil || !slices.Equal(p.Providers, two.Registering) {
		t.Fatalf("the choice = %+v", p)
	}
	if err := proto.WriteFrame(w.res.Channel, proto.StreamFrameLimit, proto.RegisterChoose{Type: proto.TypeRegisterChoose, ProviderID: "corp"}); err != nil {
		t.Fatal(err)
	}
	s := w.pending()
	if s.RequestID != p.RequestID || s.SignIn == nil || s.SignIn.Method != proto.SignInDevice {
		t.Fatalf("after the choice = %+v", s)
	}
	if got := h.signIn.started(); !slices.Equal(got, []string{"corp"}) {
		t.Errorf("device sign-ins = %v", got)
	}
	h.signIn.signIn(t, fakeResult{who: aliceIdP})
	if a := w.pending(); a.State != proto.RegisterAwaitingApproval {
		t.Fatalf("after the sign-in = %+v", a)
	}
	if row := h.request(p.RequestID); row.ProviderID != "corp" {
		t.Errorf("stored request = %+v", row)
	}

	// A Worker that leaves the choice to the Hub page: it is not asked; it
	// gets the page sign-in, and the page lists the providers. The asked
	// Worker above has none on its page.
	if got := h.regs.PageProviders(p.RequestID); len(got) != 0 {
		t.Fatalf("an asked Worker's request lists providers on the page: %+v", got)
	}
	paged := h.connect(newKey(t), proto.FeatureRegisterPageChoice)
	pp := paged.pending()
	if pp.State != proto.RegisterAwaitingLogin || len(pp.Providers) != 0 || pp.SignIn == nil || pp.SignIn.Method != proto.SignInPage ||
		!strings.HasSuffix(pp.SignIn.URL, RegisterPagePath(pp.RequestID)) {
		t.Fatalf("the page sign-in = %+v", pp)
	}
	if got := h.regs.PageProviders(pp.RequestID); !slices.Equal(got, two.Registering) {
		t.Fatalf("page providers = %+v", got)
	}
	if _, _, ok := h.regs.PageSignIn(pp.RequestID); ok {
		t.Error("a provider was chosen before the person chose")
	}
	if err := h.regs.SignedIn(context.Background(), pp.RequestID, SignInIdentity{ProviderID: "corp", Issuer: aliceIdP.Issuer,
		Subject: aliceIdP.Subject, Email: aliceIdP.Email}); err != nil {
		t.Fatal(err)
	}
	if a := paged.pending(); a.State != proto.RegisterAwaitingApproval {
		t.Fatalf("after the page sign-in = %+v", a)
	}
	if row := h.request(pp.RequestID); row.ProviderID != "corp" {
		t.Errorf("stored request = %+v", row)
	}

	other := h.connect(newKey(t))
	other.pending()
	if err := proto.WriteFrame(other.res.Channel, proto.StreamFrameLimit, proto.RegisterChoose{Type: proto.TypeRegisterChoose, ProviderID: "nope"}); err != nil {
		t.Fatal(err)
	}
	other.refused(proto.CodeInvalidArgument)
}

// One identity holds at most registration_max_open_per_identity open
// requests; another one may still file.
func TestRegistrationServiceLimitPerIdentity(t *testing.T) {
	h := newRegHub(t, nil)
	h.settings(func(s *config.HubRegistration) { s.MaxOpenPerIdentity = 1 })
	h.file(newKey(t), aliceIdP)
	key := newKey(t)
	w := h.connect(key)
	p := w.pending()
	h.signIn.signIn(t, fakeResult{who: aliceIdP})
	w.refused(proto.CodeTooManyOpenRequests)
	if rows := h.requests(); len(rows) != 1 {
		t.Errorf("stored: %+v", rows)
	}
	// The request keeps waiting: another account files it.
	w = h.connect(key)
	if again := w.pending(); again.RequestID != p.RequestID {
		t.Fatalf("the next connection = %+v", again)
	}
	h.signIn.signIn(t, fakeResult{who: bobIdP})
	if a := w.pending(); a.State != proto.RegisterAwaitingApproval || a.Identity != "bob@example.com" {
		t.Fatalf("after the sign-in = %+v", a)
	}
}

// A Worker that comes back is answered by its key: the open request, the
// sign-in that runs (same address and code), welcome, rejected, the signed
// revoke, or a new request when the Hub knows nothing open.
func TestRegistrationServiceReconnect(t *testing.T) {
	ctx := context.Background()
	t.Run("sign-in in progress", func(t *testing.T) {
		h := newRegHub(t, nil)
		key := newKey(t)
		w := h.connect(key)
		p := w.pending()
		w.close()
		again := h.connect(key).pending()
		if again.RequestID != p.RequestID || again.SignIn.UserCode != p.SignIn.UserCode || again.SignIn.VerificationURI != p.SignIn.VerificationURI {
			t.Errorf("reconnect = %+v, want %+v", again.SignIn, p.SignIn)
		}
		if n := len(h.signIn.started()); n != 1 {
			t.Errorf("%d device sign-ins", n)
		}
	})

	t.Run("open request", func(t *testing.T) {
		h := newRegHub(t, nil)
		key := newKey(t)
		w, p := h.file(key, aliceIdP)
		w.close()
		again := h.connect(key).pending()
		if again.RequestID != p.RequestID || again.RequestNonce != p.RequestNonce || again.State != p.State ||
			again.Identity != p.Identity || again.ApproveURL != p.ApproveURL {
			t.Errorf("reconnect = %+v, want %+v", again, p)
		}
	})

	t.Run("a newer connection replaces an older one", func(t *testing.T) {
		h := newRegHub(t, nil)
		key := newKey(t)
		old, p := h.file(key, aliceIdP)
		if again := h.connect(key).pending(); again.RequestID != p.RequestID {
			t.Errorf("reconnect = %+v", again)
		}
		old.gone()
	})

	t.Run("welcome", func(t *testing.T) {
		h := newRegHub(t, nil)
		key := newKey(t)
		wr := h.enrol(key, alice.UserID, "build-box")
		if got := h.connect(key).welcome(); got.WorkerID != wr.ID {
			t.Errorf("welcome = %+v", got)
		}
	})

	t.Run("removed", func(t *testing.T) {
		h := newRegHub(t, nil)
		key := newKey(t)
		wr := h.enrol(key, alice.UserID, "build-box")
		if err := h.st.TombstoneWorker(ctx, wr.ID, alice.UserID, time.Now().UnixMilli()); err != nil {
			t.Fatal(err)
		}
		w := h.connect(key)
		if typ, body := w.next(); typ != proto.TypeRevoke {
			t.Errorf("answer = %s, want the signed revoke", body)
		}
	})

	t.Run("rejected", func(t *testing.T) {
		h := newApprovalHub(t, nil)
		key := newKey(t)
		w, p := h.file(key, aliceIdP)
		reject := func(id string) {
			if err := h.st.RejectRegistrationRequest(ctx, store.RejectRegistrationParams{ID: id, DecidedBy: root.UserID, Admin: true, NowMS: store.UnixMS(h.clock.Now())}); err != nil {
				t.Fatal(err)
			}
			h.regs.wake(hex.EncodeToString(key.Public()))
		}
		// The waiting connection is told at once.
		reject(p.RequestID)
		w.refused(proto.CodeRegistrationRejected)
		// A reconnect is told as well, until a sign-in's time has passed.
		h.clock.Advance(RegistrationLoginTTL - time.Minute)
		h.connect(key).refused(proto.CodeRegistrationRejected)
		h.clock.Advance(time.Minute)
		again := h.connect(key).pending()
		if again.RequestID == p.RequestID || again.State != proto.RegisterAwaitingLogin {
			t.Errorf("after the rejection = %+v, want a new request", again)
		}
	})

	t.Run("expired", func(t *testing.T) {
		h := newRegHub(t, nil)
		key := newKey(t)
		w, p := h.file(key, aliceIdP)
		h.clock.Advance(7 * 24 * time.Hour)
		if n := h.regs.Sweep(ctx); n != 1 {
			t.Errorf("Sweep closed %d", n)
		}
		w.refused(proto.CodeRegistrationExpired)
		if row := h.request(p.RequestID); row.State != store.RegistrationExpired {
			t.Errorf("stored request = %+v", row)
		}
		if ev := h.audited(AuditRegistrationExpire); len(ev) != 1 || ev[0].Target != p.RequestID {
			t.Errorf("audit = %+v", ev)
		}
		again := h.connect(key).pending()
		if again.RequestID == p.RequestID || again.State != proto.RegisterAwaitingLogin {
			t.Errorf("after the expiry = %+v, want a new request", again)
		}
	})

	t.Run("sign-in time over", func(t *testing.T) {
		h := newRegHub(t, nil)
		key := newKey(t)
		w := h.connect(key)
		p := w.pending()
		// The device sign-in's time, then the Hub page's.
		h.clock.Advance(RegistrationLoginTTL)
		h.regs.Sweep(ctx)
		w.pending()
		h.clock.Advance(RegistrationLoginTTL)
		h.regs.Sweep(ctx)
		w.refused(proto.CodeRegistrationExpired)
		if again := h.connect(key).pending(); again.RequestID == p.RequestID {
			t.Errorf("after the time = %+v, want a new request", again)
		}
	})
}

// A rotation of the Hub root closes the requests that wait for approval and
// ends the requests in memory, while a certificate reissue under the same
// root ends nothing (flow 4.6); a sign-in under a root that is no longer the
// recorded one files nothing.
func TestRegistrationServiceRotation(t *testing.T) {
	ctx := context.Background()
	t.Run("open request", func(t *testing.T) {
		h := newRegHub(t, nil)
		w, p := h.file(newKey(t), aliceIdP)
		next := hubcert.New(t)
		h.rotateInStore(next)
		if row := h.request(p.RequestID); row.State != store.RegistrationExpired || row.DecidedAt == 0 {
			t.Fatalf("after the rotation = %+v", row)
		}
		h.id.Activate(next)
		h.regs.Sweep(ctx)
		w.refused(proto.CodeRegistrationExpired)
		if list, err := h.regs.Requests(ctx); err != nil || len(list) != 0 {
			t.Errorf("listed after the rotation: %+v, %v", list, err)
		}
	})

	t.Run("request in memory", func(t *testing.T) {
		h := newRegHub(t, nil)
		key := newKey(t)
		w := h.connect(key)
		p := w.pending()
		// A reissue keeps the root: the request keeps waiting.
		h.id.Activate(h.hub.Next(t, 2))
		h.regs.Sweep(ctx)
		if again := h.connect(key).pending(); again.RequestID != p.RequestID {
			t.Errorf("after the reissue = %+v, want the same request", again)
		}
		// A new root ends it.
		w = h.connect(key)
		w.pending()
		next := hubcert.New(t)
		h.rotateInStore(next)
		h.id.Activate(next)
		h.regs.Sweep(ctx)
		w.refused(proto.CodeRegistrationExpired)
	})

	t.Run("sign-in after the rotation committed", func(t *testing.T) {
		h := newRegHub(t, nil)
		w := h.connect(newKey(t))
		w.pending()
		h.rotateInStore(hubcert.New(t))
		h.signIn.signIn(t, fakeResult{who: aliceIdP})
		w.refused(proto.CodeRegistrationExpired)
		if rows := h.requests(); len(rows) != 0 {
			t.Errorf("stored: %+v", rows)
		}
	})
}

// PageSignIn tells the registration page only how the person signs in for a
// request that waits for a sign-in on the Hub page: through its provider, or
// with a local Hub account (H9, W5, P20). A device sign-in, a filed request,
// a request whose time is over and an unknown id wait for no page sign-in.
func TestRegisterPageSignIn(t *testing.T) {
	ctx := context.Background()
	t.Run("provider", func(t *testing.T) {
		h := newRegHub(t, nil)
		w := h.connect(newKey(t))
		p := w.pending()
		if _, _, ok := h.regs.PageSignIn(p.RequestID); ok {
			t.Error("a request with a device sign-in waits for a page sign-in")
		}
		h.signIn.signIn(t, fakeResult{err: errors.New("polling failed")})
		if pg := w.pending(); pg.SignIn == nil || pg.SignIn.Method != proto.SignInPage {
			t.Fatalf("after the failure = %+v", pg)
		}
		if id, local, ok := h.regs.PageSignIn(p.RequestID); !ok || local || id != "default" {
			t.Errorf("PageSignIn = %q %v %v", id, local, ok)
		}
		if _, _, ok := h.regs.PageSignIn("no-such-request"); ok {
			t.Error("an unknown request waits for a page sign-in")
		}
		who := aliceIdP
		who.ProviderID = "default"
		if err := h.regs.SignedIn(ctx, p.RequestID, who); err != nil {
			t.Fatal(err)
		}
		if _, _, ok := h.regs.PageSignIn(p.RequestID); ok {
			t.Error("a filed request waits for a page sign-in")
		}
	})

	t.Run("local account", func(t *testing.T) {
		h := newRegHub(t, nil)
		h.signIn.set(SignInProviders{}, nil)
		h.settings(func(s *config.HubRegistration) { s.LocalAccounts = true })
		w := h.connect(newKey(t))
		p := w.pending()
		if id, local, ok := h.regs.PageSignIn(p.RequestID); !ok || !local || id != "" {
			t.Errorf("PageSignIn = %q %v %v", id, local, ok)
		}
		h.clock.Advance(RegistrationLoginTTL)
		h.regs.Sweep(ctx)
		w.refused(proto.CodeRegistrationExpired)
		if _, _, ok := h.regs.PageSignIn(p.RequestID); ok {
			t.Error("a request whose time is over waits for a page sign-in")
		}
	})
}
