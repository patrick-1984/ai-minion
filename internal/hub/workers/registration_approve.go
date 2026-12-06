package workers

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/ratelimit"
)

// RateLimitError is a rate_limited refusal that says when to retry.
type RateLimitError struct {
	Err   *proto.Error
	After time.Duration
}

// Error implements error.
func (e *RateLimitError) Error() string { return e.Err.Error() }

// Unwrap lets errors.As find the *proto.Error.
func (e *RateLimitError) Unwrap() error { return e.Err }

// RetryAfter returns how long the caller must wait.
func (e *RateLimitError) RetryAfter() time.Duration { return e.After }

// The decisions on registration requests (epic E2): who lists, approves and
// rejects which request (decision D4), and the approval (decisions D3 and
// D5). An admin decides every request and approves with a click; a Hub user
// decides only their own requests, those whose identity is linked to them,
// and approves by typing the confirmation code the machine shows. Every
// wrong code is counted on the request; after
// [store.MaxRegistrationWrongCodes] typed approval is closed for it, and an
// admin can still approve it. The approval and the rejection wake the
// connection of the Worker that waits, which then gets its welcome or the
// rejection.

// RegistrationCaller is the Hub user who lists or decides registration
// requests.
type RegistrationCaller struct {
	// UserID is the user whose rights count; Actor and ActingAs are the
	// actor of the audit rows.
	UserID, Actor, ActingAs string
	// Admin: the caller holds the rights of an admin.
	Admin bool
	// IP is the client address, for the rate limit of typed confirmation
	// codes.
	IP netip.Addr
}

// RegistrationRequestInfo is a registration request as a caller sees it. The
// request nonce is never set.
type RegistrationRequestInfo struct {
	store.RegistrationRequestRow
	// LinkedUserID is the Hub user linked to the identity of the request, ""
	// for none.
	LinkedUserID string
	// WorkerFingerprint is the fingerprint of the Worker key.
	WorkerFingerprint identity.Fingerprint
	// ConfirmationCode is the code the machine shows, "NNN-NNN"; it is set
	// only for an admin, and only for a request that waits for approval.
	ConfirmationCode string
}

// RegistrationApproval names the request to approve.
type RegistrationApproval struct {
	// ID names the request and WorkerFingerprint the fingerprint of its
	// Worker key, which the approver compared.
	ID, WorkerFingerprint string
	// ConfirmationCode is the code the machine shows, typed by a caller who
	// is not an admin; an admin approves without it.
	ConfirmationCode string
	// OwnerID is the owner an admin chooses for a request whose identity is
	// linked to no Hub user; empty means the admin.
	OwnerID string
}

// ListRequests returns the requests in state that the caller may see, oldest
// first: every request to an admin, to another user those whose identity is
// linked to them. An empty state, or awaiting_approval, lists the requests
// that wait for approval ([Registrations.Requests]); another state lists the
// stored requests in it.
func (s *Registrations) ListRequests(ctx context.Context, caller RegistrationCaller, state string) ([]RegistrationRequestInfo, error) {
	if caller.UserID == "" {
		return nil, proto.NewError(proto.CodeForbidden, "not allowed")
	}
	var (
		rows []store.RegistrationRequestRow
		err  error
	)
	if state == "" || state == store.RegistrationAwaitingApproval {
		rows, err = s.Requests(ctx)
	} else {
		rows, err = s.store.ListRegistrationRequests(ctx, state)
	}
	if err != nil {
		return nil, fmt.Errorf("workers: list registration requests: %w", err)
	}
	root := s.ident.Public()
	out := []RegistrationRequestInfo{}
	for _, r := range rows {
		linked, err := s.store.RegistrationLinkedUser(ctx, r)
		if err != nil {
			return nil, fmt.Errorf("workers: list registration requests: %w", err)
		}
		if !caller.Admin && (linked == "" || linked != caller.UserID) {
			continue
		}
		info := RegistrationRequestInfo{RegistrationRequestRow: r, LinkedUserID: linked, WorkerFingerprint: fingerprintOfPub(r.WorkerPub)}
		if caller.Admin && r.State == store.RegistrationAwaitingApproval {
			info.ConfirmationCode = confirmCodeOf(root, r)
		}
		info.Nonce = nil
		out = append(out, info)
	}
	return out, nil
}

// Approve approves the request named by a: one conditional change
// ([store.Store.ApproveRegistrationRequest]) that inserts the Worker as
// approved, with the user linked to the identity as its owner, otherwise the
// owner the admin chose or the admin. A caller who is not an admin approves
// only their own request and must type its confirmation code, under the
// register_confirm rate limit (by client address and request). It returns
// the new Worker; its waiting connection gets the welcome.
func (s *Registrations) Approve(ctx context.Context, caller RegistrationCaller, a RegistrationApproval) (store.WorkerRow, error) {
	r, err := s.decidable(ctx, caller, a.ID)
	if err != nil {
		return store.WorkerRow{}, err
	}
	if string(fingerprintOfPub(r.WorkerPub)) != a.WorkerFingerprint {
		return store.WorkerRow{}, proto.NewError(proto.CodeConflict,
			"the fingerprint does not match the Worker key of this request; nothing was approved; list the requests again and compare")
	}
	codeOK := false
	if !caller.Admin {
		if a.OwnerID != "" {
			return store.WorkerRow{}, proto.NewError(proto.CodeForbidden, "only an admin chooses the owner of a registered Worker")
		}
		if a.ConfirmationCode == "" {
			return store.WorkerRow{}, invalidField("confirmation_code", "is required: type the confirmation code the Worker shows")
		}
		if s.limiter != nil {
			if ok, wait := s.limiter.Allow(ratelimit.PolicyRegisterConfirm, caller.IP, r.ID); !ok {
				return store.WorkerRow{}, &RateLimitError{Err: proto.NewError(proto.CodeRateLimited, "too many confirmation codes; retry later"), After: wait}
			}
		}
		codeOK = sameConfirmCode(confirmCodeOf(s.ident.Public(), r), a.ConfirmationCode)
	}
	res, err := s.store.ApproveRegistrationRequest(ctx, store.ApproveRegistrationParams{
		ID: r.ID, WorkerPub: r.WorkerPub, ApproverID: caller.UserID, Admin: caller.Admin, CodeOK: codeOK, OwnerID: a.OwnerID,
		WorkerID: store.NewID(), Now: func() int64 { return store.UnixMS(s.now()) },
		Audit: func(w store.WorkerRow) *store.AuditRow {
			return &store.AuditRow{ID: store.NewID(), TS: w.ApprovedAt, Actor: caller.Actor, ActingAs: caller.ActingAs,
				Action: AuditRegistrationApprove, Target: r.ID, Outcome: store.RegistrationApproved,
				Detail: "worker=" + w.ID + " owner=" + w.OwnerID}
		},
	})
	if err != nil {
		return store.WorkerRow{}, approveError(err, res.WrongCodes)
	}
	s.wake(hex.EncodeToString(r.WorkerPub))
	s.notify()
	s.log.Info("registration request approved", "request_id", r.ID, "worker_id", res.Worker.ID, "owner_id", res.Worker.OwnerID,
		"by", caller.UserID)
	return res.Worker, nil
}

// Reject rejects the request with the id, a conditional change that takes
// effect only while it waits for approval. The reason, when given, is kept in
// the audit row. The Worker that waits is told that the request was rejected.
func (s *Registrations) Reject(ctx context.Context, caller RegistrationCaller, id, reason string) error {
	r, err := s.decidable(ctx, caller, id)
	if err != nil {
		return err
	}
	detail := ""
	if reason != "" {
		detail = "reason=" + strconv.Quote(reason)
	}
	err = s.store.RejectRegistrationRequest(ctx, store.RejectRegistrationParams{
		ID: r.ID, DecidedBy: caller.UserID, Admin: caller.Admin, Now: func() int64 { return store.UnixMS(s.now()) },
		Audit: &store.AuditRow{ID: store.NewID(), Actor: caller.Actor, ActingAs: caller.ActingAs,
			Action: AuditRegistrationReject, Target: r.ID, Outcome: store.RegistrationRejected, Detail: detail},
	})
	switch {
	case errors.Is(err, store.ErrRegistrationNotFound):
		return proto.NewError(proto.CodeNotFound, "not found")
	case errors.Is(err, store.ErrRegistrationNotApprover):
		return proto.NewError(proto.CodeForbidden, "you may not reject this registration request")
	case errors.Is(err, store.ErrRegistrationNotOpen):
		return errNotWaiting()
	case err != nil:
		return fmt.Errorf("workers: reject registration request: %w", err)
	}
	s.wake(hex.EncodeToString(r.WorkerPub))
	s.notify()
	s.log.Info("registration request rejected", "request_id", r.ID, "by", caller.UserID)
	return nil
}

// decidable returns the request with the id when the caller may decide it:
// an admin every request, another user a request whose identity is linked to
// them. Any other request is not_found, as if it did not exist.
func (s *Registrations) decidable(ctx context.Context, caller RegistrationCaller, id string) (store.RegistrationRequestRow, error) {
	if caller.UserID == "" {
		return store.RegistrationRequestRow{}, proto.NewError(proto.CodeForbidden, "not allowed")
	}
	notFound := proto.NewError(proto.CodeNotFound, "not found")
	r, err := s.store.RegistrationRequestByID(ctx, id)
	switch {
	case errors.Is(err, store.ErrRegistrationNotFound):
		return store.RegistrationRequestRow{}, notFound
	case err != nil:
		return store.RegistrationRequestRow{}, fmt.Errorf("workers: read registration request: %w", err)
	}
	if caller.Admin {
		return r, nil
	}
	linked, err := s.store.RegistrationLinkedUser(ctx, r)
	if err != nil {
		return store.RegistrationRequestRow{}, fmt.Errorf("workers: read registration request: %w", err)
	}
	if linked == "" || linked != caller.UserID {
		return store.RegistrationRequestRow{}, notFound
	}
	return r, nil
}

// approveError maps a refused approval to the error of the operation.
// wrongCodes is the counter of wrong codes of the request after it.
func approveError(err error, wrongCodes int) error {
	switch {
	case errors.Is(err, store.ErrRegistrationNotFound):
		return proto.NewError(proto.CodeNotFound, "not found")
	case errors.Is(err, store.ErrRegistrationNotApprover):
		return proto.NewError(proto.CodeForbidden, "you may not approve this registration request")
	case errors.Is(err, store.ErrRegistrationNotOpen):
		return errNotWaiting()
	case errors.Is(err, store.ErrRootChanged):
		return proto.NewError(proto.CodeConflict, "the Hub identity changed since the request was made; the Worker registers again")
	case errors.Is(err, store.ErrWorkerTombstoned):
		return proto.NewError(proto.CodeConflict, "this Worker key was removed from the Hub; it cannot be registered again")
	case errors.Is(err, store.ErrWorkerExists):
		return proto.NewError(proto.CodeConflict, "this Worker key is a Worker already")
	case errors.Is(err, store.ErrRegistrationCodeClosed):
		return proto.NewError(proto.CodeForbidden, fmt.Sprintf(
			"%d wrong confirmation codes were typed for this request; typed approval is closed, a Hub admin can still approve it",
			store.MaxRegistrationWrongCodes))
	case errors.Is(err, store.ErrRegistrationCodeWrong):
		left := max(store.MaxRegistrationWrongCodes-wrongCodes, 0)
		e := proto.NewError(proto.CodeConfirmationCodeWrong, "the confirmation code does not match the one the Worker shows")
		e.Details, _ = json.Marshal(map[string]int{"attempts_left": left})
		return e
	case errors.Is(err, store.ErrRegistrationOwnerLinked):
		return invalidField("owner_id", "the account that signed in is linked to a Hub user, who owns the Worker")
	case errors.Is(err, store.ErrRegistrationOwnerInvalid):
		return invalidField("owner_id", "must be an active Hub user")
	}
	return fmt.Errorf("workers: approve registration request: %w", err)
}

func errNotWaiting() *proto.Error {
	return proto.NewError(proto.CodeConflict, "the registration request no longer waits for approval")
}

// invalidField is invalid_argument for one argument member.
func invalidField(field, reason string) *proto.Error {
	e := proto.NewError(proto.CodeInvalidArgument, reason)
	e.Details, _ = json.Marshal(map[string]string{"field": field})
	return e
}

// confirmCodeOf is the confirmation code of r under the Hub root root, or ""
// when r was made under another root.
func confirmCodeOf(root ed25519.PublicKey, r store.RegistrationRequestRow) string {
	if string(fingerprintOfPub(root)) != r.RootID {
		return ""
	}
	code, err := identity.ConfirmCode(root, r.WorkerPub, r.Nonce)
	if err != nil {
		return ""
	}
	return code
}

// sameConfirmCode reports whether typed is the code want, with or without
// its dash.
func sameConfirmCode(want, typed string) bool {
	digits := func(s string) string { return strings.ReplaceAll(s, "-", "") }
	return want != "" && digits(typed) == digits(want)
}
