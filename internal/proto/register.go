package proto

import (
	"encoding/base64"
	"net/url"
	"time"
)

// The frames of a Worker registration (epic E2, flows 4.2 and 4.3). The Hub
// sends register.pending inside the encrypted channel: after a handshake in
// the mode register, and in place of welcome after a code exchange whose code
// belongs to a pre-registration. The Hub that sends it is therefore
// authenticated. The Worker answers a list of providers with register.choose.
// The errors of a registration have the codes registration_disabled,
// signin_refused (with a reason), too_many_open_requests,
// registration_rejected, registration_expired and client_update_required.

// States of a registration request in register.pending.
const (
	// RegisterAwaitingLogin: nobody has signed in for the request yet. The
	// frame carries either the providers to choose from or the sign-in to
	// show.
	RegisterAwaitingLogin = "awaiting_login"
	// RegisterAwaitingApproval: the request was filed under the account that
	// signed in and waits for an approver. The frame carries the account and
	// the address of the request's registration page.
	RegisterAwaitingApproval = "awaiting_approval"
)

// Sign-in methods of register.pending.
const (
	// SignInDevice is the provider's device sign-in (RFC 8628), which the Hub
	// runs: the Worker shows the provider's address and the sign-in code.
	SignInDevice = "device"
	// SignInPage is the sign-in on a Hub page: the Worker shows its address.
	SignInPage = "page"
)

// Reasons of a refused sign-in: the member "reason" of the details of an
// error with the code signin_refused. A refusal is about the person; it does
// not change the sign-in method.
const (
	// SignInRefusedDomain: the e-mail address is not in a domain that may
	// register Workers.
	SignInRefusedDomain = "domain_not_allowed"
	// SignInRefusedEmailUnverified: the provider does not state that the
	// e-mail address is verified.
	SignInRefusedEmailUnverified = "email_not_verified"
	// SignInRefusedAtProvider: the person refused the sign-in at the provider.
	SignInRefusedAtProvider = "access_denied"
)

// registerNonceSize is the size of the request nonce (identity.ConfirmNonceSize).
const registerNonceSize = 32

// RegisterPending is the frame register.pending: the state of the Worker's
// registration request and what the Worker shows for it.
type RegisterPending struct {
	Type string `json:"type"`
	// RequestID names the request. RequestNonce is its public nonce, 32
	// bytes in base64url without padding: with the Hub root and the Worker
	// key the input of the confirmation code (identity.ConfirmCode).
	RequestID    string `json:"request_id"`
	RequestNonce string `json:"request_nonce"`
	// State is RegisterAwaitingLogin or RegisterAwaitingApproval.
	State string `json:"state"`
	// Providers are the identity providers to choose from (awaiting_login,
	// when the Hub has several): the Worker asks the person which one and
	// answers with register.choose. Exactly one of Providers and SignIn is set
	// in awaiting_login.
	Providers []RegisterProvider `json:"providers,omitempty"`
	// SignIn is the sign-in to show (awaiting_login).
	SignIn *RegisterSignIn `json:"signin,omitempty"`
	// Identity is the account that signed in: the e-mail address of the
	// sign-in, or the name of a local Hub account (awaiting_approval).
	Identity string `json:"identity,omitempty"`
	// ApproveURL is the registration page of the request, where a Hub user
	// may approve their own request with the confirmation code
	// (awaiting_approval).
	ApproveURL string `json:"approve_url,omitempty"`
	// ProviderName is the identity provider the person signs in or signed in
	// with ("" for a local Hub account or when not chosen yet), and
	// RequestExpiresAt (RFC 3339) when the request ends if nobody approves it
	// (D7, AND-30). Both are optional: an older Hub omits them and an older
	// Worker ignores them. RequestExpiresAt is the request's deadline, not the
	// lifetime of a device sign-in code (SignIn.ExpiresIn).
	ProviderName     string `json:"provider_name,omitempty"`
	RequestExpiresAt string `json:"request_expires_at,omitempty"`
}

// RegisterProvider is one identity provider a person may sign in with.
type RegisterProvider struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// RegisterSignIn is the sign-in the Worker shows. Method device carries the
// provider's address, optionally the address with the sign-in code in it,
// the sign-in code and its lifetime in seconds; method page carries the
// address of the Hub page.
type RegisterSignIn struct {
	Method                  string `json:"method"`
	VerificationURI         string `json:"verification_uri,omitempty"`
	VerificationURIComplete string `json:"verification_uri_complete,omitempty"`
	UserCode                string `json:"user_code,omitempty"`
	ExpiresIn               int64  `json:"expires_in,omitempty"`
	URL                     string `json:"url,omitempty"`
}

// RegisterChoose is the frame register.choose: the provider the person chose
// from the list of a register.pending.
type RegisterChoose struct {
	Type       string `json:"type"`
	ProviderID string `json:"provider_id"`
}

// Check validates the members the state and the sign-in method require.
// Every address must be an http or https URL with a host name and without
// credentials, because the Worker may open it in a browser.
func (f RegisterPending) Check() *Error {
	if f.Type != TypeRegisterPending {
		return badRegister("not a register.pending frame")
	}
	if f.RequestID == "" {
		return badRegister("register.pending lacks the request id")
	}
	if n, err := base64.RawURLEncoding.DecodeString(f.RequestNonce); err != nil || len(n) != registerNonceSize ||
		base64.RawURLEncoding.EncodeToString(n) != f.RequestNonce {
		return badRegister("the request nonce of register.pending is not 32 bytes in base64url")
	}
	if f.RequestExpiresAt != "" {
		if _, err := time.Parse(time.RFC3339, f.RequestExpiresAt); err != nil {
			return badRegister("the request deadline of register.pending is not an RFC 3339 time")
		}
	}
	if len(f.ProviderName) > 200 {
		return badRegister("the provider name of register.pending is too long")
	}
	switch f.State {
	case RegisterAwaitingLogin:
		if (len(f.Providers) == 0) == (f.SignIn == nil) {
			return badRegister("register.pending awaiting_login carries either the providers or the sign-in")
		}
		for _, p := range f.Providers {
			if p.ID == "" || p.Name == "" {
				return badRegister("a provider of register.pending lacks its id or name")
			}
		}
		if f.SignIn != nil {
			return f.SignIn.check()
		}
	case RegisterAwaitingApproval:
		if f.Identity == "" || !webURL(f.ApproveURL) {
			return badRegister("register.pending awaiting_approval lacks the account or the approval address")
		}
	default:
		return badRegister("register.pending has an unknown state")
	}
	return nil
}

func (s *RegisterSignIn) check() *Error {
	switch s.Method {
	case SignInDevice:
		if !webURL(s.VerificationURI) || s.UserCode == "" || s.ExpiresIn <= 0 ||
			(s.VerificationURIComplete != "" && !webURL(s.VerificationURIComplete)) {
			return badRegister("the device sign-in of register.pending lacks its address, code or lifetime")
		}
	case SignInPage:
		if !webURL(s.URL) {
			return badRegister("the page sign-in of register.pending lacks its address")
		}
	default:
		return badRegister("register.pending has an unknown sign-in method")
	}
	return nil
}

// Check validates a register.choose frame.
func (f RegisterChoose) Check() *Error {
	if f.Type != TypeRegisterChoose || f.ProviderID == "" {
		return badRegister("register.choose lacks the provider id")
	}
	return nil
}

func badRegister(msg string) *Error { return NewError(CodeInvalidArgument, msg) }

// webURL reports whether s is an absolute http or https URL with a host name
// and without credentials.
func webURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}
