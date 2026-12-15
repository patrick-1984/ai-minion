package oidc

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Re-authentication of a signed-in session through the identity provider
// (docs/architecture/proposals/hub-identity-v2.md, section 8.1 item 2).
//
// The Hub starts a new authorization request with max_age=0 and prompt=login
// and keeps a one-time state, nonce and PKCE verifier bound to the session. The
// callback verifies the ID token as a sign-in does and, in addition, requires
// an auth_time claim that is not earlier than the moment the request started
// (with [authTimeSkew] of clock allowance) and the same subject as the
// session. Only then are auth_at and auth_method of that same session updated.
// Every other outcome is reauth_unavailable and updates nothing: a provider
// that returns no auth_time, ignores max_age, returns another subject, or a
// state that is unknown, expired or used is never a fresh credential check.
//
// A re-authentication started with the purpose reveal and the id of one
// invitation (invitation_reveal, H24) shows the code of that invitation
// instead: the callback applies the same checks, then asks the
// [InvitationRevealer] for the code and renders it in its own answer, with
// Cache-Control: no-store, and only while the session that started it is
// still valid. It neither reads nor writes auth_at, so it raises nothing, and
// its state, used once, shows no other invitation.

// ReauthStartPath is the endpoint that starts a re-authentication.
const ReauthStartPath = "/auth/reauth/oidc"

// ReauthPurposeReveal is the purpose of a re-authentication made to show the
// code of one invitation.
const ReauthPurposeReveal = "reveal"

// RevealStartPath returns the address that starts the re-authentication for
// the invitation invitationID: a POST of the signed-in session, as for
// [ReauthStartPath], whose answer names the identity provider's page.
func RevealStartPath(invitationID string) string {
	return ReauthStartPath + "?purpose=" + ReauthPurposeReveal + "&invitation_id=" + url.QueryEscape(invitationID)
}

// revealBackPath is the page the answer of a reveal links back to: the
// Invitations page of the Hub.
const revealBackPath = "/invitations"

// InvitationRevealer shows the code of an unused invitation to a user who has
// just re-authenticated for it. It decides whether that user may see it (the
// creator or an admin; an unused, valid code) and audits the reveal. It
// returns the code in its display form MN-XXXX-XXXX, or an error that carries
// a proto code (not_found, conflict, forbidden). It reads the code only
// while the session sessionID that started the re-authentication is still
// live, in the same store step (forbidden otherwise).
type InvitationRevealer interface {
	RevealInvitationCode(ctx context.Context, userID, sessionID, invitationID string) (string, error)
}

// SetInvitationRevealer enables the purpose reveal with r; nil disables it,
// and a start with that purpose is then refused as reauth_unavailable.
func (s *Service) SetInvitationRevealer(r InvitationRevealer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revealer = r
}

func (s *Service) invitationRevealer() InvitationRevealer {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revealer
}

// RevealPanelFunc renders, for the answer page of a reveal that userID made,
// the QR code of the code with the panel that waits for the devices that use
// it (the Hub provides it, with web.RevealPanel). It returns "" when it has
// nothing to show; the page then shows the code alone.
type RevealPanelFunc func(r *http.Request, userID, invitationID, code string) template.HTML

// SetRevealPanel makes the answer of a reveal show the QR code of the code
// with f; nil shows the code alone.
func (s *Service) SetRevealPanel(f RevealPanelFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revealPanel = f
}

func (s *Service) revealPanelFunc() RevealPanelFunc {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revealPanel
}

// ReauthResultPath is the page the callback sends the browser to; the query
// parameter reauth is "ok" or "unavailable".
const ReauthResultPath = "/admin/identity"

// AuditActionReauthFailed is the audit action of a failed re-authentication.
const AuditActionReauthFailed = "hub_identity.reauth_failed"

const (
	// authTimeSkew is the clock allowance around auth_time.
	authTimeSkew = 60 * time.Second
	// reauthTTL is how long a started re-authentication may wait.
	reauthTTL = 10 * time.Minute
	// maxReauthPending bounds the table.
	maxReauthPending = 256
)

type reauthTx struct {
	sessionID, userID, providerID string
	issuer, subject               string
	nonce, verifier, bindingHash  string
	startedAt, expiresAt          time.Time
	// purpose is "" for the re-authentication of the session, or
	// [ReauthPurposeReveal] with the invitation it was made for.
	purpose, invitationID string
}

type reauthTable struct {
	mu   sync.Mutex
	m    map[string]reauthTx // by state hash
	used map[string]usedReauth
}

// usedReauth remembers a consumed state for reauthTTL so that a replay is
// recognized as a re-authentication and answered as one.
type usedReauth struct {
	userID, purpose string
	expires         time.Time
}

// reauthCookiePrefix marks the binding cookie of a re-authentication, so a
// callback whose state is unknown (restart, expiry) is still recognized.
const reauthCookiePrefix = "r."

func (t *reauthTable) put(stateHash string, tx reauthTx, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.m == nil {
		t.m = map[string]reauthTx{}
	}
	for k, v := range t.m {
		if !now.Before(v.expiresAt) || v.sessionID == tx.sessionID {
			delete(t.m, k) // expired, or superseded by a newer start of the same session
		}
	}
	if len(t.m) >= maxReauthPending {
		return false
	}
	t.m[stateHash] = tx
	return true
}

// take removes and returns the transaction of a state: one use. An expired
// one is returned as found (so the callback is consumed and answered as
// unavailable) with the zero expiry check left to the caller.
func (t *reauthTable) take(stateHash string, _ time.Time) (reauthTx, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	tx, ok := t.m[stateHash]
	if ok {
		delete(t.m, stateHash)
		if t.used == nil {
			t.used = map[string]usedReauth{}
		}
		now := time.Now()
		for k, v := range t.used {
			if now.After(v.expires) {
				delete(t.used, k)
			}
		}
		if len(t.used) < 4*maxReauthPending {
			t.used[stateHash] = usedReauth{userID: tx.userID, purpose: tx.purpose, expires: now.Add(reauthTTL)}
		}
	}
	return tx, ok
}

// wasUsed reports whether stateHash is a consumed re-authentication state,
// and the user and purpose it was made for.
func (t *reauthTable) wasUsed(stateHash string) (userID, purpose string, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	u, ok := t.used[stateHash]
	if !ok || time.Now().After(u.expires) {
		return "", "", false
	}
	return u.userID, u.purpose, true
}

// unknownReauth answers a callback whose state is not in the table when it is
// a replayed re-authentication state or comes from a browser that started a
// re-authentication (marked binding cookie): reauth_unavailable and the audit
// event hub_identity.reauth_failed, nothing updated. A replayed state of a
// reveal gets the reveal's own answer, without a code. It reports whether it
// answered.
func (s *Service) unknownReauth(w http.ResponseWriter, r *http.Request, stateHash string) bool {
	userID, purpose, replay := s.reauth.wasUsed(stateHash)
	if !replay {
		c, err := r.Cookie(BindingCookie)
		if err != nil || !strings.HasPrefix(c.Value, reauthCookiePrefix) {
			return false
		}
		userID = anonymousActor
	}
	reason := "unknown_state"
	if replay {
		reason = "replay"
	}
	s.audit(r.Context(), userID, reauthTarget(reason, purpose), AuditActionReauthFailed, OutcomeFailed)
	if purpose == ReauthPurposeReveal {
		s.revealPage(w, http.StatusForbidden, "", "This sign-in was already used. Choose \"Show code\" again to show the code once more.")
		return true
	}
	http.Redirect(w, r, ReauthResultPath+"?reauth=unavailable", http.StatusSeeOther)
	return true
}

// reauthTarget is the audit target of a failed re-authentication: the method
// and the reason, and the purpose when it has one. It never holds a value of
// the request.
func reauthTarget(reason, purpose string) string {
	t := "method=oidc reason=" + reason
	if purpose != "" {
		t += " purpose=" + purpose
	}
	return t
}

// reauthPurpose reads the purpose of a start from the query of its address:
// none, or [ReauthPurposeReveal] with the id of the invitation. ok is false
// for any other purpose, a malformed invitation id, or an invitation id
// without the purpose.
func reauthPurpose(r *http.Request) (purpose, invitationID string, ok bool) {
	q := r.URL.Query()
	purpose, invitationID = q.Get("purpose"), q.Get("invitation_id")
	switch purpose {
	case "":
		return "", "", invitationID == ""
	case ReauthPurposeReveal:
		return purpose, invitationID, ops.ValidUUIDv7(invitationID)
	}
	return "", "", false
}

// loginAuth is the authentication a new OIDC session starts with: the verified
// auth_time claim of the ID token when it has a plausible one. A session
// without it records only the method and has auth_at 0, so it is never fresh.
func (s *Service) loginAuth(providerID string, claims map[string]any) session.Auth {
	at, ok := authTime(claims)
	now := s.now()
	if !ok || at.After(now.Add(authTimeSkew)) {
		return session.Auth{Method: session.AuthMethodOIDCPrefix + providerID}
	}
	if at.After(now) {
		at = now
	}
	return session.Auth{At: at, Method: session.AuthMethodOIDCPrefix + providerID}
}

// authTime reads the auth_time claim (seconds since the epoch, a JSON number).
func authTime(claims map[string]any) (time.Time, bool) {
	var secs float64
	switch v := claims["auth_time"].(type) {
	case float64:
		secs = v
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			return time.Time{}, false
		}
		secs = f
	default:
		return time.Time{}, false
	}
	if math.IsNaN(secs) || math.IsInf(secs, 0) || secs <= 0 || secs > 1<<40 {
		return time.Time{}, false
	}
	return time.Unix(int64(secs), 0).UTC(), true
}

type reauthStartResponse struct {
	RedirectURL string `json:"redirect_url"`
}

// ReauthStart handles POST /auth/reauth/oidc for the signed-in session: it
// records the one-time state bound to the session and answers the URL of the
// identity provider that the browser must open. The address may name the
// purpose reveal and an invitation id ([RevealStartPath]); the state then
// carries both, and its callback shows the code of that invitation and
// raises nothing.
func (s *Service) ReauthStart(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sess, ok := session.FromContext(r.Context())
	if !ok {
		session.WriteError(w, proto.CodeUnauthenticated, "sign in first", nil)
		return
	}
	purpose, invitationID, ok := reauthPurpose(r)
	if !ok {
		session.WriteError(w, proto.CodeInvalidArgument, "unknown purpose or malformed invitation id", nil)
		return
	}
	unavailable := func(msg string) {
		s.audit(ctx, sess.UserID, reauthTarget("start", purpose), AuditActionReauthFailed, OutcomeFailed)
		session.WriteError(w, proto.CodeReauthUnavailable, msg, nil)
	}
	providerID, isOIDC := cutPrefix(sess.AuthMethod, session.AuthMethodOIDCPrefix)
	if sess.ActAs != nil || !isOIDC || providerID == "" {
		unavailable("this session did not sign in through an identity provider; re-authenticate with your password")
		return
	}
	if purpose == ReauthPurposeReveal && s.invitationRevealer() == nil {
		unavailable("showing an invitation code is not available on this Hub")
		return
	}
	if ok, wait := s.allow(r); !ok {
		w.Header().Set("Retry-After", fmt.Sprint(int(wait/time.Second)+1))
		session.WriteError(w, proto.CodeRateLimited, "too many attempts; retry later", nil)
		return
	}
	cfg, err := s.find(ctx, providerID)
	if err != nil {
		unavailable("the identity provider of this session is not available")
		return
	}
	issuer, subject, err := s.Store.ExternalIdentityOf(ctx, sess.UserID, providerID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			unavailable("the identity provider has no identity for this account")
			return
		}
		s.logger().Error("OIDC re-authentication: read the identity", "error", err)
		session.WriteError(w, proto.CodeInternal, "the request could not be completed", nil)
		return
	}
	prov, err := s.provider(ctx, cfg)
	if err != nil {
		s.logger().Error("OIDC re-authentication: discovery", "provider", providerID, "error", err)
		unavailable("the identity provider could not be reached")
		return
	}
	state, err1 := randomString(32)
	nonce, err2 := randomString(32)
	bindingRand, err3 := randomString(32)
	binding := reauthCookiePrefix + bindingRand
	if err := errors.Join(err1, err2, err3); err != nil {
		s.logger().Error("OIDC re-authentication: random values", "error", err)
		session.WriteError(w, proto.CodeInternal, "the request could not be completed", nil)
		return
	}
	verifier := oauth2.GenerateVerifier()
	now := s.now()
	tx := reauthTx{
		sessionID: sess.ID, userID: sess.UserID, providerID: providerID, issuer: issuer, subject: subject,
		nonce: nonce, verifier: verifier, bindingHash: store.HashValue(binding),
		startedAt: now, expiresAt: now.Add(reauthTTL),
		purpose: purpose, invitationID: invitationID,
	}
	if !s.reauth.put(store.HashValue(state), tx, now) {
		w.Header().Set("Retry-After", "60")
		session.WriteError(w, proto.CodeRateLimited, "too many re-authentications are waiting; retry later", nil)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: BindingCookie, Value: binding, Path: "/auth/oidc",
		MaxAge: int(reauthTTL / time.Second), HttpOnly: true,
		Secure: s.Secure(r), SameSite: http.SameSiteLaxMode,
	})
	session.WriteJSON(w, http.StatusOK, reauthStartResponse{RedirectURL: prov.AuthCodeURLReauth(s.redirectURL(r), state, nonce, verifier)})
}

func cutPrefix(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && s[:len(prefix)] == prefix {
		return s[len(prefix):], true
	}
	return "", false
}

// reauthCallback finishes a re-authentication whose state matched. Every
// failure is audited, updates nothing and sends the browser back to the
// identity page with reauth=unavailable; a reveal answers with its own page
// instead, without a code.
func (s *Service) reauthCallback(w http.ResponseWriter, r *http.Request, tx reauthTx) {
	ctx := r.Context()
	back := func(result string) {
		http.Redirect(w, r, ReauthResultPath+"?reauth="+result, http.StatusSeeOther)
	}
	fail := func(reason string) {
		s.audit(ctx, tx.userID, reauthTarget(reason, tx.purpose), AuditActionReauthFailed, OutcomeFailed)
		if tx.purpose == ReauthPurposeReveal {
			s.revealPage(w, http.StatusForbidden, "", "The sign-in could not be confirmed, so the code is not shown. Nothing was changed.")
			return
		}
		back("unavailable")
	}
	now := s.now()
	if !now.Before(tx.expiresAt) {
		fail("expired")
		return
	}
	c, err := r.Cookie(BindingCookie)
	if err != nil || subtle.ConstantTimeCompare([]byte(store.HashValue(c.Value)), []byte(tx.bindingHash)) != 1 {
		fail("browser")
		return
	}
	q := r.URL.Query()
	if q.Get("error") != "" || q.Get("code") == "" {
		fail("provider")
		return
	}
	cfg, err := s.find(ctx, tx.providerID)
	if err != nil {
		fail("provider")
		return
	}
	prov, err := s.provider(ctx, cfg)
	if err != nil {
		s.logger().Error("OIDC re-authentication: discovery", "provider", tx.providerID, "error", err)
		fail("provider")
		return
	}
	tokens, err := prov.Exchange(ctx, s.redirectURL(r), q.Get("code"), tx.verifier)
	if err != nil {
		s.logger().Error("OIDC re-authentication: code exchange", "provider", tx.providerID, "error", err)
		fail("exchange")
		return
	}
	ident, err := prov.VerifyIDToken(ctx, tokens.IDToken, tx.nonce)
	if err != nil {
		s.logger().Warn("OIDC re-authentication: ID token refused", "provider", tx.providerID, "error", err)
		fail("token")
		return
	}
	if ident.Issuer != tx.issuer || ident.Subject != tx.subject {
		fail("subject")
		return
	}
	at, ok := authTime(ident.Claims)
	if !ok {
		fail("auth_time")
		return
	}
	if at.Before(tx.startedAt.Add(-authTimeSkew)) || at.Before(now.Add(-session.ReauthWindow)) || at.After(now.Add(authTimeSkew)) {
		fail("not_fresh")
		return
	}
	if tx.purpose == ReauthPurposeReveal {
		// The session that started the reveal must still be valid: one that
		// was signed out or revoked meanwhile shows no code.
		csrf, ok := s.startedBySession(r, tx)
		if !ok {
			fail("session")
			return
		}
		// The proof was made for this invitation alone: it shows its code and
		// leaves the session as it was.
		s.reveal(w, r, tx, csrf)
		return
	}
	if err := s.markSession(ctx, tx, at); err != nil {
		if !errors.Is(err, session.ErrNoSession) {
			s.logger().Error("OIDC re-authentication: record the authentication", "error", err)
		}
		fail("session")
		return
	}
	back("ok")
}

// startedBySession reports whether the request carries the session that
// started tx and that session is still valid (not signed out, revoked,
// expired, or of a deactivated account), with the session's CSRF token, which
// the answer page of a reveal needs for the posts of its wait panel.
func (s *Service) startedBySession(r *http.Request, tx reauthTx) (string, bool) {
	c, err := r.Cookie(session.CookieName)
	if err != nil || c.Value == "" {
		return "", false
	}
	sess, err := s.Sessions.Resolve(r.Context(), c.Value)
	if err != nil {
		if !errors.Is(err, session.ErrNoSession) {
			s.logger().Error("OIDC re-authentication: check the session", "error", err)
		}
		return "", false
	}
	if sess.ID != tx.sessionID || sess.UserID != tx.userID || sess.ActAs != nil {
		return "", false
	}
	return sess.CSRFToken, true
}

// markSession stores the verified auth_time of the ID token as the session's
// auth_at, not the time of the callback; a time a little ahead of the Hub's
// clock (within the skew) is clamped to now.
func (s *Service) markSession(ctx context.Context, tx reauthTx, at time.Time) error {
	_, err := s.Sessions.MarkAuthenticatedAt(ctx, tx.sessionID, session.AuthMethodOIDCPrefix+tx.providerID, at)
	return err
}

// reveal answers a re-authentication made for one invitation with the code of
// that invitation, or with the reason it is not shown. The revealer audits
// both.
func (s *Service) reveal(w http.ResponseWriter, r *http.Request, tx reauthTx, csrf string) {
	rv := s.invitationRevealer()
	if rv == nil {
		s.audit(r.Context(), tx.userID, reauthTarget("unavailable", tx.purpose), AuditActionReauthFailed, OutcomeFailed)
		s.revealPage(w, http.StatusForbidden, "", "Showing an invitation code is not available on this Hub.")
		return
	}
	code, err := rv.RevealInvitationCode(r.Context(), tx.userID, tx.sessionID, tx.invitationID)
	if err != nil {
		switch proto.CodeOf(err) {
		case proto.CodeNotFound:
			s.revealPage(w, http.StatusNotFound, "", "This invitation does not exist, or it is not yours.")
		case proto.CodeConflict:
			s.revealPage(w, http.StatusConflict, "", "This invitation was used, has expired or was revoked: its code cannot be shown.")
		case proto.CodeForbidden:
			s.revealPage(w, http.StatusForbidden, "", "This account may not show the code of this invitation.")
		default:
			s.logger().Error("OIDC re-authentication: show the invitation code", "error", err)
			s.revealPage(w, http.StatusInternalServerError, "", "The code could not be shown. Nothing was changed.")
		}
		return
	}
	page := revealView{Code: code}
	if f := s.revealPanelFunc(); f != nil {
		page.Panel = f(r, tx.userID, tx.invitationID, code)
		if page.Panel != "" {
			page.CSRF = csrf
		}
	}
	s.revealPageView(w, http.StatusOK, page)
}

// The answer of a reveal. With a panel (the QR code of the code and the panel
// that waits for its devices) it loads the scripts of the Hub's pages and
// sends the session's CSRF header with their posts, as every page of the Hub
// does.
var revealTemplate = template.Must(template.New("reveal").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{if .Code}}Invitation code{{else}}Code not shown{{end}}</title><link rel="stylesheet" href="/static/minion.css">
{{- if .Panel}}
<meta name="csrf-token" content="{{.CSRF}}"><meta name="htmx-config" content='{"includeIndicatorStyles":false}'>
<script src="/static/theme.js"></script><script src="/static/htmx.min.js" defer></script><script src="/static/forms.js" defer></script>
<script src="/onboarding.js" defer></script>{{end}}</head>
<body{{if .Panel}} hx-headers='{"X-Minion-CSRF":"{{.CSRF}}"}'{{end}}>{{if .Panel}}<div id="flash-area" aria-live="polite"></div>{{end}}<main class="card auth-card{{if .Panel}} reveal-card{{end}}">{{if .Code}}<h1>Invitation code</h1>
{{if .Panel}}<p>You signed in again for this invitation. Scan the QR code with the Minion app, or type the code on the new Worker when <code>minion worker up</code> asks for it.</p>
{{.Panel}}{{else}}<p>You signed in again for this invitation. Type the code on the new Worker when <code>minion worker up</code> asks for it.</p>
<p><strong><code>{{.Code}}</code></strong></p>{{end}}
<p>It is shown again only after you sign in again for it.</p>{{else}}<h1>Code not shown</h1>
<p>{{.Message}}</p>{{end}}
<p><a class="btn" href="{{.Back}}">Back to invitations</a></p></main></body></html>
`))

// revealView is what the answer of a reveal renders.
type revealView struct {
	Code, Message, Back, CSRF string
	Panel                     template.HTML
}

// revealPage renders the answer of a reveal: the code, or the message why it
// is not shown. It is never stored by a cache.
func (s *Service) revealPage(w http.ResponseWriter, status int, code, message string) {
	s.revealPageView(w, status, revealView{Code: code, Message: message})
}

func (s *Service) revealPageView(w http.ResponseWriter, status int, v revealView) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	v.Back = revealBackPath
	if err := revealTemplate.Execute(w, v); err != nil {
		s.logger().Error("render the invitation code page", "error", err)
	}
}
