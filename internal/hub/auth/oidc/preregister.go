package oidc

import (
	"context"
	"crypto/subtle"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// The sign-in of a pre-registration (epic E3, flow 4.3, H9 with the purpose
// preregister): a person opens the Hub's public page /register, may type a
// name for the machine, and signs in with the Hub's own OIDC login
// (authorization code with PKCE, state and nonce) and the purpose
// preregister. The state of such a sign-in is held in Hub memory with the
// registration sign-ins (registerpage.go); it carries the name and no
// request, because the request is made only at the callback.
//
// The callback verifies the ID token as a sign-in does, reads the e-mail
// claims from the ID token or, when it lacks them, from the provider's
// UserInfo answer for the same subject (claims.go), and checks them against
// the provider's list of domains that may register Workers
// ([CheckRegistrationEmail]). A sign-in that may register files a request
// that waits for its machine through the [PreRegistration] port, and the
// answer shows the invitation code linked to it once, with the command that
// uses it. It makes no Hub session and changes no existing one. No REST, CLI
// or MCP operation pre-registers: an API key carries no OIDC sign-in.

// PurposePreRegister is the purpose of a sign-in made to pre-register a
// machine.
const PurposePreRegister = "preregister"

// PreRegisterPagePath is the Hub's public page where a pre-registration
// starts; the sign-in starts only from there.
const PreRegisterPagePath = "/register"

// PreRegisterStartPath is the start of the sign-in of a pre-registration at
// the provider; the page links to it (a link, not a form: the sign-in goes on
// to the provider's origin, which the pages' form-action does not allow), and
// adds the name typed for the machine as the query member name.
func PreRegisterStartPath(providerID string) string {
	return LoginPath(providerID) + "?purpose=" + PurposePreRegister
}

// PreRegistered is what the answer of a pre-registration shows once.
type PreRegistered struct {
	// Code is the invitation code linked to the request, and Command the one
	// line that uses it on the new machine.
	Code, Command string
	// ExpiresAt is the end of the code's validity.
	ExpiresAt time.Time
}

// PreRegistration is the registrations service as the pre-registration uses
// it; the Hub module connects it ([Service.SetPreRegistration]).
type PreRegistration interface {
	// RegistrationDomains returns the provider's list of e-mail domains that
	// may register Workers.
	RegistrationDomains(ctx context.Context, cfg Config) ([]string, error)
	// PreRegister files a request that waits for its machine under who, with
	// the name typed for the machine (may be empty), and returns its code
	// and the command for the Hub at hubURL. An error with the code
	// too_many_open_requests is shown with its own sentence.
	PreRegister(ctx context.Context, who RegistrationIdentity, name, hubURL string) (PreRegistered, error)
}

// SetPreRegistration enables the purpose preregister with p; nil disables
// it, and a start with that purpose is then refused.
func (s *Service) SetPreRegistration(p PreRegistration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.preregistration = p
}

func (s *Service) preRegistration() PreRegistration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.preregistration
}

// preRegisterUnavailable is the answer while the Hub pre-registers nothing.
const preRegisterUnavailable = "Registering a machine from the browser is not available on this Hub."

// startPreRegister starts the sign-in of a pre-registration at the provider
// id, with the name of the machine in the query (name, optional).
func (s *Service) startPreRegister(w http.ResponseWriter, r *http.Request, id string) {
	if s.preRegistration() == nil {
		s.errorPage(w, r, http.StatusNotFound, "Not available", preRegisterUnavailable)
		return
	}
	// The sign-in starts only from the page /register, as the sign-in of a
	// registration starts only from its page (registerpage.go).
	if site := r.Header.Get("Sec-Fetch-Site"); site != "same-origin" && (site != "" || !fromPage(r, PreRegisterPagePath)) {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, PreRegisterPagePath, http.StatusSeeOther)
		return
	}
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name != "" && !ops.ValidWorkerName(name) {
		s.preRegisterReply(w, http.StatusBadRequest, registerAnswer{Title: "Name not valid", Again: true,
			Message: fmt.Sprintf("The name of the machine may have at most %d bytes and no spaces, \":\" or control characters.", ops.MaxWorkerNameLen)})
		return
	}
	s.startAtProvider(w, r, id, registerTx{preregister: true, name: name})
}

// preRegisterCallback finishes the sign-in of a pre-registration whose state
// matched. Every failure files nothing and makes no session.
func (s *Service) preRegisterCallback(w http.ResponseWriter, r *http.Request, tx registerTx) {
	ctx := r.Context()
	target := "oidc:" + tx.providerID
	fail := func(status int, msg string) {
		s.record(ctx, anonymousActor, target, OutcomeFailed)
		s.preRegisterReply(w, status, registerAnswer{Title: "Sign-in failed", Message: msg, Again: true})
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
	pre := s.preRegistration()
	if pre == nil {
		fail(http.StatusNotFound, preRegisterUnavailable)
		return
	}
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		// The text of the provider's error is not shown or logged: it is
		// chosen by the sender of the URL.
		if e == "access_denied" {
			s.preRegisterRefused(w, r, tx, proto.SignInRefusedAtProvider)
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
	cfg, err := s.find(ctx, tx.providerID)
	if err != nil {
		fail(http.StatusNotFound, "This sign-in method does not exist or is turned off.")
		return
	}
	prov, err := s.provider(ctx, cfg)
	if err != nil {
		s.logger().Error("OIDC pre-registration sign-in failed", "step", "discovery", "provider", cfg.ID, "error", err)
		fail(http.StatusBadGateway, "The Hub could not reach the identity provider. Try again later.")
		return
	}
	tokens, err := prov.Exchange(ctx, s.redirectURL(r), code, tx.verifier)
	if err != nil {
		s.logger().Error("OIDC pre-registration sign-in failed", "step", "code exchange", "provider", cfg.ID, "error", err)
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
		s.logger().Warn("oidc: e-mail claims of a pre-registration not read", "provider", cfg.ID, "error", err)
		fail(http.StatusBadGateway, "The e-mail address of this account could not be read from the identity provider.")
		return
	}
	domains, err := pre.RegistrationDomains(ctx, cfg)
	if err != nil {
		s.logger().Error("OIDC pre-registration sign-in failed", "step", "registration domains", "provider", cfg.ID, "error", err)
		fail(http.StatusInternalServerError, "The sign-in could not be completed. Nothing was changed.")
		return
	}
	email, _, reason := CheckRegistrationEmail(ident.Claims, domains)
	switch reason {
	case RegistrationEmailUnverified:
		s.preRegisterRefused(w, r, tx, proto.SignInRefusedEmailUnverified)
		return
	case RegistrationDomainNotAllowed:
		s.preRegisterRefused(w, r, tx, proto.SignInRefusedDomain)
		return
	}
	res, err := pre.PreRegister(ctx, RegistrationIdentity{
		ProviderID: cfg.ID, Issuer: ident.Issuer, Subject: ident.Subject, Email: email,
	}, tx.name, strings.TrimSuffix(s.BaseURL(r), "/"))
	switch {
	case err == nil:
		s.preRegisterReply(w, http.StatusOK, registerAnswer{
			Title: "Register a machine", Message: "Signed in as " + email + ".",
			Code: res.Code, Command: res.Command, Expires: res.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC"),
		})
	case proto.CodeOf(err) == proto.CodeTooManyOpenRequests:
		s.preRegisterReply(w, http.StatusTooManyRequests, registerAnswer{Title: "Too many registration requests",
			Message: "This account already has the most registration requests that may wait for approval. Wait until one is decided, or sign in with another account.",
			Again:   true})
	default:
		s.logger().Error("OIDC pre-registration sign-in failed", "step", "file the request", "provider", cfg.ID, "error", err)
		fail(http.StatusInternalServerError, "The sign-in could not be completed. Nothing was changed.")
	}
}

// preRegisterRefused answers a sign-in that may not register a machine, with
// its reason.
func (s *Service) preRegisterRefused(w http.ResponseWriter, r *http.Request, tx registerTx, reason string) {
	s.record(r.Context(), anonymousActor, "oidc:"+tx.providerID, OutcomeDenied)
	s.preRegisterReply(w, http.StatusForbidden, registerAnswer{Title: "Registration refused",
		Message: refusalText(reason) + " You can sign in with another account.", Again: true})
}

// preRegisterReply renders the answer of a pre-registration, which leads
// back to the page /register.
func (s *Service) preRegisterReply(w http.ResponseWriter, status int, a registerAnswer) {
	a.Page = PreRegisterPagePath
	s.answerPage(w, status, a)
}
