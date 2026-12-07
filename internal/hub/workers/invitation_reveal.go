package workers

import (
	"context"
	"errors"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Showing an unused invitation code again (decision P16, H24). The code of an
// invitation that is unused, not expired, not revoked and not retired is shown
// to its creator or an admin, and only as the answer to a credential check
// made for that one invitation: the password of a local session in the same
// request, or an OIDC re-authentication started for that invitation. The
// check itself is the caller's (internal/hub/api, internal/hub/auth/oidc);
// this service decides who may see which code and audits every reveal.

// AuditInvitationReveal is the audit action of a reveal: outcome success when
// the code was shown, failed with a reason when it was refused. No event
// holds the code or the password.
const AuditInvitationReveal = "invitation.reveal"

// Reasons of a refused reveal in the audit detail.
const (
	// RevealRefusedCredentials: the password was not accepted.
	RevealRefusedCredentials = "credentials"
	// RevealRefusedRateLimited: too many attempts.
	RevealRefusedRateLimited = "rate_limited"
	// RevealRefusedUnavailable: the session cannot prove its credential this
	// way.
	RevealRefusedUnavailable = "unavailable"
	// revealRefusedState: the invitation is not an unused, valid code.
	revealRefusedState = "state"
	// revealRefusedNotFound: no such invitation of the caller.
	revealRefusedNotFound = "not_found"
	// revealRefusedSession: the session that asked for the code ended
	// before the code was read.
	revealRefusedSession = "session"
)

// CheckReveal applies the checks of [Invitations.RevealCode] without opening
// the code and without an audit event: the invitation exists, the caller is
// its creator or may manage its creator (an admin), and its code is unused,
// not expired, not revoked, not retired and still stored. It lets the caller
// refuse before it asks for a credential.
func (s *Invitations) CheckReveal(ctx context.Context, caller InvitationCaller, id string) error {
	_, err := s.revealable(ctx, caller, id)
	return err
}

// RevealCode returns the code of the invitation id once the caller proved a
// credential for it, with the checks of [Invitations.CheckReveal] made again.
// It audits invitation.reveal: success when the code is returned, failed with
// the reason otherwise. A code that does not exist or belongs to someone else
// is not_found; a used, expired, revoked or retired code is a conflict and is
// never returned.
func (s *Invitations) RevealCode(ctx context.Context, caller InvitationCaller, id string) (identity.PairingCode, error) {
	row, err := s.revealable(ctx, caller, id)
	if err != nil {
		s.refuseReveal(ctx, caller, id, err)
		return identity.PairingCode{}, err
	}
	code, err := s.codeSecret(ctx, caller, row.ID)
	switch {
	case errors.Is(err, store.ErrRevealSessionEnded):
		s.recordDetail(ctx, caller, AuditInvitationReveal, id, "failed", "reason="+revealRefusedSession)
		return identity.PairingCode{}, proto.NewError(proto.CodeForbidden, "the session that asked for the code has ended")
	case errors.Is(err, store.ErrInvitationNotFound), errors.Is(err, store.ErrInvitationCodeErased):
		err = errNotRevealable()
		s.refuseReveal(ctx, caller, id, err)
		return identity.PairingCode{}, err
	case err != nil:
		return identity.PairingCode{}, err
	}
	s.record(ctx, caller, AuditInvitationReveal, row.ID, auditSuccess)
	return code, nil
}

// codeSecret reads the sealed code of the invitation id; with a session in
// the caller, in the same store statement that checks that session is still
// live. A store that cannot bind the read to the session shows no code.
func (s *Invitations) codeSecret(ctx context.Context, caller InvitationCaller, id string) (identity.PairingCode, error) {
	if caller.SessionID == "" {
		return s.st.InvitationCodeSecret(ctx, id)
	}
	bound, ok := s.st.(interface {
		InvitationCodeSecretForSession(ctx context.Context, id, sessionID, userID string, nowMS int64) (identity.PairingCode, error)
	})
	if !ok {
		return identity.PairingCode{}, store.ErrRevealSessionEnded
	}
	return bound.InvitationCodeSecretForSession(ctx, id, caller.SessionID, caller.Actor, store.UnixMS(s.now()))
}

// AuditRevealRefused audits a reveal that the credential check refused, with
// one of the RevealRefused reasons. The invitation id is the target when it is
// well formed.
func (s *Invitations) AuditRevealRefused(ctx context.Context, caller InvitationCaller, id, reason string) {
	if caller.Actor == "" {
		return
	}
	s.recordDetail(ctx, caller, AuditInvitationReveal, id, "failed", "reason="+reason)
}

// errNotRevealable refuses a code that is not an unused, valid code.
func errNotRevealable() *proto.Error {
	return proto.NewError(proto.CodeConflict,
		"this invitation was used, has expired or was revoked: only the code of an unused, valid invitation can be shown again")
}

// revealable returns the row of the invitation id when the caller may see its
// code now.
func (s *Invitations) revealable(ctx context.Context, caller InvitationCaller, id string) (store.InvitationCodeRow, error) {
	if err := caller.validate(); err != nil {
		return store.InvitationCodeRow{}, err
	}
	notFound := proto.NewError(proto.CodeNotFound, "invitation not found")
	row, err := s.st.InvitationCodeByID(ctx, id)
	switch {
	case errors.Is(err, store.ErrInvitationNotFound):
		return store.InvitationCodeRow{}, notFound
	case err != nil:
		return store.InvitationCodeRow{}, err
	}
	if ok, err := caller.may(ctx, row.CreatorID); err != nil {
		return store.InvitationCodeRow{}, err
	} else if !ok {
		return store.InvitationCodeRow{}, notFound
	}
	// A code with several uses of which some are taken is active, but not
	// unused.
	if row.Uses != 0 || codeInfo(row, store.UnixMS(s.now())).State != CodeActive || !row.Sealed {
		return store.InvitationCodeRow{}, errNotRevealable()
	}
	// The code of a pre-registration (flow 4.3) is shown once, to the person
	// who signed in for it, and never again (W9).
	if row.RequestID != "" {
		return store.InvitationCodeRow{}, proto.NewError(proto.CodeConflict,
			"this is the code of a pre-registration: it is shown only once, to the person who signed in for it")
	}
	return row, nil
}

// refuseReveal audits a reveal refused by the state of the invitation.
func (s *Invitations) refuseReveal(ctx context.Context, caller InvitationCaller, id string, err error) {
	var pe *proto.Error
	if caller.Actor == "" || !errors.As(err, &pe) {
		return
	}
	reason := revealRefusedState
	if pe.Code == proto.CodeNotFound {
		reason = revealRefusedNotFound
	}
	s.recordDetail(ctx, caller, AuditInvitationReveal, id, "failed", "reason="+reason)
}
