package api

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"regexp"
	"strings"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/local"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/oidc"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// InvitationCodeService is what the invitation code handlers need from the
// Hub; *workers.Invitations implements it.
type InvitationCodeService interface {
	CreateCode(ctx context.Context, caller workers.InvitationCaller, a workers.CodeCreateArgs) (workers.CodeCreated, error)
	ListCodes(ctx context.Context, caller workers.InvitationCaller, all bool) ([]workers.CodeInfo, error)
	RevokeCode(ctx context.Context, caller workers.InvitationCaller, id string) error
	CheckReveal(ctx context.Context, caller workers.InvitationCaller, id string) error
	RevealCode(ctx context.Context, caller workers.InvitationCaller, id string) (identity.PairingCode, error)
	AuditRevealRefused(ctx context.Context, caller workers.InvitationCaller, id, reason string)
	ReissueEnrollment(ctx context.Context, caller workers.InvitationCaller, workerID string) (workers.CodeCreated, error)
}

var _ InvitationCodeService = (*workers.Invitations)(nil)

// SessionPasswordChecker checks the password of a local session again for
// one request, behind the login's rate limit, without raising the session;
// *local.Authenticator implements it.
type SessionPasswordChecker interface {
	CheckSessionPassword(ctx context.Context, sess *session.Session, password string, ip netip.Addr) error
}

var _ SessionPasswordChecker = (*local.Authenticator)(nil)

// InvitationCodeConfig configures [RegisterInvitationCodeHandlers]. Service,
// Decider and HubURL are required.
type InvitationCodeConfig struct {
	Service InvitationCodeService
	// Decider tells admins apart, as for the invitation keys.
	Decider Decider
	// HubURL returns the address Workers use to reach this Hub, for the
	// command of a new invitation (the public URL, else the request's own).
	HubURL func(*http.Request) string
	// Passwords checks the password of a local session for invitation_reveal;
	// nil answers every local session reauth_unavailable.
	Passwords SessionPasswordChecker
}

// RegisterInvitationCodeHandlers registers the invitation operations of epic
// E1 on r: invitation_create, invitation_list, invitation_revoke,
// invitation_reveal and worker_enrollment_reissue. r's catalog must hold their
// code forms (ops.InvitationCodeOps, ops.WorkerEnrollmentReissueOp); the Hub
// registers them only while the build switch of epic E1 is on.
//
// The dispatcher has already authorised the caller with operate on their own
// user resource (on the Worker, for the re-issue); the decider is asked again
// for manage, to tell admins apart as for the invitation keys: an admin may
// choose a validity above one week or unlimited, "approve at once", the kind
// infrastructure and more than 100 uses, and lists and reaches every user's
// invitations.
func RegisterInvitationCodeHandlers(r *Registry, cfg InvitationCodeConfig) error {
	if cfg.Service == nil || cfg.Decider == nil || cfg.HubURL == nil {
		return errors.New("api: the invitation code handlers need a service, a decider and the Hub address")
	}
	h := codeHandlers{cfg: cfg, callers: invitationHandlers{dec: cfg.Decider}}
	for _, reg := range []func() error{
		func() error { return HandleTyped(r, ops.OpInvitationCreate, h.create) },
		func() error { return HandleTyped(r, ops.OpInvitationList, h.list) },
		func() error { return HandleTyped(r, ops.OpInvitationRevoke, h.revoke) },
		func() error { return HandleTyped(r, ops.OpInvitationReveal, h.reveal) },
		func() error { return HandleTyped(r, ops.OpWorkerEnrollmentReissue, h.reissue) },
	} {
		if err := reg(); err != nil {
			return err
		}
	}
	return nil
}

type codeHandlers struct {
	cfg InvitationCodeConfig
	// callers derives the service caller with the rules of the invitation
	// keys (invitationHandlers.caller); only its decider is used.
	callers invitationHandlers
}

func (h codeHandlers) create(ctx context.Context, c *Call, a ops.InvitationCodeCreateArgs) (ops.InvitationCodeCreateResult, error) {
	caller, err := h.callers.caller(ctx, c)
	if err != nil {
		return ops.InvitationCodeCreateResult{}, err
	}
	validity, unlimited, err := ops.ParseInvitationValidity(a.Validity)
	if err != nil {
		return ops.InvitationCodeCreateResult{}, err
	}
	created, err := h.cfg.Service.CreateCode(ctx, caller, workers.CodeCreateArgs{
		Label: a.Label, WorkerName: a.WorkerName, Validity: validity, Unlimited: unlimited, ApproveAtOnce: a.ApproveAtOnce,
		Kind: a.Kind, MaxUses: a.MaxUses,
	})
	if err != nil {
		return ops.InvitationCodeCreateResult{}, err
	}
	return h.created(c, created), nil
}

// created is the answer of a new code: the code, its validity, kind and
// number of uses, and the one line that starts a Worker with the code.
func (h codeHandlers) created(c *Call, created workers.CodeCreated) ops.InvitationCodeCreateResult {
	res := ops.InvitationCodeCreateResult{
		ID: created.ID, PairingID: created.PairingID, Code: created.Code.String(),
		ApproveAtOnce: created.ApproveAtOnce, Kind: created.Kind, MaxUses: created.MaxUses,
		Command: WorkerUpCommand(h.cfg.HubURL(c.Request), created.Code),
	}
	if !created.ExpiresAt.IsZero() {
		t := ops.Timestamp(created.ExpiresAt)
		res.ExpiresAt = &t
	}
	return res
}

func (h codeHandlers) list(ctx context.Context, c *Call, a ops.InvitationCodeListArgs) (ops.InvitationCodeListResult, error) {
	caller, err := h.callers.caller(ctx, c)
	if err != nil {
		return ops.InvitationCodeListResult{}, err
	}
	// Own invitations; an admin sees every user's, and a key scoped to some
	// users sees those of the users it manages.
	infos, err := h.cfg.Service.ListCodes(ctx, caller, caller.Admin || caller.Manages != nil)
	if err != nil {
		return ops.InvitationCodeListResult{}, err
	}
	out := ops.InvitationCodeListResult{Invitations: make([]ops.InvitationCodeInfo, 0, len(infos))}
	for _, in := range infos {
		if a.State != "" && in.State != a.State {
			continue
		}
		row := ops.InvitationCodeInfo{
			ID: in.ID, PairingID: in.PairingID, Label: in.Label, WorkerName: in.WorkerName, Creator: in.CreatorID,
			State: in.State, Kind: in.Kind, MaxUses: in.MaxUses, Uses: in.Uses, CreatedAt: ops.Timestamp(in.CreatedAt),
			ApproveAtOnce: in.ApproveAtOnce, UsedByWorkerID: in.UsedByWorkerID,
		}
		if !in.ExpiresAt.IsZero() {
			t := ops.Timestamp(in.ExpiresAt)
			row.ExpiresAt = &t
		}
		out.Invitations = append(out.Invitations, row)
	}
	return out, nil
}

func (h codeHandlers) revoke(ctx context.Context, c *Call, a ops.InvitationCodeRevokeArgs) (ops.WriteResult, error) {
	caller, err := h.callers.caller(ctx, c)
	if err != nil {
		return ops.WriteResult{}, err
	}
	if err := h.cfg.Service.RevokeCode(ctx, caller, a.ID); err != nil {
		return ops.WriteResult{}, err
	}
	return ops.WriteResult{Outcome: ops.OutcomeDelivered}, nil
}

// reveal answers invitation_reveal (H24). Only a browser session acting as
// itself may run it (the dispatcher refuses an API key and an act-as session:
// the op is SessionOnly). The code is returned only as the answer to a
// credential check made for this invitation in this request:
//
//   - a session that signed in through an identity provider gets
//     reauth_required with the address that starts the re-authentication for
//     this invitation; its callback page shows the code (oidc.RevealStartPath);
//   - a local session sends the account password with the request; without
//     one it gets reauth_required, with a wrong one reauth_required again.
//
// The session's auth_at is neither read nor written: a session that is fresh
// from another operation proves nothing here. The password is never logged
// or audited.
func (h codeHandlers) reveal(ctx context.Context, c *Call, a ops.InvitationRevealArgs) (ops.InvitationRevealResult, error) {
	sess := c.Identity.Session
	if c.Identity.Via != ViaSession || sess == nil || sess.ActAs != nil || c.Principal.Kind != authz.KindBrowserSession {
		return ops.InvitationRevealResult{}, NewError(proto.CodeForbidden, "this operation is available only to a signed-in browser session")
	}
	caller, err := h.callers.caller(ctx, c)
	if err != nil {
		return ops.InvitationRevealResult{}, err
	}
	// A used, expired or revoked code is refused before any credential is
	// asked for.
	if err := h.cfg.Service.CheckReveal(ctx, caller, a.ID); err != nil {
		return ops.InvitationRevealResult{}, err
	}
	if reauthMethodKind(sess.AuthMethod) == "oidc" {
		e := NewError(proto.CodeReauthRequired, "Sign in again with your identity provider to show this code; the page the sign-in returns to shows it.")
		e.Details = map[string]any{"method": "oidc", "reauth_url": oidc.RevealStartPath(a.ID)}
		return ops.InvitationRevealResult{}, e
	}
	askPassword := func(msg string) error {
		e := NewError(proto.CodeReauthRequired, msg)
		e.Details = map[string]any{"method": "local"}
		return e
	}
	if a.Password == "" {
		return ops.InvitationRevealResult{}, askPassword("Enter your password to show this code.")
	}
	if h.cfg.Passwords == nil {
		return ops.InvitationRevealResult{}, NewError(proto.CodeReauthUnavailable, "the password cannot be checked on this Hub")
	}
	err = h.cfg.Passwords.CheckSessionPassword(ctx, sess, a.Password, c.IP)
	var limited *local.RateLimitedError
	switch {
	case errors.As(err, &limited):
		h.cfg.Service.AuditRevealRefused(ctx, caller, a.ID, workers.RevealRefusedRateLimited)
		e := NewError(proto.CodeRateLimited, "too many attempts; retry later")
		e.RetryAfter = limited.RetryAfter
		return ops.InvitationRevealResult{}, e
	case errors.Is(err, local.ErrInvalidCredentials):
		h.cfg.Service.AuditRevealRefused(ctx, caller, a.ID, workers.RevealRefusedCredentials)
		return ops.InvitationRevealResult{}, askPassword("The password was not accepted.")
	case errors.Is(err, local.ErrReauthUnavailable):
		h.cfg.Service.AuditRevealRefused(ctx, caller, a.ID, workers.RevealRefusedUnavailable)
		return ops.InvitationRevealResult{}, NewError(proto.CodeReauthUnavailable, "this session did not sign in with a local password")
	case err != nil:
		return ops.InvitationRevealResult{}, err
	}
	code, err := h.cfg.Service.RevealCode(ctx, caller, a.ID)
	if err != nil {
		return ops.InvitationRevealResult{}, err
	}
	return ops.InvitationRevealResult{Code: code.String()}, nil
}

// reissue answers worker_enrollment_reissue (H5). The dispatcher has already
// required operate on the Worker (its owner and admins hold it); the service
// checks owner or admin again and the eligibility of the Worker. A Worker
// identity never issues a code.
func (h codeHandlers) reissue(ctx context.Context, c *Call, a ops.WorkerEnrollmentReissueArgs) (ops.InvitationCodeCreateResult, error) {
	if c.Principal.Kind == authz.KindWorker {
		return ops.InvitationCodeCreateResult{}, NewError(proto.CodeForbidden, "not allowed")
	}
	caller, err := h.callers.caller(ctx, c)
	if err != nil {
		return ops.InvitationCodeCreateResult{}, err
	}
	created, err := h.cfg.Service.ReissueEnrollment(ctx, caller, a.WorkerID)
	if err != nil {
		return ops.InvitationCodeCreateResult{}, err
	}
	return h.created(c, created), nil
}

// shellSafeArg matches a command line argument that needs no quoting.
var shellSafeArg = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,\[\]-]+$`)

// WorkerUpCommand is the one line that starts a Worker for the Hub at hubURL
// with the invitation code (Q3): minion worker up --server <url> --code
// <code>. It holds the code, which needs no quoting.
func WorkerUpCommand(hubURL string, code identity.PairingCode) string {
	arg := hubURL
	if !shellSafeArg.MatchString(arg) {
		arg = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
	}
	return "minion worker up --server " + arg + " --code " + code.String()
}
