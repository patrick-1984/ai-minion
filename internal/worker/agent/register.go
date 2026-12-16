package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/qr"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// Self-registration (epic E2, flow 4.2, and the Worker part of flow 4.3).
//
// A Worker without an invitation registers itself: it connects in the
// handshake mode register, the Hub runs a sign-in for it (the provider's
// device sign-in, or the sign-in on a Hub page), files a registration request
// under the account that signed in, and an approver admits the Worker. The
// order of the steps is the contract:
//
//  1. under the enrollment lock: the Worker is not enrolled yet, its key pair
//     is saved (LoadOrCreateKey), and the enrollment generation and the resume
//     record of a registration that waits are read. A record for another Hub
//     address stops the run with a text that names `--replace`;
//  2. at first contact (no record) the Worker sends nothing unless it can
//     authenticate the Hub's root: the dial was verified TLS straight to the
//     configured host, or the root matches the fingerprint the person
//     supplied (the rule of admitTrust, decision D9). Otherwise it stops and
//     points to an invitation code. A reconnect accepts only the root of the
//     record (transport.ErrResumeRootMismatch, before any signature);
//  3. inside the channel the Hub answers by Worker key: register.pending (the
//     providers to choose from, the sign-in to show, or the request that waits
//     for approval), welcome, the signed revoke, or an error. Every
//     register.pending is written to the record (the Hub address, the root
//     with its certificate memory, how the root was authenticated, the request
//     id, nonce and state) and then shown in the [RegistrationStatus]: the
//     providers, the sign-in address, the sign-in code and the QR code of the
//     address, later the account, the confirmation code and the approval
//     address. The person's choice of a provider comes back through
//     [RegistrationStatus.Choose] and goes to the Hub as register.choose;
//  4. a connection that ends is opened again after a pause, in the mode
//     register against the recorded root, also after a restart: the service
//     keeps waiting (the connector module continues a registration whose
//     record exists). A refused sign-in is shown with its reason and the next
//     connection gets a new sign-in;
//  5. a welcome is committed with the pin and the hub_check of the record's
//     basis (tls, fingerprint or code); the commit deletes the record in the
//     same transaction. The Hub's final answers inside the channel (rejected,
//     expired, not enabled, update the client, the signed revoke) end the run
//     and delete the record.
//
// The code exchange of a pre-registration (flow 4.3) ends with register.pending
// in place of welcome: [CodeEnroller] then turns its enrolment resume record
// into the record of this file with the basis code (enroll_code.go), and the
// registration waits the same way. The record holds no secret; the sign-in
// code is shown in the status and never logged.

// Pauses before a registration that waits connects again.
const (
	registerRetryInitial = 2 * time.Second
	registerRetryMax     = time.Minute
)

// Errors of a registration. Test with [errors.Is]; an answer of the Hub is
// returned as a *proto.Error with its code.
var (
	// ErrRegisterHubUnverified: at first contact the Hub's root can be
	// authenticated neither by verified TLS to the configured host nor by an
	// expected fingerprint. Nothing was sent.
	ErrRegisterHubUnverified = errors.New("this Hub's certificate cannot be verified from here: give the Hub's key with " +
		"--hub-fingerprint (run minion hub identity --words on the Hub host, or ask a Hub administrator to send you the words " +
		"shown under Administration, Hub identity, over a channel you trust), or ask for an invitation code")
	// ErrHubWithoutRegistration: the Hub refused the handshake mode register.
	ErrHubWithoutRegistration = errors.New("this Hub must be updated for self-registration")
	// ErrRegisterResumeOtherHub: the Worker holds the record of a
	// registration that waits at another Hub address.
	ErrRegisterResumeOtherHub = errors.New("this Worker has a registration that waits at another Hub address")
)

// errRegisterKeyRevoked is the Hub's signed revoke on a registration: the Hub
// removed this Worker key, and it never registers again.
var errRegisterKeyRevoked = errors.New("the Hub has removed this Worker's identity; it cannot register again with this key pair " +
	"(run minion worker reset to start over with a new identity)")

// errRegisterResumeWrite is a resume record that could not be stored; the run
// stops.
var errRegisterResumeWrite = errors.New("store the registration resume record")

// errRegisterNoPageChoice ends the run of a Worker without a screen (a
// Claude app) that a Hub asks to choose an identity provider.
var errRegisterNoPageChoice = errors.New("this Hub offers several identity providers and asks this Worker to choose one, which it " +
	"cannot: update the Hub (its registration page then offers the choice)")

// errRegisterStateChanged ends a run whose enrollment state changed meanwhile.
var errRegisterStateChanged = errors.New("the Worker's enrollment state changed while it registered; nothing was stored")

// errNoCodeRequest: a registration continued from the enrolment resume record
// of a code exchange (flow 4.3) found no request of this Worker key at the
// Hub. Such a record never starts a sign-in of its own.
var errNoCodeRequest = errors.New("the Hub holds no registration request for this Worker key; run the command with the " +
	"invitation code again")

// errCodeRequestEnded: the request that an invitation code bound to this
// Worker key (flow 4.3) no longer waits for approval at the Hub, which
// offered another request instead. A pre-registration never continues with
// a sign-in of its own: the record of the ended request is deleted, so that
// a new code can be used.
var errCodeRequestEnded = errors.New("the registration request of the invitation code no longer waits for approval at the Hub " +
	"(it expired or ended); nothing was signed in. Get a new code and run the command with it")

// States of a [RegistrationView] beyond the two of the protocol
// (proto.RegisterAwaitingLogin, proto.RegisterAwaitingApproval).
const (
	// RegistrationRejected: the request was rejected on the Hub.
	RegistrationRejected = "rejected"
	// RegistrationExpired: the request expired on the Hub.
	RegistrationExpired = "expired"
	// RegistrationStopped: the registration stopped; Error says why.
	RegistrationStopped = "stopped"
)

// RegistrationView is what a registration shows, in the local status of the
// Worker (the reply of [OpLocalStatus]) and to the front end that runs it. It
// holds no secret: the sign-in code is only valid together with a sign-in of
// the person at the identity provider.
type RegistrationView struct {
	// State is awaiting_login or awaiting_approval while the registration
	// waits, then rejected, expired or stopped.
	State string `json:"state"`
	// Providers are the identity providers to choose from (awaiting_login,
	// when the Hub offers several): the front end asks the person and
	// answers with [OpLocalRegisterChoose].
	Providers []proto.RegisterProvider `json:"providers,omitempty"`
	// Method is the sign-in method (proto.SignInDevice or proto.SignInPage).
	// Address is the address to open: the provider's device page or the Hub
	// page. AddressComplete is the provider's address with the sign-in code
	// in it, when it sent one. SignInCode and SignInExpiresAt belong to the
	// device sign-in.
	Method          string `json:"method,omitempty"`
	Address         string `json:"address,omitempty"`
	AddressComplete string `json:"address_complete,omitempty"`
	SignInCode      string `json:"signin_code,omitempty"`
	SignInExpiresAt string `json:"signin_expires_at,omitempty"`
	// QR is the QR code of AddressComplete, or else of Address: the modules
	// row by row, true is dark, without the quiet zone (qr.QuietZone).
	QR [][]bool `json:"qr,omitempty"`
	// Account is the account that signed in, ConfirmationCode the code the
	// machine shows for a typed approval, ApproveURL the registration page
	// of the request (awaiting_approval).
	Account          string `json:"account,omitempty"`
	ConfirmationCode string `json:"confirmation_code,omitempty"`
	ApproveURL       string `json:"approve_url,omitempty"`
	// ProviderName is the identity provider of the sign-in, and
	// RequestExpiresAt (RFC 3339) when the request ends unless approved, as
	// the Hub sent them (D7); empty from an older Hub. SignInExpiresAt is
	// the device sign-in code's own, shorter lifetime.
	ProviderName     string `json:"provider_name,omitempty"`
	RequestExpiresAt string `json:"request_expires_at,omitempty"`
	// Refused is the reason of the last refused sign-in while the request
	// waits for another one (proto.SignInRefused*, or
	// too_many_open_requests).
	Refused string `json:"refused,omitempty"`
	// Error says why the registration stopped.
	Error string `json:"error,omitempty"`
	// Saved is true for the view of the resume record that a run shows
	// before the Hub answered it: it is not an answer of the Hub, and a
	// command does not hand over or commit a replacement on it.
	Saved bool `json:"saved,omitempty"`
}

// Errors of [RegistrationStatus.Choose].
var (
	// ErrNoProviderChoice: the registration asks for no provider choice now.
	ErrNoProviderChoice = errors.New("the registration asks for no choice of an identity provider now")
	// ErrUnknownProvider: the Hub does not offer the provider.
	ErrUnknownProvider = errors.New("the Hub does not offer this identity provider")
)

// RegistrationStatus is the registration of this Worker as its front ends see
// it: the current [RegistrationView] and the provider choice it waits for.
// The local status of the Worker reads it, and the CLI, the tray and the
// Android app answer the choice through it. Safe for concurrent use; a nil
// status shows nothing.
type RegistrationStatus struct {
	mu      sync.Mutex
	cur     *RegistrationView
	changed chan struct{}
	// choice receives the person's choice while one is asked.
	choice chan string
}

// NewRegistrationStatus returns an empty status.
func NewRegistrationStatus() *RegistrationStatus {
	return &RegistrationStatus{changed: make(chan struct{})}
}

// Current returns the view, or false when no registration runs or ran.
func (s *RegistrationStatus) Current() (RegistrationView, bool) {
	if s == nil {
		return RegistrationView{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil {
		return RegistrationView{}, false
	}
	return *s.cur, true
}

// Changed returns a channel that is closed at the next change of the view.
func (s *RegistrationStatus) Changed() <-chan struct{} {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changed
}

// Choose answers the provider choice the registration asks for with the id of
// one of the providers of the view. It returns [ErrNoProviderChoice] when no
// choice is asked and [ErrUnknownProvider] for an id the Hub does not offer.
func (s *RegistrationStatus) Choose(providerID string) error {
	if s == nil {
		return ErrNoProviderChoice
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.choice == nil || s.cur == nil {
		return ErrNoProviderChoice
	}
	if !slices.ContainsFunc(s.cur.Providers, func(p proto.RegisterProvider) bool { return p.ID == providerID }) {
		return ErrUnknownProvider
	}
	select {
	case s.choice <- providerID:
	default: // a choice was given already
	}
	return nil
}

// set replaces the view; nil clears it.
func (s *RegistrationStatus) set(v *RegistrationView) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setLocked(v)
}

func (s *RegistrationStatus) setLocked(v *RegistrationView) {
	s.cur = v
	close(s.changed)
	s.changed = make(chan struct{})
}

// ask shows v, whose Providers are offered, and waits for the choice.
func (s *RegistrationStatus) ask(ctx context.Context, v *RegistrationView) (string, error) {
	ch := make(chan string, 1)
	s.mu.Lock()
	s.choice = ch
	s.setLocked(v)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.choice == ch {
			s.choice = nil
		}
		s.mu.Unlock()
	}()
	select {
	case id := <-ch:
		return id, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// RegisterConfig configures [NewRegisterer]. Enrollment and HubURL are
// required.
type RegisterConfig struct {
	// Enrollment holds the Worker key, the resume record and the enrollment.
	Enrollment *Enrollments
	// HubURL is the Hub to register at.
	HubURL string
	// Name is the Worker's display name for the hello.
	Name string
	// Facts returns the facts of the hello (platform, build); nil sends none.
	Facts func() transport.WorkerFacts
	// ExpectHub is the Hub fingerprint the person gave (--hub-fingerprint,
	// the setting hub_fingerprint); the zero value means none. With it a
	// first contact needs no verified TLS, and any other root is refused.
	ExpectHub identity.FingerprintMatcher
	// Incumbent is [CodeEnrollerConfig.Incumbent] for a registration.
	Incumbent transport.Ratchet
	// Protocols is the supported protocol range; zero means proto.Current.
	Protocols proto.Range
	// WallMono supplies the wall and monotonic clock of the certificate
	// window; nil means the system clocks.
	WallMono transport.WallMono
	// Status receives the view; nil makes one ([Registerer.Status]).
	Status *RegistrationStatus
	// PageChoice leaves the choice of an identity provider to the Hub's
	// registration page (proto.FeatureRegisterPageChoice): the Worker of a
	// Claude app has no screen to ask on.
	PageChoice bool
	// Clock is the time source of the pauses and of the sign-in expiry; nil
	// means the system clock. Backoff produces the pauses; nil means
	// 2 seconds doubling up to 1 minute.
	Clock   transport.Clock
	Backoff *transport.Backoff
	// Logger receives operational messages, never the sign-in code.
	Logger *slog.Logger
	// ResumeCodeExchange continues, when there is no registration resume
	// record, the code exchange of a pre-registration whose answer was lost
	// (flow 4.3): the registration reconnects against the root of the
	// enrolment resume record, and the Hub answers by the Worker key; a Hub
	// without a request of this key stops the run ([errNoCodeRequest]). The
	// service sets it ([connectorDeps.autoRegister]); a fresh registration
	// does not read that record.
	ResumeCodeExchange bool

	// directVerified decides whether a dial was verified TLS straight to the
	// configured host; nil reads transport.DialFacts.DirectVerified. A test
	// seam: a test Hub has no certificate this computer trusts.
	directVerified func(transport.DialFacts) bool
}

// Registerer registers a Worker at a Hub (epic E2).
type Registerer struct {
	cfg    RegisterConfig
	log    *slog.Logger
	status *RegistrationStatus
	clk    transport.Clock
	bo     *transport.Backoff
}

// NewRegisterer validates cfg and returns the registerer.
func NewRegisterer(cfg RegisterConfig) (*Registerer, error) {
	switch {
	case cfg.Enrollment == nil:
		return nil, errors.New("agent: a registration needs the enrollment state")
	case strings.TrimSpace(cfg.HubURL) == "":
		return nil, ErrNoHubURL
	}
	if err := validateHubURL(cfg.HubURL); err != nil {
		return nil, err
	}
	r := &Registerer{cfg: cfg, log: cfg.Logger, status: cfg.Status, clk: cfg.Clock, bo: cfg.Backoff}
	if r.log == nil {
		r.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if r.status == nil {
		r.status = NewRegistrationStatus()
	}
	if r.clk == nil {
		r.clk = transport.SystemClock
	}
	if r.bo == nil {
		r.bo = &transport.Backoff{Initial: registerRetryInitial, Max: registerRetryMax}
	}
	if r.cfg.directVerified == nil {
		r.cfg.directVerified = func(df transport.DialFacts) bool { return df.DirectVerified }
	}
	return r, nil
}

// Status returns the status the registerer shows its view in.
func (r *Registerer) Status() *RegistrationStatus { return r.status }

// RegisterResult is the outcome of [Registerer.Run].
type RegisterResult struct {
	// Enrollment is the stored enrollment.
	Enrollment Enrollment
	// Resumed is true when the run continued the registration of a record.
	Resumed bool
	// AlreadyEnrolled is true when the Worker was enrolled before: nothing
	// was sent.
	AlreadyEnrolled bool
}

// registerRun is the state of one [Registerer.Run].
type registerRun struct {
	gen uint64
	key *identity.Key
	// rec is the resume record: the one read at the start, or the last one
	// this run wrote. nil while there is none.
	rec *store.RegisterResume
	// refused is the reason of the last refused sign-in, shown until the
	// request waits for approval.
	refused string
	// fromCode: rec stands for the enrolment resume record of a code
	// exchange (RegisterConfig.ResumeCodeExchange), not converted yet;
	// enrollRec is that record as read, which the conversion or deletion
	// requires unchanged.
	fromCode  bool
	enrollRec store.EnrollResume
}

// Run registers the Worker: from the record of a registration that waits, or
// with a first contact. It returns once the welcome is committed, or when the
// registration cannot go on. A context that ends stops the run and keeps the
// record, so that another process (the service) can continue it. An enrolled
// Worker sends nothing.
func (r *Registerer) Run(ctx context.Context) (RegisterResult, error) {
	run, cur, enrolled, err := r.begin(ctx)
	if err != nil {
		return RegisterResult{}, err
	}
	if enrolled {
		r.log.Info("registration not started: this Worker is already enrolled (enrollment is permanent until `minion worker reset`)")
		return RegisterResult{Enrollment: cur, AlreadyEnrolled: true}, nil
	}
	resumed := run.rec != nil
	if resumed {
		if !sameHubAddress(run.rec.HubURL, r.cfg.HubURL) {
			return RegisterResult{}, fmt.Errorf("%w (%s): it accepts only that Hub until the registration ends. To register at this Hub "+
				"instead, run minion worker up --replace (or minion worker reset first)", ErrRegisterResumeOtherHub, hubLabel(run.rec.HubURL))
		}
		r.log.Info("continuing the registration against the Hub it authenticated", "hub", hubLabel(r.cfg.HubURL),
			"hub_fingerprint", string(fingerprintOfPub(run.rec.RootPub)), "state", run.rec.State)
		if run.rec.State != "" {
			r.status.set(r.recordView(run))
		}
	}
	for {
		out, err := r.wait(ctx, run)
		if err != nil {
			return RegisterResult{}, err
		}
		enr, err := r.finish(ctx, run, out)
		if errors.Is(err, errEnrollExpired) {
			// The Worker exists on the Hub: the next connection is
			// welcomed again, under a certificate that is still valid.
			continue
		}
		if err != nil {
			return RegisterResult{}, r.stopped(err)
		}
		r.status.set(nil)
		return RegisterResult{Enrollment: enr, Resumed: resumed}, nil
	}
}

// begin checks, under the enrollment lock, that the Worker is not enrolled,
// takes the generation together with that check, loads or creates the Worker
// key and reads the resume record.
func (r *Registerer) begin(ctx context.Context) (run *registerRun, cur Enrollment, enrolled bool, err error) {
	e := r.cfg.Enrollment
	// Settled first: the key of a reset or a key renewal that was interrupted
	// after the enrollment ended is never registered again.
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
	run = &registerRun{gen: gen, key: key}
	rec, ok, err := e.LoadRegisterResume(ctx)
	if err != nil {
		return nil, Enrollment{}, false, fmt.Errorf("read the registration resume record: %w", err)
	}
	if ok {
		run.rec = &rec
		return run, Enrollment{}, false, nil
	}
	er, ok, err := e.LoadEnrollResume(ctx)
	if err != nil {
		return nil, Enrollment{}, false, fmt.Errorf("read the enrollment resume record: %w", err)
	}
	if !r.cfg.ResumeCodeExchange {
		if ok {
			// One pending Hub: an invitation code exchange that waits for its
			// welcome holds the Hub root the code authenticated; it is finished
			// with the code or replaced first, also at the same address.
			return nil, Enrollment{}, false, fmt.Errorf("%w (%s): it accepts only that Hub until the enrollment ends. Run the command with the "+
				"same invitation code again to finish it, or minion worker up --replace (or minion worker reset first) to register instead",
				ErrEnrollResumeOtherHub, hubLabel(er.HubURL))
		}
		return run, Enrollment{}, false, nil
	}
	// A code exchange whose answer was lost (flow 4.3) left only the
	// enrolment resume record: the registration reconnects against the root
	// that the code authenticated, and the Hub answers by the Worker key.
	if !ok {
		return nil, Enrollment{}, false, errNoCodeRequest
	}
	run.rec = &store.RegisterResume{HubURL: er.HubURL, RootPub: er.RootPub, Serial: er.Serial, CertSHA256: er.CertSHA256,
		Basis: store.RegisterBasisCode}
	run.fromCode, run.enrollRec = true, er
	return run, Enrollment{}, false, nil
}

// registerOutcome is the welcome of a registration and how the connection
// authenticated the Hub's root (basis).
type registerOutcome struct {
	pin     identity.Pin
	welcome HubWelcome
	ratchet transport.Ratchet
	expiry  *transport.Expiry
	basis   string
}

// wait connects until the Hub welcomed the Worker or the run must stop.
func (r *Registerer) wait(ctx context.Context, run *registerRun) (*registerOutcome, error) {
	for {
		if r.cfg.Enrollment.Moved(run.gen) {
			return nil, r.changed(ctx)
		}
		out, progress, err := r.attempt(ctx, run)
		if err == nil {
			return out, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if progress {
			r.bo.Reset()
		}
		if fatal := r.classify(ctx, run, err); fatal != nil {
			return nil, fatal
		}
		d, werr := r.bo.Wait(ctx, r.clk)
		if werr != nil {
			return nil, werr
		}
		r.log.Debug("registration: connecting again", "after", d.String())
	}
}

// classify decides what an error of an attempt means: nil to connect again
// after the pause, otherwise the error that ends the run. A final answer of
// the Hub inside the channel ends the record too.
func (r *Registerer) classify(ctx context.Context, run *registerRun, err error) error {
	if errors.Is(err, ErrEnrollmentChanged) {
		return r.changed(ctx)
	}
	var ce *channelError
	if errors.As(err, &ce) {
		return r.answered(ctx, run, ce.err)
	}
	var pe *proto.Error
	switch {
	case errors.As(err, &pe):
		// Answered in place of the Hub hello, before anything authenticated
		// the Hub: never final for the record.
		switch pe.Code {
		case proto.CodeRateLimited, proto.CodeBusy, proto.CodeWorkerOffline, proto.CodeInternal:
			r.log.Info("registration: the Hub cannot take the connection now; trying again", "hub", hubLabel(r.cfg.HubURL),
				"code", string(pe.Code))
			return nil
		case proto.CodeInvalidArgument:
			return r.stopped(fmt.Errorf("%w (%s refused the register mode)", ErrHubWithoutRegistration, hubLabel(r.cfg.HubURL)))
		}
		return r.stopped(err)
	case errors.Is(err, ErrRegisterHubUnverified), errors.Is(err, errRegisterStateChanged), errors.Is(err, errRegisterResumeWrite),
		errors.Is(err, errRegisterPageOrigin), errors.Is(err, errRegisterNoPageChoice), errors.Is(err, errNoCodeRequest):
		return r.stopped(err)
	case errors.Is(err, errCodeRequestEnded):
		// ended deleted the record and showed the state.
		return err
	case errors.Is(err, transport.ErrResumeRootMismatch):
		r.log.Warn("a Hub with another identity answered the registration; refused before anything was sent, the record of the Hub "+
			"it authenticated is kept", "hub", hubLabel(r.cfg.HubURL))
		return r.stopped(fmt.Errorf("the Hub at %s has another identity than the one this registration authenticated; nothing was "+
			"sent and nothing was stored. If the Hub's identity was replaced, start over with minion worker up --replace: %w",
			hubLabel(r.cfg.HubURL), err))
	case errors.Is(err, transport.ErrExpectedHubMismatch):
		return r.stopped(fmt.Errorf("%w (%s)", ErrHubFingerprintMismatch, hubLabel(r.cfg.HubURL)))
	case errors.Is(err, transport.ErrConfig):
		return r.stopped(err)
	}
	r.log.Info("registration: the connection to the Hub ended; connecting again", "hub", hubLabel(r.cfg.HubURL), "error", err.Error())
	return nil
}

// answered acts on an answer of the Hub inside the channel, which the
// handshake authenticated under the root of the registration.
func (r *Registerer) answered(ctx context.Context, run *registerRun, err error) error {
	var pe *proto.Error
	if !errors.As(err, &pe) {
		if errors.Is(err, errRegisterKeyRevoked) {
			return r.ended(ctx, run, RegistrationStopped, err)
		}
		return r.stopped(err)
	}
	if run.fromCode && (pe.Code == proto.CodeRegistrationDisabled || pe.Code == proto.CodeClientUpdateRequired) {
		// No request of this key can be continued here; the enrolment
		// resume record stays for the code.
		return r.stopped(fmt.Errorf("%w (%s)", errNoCodeRequest, pe.Message))
	}
	switch pe.Code {
	case proto.CodeSignInRefused, proto.CodeTooManyOpenRequests:
		// The request keeps waiting for another sign-in, which the next
		// connection starts.
		run.refused = refusalReason(pe)
		r.log.Warn("registration: the sign-in was refused; the next connection shows a new sign-in", "reason", run.refused)
		if v, ok := r.status.Current(); ok && v.State == proto.RegisterAwaitingLogin {
			v.Refused = run.refused
			r.status.set(&v)
		}
		r.bo.Reset()
		return nil
	case proto.CodeBusy, proto.CodeRateLimited, proto.CodeWorkerOffline, proto.CodeInternal:
		r.log.Info("registration: the Hub cannot go on now; trying again", "hub", hubLabel(r.cfg.HubURL), "code", string(pe.Code))
		return nil
	case proto.CodeRegistrationRejected:
		return r.ended(ctx, run, RegistrationRejected, err)
	case proto.CodeRegistrationExpired:
		return r.ended(ctx, run, RegistrationExpired, err)
	case proto.CodeRegistrationDisabled, proto.CodeClientUpdateRequired:
		return r.ended(ctx, run, RegistrationStopped, err)
	}
	return r.stopped(err)
}

// refusalReason is the reason of a refused sign-in: one of the reasons the
// Hub names, or the code.
func refusalReason(pe *proto.Error) string {
	if pe.Code == proto.CodeSignInRefused && len(pe.Details) > 0 {
		var d struct {
			Reason string `json:"reason"`
		}
		if json.Unmarshal(pe.Details, &d) == nil {
			switch d.Reason {
			case proto.SignInRefusedDomain, proto.SignInRefusedEmailUnverified, proto.SignInRefusedAtProvider:
				return d.Reason
			}
		}
	}
	return string(pe.Code)
}

// ended ends a registration the Hub ended: the record goes, the view shows
// the state.
func (r *Registerer) ended(ctx context.Context, run *registerRun, state string, err error) error {
	if run.rec != nil {
		var derr error
		if run.fromCode {
			derr = r.cfg.Enrollment.DeleteEnrollResumeIf(context.WithoutCancel(ctx), run.gen, run.enrollRec)
		} else {
			derr = r.cfg.Enrollment.DeleteRegisterResumeIf(context.WithoutCancel(ctx), run.gen, *run.rec)
		}
		if derr != nil {
			if errors.Is(derr, ErrEnrollmentChanged) {
				return r.changed(ctx)
			}
			r.log.Warn("registration: cannot delete the resume record", "error", derr.Error())
		}
		run.rec, run.fromCode = nil, false
	}
	r.log.Warn("registration ended by the Hub", "hub", hubLabel(r.cfg.HubURL), "state", state, "error", err.Error())
	r.status.set(&RegistrationView{State: state, Error: err.Error()})
	return err
}

// stopped shows that the run stops with err and returns err. The record is
// kept.
func (r *Registerer) stopped(err error) error {
	r.status.set(&RegistrationView{State: RegistrationStopped, Error: err.Error()})
	return err
}

// changed describes an enrollment state that moved under this run.
func (r *Registerer) changed(ctx context.Context) error {
	_, _, enr, ok, err := r.cfg.Enrollment.Snapshot(ctx)
	switch {
	case err != nil:
		return fmt.Errorf("read the enrollment: %w", err)
	case ok:
		r.log.Warn("the Worker was enrolled by another command while it registered; the existing enrollment was kept")
		r.status.set(nil)
		return AlreadyPaired(enr)
	}
	return r.stopped(errRegisterStateChanged)
}

// channelError is an answer of the Hub inside the channel.
type channelError struct{ err error }

func (e *channelError) Error() string { return e.err.Error() }
func (e *channelError) Unwrap() error { return e.err }

// attempt runs one register connection: the handshake, then the Hub's frames
// until welcome or the end of the connection. progress is true when the Hub
// answered with register.pending.
func (r *Registerer) attempt(ctx context.Context, run *registerRun) (out *registerOutcome, progress bool, err error) {
	c, err := r.dial(ctx, run)
	if err != nil {
		return nil, false, err
	}
	defer c.close()
	for {
		body, err := c.next()
		if ctx.Err() != nil {
			return nil, progress, ctx.Err()
		}
		if c.guard.check() {
			return nil, progress, errEnrollExpired
		}
		if err != nil {
			return nil, progress, err
		}
		f, reply, err := decodeRegisterFrame(body)
		var pe *proto.Error
		switch {
		case errors.As(err, &pe):
			return nil, progress, &channelError{err: pe}
		case err != nil:
			return nil, progress, err
		case f != nil:
			progress = true
			if err := r.pending(ctx, run, c, *f); err != nil {
				return nil, progress, err
			}
			continue
		case reply.Type == proto.TypeWelcome:
			return &registerOutcome{pin: c.res.Pin, welcome: reply.Welcome, ratchet: c.res.Ratchet, expiry: &c.exp, basis: c.basis}, progress, nil
		case reply.Type == proto.TypeRevoke:
			// Applied only when the operational key of this connection signed
			// it for this handshake, as on every other connection
			// (connector.go applyRevoke): another revoke ends nothing and
			// the record stays.
			if err := identity.Verify(c.res.OpPub, identity.PurposeRevoke, c.res.TranscriptHash[:], reply.RevokeSig); err != nil {
				r.log.Warn("registration: ignored a revoke that the operational key of this connection did not sign for it; "+
					"nothing was deleted", "hub", hubLabel(r.cfg.HubURL))
				return nil, progress, errors.New("ignored an invalid revoke")
			}
			return nil, progress, &channelError{err: errRegisterKeyRevoked}
		}
		return nil, progress, fmt.Errorf("the Hub answered the registration with %q", reply.Type)
	}
}

// decodeRegisterFrame parses a frame of a register connection: a valid
// register.pending, whose display texts are made safe, or the reply that
// decodeReply reads (welcome, revoke, an error).
func decodeRegisterFrame(body json.RawMessage) (*proto.RegisterPending, Reply, error) {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(body, &head); err != nil {
		return nil, Reply{}, errors.New("the hub's answer is not valid JSON")
	}
	if head.Type != proto.TypeRegisterPending {
		reply, err := decodeReply(body)
		return nil, reply, err
	}
	var f proto.RegisterPending
	if err := json.Unmarshal(body, &f); err != nil {
		return nil, Reply{}, errors.New("the hub's register.pending is malformed")
	}
	if perr := f.Check(); perr != nil {
		return nil, Reply{}, fmt.Errorf("the hub's register.pending is not valid: %s", perr.Message)
	}
	// The texts come from the peer and reach the console, the log and the
	// status: one line, no control or format characters, bounded. An address
	// that would change by that is refused, so that it is shown as sent.
	f.Identity = proto.SafeText(f.Identity, 320)
	for i := range f.Providers {
		f.Providers[i].ID, f.Providers[i].Name = proto.SafeText(f.Providers[i].ID, 64), proto.SafeText(f.Providers[i].Name, 128)
	}
	addrs := []string{f.ApproveURL}
	if s := f.SignIn; s != nil {
		s.UserCode = proto.SafeText(s.UserCode, 64)
		addrs = append(addrs, s.VerificationURI, s.VerificationURIComplete, s.URL)
	}
	for _, a := range addrs {
		if a != "" && proto.SafeText(a, proto.MaxRegisterAddress) != a {
			return nil, Reply{}, errors.New("the hub's register.pending carries an address that cannot be shown")
		}
	}
	return &f, Reply{}, nil
}

// errRegisterPageOrigin: a Hub authenticated by its key (not by a verified
// certificate) sent a Hub page address on another address than the one the
// Worker checked with that key.
var errRegisterPageOrigin = errors.New("the Hub sent a sign-in address that is not at the Hub address checked with the Hub's key")

// hubPagesOnCheckedAddress refuses the Hub page addresses of f (the page
// sign-in, the approval page) unless they are at the configured Hub address
// hubURL, when this connection's certificate was not verified (the Hub was
// authenticated by its key or by an invitation code, now or at an earlier
// dial): the host of those addresses comes from the outer connection, which
// nothing verified (owner decision of 2026-12-06).
func hubPagesOnCheckedAddress(hubURL string, tlsVerified bool, f proto.RegisterPending) error {
	if tlsVerified {
		return nil
	}
	addrs := []string{f.ApproveURL}
	if f.SignIn != nil && f.SignIn.Method == proto.SignInPage {
		addrs = append(addrs, f.SignIn.URL)
	}
	want := browserOrigin(hubURL)
	for _, a := range addrs {
		if a != "" && browserOrigin(a) != want {
			return fmt.Errorf("%w (%s, not %s); nothing was shown. Sign in through %s: set MINION_PUBLIC_URL on the Hub to that "+
				"address, or register with the address the Hub's pages use", errRegisterPageOrigin, hubLabel(a), hubLabel(hubURL),
				hubLabel(hubURL))
		}
	}
	return nil
}

// browserOrigin is the scheme and host of raw as a browser opens it (wss and
// ws are https and http, default ports dropped), or "" when raw is no URL.
func browserOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "wss":
		scheme = "https"
	case "ws":
		scheme = "http"
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if port != "" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return scheme + "://" + host
}

// pending acts on a register.pending: it writes the record, shows the view
// and, when the Hub offers several providers, sends the person's choice.
func (r *Registerer) pending(ctx context.Context, run *registerRun, c *registerConn, f proto.RegisterPending) error {
	if run.fromCode && f.State != proto.RegisterAwaitingApproval {
		return errNoCodeRequest
	}
	if !run.fromCode && run.rec != nil && run.rec.Basis == store.RegisterBasisCode && run.rec.RequestID != "" &&
		(f.State != proto.RegisterAwaitingApproval || f.RequestID != run.rec.RequestID) {
		// A converted pre-registration whose request ended while the
		// Worker was away: the Hub's answer by key is a new request, which
		// the trust of the old code does not cover.
		return r.ended(ctx, run, RegistrationStopped, errCodeRequestEnded)
	}
	if err := hubPagesOnCheckedAddress(r.cfg.HubURL, c.tlsVerified, f); err != nil {
		// A request that an invitation code bound to this Worker key (flow
		// 4.3) keeps waiting; only its approval address is not shown, as
		// in the code exchange.
		if f.State != proto.RegisterAwaitingApproval || run.rec == nil || run.rec.Basis != store.RegisterBasisCode {
			return err
		}
		r.log.Warn("the approval address of the pre-registration is not shown", "error", err.Error())
		f.ApproveURL = ""
	}
	nonce, _ := base64.RawURLEncoding.DecodeString(f.RequestNonce) // Check validated it
	rec := store.RegisterResume{
		HubURL: r.cfg.HubURL, RootPub: c.res.Pin.Pub, Serial: c.res.Ratchet.MaxSerial, CertSHA256: c.res.Ratchet.CertSHA256,
		Basis: c.basis, RequestID: f.RequestID, Nonce: nonce, State: f.State,
	}
	if run.rec == nil || run.fromCode || !sameRegisterResume(*run.rec, rec) {
		exp, clk := c.exp, r.cfg.WallMono
		live := func() bool { return !exp.Expired(clk) }
		var err error
		if run.fromCode {
			// The enrolment resume record turns into this one in one
			// transaction (flow 4.3 step 5).
			err = r.cfg.Enrollment.RegisterFromEnrollResumeIfLive(ctx, run.gen, run.enrollRec, rec, live)
		} else {
			err = r.cfg.Enrollment.SaveRegisterResumeIfLive(ctx, run.gen, run.rec, rec, live)
		}
		switch {
		case err == nil:
		case errors.Is(err, errGuardExpired):
			return errEnrollExpired
		case errors.Is(err, ErrEnrollmentChanged):
			return err
		case errors.Is(err, store.ErrNoEnrollResume):
			return errRegisterStateChanged
		default:
			return fmt.Errorf("%w: %w", errRegisterResumeWrite, err)
		}
		run.rec, run.fromCode = &rec, false
	}
	v := &RegistrationView{State: f.State, ProviderName: f.ProviderName, RequestExpiresAt: f.RequestExpiresAt}
	switch {
	case f.State == proto.RegisterAwaitingApproval:
		run.refused = ""
		v.Account, v.ApproveURL = f.Identity, f.ApproveURL
		v.ConfirmationCode, _ = identity.ConfirmCode(rec.RootPub, run.key.Public(), rec.Nonce)
		// The confirmation code is shown on the machine and in the owner's
		// status, never logged: a log may be exported to other readers.
		r.log.Info("registration: the request waits for approval on the Hub", "hub", hubLabel(r.cfg.HubURL), "account", v.Account,
			"approve_url", v.ApproveURL)
	case len(f.Providers) > 0 && r.cfg.PageChoice:
		// A Hub that does not leave the choice to its page: this Worker has
		// no screen to ask on.
		return errRegisterNoPageChoice
	case len(f.Providers) > 0:
		v.Providers, v.Refused = f.Providers, run.refused
		names := make([]string, 0, len(f.Providers))
		for _, p := range f.Providers {
			names = append(names, p.Name)
		}
		r.log.Info("registration: choose the identity provider to sign in with (minion worker status lists them)",
			"providers", strings.Join(names, ", "))
		id, err := r.status.ask(ctx, v)
		if err != nil {
			return err
		}
		return c.choose(id)
	default:
		s := f.SignIn
		v.Method, v.Refused = s.Method, run.refused
		show := s.URL
		if s.Method == proto.SignInDevice {
			v.Address, v.AddressComplete, v.SignInCode = s.VerificationURI, s.VerificationURIComplete, s.UserCode
			v.SignInExpiresAt = r.clk.Now().Add(time.Duration(s.ExpiresIn) * time.Second).UTC().Format(time.RFC3339)
			show = s.VerificationURI
			if s.VerificationURIComplete != "" {
				show = s.VerificationURIComplete
			}
		} else {
			v.Address = s.URL
		}
		if code, err := qr.Encode(show); err == nil {
			v.QR = code.Matrix()
		}
		r.log.Info("registration: sign in to register this Worker (minion worker status shows the address and the sign-in code)",
			"method", s.Method, "address", v.Address)
	}
	r.status.set(v)
	return nil
}

// sameRegisterResume reports whether two records say the same.
func sameRegisterResume(a, b store.RegisterResume) bool {
	return a.HubURL == b.HubURL && bytes.Equal(a.RootPub, b.RootPub) && a.Serial == b.Serial && bytes.Equal(a.CertSHA256, b.CertSHA256) &&
		a.Basis == b.Basis && a.RequestID == b.RequestID && bytes.Equal(a.Nonce, b.Nonce) && a.State == b.State
}

// recordView is the view of a record before the Hub answered: its state and,
// while it waits for approval, the confirmation code.
func (r *Registerer) recordView(run *registerRun) *RegistrationView {
	v := &RegistrationView{State: run.rec.State, Saved: true}
	if v.State == proto.RegisterAwaitingApproval {
		v.ConfirmationCode, _ = identity.ConfirmCode(run.rec.RootPub, run.key.Public(), run.rec.Nonce)
	}
	return v
}

// finish stores the enrollment (the pin of the Hub the registration
// authenticated, the hub_check of the record's basis, and what the welcome
// said) and reports success only after it is committed (AD-7). The commit is
// conditional on the generation of the run and runs under the enrollment
// lock; it deletes the record in the same transaction.
func (r *Registerer) finish(ctx context.Context, run *registerRun, out *registerOutcome) (Enrollment, error) {
	w := out.welcome
	if !validWorkerID(w.WorkerID) {
		return Enrollment{}, errors.New("the Hub's welcome names no valid Worker id")
	}
	check := out.basis
	if run.rec != nil {
		check = run.rec.Basis
	}
	if check == "" {
		check = store.HubCheckTLS
	}
	enr := Enrollment{
		Pin: out.pin, WorkerID: w.WorkerID, Name: w.Name, Owner: w.Owner, OwnerID: w.OwnerID, Kind: w.Kind, Policy: w.Policy,
		Ratchet: out.ratchet, HubURL: r.cfg.HubURL,
		HubCheck: check, HubCheckAnchor: string(fingerprintOfPub(out.pin.Pub)),
	}
	// The Hub admitted the Worker already: a commit must not fail because
	// the caller's context just ended. The wait for the lock is bounded.
	cctx := context.WithoutCancel(ctx)
	lctx, cancel := context.WithTimeout(cctx, commitLockWait)
	release, err := r.cfg.Enrollment.lockEnroll(lctx)
	cancel()
	if err != nil {
		return Enrollment{}, fmt.Errorf("store the enrollment: %w", err)
	}
	defer release()
	var live func() bool
	if out.expiry != nil {
		exp, clk := *out.expiry, r.cfg.WallMono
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
	if err := r.cfg.Enrollment.CommitIfLive(cctx, run.gen, enr, live, own); err != nil {
		switch {
		case errors.Is(err, errGuardExpired):
			r.log.Warn("the Hub certificate expired before the registration was committed; nothing was stored", "hub", hubLabel(r.cfg.HubURL))
			return Enrollment{}, errEnrollExpired
		case errors.Is(err, ErrEnrollmentChanged):
			return Enrollment{}, r.changed(cctx)
		}
		return Enrollment{}, fmt.Errorf("store the enrollment: %w", err)
	}
	r.log.Info("registered; the Hub approved this Worker", "hub", hubLabel(r.cfg.HubURL), "hub_fingerprint", hubFingerprint(enr.Pin),
		"hub_check", check, "worker_id", enr.WorkerID, "name", enr.Name, "owner", enr.Owner)
	return enr, nil
}

// ------------------------------------------------------------ the connection

// registerConn is one register connection after the handshake.
type registerConn struct {
	res *transport.WorkerResult
	exp transport.Expiry
	// basis is how this connection authenticated the root: the record's on
	// a reconnect, otherwise fingerprint or tls.
	basis string
	// tlsVerified: this dial verified the Hub's certificate for the
	// configured address (not the record's basis of an earlier dial).
	tlsVerified bool
	guard       *expiryGuard
	stopGuard   func()
	stopCtx     func() bool
}

// dial dials the Hub and runs the handshake in the mode register: against the
// root of the record, or at first contact only when the root can be
// authenticated (verified TLS to the configured host or the expected
// fingerprint).
func (r *Registerer) dial(ctx context.Context, run *registerRun) (*registerConn, error) {
	dialCtx, cancelDial := context.WithTimeout(ctx, DefaultDialTimeout)
	raw, df, err := transport.DialInfo(dialCtx, r.cfg.HubURL)
	dialErr := dialCtx.Err()
	cancelDial()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(dialErr, context.DeadlineExceeded) {
			return nil, fmt.Errorf("dial the hub: no answer within %s", DefaultDialTimeout)
		}
		return nil, fmt.Errorf("dial the hub: %w", err)
	}
	cfg := transport.WorkerConfig{
		Key: run.key, Name: r.cfg.Name, Features: registerFeatures(r.cfg.PageChoice), Protocols: r.cfg.Protocols, Mode: transport.ModeRegister,
		ExpectHub: r.cfg.ExpectHub, Clock: r.cfg.WallMono, Timeout: handshakeTimeout,
		BeforeSigWorker: func(a transport.HubAuth) error {
			if a.Expiry.Expired(r.cfg.WallMono) {
				return errEnrollExpired
			}
			return incumbentRefusal(r.cfg.Incumbent, a)
		},
	}
	if r.cfg.Facts != nil {
		cfg.Facts = r.cfg.Facts()
	}
	basis := store.RegisterBasisTLS
	switch {
	case run.rec != nil:
		cfg.Ratchet = transport.Ratchet{Root: run.rec.RootPub, MaxSerial: run.rec.Serial, CertSHA256: run.rec.CertSHA256}
		basis = run.rec.Basis
	case !r.cfg.ExpectHub.IsZero():
		basis = store.RegisterBasisFingerprint
	case r.cfg.directVerified(df):
		cfg.DirectVerified = true
	default:
		_ = raw.Close()
		r.log.Warn("registration refused: the Hub's certificate cannot be verified from here and no Hub fingerprint was given; "+
			"nothing was sent", "hub", hubLabel(r.cfg.HubURL), "tls", df.TLSVersion, "proxy", df.Proxy, "redirected", df.Redirected)
		return nil, ErrRegisterHubUnverified
	}
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	res, err := transport.WorkerHandshake(raw, cfg)
	if err != nil {
		stop()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	stop()
	c := &registerConn{res: res, exp: res.Expiry, basis: basis, tlsVerified: r.cfg.directVerified(df)}
	c.stopCtx = context.AfterFunc(ctx, func() { _ = res.Channel.Close() })
	// The channel is closed at the end of the certificate; the next
	// connection gets a fresh one.
	c.guard, c.stopGuard = enrollGuard(&c.exp, r.cfg.WallMono, func() { _ = res.Channel.Close() })
	return c, nil
}

// registerFeatures are the features of the hello of a registration.
func registerFeatures(pageChoice bool) []string {
	if pageChoice {
		return []string{proto.FeatureRegister, proto.FeatureRegisterPageChoice}
	}
	return []string{proto.FeatureRegister}
}

// next reads the next frame of the Hub. The Hub holds the connection while
// the request waits, so there is no deadline.
func (c *registerConn) next() (json.RawMessage, error) {
	body, err := proto.ReadFrame(c.res.Channel, proto.StreamFrameLimit)
	if err != nil {
		return nil, fmt.Errorf("read the hub's answer: %w", err)
	}
	return body, nil
}

// choose sends the person's choice of a provider.
func (c *registerConn) choose(providerID string) error {
	_ = c.res.Channel.SetWriteDeadline(time.Now().Add(controlTimeout))
	defer func() { _ = c.res.Channel.SetWriteDeadline(time.Time{}) }()
	if err := proto.WriteFrame(c.res.Channel, proto.StreamFrameLimit, proto.RegisterChoose{
		Type: proto.TypeRegisterChoose, ProviderID: providerID,
	}); err != nil {
		return fmt.Errorf("send the choice of the identity provider: %w", err)
	}
	return nil
}

func (c *registerConn) close() {
	c.stopGuard()
	c.stopCtx()
	_ = c.res.Channel.Close()
}
