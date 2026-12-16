package agent

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// Enrollment with an invitation code (epic E1, handshake mode enroll_code).
//
// The Hub made a code MN-XXXX-XXXX, or MN-XXXX-XXXX-XXXX for several
// machines (Add worker), and a person gave it to this Worker. The order of
// the steps is the contract:
//
//  1. under the enrollment lock: the Worker is not enrolled yet, its key pair
//     is saved (LoadOrCreateKey) and the enrollment generation is read. The
//     enrolment resume record of an earlier exchange is read too: it names
//     the Hub address and the root that exchange authenticated, and a run for
//     another Hub address stops with a text that names `--replace`;
//  2. the Worker connects in enroll_code mode with the public pairing id of
//     the code. With a resume record it accepts only the root of the record:
//     a Hub hello with another root is refused before any message that
//     depends on the code (transport.ErrResumeRootMismatch);
//  3. once the Hub is authenticated (certificate, CPace confirmation,
//     sig_hub) and before sig_worker, the resume record is written durably:
//     the Hub address, the root, its certificate memory and the pairing id,
//     never the code;
//  4. the Hub answers with welcome (pending until its owner or an admin
//     approves the Worker, or approved at once by the invitation), with the
//     signed revoke of a removed key, or with an error;
//  5. a welcome is committed with the pin and hub_check code, both kinds of
//     welcome alike; the commit deletes the resume record in the same
//     transaction. Only then is the enrollment reported as a success.
//
// The code of a pre-registration (epic E2, flow 4.3) is answered with
// register.pending in place of welcome: the person signed in first and the
// request now waits for approval. The resume record is then turned into the
// record of a registration that waits, with the basis code, in one
// transaction (register.go), and the run reports the request
// ([CodeResult].Registration); the registration waits from there.
//
// The code lives in process memory only: the whole code, 8 or 12
// characters, is the CPace password and only its public pairing id leaves
// the process; it is never written to disk and never logged. A reply lost
// after step 3 is repaired with the same code: in this run by the next
// attempt, after a restart by a run with the same code, both only against the
// recorded root. The record ends with the commit or with a reset (`minion
// worker reset`, `worker up --replace`), never with an answer that is not
// authenticated under its root.
//
// What the Worker does by itself: on busy (another handshake holds the code,
// or the Hub identity changed during the enrollment) it tries again after a
// short pause; on "code invalid" or "expired" it stops, and it never tries
// another code. A connection that ended after this Worker sent its CPace
// confirmation and before the Hub proved that it knows the code is not tried
// again by itself either: the peer may be someone who tested a guess.

// Defaults of an enrollment with an invitation code.
const (
	// DefaultCodeBusyWait is the pause after a busy answer.
	DefaultCodeBusyWait = 2 * time.Second
	// maxCodeBusy bounds the busy answers of one run: a handshake holds a code
	// for at most the Hub's handshake budget (30 s).
	maxCodeBusy = 30
)

// Errors of an enrollment with an invitation code. Test with [errors.Is].
var (
	// ErrInvitationCodeInvalid: the Hub does not accept the code (unknown,
	// mistyped, used, revoked or retired). The run stops.
	ErrInvitationCodeInvalid = errors.New("the invitation code is not valid; ask the Hub for a new code")
	// ErrInvitationCodeExpired: the code is past its validity. The run stops.
	ErrInvitationCodeExpired = errors.New("the invitation code has expired; ask the Hub for a new code")
	// ErrHubWithoutCodes: the Hub refused the enroll_code mode.
	ErrHubWithoutCodes = errors.New("this Hub must be updated for invitation codes")
	// ErrEnrollResumeOtherHub: the Worker holds the resume record of an
	// enrollment with an invitation code at another Hub address.
	ErrEnrollResumeOtherHub = errors.New("this Worker has an unfinished enrollment with an invitation code at another Hub address")
	// ErrCodeHubUnproven: the connection ended after this Worker sent its
	// proof of the code and before the Hub proved that it knows the code.
	ErrCodeHubUnproven = errors.New("the connection ended while the code was being checked, before the Hub proved that it knows the code; " +
		"the code is not tried again by itself, because the other end may not be the Hub. Run the command again to try " +
		"the same code once more, and ask for a new code if it fails again")
)

// errCodeKeyRevoked is the Hub's signed revoke on an enrollment with a code:
// the Hub removed this Worker key, and it never enrolls again.
var errCodeKeyRevoked = errors.New("the Hub has removed this Worker's identity; it cannot enroll again with this key pair " +
	"(run minion worker reset to start over with a new identity)")

// errCodeResumeWrite is a resume record that could not be stored: sig_worker
// was not sent, and the run stops.
var errCodeResumeWrite = errors.New("store the enrollment resume record")

// errCodeStateChanged ends a run whose enrollment state changed meanwhile (a
// reset, another enrollment).
var errCodeStateChanged = errors.New("the Worker's enrollment state changed while it enrolled with the invitation code; nothing was stored")

// CodeParams is what one enrollment attempt with an invitation code needs.
type CodeParams struct {
	// HubURL is the Hub address (any of https, http, wss, ws).
	HubURL string
	// Key is the Worker's identity key, already saved.
	Key *identity.Key
	// Name is the Worker's display name for the hello.
	Name string
	// Features are the proto.Feature* names the hello announces.
	Features []string
	// Protocols is the supported protocol range; zero means proto.Current.
	Protocols proto.Range
	// Code is the invitation code the person gave: the whole code, 8 or 12
	// characters, is the CPace password. Only its public pairing id is sent.
	Code identity.PairingCode
	// ExpectHub is the Hub fingerprint the operator expects; the zero value
	// means none. Another root is refused before the first CPace message.
	ExpectHub identity.FingerprintMatcher
	// Ratchet is the certificate memory of the resume record; its non-empty
	// Root is the only root this attempt accepts. Empty for a first exchange.
	Ratchet transport.Ratchet
	// Clock supplies the wall and monotonic clock of the certificate window;
	// nil means the system clocks.
	Clock transport.WallMono
	// Facts are the display facts of the hello (platform, build): the Hub
	// keeps them with the request of a pre-registration.
	Facts transport.WorkerFacts
	// OnExposed is called right before this Worker sends its CPace
	// confirmation. Nil is allowed.
	OnExposed func()
	// OnAuthenticated is called once the Hub is authenticated and before
	// sig_worker is sent; the enroller writes the resume record here. An
	// error aborts the handshake without sig_worker. Nil is allowed.
	OnAuthenticated func(transport.HubAuth) error
}

// CodeOutcome is what a successful attempt returns.
type CodeOutcome struct {
	// Pin is the Hub key that the code exchange authenticated.
	Pin identity.Pin
	// Welcome is the Hub's welcome: pending, or approved at once.
	Welcome HubWelcome
	// Ratchet is the certificate memory to commit with the pin.
	Ratchet transport.Ratchet
	// Expiry is the end of the connection the welcome arrived on. Nil means
	// no enforcement (test doubles only).
	Expiry *transport.Expiry
	// Registration is the register.pending the Hub answered in place of
	// welcome (the code of a pre-registration, flow 4.3); Welcome is empty
	// then.
	Registration *proto.RegisterPending
	// TLSVerified: the dial verified the Hub's certificate for the
	// configured address (transport.DialFacts.DirectVerified). The code
	// authenticates the Hub's key, not the address its pages are at.
	TLSVerified bool
}

// CodeDialer is the transport port of an enrollment with an invitation code:
// it dials the Hub, runs the enroll_code handshake and reads the Hub's answer.
// The production implementation is [NewCodeDialer]; tests use their own.
type CodeDialer interface {
	Enroll(ctx context.Context, p CodeParams) (*CodeOutcome, error)
}

// CodeEnrollerConfig configures [NewCodeEnroller]. Enrollment and HubURL are
// required.
type CodeEnrollerConfig struct {
	// Enrollment holds the Worker key, the resume record and the enrollment.
	Enrollment *Enrollments
	// Dialer talks to the Hub; the default is [NewCodeDialer].
	Dialer CodeDialer
	// HubURL is the Hub to enroll at.
	HubURL string
	// Name is the Worker's display name.
	Name string
	// ExpectHub is the Hub fingerprint the operator gave (the setting
	// hub_fingerprint); the zero value means none.
	ExpectHub identity.FingerprintMatcher
	// Incumbent is the certificate memory of the enrollment that a key
	// renewal (`minion worker up --new-key`) just ended: a Hub certificate it
	// would refuse is refused here too. The zero value refuses nothing.
	Incumbent transport.Ratchet
	// Protocols is the supported protocol range; zero means proto.Current.
	Protocols proto.Range
	// Facts returns the facts of the hello (platform, build); nil sends none.
	Facts func() transport.WorkerFacts
	// WallMono supplies the wall and monotonic clock of the certificate
	// window; nil means the system clocks.
	WallMono transport.WallMono
	// Attempts and RetryWait tune the retry of a transient failure (an
	// unreachable Hub, a lost reply); zero means [DefaultInviteAttempts] and
	// [DefaultInviteRetryWait]. BusyWait is the pause after busy; zero means
	// [DefaultCodeBusyWait].
	Attempts  int
	RetryWait time.Duration
	BusyWait  time.Duration
	// Sleep waits between attempts; nil means a context-aware timer.
	Sleep func(ctx context.Context, d time.Duration) error
	// Logger receives operational messages, never the code.
	Logger *slog.Logger
}

// CodeEnroller enrolls a Worker with an invitation code.
type CodeEnroller struct {
	cfg CodeEnrollerConfig
	log *slog.Logger
}

// NewCodeEnroller validates cfg and returns the enroller.
func NewCodeEnroller(cfg CodeEnrollerConfig) (*CodeEnroller, error) {
	switch {
	case cfg.Enrollment == nil:
		return nil, errors.New("agent: an enrollment with an invitation code needs the enrollment state")
	case strings.TrimSpace(cfg.HubURL) == "":
		return nil, ErrNoHubURL
	}
	if err := validateHubURL(cfg.HubURL); err != nil {
		return nil, err
	}
	if cfg.Dialer == nil {
		cfg.Dialer = NewCodeDialer()
	}
	if cfg.Attempts <= 0 {
		cfg.Attempts = DefaultInviteAttempts
	}
	if cfg.RetryWait <= 0 {
		cfg.RetryWait = DefaultInviteRetryWait
	}
	if cfg.BusyWait <= 0 {
		cfg.BusyWait = DefaultCodeBusyWait
	}
	if cfg.Sleep == nil {
		cfg.Sleep = sleepCtx
	}
	log := cfg.Logger
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &CodeEnroller{cfg: cfg, log: log}, nil
}

// CodeResult is the outcome of [CodeEnroller.Enroll].
type CodeResult struct {
	// Enrollment is the stored enrollment.
	Enrollment Enrollment
	// Pending is true when the Hub holds the Worker until its owner or an
	// admin approves it; false for a Worker the invitation approved at once.
	Pending bool
	// Resumed is true when the run started from the resume record of an
	// earlier exchange and accepted only its root.
	Resumed bool
	// AlreadyEnrolled is true when the Worker was enrolled before: nothing
	// was sent.
	AlreadyEnrolled bool
	// Registration is the registration request the code led to (flow 4.3):
	// the account the code stands for, the confirmation code and the
	// approval address. The Worker is not enrolled yet: the record of the
	// registration is stored, and [Registerer] waits for the approval.
	Registration *RegistrationView
}

// codeRun is the state of one [CodeEnroller.Enroll].
type codeRun struct {
	gen  uint64
	key  *identity.Key
	code identity.PairingCode
	// rec is the resume record: the one read at the start, or the one an
	// attempt of this run wrote. nil while there is none.
	rec *store.EnrollResume
}

// Enroll runs the steps described at the top of this file with code. An
// enrolled Worker sends nothing: enrollment is permanent until reset (AD-9).
func (c *CodeEnroller) Enroll(ctx context.Context, code identity.PairingCode) (CodeResult, error) {
	if code.PairingID() == "" {
		return CodeResult{}, ErrInvitationCodeInvalid
	}
	run, cur, enrolled, err := c.begin(ctx, code)
	if err != nil {
		return CodeResult{}, err
	}
	if enrolled {
		c.log.Info("invitation code ignored: this Worker is already enrolled (enrollment is permanent until `minion worker reset`)")
		return CodeResult{Enrollment: cur, AlreadyEnrolled: true}, nil
	}
	resumed := run.rec != nil
	if resumed {
		if !sameHubAddress(run.rec.HubURL, c.cfg.HubURL) {
			return CodeResult{}, fmt.Errorf("%w (%s): it accepts only that Hub until the enrollment ends. To enroll with this Hub instead, "+
				"run minion worker up --replace (or minion worker reset first)", ErrEnrollResumeOtherHub, hubLabel(run.rec.HubURL))
		}
		c.log.Info("resuming an enrollment with an invitation code against the Hub it authenticated", "hub", hubLabel(c.cfg.HubURL),
			"hub_fingerprint", string(fingerprintOfPub(run.rec.RootPub)))
	}
	out, err := c.dial(ctx, run)
	if err != nil {
		return CodeResult{}, err
	}
	if out.Registration != nil {
		v, err := c.register(ctx, run, out)
		if err != nil {
			return CodeResult{}, err
		}
		return CodeResult{Registration: v, Resumed: resumed}, nil
	}
	enr, err := c.finish(ctx, run, out)
	if err != nil {
		return CodeResult{}, err
	}
	return CodeResult{Enrollment: enr, Pending: out.Welcome.Pending, Resumed: resumed}, nil
}

// begin checks, under the enrollment lock, that the Worker is not enrolled,
// takes the generation together with that check, loads or creates the Worker
// key and reads the resume record.
func (c *CodeEnroller) begin(ctx context.Context, code identity.PairingCode) (run *codeRun, cur Enrollment, enrolled bool, err error) {
	e := c.cfg.Enrollment
	release, err := e.lockEnrollSettled(ctx)
	if err != nil {
		return nil, Enrollment{}, false, err
	}
	defer release()
	gen, _, cur, enrolled, err := e.Snapshot(ctx)
	if err != nil {
		return nil, Enrollment{}, false, fmt.Errorf("read the enrollment: %w", err)
	}
	if enrolled {
		return nil, cur, true, nil
	}
	key, err := e.LoadOrCreateKey()
	if err != nil {
		return nil, Enrollment{}, false, fmt.Errorf("save the Worker key: %w", err)
	}
	run = &codeRun{gen: gen, key: key, code: code}
	rec, ok, err := e.LoadEnrollResume(ctx)
	if err != nil {
		return nil, Enrollment{}, false, fmt.Errorf("read the enrollment resume record: %w", err)
	}
	if ok {
		run.rec = &rec
	} else if reg, ok, err := e.LoadRegisterResume(ctx); err != nil {
		return nil, Enrollment{}, false, fmt.Errorf("read the registration resume record: %w", err)
	} else if ok && !sameHubAddress(reg.HubURL, c.cfg.HubURL) {
		// One pending Hub: a registration that waits at another Hub ends or
		// is replaced first.
		return nil, Enrollment{}, false, fmt.Errorf("%w (%s): it accepts only that Hub until the registration ends. To enroll with this Hub "+
			"instead, run minion worker up --replace (or minion worker reset first)", ErrRegisterResumeOtherHub, hubLabel(reg.HubURL))
	}
	return run, Enrollment{}, false, nil
}

// sameHubAddress reports whether two Hub addresses name the same endpoint.
func sameHubAddress(a, b string) bool {
	ua, errA := transport.ConnectURL(a)
	ub, errB := transport.ConnectURL(b)
	if errA != nil || errB != nil {
		return a == b
	}
	return ua == ub
}

// codeFeatures are the features of the hello of a code exchange: the Worker
// can wait for the approval of a pre-registration.
func codeFeatures() []string {
	return []string{proto.FeatureEnrollCode, proto.FeatureRegister}
}

// dial runs attempts until the Hub welcomed the Worker or the run must stop.
func (c *CodeEnroller) dial(ctx context.Context, run *codeRun) (*CodeOutcome, error) {
	features := codeFeatures()
	wait := c.cfg.RetryWait
	failures, busy := 0, 0
	for {
		if c.cfg.Enrollment.Moved(run.gen) {
			return nil, c.changed(ctx)
		}
		var exposed, authenticated bool
		p := CodeParams{
			HubURL: c.cfg.HubURL, Key: run.key, Name: c.cfg.Name, Features: features, Protocols: c.cfg.Protocols,
			Code: run.code, ExpectHub: c.cfg.ExpectHub, Clock: c.cfg.WallMono,
			OnExposed: func() { exposed = true },
			OnAuthenticated: func(a transport.HubAuth) error {
				if err := incumbentRefusal(c.cfg.Incumbent, a); err != nil {
					return err
				}
				authenticated = true
				return c.saveResume(ctx, run, a)
			},
		}
		if run.rec != nil {
			p.Ratchet = transport.Ratchet{Root: run.rec.RootPub, MaxSerial: run.rec.Serial, CertSHA256: run.rec.CertSHA256}
		}
		if c.cfg.Facts != nil {
			p.Facts = c.cfg.Facts()
		}
		out, err := c.cfg.Dialer.Enroll(ctx, p)
		if err == nil {
			return out, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		retry, isBusy, fatal := c.classify(ctx, err, exposed, authenticated)
		switch {
		case fatal != nil:
			return nil, fatal
		case isBusy:
			busy++
			if busy > maxCodeBusy {
				return nil, fmt.Errorf("the Hub stayed busy with this invitation code; try again later: %w", err)
			}
			c.log.Info("the invitation code is busy at the Hub; trying again shortly", "retry_in", c.cfg.BusyWait.String())
			if serr := c.cfg.Sleep(ctx, c.cfg.BusyWait); serr != nil {
				return nil, serr
			}
		case retry:
			failures++
			if failures >= c.cfg.Attempts {
				if run.rec != nil {
					return nil, fmt.Errorf("%w; the Worker keeps the Hub it authenticated: run the command again and type the same code", err)
				}
				if errors.Is(err, transport.ErrClosedBeforeHello) {
					// A Hub older than v0.27.0 closes the connection so; a
					// network failure looks the same, so this is advice only.
					return nil, fmt.Errorf("%w. A Hub older than v0.27.0 does that with an invitation code: such a Hub must be updated "+
						"for invitation codes. Otherwise check the Hub address and the network", err)
				}
				return nil, err
			}
			c.log.Info("enrollment attempt failed, retrying with the same code", "attempt", failures, "error", err.Error(),
				"retry_in", wait.String())
			if serr := c.cfg.Sleep(ctx, wait); serr != nil {
				return nil, serr
			}
			wait *= 2
		}
	}
}

// saveResume writes the resume record of an attempt that authenticated the
// Hub, durably and before sig_worker. The expiry is checked inside the
// enrollment guard, immediately before the write.
func (c *CodeEnroller) saveResume(ctx context.Context, run *codeRun, a transport.HubAuth) error {
	rec := store.EnrollResume{
		HubURL: c.cfg.HubURL, PairingID: run.code.PairingID(), RootPub: a.Root, Serial: a.Ratchet.MaxSerial,
		CertSHA256: a.Ratchet.CertSHA256,
	}
	exp, clk := a.Expiry, c.cfg.WallMono
	live := func() bool { return !exp.Expired(clk) }
	switch err := c.cfg.Enrollment.SaveEnrollResumeIfLive(ctx, run.gen, rec, live); {
	case err == nil:
	case errors.Is(err, errGuardExpired):
		return errEnrollExpired
	case errors.Is(err, ErrEnrollmentChanged):
		return err
	case errors.Is(err, store.ErrEnrollResumeOtherRoot):
		// Another run of this Worker authenticated a Hub first: that root
		// stays the only one, and nothing is sent to this one.
		return fmt.Errorf("%w: another enrollment of this Worker that ran at the same time authenticated a Hub with another "+
			"identity first, so this one stopped before anything was sent; run the command again to go on with that Hub, "+
			"or minion worker up --replace to start over: %w", errCodeResumeWrite, err)
	case errors.Is(err, store.ErrEnrollResumeOlderCert):
		// Another run of this Worker saw a newer certificate of the same Hub:
		// the stored certificate memory never goes back.
		return fmt.Errorf("%w: another enrollment of this Worker that ran at the same time saw a newer certificate of this Hub, "+
			"so this one stopped before anything was sent; run the command again and type the same code: %w", errCodeResumeWrite, err)
	default:
		return fmt.Errorf("%w: %w", errCodeResumeWrite, err)
	}
	run.rec = &rec
	return nil
}

// classify decides what an error of an attempt means: retry with the same
// code after the backoff, busy (retry after the short pause), or fatal.
func (c *CodeEnroller) classify(ctx context.Context, err error, exposed, authenticated bool) (retry, busy bool, fatal error) {
	if errors.Is(err, ErrEnrollmentChanged) {
		return false, false, c.changed(ctx)
	}
	if errors.Is(err, errCodeResumeWrite) {
		return false, false, err
	}
	var pe *proto.Error
	if errors.As(err, &pe) {
		switch {
		case pe.Code == proto.CodeBusy:
			return false, true, nil
		case pe.Code == proto.CodePairingCodeInvalid && transport.PeerReason(err) == "expired":
			c.log.Warn("the Hub refused the invitation code: it has expired", "hub", hubLabel(c.cfg.HubURL))
			return false, false, ErrInvitationCodeExpired
		case pe.Code == proto.CodePairingCodeInvalid:
			c.log.Warn("the Hub refused the invitation code", "hub", hubLabel(c.cfg.HubURL))
			return false, false, ErrInvitationCodeInvalid
		case pe.Code == proto.CodeInvalidArgument && !exposed && !authenticated:
			return false, false, fmt.Errorf("%w (%s refused the enroll_code mode)", ErrHubWithoutCodes, hubLabel(c.cfg.HubURL))
		}
		return false, false, err
	}
	switch {
	case errors.Is(err, transport.ErrResumeRootMismatch):
		// Refused at the Hub hello, before any message that depends on the
		// code: the record and the code are kept, nothing is pinned.
		c.log.Warn("a Hub with another identity answered the enrollment with the invitation code; refused before anything was sent, "+
			"the record of the Hub it authenticated is kept", "hub", hubLabel(c.cfg.HubURL))
		return false, false, fmt.Errorf("the Hub at %s has another identity than the one this enrollment authenticated with the code; "+
			"nothing was sent and nothing was stored. If the Hub's identity was replaced, start over with minion worker up --replace "+
			"and a new code: %w", hubLabel(c.cfg.HubURL), err)
	case errors.Is(err, transport.ErrExpectedHubMismatch):
		// Compared before the first CPace message: the code was not used.
		return false, false, fmt.Errorf("%w (%s); the invitation code was not used", ErrHubFingerprintMismatch, hubLabel(c.cfg.HubURL))
	case errors.Is(err, transport.ErrPairingConfirm):
		c.log.Warn("the Hub's confirmation of the invitation code failed; enrollment stopped, nothing was stored", "hub", hubLabel(c.cfg.HubURL))
		return false, false, fmt.Errorf("the server could not prove that it knows the invitation code, so the connection may be intercepted; "+
			"nothing was stored and the code is not tried again by itself. Check the Hub address and the network: %w", err)
	case errors.Is(err, errCodeKeyRevoked), permanentInviteError(err):
		return false, false, err
	case exposed && !authenticated:
		c.log.Warn("the connection ended while the invitation code was being checked; it is not tried again by itself",
			"hub", hubLabel(c.cfg.HubURL), "error", err.Error())
		return false, false, fmt.Errorf("%w: %w", ErrCodeHubUnproven, err)
	}
	return true, false, nil
}

// changed describes an enrollment state that moved under this run.
func (c *CodeEnroller) changed(ctx context.Context) error {
	_, _, enr, ok, err := c.cfg.Enrollment.Snapshot(ctx)
	switch {
	case err != nil:
		return fmt.Errorf("read the enrollment: %w", err)
	case ok:
		c.log.Warn("the Worker was enrolled by another command while this one ran; the existing enrollment was kept")
		return AlreadyPaired(enr)
	}
	return errCodeStateChanged
}

// finish stores the enrollment (the pin of the Hub that the code
// authenticated, hub_check code, and what the welcome said) and reports
// success only after it is committed (AD-7). A pending welcome and the welcome
// of a Worker approved at once are committed alike. The commit is conditional
// on the generation of the run and runs under the enrollment lock; it deletes
// the resume record in the same transaction.
func (c *CodeEnroller) finish(ctx context.Context, run *codeRun, out *CodeOutcome) (Enrollment, error) {
	w := out.Welcome
	if !validWorkerID(w.WorkerID) {
		return Enrollment{}, errors.New("the Hub's welcome names no valid Worker id")
	}
	enr := Enrollment{
		Pin:      out.Pin,
		WorkerID: w.WorkerID,
		Name:     w.Name,
		Owner:    w.Owner,
		OwnerID:  w.OwnerID,
		Kind:     w.Kind,
		Policy:   w.Policy,
		Ratchet:  out.Ratchet,
		// The Hub this key was enrolled at: a later identity replacement
		// revokes it there, whatever the configuration says by then.
		HubURL: c.cfg.HubURL,
		// The code exchange authenticated this root; it is the anchor of the
		// pin, as the fingerprint inside an invitation key is.
		HubCheck:       store.HubCheckCode,
		HubCheckAnchor: string(fingerprintOfPub(out.Pin.Pub)),
	}
	// A commit must not fail because the caller's context just ended: the Hub
	// already created the Worker, and the pin is what lets this Worker
	// reconnect. The wait for the enrollment lock is bounded.
	cctx := context.WithoutCancel(ctx)
	lctx, cancel := context.WithTimeout(cctx, commitLockWait)
	release, err := c.cfg.Enrollment.lockEnroll(lctx)
	cancel()
	if err != nil {
		return Enrollment{}, fmt.Errorf("store the enrollment: %w", err)
	}
	defer release()
	// The certificate of the connection that carried the welcome must still be
	// valid when the commit happens, also after the wait for the locks.
	var live func() bool
	if out.Expiry != nil {
		exp, clk := *out.Expiry, c.cfg.WallMono
		if clk == nil {
			clk = transport.SystemWallMono
		}
		live = func() bool { return !exp.Expired(clk) }
	}
	// The root of the record this run started from or wrote: a record
	// of another Hub that another run wrote meanwhile refuses the commit.
	var own ed25519.PublicKey
	if run.rec != nil {
		own = run.rec.RootPub
	}
	if err := c.cfg.Enrollment.CommitIfLive(cctx, run.gen, enr, live, own); err != nil {
		switch {
		case errors.Is(err, errGuardExpired):
			c.log.Warn("the Hub certificate expired before the enrollment was committed; nothing was stored", "hub", hubLabel(c.cfg.HubURL))
			return Enrollment{}, errEnrollExpired
		case errors.Is(err, ErrEnrollmentChanged):
			return Enrollment{}, c.changed(cctx)
		}
		return Enrollment{}, fmt.Errorf("store the enrollment: %w", err)
	}
	if w.Pending {
		c.log.Info("enrolled with an invitation code; waiting for approval on the Hub", "hub", hubLabel(c.cfg.HubURL),
			"hub_fingerprint", hubFingerprint(enr.Pin), "worker_id", enr.WorkerID, "name", enr.Name, "owner", enr.Owner)
	} else {
		c.log.Info("enrolled with an invitation code and approved at once by the invitation", "hub", hubLabel(c.cfg.HubURL),
			"hub_fingerprint", hubFingerprint(enr.Pin), "worker_id", enr.WorkerID, "name", enr.Name, "owner", enr.Owner)
	}
	return enr, nil
}

// register turns the resume record of the code exchange into the record of a
// registration that waits (basis code), in one transaction under the
// generation guard, while the certificate of the connection that carried the
// answer is still valid.
func (c *CodeEnroller) register(ctx context.Context, run *codeRun, out *CodeOutcome) (*RegistrationView, error) {
	f := *out.Registration
	// The approval address comes from the outer connection, which the code
	// did not authenticate: as in the mode register, it is shown only at the
	// address the Worker dialled, unless that dial verified the certificate.
	// The request itself is bound to this Worker key already, so it is kept
	// and waits; only the address is not shown.
	if err := hubPagesOnCheckedAddress(c.cfg.HubURL, out.TLSVerified, f); err != nil {
		c.log.Warn("the approval address of the pre-registration is not shown", "error", err.Error())
		f.ApproveURL = ""
	}
	nonce, _ := base64.RawURLEncoding.DecodeString(f.RequestNonce) // decodeRegisterFrame validated it
	rec := store.RegisterResume{
		HubURL: c.cfg.HubURL, RootPub: out.Pin.Pub, Serial: out.Ratchet.MaxSerial, CertSHA256: out.Ratchet.CertSHA256,
		Basis: store.RegisterBasisCode, RequestID: f.RequestID, Nonce: nonce, State: f.State,
	}
	var live func() bool
	if out.Expiry != nil {
		exp, clk := *out.Expiry, c.cfg.WallMono
		live = func() bool { return !exp.Expired(clk) }
	}
	var observed store.EnrollResume
	if run.rec != nil {
		observed = *run.rec
	}
	switch err := c.cfg.Enrollment.RegisterFromEnrollResumeIfLive(ctx, run.gen, observed, rec, live); {
	case err == nil:
	case errors.Is(err, errGuardExpired):
		return nil, errEnrollExpired
	case errors.Is(err, ErrEnrollmentChanged):
		return nil, c.changed(ctx)
	default:
		return nil, fmt.Errorf("%w: %w", errRegisterResumeWrite, err)
	}
	v := &RegistrationView{State: f.State, Account: f.Identity, ApproveURL: f.ApproveURL,
		ProviderName: f.ProviderName, RequestExpiresAt: f.RequestExpiresAt}
	v.ConfirmationCode, _ = identity.ConfirmCode(rec.RootPub, run.key.Public(), nonce)
	c.log.Info("the invitation code belongs to a pre-registration; the request waits for approval on the Hub", "hub", hubLabel(c.cfg.HubURL),
		"account", v.Account, "approve_url", v.ApproveURL)
	return v, nil
}

// ------------------------------------------------------------ production dialer

// NewCodeDialer returns the production [CodeDialer]: WSS dial (any certificate
// is accepted, A-15), the enroll_code handshake, whose Hub key is
// authenticated by CPace with the code, and the Hub's answer inside the
// channel. The connection is closed afterwards: the connector reconnects in
// connect mode with the new pin.
func NewCodeDialer() CodeDialer {
	return codeDialer{dialTimeout: DefaultDialTimeout, handshakeTimeout: handshakeTimeout}
}

type codeDialer struct {
	dialTimeout      time.Duration
	handshakeTimeout time.Duration
}

func (d codeDialer) Enroll(ctx context.Context, p CodeParams) (*CodeOutcome, error) {
	if err := validateHubURL(p.HubURL); err != nil {
		return nil, err
	}
	dialCtx, cancelDial := context.WithTimeout(ctx, d.dialTimeout)
	raw, df, err := transport.DialInfo(dialCtx, p.HubURL)
	// The cause is read before the cancel: after cancelDial the context
	// always reports "canceled".
	dialErr := dialCtx.Err()
	cancelDial()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(dialErr, context.DeadlineExceeded) {
			return nil, fmt.Errorf("dial the hub: no answer within %s", d.dialTimeout)
		}
		return nil, fmt.Errorf("dial the hub: %w", err)
	}
	conn := &notifyConn{Conn: raw, onConfirm: p.OnExposed}
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	res, err := transport.WorkerHandshake(conn, transport.WorkerConfig{
		Key:            p.Key,
		Name:           p.Name,
		Features:       p.Features,
		Protocols:      p.Protocols,
		Mode:           transport.ModeEnrollCode,
		InvitationCode: p.Code,
		ExpectHub:      p.ExpectHub,
		Ratchet:        p.Ratchet,
		Clock:          p.Clock,
		Facts:          p.Facts,
		Timeout:        d.handshakeTimeout,
		BeforeSigWorker: func(a transport.HubAuth) error {
			if a.Expiry.Expired(p.Clock) {
				return errEnrollExpired
			}
			if p.OnAuthenticated != nil {
				if err := p.OnAuthenticated(a); err != nil {
					return err
				}
			}
			// The durable record write can block: both clocks are read again
			// before sig_worker (the transport reads them once more right
			// before it sends the frame).
			if a.Expiry.Expired(p.Clock) {
				return errEnrollExpired
			}
			return nil
		},
	})
	if err != nil {
		stop()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	defer func() { _ = res.Channel.Close() }()
	stopCh := context.AfterFunc(ctx, func() { _ = res.Channel.Close() })
	stop()
	defer stopCh()
	// The channel is closed at the end of the certificate, and both clocks are
	// read again before the answer is accepted.
	exp := res.Expiry
	guard, stopGuard := enrollGuard(&exp, p.Clock, func() { _ = res.Channel.Close() })
	defer stopGuard()
	reply, reg, err := readCodeReply(res.Channel)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if guard.check() {
		return nil, errEnrollExpired
	}
	if err != nil {
		return nil, err
	}
	if reg != nil {
		return &CodeOutcome{Pin: res.Pin, Registration: reg, Ratchet: res.Ratchet, Expiry: &exp, TLSVerified: df.DirectVerified}, nil
	}
	switch reply.Type {
	case proto.TypeWelcome:
		return &CodeOutcome{Pin: res.Pin, Welcome: reply.Welcome, Ratchet: res.Ratchet, Expiry: &exp}, nil
	case proto.TypeRevoke:
		// Applied only when the operational key of this connection signed
		// it for this handshake, as on every other connection (connector.go
		// applyRevoke): another revoke ends nothing.
		if err := identity.Verify(res.OpPub, identity.PurposeRevoke, res.TranscriptHash[:], reply.RevokeSig); err != nil {
			return nil, errors.New("the Hub sent a revoke that the operational key of this connection did not sign for it; it was ignored")
		}
		return nil, errCodeKeyRevoked
	}
	return nil, fmt.Errorf("the Hub answered the invitation code with %q instead of a welcome", reply.Type)
}

// readCodeReply reads the Hub's answer to a code exchange: welcome, revoke,
// an error, or the register.pending of a pre-registration.
func readCodeReply(ch *transport.Channel) (Reply, *proto.RegisterPending, error) {
	_ = ch.SetReadDeadline(time.Now().Add(controlTimeout))
	defer func() { _ = ch.SetReadDeadline(time.Time{}) }()
	body, err := proto.ReadFrame(ch, proto.StreamFrameLimit)
	if err != nil {
		return Reply{}, nil, fmt.Errorf("read the hub's answer: %w", err)
	}
	f, reply, err := decodeRegisterFrame(body)
	return reply, f, err
}
