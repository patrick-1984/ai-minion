package api

// The CLI sign-in (epic E8, H36; P10, Q5, Q6, Q10). A command line without a
// credential gets the key of a person through two public, rate-limited
// endpoints:
//
//   - POST /api/v1/auth/cli/start {device_label, provider_id}: with several
//     identity providers and no provider_id it answers with their names and
//     hub_page (the Hub page as a further choice, for a person with a local
//     Hub account), and the command line asks which; hub_page in the start
//     opens the Hub page at once. Otherwise it opens a pending sign-in in
//     memory (15 minutes per sign-in method) and returns its id, a poll
//     secret and the sign-in to show: the device sign-in that the Hub runs at
//     the provider (address and sign-in code), or, when device login is not
//     available and on a Hub without an identity provider (local accounts),
//     the Hub page /login/cli/{id} with a code. A device sign-in also
//     carries the Hub page as an alternative (page_url, page_code), for a
//     person with a local Hub account on a Hub with an identity provider:
//     whichever of the two completes first signs the command line in.
//   - POST /api/v1/auth/cli/poll {id, secret}: pending (with the sign-in to
//     show, which may have changed to the Hub page), refused with a reason,
//     or once the login key. A poller without the secret learns nothing.
//
// A device sign-in is decided by the Hub's sign-in decision of its browser
// login (the port [CLIDeviceSignIn.Await]). On the Hub page a browser with a
// Hub session types the code the command line shows and confirms ([Confirm]),
// or ends the sign-in ("Not mine", [Decline]). The login key is made when the
// command line polls after the decision, for the user it decided on: an API
// key with the origin login, the device label, the user's own rights and no
// expiry. Every sign-in makes its own key; a sign-in never ends another. The
// endpoints read nothing of the Worker-registration settings.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/ratelimit"
)

// Paths of the CLI sign-in.
const (
	// CLISignInStartPath opens a pending sign-in.
	CLISignInStartPath = Prefix + "auth/cli/start"
	// CLISignInPollPath polls it.
	CLISignInPollPath = Prefix + "auth/cli/poll"
	// cliLoginPagePrefix is the prefix of the Hub page of a sign-in.
	cliLoginPagePrefix = "/login/cli/"
)

// CLILoginPagePath returns the Hub page on which a browser with a Hub session
// confirms the sign-in with the id.
func CLILoginPagePath(id string) string { return cliLoginPagePrefix + url.PathEscape(id) }

// CLISignInTTL is how long a pending sign-in waits for each sign-in method:
// a sign-in that changes from the device sign-in to the Hub page gets it anew.
const CLISignInTTL = 15 * time.Minute

// CLIPollInterval is how often the command line polls.
const CLIPollInterval = 3 * time.Second

// Limits of the pending sign-ins in memory, those of the pending connections
// of Worker registration: in total and per client network.
const (
	maxCLISignIns           = 1024
	maxCLISignInsPerNetwork = 16
)

// maxCLISignInBody bounds the body of start and poll.
const maxCLISignInBody = 4 << 10

// Sign-in methods of a pending sign-in.
const (
	// CLISignInDevice: the person signs in at the provider's device page.
	CLISignInDevice = "device"
	// CLISignInPage: a browser with a Hub session confirms on the Hub page.
	CLISignInPage = "page"
)

// States of a start or poll answer.
const (
	// CLISignInChooseProvider: the Hub has several identity providers; start
	// again with one of them.
	CLISignInChooseProvider = "choose_provider"
	// CLISignInPending: the sign-in waits for the person.
	CLISignInPending = "pending"
	// CLISignInRefused: the person may not sign in; the sign-in has ended.
	CLISignInRefused = "refused"
	// CLISignInSignedIn: the answer carries the login key, once.
	CLISignInSignedIn = "signed_in"
)

// Reasons of a refusal that the CLI sign-in gives itself; the sign-in
// decision of the browser login adds its own (oidc.SignInRefusal).
const (
	// CLIRefusedAtProvider: the person refused the sign-in at the provider.
	CLIRefusedAtProvider = "refused_at_provider"
	// CLIRefusedDeclined: the sign-in was ended on the Hub page ("Not mine").
	CLIRefusedDeclined = "declined"
	// CLIRefusedAccountChanged: the account was deactivated or its
	// credentials changed after the sign-in was decided.
	CLIRefusedAccountChanged = "account_changed"
	// CLIRefusedFailed: the sign-in could not be completed.
	CLIRefusedFailed = "failed"
)

// CLISignInStartArgs is the body of POST /api/v1/auth/cli/start.
type CLISignInStartArgs struct {
	// DeviceLabel names the device of the command line: the name of its
	// login key. 1 to ops.MaxAPIKeyNameLen bytes of one line of text.
	DeviceLabel string `json:"device_label"`
	// ProviderID is the identity provider to sign in with, one of the
	// providers of a choose_provider answer; empty when the Hub has one or
	// none.
	ProviderID string `json:"provider_id,omitempty"`
	// HubPage chooses the Hub page instead of a provider, as a
	// choose_provider answer with hub_page offers it: a person with a local
	// Hub account confirms there. Not together with ProviderID.
	HubPage bool `json:"hub_page,omitempty"`
}

// CLISignInProvider is an identity provider a person may sign in with.
type CLISignInProvider struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// CLISignInView is the sign-in the command line shows.
type CLISignInView struct {
	// Method is CLISignInDevice or CLISignInPage.
	Method string `json:"method"`
	// VerificationURI and UserCode are the provider's device page and the
	// sign-in code; VerificationURIComplete is the address with the code in
	// it, when the provider sent one (device method).
	VerificationURI         string `json:"verification_uri,omitempty"`
	VerificationURIComplete string `json:"verification_uri_complete,omitempty"`
	UserCode                string `json:"user_code,omitempty"`
	// URL is the Hub page and Code the code to type there (page method).
	URL  string `json:"url,omitempty"`
	Code string `json:"code,omitempty"`
	// PageURL and PageCode are the Hub page and its code as an alternative
	// to the device sign-in (device method): a person with a local Hub
	// account confirms there instead. A command line that does not know them
	// ignores them; the page keeps the same code when the device sign-in
	// changes to it.
	PageURL  string `json:"page_url,omitempty"`
	PageCode string `json:"page_code,omitempty"`
	// DeviceFailed says that the device sign-in did not work and the Hub
	// page is used instead.
	DeviceFailed bool `json:"device_failed,omitempty"`
	// ExpiresAt is when this sign-in ends.
	ExpiresAt ops.Timestamp `json:"expires_at"`
}

// CLISignInStartResult is the answer of start.
type CLISignInStartResult struct {
	// State is CLISignInChooseProvider or CLISignInPending.
	State string `json:"state"`
	// Providers are the providers to choose from (choose_provider).
	Providers []CLISignInProvider `json:"providers,omitempty"`
	// HubPage offers the Hub page as a further choice beside the providers
	// (choose_provider). A command line that does not know it ignores it.
	HubPage bool `json:"hub_page,omitempty"`
	// ID and Secret name the pending sign-in in a poll. The secret is a
	// credential of the command line until the sign-in ends.
	ID     string `json:"id,omitempty"`
	Secret string `json:"secret,omitempty"`
	// Interval is how many seconds the command line waits between polls.
	Interval int `json:"interval,omitempty"`
	// SignIn is what the command line shows.
	SignIn *CLISignInView `json:"signin,omitempty"`
}

// String redacts the secret, so that a stray %v never prints it.
func (r CLISignInStartResult) String() string {
	return fmt.Sprintf("cli sign-in start{state=%s id=%s}", r.State, r.ID)
}

// GoString redacts the secret for %#v as well.
func (r CLISignInStartResult) GoString() string { return r.String() }

// CLISignInPollArgs is the body of POST /api/v1/auth/cli/poll.
type CLISignInPollArgs struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
}

// CLISignInPollResult is the answer of poll.
type CLISignInPollResult struct {
	// State is CLISignInPending, CLISignInRefused or CLISignInSignedIn.
	State string `json:"state"`
	// SignIn and Interval: what to show and when to poll again (pending).
	SignIn   *CLISignInView `json:"signin,omitempty"`
	Interval int            `json:"interval,omitempty"`
	// Reason and Message say why the person may not sign in (refused).
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
	// Key is the login key, KeyID its id and Username the Hub user it
	// belongs to (signed_in). The key is in this one answer only.
	Key      string `json:"key,omitempty"`
	KeyID    string `json:"key_id,omitempty"`
	Username string `json:"username,omitempty"`
}

// String redacts the key, so that a stray %v never prints it.
func (r CLISignInPollResult) String() string {
	return fmt.Sprintf("cli sign-in poll{state=%s key_id=%s}", r.State, r.KeyID)
}

// GoString redacts the key for %#v as well.
func (r CLISignInPollResult) GoString() string { return r.String() }

// CLIUser is the Hub user a CLI sign-in signs in: the account the sign-in
// decision accepted, or the signed-in user of the Hub page.
type CLIUser struct {
	ID, Username string
	// CredentialVersion is the account's credential_version when the
	// sign-in was decided; the login key is refused when it changed since.
	CredentialVersion int64
}

// CLISignInRefusedError is a refusal: the person may not sign in.
type CLISignInRefusedError struct {
	// Reason is a short code (the CLIRefused reasons, or a reason of the
	// sign-in decision); Message the English sentence that says why.
	Reason, Message string
}

func (e *CLISignInRefusedError) Error() string { return "cli sign-in refused: " + e.Reason }

// CLIDeviceSignIn is a device sign-in that the Hub started at a provider.
type CLIDeviceSignIn struct {
	VerificationURI, VerificationURIComplete, UserCode string
	// Expiry is when the sign-in code expires.
	Expiry time.Time
	// Await waits until the person signed in or refused, and applies the
	// Hub's sign-in decision of its browser login. It returns the user, a
	// *CLISignInRefusedError, the error of ctx, or any other error when
	// device login did not work: the Hub page is used then (Q6).
	Await func(ctx context.Context) (CLIUser, error)
}

// LoginKeys makes login keys. CreateLoginKey returns the key text and its
// id, or a *CLISignInRefusedError when the account changed after the
// sign-in was decided.
type LoginKeys interface {
	CreateLoginKey(ctx context.Context, u CLIUser, deviceLabel, auditDetail string) (key, keyID string, err error)
}

// CLISignInsConfig connects the CLI sign-in to the Hub.
type CLISignInsConfig struct {
	// Providers returns the identity providers a person may sign in with:
	// none on a Hub with local accounts only.
	Providers func(ctx context.Context) ([]CLISignInProvider, error)
	// StartDevice starts the device sign-in at the provider. Any error
	// leaves the device sign-in, and the Hub page is used.
	StartDevice func(ctx context.Context, providerID string) (*CLIDeviceSignIn, error)
	// Keys makes the login keys.
	Keys LoginKeys
	// Limiter applies ratelimit.PolicyCLILogin.
	Limiter Limiter
	// ClientIP returns the client address of a request.
	ClientIP func(r *http.Request) netip.Addr
	// BaseURL returns the origin of the Hub for a request, for the address
	// of the Hub page.
	BaseURL func(r *http.Request) string
	// Log receives what went wrong; nil discards it.
	Log *slog.Logger
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// CLISignIns are the pending CLI sign-ins, in memory: a restart of the Hub
// ends them all, and the command line signs in again.
type CLISignIns struct {
	cfg   CLISignInsConfig
	ctx   context.Context
	stop  context.CancelFunc
	tasks sync.WaitGroup

	mu     sync.Mutex
	byID   map[string]*cliSignIn
	perNet map[string]int
	closed bool
}

// cliSignIn is one pending sign-in. Its fields are guarded by CLISignIns.mu.
type cliSignIn struct {
	id string
	// secret is the SHA-256 of the poll secret.
	secret [sha256.Size]byte
	label  string
	// addr is the client address of the command line, netKey its network.
	addr, netKey string
	// base is the origin of the Hub as the command line reached it.
	base     string
	deadline time.Time

	method       string
	device       *CLIDeviceSignIn
	cancel       context.CancelFunc
	deviceFailed bool
	// code is the canonical code of the Hub page: of the method page, and of
	// the alternative to a device sign-in.
	code string

	// user is the decided user and decidedBy the method that decided it;
	// refusal ends the sign-in. claiming is set while a poll makes the key.
	user      *CLIUser
	decidedBy string
	refusal   *CLISignInRefusedError
	claiming  bool
	ended     bool
}

// NewCLISignIns returns the CLI sign-in. Every port is required.
func NewCLISignIns(cfg CLISignInsConfig) (*CLISignIns, error) {
	if cfg.Providers == nil || cfg.StartDevice == nil || cfg.Keys == nil || cfg.Limiter == nil ||
		cfg.ClientIP == nil || cfg.BaseURL == nil {
		return nil, errors.New("api: the CLI sign-in needs Providers, StartDevice, Keys, Limiter, ClientIP and BaseURL")
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	ctx, stop := context.WithCancel(context.Background())
	return &CLISignIns{cfg: cfg, ctx: ctx, stop: stop, byID: map[string]*cliSignIn{}, perNet: map[string]int{}}, nil
}

// Register adds POST /api/v1/auth/cli/start and /poll to mux. Neither has a
// session or a key: they are how a command line without a credential gets
// one.
func (c *CLISignIns) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST "+CLISignInStartPath, c.handleStart)
	mux.HandleFunc("POST "+CLISignInPollPath, c.handlePoll)
}

// Close ends every pending sign-in and waits for the device sign-ins.
func (c *CLISignIns) Close() {
	c.mu.Lock()
	c.closed = true
	for _, e := range c.byID {
		c.removeLocked(e)
	}
	c.mu.Unlock()
	c.stop()
	c.tasks.Wait()
}

func (c *CLISignIns) allow(r *http.Request, target string) *Error {
	ok, wait := c.cfg.Limiter.Allow(ratelimit.PolicyCLILogin, c.cfg.ClientIP(r), target)
	if ok {
		return nil
	}
	e := NewError(proto.CodeRateLimited, "too many sign-in attempts; wait a moment and try again")
	e.RetryAfter = wait
	return e
}

// readCLIBody decodes the JSON object of a start or poll. Unknown members
// are ignored (AD-4).
func readCLIBody(w http.ResponseWriter, r *http.Request, v any) *Error {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCLISignInBody))
	if err != nil {
		return invalidArg("", "the request body could not be read")
	}
	if err := json.Unmarshal(b, v); err != nil {
		return invalidArg("", "the request body must be a JSON object")
	}
	return nil
}

// cleanDeviceLabel returns the label without surrounding space, or false
// when it is empty, too long, or not one line of printable text.
func cleanDeviceLabel(s string) (string, bool) {
	s = strings.TrimSpace(s)
	ok := s != "" && len(s) <= ops.MaxAPIKeyNameLen && utf8.ValidString(s) && proto.SafeText(s, ops.MaxAPIKeyNameLen) == s
	return s, ok
}

func (c *CLISignIns) handleStart(w http.ResponseWriter, r *http.Request) {
	if e := c.allow(r, ""); e != nil {
		WriteError(w, e)
		return
	}
	var args CLISignInStartArgs
	if e := readCLIBody(w, r, &args); e != nil {
		WriteError(w, e)
		return
	}
	label, ok := cleanDeviceLabel(args.DeviceLabel)
	if !ok {
		WriteError(w, invalidArg("device_label", fmt.Sprintf("must be 1 to %d bytes of one line of text", ops.MaxAPIKeyNameLen)))
		return
	}
	ctx := r.Context()
	provs, err := c.cfg.Providers(ctx)
	if err != nil {
		c.cfg.Log.Error("cli sign-in: read the identity providers", "error", err.Error())
		WriteError(w, internalError())
		return
	}
	provider := ""
	switch {
	case args.HubPage && args.ProviderID != "":
		WriteError(w, invalidArg("hub_page", "choose either the Hub page or a provider"))
		return
	case args.HubPage:
	case args.ProviderID != "":
		for _, p := range provs {
			if p.ID == args.ProviderID {
				provider = p.ID
			}
		}
		if provider == "" {
			WriteError(w, NewError(proto.CodeNotFound, "no such sign-in method on this Hub"))
			return
		}
	case len(provs) == 1:
		provider = provs[0].ID
	case len(provs) > 1:
		_ = WriteJSON(w, http.StatusOK, CLISignInStartResult{State: CLISignInChooseProvider, Providers: provs, HubPage: true})
		return
	}
	ip := c.cfg.ClientIP(r)
	e, secret, perr := c.open(ip, label, strings.TrimSuffix(c.cfg.BaseURL(r), "/"))
	if perr != nil {
		WriteError(w, perr)
		return
	}
	var d *CLIDeviceSignIn
	if provider != "" {
		d, err = c.cfg.StartDevice(ctx, provider)
		if err == nil && !usableDevice(d) {
			err = errors.New("the device sign-in has no address or sign-in code to show")
		}
		if err != nil {
			c.cfg.Log.Info("cli sign-in: device login is not available; the Hub page is used", "provider", provider, "error", err.Error())
			d = nil
		}
	}
	c.mu.Lock()
	switch {
	case e.ended:
		c.mu.Unlock()
		WriteError(w, NewError(proto.CodeWorkerOffline, "the Hub is shutting down"))
		return
	case d != nil:
		e.method, e.device = CLISignInDevice, d
		dctx, cancel := context.WithTimeout(c.ctx, e.deadline.Sub(c.cfg.Now()))
		e.cancel = cancel
		c.tasks.Add(1)
		go c.awaitDevice(dctx, cancel, e, d)
	default:
		c.toPageLocked(e, false)
	}
	res := CLISignInStartResult{State: CLISignInPending, ID: e.id, Secret: secret,
		Interval: int(CLIPollInterval / time.Second), SignIn: c.viewLocked(e)}
	c.mu.Unlock()
	_ = WriteJSON(w, http.StatusOK, res)
}

// usableDevice reports whether the command line can show d: an address and
// a sign-in code of one line each.
func usableDevice(d *CLIDeviceSignIn) bool {
	return d != nil && d.Await != nil && d.VerificationURI != "" && d.UserCode != "" &&
		proto.SafeText(d.UserCode, ops.MaxAPIKeyNameLen) == d.UserCode &&
		proto.SafeText(d.VerificationURI, proto.MaxRegisterAddress) == d.VerificationURI &&
		proto.SafeText(d.VerificationURIComplete, proto.MaxRegisterAddress) == d.VerificationURIComplete
}

// open makes a pending sign-in of the command line at ip, under the limits
// of the pending sign-ins, and returns it with its poll secret.
func (c *CLISignIns) open(ip netip.Addr, label, base string) (*cliSignIn, string, *Error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, "", internalError()
	}
	secret := base64.RawURLEncoding.EncodeToString(raw)
	e := &cliSignIn{
		id: store.NewID(), secret: sha256.Sum256([]byte(secret)), label: label,
		netKey: ratelimit.IPKey(ip), base: base, deadline: c.cfg.Now().Add(CLISignInTTL), code: newCLICode(),
	}
	if ip.IsValid() {
		e.addr = ip.String()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sweepLocked()
	switch {
	case c.closed:
		return nil, "", NewError(proto.CodeWorkerOffline, "the Hub is shutting down")
	case len(c.byID) >= maxCLISignIns || c.perNet[e.netKey] >= maxCLISignInsPerNetwork:
		return nil, "", NewError(proto.CodeRateLimited, "too many sign-ins wait already; try again later")
	}
	c.byID[e.id] = e
	c.perNet[e.netKey]++
	return e, secret, nil
}

// sweepLocked ends the sign-ins whose time is over.
func (c *CLISignIns) sweepLocked() {
	for _, e := range c.byID {
		c.expireLocked(e)
	}
}

// expireLocked ends e when its time is over and reports whether it ended. A
// device sign-in whose time ended without an answer is a device sign-in
// that failed: it changes to the Hub page (Q6) instead, whenever the wait
// for the provider returns; the page's time counts from the end of the
// device sign-in, so an abandoned one is not kept alive by a later sweep.
func (c *CLISignIns) expireLocked(e *cliSignIn) bool {
	now := c.cfg.Now()
	switch {
	case now.Before(e.deadline):
		return false
	case e.method == CLISignInDevice && e.user == nil && e.refusal == nil && now.Before(e.deadline.Add(CLISignInTTL)):
		if e.cancel != nil {
			e.cancel()
		}
		end := e.deadline
		c.toPageLocked(e, true)
		e.deadline = end.Add(CLISignInTTL)
		return false
	}
	c.removeLocked(e)
	return true
}

func (c *CLISignIns) removeLocked(e *cliSignIn) {
	if e.ended {
		return
	}
	e.ended = true
	delete(c.byID, e.id)
	if c.perNet[e.netKey]--; c.perNet[e.netKey] <= 0 {
		delete(c.perNet, e.netKey)
	}
	if e.cancel != nil {
		e.cancel()
	}
}

// toPageLocked changes e to the Hub page; the page keeps the code it had as
// the alternative to the device sign-in and gets its time anew.
func (c *CLISignIns) toPageLocked(e *cliSignIn, deviceFailed bool) {
	if e.code == "" {
		e.code = newCLICode()
	}
	e.method, e.device = CLISignInPage, nil
	e.deviceFailed = deviceFailed
	e.deadline = c.cfg.Now().Add(CLISignInTTL)
}

// awaitDevice waits for the device sign-in d of e and acts on its outcome.
func (c *CLISignIns) awaitDevice(ctx context.Context, cancel context.CancelFunc, e *cliSignIn, d *CLIDeviceSignIn) {
	defer c.tasks.Done()
	defer cancel()
	u, err := d.Await(ctx)
	var refused *CLISignInRefusedError
	failed := err != nil && !errors.As(err, &refused) && ctx.Err() == nil
	if failed {
		c.cfg.Log.Info("cli sign-in: the device sign-in failed; the Hub page is used", "id", e.id, "error", err.Error())
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case e.ended || e.device != d || e.user != nil || e.refusal != nil:
	case err == nil:
		e.user, e.decidedBy = &u, CLISignInDevice
	case refused != nil:
		e.refusal = refused
	case failed:
		c.toPageLocked(e, true)
	}
}

// viewLocked is the sign-in of e as the command line shows it.
func (c *CLISignIns) viewLocked(e *cliSignIn) *CLISignInView {
	v := &CLISignInView{Method: e.method, DeviceFailed: e.deviceFailed, ExpiresAt: ops.Timestamp(e.deadline)}
	switch e.method {
	case CLISignInDevice:
		v.VerificationURI, v.VerificationURIComplete, v.UserCode = e.device.VerificationURI, e.device.VerificationURIComplete, e.device.UserCode
		if e.device.Expiry.Before(e.deadline) {
			v.ExpiresAt = ops.Timestamp(e.device.Expiry)
		}
		v.PageURL, v.PageCode = e.base+CLILoginPagePath(e.id), formatCLICode(e.code)
	case CLISignInPage:
		v.URL, v.Code = e.base+CLILoginPagePath(e.id), formatCLICode(e.code)
	}
	return v
}

// errNoCLISignIn is the answer to a poll that names no pending sign-in, or
// one without its secret: the same in both cases.
func errNoCLISignIn() *Error {
	return NewError(proto.CodeNotFound, "no such sign-in: it ended or expired; sign in again")
}

func (c *CLISignIns) handlePoll(w http.ResponseWriter, r *http.Request) {
	if e := c.allow(r, ""); e != nil {
		WriteError(w, e)
		return
	}
	var args CLISignInPollArgs
	if e := readCLIBody(w, r, &args); e != nil {
		WriteError(w, e)
		return
	}
	sum := sha256.Sum256([]byte(args.Secret))
	c.mu.Lock()
	e := c.byID[args.ID]
	if e == nil || subtle.ConstantTimeCompare(sum[:], e.secret[:]) != 1 {
		c.mu.Unlock()
		WriteError(w, errNoCLISignIn())
		return
	}
	if c.expireLocked(e) {
		c.mu.Unlock()
		WriteError(w, errNoCLISignIn())
		return
	}
	switch {
	case e.refusal != nil:
		res := CLISignInPollResult{State: CLISignInRefused, Reason: e.refusal.Reason, Message: e.refusal.Message}
		c.removeLocked(e)
		c.mu.Unlock()
		_ = WriteJSON(w, http.StatusOK, res)
		return
	case e.user == nil || e.claiming:
		res := CLISignInPollResult{State: CLISignInPending, SignIn: c.viewLocked(e), Interval: int(CLIPollInterval / time.Second)}
		c.mu.Unlock()
		_ = WriteJSON(w, http.StatusOK, res)
		return
	}
	e.claiming = true
	u, label, detail := *e.user, e.label, "origin=login method="+e.decidedBy
	if e.addr != "" {
		detail += " source=" + e.addr
	}
	c.mu.Unlock()

	key, keyID, err := c.cfg.Keys.CreateLoginKey(r.Context(), u, label, detail)
	var refused *CLISignInRefusedError
	c.mu.Lock()
	switch {
	case err == nil:
		c.removeLocked(e)
		c.mu.Unlock()
		_ = WriteJSON(w, http.StatusOK, CLISignInPollResult{State: CLISignInSignedIn, Key: key, KeyID: keyID, Username: u.Username})
	case errors.As(err, &refused):
		c.removeLocked(e)
		c.mu.Unlock()
		_ = WriteJSON(w, http.StatusOK, CLISignInPollResult{State: CLISignInRefused, Reason: refused.Reason, Message: refused.Message})
	default:
		e.claiming = false
		c.mu.Unlock()
		c.cfg.Log.Error("cli sign-in: make the login key", "id", e.id, "error", err.Error())
		WriteError(w, internalError())
	}
}

// Errors of the Hub page of a sign-in.
var (
	// ErrCLISignInGone: no sign-in with the id waits on the Hub page.
	ErrCLISignInGone = errors.New("api: the command line sign-in no longer waits")
	// ErrCLICodeWrong: the code is not the one the command line shows.
	ErrCLICodeWrong = errors.New("api: the code does not match")
)

// waitingLocked returns the sign-in with the id while it waits for a
// confirmation on the Hub page, or nil: a page sign-in, or a device sign-in
// whose alternative is the Hub page.
func (c *CLISignIns) waitingLocked(id string) *cliSignIn {
	e := c.byID[id]
	if e == nil || e.ended || e.code == "" || e.user != nil || e.refusal != nil ||
		!c.cfg.Now().Before(e.deadline) {
		return nil
	}
	return e
}

// Waiting returns the device label and the source address of the command
// line whose sign-in with the id waits on the Hub page, and false when none
// does.
func (c *CLISignIns) Waiting(id string) (label, addr string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.waitingLocked(id)
	if e == nil {
		return "", "", false
	}
	return e.label, e.addr, true
}

// Confirm signs the command line of the sign-in with the id in as u, when
// code is the code it shows. The codes typed for one sign-in are limited by
// ratelimit.PolicyCLILogin (an *Error rate_limited); a wrong code is
// [ErrCLICodeWrong] and changes nothing, and a sign-in that no longer waits
// is [ErrCLISignInGone].
func (c *CLISignIns) Confirm(r *http.Request, id, code string, u CLIUser) error {
	if e := c.allow(r, "cli:"+id); e != nil {
		return e
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.waitingLocked(id)
	if e == nil {
		return ErrCLISignInGone
	}
	if subtle.ConstantTimeCompare([]byte(canonicalCLICode(code)), []byte(e.code)) != 1 {
		return ErrCLICodeWrong
	}
	e.user, e.decidedBy = &u, CLISignInPage
	if e.cancel != nil {
		e.cancel() // the device sign-in is no longer needed
	}
	return nil
}

// Decline ends the sign-in with the id that waits on the Hub page: the
// command line is told that it was declined.
func (c *CLISignIns) Decline(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.waitingLocked(id)
	if e == nil {
		return ErrCLISignInGone
	}
	e.refusal = &CLISignInRefusedError{Reason: CLIRefusedDeclined,
		Message: "The sign-in was declined in the browser. Nothing was signed in."}
	if e.cancel != nil {
		e.cancel()
	}
	return nil
}

// The code of the Hub page: 8 characters of the Crockford base32 alphabet
// (40 bits), shown as XXXX-XXXX.
const (
	cliCodeAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	cliCodeChars    = 8
)

func newCLICode() string {
	b := make([]byte, cliCodeChars)
	_, _ = rand.Read(b) // never fails since Go 1.24
	for i, v := range b {
		b[i] = cliCodeAlphabet[v&31] // 256 is a multiple of 32: no modulo bias
	}
	return string(b)
}

func formatCLICode(code string) string {
	if len(code) != cliCodeChars {
		return code
	}
	return code[:4] + "-" + code[4:]
}

// canonicalCLICode is a typed code in its canonical form: upper case,
// without hyphens and spaces, with the Crockford aliases O for 0 and I, L
// for 1.
func canonicalCLICode(s string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		switch r {
		case '-', ' ':
			continue
		case 'O':
			r = '0'
		case 'I', 'L':
			r = '1'
		}
		b.WriteRune(r)
	}
	return b.String()
}
