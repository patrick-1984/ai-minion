package web

// The registration page of a Worker (epic E2, W5; H9, P20, P24). A Worker
// that registers itself while device login is not available shows the
// address of the page of its request, /register/{id}; the address also tells
// a Hub user where to approve their own request. The page is public:
//
//   - while the request waits for a sign-in on the Hub page it shows nothing
//     about the client, only "Sign in to register a Worker": the Hub's OIDC
//     sign-in with the purpose register (oidc.RegisterStartPath), or on a
//     Hub without OIDC the name and password of a local Hub account (P20),
//     checked by the local login with its limits. Neither makes a session;
//   - once the request waits for approval, a visitor whose Hub session may
//     decide it (an admin, or the Hub user linked to the account that signed
//     in, D4) sees the request and the approval controls (P24): an admin the
//     confirmation code, Approve with the owner (D3, Q8) and Reject; another
//     user the field for the confirmation code the Worker shows (D5), Approve
//     and Reject. The decisions are the operations
//     registration_request_approve and registration_request_reject, run as
//     the signed-in user;
//   - every other visitor reads that a Hub admin approves the request, and a
//     visitor without a session is offered the Hub sign-in.
//
// The page shows nothing else of the Hub, and never the confirmation code or
// the nonce to a user who is not an admin.
//
// The page /register starts a pre-registration (epic E3, W9; flow 4.3): a
// field for the name of the machine and "Sign in and get a code", the Hub's
// OIDC sign-in with the purpose preregister at a provider through which
// Workers may register. The answer of that sign-in shows the code once, with
// the command (oidc/preregister.go). Until the build switch of epic E3 is
// on, the Hub does not serve the page.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/local"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/oidc"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/httpbody"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/ratelimit"
)

// pathRegister is the prefix of the registration pages.
const pathRegister = "/register"

// maxRegisterFormBytes bounds the forms of the registration page.
const maxRegisterFormBytes = 8 << 10

// registerPagePath is the registration page of a request.
func registerPagePath(id string) string { return pathRegister + "/" + url.PathEscape(id) }

// RegistrationRequests is the registrations service as the registration page
// uses it; *workers.Registrations implements it.
type RegistrationRequests interface {
	// PageSignIn reports how the person signs in for the request with the
	// id while it waits for a sign-in on the Hub page.
	PageSignIn(requestID string) (providerID string, local, ok bool)
	// PageProviders returns the providers to choose from on the page, while
	// the request's Worker leaves the choice to it.
	PageProviders(requestID string) []proto.RegisterProvider
	// SignedIn files the request: who signed in for it.
	SignedIn(ctx context.Context, requestID string, who workers.SignInIdentity) error
}

var _ RegistrationRequests = (*workers.Registrations)(nil)

// RegistrationPasswords checks the name and password of a local Hub account
// with the local login and its limits; *local.Authenticator implements it.
type RegistrationPasswords interface {
	Authenticate(ctx context.Context, c local.Credentials) (store.UserRow, error)
}

var _ RegistrationPasswords = (*local.Authenticator)(nil)

// RegistrationLimiter applies the register_page policy; *ratelimit.Limiter
// implements it.
type RegistrationLimiter interface {
	Allow(policy ratelimit.Policy, ip netip.Addr, target string) (bool, time.Duration)
}

// RegistrationPages connects the registration page to the Hub.
type RegistrationPages struct {
	Requests  RegistrationRequests
	Passwords RegistrationPasswords
	// Limiter applies the register_page policy by client address; nil
	// applies none.
	Limiter RegistrationLimiter
	// ClientIP returns the client address of a request.
	ClientIP func(r *http.Request) netip.Addr
	// EffectiveHTTPS reports whether the browser's request arrived over
	// HTTPS (directly or through a trusted proxy): the local account form,
	// which takes a Hub password, is offered and accepted only then. nil
	// checks nothing (tests).
	EffectiveHTTPS func(r *http.Request) bool
	// Changes follows the event registration_request of the Hub's event
	// feed as the signed-in user of r, for the live refresh of the menu
	// "Registration requests" (page_registrations.go): the channel receives
	// a value after each one and is closed when the feed ends. nil follows
	// the event feed in process, through the caller of the admin pages.
	Changes func(ctx context.Context, r *http.Request) (<-chan struct{}, error)
	// PreRegisterProviders returns the identity providers through which a
	// machine may be pre-registered on the page /register (epic E3); nil
	// serves no such page.
	PreRegisterProviders func(ctx context.Context) ([]proto.RegisterProvider, error)
}

var registrationPages atomic.Pointer[RegistrationPages]

// SetRegistrationPages connects the registration page (the Hub module passes
// the registrations service and the local login once self-registration is
// enabled). nil disconnects it; without it the page answers not found. The
// returned function disconnects p again, but only while it is still the
// connected one (as for [SetPublicURL]).
func SetRegistrationPages(p *RegistrationPages) (release func()) {
	if p == nil {
		registrationPages.Store(nil)
		return func() {}
	}
	registrationPages.Store(p)
	return func() { registrationPages.CompareAndSwap(p, nil) }
}

func (p *RegistrationPages) clientIP(r *http.Request) netip.Addr {
	if p.ClientIP == nil {
		return netip.Addr{}
	}
	return p.ClientIP(r)
}

// allow applies the register_page policy by client address.
func (p *RegistrationPages) allow(r *http.Request) bool {
	if p.Limiter == nil {
		return true
	}
	ok, _ := p.Limiter.Allow(ratelimit.PolicyRegisterPage, p.clientIP(r), "")
	return ok
}

// registrationPagesFor returns the connected registration page for the
// request id of r, or nil when the page is not served for it.
func registrationPagesFor(r *http.Request) (*RegistrationPages, string) {
	id := r.PathValue("id")
	p := registrationPages.Load()
	if p == nil || p.Requests == nil || !ops.ValidUUIDv7(id) {
		return nil, ""
	}
	return p, id
}

// Sentences of the registration page.
const (
	registerGoneText = "This registration request no longer waits for a sign-in. Start the registration on the Worker again."
	registerBusyText = "Too many requests from this address. Wait a moment and try again."
)

// RegisterView is what register.html sees as .Data.
type RegisterView struct {
	ID string
	// SignIn: the request waits for a sign-in on this page. StartURL starts
	// the sign-in at the identity provider; with Local the form of a local
	// Hub account posts to SignInURL instead.
	SignIn   bool
	StartURL string
	// Choices are the providers to choose from, each with the address that
	// starts the sign-in there, when the Worker leaves the choice to the page.
	Choices   []RegisterChoice
	Local     bool
	SignInURL string
	// LocalNeedsHTTPS: the local account form is not offered, because the
	// page was not opened over HTTPS.
	LocalNeedsHTTPS bool
	// Request is the request with its approval controls, for a session
	// that may decide it; nil otherwise.
	Request *RegisterRequestView
	// LoginURL is the Hub sign-in that returns to this page, for a visitor
	// without a session.
	LoginURL string
	// CSRF is the token of the session cookie the browser holds, also of a
	// session whose idle time ran out: the session layer asks for it on the
	// post of the local sign-in whenever the browser sends a cookie.
	CSRF string
}

// RegisterRequestView is a request that waits for approval, as the
// signed-in user may decide it.
type RegisterRequestView struct {
	ID, WorkerName, Platform, SourceAddress string
	// Account is the account that signed in: the e-mail address, or the
	// Hub user of a local account.
	Account            string
	Requested, Expires string
	// Fingerprint is the fingerprint of the Worker key, FingerprintWords its
	// words.
	Fingerprint, FingerprintWords string
	// Admin: the user decides as an admin, with a click and the confirmation
	// code shown; ConfirmationCode is set only then.
	Admin            bool
	ConfirmationCode string
	// OwnerName is the Hub user linked to the account, who owns the Worker;
	// empty when the admin chooses the owner from Owners.
	OwnerName string
	Owners    []Choice
	// ApproveURL and RejectURL are the posts of the decisions.
	ApproveURL, RejectURL string
}

// RegisterChoice is one identity provider to choose on the registration page.
type RegisterChoice struct {
	Name     string
	StartURL string
}

// RegisterRequested is what the answer of a local account sign-in shows.
type RegisterRequested struct {
	Account  string
	LoginURL string
}

// registerHTTPSText says why the local account form is not used over plain
// HTTP.
const registerHTTPSText = "A Hub password is taken only over HTTPS. Open this page through the Hub's https address, " +
	"or ask a Hub administrator for an invitation code."

// https reports whether r may carry a Hub password.
func (p *RegistrationPages) https(r *http.Request) bool {
	return p.EffectiveHTTPS == nil || p.EffectiveHTTPS(r)
}

func registerPageData(r *http.Request) (any, error) {
	p, id := registrationPagesFor(r)
	if p == nil {
		return nil, ErrNotFound()
	}
	if !p.allow(r) {
		return nil, &StatusError{Code: http.StatusTooManyRequests, Message: registerBusyText}
	}
	d := RegisterView{ID: id}
	if providerID, isLocal, ok := p.Requests.PageSignIn(id); ok {
		d.SignIn, d.Local = true, isLocal
		if isLocal && !p.https(r) {
			d.LocalNeedsHTTPS = true
		} else if isLocal {
			d.SignInURL = registerPagePath(id) + "/signin"
			if c, err := r.Cookie(session.CookieName); err == nil && c.Value != "" {
				d.CSRF = session.CSRFToken(c.Value)
			}
		} else {
			d.StartURL = oidc.RegisterStartPath(providerID, id)
		}
		return d, nil
	}
	if provs := p.Requests.PageProviders(id); len(provs) > 0 {
		d.SignIn = true
		for _, pr := range provs {
			d.Choices = append(d.Choices, RegisterChoice{Name: pr.Name, StartURL: oidc.RegisterStartPath(pr.ID, id)})
		}
		return d, nil
	}
	u, ok := userOf(r)
	if sess, _ := session.FromContext(r.Context()); !ok || sess.MustChangePassword {
		// A session that must change its password first sees no request:
		// the Hub sign-in leads to the password change.
		d.LoginURL = pathLogin + "?next=" + url.QueryEscape(registerPagePath(id))
		return d, nil
	}
	c, err := adminCaller()
	if err != nil {
		return d, nil
	}
	if d.Request, err = registerRequestOf(r, c, u, id); err != nil {
		return nil, pageError(err)
	}
	return d, nil
}

// registerRequestOf returns the request with the id when it waits for
// approval and the user may decide it, else nil.
func registerRequestOf(r *http.Request, c OpCaller, u pageUser, id string) (*RegisterRequestView, error) {
	views, err := registrationViews(r, c, u, registerPagePath)
	if err != nil {
		return nil, err
	}
	for i := range views {
		if views[i].ID == id {
			return &views[i], nil
		}
	}
	return nil, nil
}

// registrationViews returns the requests that wait for approval and that the
// user may decide, with their approval controls; the decisions post to
// base(id) + "/approve" and "/reject". The list operation decides which
// requests the user sees, and gives the confirmation code to admins only.
func registrationViews(r *http.Request, c OpCaller, u pageUser, base func(id string) string) ([]RegisterRequestView, error) {
	var res ops.RegistrationRequestListResult
	if err := c.CallOp(r, ops.OpRegistrationRequestList, ops.RegistrationRequestListArgs{}, &res); err != nil {
		return nil, err
	}
	names := map[string]string{u.ID: u.Username}
	var users []ops.UserInfo
	if u.Admin && len(res.Requests) > 0 {
		var list ops.UsersListResult
		if err := c.CallOp(r, ops.OpUsersList, ops.UsersListArgs{}, &list); err == nil {
			users = list.Users
			for _, x := range users {
				names[x.ID] = x.Username
			}
		}
	}
	nameOf := func(id string) string {
		if n := names[id]; n != "" {
			return n
		}
		return id
	}
	out := make([]RegisterRequestView, 0, len(res.Requests))
	for _, q := range res.Requests {
		v := RegisterRequestView{
			ID: q.ID, WorkerName: q.WorkerName, Platform: q.Platform, SourceAddress: q.SourceAddress,
			Requested: formatTime(&q.CreatedAt, ""), Expires: formatTime(&q.ExpiresAt, ""),
			Fingerprint: q.WorkerFingerprint, FingerprintWords: identity.Fingerprint(q.WorkerFingerprint).Words(),
			Admin: u.Admin, ApproveURL: base(q.ID) + "/approve", RejectURL: base(q.ID) + "/reject",
		}
		if u.Admin {
			v.ConfirmationCode = q.ConfirmationCode
		}
		v.Account = q.Identity.Email
		if v.Account == "" && q.LinkedUserID != "" {
			v.Account = "Hub account " + nameOf(q.LinkedUserID)
		}
		switch {
		case !u.Admin:
		case q.LinkedUserID != "":
			v.OwnerName = nameOf(q.LinkedUserID)
		default:
			v.Owners = ownerChoices(u, users)
		}
		out = append(out, v)
	}
	return out, nil
}

// ownerChoices are the active Hub users an admin may choose as the owner of a
// Worker whose account is linked to no Hub user, the admin preselected.
func ownerChoices(u pageUser, users []ops.UserInfo) []Choice {
	out := []Choice{{Value: u.ID, Label: u.Username + " (you)", Selected: true}}
	for _, x := range users {
		if x.Active && x.ID != u.ID {
			out = append(out, Choice{Value: x.ID, Label: x.Username})
		}
	}
	return out
}

// PreRegisterView is what preregister.html sees as .Data.
type PreRegisterView struct {
	// Purpose is the purpose of the sign-in the form starts.
	Purpose string
	// Providers are the sign-ins to start, one button each; none means that
	// no machine can be pre-registered on this Hub.
	Providers []PreRegisterProvider
}

// PreRegisterProvider is the sign-in at one provider: the form is sent to
// StartURL, the button says Label.
type PreRegisterProvider struct {
	StartURL, Label string
}

func preRegisterPageData(r *http.Request) (any, error) {
	p := registrationPages.Load()
	if p == nil || p.PreRegisterProviders == nil {
		return nil, ErrNotFound()
	}
	if !p.allow(r) {
		return nil, &StatusError{Code: http.StatusTooManyRequests, Message: registerBusyText}
	}
	provs, err := p.PreRegisterProviders(r.Context())
	if err != nil {
		return nil, err
	}
	d := PreRegisterView{Purpose: oidc.PurposePreRegister}
	for _, pr := range provs {
		label := "Sign in and get a code"
		if len(provs) > 1 {
			label = "Sign in with " + pr.Name + " and get a code"
		}
		d.Providers = append(d.Providers, PreRegisterProvider{StartURL: oidc.LoginPath(pr.ID), Label: label})
	}
	return d, nil
}

// registerPreRegisterPage adds the page /register to reg.
func registerPreRegisterPage(reg *Registry) {
	must(reg.RegisterPage(Page{Pattern: pathRegister, Title: "Register a machine", Template: "preregister.html", Public: true,
		Data: preRegisterPageData}))
}

var registerFragments = fragments("register.html")

// handleRegisterSignIn signs a local Hub account in for the request (P20) and
// files it. It makes no session.
func handleRegisterSignIn(w http.ResponseWriter, r *http.Request) {
	p, id := registrationPagesFor(r)
	if p == nil {
		http.NotFound(w, r)
		return
	}
	if !p.allow(r) {
		writeResultError(w, registerBusyText)
		return
	}
	httpbody.Arm(w, r, adminFormBodyTimeout)
	r.Body = http.MaxBytesReader(w, r.Body, maxRegisterFormBytes)
	if err := r.ParseForm(); err != nil {
		writeResultError(w, "The form could not be read.")
		return
	}
	if err := httpbody.Drain(r); err != nil {
		writeResultError(w, "The form could not be read.")
		return
	}
	if _, isLocal, ok := p.Requests.PageSignIn(id); !ok || !isLocal || p.Passwords == nil {
		writeResultError(w, registerGoneText)
		return
	}
	if !p.https(r) {
		writeResultError(w, registerHTTPSText)
		return
	}
	name, password := strings.TrimSpace(r.PostFormValue("username")), r.PostFormValue("password")
	if name == "" || password == "" {
		writeResultError(w, "Type the user name (or e-mail) and the password of your Hub account.")
		return
	}
	user, err := p.Passwords.Authenticate(r.Context(), local.Credentials{Identifier: name, Password: password, IP: p.clientIP(r)})
	var limited *local.RateLimitedError
	switch {
	case errors.As(err, &limited):
		writeResultError(w, fmt.Sprintf("Too many sign-in attempts. Try again in %d seconds.", int(limited.RetryAfter/time.Second)+1))
		return
	case errors.Is(err, local.ErrInvalidCredentials):
		writeResultError(w, "The user name or the password is wrong.")
		return
	case err != nil:
		writeResultError(w, "The sign-in could not be completed. Nothing was changed.")
		return
	case user.MustChangePassword:
		writeResultError(w, "This Hub account has a temporary password. Sign in to the Hub and change it first, then register the Worker.")
		return
	}
	err = p.Requests.SignedIn(r.Context(), id, workers.SignInIdentity{LocalUserID: user.ID})
	switch {
	case err == nil:
		writeFragmentTemplate(w, registerFragments(), "register_requested", RegisterRequested{
			Account: user.Username, LoginURL: pathLogin + "?next=" + url.QueryEscape(registerPagePath(id)),
		})
	case proto.CodeOf(err) == proto.CodeTooManyOpenRequests:
		writeResultError(w, "This account already has the most registration requests that may wait for approval. Wait until one is decided.")
	case errors.Is(err, workers.ErrRegistrationNotWaiting), proto.CodeOf(err) == proto.CodeRegistrationExpired:
		writeResultError(w, registerGoneText)
	default:
		writeResultError(w, "The registration could not be completed. Nothing was changed.")
	}
}

// registerDecided replaces the approval controls with the outcome of a
// decision.
func registerDecided(w http.ResponseWriter, text string) {
	h := w.Header()
	h.Set("HX-Retarget", "#register-decision")
	h.Set("HX-Reswap", "innerHTML")
	writeFragmentTemplate(w, registerFragments(), "register_decided", text)
}

// Sentences of a decision on a registration request.
const (
	registrationApprovedText = "Approved. The Worker is registered and connects within moments."
	registrationRejectedText = "Rejected. The Worker shows that its registration request was rejected."
)

// approveRegistration runs registration_request_approve with the form of the
// approval controls (the request in the path). It reports whether the
// request was approved, and otherwise the sentence of the refusal.
func approveRegistration(r *http.Request, c OpCaller) (refusal string, ok bool) {
	args := ops.RegistrationRequestApproveArgs{
		ID: r.PathValue("id"), WorkerFingerprint: r.PostFormValue("worker_fingerprint"),
		ConfirmationCode: strings.TrimSpace(r.PostFormValue("confirmation_code")), OwnerID: r.PostFormValue("owner_id"),
	}
	var res ops.RegistrationRequestApproveResult
	if err := c.CallOp(r, ops.OpRegistrationRequestApprove, args, &res); err != nil {
		return approveFailureText(err), false
	}
	return "", true
}

func handleRegisterApprove(w http.ResponseWriter, r *http.Request, c OpCaller, _ pageUser) {
	if text, ok := approveRegistration(r, c); !ok {
		writeResultError(w, text)
		return
	}
	registerDecided(w, registrationApprovedText)
}

// approveFailureText is the sentence for a refused approval: a wrong
// confirmation code says how many attempts are left.
func approveFailureText(err error) string {
	var oe *OpError
	if errors.As(err, &oe) && oe.Code == string(proto.CodeConfirmationCodeWrong) {
		text := "The confirmation code does not match the one the Worker shows."
		if n, ok := oe.Details["attempts_left"].(float64); ok {
			text += fmt.Sprintf(" Attempts left: %d.", int(n))
		}
		return text
	}
	return failureText(err)
}

func handleRegisterReject(w http.ResponseWriter, r *http.Request, c OpCaller, _ pageUser) {
	var res ops.WriteResult
	args := ops.RegistrationRequestRejectArgs{WriteArgs: newWriteArgs(), ID: r.PathValue("id")}
	if err := c.CallOp(r, ops.OpRegistrationRequestReject, args, &res); err != nil {
		writeResultError(w, failureText(err))
		return
	}
	if res.Outcome != "" && res.Outcome != ops.OutcomeDelivered {
		writeResultError(w, "The change was not applied"+reasonSuffix(res.Reason)+".")
		return
	}
	registerDecided(w, registrationRejectedText)
}

// registerRegistrationPages adds the registration page and its posts to reg.
func registerRegistrationPages(reg *Registry) {
	must(reg.RegisterPage(Page{Pattern: pathRegister + "/{id}", Title: "Register a Worker", Template: "register.html", Public: true,
		Data: registerPageData}))
	// The sign-in of a local account is posted by a visitor without a
	// session: like the login, it is refused when another site caused it.
	must(reg.RegisterRoute(Route{Pattern: "POST " + pathRegister + "/{id}/signin", Public: true,
		Handler: http.NewCrossOriginProtection().Handler(http.HandlerFunc(handleRegisterSignIn))}))
	must(reg.RegisterRoute(Route{Pattern: "POST " + pathRegister + "/{id}/approve", Handler: userRoute(handleRegisterApprove)}))
	must(reg.RegisterRoute(Route{Pattern: "POST " + pathRegister + "/{id}/reject", Handler: userRoute(handleRegisterReject)}))
}

func init() {
	registerRegistrationPages(DefaultRegistry)
	// Until the build switch of epic E3 is on, the Hub serves no
	// pre-registration page.
	if proto.PreRegisterEnabled {
		registerPreRegisterPage(DefaultRegistry)
	}
}
