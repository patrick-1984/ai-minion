package local

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/httpbody"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// AuditActionReauthFailed is the audit action of a failed re-authentication
// (contract section 8.5). It never counts as a passphrase failure.
const AuditActionReauthFailed = "hub_identity.reauth_failed"

// maxReauthBody bounds the body of a re-authentication request.
const maxReauthBody = 4 << 10

// ErrReauthUnavailable is returned by [Authenticator.CheckSessionPassword] for
// a session that did not sign in with a local password, or that acts as
// another user: a password proves nothing for it.
var ErrReauthUnavailable = errors.New("local: this session did not sign in with a local password")

// CheckSessionPassword is the password re-check of a signed-in session: the
// account password of the session's own user, checked with
// [Authenticator.Authenticate] and therefore behind the same rate limit and
// back-off as a login. It changes nothing on the session: it neither reads
// nor writes auth_at. [Handler.Reauth] raises the session with it; an
// operation that needs a credential check for one request alone
// (invitation_reveal) calls it directly. The password is never logged or
// audited.
//
// It returns nil when the password is right, [ErrReauthUnavailable],
// [ErrInvalidCredentials] (also when the identifier names another account
// than the session's), a [*RateLimitedError], or an internal error.
func (a *Authenticator) CheckSessionPassword(ctx context.Context, sess *session.Session, password string, ip netip.Addr) error {
	if sess == nil || sess.ActAs != nil || (sess.AuthMethod != "" && sess.AuthMethod != session.AuthMethodLocal) {
		return ErrReauthUnavailable
	}
	if password == "" {
		return ErrInvalidCredentials
	}
	user, err := a.Authenticate(ctx, Credentials{Identifier: sess.Username, Password: password, IP: ip})
	if err != nil {
		return err
	}
	if user.ID != sess.UserID {
		// The identifier named another account than the session's: never
		// accept it.
		return ErrInvalidCredentials
	}
	return nil
}

// reauthResponse is the success body of POST /auth/reauth.
type reauthResponse struct {
	AuthMethod string        `json:"auth_method"`
	AuthAt     ops.Timestamp `json:"auth_at"`
	ValidUntil ops.Timestamp `json:"valid_until"`
}

// Reauth handles POST /auth/reauth (contract section 8.1 item 2, local
// method): the account password of the session's own user is verified again,
// and only then are auth_at and auth_method of that same session updated. It
// sits behind the session middleware, so the session cookie and the CSRF
// token are required. A session that signed in through an identity provider
// cannot use it: the answer is reauth_unavailable and nothing changes.
func (h *Handler) Reauth(w http.ResponseWriter, r *http.Request) {
	sess, ok := session.FromContext(r.Context())
	if !ok {
		session.WriteError(w, proto.CodeUnauthenticated, "sign in first", nil)
		return
	}
	httpbody.Arm(w, r, h.BodyTimeout)
	r.Body = http.MaxBytesReader(w, r.Body, maxReauthBody)
	req, err := parseLogin(r)
	if err != nil || req.Password == "" {
		session.WriteError(w, proto.CodeInvalidArgument, "send the password", nil)
		return
	}
	err = h.Auth.CheckSessionPassword(r.Context(), sess, req.Password, h.ClientIP(r))
	var limited *RateLimitedError
	switch {
	case errors.Is(err, ErrReauthUnavailable):
		h.reauthFailed(r, sess, "unavailable")
		session.WriteError(w, proto.CodeReauthUnavailable, "this session did not sign in with a local password; re-authenticate with your identity provider", nil)
		return
	case errors.As(err, &limited):
		secs := int(limited.RetryAfter/time.Second) + 1
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		h.reauthFailed(r, sess, "rate_limited")
		session.WriteError(w, proto.CodeRateLimited, "too many attempts; retry later", map[string]any{"retry_after_seconds": secs})
		return
	case errors.Is(err, ErrInvalidCredentials):
		h.reauthFailed(r, sess, "credentials")
		session.WriteError(w, proto.CodeReauthRequired, "the password was not accepted", nil)
		return
	case err != nil:
		h.fail(w, "re-authenticate", err)
		return
	}
	at, err := h.Sessions.MarkAuthenticated(r.Context(), sess.ID, session.AuthMethodLocal)
	if err != nil {
		h.fail(w, "record the authentication", err)
		return
	}
	session.WriteJSON(w, http.StatusOK, reauthResponse{
		AuthMethod: session.AuthMethodLocal,
		AuthAt:     ops.Timestamp(at),
		ValidUntil: ops.Timestamp(at.Add(session.ReauthWindow)),
	})
}

// reauthFailed audits one failed re-authentication; the reason is a short
// class, never a credential.
func (h *Handler) reauthFailed(r *http.Request, sess *session.Session, reason string) {
	h.audit(r.Context(), sess.UserID, "method=local reason="+reason, AuditActionReauthFailed, OutcomeFailed)
}
