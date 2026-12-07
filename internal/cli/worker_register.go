package cli

// Self-registration in "minion worker up" (epic E2, items C8, A11, A13).
//
// A Worker that has a Hub address and no invitation registers itself when the
// person presses Enter at the code prompt, or gives --register: the Worker
// connects in the handshake mode register (agent.Registerer), the Hub runs a
// sign-in for it and files a registration request under the account that
// signed in, and an approver lets the Worker in. The command shows the texts
// of the plan's flow 4.2:
//
//   - with several identity providers, the choice, asked on the terminal;
//   - the sign-in: the provider's address and the sign-in code (device
//     sign-in) or the address of the Hub page, with the QR code of the
//     address. In a graphical session the address is also opened in the
//     browser (browser_open.go), unless --no-browser. A change to the Hub
//     page and a refused sign-in are said in one line;
//   - once the request waits: the account, the confirmation code and the
//     approval address.
//
// Who runs the registration, and when the command ends:
//
//   - on a terminal the command runs it until the request waits for
//     approval. Then it saves the settings and installs and starts the
//     service, which continues the registration from its resume record. Only
//     when the running Worker shows the request does the command say that
//     the window can be closed; it then shows the state until the Worker is
//     approved ("Registered as <name>. Connected."), the registration ends
//     or the window is closed;
//   - with --foreground the foreground Worker continues it, and with
//     --configure-only on a terminal the command runs it until the Worker is
//     approved; both say "Keep this running until the request is approved.";
//   - without a terminal (--register for a service, a container or the tray)
//     the command runs it only until the Hub's first answer, which stores the
//     resume record, and hands it over: minion worker status shows the
//     sign-in, then the account and the confirmation code;
//   - when the running Worker of this account waits in a registration
//     already, the command starts no second one: it shows that Worker's
//     registration and answers its provider choice over the local socket
//     (agent.OpLocalRegisterChoose).
//
// The code of a pre-registration (flow 4.3) ends in the same waiting request:
// its texts and the hand-over are the same. When root sets up another user's
// Worker, the registration runs as that user in "worker pre-start-owner".

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/qr"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/version"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

const (
	// registerFlag asks for self-registration (also without a terminal);
	// noBrowserFlag keeps the browser closed.
	registerFlag  = "register"
	noBrowserFlag = "no-browser"
	// defaultRegisterPoll is the pause between two looks at the running
	// Worker's status.
	defaultRegisterPoll = time.Second
	// defaultFirstAnswer bounds the wait for the Hub's first answer to a
	// registration: an address that leads nowhere does not hold the command.
	defaultFirstAnswer = time.Minute
	// registerOwnerWait bounds the wait for the running Worker to show the
	// registration it took over.
	registerOwnerWait = 30 * time.Second
	// defaultReplaceSignInWait bounds the sign-in of a replacement without a
	// terminal, while the old Worker is stopped: the Hub's 15 minutes for the
	// device sign-in and 15 for its page, and a minute more.
	defaultReplaceSignInWait = 31 * time.Minute
)

// registerUntil says how long "worker up" runs a registration itself.
type registerUntil int

const (
	// untilFirstAnswer: no terminal; the running Worker shows the rest.
	untilFirstAnswer registerUntil = iota
	// untilAwaitingApproval: the request waits for approval; the running
	// Worker takes it over.
	untilAwaitingApproval
	// untilApproved: until the Hub welcomed the Worker (--configure-only).
	untilApproved
)

// registerUntilNames are the values of --register-until of the helper.
var registerUntilNames = map[registerUntil]string{untilFirstAnswer: "first", untilAwaitingApproval: "approval", untilApproved: "approved"}

func parseRegisterUntil(s string) (registerUntil, bool) {
	for u, n := range registerUntilNames {
		if n == s {
			return u, true
		}
	}
	return 0, false
}

// registrationViews is where a registration that runs in this process shows
// itself (agent.RegistrationStatus).
type registrationViews interface {
	Current() (agent.RegistrationView, bool)
	Changed() <-chan struct{}
	Choose(providerID string) error
}

// newRegistration makes the registration of cfg: the run and its views.
type newRegistration func(cfg agent.RegisterConfig) (run func(context.Context) (agent.RegisterResult, error), views registrationViews, err error)

// agentRegistration is the real registration (agent.Registerer).
func agentRegistration(cfg agent.RegisterConfig) (func(context.Context) (agent.RegisterResult, error), registrationViews, error) {
	r, err := agent.NewRegisterer(cfg)
	if err != nil {
		return nil, nil, err
	}
	return r.Run, r.Status(), nil
}

func (d workerCodeDeps) newRegistration() newRegistration {
	if d.registration != nil {
		return d.registration
	}
	return agentRegistration
}

func (d workerCodeDeps) browserOpener() func(string) bool {
	if d.browser != nil {
		return d.browser
	}
	return openBrowser
}

// chooser answers the provider choice of the running Worker over its local
// socket.
func (d workerCodeDeps) chooser() func(context.Context, string) error {
	if d.choose != nil {
		return d.choose
	}
	return func(ctx context.Context, id string) error {
		_, err := client.Local().Call(ctx, agent.OpLocalRegisterChoose, map[string]string{"provider_id": id})
		return err
	}
}

func (d workerCodeDeps) pollEvery() time.Duration {
	if d.poll > 0 {
		return d.poll
	}
	return defaultRegisterPoll
}

func (d workerCodeDeps) replaceSignInWait() time.Duration {
	if d.signInWait > 0 {
		return d.signInWait
	}
	return defaultReplaceSignInWait
}

func (d workerCodeDeps) firstAnswerWait() time.Duration {
	if d.firstAnswer > 0 {
		return d.firstAnswer
	}
	return defaultFirstAnswer
}

// hasTerminal reports whether this process has a controlling terminal.
func (d workerCodeDeps) hasTerminal() bool {
	tty, err := d.openTTY()
	if err != nil {
		return false
	}
	_ = tty.Close()
	return true
}

// regFront shows a registration to the person: on out, with the questions on
// the controlling terminal.
type regFront struct {
	out io.Writer
	// tty opens the controlling terminal for the provider choice.
	tty func() (io.ReadWriteCloser, error)
	// interactive: a person follows the command on a terminal.
	interactive bool
	until       registerUntil
	// keepRunning adds "Keep this running until the request is approved."
	// to the waiting request (--foreground, --configure-only).
	keepRunning bool
	// browser opens a sign-in address; nil opens none (--no-browser).
	browser func(string) bool
	// name is the Worker's name; hub the Hub address.
	name, hub string
	// preRegistered: the request came from the code of a pre-registration.
	preRegistered bool
	// expect is the Hub fingerprint the command was given (zero for none).
	expect identity.FingerprintMatcher
	// signInWait, when not zero, bounds the whole run until f.until: a
	// replacement without a terminal does not keep the old Worker stopped
	// while a Hub that stopped answering keeps the sign-in open.
	signInWait time.Duration
	now        func() time.Time

	last   agent.RegistrationView
	seen   bool
	opened string
	chosen string
}

// registerFront returns the front end of the registration of this run of
// worker up: interactive when the code prompt was answered or the command has
// a terminal, and how long the command runs the registration. A replacement
// (requireLive) without a terminal runs it until the sign-in is done, so that
// the old profile is kept until the new request waits for approval.
func (d workerUpDeps) registerFront(out io.Writer, name, hubURL string, configureOnly, foreground bool) *regFront {
	f := &regFront{out: out, tty: d.codes.openTTY, name: name, hub: hubURL, now: time.Now}
	f.interactive = (d.code != nil && d.code.asked) || d.codes.hasTerminal()
	if d.code == nil || !d.code.noBrowser {
		f.browser = d.codes.browserOpener()
	}
	switch {
	case !f.interactive && d.requireLive:
		f.until, f.signInWait = untilAwaitingApproval, d.codes.replaceSignInWait()
	case !f.interactive:
		f.until = untilFirstAnswer
	case configureOnly:
		f.until, f.keepRunning = untilApproved, true
	default:
		f.until, f.keepRunning = untilAwaitingApproval, foreground
	}
	return f
}

func (f *regFront) printf(format string, a ...any) { _, _ = fmt.Fprintf(f.out, format, a...) }

// show prints what a view says that the person has not seen yet.
func (f *regFront) show(v agent.RegistrationView) {
	prev, had := f.last, f.seen
	switch v.State {
	case proto.RegisterAwaitingApproval:
		if had && prev.State == v.State && prev.ConfirmationCode == v.ConfirmationCode {
			return // shown once: a Worker that continues the request says it again
		}
		f.last, f.seen = v, true
		f.approvalText(v)
	case proto.RegisterAwaitingLogin:
		same := had && prev.State == v.State && sameSignIn(prev, v)
		refused := v.Refused != "" && (!had || prev.Refused != v.Refused)
		f.last, f.seen = v, true
		if same && !refused {
			return
		}
		if refused {
			f.printf("The sign-in was refused: %s.\n", agent.RegistrationRefusalText(v.Refused))
			f.chosen = "" // the person may choose another provider
		}
		switch {
		case same:
			f.printf("A new sign-in follows.\n")
		case len(v.Providers) > 0:
			if !f.interactive {
				f.printf("This Hub offers several identity providers to sign in with: %s. Choose one in a terminal: minion worker up --server %s\n",
					providerNames(v.Providers), safeURL(f.hub))
			}
		case v.Method != "":
			if had && prev.Method == proto.SignInDevice && v.Method == proto.SignInPage {
				f.printf("The sign-in at the identity provider's device page is not available for this request; sign in on a Hub page instead.\n")
			}
			f.signInText(v)
		}
	default:
		f.last, f.seen = v, true // the registration ended; the caller says why
	}
}

// sameSignIn reports whether two views of awaiting_login show the same
// choice or sign-in.
func sameSignIn(a, b agent.RegistrationView) bool {
	return slices.Equal(a.Providers, b.Providers) && a.Method == b.Method && a.Address == b.Address &&
		a.AddressComplete == b.AddressComplete && a.SignInCode == b.SignInCode
}

func providerNames(ps []proto.RegisterProvider) string {
	names := make([]string, 0, len(ps))
	for _, p := range ps {
		names = append(names, proto.SafeText(p.Name, 128))
	}
	return strings.Join(names, ", ")
}

// signInText prints the sign-in of flow 4.2 (step 6, or 5' for the Hub page)
// with the QR code of its address, and opens the address in the browser.
func (f *regFront) signInText(v agent.RegistrationView) {
	show := v.Address
	if v.AddressComplete != "" {
		show = v.AddressComplete
	}
	f.printf("Sign in to register this Worker.\n")
	if v.Method == proto.SignInDevice {
		f.printf("Open this address in a browser on any device and enter the code:\n\n    %s          code: %s\n\n",
			proto.SafeText(v.Address, 2048), proto.SafeText(v.SignInCode, 64))
	} else {
		f.printf("Open this address in a browser on any device:\n\n    %s\n\n", proto.SafeText(v.Address, 2048))
	}
	if code, err := qr.Encode(show); err == nil {
		f.printf("%s\n", code.Terminal())
	}
	if f.browser != nil && show != f.opened {
		f.opened = show
		f.browser(show)
	}
	if valid := f.validFor(v.SignInExpiresAt); valid != "" {
		f.printf("Waiting for sign-in (the code is valid for %s)...\n", valid)
		return
	}
	f.printf("Waiting for sign-in...\n")
}

// validFor is how long a sign-in code is still valid, in whole minutes;
// empty when it is not known.
func (f *regFront) validFor(expiresAt string) string {
	t, err := time.Parse(time.RFC3339, expiresAt)
	if err != nil || f.now == nil {
		return ""
	}
	m := int(math.Ceil(t.Sub(f.now()).Minutes()))
	switch {
	case m < 1:
		return ""
	case m == 1:
		return "1 minute"
	}
	return strconv.Itoa(m) + " minutes"
}

// approvalText prints the request that waits for approval (flow 4.2 step 9,
// flow 4.3 step 5).
func (f *regFront) approvalText(v agent.RegistrationView) {
	switch {
	case v.Account != "" && f.preRegistered:
		f.printf("Pre-registered by %s.\n", proto.SafeText(v.Account, 320))
	case v.Account != "":
		f.printf("Signed in as %s.\n", proto.SafeText(v.Account, 320))
	}
	f.printf("Registration requested as %s.\n", proto.SafeText(f.name, 255))
	if v.ConfirmationCode != "" {
		f.printf("Confirmation code: %s\n", v.ConfirmationCode)
	}
	f.printf("Waiting for approval. A Hub admin approves it under \"Registration requests\".\n")
	if v.ApproveURL != "" {
		f.printf("With a Hub account of your own you can approve it at %s\n(you will be asked for the confirmation code above).\n",
			proto.SafeText(v.ApproveURL, 2048))
	}
	if f.keepRunning {
		f.printf("Keep this running until the request is approved.\n")
	}
}

// reached reports whether the command hands the registration over now.
func (f *regFront) reached(v agent.RegistrationView) bool {
	switch f.until {
	case untilFirstAnswer:
		return true
	case untilAwaitingApproval:
		return v.State == proto.RegisterAwaitingApproval
	}
	return false
}

// errNoProvider is the end of the input at the provider choice.
var errNoProvider = errors.New("no identity provider was chosen; run the command again to continue the registration")

// choose answers the provider choice: with the person's earlier answer when
// the Hub asks again after a reconnect, otherwise with the answer typed on
// the terminal.
func (f *regFront) choose(ctx context.Context, ps []proto.RegisterProvider, send func(string) error) error {
	if f.chosen != "" && slices.ContainsFunc(ps, func(p proto.RegisterProvider) bool { return p.ID == f.chosen }) {
		_ = send(f.chosen)
		return nil
	}
	tty, err := f.tty()
	if err != nil {
		return fmt.Errorf("this Hub offers several identity providers (%s), and there is no terminal to choose one on", providerNames(ps))
	}
	defer func() { _ = tty.Close() }()
	_, _ = fmt.Fprintf(tty, "This Hub offers several identity providers. Sign in with:\n")
	for i, p := range ps {
		_, _ = fmt.Fprintf(tty, "  %d  %s\n", i+1, proto.SafeText(p.Name, 128))
	}
	for {
		_, _ = fmt.Fprintf(tty, "Choice [1-%d]: ", len(ps))
		line, err := readTTYAnswer(ctx, tty, errNoProvider)
		if err != nil {
			return err
		}
		n, err := strconv.Atoi(strings.TrimSpace(line))
		if err != nil || n < 1 || n > len(ps) {
			_, _ = fmt.Fprintf(tty, "Type a number from 1 to %d.\n", len(ps))
			continue
		}
		f.chosen = ps[n-1].ID
		if err := send(f.chosen); err != nil && !errors.Is(err, agent.ErrNoProviderChoice) {
			return fmt.Errorf("send the choice of the identity provider: %w", err)
		}
		return nil
	}
}

// registered prints that the Hub welcomed the Worker.
func (f *regFront) registered(name string) {
	if name == "" {
		name = f.name
	}
	f.printf("Registered as %s.\n", proto.SafeText(name, 255))
}

// registerFacts are the facts of the hello of a registration: the Hub shows
// the platform of the request.
func registerFacts() transport.WorkerFacts {
	return transport.WorkerFacts{Build: version.Version, OS: runtime.GOOS, Arch: runtime.GOARCH}
}

// registerHere registers the Worker of s in this process (agent.Registerer)
// and shows the registration until f.until. approved reports that the Hub
// welcomed the Worker; otherwise the request waits in the resume record for
// the running Worker to take it over. It runs where the pre-start hooks run:
// an error stops the command before anything is saved or installed.
func (d workerCodeDeps) registerHere(ctx context.Context, s agent.Settings, f *regFront) (approved bool, err error) {
	hub, err := config.ResolveWorkerHub(s.Resolver)
	if err != nil {
		return false, err
	}
	expect, err := agent.ParseHubExpectation(hub.Fingerprint)
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(s.StateDir, 0o700); err != nil {
		return false, fmt.Errorf("create the state directory %s: %w", s.StateDir, err)
	}
	st, err := store.OpenContext(ctx, s.StateDir)
	if err != nil {
		return false, fmt.Errorf("open the Worker state in %s: %w", s.StateDir, err)
	}
	defer func() { _ = st.Close() }()
	run, views, err := d.newRegistration()(agent.RegisterConfig{
		Enrollment: agent.NewEnrollments(st, s.StateDir), HubURL: hub.Server, Name: s.Name, Facts: registerFacts,
		ExpectHub: expect, Incumbent: s.RenewedRatchet, Logger: s.Logger,
	})
	if err != nil {
		return false, err
	}
	f.hub, f.expect = hub.Server, expect
	return f.follow(ctx, run, views, d.firstAnswerWait())
}

// follow runs the registration and shows its views until f.until, the Hub's
// welcome, or an error.
func (f *regFront) follow(ctx context.Context, run func(context.Context) (agent.RegisterResult, error), views registrationViews,
	firstAnswer time.Duration) (bool, error) {
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type outcome struct {
		res agent.RegisterResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := run(rctx)
		done <- outcome{res, err}
	}()
	// handOver ends the run here; the resume record stays. An error that
	// the run returned before it was ended is kept.
	handOver := func() error {
		cancel()
		if o := <-done; o.err != nil && !errors.Is(o.err, context.Canceled) {
			return fmt.Errorf("registration: %w; no service was installed or changed", o.err)
		}
		return nil
	}
	first := time.NewTimer(firstAnswer)
	defer first.Stop()
	var bound <-chan time.Time
	if f.signInWait > 0 {
		t := time.NewTimer(f.signInWait)
		defer t.Stop()
		bound = t.C
	}
	answered := false
	for {
		changed := views.Changed()
		// The saved view of the resume record is not shown: the Hub's
		// answer that follows carries the account and the approval address.
		if v, ok := views.Current(); ok && !v.Saved {
			answered = true
			f.show(v)
			if v.State == proto.RegisterAwaitingLogin && len(v.Providers) > 0 && f.until != untilFirstAnswer {
				if err := f.choose(ctx, v.Providers, views.Choose); err != nil {
					_ = handOver()
					return false, err
				}
			}
			// Only a registration that waits, as the Hub answered it, is
			// handed over: a view of a registration that ended (refused,
			// rejected, stopped) waits for the run's error below, and the
			// saved view of the resume record waits for the Hub's answer.
			if registering(&v) && f.reached(v) {
				return false, handOver()
			}
		}
		var timeout <-chan time.Time
		if !answered {
			timeout = first.C
		}
		select {
		case <-changed:
		case o := <-done:
			if o.err != nil {
				if ctx.Err() != nil {
					return false, &exitCodeError{130}
				}
				return false, fmt.Errorf("registration: %w; no service was installed or changed", o.err)
			}
			// Another run enrolled this Worker meanwhile: with another Hub
			// nothing is saved, as with an invitation code.
			if enrolled := o.res.Enrollment.HubURL; o.res.AlreadyEnrolled && enrolled != "" && !sameHubURL(enrolled, f.hub) {
				return false, fmt.Errorf("this Worker was enrolled with the Hub at %s while this command ran, and this command names the Hub at %s; "+
					"nothing was changed. To register it with that Hub, run the command again with --replace", safeURL(enrolled), safeURL(f.hub))
			}
			if o.res.AlreadyEnrolled && !agent.ExpectationNamesEnrolled(o.res.Enrollment, f.expect) {
				return false, errors.New("this Worker was enrolled with a Hub whose key does not match the given Hub fingerprint while this " +
					"command ran; nothing was changed. To register it with that Hub, run the command again with --replace")
			}
			f.registered(o.res.Enrollment.Name)
			return true, nil
		case <-bound:
			_ = handOver()
			return false, fmt.Errorf("the sign-in at the Hub at %s did not finish within %s; nothing was installed or changed. "+
				"Check that the Hub can be reached, then run the command again", safeURL(f.hub), f.signInWait)
		case <-timeout:
			_ = handOver()
			return false, fmt.Errorf("the Hub at %s did not answer the registration within %s; nothing was installed or changed. "+
				"Check the address and the network, then run the command again. A Hub older than v0.28.0 closes the connection "+
				"without an answer: it must be updated for registration", safeURL(f.hub), firstAnswer)
		}
	}
}

// registering reports whether a view is of a registration that waits.
func registering(v *agent.RegistrationView) bool {
	return v != nil && (v.State == proto.RegisterAwaitingLogin || v.State == proto.RegisterAwaitingApproval)
}

// registrationEnded is the error of a registration that the Hub ended.
func registrationEnded(v agent.RegistrationView) error {
	if v.Error != "" {
		return fmt.Errorf("the registration ended (%s): %s", agent.RegistrationStateText(v.State), v.Error)
	}
	return fmt.Errorf("the registration ended: %s", agent.RegistrationStateText(v.State))
}

// followWorker shows the registration that the running Worker waits in until
// f.until, and answers its provider choice over the local socket.
func (f *regFront) followWorker(ctx context.Context, read func(context.Context) (agent.StatusReport, error),
	choose func(context.Context, string) error, poll time.Duration) (bool, error) {
	for {
		if rep, err := read(ctx); err == nil && rep.Connection.Live {
			switch v := rep.Registration; {
			case rep.Paired:
				f.registered(rep.Name)
				return true, nil
			case v != nil && !registering(v):
				return false, registrationEnded(*v)
			case v != nil && v.Saved:
				// Not yet answered by the Hub: wait for its answer.
			case v != nil:
				f.show(*v)
				if v.State == proto.RegisterAwaitingLogin && len(v.Providers) > 0 && f.until != untilFirstAnswer {
					send := func(id string) error {
						// The Worker asks no choice now (it was given, or the
						// connection is being opened again): asked again later.
						var pe *proto.Error
						if err := choose(ctx, id); err != nil && (!errors.As(err, &pe) || pe.Code != proto.CodeConflict) {
							return err
						}
						return nil
					}
					if err := f.choose(ctx, v.Providers, send); err != nil {
						return false, err
					}
				}
				if f.reached(*v) {
					return false, nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return false, &exitCodeError{130}
		case <-time.After(poll):
		}
	}
}

// registerUp is the registration of "worker up" (not as root for another
// user): it follows the registration that the running Worker of this account
// waits in, when its resume record is for the Hub address and fingerprint of
// the command, or runs one in this process.
func (d workerUpDeps) registerUp(ctx context.Context, s agent.Settings, f *regFront) (bool, error) {
	hub, err := config.ResolveWorkerHub(s.Resolver)
	if err != nil {
		return false, err
	}
	if d.readStatus != nil {
		read := func(ctx context.Context) (agent.StatusReport, error) { return d.readStatus(ctx, s.StateDir, nil) }
		if rep, err := read(ctx); err == nil && rep.Connection.Live && !rep.Paired && registering(rep.Registration) &&
			sameHubURL(rep.HubURL, hub.Server) {
			if same, err := runningRegistrationFor(ctx, s.StateDir, hub); err != nil {
				return false, err
			} else if !same {
				return d.codes.registerHere(ctx, s, f)
			}
			f.hub = hub.Server
			f.printf("The running Worker waits in a registration already; it is shown here.\n")
			return f.followWorker(ctx, read, d.codes.chooser(), d.codes.pollEvery())
		}
	}
	return d.codes.registerHere(ctx, s, f)
}

// runningRegistrationFor reports whether the resume record of the Worker in
// stateDir is for hub: false when there is none to read, an error when it is
// for another Hub address or a Hub whose root does not match the fingerprint
// of the command.
func runningRegistrationFor(ctx context.Context, stateDir string, hub config.WorkerHub) (bool, error) {
	expect, err := agent.ParseHubExpectation(hub.Fingerprint)
	if err != nil {
		return false, err
	}
	st, err := store.OpenReadOnlyContext(ctx, stateDir)
	if err != nil {
		return false, nil
	}
	defer func() { _ = st.Close() }()
	rec, err := st.LoadRegisterResume(ctx)
	if err != nil {
		return false, nil
	}
	switch {
	case !sameHubURL(rec.HubURL, hub.Server):
		return false, fmt.Errorf("%w (%s): to register at %s instead, run minion worker up --replace (or minion worker reset first)",
			agent.ErrRegisterResumeOtherHub, safeURL(rec.HubURL), safeURL(hub.Server))
	case !expect.IsZero() && !expect.Matches(rec.RootPub):
		return false, errors.New("this Worker has a registration that waits at a Hub whose key does not match the given Hub fingerprint: " +
			"to register at that Hub instead, run minion worker up --replace (or minion worker reset first)")
	}
	return true, nil
}

// awaitRegistration waits until the running Worker shows the registration it
// took over, or that it was approved meanwhile.
func awaitRegistration(ctx context.Context, read func(context.Context) (agent.StatusReport, error), poll time.Duration) (agent.StatusReport, error) {
	ctx, cancel := context.WithTimeout(ctx, registerOwnerWait)
	defer cancel()
	var last agent.StatusReport
	for {
		r, err := read(ctx)
		if err != nil {
			return last, err
		}
		last = r
		// A registration counts once the Hub answered it: the saved view
		// that a Worker shows before it reached the Hub does not.
		if r.Connection.Live && (r.Paired || registering(r.Registration) && !r.Registration.Saved) {
			return r, nil
		}
		select {
		case <-ctx.Done():
			return last, fmt.Errorf("the Worker does not show the registration: %w", ctx.Err())
		case <-time.After(poll):
		}
	}
}

// handedOver says that the running Worker took the registration over. On a
// terminal it then shows the state until the Worker is approved and
// connected, the registration ends, or the window is closed.
func (f *regFront) handedOver(ctx context.Context, read func(context.Context) (agent.StatusReport, error), poll time.Duration) error {
	if !f.interactive {
		f.printf("The Worker carries on with the registration in the background: minion worker status shows the sign-in address and " +
			"code, then the account and the confirmation code.\n")
		return nil
	}
	f.printf("The Worker now waits for the approval in the background; you can close this window.\n")
	for {
		if rep, err := read(ctx); err == nil && rep.Connection.Live {
			switch v := rep.Registration; {
			case rep.Paired && rep.Connection.State == string(agent.ConnConnected):
				name := rep.Name
				if name == "" {
					name = f.name
				}
				f.printf("Registered as %s. Connected.\n", proto.SafeText(name, 255))
				return nil
			case !rep.Paired && v != nil && !registering(v):
				return registrationEnded(*v)
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(poll):
		}
	}
}

// ownerHookInput is what the enrollment helper of another user's Worker
// ("worker pre-start-owner") is given: the invitation code, whether it
// registers the Worker, whether it gives the Worker a new key first
// (--new-key), and the front end whose rules it follows (how long it runs a
// registration, the browser).
type ownerHookInput struct {
	code     *identity.PairingCode
	register bool
	newKey   bool
	front    *regFront
}

// helperArgs are the arguments of the helper for in.
func (in ownerHookInput) helperArgs() []string {
	var args []string
	if in.register {
		args = append(args, "--"+registerFlag)
	}
	if in.newKey && (in.register || in.code != nil) {
		args = append(args, "--"+newKeyFlag)
	}
	if in.front != nil && (in.register || in.code != nil) {
		args = append(args, "--register-until", registerUntilNames[in.front.until])
		if in.front.signInWait > 0 {
			args = append(args, "--sign-in-wait", in.front.signInWait.String())
		}
		if in.front.browser == nil {
			args = append(args, "--"+noBrowserFlag)
		}
	}
	return args
}
