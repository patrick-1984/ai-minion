package workers

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/ratelimit"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// Worker self-registration (epic E2, flow 4.2): the registrations service.
// The handler of the handshake mode register is in register.go.
//
// A registration request lives in two places. Until somebody signed in for
// it, it is in Hub memory only (awaiting_login): it is never listed or
// written to the database, the only audit event it can cause is a refused
// sign-in, and it holds a slot of the pending limits (in total and per client
// network) for at most [RegistrationLoginTTL] per sign-in method. The Hub runs the provider's device sign-in for it; when
// device login is not available it changes to the sign-in on the Hub page,
// which files the request with [Registrations.SignedIn]. A sign-in with a
// verified e-mail address in an allowed domain (the check is the sign-in
// port's) is filed in one transaction that writes the request as
// awaiting_approval with its identity and deadline and checks the limit per
// identity (store.Store.InsertRegistrationRequest). From then on the request
// is a database row: approve, reject and expiry are conditional changes of
// its state, and the sweep closes the requests whose deadline passed. A
// Worker key has at most one open request.
//
// The pre-registration (epic E3, flow 4.3) files a request before its
// machine exists: a person signs in in the browser, and [Registrations.PreRegister]
// stores a request that waits for its device together with an invitation
// code linked to it. The code exchange of the machine moves the request to
// the Worker key (enroll.go); from then on it is a request like any other.

// RegistrationLoginTTL is how long a registration request waits in memory for
// a sign-in, per sign-in method: a request that changes to the Hub page gets
// it anew. A rejected request is the answer to its Worker key for as long
// after the decision; later the key may file a new request with a new
// sign-in.
const RegistrationLoginTTL = 15 * time.Minute

// Audit actions of the registration requests.
const (
	// AuditRegistrationRequest: a request was filed after a sign-in.
	AuditRegistrationRequest = "registration.request"
	// AuditRegistrationApprove: a request was approved.
	AuditRegistrationApprove = "registration.approve"
	// AuditRegistrationReject: a request was rejected.
	AuditRegistrationReject = "registration.reject"
	// AuditRegistrationExpire: a request waited past its deadline.
	AuditRegistrationExpire = "registration.expire"
	// AuditRegistrationSignInRefused: a sign-in may not register a Worker;
	// the detail names the reason.
	AuditRegistrationSignInRefused = "registration.signin_refused"
)

// ErrSignInUnavailable is returned by the sign-in port when the provider's
// device sign-in cannot be used for this attempt: the Hub page is used instead
// (Q6).
var ErrSignInUnavailable = errors.New("workers: device sign-in is not available")

// ErrRegistrationNotWaiting is returned by [Registrations.SignedIn] and
// [Registrations.SignInRefused] when no registration request waits for a
// sign-in on the Hub page under the id.
var ErrRegistrationNotWaiting = errors.New("workers: no registration request waits for this sign-in")

// SignInRefusedError is a sign-in that may not register a Worker. It is about
// the person, so the sign-in method does not change. Reason is one of
// proto.SignInRefusedDomain, proto.SignInRefusedEmailUnverified and
// proto.SignInRefusedAtProvider.
type SignInRefusedError struct {
	Reason string
}

// Error implements error.
func (e *SignInRefusedError) Error() string {
	return "workers: the sign-in may not register a Worker: " + e.Reason
}

// SignInIdentity is who signed in for a registration request: an OIDC
// identity whose verified e-mail address is in a domain that may register
// Workers, or a local Hub account (P20).
type SignInIdentity struct {
	ProviderID, Issuer, Subject, Email string
	LocalUserID                        string
	// Recheck, when not nil, checks the provider and its domains again once
	// the filing holds the write lock; a [*SignInRefusedError] refuses the
	// sign-in, any other error fails the filing.
	Recheck func(context.Context) error
}

// DeviceSignIn is a started device sign-in at an identity provider. The
// address and the sign-in code are what the machine shows; the device code
// stays with the port.
type DeviceSignIn struct {
	VerificationURI string
	// VerificationURIComplete is the address with the sign-in code in it, or
	// "" when the provider sent none.
	VerificationURIComplete string
	UserCode                string
	// Expiry is when the sign-in code expires.
	Expiry time.Time
	// Await waits until the person signed in, refused or the sign-in code
	// expired, and returns the identity checked against the provider's list
	// of domains that may register Workers. It returns a
	// [*SignInRefusedError] for a refusal and the error of ctx when ctx
	// ended; any other error means that the device sign-in failed and the Hub
	// page is used.
	Await func(ctx context.Context) (SignInIdentity, error)
}

// SignInProviders are the identity providers of a registration.
type SignInProviders struct {
	// Registering are the enabled OIDC providers through which a Worker may
	// register: those with at least one registration domain.
	Registering []proto.RegisterProvider
	// OIDC is true when the Hub has an enabled OIDC provider at all; only a
	// Hub without one registers with local accounts (P20).
	OIDC bool
}

// RegistrationSignIn is the port of the identity providers that the Hub module
// implements over the OIDC sign-in.
type RegistrationSignIn interface {
	Providers(ctx context.Context) (SignInProviders, error)
	// StartDevice starts the device sign-in at the provider. An error means
	// that the device sign-in cannot be used for this attempt.
	StartDevice(ctx context.Context, providerID string) (*DeviceSignIn, error)
}

// RegistrationStore is the part of the database the registrations use;
// *store.Store implements it.
type RegistrationStore interface {
	Repository
	InsertRegistrationRequest(ctx context.Context, p store.InsertRegistrationParams) error
	RegistrationRequestByID(ctx context.Context, id string) (store.RegistrationRequestRow, error)
	RegistrationRequestByKey(ctx context.Context, pub []byte) (store.RegistrationRequestRow, error)
	ListRegistrationRequests(ctx context.Context, state string) ([]store.RegistrationRequestRow, error)
	ExpireRegistrationRequests(ctx context.Context, nowMS int64, audit func(store.RegistrationRequestRow) *store.AuditRow) ([]store.RegistrationRequestRow, error)
	RegistrationLinkedUser(ctx context.Context, r store.RegistrationRequestRow) (string, error)
	ApproveRegistrationRequest(ctx context.Context, p store.ApproveRegistrationParams) (store.ApproveRegistrationResult, error)
	RejectRegistrationRequest(ctx context.Context, p store.RejectRegistrationParams) error
}

var _ RegistrationStore = (*store.Store)(nil)

// RegistrationOptions configures [Service.EnableRegistration]. SignIn is
// required; the zero value of every other field is usable.
type RegistrationOptions struct {
	// Store holds the requests; the default is the Service's store.
	Store RegistrationStore
	// SignIn is the port of the identity providers.
	SignIn RegistrationSignIn
	// Settings returns the Hub settings of self-registration; nil means the
	// defaults.
	Settings func(ctx context.Context) (config.HubRegistration, error)
	// BaseURL returns the Hub's address for the request of a connection: the
	// registration page of a request is this address plus
	// [RegisterPagePath]. The default is the scheme and the host of the
	// request.
	BaseURL func(r *http.Request) string
	// Limiter applies the register policy by client address; the default is
	// the Service's limiter.
	Limiter Limiter
	// Auditor records the requests; the default is the Service's.
	Auditor Auditor
	// Clock is the time source; the default is time.Now.
	Clock func() time.Time
	// MaxPending bounds the requests in memory, and MaxPendingPerIP those of
	// one client network; the defaults are those of the retired pairing codes.
	MaxPending      int
	MaxPendingPerIP int
	// SweepInterval is how often the requests are expired; the default is
	// that of the retired pairing codes.
	SweepInterval time.Duration
	// Changed is called after the requests that wait for approval changed:
	// a request was filed, approved, rejected or expired. The Hub module
	// publishes the event registration_request with it (H28); nil calls
	// nothing.
	Changed func()
	Logger  *slog.Logger
}

// Registrations is the Hub side of Worker self-registration (epic E2): the
// requests in memory, the filing of a sign-in, the open requests, their
// expiry, and the handler of the handshake mode register. Safe for concurrent
// use.
type Registrations struct {
	store    RegistrationStore
	signIn   RegistrationSignIn
	settings func(ctx context.Context) (config.HubRegistration, error)
	baseURL  func(r *http.Request) string
	limiter  Limiter
	auditor  Auditor
	ident    *Identity
	now      func() time.Time
	changed  func()
	log      *slog.Logger

	maxPending int
	maxPerIP   int
	sweepEvery time.Duration

	// ctx ends with Close: the device sign-ins run under it.
	ctx    context.Context
	cancel context.CancelFunc
	tasks  sync.WaitGroup

	mu sync.Mutex
	// live are the requests in memory by Worker key (hex), byID the same by
	// request id; perIP counts them per client network.
	live  map[string]*regLogin
	byID  map[string]*regLogin
	perIP map[string]int
	// waiters is the connection of each Worker key that waits (hex key).
	waiters map[string]*regWaiter
	closed  bool

	stop    chan struct{}
	stopped sync.WaitGroup
	started bool
}

// regLogin is a registration request in memory: nobody has signed in for it
// yet.
type regLogin struct {
	id    string
	nonce []byte
	pub   []byte
	key   string // hex of pub
	// name, os and arch are what the Worker announced; addr is its client
	// address and ipKey its client network.
	name, os, arch, addr, ipKey string
	// root is the Hub root of the handshake that made the request; current
	// reports whether that root is still the Hub's.
	root    []byte
	current func() bool

	// Guarded by Registrations.mu.
	deadline   time.Time
	providerID string
	// local: the person signs in with a local Hub account (P20), on the
	// page, without a provider.
	local  bool
	method string // "" until a sign-in started, then store.RegistrationSignInDevice or Page
	device *DeviceSignIn
	// starting and filing keep a second device start or filing out.
	starting, filing bool
	// cancel ends the running device sign-in.
	cancel context.CancelFunc
	// choices are the providers the person chooses from on the Hub page,
	// for a Worker that leaves the choice to the page
	// (proto.FeatureRegisterPageChoice).
	choices []proto.RegisterProvider
	// refusal is a refused sign-in that the machine has not been told yet.
	refusal *proto.Error
	ended   bool
	// filed: the request was written as awaiting_approval (or the key has
	// an open request); endErr is why it ended otherwise.
	filed  bool
	endErr *proto.Error
}

// regWaiter is the connection of a Worker key that waits.
type regWaiter struct {
	wake    chan struct{} // capacity 1
	current func() bool
	end     func()
}

// RegisterPagePath returns the path of the registration page of a request,
// where the person signs in when device login is not available and where a
// Hub user may approve their own request.
func RegisterPagePath(requestID string) string { return "/register/" + requestID }

// EnableRegistration turns on the register mode of the connect endpoint: it
// builds the registrations service from the options (the store, limiter and
// auditor of the Service by default), registers it as the handler of the
// mode and starts its sweep, which [Service.Close] stops. Without it the Hub
// refuses the mode. It can be called once.
func (s *Service) EnableRegistration(o RegistrationOptions) (*Registrations, error) {
	if o.SignIn == nil {
		return nil, errors.New("workers: self-registration needs the sign-in port")
	}
	if o.Store == nil {
		rs, ok := s.store.(RegistrationStore)
		if !ok {
			return nil, errors.New("workers: the store has no registration requests")
		}
		o.Store = rs
	}
	if o.Limiter == nil {
		o.Limiter = s.limiter
	}
	if o.Auditor == nil {
		o.Auditor = s.handler.cfg.Auditor
	}
	if o.Logger == nil {
		o.Logger = s.handler.log
	}
	r := newRegistrations(o, s.identity)
	s.mu.Lock()
	if s.registrations != nil {
		s.mu.Unlock()
		return nil, errors.New("workers: self-registration is already enabled")
	}
	s.registrations = r
	s.mu.Unlock()
	// The limits are in place before the mode is served.
	s.handler.setRegistrations(r)
	if err := s.handler.Handle(transport.ModeRegister, r); err != nil {
		return nil, err
	}
	r.Start()
	return r, nil
}

// Registrations returns the registrations service, or nil before
// [Service.EnableRegistration].
func (s *Service) Registrations() *Registrations {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.registrations
}

// The defaults of the limits of the requests in memory.
const (
	defaultMaxPending      = 1024
	defaultMaxPendingPerIP = 16
	defaultSweepInterval   = 10 * time.Second
)

func newRegistrations(o RegistrationOptions, ident *Identity) *Registrations {
	r := &Registrations{
		store: o.Store, signIn: o.SignIn, settings: o.Settings, baseURL: o.BaseURL, limiter: o.Limiter, auditor: o.Auditor,
		ident: ident, now: o.Clock, changed: o.Changed, log: o.Logger, maxPending: o.MaxPending, maxPerIP: o.MaxPendingPerIP, sweepEvery: o.SweepInterval,
		live: map[string]*regLogin{}, byID: map[string]*regLogin{}, perIP: map[string]int{}, waiters: map[string]*regWaiter{},
		stop: make(chan struct{}),
	}
	r.ctx, r.cancel = context.WithCancel(context.Background())
	if r.now == nil {
		r.now = time.Now
	}
	if r.log == nil {
		r.log = slog.Default()
	}
	if r.baseURL == nil {
		r.baseURL = requestBaseURL
	}
	if r.maxPending <= 0 {
		r.maxPending = defaultMaxPending
	}
	if r.maxPerIP <= 0 {
		r.maxPerIP = defaultMaxPendingPerIP
	}
	if r.sweepEvery <= 0 {
		r.sweepEvery = defaultSweepInterval
	}
	return r
}

// requestBaseURL is the scheme and the host of the request.
func requestBaseURL(r *http.Request) string {
	if r == nil {
		return ""
	}
	if r.TLS != nil {
		return "https://" + r.Host
	}
	return "http://" + r.Host
}

// hubSettings returns the Hub settings of self-registration.
func (s *Registrations) hubSettings(ctx context.Context) (config.HubRegistration, error) {
	if s.settings == nil {
		return config.HubRegistration{PendingDays: config.DefaultRegistrationPendingDays,
			MaxOpenPerIdentity: config.DefaultRegistrationMaxOpenPerIdentity}, nil
	}
	return s.settings(ctx)
}

// Requests returns the requests that wait for approval, oldest first: those
// whose deadline has not passed, made under the current Hub root. Who may see
// which request, and its confirmation code, is the caller's decision (D4,
// D5).
func (s *Registrations) Requests(ctx context.Context) ([]store.RegistrationRequestRow, error) {
	rows, err := s.store.ListRegistrationRequests(ctx, store.RegistrationAwaitingApproval)
	if err != nil {
		return nil, err
	}
	root := string(fingerprintOfPub(s.ident.Public()))
	nowMS := store.UnixMS(s.now())
	out := rows[:0]
	for _, r := range rows {
		if r.Open(nowMS) && root != "" && r.RootID == root {
			out = append(out, r)
		}
	}
	return out, nil
}

// SignedIn files the request with the id that waits for a sign-in on the Hub
// page: the person signed in there as who (H9; a local Hub account, P20). It
// returns [ErrRegistrationNotWaiting] when no request waits for a page sign-in
// under the id, and a *proto.Error the page can show for a request that could
// not be filed: too_many_open_requests (the request keeps waiting for
// another sign-in) or registration_expired.
func (s *Registrations) SignedIn(ctx context.Context, requestID string, who SignInIdentity) error {
	e := s.pageLogin(requestID)
	if e == nil {
		return ErrRegistrationNotWaiting
	}
	if perr := s.file(ctx, e, nil, who, store.RegistrationSignInPage); perr != nil {
		return perr
	}
	return nil
}

// SignInRefused tells the machine of the request with the id that waits for
// a sign-in on the Hub page why the sign-in there may not register it; the
// request keeps waiting for another sign-in. It returns
// [ErrRegistrationNotWaiting] when no such request waits.
func (s *Registrations) SignInRefused(ctx context.Context, requestID, reason string) error {
	e := s.pageLogin(requestID)
	if e == nil {
		return ErrRegistrationNotWaiting
	}
	s.refused(ctx, e, nil, reason)
	return nil
}

// PageSignIn reports how the person signs in on the Hub page for the request
// with the id (H9, W5): through the OIDC provider with providerID, or with a
// local Hub account (local, P20). ok is false when no request waits for a
// sign-in on the Hub page under the id. It tells nothing else about the
// request: the registration page shows nothing about the client before the
// sign-in.
func (s *Registrations) PageSignIn(id string) (providerID string, local, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.byID[id]
	if e == nil || e.ended || e.method != store.RegistrationSignInPage || (!e.local && e.providerID == "") ||
		!s.now().Before(e.deadline) {
		return "", false, false
	}
	return e.providerID, e.local, true
}

// PageProviders returns the providers to choose from on the Hub page for the
// request with the id, when its Worker left the choice to the page (several
// providers, proto.FeatureRegisterPageChoice). Empty otherwise.
func (s *Registrations) PageProviders(id string) []proto.RegisterProvider {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.byID[id]
	if e == nil || e.ended || e.filed || e.method != store.RegistrationSignInPage || e.providerID != "" ||
		!s.now().Before(e.deadline) {
		return nil
	}
	return slices.Clone(e.choices)
}

// pageLogin returns the request in memory with the id that waits for a
// sign-in on the Hub page, or nil. A request whose time for the sign-in is
// over waits for none, also before the sweep ended it.
func (s *Registrations) pageLogin(id string) *regLogin {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.byID[id]
	if e == nil || e.ended || e.method != store.RegistrationSignInPage || !s.now().Before(e.deadline) {
		return nil
	}
	return e
}

// newLogin makes the request in memory of a Worker key that has none, or
// returns the one it has. It refuses with registration_disabled when no
// provider has a registration domain (and local accounts do not apply), and
// with rate_limited when the pending limits are reached.
func (s *Registrations) newLogin(ctx context.Context, c *Conn, key string, current func() bool) (*regLogin, *proto.Error) {
	s.mu.Lock()
	e := s.live[key]
	s.mu.Unlock()
	if e != nil {
		return e, nil
	}
	provs, err := s.signIn.Providers(ctx)
	if err != nil {
		s.log.Error("registration: read the identity providers", "error", err.Error())
		return nil, proto.NewError(proto.CodeInternal, "")
	}
	set, err := s.hubSettings(ctx)
	if err != nil {
		s.log.Error("registration: read the settings", "error", err.Error())
		return nil, proto.NewError(proto.CodeInternal, "")
	}
	local := len(provs.Registering) == 0 && !provs.OIDC && set.LocalAccounts
	if len(provs.Registering) == 0 && !local {
		return nil, proto.NewError(proto.CodeRegistrationDisabled, "Self-registration is not enabled on this Hub. Ask for an invitation code.")
	}
	nonce := make([]byte, store.RegistrationNonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, proto.NewError(proto.CodeInternal, "")
	}
	facts := CleanFacts(c.Worker().WorkerFacts)
	root := bytes.Clone(c.snap.RootPub)
	if s.ident != nil {
		// The request lives as long as the Hub root of its handshake: a
		// certificate reissue keeps the root and ends nothing, a root
		// rotation ends it (flow 4.6). The connection itself keeps the
		// generation fence of its handshake (regConn.current).
		current = func() bool { return bytes.Equal(s.ident.Public(), root) }
	}
	e = &regLogin{
		id: store.NewID(), nonce: nonce, pub: bytes.Clone(c.WorkerPub()), key: key,
		name: cleanWorkerName(c.Worker().Name), os: facts.OS, arch: facts.Arch, addr: addrText(c.ClientIP()),
		ipKey: ratelimit.IPKey(c.ClientIP()), root: root, current: current,
		deadline: s.now().Add(RegistrationLoginTTL), local: local,
	}
	switch {
	case local:
		e.method = store.RegistrationSignInPage
	case len(provs.Registering) == 1:
		e.providerID = provs.Registering[0].ID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.closed:
		return nil, proto.NewError(proto.CodeWorkerOffline, "the Hub is shutting down")
	case s.live[key] != nil:
		return s.live[key], nil
	case len(s.live) >= s.maxPending || s.perIP[e.ipKey] >= s.maxPerIP:
		return nil, errTooManyRegistering()
	}
	s.live[key], s.byID[e.id] = e, e
	s.perIP[e.ipKey]++
	return e, nil
}

func errTooManyRegistering() *proto.Error {
	return proto.NewError(proto.CodeRateLimited, "too many Workers are waiting to register; retry later")
}

// startSignIn starts the device sign-in of e when it uses the device method
// and none runs. When the device sign-in cannot be used, e changes to the Hub
// page. ctx is the connection's: a Worker that leaves ends the start, and
// nothing changes.
func (s *Registrations) startSignIn(ctx context.Context, e *regLogin) {
	s.mu.Lock()
	if e.ended || e.filed || e.starting || e.method == store.RegistrationSignInPage || e.device != nil || e.refusal != nil {
		s.mu.Unlock()
		return
	}
	e.starting = true
	provider := e.providerID
	s.mu.Unlock()

	d, err := s.signIn.StartDevice(ctx, provider)
	if err == nil && !usableDevice(e, d) {
		err = ErrSignInUnavailable
	}
	// The change to the Hub page is logged after the lock is released: a
	// log output that stalls must not hold the registrations.
	var toPage error
	defer func() {
		if toPage != nil {
			s.log.Info("registration: device sign-in not available; the Hub page is used", "request_id", e.id, "error", toPage.Error())
		}
	}()
	s.mu.Lock()
	defer s.mu.Unlock()
	e.starting = false
	// The connection that shows e now may be another one than the one that
	// started the sign-in (a reconnect while the provider answered): it is
	// woken whatever the outcome, so that it shows the sign-in or starts it
	// again.
	defer s.wakeLocked(e.key)
	switch {
	case e.ended || e.filed:
	case err != nil && ctx.Err() != nil:
	case err != nil:
		toPage = err
		s.toPageLocked(e)
	default:
		e.method, e.device = store.RegistrationSignInDevice, d
		dctx, cancel := context.WithDeadline(s.ctx, e.deadline)
		e.cancel = cancel
		s.tasks.Add(1)
		go s.awaitDevice(dctx, cancel, e, d, provider)
	}
}

// usableDevice reports whether the machine can show the device sign-in: an
// address it may open and a sign-in code.
func usableDevice(e *regLogin, d *DeviceSignIn) bool {
	if d == nil || d.Await == nil {
		return false
	}
	f := deviceFrame(e, d, time.Now())
	return f.Check() == nil
}

// awaitDevice waits for the device sign-in of e at the provider and acts on
// its outcome.
func (s *Registrations) awaitDevice(ctx context.Context, cancel context.CancelFunc, e *regLogin, d *DeviceSignIn, provider string) {
	defer s.tasks.Done()
	defer cancel()
	who, err := d.Await(ctx)
	var refused *SignInRefusedError
	switch {
	case err == nil:
		who.ProviderID, who.LocalUserID = provider, ""
		_ = s.file(s.ctx, e, d, who, store.RegistrationSignInDevice)
	case errors.As(err, &refused):
		s.refused(s.ctx, e, d, refused.Reason)
	case ctx.Err() != nil:
		// The request ended, or its time for the device sign-in is over: a
		// device sign-in that still waits then changes to the Hub page, as
		// the sweep does when it comes first.
		s.mu.Lock()
		toPage := s.deviceTimedOutLocked(e, d)
		if toPage {
			s.toPageLocked(e)
		}
		s.mu.Unlock()
		if toPage {
			s.log.Info("registration: the time for the device sign-in is over; the Hub page is used", "request_id", e.id)
		}
	default:
		s.log.Info("registration: the device sign-in failed; the Hub page is used", "request_id", e.id, "error", err.Error())
		s.mu.Lock()
		if !e.ended && e.device == d {
			s.toPageLocked(e)
		}
		s.mu.Unlock()
	}
}

// deviceTimedOutLocked reports whether the device sign-in d of e still waits
// while the time for it is over; e then changes to the Hub page (Q6), with a
// time of its own, instead of ending. Under s.mu.
func (s *Registrations) deviceTimedOutLocked(e *regLogin, d *DeviceSignIn) bool {
	return !e.ended && !e.filed && !e.filing && d != nil && e.device == d && e.method == store.RegistrationSignInDevice &&
		e.current() && !s.now().Before(e.deadline)
}

// toPageLocked changes e to the sign-in on the Hub page, which gets its time
// anew, and wakes its connection. Under s.mu.
func (s *Registrations) toPageLocked(e *regLogin) {
	e.method, e.device = store.RegistrationSignInPage, nil
	e.deadline = s.now().Add(RegistrationLoginTTL)
	s.wakeLocked(e.key)
}

// refused records a refused sign-in of e: the machine is told the reason, and
// the request keeps waiting for another sign-in with the same method. d is
// the device sign-in that was refused (nil for the Hub page): a refusal of a
// device sign-in that is no longer the active one (the request changed to
// the Hub page meanwhile) changes nothing. A refusal of the active device
// sign-in that arrives after its time is over changes the request to the Hub
// page, as the sweep does, instead of keeping it on the device method.
func (s *Registrations) refused(ctx context.Context, e *regLogin, d *DeviceSignIn, reason string) {
	stale := func() bool { return d != nil && !activeDeviceLocked(e, d) }
	s.mu.Lock()
	late := s.lateRefusalLocked(e, d)
	gone := late || stale()
	s.mu.Unlock()
	if late {
		s.log.Info("registration: the time for the device sign-in is over; the Hub page is used", "request_id", e.id)
	}
	if gone {
		return
	}
	s.record(ctx, audit.Event{
		Actor: "worker:" + string(fingerprintOfPub(e.pub)), Action: AuditRegistrationSignInRefused, Target: e.id, Outcome: "refused",
		Detail: "reason=" + reason,
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.ended || e.filed || stale() || s.lateRefusalLocked(e, d) {
		return
	}
	e.device, e.refusal = nil, errSignInRefused(reason)
	s.wakeLocked(e.key)
}

// lateRefusalLocked changes e to the Hub page when d is its active device
// sign-in and the time for it is over, and reports whether it did. Under
// s.mu.
func (s *Registrations) lateRefusalLocked(e *regLogin, d *DeviceSignIn) bool {
	if !s.deviceTimedOutLocked(e, d) {
		return false
	}
	if e.cancel != nil {
		e.cancel()
	}
	s.toPageLocked(e)
	return true
}

// activeDeviceLocked reports whether d is the device sign-in e uses now: a
// result of another one (an earlier attempt, or one the request left for
// the Hub page) is stale. Under s.mu.
func activeDeviceLocked(e *regLogin, d *DeviceSignIn) bool {
	return e.method == store.RegistrationSignInDevice && e.device == d
}

func errSignInRefused(reason string) *proto.Error {
	e := proto.NewError(proto.CodeSignInRefused, "the sign-in may not register a Worker: "+reason)
	e.Details, _ = json.Marshal(map[string]string{"reason": reason})
	return e
}

// file writes e as a request that waits for approval, filed by who with the
// sign-in method: one transaction that checks the root of the request and
// the limit per identity. d is the device sign-in that signed in (nil for
// the Hub page); a stale one (see [activeDeviceLocked]) files nothing. A
// device sign-in whose time ended before it was filed changes the request to
// the Hub page, as the sweep does, instead of ending it. The connection of e
// is woken in every case. It returns nil when the request was filed.
func (s *Registrations) file(ctx context.Context, e *regLogin, d *DeviceSignIn, who SignInIdentity, method string) *proto.Error {
	s.mu.Lock()
	if e.ended || e.filed || e.filing || (d != nil && !activeDeviceLocked(e, d)) {
		s.mu.Unlock()
		return errRegistrationExpired()
	}
	if !s.now().Before(e.deadline) {
		// The time for this sign-in is over: the request is not filed,
		// also when the sweep has not ended it yet.
		s.lateLocked(e, d)
		s.mu.Unlock()
		return errRegistrationExpired()
	}
	e.filing = true
	deadline := e.deadline
	s.mu.Unlock()
	perr, refusal, late := s.insert(ctx, e, who, method, deadline)
	if refusal != "" {
		s.mu.Lock()
		e.filing = false
		s.mu.Unlock()
		s.refused(ctx, e, d, refusal)
		return perr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e.filing = false
	switch {
	case late:
		s.lateLocked(e, d)
	case perr == nil:
		e.filed = true
		s.removeLocked(e)
		s.wakeLocked(e.key)
	case perr.Code == proto.CodeTooManyOpenRequests:
		if !e.ended {
			e.device, e.refusal = nil, perr
			s.wakeLocked(e.key)
		}
	default:
		s.endLocked(e, perr)
	}
	return perr
}

// lateLocked ends e, whose sign-in came after its time; the still active
// device sign-in d changes to the Hub page instead. Under s.mu.
func (s *Registrations) lateLocked(e *regLogin, d *DeviceSignIn) {
	if s.deviceTimedOutLocked(e, d) {
		if e.cancel != nil {
			e.cancel()
		}
		s.toPageLocked(e)
		return
	}
	s.endLocked(e, errRegistrationExpired())
}

// errSignInLate refuses the filing of a sign-in whose time ended while the
// filing waited (for the settings or the write lock).
var errSignInLate = errors.New("the time for the sign-in ended before the request was filed")

// insert runs the filing transaction of e; the sign-in must end before
// deadline, also when the transaction waited for the write lock, and the
// provider must still allow the sign-in to register then (who.Recheck).
// refusal is the reason when the recheck refused the sign-in; the request
// then keeps waiting for another sign-in. late reports that the deadline
// passed before the request was filed.
func (s *Registrations) insert(ctx context.Context, e *regLogin, who SignInIdentity, method string, deadline time.Time) (perr *proto.Error, refusal string, late bool) {
	if !e.current() {
		return errRegistrationExpired(), "", false
	}
	set, err := s.hubSettings(ctx)
	if err != nil {
		s.log.Error("registration: read the settings", "error", err.Error())
		return proto.NewError(proto.CodeInternal, ""), "", false
	}
	if who.LocalUserID != "" {
		// A local Hub account registers only while the Hub allows it now
		// (P20): registration_local_accounts on and no OIDC provider.
		provs, err := s.signIn.Providers(ctx)
		if err != nil {
			s.log.Error("registration: read the identity providers", "error", err.Error())
			return proto.NewError(proto.CodeInternal, ""), "", false
		}
		if !set.LocalAccounts || provs.OIDC {
			return proto.NewError(proto.CodeRegistrationDisabled, "Self-registration is not enabled on this Hub. Ask for an invitation code."), "", false
		}
	}
	now := store.UnixMS(s.now())
	row := store.RegistrationRequestRow{
		ID: e.id, WorkerPub: e.pub, Name: e.name, OS: e.os, Arch: e.arch, SourceAddr: e.addr,
		RootID: string(fingerprintOfPub(e.root)), Nonce: e.nonce, LocalUserID: who.LocalUserID,
		Origin: store.RegistrationOriginClient, SignInMethod: method, State: store.RegistrationAwaitingApproval,
		CreatedAt: now, ExpiresAt: set.PendingDeadline(now),
	}
	detail := "method=" + method
	if who.LocalUserID == "" {
		row.ProviderID, row.Issuer, row.Subject, row.Email = who.ProviderID, who.Issuer, who.Subject, who.Email
		detail += " provider=" + who.ProviderID
	}
	err = s.store.InsertRegistrationRequest(ctx, store.InsertRegistrationParams{
		Row: row, MaxOpenPerIdentity: set.MaxOpenPerIdentity,
		Audit: &store.AuditRow{ID: store.NewID(), TS: now, Actor: "worker:" + string(fingerprintOfPub(e.pub)),
			Action: AuditRegistrationRequest, Target: e.id, Outcome: store.RegistrationAwaitingApproval, Detail: detail},
		ExpireAudit: expireAudit(now),
		Admit: func() error {
			switch {
			case !s.now().Before(deadline):
				return errSignInLate
			case who.Recheck != nil:
				return who.Recheck(ctx)
			}
			return nil
		},
	})
	var refused *SignInRefusedError
	switch {
	case err == nil:
		s.log.Info("registration request filed; it waits for approval", "request_id", e.id, "name", e.name, "method", method,
			"client_ip", e.addr)
		s.notify()
		return nil, "", false
	case errors.As(err, &refused):
		return errSignInRefused(refused.Reason), refused.Reason, false
	case errors.Is(err, store.ErrRegistrationIdentityLimit):
		return proto.NewError(proto.CodeTooManyOpenRequests, "this account already has the most registration requests that may wait for approval"), "", false
	case errors.Is(err, errSignInLate):
		return errRegistrationExpired(), "", true
	case errors.Is(err, store.ErrRootChanged):
		return errRegistrationExpired(), "", false
	case errors.Is(err, store.ErrRegistrationKeyOpen):
		// The key has an open request already: its connection waits for it.
		return nil, "", false
	}
	s.log.Error("registration: file the request", "request_id", e.id, "error", err.Error())
	return proto.NewError(proto.CodeInternal, ""), "", false
}

// PreRegistered is a pre-registration that waits for its machine (flow 4.3).
type PreRegistered struct {
	// RequestID names the registration request.
	RequestID string
	// Code is the invitation code linked to the request, shown once.
	Code identity.PairingCode
	// ExpiresAt is when the code expires, and the request with it unless a
	// machine used the code.
	ExpiresAt time.Time
}

// PreRegister files a pre-registration (epic E3, flow 4.3, H15) for who, a
// person who signed in at an OIDC provider with a verified e-mail address in
// a domain that may register Workers through it (the caller's check). One
// transaction stores a registration request that waits for its device, tied
// to the identity and counted against its limit of open requests
// (too_many_open_requests), and an invitation code linked to it: for one
// machine, private, valid for [DefaultCodeValidity], never approved at once
// and without a Hub user as its creator. name, when not empty, is the name of
// the machine and must be a valid Worker name. A local Hub account makes no
// pre-registration: its holder is a Hub user, who makes an invitation.
func (s *Registrations) PreRegister(ctx context.Context, who SignInIdentity, name string) (PreRegistered, error) {
	if who.LocalUserID != "" || who.ProviderID == "" || who.Issuer == "" || who.Subject == "" {
		return PreRegistered{}, errors.New("workers: a pre-registration needs an OIDC identity")
	}
	if name != "" && !ops.ValidWorkerName(name) {
		return PreRegistered{}, proto.NewError(proto.CodeInvalidArgument,
			fmt.Sprintf("name: must be 1 to %d bytes without ':', whitespace or control characters", ops.MaxWorkerNameLen))
	}
	set, err := s.hubSettings(ctx)
	if err != nil {
		return PreRegistered{}, fmt.Errorf("workers: pre-register: read the settings: %w", err)
	}
	nonce := make([]byte, store.RegistrationNonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return PreRegistered{}, fmt.Errorf("workers: pre-register: %w", err)
	}
	root := string(fingerprintOfPub(s.ident.Public()))
	now := s.now()
	nowMS, expMS := store.UnixMS(now), store.UnixMS(now.Add(DefaultCodeValidity))
	for taken := 0; ; taken++ {
		code := identity.NewPairingCode()
		row := store.RegistrationRequestRow{
			ID: store.NewID(), Name: name, RootID: root, Nonce: nonce, ProviderID: who.ProviderID, Issuer: who.Issuer,
			Subject: who.Subject, Email: who.Email, Origin: store.RegistrationOriginBrowser,
			SignInMethod: store.RegistrationSignInPage, State: store.RegistrationAwaitingDevice, CreatedAt: nowMS, ExpiresAt: expMS,
		}
		codeRow := store.InvitationCodeRow{
			ID: store.NewID(), PairingID: code.PairingID(), WorkerName: name, Kind: store.WorkerKindPrivate, MaxUses: 1,
			RootID: root, CreatedAt: nowMS, ExpiresAt: expMS, RequestID: row.ID,
		}
		err := s.store.InsertRegistrationRequest(ctx, store.InsertRegistrationParams{
			Row: row, MaxOpenPerIdentity: set.MaxOpenPerIdentity, CodeRow: &codeRow, Code: code,
			// The person has no Hub session: the request is filed by a
			// sign-in, as a failed sign-in is audited.
			Audit: &store.AuditRow{ID: store.NewID(), TS: nowMS, Actor: "anonymous", Action: AuditRegistrationRequest, Target: row.ID,
				Outcome: store.RegistrationAwaitingDevice, Detail: "method=page provider=" + who.ProviderID + " invitation=" + codeRow.ID},
		})
		switch {
		case err == nil:
			s.log.Info("pre-registration filed; it waits for its machine", "request_id", row.ID, "invitation_id", codeRow.ID,
				"provider", who.ProviderID)
			return PreRegistered{RequestID: row.ID, Code: code, ExpiresAt: store.FromUnixMS(expMS)}, nil
		case errors.Is(err, store.ErrInvitationPairingIDTaken) && taken < codeAttempts-1:
		case errors.Is(err, store.ErrRegistrationIdentityLimit):
			return PreRegistered{}, proto.NewError(proto.CodeTooManyOpenRequests, "this account already has the most registration requests that may wait for approval")
		case errors.Is(err, store.ErrRootChanged):
			return PreRegistered{}, proto.NewError(proto.CodeConflict, "the Hub identity changed during the sign-in; sign in again")
		default:
			return PreRegistered{}, fmt.Errorf("workers: pre-register: %w", err)
		}
	}
}

// expireAudit is the audit row of a request whose deadline passed.
func expireAudit(nowMS int64) func(store.RegistrationRequestRow) *store.AuditRow {
	return func(r store.RegistrationRequestRow) *store.AuditRow {
		return &store.AuditRow{ID: store.NewID(), TS: nowMS, Actor: "system", Action: AuditRegistrationExpire, Target: r.ID, Outcome: store.RegistrationExpired}
	}
}

func errRegistrationExpired() *proto.Error {
	return proto.NewError(proto.CodeRegistrationExpired, "the registration request expired; start the registration again")
}

func errRegistrationRejected() *proto.Error {
	return proto.NewError(proto.CodeRegistrationRejected, "the registration request was rejected on the Hub")
}

// endLocked ends e with perr and wakes its connection. Under s.mu.
func (s *Registrations) endLocked(e *regLogin, perr *proto.Error) {
	if e.ended || e.filed {
		return
	}
	e.ended, e.endErr = true, perr
	s.removeLocked(e)
	s.wakeLocked(e.key)
}

// removeLocked takes e out of memory and ends its device sign-in.
func (s *Registrations) removeLocked(e *regLogin) {
	if e.cancel != nil {
		e.cancel()
	}
	if s.live[e.key] == e {
		delete(s.live, e.key)
		delete(s.byID, e.id)
		if s.perIP[e.ipKey]--; s.perIP[e.ipKey] <= 0 {
			delete(s.perIP, e.ipKey)
		}
	}
}

// attach registers the connection of a Worker key that waits; an older
// connection of the key is ended. It reports false after Close.
func (s *Registrations) attach(key string, current func() bool, end func()) (*regWaiter, bool) {
	w := &regWaiter{wake: make(chan struct{}, 1), current: current, end: end}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, false
	}
	old := s.waiters[key]
	s.waiters[key] = w
	s.mu.Unlock()
	if old != nil {
		old.end()
	}
	return w, true
}

// detach removes the connection of a Worker key.
func (s *Registrations) detach(key string, w *regWaiter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiters[key] == w {
		delete(s.waiters, key)
	}
}

// wake makes the connection of the Worker key look at its request again:
// after a decision, an expiry or a change of the sign-in.
func (s *Registrations) wake(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.wakeLocked(key)
}

func (s *Registrations) wakeLocked(key string) {
	if w := s.waiters[key]; w != nil {
		select {
		case w.wake <- struct{}{}:
		default:
		}
	}
}

// Sweep ends the requests in memory whose time is over or whose Hub root is
// no longer the Hub's (a root rotation), closes the
// stored requests whose deadline passed (audit registration.expire) and
// wakes the connections concerned. It returns the number of stored requests
// it closed.
func (s *Registrations) Sweep(ctx context.Context) int {
	now := s.now()
	var toPage []string
	s.mu.Lock()
	for _, e := range s.live {
		// A request that is being filed is left to its transaction, which
		// checks the root itself.
		switch {
		case s.deviceTimedOutLocked(e, e.device):
			if e.cancel != nil {
				e.cancel()
			}
			toPage = append(toPage, e.id)
			s.toPageLocked(e)
		case !e.filing && (!now.Before(e.deadline) || !e.current()):
			s.endLocked(e, errRegistrationExpired())
		}
	}
	for key, w := range s.waiters {
		if !w.current() {
			s.wakeLocked(key)
		}
	}
	s.mu.Unlock()
	for _, id := range toPage {
		s.log.Info("registration: the time for the device sign-in is over; the Hub page is used", "request_id", id)
	}
	nowMS := store.UnixMS(now)
	closed, err := s.store.ExpireRegistrationRequests(ctx, nowMS, expireAudit(nowMS))
	if err != nil {
		s.log.Warn("registration: cannot expire registration requests", "error", err.Error())
		return 0
	}
	for _, r := range closed {
		s.wake(hex.EncodeToString(r.WorkerPub))
	}
	if len(closed) > 0 {
		s.notify()
	}
	return len(closed)
}

// notify tells the Hub that the requests that wait for approval changed
// (RegistrationOptions.Changed).
func (s *Registrations) notify() {
	if s.changed != nil {
		s.changed()
	}
}

// Start runs [Registrations.Sweep] every SweepInterval until
// [Registrations.Close].
func (s *Registrations) Start() {
	s.mu.Lock()
	if s.started || s.closed {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.stopped.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.stopped.Done()
		t := time.NewTicker(s.sweepEvery)
		defer t.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-t.C:
				s.Sweep(s.ctx)
			}
		}
	}()
}

// Close refuses new registrations, ends the requests in memory and the
// waiting connections, stops the sweep and waits for the device sign-ins. It
// is safe to call twice.
func (s *Registrations) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	close(s.stop)
	s.cancel()
	for _, e := range s.live {
		s.endLocked(e, proto.NewError(proto.CodeWorkerOffline, "the Hub is shutting down"))
	}
	waiters := slices.Collect(maps.Values(s.waiters))
	s.mu.Unlock()
	for _, w := range waiters {
		w.end()
	}
	s.stopped.Wait()
	s.tasks.Wait()
}

func (s *Registrations) record(ctx context.Context, ev audit.Event) {
	if s.auditor == nil {
		return
	}
	if err := s.auditor.Record(context.WithoutCancel(ctx), ev); err != nil {
		s.log.Warn("registration: cannot audit", "action", ev.Action, "error", err.Error())
	}
}
