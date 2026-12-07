package cli

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/service"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// --- a registration of a test (it stands for agent.Registerer) --------------

// regStep is one view the registration shows; withChoice waits for the
// person's choice of a provider before the next step.
type regStep struct {
	view       agent.RegistrationView
	withChoice bool
}

// fakeRegistration shows the views of its steps one after the other, each
// until the command has looked at it, and then returns result (approved), err,
// or waits until the command ends the run (the resume record stays).
type fakeRegistration struct {
	t      *testing.T
	steps  []regStep
	result *agent.RegisterResult
	err    error

	mu        sync.Mutex
	cfg       agent.RegisterConfig
	cur       *agent.RegistrationView
	looked    bool
	changed   chan struct{}
	choice    chan string
	chosen    []string
	started   int
	cancelled bool
}

func newFakeRegistration(t *testing.T, steps ...regStep) *fakeRegistration {
	return &fakeRegistration{t: t, steps: steps, changed: make(chan struct{})}
}

// approvedRegistration is a registration that is approved at once.
func approvedRegistration(t *testing.T) *fakeRegistration {
	r := newFakeRegistration(t)
	r.result = &agent.RegisterResult{}
	return r
}

func (r *fakeRegistration) make(cfg agent.RegisterConfig) (func(context.Context) (agent.RegisterResult, error), registrationViews, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg = cfg
	r.started++
	return r.run, r, nil
}

func (r *fakeRegistration) Current() (agent.RegistrationView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cur == nil {
		return agent.RegistrationView{}, false
	}
	r.looked = true
	return *r.cur, true
}

func (r *fakeRegistration) Changed() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.changed
}

func (r *fakeRegistration) Choose(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.choice == nil {
		return agent.ErrNoProviderChoice
	}
	r.chosen = append(r.chosen, id)
	select {
	case r.choice <- id:
	default:
	}
	return nil
}

func (r *fakeRegistration) set(v agent.RegistrationView, choice chan string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cur, r.looked, r.choice = &v, false, choice
	close(r.changed)
	r.changed = make(chan struct{})
}

func (r *fakeRegistration) run(ctx context.Context) (agent.RegisterResult, error) {
	for _, st := range r.steps {
		var ch chan string
		if st.withChoice {
			ch = make(chan string, 1)
		}
		r.set(st.view, ch)
		if ch != nil {
			select {
			case <-ch:
			case <-ctx.Done():
				return r.stop(ctx)
			}
			continue
		}
		for {
			r.mu.Lock()
			looked := r.looked
			r.mu.Unlock()
			if looked {
				break
			}
			select {
			case <-ctx.Done():
				return r.stop(ctx)
			case <-time.After(time.Millisecond):
			}
		}
	}
	switch {
	case r.result != nil:
		return *r.result, nil
	case r.err != nil:
		return agent.RegisterResult{}, r.err
	}
	<-ctx.Done()
	return r.stop(ctx)
}

func (r *fakeRegistration) stop(ctx context.Context) (agent.RegisterResult, error) {
	r.mu.Lock()
	r.cancelled = true
	r.mu.Unlock()
	return agent.RegisterResult{}, ctx.Err()
}

func (r *fakeRegistration) seen() (cfg agent.RegisterConfig, started int, cancelled bool, chosen []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg, r.started, r.cancelled, append([]string(nil), r.chosen...)
}

// fakeWorkerStatus is the status of the running Worker: the reports one after
// the other, the last one repeated.
type fakeWorkerStatus struct {
	mu      sync.Mutex
	reports []agent.StatusReport
	calls   int
}

func (s *fakeWorkerStatus) read(context.Context, string, *ownerSetup) (agent.StatusReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := min(s.calls, len(s.reports)-1)
	s.calls++
	return s.reports[i], nil
}

// browserLog records the addresses opened in the browser.
type browserLog struct {
	mu     sync.Mutex
	opened []string
}

func (b *browserLog) open(addr string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.opened = append(b.opened, addr)
	return true
}

func (b *browserLog) list() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.opened...)
}

const (
	regHub        = "https://hub.example:8443"
	regDeviceAddr = "https://idp.example/device"
	regApprove    = "https://hub.example:8443/register/8f3k2m"
)

func deviceView(code string) agent.RegistrationView {
	return agent.RegistrationView{State: proto.RegisterAwaitingLogin, Method: proto.SignInDevice, Address: regDeviceAddr,
		AddressComplete: regDeviceAddr + "?user_code=" + code, SignInCode: code,
		SignInExpiresAt: time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339)}
}

func pageView() agent.RegistrationView {
	return agent.RegistrationView{State: proto.RegisterAwaitingLogin, Method: proto.SignInPage, Address: regApprove}
}

func approvalView() agent.RegistrationView {
	return agent.RegistrationView{State: proto.RegisterAwaitingApproval, Account: "alice@example.com", ConfirmationCode: "482-107",
		ApproveURL: regApprove}
}

// statusOf is a report of the running Worker.
func statusOf(live, paired bool, conn string, v *agent.RegistrationView) agent.StatusReport {
	return agent.StatusReport{Name: "build-box", HubURL: regHub, Paired: paired, Registration: v,
		Connection: agent.StatusConnection{Live: live, State: conn}}
}

// regFixture is a "worker up" for ann with self-registration built in, a
// registration and a running Worker of the test, and a terminal (nil: none).
func regFixture(t *testing.T, tty *codeTTY, reg *fakeRegistration, status *fakeWorkerStatus) (*upFixture, *browserLog) {
	t.Helper()
	f := newUpFixture(t, false)
	if tty == nil {
		tty = &codeTTY{noTTY: true}
	}
	b := &browserLog{}
	f.deps.codes = workerCodeDeps{tty: tty.open, dialer: &fakeCodeDialer{}, registration: reg.make, browser: b.open,
		poll: time.Millisecond, firstAnswer: 5 * time.Second}
	if status != nil {
		f.deps.readStatus = status.read
	}
	return f, b
}

// inOrder fails unless the texts appear in out in this order.
func inOrder(t *testing.T, out string, texts ...string) {
	t.Helper()
	at := 0
	for _, s := range texts {
		i := strings.Index(out[at:], s)
		if i < 0 {
			t.Fatalf("%q is missing or out of order in:\n%s", s, out)
		}
		at += i + len(s)
	}
}

// Enter at the code prompt registers the Worker: the device sign-in with its
// address, code and QR code (the browser opens the address with the code),
// then the account, the confirmation code and the approval address. The
// service is installed only then, and "you can close this window" comes only
// after the running Worker shows the request; the command then shows the
// approval.
func TestWorkerRegisterCLIDeviceSignInThenTheService(t *testing.T) {
	tty := &codeTTY{typed: "\n"}
	reg := newFakeRegistration(t, regStep{view: deviceView("WDJB-MJHT")}, regStep{view: approvalView()})
	waiting := approvalView()
	status := &fakeWorkerStatus{reports: []agent.StatusReport{
		statusOf(false, false, "", nil),         // before: no Worker runs
		statusOf(true, false, "idle", nil),      // started, not yet showing it
		statusOf(true, false, "idle", &waiting), // the service took it over
		statusOf(true, true, "connected", nil),  // approved
	}}
	f, browser := regFixture(t, tty, reg, status)
	out, err := f.runIn(readFailer{t}, "--server", regHub, "--share-existing", "later", "--name", "build-box")
	if err != nil {
		t.Fatalf("worker up: %v\nstderr: %s\n%s", err, f.stderr, out)
	}
	if !strings.Contains(tty.out.String(), "Invitation code (press Enter to sign in instead)") {
		t.Errorf("the terminal showed %q", tty.out.String())
	}
	inOrder(t, out,
		"Sign in to register this Worker.",
		"Open this address in a browser on any device and enter the code:",
		regDeviceAddr+"          code: WDJB-MJHT",
		"█",
		"Waiting for sign-in (the code is valid for 10 minutes)...",
		"Signed in as alice@example.com.",
		"Registration requested as build-box.",
		"Confirmation code: 482-107",
		`Waiting for approval. A Hub admin approves it under "Registration requests".`,
		"With a Hub account of your own you can approve it at "+regApprove,
		"(you will be asked for the confirmation code above).",
		"Settings saved to",
		"State: registration waiting for approval on the Hub",
		"The Worker now waits for the approval in the background; you can close this window.",
		"Registered as build-box. Connected.",
	)
	if strings.Contains(out, "Keep this running") {
		t.Errorf("the service path asked to keep the command running:\n%s", out)
	}
	if got := browser.list(); !slices.Equal(got, []string{regDeviceAddr + "?user_code=WDJB-MJHT"}) {
		t.Errorf("browser opened %v", got)
	}
	cfg, started, cancelled, _ := reg.seen()
	if started != 1 || !cancelled || cfg.HubURL != regHub || cfg.Name != "build-box" || cfg.Facts == nil || cfg.Facts().OS == "" {
		t.Errorf("registration: started %d, handed over %v, config %+v", started, cancelled, cfg)
	}
	calls := strings.Join(f.runCalls(), "|")
	if !strings.Contains(calls, "restart minion-worker") {
		t.Errorf("the service was not installed: %v", f.runCalls())
	}
	if got := readWorkerUpConfig(t, filepath.Join(f.stateDir(), "config.json"))[config.KeyServer]; got != regHub {
		t.Errorf("server = %q", got)
	}
}

// "You can close this window" is said only once the running Worker shows the
// request: a Worker that does not show it gets a hint, never that line.
func TestWorkerRegisterCLINoCloseBeforeTheServiceShowsTheRequest(t *testing.T) {
	tty := &codeTTY{typed: "\n"}
	reg := newFakeRegistration(t, regStep{view: deviceView("WDJB-MJHT")}, regStep{view: approvalView()})
	status := &fakeWorkerStatus{reports: []agent.StatusReport{statusOf(true, false, "idle", nil)}}
	f, _ := regFixture(t, tty, reg, status)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := runUp(f.deps, ctx, readFailer{t}, "--server", regHub, "--share-existing", "later", "--name", "build-box")
	if err != nil {
		t.Fatalf("worker up: %v\n%s", err, out)
	}
	if strings.Contains(out, "close this window") {
		t.Fatalf("the window may be closed before the service shows the request:\n%s", out)
	}
	if !strings.Contains(out, "Confirmation code: 482-107") {
		t.Errorf("output:\n%s", out)
	}
}

// The Hub page: its address and QR code; a change from the device sign-in to
// the page is said in one line; a refused sign-in is said once with its
// reason, and the next sign-in follows.
func TestWorkerRegisterCLIPageAndRefusal(t *testing.T) {
	tty := &codeTTY{typed: "\n"}
	refused := deviceView("WDJB-MJHT")
	refused.Refused = proto.SignInRefusedDomain
	again := deviceView("KQPL-ZRTX")
	again.Refused = proto.SignInRefusedDomain
	reg := newFakeRegistration(t,
		regStep{view: deviceView("WDJB-MJHT")}, regStep{view: refused}, regStep{view: again}, regStep{view: pageView()},
		regStep{view: approvalView()})
	waiting := approvalView()
	status := &fakeWorkerStatus{reports: []agent.StatusReport{statusOf(false, false, "", nil), statusOf(true, false, "idle", &waiting),
		statusOf(true, true, "connected", nil)}}
	f, browser := regFixture(t, tty, reg, status)
	out, err := f.runIn(readFailer{t}, "--server", regHub, "--share-existing", "later", "--name", "build-box")
	if err != nil {
		t.Fatalf("worker up: %v\n%s", err, out)
	}
	inOrder(t, out,
		"code: WDJB-MJHT",
		"The sign-in was refused: the e-mail address of the account is not in a domain that may register Workers on this Hub.",
		"A new sign-in follows.",
		"code: KQPL-ZRTX",
		"The sign-in at the identity provider's device page is not available for this request; sign in on a Hub page instead.",
		"Open this address in a browser on any device:\n\n    "+regApprove+"\n",
		"Waiting for sign-in...",
		"Confirmation code: 482-107",
	)
	if strings.Count(out, "The sign-in was refused") != 1 {
		t.Errorf("the refusal was not said once:\n%s", out)
	}
	if got := browser.list(); len(got) != 3 || got[2] != regApprove {
		t.Errorf("browser opened %v", got)
	}
}

// Several providers: the terminal asks for one, a wrong answer is asked again,
// and the choice goes to the registration.
func TestWorkerRegisterCLIProviderChoice(t *testing.T) {
	tty := &codeTTY{typed: "\n3\n2\n"}
	choice := agent.RegistrationView{State: proto.RegisterAwaitingLogin,
		Providers: []proto.RegisterProvider{{ID: "corp", Name: "Company SSO"}, {ID: "partner", Name: "Partner IdP"}}}
	reg := newFakeRegistration(t, regStep{view: choice, withChoice: true}, regStep{view: deviceView("WDJB-MJHT")},
		regStep{view: approvalView()})
	waiting := approvalView()
	status := &fakeWorkerStatus{reports: []agent.StatusReport{statusOf(false, false, "", nil), statusOf(true, false, "idle", &waiting),
		statusOf(true, true, "connected", nil)}}
	f, _ := regFixture(t, tty, reg, status)
	out, err := f.runIn(readFailer{t}, "--server", regHub, "--share-existing", "later", "--name", "build-box")
	if err != nil {
		t.Fatalf("worker up: %v\n%s", err, out)
	}
	inOrder(t, tty.out.String(), "This Hub offers several identity providers. Sign in with:", "1  Company SSO", "2  Partner IdP",
		"Choice [1-2]: ", "Type a number from 1 to 2.", "Choice [1-2]: ")
	if _, _, _, chosen := reg.seen(); !slices.Equal(chosen, []string{"partner"}) {
		t.Errorf("chosen %v", chosen)
	}
	inOrder(t, out, "code: WDJB-MJHT", "Confirmation code: 482-107", "you can close this window")
}

// --register without a terminal: the command runs the registration until the
// Hub's first answer, prints the sign-in, hands it to the service at once and
// says where the rest is shown; --no-browser opens nothing.
func TestWorkerRegisterCLIWithoutTerminal(t *testing.T) {
	reg := newFakeRegistration(t, regStep{view: deviceView("WDJB-MJHT")}, regStep{view: approvalView()})
	signin := deviceView("WDJB-MJHT")
	status := &fakeWorkerStatus{reports: []agent.StatusReport{statusOf(false, false, "", nil), statusOf(true, false, "idle", &signin)}}
	f, browser := regFixture(t, nil, reg, status)
	out, err := f.runIn(readFailer{t}, "--server", regHub, "--share-existing", "later", "--name", "build-box", "--register", "--no-browser")
	if err != nil {
		t.Fatalf("worker up --register: %v\n%s", err, out)
	}
	inOrder(t, out, "code: WDJB-MJHT", "Settings saved to", "State: registration waiting for the sign-in",
		"The Worker carries on with the registration in the background: minion worker status shows the sign-in address and code")
	for _, not := range []string{"close this window", "Confirmation code", "Keep this running"} {
		if strings.Contains(out, not) {
			t.Errorf("output holds %q:\n%s", not, out)
		}
	}
	if _, _, cancelled, _ := reg.seen(); !cancelled {
		t.Error("the registration was not handed over after the first answer")
	}
	if got := browser.list(); len(got) != 0 {
		t.Errorf("--no-browser opened %v", got)
	}
	if len(f.runCalls()) == 0 {
		t.Error("no service was installed")
	}
}

// Without a terminal, the saved view of the resume record is not the Hub's
// answer: a Hub that rejected the request meanwhile ends the command with its
// error, and nothing is saved or installed.
func TestWorkerRegisterCLISavedViewIsNoAnswer(t *testing.T) {
	saved := approvalView()
	saved.Saved = true
	reg := newFakeRegistration(t, regStep{view: saved},
		regStep{view: agent.RegistrationView{State: agent.RegistrationRejected, Error: "rejected by an admin"}})
	reg.err = errors.New("the Hub rejected the registration")
	f, _ := regFixture(t, nil, reg, nil)
	out, err := f.runIn(readFailer{t}, "--server", regHub, "--share-existing", "later", "--register", "--no-browser")
	if err == nil || !strings.Contains(err.Error(), "rejected the registration") {
		t.Fatalf("err = %v\n%s", err, out)
	}
	if len(f.runCalls()) != 0 {
		t.Errorf("installed after a rejection: %v", f.runCalls())
	}
	if strings.Contains(out, "482-107") {
		t.Errorf("the saved view was shown:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(f.stateDir(), "config.json")); err == nil {
		t.Error("settings saved after a rejection")
	}
}

// --configure-only on a terminal runs the registration until the Worker is
// approved; without a terminal it stops after the first answer, and the
// Worker that runs later continues it. Neither installs a service.
func TestWorkerRegisterCLIConfigureOnly(t *testing.T) {
	reg := newFakeRegistration(t, regStep{view: deviceView("WDJB-MJHT")}, regStep{view: approvalView()})
	reg.result = &agent.RegisterResult{Enrollment: agent.Enrollment{Name: "build-box"}}
	f, _ := regFixture(t, &codeTTY{}, reg, nil)
	out, err := f.runIn(readFailer{t}, "--configure-only", "--server", regHub, "--share-existing", "later", "--name", "build-box", "--register")
	if err != nil {
		t.Fatalf("worker up --configure-only --register: %v\n%s", err, out)
	}
	inOrder(t, out, "code: WDJB-MJHT", "Confirmation code: 482-107", "Keep this running until the request is approved.",
		"Registered as build-box.", "Settings saved to")
	if len(f.runCalls()) != 0 || strings.Contains(out, "carries on") {
		t.Errorf("calls %v\n%s", f.runCalls(), out)
	}

	reg2 := newFakeRegistration(t, regStep{view: deviceView("WDJB-MJHT")}, regStep{view: approvalView()})
	g, _ := regFixture(t, nil, reg2, nil)
	out, err = g.runIn(readFailer{t}, "--configure-only", "--server", regHub, "--share-existing", "later", "--register")
	if err != nil {
		t.Fatalf("worker up --configure-only --register without a terminal: %v\n%s", err, out)
	}
	inOrder(t, out, "code: WDJB-MJHT", "Settings saved to", "The Worker carries on with the registration when it runs")
	if strings.Contains(out, "Confirmation code") || len(g.runCalls()) != 0 {
		t.Errorf("calls %v\n%s", g.runCalls(), out)
	}
}

// A registration that ends with an error stops the command before anything is
// saved or installed; a Hub that does not answer at all is not waited for
// forever.
func TestWorkerRegisterCLIErrors(t *testing.T) {
	reg := newFakeRegistration(t)
	reg.err = agent.ErrRegisterHubUnverified
	f, _ := regFixture(t, &codeTTY{typed: "\n"}, reg, nil)
	_, err := f.runIn(readFailer{t}, "--server", regHub, "--share-existing", "later")
	if err == nil || !strings.Contains(err.Error(), "cannot be verified from here") || !strings.Contains(err.Error(), "no service was installed") {
		t.Fatalf("err = %v", err)
	}
	if len(f.runCalls()) != 0 {
		t.Errorf("installed after an error: %v", f.runCalls())
	}
	if _, err := os.Stat(filepath.Join(f.stateDir(), "config.json")); err == nil {
		t.Error("settings saved after an error")
	}

	silent := newFakeRegistration(t) // never answers
	g, _ := regFixture(t, nil, silent, nil)
	g.deps.codes.firstAnswer = 50 * time.Millisecond
	_, err = g.runIn(readFailer{t}, "--server", regHub, "--share-existing", "later", "--register")
	if err == nil || !strings.Contains(err.Error(), "did not answer the registration") {
		t.Fatalf("err = %v", err)
	}
	if _, _, cancelled, _ := silent.seen(); !cancelled || len(g.runCalls()) != 0 {
		t.Errorf("cancelled %v, calls %v", cancelled, g.runCalls())
	}
}

// --register goes with a Hub address and no other admission; it is not used
// for a Worker that is enrolled already.
func TestWorkerRegisterCLIFlags(t *testing.T) {
	cases := map[string][]string{
		"with --code":     {"--server", regHub, "--register", "--code", testInvitationCode},
		"without a Hub":   {"--register"},
		"with a join key": {"--server", regHub, "--register", "--invite-key", "mni1-xxxx"},
	}
	for name, args := range cases {
		reg := newFakeRegistration(t)
		f, _ := regFixture(t, nil, reg, nil)
		_, err := f.runIn(readFailer{t}, append([]string{"--share-existing", "later"}, args...)...)
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
		if _, started, _, _ := reg.seen(); started != 0 || len(f.runCalls()) != 0 {
			t.Errorf("%s: started %d, calls %v", name, started, f.runCalls())
		}
	}

	// Without a terminal and without a code the error names --register too.
	reg := newFakeRegistration(t)
	f, _ := regFixture(t, nil, reg, nil)
	if _, err := f.runIn(readFailer{t}, "--server", regHub, "--share-existing", "later"); err == nil ||
		!strings.Contains(err.Error(), "--register") || !strings.Contains(err.Error(), "--code -") {
		t.Fatalf("err = %v", err)
	}

	// An enrolled Worker does not register again.
	g, _ := regFixture(t, nil, newFakeRegistration(t), nil)
	g.hook("enroll", func(agent.Settings) error { return nil })
	enrollForTest(t, g.stateDir())
	out, err := g.runIn(readFailer{t}, "--server", regHub, "--share-existing", "later", "--register")
	if err != nil || !strings.Contains(g.stderr.String(), "already enrolled with a Hub, so it does not register") {
		t.Fatalf("err = %v\n%s\n%s", err, out, g.stderr)
	}
}

// enrollForTest stores an enrollment in dir.
func enrollForTest(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := enrollWithCode(context.Background(), agent.Settings{
		WorkerCore: config.WorkerCore{StateDir: dir, Name: "build-box"},
		Resolver:   &config.Resolver{Role: config.ScopeWorker, Flags: config.MapSource{config.KeyServer: regHub}},
	}, mustCode(t), &fakeCodeDialer{}, nil)
	if err != nil {
		t.Fatal(err)
	}
}

func mustCode(t *testing.T) identity.PairingCode {
	t.Helper()
	c, err := identity.ParsePairingCode(testInvitationCode)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// When the running Worker of this account waits in a registration already,
// worker up starts no second one: it shows that Worker's registration and
// answers its provider choice over the local socket.
func TestWorkerRegisterCLIFollowsTheRunningWorker(t *testing.T) {
	tty := &codeTTY{typed: "\n1\n"}
	reg := newFakeRegistration(t)
	choice := agent.RegistrationView{State: proto.RegisterAwaitingLogin,
		Providers: []proto.RegisterProvider{{ID: "corp", Name: "Company SSO"}, {ID: "partner", Name: "Partner IdP"}}}
	signin, waiting := deviceView("WDJB-MJHT"), approvalView()
	status := &fakeWorkerStatus{reports: []agent.StatusReport{
		statusOf(true, false, "idle", &choice), statusOf(true, false, "idle", &choice), statusOf(true, false, "idle", &signin),
		statusOf(true, false, "idle", &waiting), statusOf(true, false, "idle", &waiting), statusOf(true, true, "connected", nil),
	}}
	f, _ := regFixture(t, tty, reg, status)
	saveResume(t, f.stateDir(), regHub, regRoot)
	var mu sync.Mutex
	var sent []string
	f.deps.codes.choose = func(_ context.Context, id string) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, id)
		return nil
	}
	out, err := f.runIn(readFailer{t}, "--server", regHub, "--share-existing", "later", "--name", "build-box")
	if err != nil {
		t.Fatalf("worker up: %v\n%s", err, out)
	}
	if _, started, _, _ := reg.seen(); started != 0 {
		t.Fatal("a second registration was started")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sent) == 0 || sent[0] != "corp" {
		t.Errorf("sent %v", sent)
	}
	inOrder(t, out, "The running Worker waits in a registration already", "code: WDJB-MJHT", "Confirmation code: 482-107",
		"you can close this window", "Registered as build-box. Connected.")
}

// regRoot is the Hub root of the resume records of the tests.
var regRoot = ed25519.PublicKey(bytes.Repeat([]byte{9}, ed25519.PublicKeySize))

// saveResume writes the resume record of a registration that waits at
// hubURL, whose root is root, into the Worker state of dir.
func saveResume(t *testing.T, dir, hubURL string, root ed25519.PublicKey) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.OpenContext(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if err := st.SaveRegisterResume(context.Background(), store.RegisterResume{HubURL: hubURL, RootPub: root, Serial: 1,
		CertSHA256: bytes.Repeat([]byte{1}, 32), Basis: store.RegisterBasisTLS, RequestID: "01a24be4-057b-7863-9341-983141b702d2",
		Nonce: bytes.Repeat([]byte{2}, 32), State: proto.RegisterAwaitingApproval}); err != nil {
		t.Fatal(err)
	}
}

// The registration of the running Worker is followed only when its resume
// record is for the Hub address and fingerprint of the command.
func TestWorkerRegisterCLIRunningWorkerOfAnotherHub(t *testing.T) {
	waiting := approvalView()
	otherFP, err := identity.FingerprintOf(bytes.Repeat([]byte{8}, ed25519.PublicKeySize))
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		recHub string
		args   []string
		want   string
	}{
		"another address":     {"https://other.example:8443", nil, "waits at another Hub address"},
		"another fingerprint": {regHub, []string{"--hub-fingerprint", string(otherFP)}, "does not match the given Hub fingerprint"},
	} {
		status := &fakeWorkerStatus{reports: []agent.StatusReport{statusOf(true, false, "idle", &waiting)}}
		reg := newFakeRegistration(t)
		f, _ := regFixture(t, &codeTTY{typed: "\n"}, reg, status)
		saveResume(t, f.stateDir(), tc.recHub, regRoot)
		args := append([]string{"--server", regHub, "--share-existing", "later", "--name", "build-box"}, tc.args...)
		out, err := f.runIn(readFailer{t}, args...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v\n%s", name, err, out)
		}
		if strings.Contains(out, "The running Worker waits in a registration already") {
			t.Errorf("%s: the registration of the running Worker was shown:\n%s", name, out)
		}
	}
}

// The code of a pre-registration (flow 4.3) ends in a request that waits: the
// account the code stands for, the confirmation code, and the hand-over to
// the service as after a sign-in.
func TestWorkerRegisterCLIPreRegistrationCode(t *testing.T) {
	waiting := approvalView()
	status := &fakeWorkerStatus{reports: []agent.StatusReport{statusOf(true, false, "idle", &waiting), statusOf(true, true, "connected", nil)}}
	f, _ := regFixture(t, &codeTTY{}, newFakeRegistration(t), status)
	f.deps.codes.dialer = preRegistrationDialer{}
	out, err := f.runIn(readFailer{t}, "--server", regHub, "--share-existing", "later", "--name", "build-box", "--code", testInvitationCode)
	if err != nil {
		t.Fatalf("worker up --code: %v\n%s", err, out)
	}
	inOrder(t, out, "Hub checked by invitation code.", "Pre-registered by alice@example.com.", "Registration requested as build-box.",
		"Confirmation code: ", "Waiting for approval.", "Settings saved to", "you can close this window", "Registered as build-box. Connected.")
	if strings.Contains(out, "approved at once") {
		t.Errorf("output:\n%s", out)
	}
}

// preRegistrationDialer answers the code exchange with register.pending.
type preRegistrationDialer struct{}

func (preRegistrationDialer) Enroll(_ context.Context, p agent.CodeParams) (*agent.CodeOutcome, error) {
	root := ed25519.PublicKey(bytes.Repeat([]byte{9}, 32))
	ratchet := transport.Ratchet{Root: root, MaxSerial: 1, CertSHA256: bytes.Repeat([]byte{3}, 32)}
	// The exchange authenticated the Hub: the enrolment resume record.
	if err := p.OnAuthenticated(transport.HubAuth{Root: root, Ratchet: ratchet,
		Expiry: transport.Expiry{WallMs: time.Now().Add(time.Hour).UnixMilli(), DeadlineMono: math.MaxInt64}}); err != nil {
		return nil, err
	}
	return &agent.CodeOutcome{
		Pin: identity.Pin{Pub: root}, Ratchet: ratchet,
		Registration: &proto.RegisterPending{Type: proto.TypeRegisterPending, RequestID: "8f3k2m",
			RequestNonce: base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)), State: proto.RegisterAwaitingApproval,
			Identity: "alice@example.com", ApproveURL: regApprove},
	}, nil
}

// --replace works with a registration (A13): the question names how the new
// Hub is checked, the new profile registers, and the replacement commits once
// the new Worker shows the request, before the window may be closed.
func TestWorkerRegisterCLIReplace(t *testing.T) {
	r := newReplaceRig(t)
	r.ttyText = "y\n"
	reg := newFakeRegistration(t, regStep{view: deviceView("WDJB-MJHT")}, regStep{view: approvalView()})
	r.deps.codes = workerCodeDeps{tty: (&codeTTY{}).open, registration: reg.make, browser: func(string) bool { return false },
		poll: time.Millisecond, firstAnswer: 5 * time.Second}
	waiting := approvalView()
	status := &fakeWorkerStatus{reports: []agent.StatusReport{statusOf(false, false, "", nil), statusOf(true, false, "idle", &waiting),
		statusOf(true, true, "connected", nil)}}
	r.deps.readStatus = status.read
	out, err := r.runIn(readFailer{t}, "--server", "https://new.example:9443", "--non-interactive-share", "all", "--interactive-replace",
		"--register")
	if err != nil {
		t.Fatalf("replace: %v\n%s", err, out)
	}
	if q := r.asked.String(); !strings.Contains(q, "Replace it with https://new.example:9443") ||
		!strings.Contains(q, "checked by its certificate when this Worker registers") {
		t.Errorf("question = %q", q)
	}
	if cfg, started, _, _ := reg.seen(); started != 1 || cfg.HubURL != "https://new.example:9443" {
		t.Errorf("registration %d at %q", started, cfg.HubURL)
	}
	if ev := strings.Join(r.events, ","); !strings.Contains(ev, "old: stop") || strings.Contains(ev, "old: start") {
		t.Errorf("events %v", r.events)
	}
	if got := readWorkerUpConfig(t, filepath.Join(r.stateDir(), "config.json"))[config.KeyServer]; got != "https://new.example:9443" {
		t.Errorf("server = %q", got)
	}
	inOrder(t, out, "Replacing the Worker", "code: WDJB-MJHT", "Confirmation code: 482-107", "The Worker was replaced.",
		"you can close this window", "Registered as build-box. Connected.")
	if _, err := os.Stat(r.stateDir() + replaceBackupSuffix); err == nil {
		t.Error("backup left after the commit")
	}
}

// awaitRegistration counts the running Worker's registration only once the
// Hub answered it: the saved view it shows before it reached the Hub does
// not let a replacement commit.
func TestWorkerRegisterCLIAwaitNeedsTheHubsAnswer(t *testing.T) {
	saved, fresh := approvalView(), approvalView()
	saved.Saved = true
	status := &fakeWorkerStatus{reports: []agent.StatusReport{statusOf(true, false, "connecting", &saved),
		statusOf(true, false, "connecting", &saved), statusOf(true, false, "idle", &fresh)}}
	read := func(ctx context.Context) (agent.StatusReport, error) { return status.read(ctx, "", nil) }
	rep, err := awaitRegistration(context.Background(), read, time.Millisecond)
	if err != nil || rep.Registration == nil || rep.Registration.Saved || status.calls != 3 {
		t.Fatalf("report %+v after %d reads, %v", rep.Registration, status.calls, err)
	}
	only := &fakeWorkerStatus{reports: []agent.StatusReport{statusOf(true, false, "connecting", &saved)}}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := awaitRegistration(ctx, func(ctx context.Context) (agent.StatusReport, error) { return only.read(ctx, "", nil) },
		time.Millisecond); err == nil {
		t.Fatal("a saved view counted as the Hub's answer")
	}
	// The saved flag reaches the local status JSON.
	b, _ := json.Marshal(saved)
	if !strings.Contains(string(b), `"saved":true`) {
		t.Errorf("status JSON %s", b)
	}
}

// A replacement without a terminal keeps the old profile until the new
// Worker's sign-in is done: a sign-in that ends without one restores the old
// Worker.
func TestWorkerRegisterCLIReplaceWithoutTerminal(t *testing.T) {
	r := newReplaceRig(t)
	r.noTTY = true
	reg := newFakeRegistration(t, regStep{view: deviceView("WDJB-MJHT")})
	reg.err = errors.New("the time for the sign-in is over")
	r.deps.codes = workerCodeDeps{tty: (&codeTTY{noTTY: true}).open, registration: reg.make, browser: func(string) bool { return false },
		poll: time.Millisecond, firstAnswer: 5 * time.Second}
	signin := deviceView("WDJB-MJHT")
	status := &fakeWorkerStatus{reports: []agent.StatusReport{statusOf(false, false, "", nil), statusOf(true, false, "idle", &signin)}}
	r.deps.readStatus = status.read
	out, err := r.runIn(readFailer{t}, "--server", "https://new.example:9443", "--non-interactive-share", "all", "--replace",
		"--register", "--no-browser")
	if err == nil || !strings.Contains(err.Error(), "the time for the sign-in is over") {
		t.Fatalf("replace = %v\n%s", err, out)
	}
	if got := readWorkerUpConfig(t, filepath.Join(r.stateDir(), "config.json"))[config.KeyServer]; got != "https://old.example:8443" {
		t.Errorf("server = %q, want the old Hub", got)
	}
	if _, err := os.Stat(filepath.Join(r.stateDir(), "old-marker")); err != nil {
		t.Errorf("the old profile was not kept: %v", err)
	}
}

// A replacement without a terminal does not wait without end for a sign-in
// whose Hub stopped answering after its first answer: after the bound the old
// Worker is restored (follow-up A2).
func TestWorkerRegisterCLIReplaceWithoutTerminalIsBounded(t *testing.T) {
	r := newReplaceRig(t)
	r.noTTY = true
	reg := newFakeRegistration(t, regStep{view: deviceView("WDJB-MJHT")}) // then waits
	r.deps.codes = workerCodeDeps{tty: (&codeTTY{noTTY: true}).open, registration: reg.make, browser: func(string) bool { return false },
		poll: time.Millisecond, firstAnswer: 5 * time.Second, signInWait: 100 * time.Millisecond}
	signin := deviceView("WDJB-MJHT")
	r.deps.readStatus = (&fakeWorkerStatus{reports: []agent.StatusReport{statusOf(false, false, "", nil), statusOf(true, false, "idle", &signin)}}).read
	out, err := r.runIn(readFailer{t}, "--server", "https://new.example:9443", "--non-interactive-share", "all", "--replace",
		"--register", "--no-browser")
	if err == nil || !strings.Contains(err.Error(), "did not finish within") {
		t.Fatalf("replace = %v\n%s", err, out)
	}
	if got := readWorkerUpConfig(t, filepath.Join(r.stateDir(), "config.json"))[config.KeyServer]; got != "https://old.example:8443" {
		t.Errorf("server = %q, want the old Hub", got)
	}
	if _, _, cancelled, _ := reg.seen(); !cancelled {
		t.Error("the registration was not ended")
	}
}

// A registration that another run's enrollment at another Hub overtook
// saves nothing (follow-up C14).
func TestWorkerRegisterCLIEnrolledElsewhereMeanwhile(t *testing.T) {
	reg := newFakeRegistration(t)
	reg.result = &agent.RegisterResult{AlreadyEnrolled: true, Enrollment: agent.Enrollment{HubURL: "https://other.example", Name: "build-box"}}
	f, _ := regFixture(t, &codeTTY{}, reg, nil)
	out, err := f.runIn(readFailer{t}, "--configure-only", "--server", regHub, "--share-existing", "later", "--register")
	if err == nil || !strings.Contains(err.Error(), "was enrolled with the Hub at https://other.example while this command ran") {
		t.Fatalf("err = %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(f.stateDir(), "config.json")); err == nil {
		t.Error("settings saved")
	}

	// The same address, but a Hub whose key is not the given fingerprint.
	other, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	reg2 := newFakeRegistration(t)
	reg2.result = &agent.RegisterResult{AlreadyEnrolled: true, Enrollment: agent.Enrollment{HubURL: regHub, Name: "build-box",
		Pin: identity.Pin{Pub: other.Public()}}}
	g, _ := regFixture(t, &codeTTY{}, reg2, nil)
	pinned, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	fp, err := identity.FingerprintOf(pinned.Public())
	if err != nil {
		t.Fatal(err)
	}
	out, err = g.runIn(readFailer{t}, "--configure-only", "--server", regHub, "--share-existing", "later", "--register",
		"--hub-fingerprint", string(fp))
	if err == nil || !strings.Contains(err.Error(), "does not match the given Hub fingerprint") {
		t.Fatalf("err = %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(g.stateDir(), "config.json")); err == nil {
		t.Error("settings saved")
	}
}

// A Worker without a terminal shows the sign-in address and code in
// worker status, later the account and the confirmation code; --json carries
// the registration.
func TestWorkerRegisterCLIStatus(t *testing.T) {
	signin := deviceView("WDJB-MJHT")
	waiting := approvalView()
	for _, tc := range []struct {
		view agent.RegistrationView
		want []string
	}{
		{signin, []string{"Registration:", "waiting for the sign-in", "Sign-in address:", regDeviceAddr, "Sign-in code:", "WDJB-MJHT"}},
		{waiting, []string{"waiting for approval on the Hub", "Signed in as:", "alice@example.com", "Confirmation code:", "482-107",
			"Approve at:", regApprove}},
	} {
		dir := t.TempDir()
		v := tc.view
		deps := workerStatusDeps{
			lookupEnv: func(k string) (string, bool) {
				val, ok := map[string]string{"MINION_STATE_DIR": dir, "MINION_SERVER": regHub}[k]
				return val, ok
			},
			version:        func() string { return "test" },
			live:           func(string) agent.LiveSource { return fixedLive{agent.LiveStatus{Registration: &v}} },
			windowsService: func() (service.WindowsServiceState, error) { return service.WindowsServiceState{}, nil },
		}
		rep, err := deps.report(context.Background(), config.MapSource{})
		if err != nil {
			t.Fatal(err)
		}
		var text bytes.Buffer
		if err := rep.WriteText(&text); err != nil {
			t.Fatal(err)
		}
		inOrder(t, text.String(), tc.want...)
		var js bytes.Buffer
		if err := rep.WriteJSON(&js); err != nil {
			t.Fatal(err)
		}
		var back struct {
			Registration *agent.RegistrationView `json:"registration"`
		}
		if err := json.Unmarshal(js.Bytes(), &back); err != nil || back.Registration == nil || back.Registration.State != v.State {
			t.Errorf("json %s (%v)", js.String(), err)
		}
	}
}

// fixedLive is a running Worker that answers with one live status.
type fixedLive struct{ s agent.LiveStatus }

func (l fixedLive) LiveStatus(context.Context) (agent.LiveStatus, error) { return l.s, nil }

// The helper of root's worker up for another user gets the rules of the
// registration as arguments.
func TestWorkerRegisterCLIHelperArgs(t *testing.T) {
	code := mustCode(t)
	for _, tc := range []struct {
		in   ownerHookInput
		want []string
	}{
		{ownerHookInput{}, nil},
		{ownerHookInput{register: true, front: &regFront{until: untilAwaitingApproval, browser: openBrowser}},
			[]string{"--register", "--register-until", "approval"}},
		{ownerHookInput{register: true, front: &regFront{until: untilFirstAnswer}},
			[]string{"--register", "--register-until", "first", "--no-browser"}},
		{ownerHookInput{code: &code, front: &regFront{until: untilApproved, browser: openBrowser}},
			[]string{"--register-until", "approved"}},
		// A replacement without a terminal hands its bound over (A2).
		{ownerHookInput{register: true, front: &regFront{until: untilAwaitingApproval, signInWait: defaultReplaceSignInWait}},
			[]string{"--register", "--register-until", "approval", "--sign-in-wait", "31m0s", "--no-browser"}},
	} {
		if got := tc.in.helperArgs(); !slices.Equal(got, tc.want) {
			t.Errorf("%+v: %v, want %v", tc.in, got, tc.want)
		}
	}
	for u, name := range registerUntilNames {
		if back, ok := parseRegisterUntil(name); !ok || back != u {
			t.Errorf("%s: %v %v", name, back, ok)
		}
	}
	if _, ok := parseRegisterUntil("later"); ok {
		t.Error("an unknown value was accepted")
	}
}

// The no-code Compose flow (docs/install/worker-docker.md, follow-up C18):
// the service's worker up --foreground --register, without a terminal and
// without MINION_CODE_FILE, runs the registration until the Hub's first
// answer and then runs the foreground Worker, which continues it.
func TestWorkerRegisterCLIForegroundForCompose(t *testing.T) {
	deps, p, _ := foregroundFixture(t, map[string]string{})
	reg := newFakeRegistration(t, regStep{view: deviceView("WDJB-MJHT")})
	deps.codes.registration, deps.codes.browser = reg.make, func(string) bool { return false }
	deps.codes.poll, deps.codes.firstAnswer = time.Millisecond, 5*time.Second
	cancel, wait, out := startUp(t, deps, p, "--foreground", "--server", regHub, "--share-existing", "later", "--register")
	if _, _, cancelled, _ := reg.seen(); !cancelled {
		t.Error("the registration was not handed over to the foreground Worker")
	}
	cancel()
	if err := wait(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "code: WDJB-MJHT") {
		t.Errorf("output:\n%s", out)
	}
}

// A registration overtaken by another run's enrollment at the same Hub goes
// on when the given fingerprint names the key that enrollment was checked
// with and its pin moved on from it by a signed rotation (the start check's
// rule), not only the pinned key itself (v0.33.1 G-3).
func TestWorkerRegisterCLIEnrolledMeanwhileAcceptsAVerifiedPredecessor(t *testing.T) {
	anchor, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	fp, err := identity.FingerprintOf(anchor.Public())
	if err != nil {
		t.Fatal(err)
	}
	reg := newFakeRegistration(t)
	reg.result = &agent.RegisterResult{AlreadyEnrolled: true, Enrollment: agent.Enrollment{HubURL: regHub, Name: "build-box",
		Pin: identity.Pin{Pub: rotated.Public(), Seq: 1}, HubCheck: store.HubCheckFingerprint, HubCheckAnchor: string(fp)}}
	f, _ := regFixture(t, &codeTTY{}, reg, nil)
	out, err := f.runIn(readFailer{t}, "--configure-only", "--server", regHub, "--share-existing", "later", "--register",
		"--hub-fingerprint", string(fp))
	if err != nil {
		t.Fatalf("err = %v\n%s", err, out)
	}
}

// An invitation code run overtaken by another run's enrollment at the same
// address checks the given fingerprint against that enrollment too (v0.33.1
// G-3): another Hub key is refused, the pinned key passes.
func TestEnrollWithCodeEnrolledMeanwhileChecksTheFingerprint(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	enrollForTest(t, dir)
	other, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	run := func(fp identity.Fingerprint) error {
		_, err := enrollWithCode(context.Background(), agent.Settings{
			WorkerCore: config.WorkerCore{StateDir: dir, Name: "build-box"},
			Resolver: &config.Resolver{Role: config.ScopeWorker, Flags: config.MapSource{config.KeyServer: regHub,
				config.KeyHubFingerprint: string(fp)}},
		}, mustCode(t), &fakeCodeDialer{}, nil)
		return err
	}
	wrong, err := identity.FingerprintOf(other.Public())
	if err != nil {
		t.Fatal(err)
	}
	if err := run(wrong); err == nil || !strings.Contains(err.Error(), "does not match the given Hub fingerprint") {
		t.Fatalf("another Hub key: %v", err)
	}
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	enr, err := st.LoadEnrollment(context.Background())
	_ = st.Close()
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := identity.FingerprintOf(enr.HubPub)
	if err != nil {
		t.Fatal(err)
	}
	if err := run(pinned); err != nil {
		t.Fatalf("the pinned key: %v", err)
	}
}

// Another run enrolled this Worker with another Hub after this run's own
// checks (here: while its pre-start hooks ran, after the code enrollment):
// the final settings write sees that enrollment under the enrollment lock and
// does not save this command's address over it (v0.28 follow-up C14, gate).
// Without such a change the address is saved as before.
func TestWorkerUpDoesNotSaveTheServerOverAnEnrollmentMadeMeanwhile(t *testing.T) {
	other, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	for _, overtaken := range []bool{true, false} {
		f, _, _ := codeFixture(t)
		f.hook("enroll", func(agent.Settings) error {
			if !overtaken {
				return nil
			}
			st, err := store.Open(f.stateDir())
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			return agent.NewEnrollments(st, f.stateDir()).Commit(context.Background(), agent.Enrollment{
				Pin: identity.Pin{Pub: other.Public()}, WorkerID: "w-other", HubURL: "https://third.example:8443"})
		})
		out, err := f.runIn(readFailer{t}, "--configure-only", "--server", testCodeHub, "--code", testInvitationCode,
			"--share-existing", "later")
		saved := ""
		if b, rerr := os.ReadFile(filepath.Join(f.stateDir(), workerConfigName)); rerr == nil {
			saved = string(b)
		}
		if !overtaken {
			if err != nil || !strings.Contains(saved, testCodeHub) {
				t.Fatalf("not overtaken: %v\n%s\n%s", err, out, saved)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "third.example") || !strings.Contains(err.Error(), "while this command ran") {
			t.Fatalf("err = %v\n%s", err, out)
		}
		if strings.Contains(saved, testCodeHub) {
			t.Errorf("this command's Hub was saved over the other enrollment: %s", saved)
		}
	}
}
