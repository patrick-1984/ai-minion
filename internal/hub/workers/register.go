package workers

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/ratelimit"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// The handshake mode register (epic E2, flow 4.2): the Hub side of a Worker
// that registers itself. Before any key work the Hub applies the register
// rate limit by client address and the pending limits. After the handshake it
// answers by Worker key with exactly one of:
//
//   - the signed revoke, when the key was removed;
//   - welcome, when the key is a Worker (this also repairs a lost welcome);
//   - register.pending in awaiting_approval, while the key has a request
//     that waits for approval;
//   - registration_rejected, when the newest request of the key was rejected
//     less than [RegistrationLoginTTL] ago;
//   - otherwise its request in memory, or a new one: register.pending in
//     awaiting_login with the providers to choose from, then with the sign-in
//     to show (the provider's device sign-in, with the same address and
//     sign-in code on a reconnect, or the Hub page).
//
// The connection then waits, and the Hub sends register.pending again when
// the request changes: the sign-in changed to the Hub page, or it was filed.
// It ends with welcome once the key is a Worker, or with an error:
// signin_refused (the request keeps waiting for another sign-in, which the
// next connection starts), too_many_open_requests, registration_rejected,
// registration_expired, or busy when the Hub identity changed.

// admit applies the limits of the register mode to a hello, before the Hub
// sends anything: the register rate limit by client address, and the pending
// limits for a Worker key that has no request in memory yet. A key whose
// filed request waits for approval, or that is a Worker, is not held by the
// pending limits: it needs no sign-in, only its answer, and its handshake
// proves the key.
//
// The check of a key renewal (a hello with proto.FeatureRegisterCheck, which
// never signs) is refused with registration_disabled while self-registration
// is off for everyone, whatever its key: the old key then stays. Every other
// hello is answered by its key as before, so a stored request or a lost
// welcome is still answered while registration is off.
func (s *Registrations) admit(wh transport.WorkerHello, ip netip.Addr) error {
	if s.limiter != nil {
		if ok, _ := s.limiter.Allow(ratelimit.PolicyRegister, ip, ""); !ok {
			return proto.NewError(proto.CodeRateLimited, "too many registration attempts; retry later")
		}
	}
	if slices.Contains(wh.Features, proto.FeatureRegisterCheck) {
		if perr := s.offForEveryone(); perr != nil {
			return perr
		}
	}
	key := hex.EncodeToString(wh.WorkerPub)
	ipKey := ratelimit.IPKey(ip)
	s.mu.Lock()
	switch {
	case s.closed:
		s.mu.Unlock()
		return proto.NewError(proto.CodeWorkerOffline, "the Hub is shutting down")
	case s.live[key] != nil:
		s.mu.Unlock()
		return nil
	case len(s.live) < s.maxPending && s.perIP[ipKey] < s.maxPerIP:
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	if s.storedKey(wh.WorkerPub) {
		return nil
	}
	return errTooManyRegistering()
}

// offForEveryone is registration_disabled when no new registration can start
// on this Hub (the rule of newLogin): no provider registers and local Hub
// accounts do not apply. It does not depend on any Worker key.
func (s *Registrations) offForEveryone() *proto.Error {
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	provs, err := s.signIn.Providers(ctx)
	if err != nil {
		s.log.Error("registration: read the identity providers", "error", err.Error())
		return proto.NewError(proto.CodeInternal, "")
	}
	set, err := s.hubSettings(ctx)
	if err != nil {
		s.log.Error("registration: read the settings", "error", err.Error())
		return proto.NewError(proto.CodeInternal, "")
	}
	if len(provs.Registering) == 0 && (provs.OIDC || !set.LocalAccounts) {
		return proto.NewError(proto.CodeRegistrationDisabled, "Self-registration is not enabled on this Hub. Ask for an invitation code.")
	}
	return nil
}

// storedKey reports whether the Worker key has a filed request that waits
// for approval, or is a Worker.
func (s *Registrations) storedKey(pub []byte) bool {
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	if r, err := s.store.RegistrationRequestByKey(ctx, pub); err == nil && r.State == store.RegistrationAwaitingApproval &&
		r.Open(store.UnixMS(s.now())) {
		return true
	}
	_, err := s.store.WorkerByPub(ctx, pub)
	return err == nil
}

// regConn is one register connection.
type regConn struct {
	c       *Conn
	pub     []byte
	key     string // hex of pub
	current func() bool
	// base is the Hub's address for this connection.
	base string
	// login is the request in memory the connection shows; waitingFor is the
	// stored request it waits for.
	login      *regLogin
	waitingFor string
	// last is what the last register.pending said.
	last string
	// gone is closed when the Worker leaves (or speaks out of turn) while the
	// Hub holds the connection.
	gone     chan struct{}
	watching bool
	detach   func()
}

// Handle implements [ModeHandler] for register: it answers the Worker by its
// key and waits for the request to change, until the connection gets its
// answer or ends.
func (s *Registrations) Handle(ctx context.Context, c *Conn) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	rc := &regConn{c: c, pub: bytes.Clone(c.WorkerPub()), base: strings.TrimRight(s.baseURL(c.req), "/"), gone: make(chan struct{})}
	rc.key = hex.EncodeToString(rc.pub)
	rc.current = func() bool { return c.h.cfg.Identity.Admit(c.snap.Generation) }
	w, ok := s.attach(rc.key, rc.current, func() {
		cancel()
		_ = c.res.Channel.Close()
	})
	if !ok {
		return c.Reject(proto.NewError(proto.CodeWorkerOffline, "the Hub is shutting down"))
	}
	var once sync.Once
	rc.detach = func() { once.Do(func() { s.detach(rc.key, w) }) }
	defer rc.detach()
	for {
		done, err := s.step(ctx, rc)
		if done {
			return err
		}
		select {
		case <-w.wake:
		case <-rc.gone:
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}

// step decides what the connection is told now. It reports true when the
// connection got its answer.
func (s *Registrations) step(ctx context.Context, rc *regConn) (bool, error) {
	c := rc.c
	if done, err := s.decided(ctx, rc); done {
		return true, err
	}
	now := s.now()
	nowMS := store.UnixMS(now)
	if rc.waitingFor != "" {
		row, err := s.store.RegistrationRequestByID(ctx, rc.waitingFor)
		switch {
		case err != nil && !errors.Is(err, store.ErrRegistrationNotFound):
			return true, s.fail(c, "read the registration request", err)
		case err == nil && row.State == store.RegistrationAwaitingApproval && row.Open(nowMS):
			return s.awaitApproval(ctx, rc, row)
		case err == nil && row.State == store.RegistrationRejected:
			return true, c.Reject(errRegistrationRejected())
		case err == nil && row.State == store.RegistrationApproved:
			// Approved after the first look at the Worker rows: the
			// approval wrote the Worker in the same transaction.
			if done, err := s.decided(ctx, rc); done {
				return true, err
			}
		}
		return true, c.Reject(errRegistrationExpired())
	}
	row, err := s.store.RegistrationRequestByKey(ctx, rc.pub)
	switch {
	case errors.Is(err, store.ErrRegistrationNotFound):
	case err != nil:
		return true, s.fail(c, "read the registration request", err)
	case row.State == store.RegistrationAwaitingApproval && row.Open(nowMS):
		rc.waitingFor = row.ID
		return s.awaitApproval(ctx, rc, row)
	case row.State == store.RegistrationRejected && nowMS < row.DecidedAt+RegistrationLoginTTL.Milliseconds():
		return true, c.Reject(errRegistrationRejected())
	case row.State == store.RegistrationApproved:
		// As above: approved between the two reads.
		if done, err := s.decided(ctx, rc); done {
			return true, err
		}
	}
	return s.stepLogin(ctx, rc)
}

// decided answers a Worker key that the Hub has decided on: the signed revoke
// for a removed key, welcome for a Worker. It reports false when the key is
// neither.
func (s *Registrations) decided(ctx context.Context, rc *regConn) (bool, error) {
	c := rc.c
	if t, err := s.store.TombstoneByPub(ctx, rc.pub); err == nil {
		rc.detach()
		return true, c.revoke(ctx, t)
	} else if !errors.Is(err, store.ErrWorkerNotFound) {
		return true, s.fail(c, "read the tombstone", err)
	}
	if w, err := s.store.WorkerByPub(ctx, rc.pub); err == nil {
		rc.detach()
		return true, c.Welcome(ctx, w)
	} else if !errors.Is(err, store.ErrWorkerNotFound) {
		return true, s.fail(c, "read the Worker", err)
	}
	return false, nil
}

// awaitApproval shows the stored request that waits for approval.
func (s *Registrations) awaitApproval(ctx context.Context, rc *regConn, row store.RegistrationRequestRow) (bool, error) {
	if !rc.current() {
		// The Hub identity changed since the handshake: the Worker tries
		// again on a new connection.
		return true, rc.c.Reject(proto.NewError(proto.CodeBusy, "the Hub identity changed while the registration waited; try again in a moment"))
	}
	f := approvalFrame(ctx, rc.c, rc.base, row)
	f.ProviderName = s.providerName(ctx, row.ProviderID, row.LocalUserID != "")
	return s.show(rc, f)
}

// approvalFrame is the register.pending of a stored request that waits for
// approval: the account that signed in and the registration page of the
// request under base, the Hub's address for the connection c.
func approvalFrame(ctx context.Context, c *Conn, base string, row store.RegistrationRequestRow) proto.RegisterPending {
	account := row.Email
	if row.LocalUserID != "" {
		account = row.LocalUserID
		if name := c.h.cfg.OwnerName; name != nil {
			account = name(ctx, row.LocalUserID)
		}
	}
	f := proto.RegisterPending{
		Type: proto.TypeRegisterPending, RequestID: row.ID, RequestNonce: nonceText(row.Nonce),
		State: proto.RegisterAwaitingApproval, Identity: account, ApproveURL: base + RegisterPagePath(row.ID),
	}
	if row.ExpiresAt > 0 {
		f.RequestExpiresAt = requestDeadline(time.UnixMilli(row.ExpiresAt))
	}
	return f
}

// requestDeadline writes the deadline of a registration request for
// register.pending (RFC 3339, UTC, milliseconds).
func requestDeadline(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z07:00") }

// providerName is the display name of the identity provider id for
// register.pending; "" for a local Hub account, no provider yet, or one the
// Hub no longer lists.
func (s *Registrations) providerName(ctx context.Context, id string, local bool) string {
	if local || id == "" || s.signIn == nil {
		return ""
	}
	provs, err := s.signIn.Providers(ctx)
	if err != nil {
		return ""
	}
	for _, p := range provs.Registering {
		if p.ID == id {
			return p.Name
		}
	}
	return ""
}

// codeAnswer answers the code exchange of a pre-registration (epic E3, flow
// 4.3) on c with the registration request of the Worker key, in place of
// welcome: register.pending while the request waits for approval, otherwise
// registration_rejected or registration_expired. filed reports that the code
// has just moved the request to the key: the requests that wait for approval
// changed. The Worker then waits for the approval in the mode register,
// where the Hub answers by its key.
func (s *Registrations) codeAnswer(ctx context.Context, c *Conn, row store.RegistrationRequestRow, filed bool, codeID string) error {
	if filed {
		s.log.Info("pre-registration: the code moved the request to its Worker; it waits for approval", "request_id", row.ID,
			"invitation_id", codeID, "name", row.Name, "client_ip", row.SourceAddr)
		s.notify()
	}
	switch {
	case row.State == store.RegistrationAwaitingApproval && row.Open(store.UnixMS(s.now())):
		f := approvalFrame(ctx, c, strings.TrimRight(s.baseURL(c.req), "/"), row)
		f.ProviderName = s.providerName(ctx, row.ProviderID, row.LocalUserID != "")
		if perr := f.Check(); perr != nil {
			return s.fail(c, "build register.pending", perr)
		}
		return c.sendPending(f)
	case row.State == store.RegistrationRejected:
		return c.Reject(errRegistrationRejected())
	}
	return c.Reject(errRegistrationExpired())
}

// stepLogin shows the request in memory of the key, made now when it has
// none: the providers to choose from, then the sign-in.
func (s *Registrations) stepLogin(ctx context.Context, rc *regConn) (bool, error) {
	c := rc.c
	e := rc.login
	if e == nil {
		var perr *proto.Error
		if e, perr = s.newLogin(ctx, c, rc.key, rc.current); perr != nil {
			return true, c.Reject(perr)
		}
		rc.login = e
	}
	s.mu.Lock()
	switch {
	case e.filed:
		// Filed, and no longer open: its decision is the answer.
		s.mu.Unlock()
		rc.login, rc.waitingFor = nil, e.id
		return s.step(ctx, rc)
	case e.ended:
		perr := e.endErr
		s.mu.Unlock()
		return true, c.Reject(perr)
	case e.refusal != nil:
		perr := e.refusal
		e.refusal = nil
		s.mu.Unlock()
		return true, c.Reject(perr)
	}
	choose := e.providerID == "" && !e.local && e.method != store.RegistrationSignInPage
	s.mu.Unlock()
	if choose {
		if done, err := s.choose(ctx, rc, e); done {
			return true, err
		}
	}
	s.startSignIn(ctx, e)
	f, ok := s.loginFrame(rc, e)
	if !ok {
		// The request ended or changed meanwhile (its connection is woken),
		// or the Worker left during the start.
		return false, nil
	}
	s.mu.Lock()
	provider, local, deadline := e.providerID, e.local, e.deadline
	s.mu.Unlock()
	f.ProviderName = s.providerName(ctx, provider, local)
	if !deadline.IsZero() {
		f.RequestExpiresAt = requestDeadline(deadline)
	}
	return s.show(rc, f)
}

// choose asks the Worker which provider the person signs in with, when the
// Hub has several, and waits for register.choose until the request's time is
// over.
func (s *Registrations) choose(ctx context.Context, rc *regConn, e *regLogin) (bool, error) {
	c := rc.c
	provs, err := s.signIn.Providers(ctx)
	if err != nil {
		return true, s.fail(c, "read the identity providers", err)
	}
	if len(provs.Registering) == 0 {
		return true, c.Reject(proto.NewError(proto.CodeRegistrationDisabled, "Self-registration is not enabled on this Hub. Ask for an invitation code."))
	}
	if len(provs.Registering) > 1 && slices.Contains(c.res.Worker.Features, proto.FeatureRegisterPageChoice) {
		// The Worker has no screen to choose: the person chooses on the
		// Hub page, which the page sign-in names (loginFrame).
		s.mu.Lock()
		if e.providerID == "" {
			e.method, e.choices = store.RegistrationSignInPage, slices.Clone(provs.Registering)
		}
		s.mu.Unlock()
		return false, nil
	}
	if len(provs.Registering) > 1 {
		if err := c.sendPending(proto.RegisterPending{
			Type: proto.TypeRegisterPending, RequestID: e.id, RequestNonce: nonceText(e.nonce), State: proto.RegisterAwaitingLogin,
			Providers: provs.Registering,
		}); err != nil {
			return true, err
		}
		rc.last = ""
	}
	id := provs.Registering[0].ID
	if len(provs.Registering) > 1 {
		s.mu.Lock()
		deadline := e.deadline
		s.mu.Unlock()
		ch := c.res.Channel
		_ = ch.SetReadDeadline(deadline)
		body, err := proto.ReadFrame(ch, proto.StreamFrameLimit)
		_ = ch.SetReadDeadline(time.Time{})
		if err != nil {
			return true, nil // the Worker left, or the request's time is over
		}
		var f proto.RegisterChoose
		if err := json.Unmarshal(body, &f); err != nil {
			return true, c.Reject(proto.NewError(proto.CodeInvalidArgument, "expected a register.choose frame"))
		}
		if perr := f.Check(); perr != nil {
			return true, c.Reject(perr)
		}
		if !slices.ContainsFunc(provs.Registering, func(p proto.RegisterProvider) bool { return p.ID == f.ProviderID }) {
			return true, c.Reject(proto.NewError(proto.CodeInvalidArgument, "register.choose names a provider this Hub does not offer"))
		}
		id = f.ProviderID
	}
	s.mu.Lock()
	if e.providerID == "" {
		e.providerID = id
	}
	s.mu.Unlock()
	return false, nil
}

// loginFrame is the register.pending of the sign-in of e, false when e shows
// none.
func (s *Registrations) loginFrame(rc *regConn, e *regLogin) (proto.RegisterPending, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case e.ended || e.filed || e.refusal != nil:
	case e.method == store.RegistrationSignInPage:
		return proto.RegisterPending{
			Type: proto.TypeRegisterPending, RequestID: e.id, RequestNonce: nonceText(e.nonce), State: proto.RegisterAwaitingLogin,
			SignIn: &proto.RegisterSignIn{Method: proto.SignInPage, URL: rc.base + RegisterPagePath(e.id)},
		}, true
	case e.device != nil:
		return deviceFrame(e, e.device, s.now()), true
	}
	return proto.RegisterPending{}, false
}

// deviceFrame is the register.pending of a device sign-in: the provider's
// address and the sign-in code, valid for the seconds that are left.
func deviceFrame(e *regLogin, d *DeviceSignIn, now time.Time) proto.RegisterPending {
	return proto.RegisterPending{
		Type: proto.TypeRegisterPending, RequestID: e.id, RequestNonce: nonceText(e.nonce), State: proto.RegisterAwaitingLogin,
		SignIn: &proto.RegisterSignIn{
			Method: proto.SignInDevice, VerificationURI: d.VerificationURI, VerificationURIComplete: d.VerificationURIComplete,
			UserCode: d.UserCode, ExpiresIn: max(int64(d.Expiry.Sub(now)/time.Second), 1),
		},
	}
}

// show sends f unless the last register.pending said the same, then lets the
// connection wait.
func (s *Registrations) show(rc *regConn, f proto.RegisterPending) (bool, error) {
	if perr := f.Check(); perr != nil {
		return true, s.fail(rc.c, "build register.pending", perr)
	}
	said := pendingText(f)
	if said != rc.last {
		if err := rc.c.sendPending(f); err != nil {
			return true, err
		}
		rc.last = said
	}
	rc.watch()
	return false, nil
}

// watch watches the connection while the Hub holds it, once per connection.
func (rc *regConn) watch() {
	if rc.watching || rc.c.watch == nil {
		return
	}
	rc.watching = true
	gone := rc.gone
	rc.c.watch.watch(func() { close(gone) })
}

// pendingText is what a register.pending says, without the seconds that are
// left of a sign-in code.
func pendingText(f proto.RegisterPending) string {
	if f.SignIn != nil {
		si := *f.SignIn
		si.ExpiresIn = 0
		f.SignIn = &si
	}
	b, _ := json.Marshal(f)
	return string(b)
}

func nonceText(nonce []byte) string { return base64.RawURLEncoding.EncodeToString(nonce) }

// fail answers an internal error and logs it.
func (s *Registrations) fail(c *Conn, what string, err error) error {
	s.log.Error("registration: "+what, "error", err.Error())
	_ = c.Reject(proto.NewError(proto.CodeInternal, ""))
	return fmt.Errorf("register: %s: %w", what, err)
}
