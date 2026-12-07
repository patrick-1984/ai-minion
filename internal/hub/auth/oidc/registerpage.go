package oidc

import (
	"context"
	"crypto/subtle"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// The sign-in of a Worker registration on the Hub page (epic E2, H9, the
// fallback of Q6): when device login is not available, the machine shows the
// registration page of its request, and the person signs in there with the
// Hub's own OIDC login (authorization code with PKCE, state and nonce) and
// the purpose register. The state of such a sign-in carries the purpose and
// the request id. It is held in Hub memory, like the request it names, which
// waits for its sign-in in memory only: a restart forgets both.
//
// The callback verifies the ID token as a sign-in does, reads the e-mail
// claims from the ID token or, when it lacks them, from the provider's
// UserInfo answer for the same subject (claims.go), and checks them against
// the provider's list of domains that may register Workers
// ([CheckRegistrationEmail]). A sign-in that may register files the request
// through the [RegistrationPage] port; a refusal is told to the machine with
// its reason. It makes no Hub session and changes no existing one: no account,
// no role and no refresh token is written, and the tokens are dropped.

// PurposeRegister is the purpose of a sign-in made to register a Worker.
const PurposeRegister = "register"

// RegisterStartPath returns the address that starts the sign-in at the
// provider for the registration request requestID.
func RegisterStartPath(providerID, requestID string) string {
	return LoginPath(providerID) + "?purpose=" + PurposeRegister + "&request_id=" + url.QueryEscape(requestID)
}

// registerPagePath is the registration page of a request, where the answer
// of the sign-in leads back to.
func registerPagePath(requestID string) string { return "/register/" + url.PathEscape(requestID) }

// RegistrationIdentity is who signed in for a registration request: the
// provider, the identity at it and the verified e-mail address, lower case.
type RegistrationIdentity struct {
	ProviderID, Issuer, Subject, Email string
	// Config is the provider configuration that verified the sign-in.
	Config Config
}

// RegistrationPage is the registrations service as the sign-in on the Hub
// page uses it; the Hub module connects it ([Service.SetRegistrationPage]).
type RegistrationPage interface {
	// PageSignIn reports how the person signs in for the request with the
	// id: through the provider with providerID, or with a local Hub account
	// (local). ok is false when no request waits for a sign-in on the Hub
	// page under the id.
	PageSignIn(requestID string) (providerID string, local, ok bool)
	// PageProviders returns the providers the person chooses from on the
	// page, for a request whose Worker left the choice to it.
	PageProviders(requestID string) []proto.RegisterProvider
	// RegistrationDomains returns the provider's list of e-mail domains that
	// may register Workers.
	RegistrationDomains(ctx context.Context, cfg Config) ([]string, error)
	// RegistrationSignedIn files the request: who signed in for it. An error
	// with the code too_many_open_requests or registration_expired is shown
	// with its own sentence.
	RegistrationSignedIn(ctx context.Context, requestID string, who RegistrationIdentity) error
	// RegistrationRefused tells the machine of the request why the sign-in
	// may not register it; reason is proto.SignInRefusedDomain,
	// proto.SignInRefusedEmailUnverified or proto.SignInRefusedAtProvider.
	RegistrationRefused(ctx context.Context, requestID, reason string) error
}

// SetRegistrationPage enables the purpose register with p; nil disables it,
// and a start with that purpose is then refused.
func (s *Service) SetRegistrationPage(p RegistrationPage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.registration = p
}

func (s *Service) registrationPage() RegistrationPage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.registration
}

// maxRegisterPending bounds the started registration sign-ins and
// pre-registrations; a newer start for the same request replaces an older
// one, so there are never more registration sign-ins than requests that
// wait for a page sign-in.
const maxRegisterPending = 1024

// registerTx is a started registration sign-in, or with preregister the
// sign-in of a pre-registration (preregister.go), which names no request but
// the name typed for the machine.
type registerTx struct {
	requestID, providerID        string
	nonce, verifier, bindingHash string
	expiresAt                    time.Time
	preregister                  bool
	name                         string
}

// registerTable holds the started registration sign-ins by state hash.
type registerTable struct {
	mu sync.Mutex
	m  map[string]registerTx
}

func (t *registerTable) put(stateHash string, tx registerTx, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[string]registerTx{}
	}
	for k, v := range t.m {
		if !now.Before(v.expiresAt) || (tx.requestID != "" && v.requestID == tx.requestID) {
			delete(t.m, k)
		}
	}
	if len(t.m) >= maxRegisterPending {
		return false
	}
	t.m[stateHash] = tx
	return true
}

// take removes and returns the sign-in of a state: one use.
func (t *registerTable) take(stateHash string) (registerTx, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	tx, ok := t.m[stateHash]
	delete(t.m, stateHash)
	return tx, ok
}

// startRegister starts the sign-in at the provider id for the registration
// request named in the query (request_id). The request must wait for a
// sign-in on the Hub page through this provider.
func (s *Service) startRegister(w http.ResponseWriter, r *http.Request, id string) {
	requestID := r.URL.Query().Get("request_id")
	pages := s.registrationPage()
	if pages == nil || !ops.ValidUUIDv7(requestID) {
		s.errorPage(w, r, http.StatusNotFound, "Unknown registration", "This registration request does not exist on this Hub.")
		return
	}
	if !pageOffers(pages, requestID, id) {
		s.registerReply(w, http.StatusGone, registerGone, requestID)
		return
	}
	// The cookies of the sign-in are Secure on every Hub but a plain-http
	// loopback one (the session cookie policy): a browser on a plain-http
	// address drops them, so the sign-in could never finish there.
	if s.Secure(r) && strings.HasPrefix(strings.ToLower(s.BaseURL(r)), "http://") {
		s.registerReply(w, http.StatusForbidden, registerAnswer{Title: "HTTPS required",
			Message: "Signing in to register a Worker needs this Hub on an https address (MINION_PUBLIC_URL). Ask your administrator, or register the Worker with an invitation code.", Again: true}, requestID)
		return
	}
	// The sign-in starts only from a click on a Hub page: a browser that
	// another site (or a typed link) sent here is shown the registration
	// page, so that a provider that signs a person in without asking cannot
	// file a request under that person's account without their click. A
	// browser that sends no Fetch Metadata (a Hub on plain http) shows the
	// page as the Referer (the Hub's pages send it to their own origin
	// only); without a matching Referer (turned off in the browser, or a
	// proxy that rewrites Host) it confirms with a click on a start link
	// that holds the token of a SameSite=Strict cookie set with it.
	switch site := r.Header.Get("Sec-Fetch-Site"); {
	case site == "same-origin":
	case site != "":
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, registerPagePath(requestID), http.StatusSeeOther)
		return
	case fromPage(r, registerPagePath(requestID)), s.startConfirmed(r):
	default:
		s.confirmStart(w, r, id, requestID)
		return
	}
	s.startAtProvider(w, r, id, registerTx{requestID: requestID})
}

// startAtProvider records the sign-in tx in memory with the state, nonce,
// PKCE verifier and browser binding of a new sign-in at the provider id, and
// sends the browser there.
func (s *Service) startAtProvider(w http.ResponseWriter, r *http.Request, id string, tx registerTx) {
	ctx := r.Context()
	cfg, err := s.find(ctx, id)
	switch {
	case errors.Is(err, errUnknownProvider):
		s.errorPage(w, r, http.StatusNotFound, "Unknown sign-in method", "This sign-in method does not exist or is turned off.")
		return
	case err != nil:
		s.fail(w, r, "load providers", "", err)
		return
	}
	prov, err := s.provider(ctx, cfg)
	if err != nil {
		s.record(ctx, anonymousActor, "oidc:"+id, OutcomeFailed)
		s.fail(w, r, "discovery", id, err)
		return
	}
	state, err1 := randomString(32)
	nonce, err2 := randomString(32)
	binding, err3 := randomString(32)
	if err := errors.Join(err1, err2, err3); err != nil {
		s.fail(w, r, "random values", id, err)
		return
	}
	verifier := oauth2.GenerateVerifier()
	now := s.now()
	tx.providerID, tx.nonce, tx.verifier, tx.bindingHash, tx.expiresAt = id, nonce, verifier, store.HashValue(binding), now.Add(loginTxTTL)
	if !s.registers.put(store.HashValue(state), tx, now) {
		w.Header().Set("Retry-After", "60")
		s.errorPage(w, r, http.StatusTooManyRequests, "Too many sign-in attempts", "Wait a moment and try again.")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: BindingCookie, Value: binding, Path: "/auth/oidc",
		MaxAge: int(loginTxTTL / time.Second), HttpOnly: true,
		Secure: s.Secure(r), SameSite: http.SameSiteLaxMode,
	})
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, prov.AuthCodeURL(s.redirectURL(r), state, nonce, verifier), http.StatusFound)
}

// startCookie holds the token of the start link of a registration sign-in
// that a browser without Fetch Metadata confirms with a click.
const startCookie = "minion_register_start"

// startConfirmed reports whether r carries the token of the start cookie in
// its query (confirm): a same-site click on the start link of confirmStart.
func (s *Service) startConfirmed(r *http.Request) bool {
	c, err := r.Cookie(startCookie)
	tok := r.URL.Query().Get("confirm")
	return err == nil && c.Value != "" && tok != "" && subtle.ConstantTimeCompare([]byte(c.Value), []byte(tok)) == 1
}

// confirmStart answers a start that came without a sign of a click on a Hub
// page with a start link to click, bound to this browser by a SameSite=Strict
// cookie that another site's link does not carry.
func (s *Service) confirmStart(w http.ResponseWriter, r *http.Request, providerID, requestID string) {
	tok, err := randomString(32)
	if err != nil {
		s.fail(w, r, "random values", providerID, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: startCookie, Value: tok, Path: "/auth/oidc",
		MaxAge: int(loginTxTTL / time.Second), HttpOnly: true,
		Secure: s.Secure(r), SameSite: http.SameSiteStrictMode,
	})
	s.registerReply(w, http.StatusOK, registerAnswer{Title: "Sign in to register a Worker",
		Message: "Sign in with your account to register the Worker that showed you this address.",
		Start:   RegisterStartPath(providerID, requestID) + "&confirm=" + url.QueryEscape(tok)}, requestID)
}

// fromPage reports whether r was sent from the page at path on this Hub, by
// its Referer.
func fromPage(r *http.Request, path string) bool {
	u, err := url.Parse(r.Referer())
	return err == nil && u.Host != "" && u.Host == r.Host && u.Path == path
}

// registerCallback finishes a registration sign-in whose state matched. Every
// failure leaves the request waiting for another sign-in and makes no
// session.
func (s *Service) registerCallback(w http.ResponseWriter, r *http.Request, tx registerTx) {
	ctx := r.Context()
	target := "oidc:" + tx.providerID
	fail := func(status int, msg string) {
		s.record(ctx, anonymousActor, target, OutcomeFailed)
		s.registerReply(w, status, registerAnswer{Title: "Sign-in failed", Message: msg, Again: true}, tx.requestID)
	}
	if !s.now().Before(tx.expiresAt) {
		fail(http.StatusBadRequest, "The sign-in has expired. Start it again on the registration page.")
		return
	}
	c, err := r.Cookie(BindingCookie)
	if err != nil || subtle.ConstantTimeCompare([]byte(store.HashValue(c.Value)), []byte(tx.bindingHash)) != 1 {
		fail(http.StatusBadRequest, "The sign-in was started in another browser. Start it again in this one.")
		return
	}
	pages := s.registrationPage()
	if pages == nil {
		fail(http.StatusNotFound, "Registering a Worker is not available on this Hub.")
		return
	}
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		// The text of the provider's error is not shown or logged: it is
		// chosen by the sender of the URL. A refusal by the person is told
		// to the machine.
		if e == "access_denied" {
			s.registerRefused(w, r, pages, tx, proto.SignInRefusedAtProvider)
			return
		}
		fail(http.StatusBadGateway, "The identity provider did not sign you in. Try again, or ask your administrator.")
		return
	}
	code := q.Get("code")
	if code == "" {
		fail(http.StatusBadRequest, "The sign-in response has no authorization code.")
		return
	}
	if !pageOffers(pages, tx.requestID, tx.providerID) {
		s.registerReply(w, http.StatusGone, registerGone, tx.requestID)
		return
	}
	cfg, err := s.find(ctx, tx.providerID)
	if err != nil {
		fail(http.StatusNotFound, "This sign-in method does not exist or is turned off.")
		return
	}
	prov, err := s.provider(ctx, cfg)
	if err != nil {
		s.logger().Error("OIDC registration sign-in failed", "step", "discovery", "provider", cfg.ID, "error", err)
		fail(http.StatusBadGateway, "The Hub could not reach the identity provider. Try again later.")
		return
	}
	tokens, err := prov.Exchange(ctx, s.redirectURL(r), code, tx.verifier)
	if err != nil {
		s.logger().Error("OIDC registration sign-in failed", "step", "code exchange", "provider", cfg.ID, "error", err)
		fail(http.StatusBadGateway, "The Hub could not complete the sign-in with the identity provider. Try again later.")
		return
	}
	ident, err := prov.VerifyIDToken(ctx, tokens.IDToken, tx.nonce)
	if err != nil {
		s.logger().Warn("oidc: ID token refused", "provider", cfg.ID, "error", err)
		fail(http.StatusUnauthorized, "The ID token from the identity provider could not be verified.")
		return
	}
	ident, err = prov.withEmailClaims(ctx, ident, tokens.AccessToken)
	if err != nil {
		s.logger().Warn("oidc: e-mail claims of a registration not read", "provider", cfg.ID, "error", err)
		fail(http.StatusBadGateway, "The e-mail address of this account could not be read from the identity provider.")
		return
	}
	domains, err := pages.RegistrationDomains(ctx, cfg)
	if err != nil {
		s.logger().Error("OIDC registration sign-in failed", "step", "registration domains", "provider", cfg.ID, "error", err)
		fail(http.StatusInternalServerError, "The sign-in could not be completed. Nothing was changed.")
		return
	}
	email, _, reason := CheckRegistrationEmail(ident.Claims, domains)
	switch reason {
	case RegistrationEmailUnverified:
		s.registerRefused(w, r, pages, tx, proto.SignInRefusedEmailUnverified)
		return
	case RegistrationDomainNotAllowed:
		s.registerRefused(w, r, pages, tx, proto.SignInRefusedDomain)
		return
	}
	err = pages.RegistrationSignedIn(ctx, tx.requestID, RegistrationIdentity{
		ProviderID: cfg.ID, Issuer: ident.Issuer, Subject: ident.Subject, Email: email, Config: cfg,
	})
	switch {
	case err == nil:
		s.registerReply(w, http.StatusOK, registerAnswer{
			Title:   "Registration requested",
			Message: "Registration requested for " + email + ".",
			Filed:   true,
		}, tx.requestID)
	case proto.CodeOf(err) == proto.CodeTooManyOpenRequests:
		s.registerReply(w, http.StatusTooManyRequests, registerAnswer{Title: "Too many registration requests",
			Message: "This account already has the most registration requests that may wait for approval. Wait until one is decided, or sign in with another account.",
			Again:   true}, tx.requestID)
	case proto.CodeOf(err) == proto.CodeRegistrationExpired:
		s.registerReply(w, http.StatusGone, registerGone, tx.requestID)
	case proto.CodeOf(err) == proto.CodeSignInRefused:
		// The Hub stopped allowing the sign-in while it was filed; the
		// machine was told.
		s.refusedReply(w, tx, proto.SignInRefusedDomain)
	default:
		s.logger().Error("OIDC registration sign-in failed", "step", "file the request", "provider", cfg.ID, "error", err)
		fail(http.StatusInternalServerError, "The sign-in could not be completed. Nothing was changed.")
	}
}

// registerRefused tells the machine why the sign-in may not register it and
// answers with the reason.
func (s *Service) registerRefused(w http.ResponseWriter, r *http.Request, pages RegistrationPage, tx registerTx, reason string) {
	if err := pages.RegistrationRefused(r.Context(), tx.requestID, reason); err != nil {
		s.logger().Warn("oidc: refusal of a registration not told", "request_id", tx.requestID, "error", err)
	}
	s.refusedReply(w, tx, reason)
}

// refusedReply answers that the sign-in may not register the Worker.
func (s *Service) refusedReply(w http.ResponseWriter, tx registerTx, reason string) {
	s.registerReply(w, http.StatusForbidden, registerAnswer{Title: "Registration refused",
		Message: refusalText(reason) + " The Worker shows the reason. You can sign in with another account.", Again: true}, tx.requestID)
}

// refusalText is the sentence of a sign-in that may not register a Worker,
// for its reason.
func refusalText(reason string) string {
	switch reason {
	case proto.SignInRefusedDomain:
		return "The e-mail address of this account is not in a domain that may register Workers on this Hub."
	case proto.SignInRefusedEmailUnverified:
		return "The identity provider does not state that the e-mail address of this account is verified."
	case proto.SignInRefusedAtProvider:
		return "The sign-in was refused at the identity provider."
	}
	return "This account may not register a Worker on this Hub."
}

// registerAnswer is what the answer of a registration sign-in, or of a
// pre-registration, says.
type registerAnswer struct {
	Title, Message string
	// Filed: the request was filed and waits for approval.
	Filed bool
	// Again: the request still waits for a sign-in on its page.
	Again bool
	// Page is the registration page of the request, or the page of a
	// pre-registration.
	Page string
	// Start, when set, is the start link of the sign-in to click.
	Start string
	// Code, Command and Expires are the invitation code of a
	// pre-registration, shown once, the command that uses it and the end of
	// its validity.
	Code, Command, Expires string
}

// registerGone is the answer for a request that no longer waits for a
// sign-in on the Hub page.
var registerGone = registerAnswer{Title: "Registration not waiting",
	Message: "This registration request no longer waits for a sign-in. Start the registration on the Worker again."}

var registerTemplate = template.Must(template.New("register").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title><link rel="stylesheet" href="/static/minion.css"></head>
<body><main class="card auth-card"><h1>{{.Title}}</h1><p>{{.Message}}</p>{{if .Code}}
<p>Your registration code, shown only this once: <code data-preregister-code>{{.Code}}</code></p>
<p>Run this command on the new machine before {{.Expires}}:</p>
<p><code data-preregister-command>{{.Command}}</code></p>
<p>The machine then shows this account and a confirmation code, and waits for approval. A Hub admin approves it under Registration requests.</p>
<p>With a Hub account of your own, approve it on the registration page the machine shows; you are asked for the confirmation code the machine shows.</p>{{else if .Filed}}
<p>The Worker shows this account and a confirmation code, and waits for approval. A Hub admin approves it under Registration requests.</p>
<p>With a Hub account of your own, approve it on the registration page; you are asked for the confirmation code the Worker shows.</p>
<p><a class="btn" href="{{.Page}}">Open the registration page</a></p>{{else if .Start}}
<p><a class="btn" href="{{.Start}}">Sign in to register a Worker</a></p>{{else if .Again}}
<p><a class="btn" href="{{.Page}}">Back to the registration page</a></p>{{end}}</main></body></html>
`))

// registerReply renders the answer of a registration sign-in. It is never
// stored by a cache.
func (s *Service) registerReply(w http.ResponseWriter, status int, a registerAnswer, requestID string) {
	a.Page = registerPagePath(requestID)
	s.answerPage(w, status, a)
}

// answerPage renders a, which names its page. It is never stored by a cache.
func (s *Service) answerPage(w http.ResponseWriter, status int, a registerAnswer) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	// The answer is served at the callback address, which holds the
	// authorization code: it is never sent on as a referrer.
	w.Header().Set("Referrer-Policy", "no-referrer")
	// No other page may frame it: its start link and codes are clicked or
	// read only on the Hub's own page.
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
	w.WriteHeader(status)
	if err := registerTemplate.Execute(w, a); err != nil {
		s.logger().Error("render the registration sign-in answer", "error", err)
	}
}

// pageOffers reports whether the request waits for a sign-in on the Hub page
// through the provider id: the request's provider, or one of the providers
// the person chooses from there. Nothing is chosen until the sign-in files
// the request.
func pageOffers(pages RegistrationPage, requestID, id string) bool {
	if providerID, local, ok := pages.PageSignIn(requestID); ok {
		return !local && providerID == id
	}
	return slices.ContainsFunc(pages.PageProviders(requestID), func(p proto.RegisterProvider) bool { return p.ID == id })
}
