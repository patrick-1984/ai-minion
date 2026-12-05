package api

import (
	"context"
	"errors"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// RegistrationRequestService is what the registration request handlers need
// from the Hub; *workers.Registrations implements it.
type RegistrationRequestService interface {
	ListRequests(ctx context.Context, caller workers.RegistrationCaller, state string) ([]workers.RegistrationRequestInfo, error)
	Approve(ctx context.Context, caller workers.RegistrationCaller, a workers.RegistrationApproval) (store.WorkerRow, error)
	Reject(ctx context.Context, caller workers.RegistrationCaller, id, reason string) error
}

var _ RegistrationRequestService = (*workers.Registrations)(nil)

// RegisterRegistrationRequestHandlers registers the registration request
// operations of epic E2 on r: registration_request_list,
// registration_request_approve and registration_request_reject. r's catalog
// must hold them (ops.RegistrationRequestOps), as the Default catalog does
// while the build switch of the epic is on.
//
// The dispatcher has already authorised the caller with read or operate on
// their own user resource; the decider is asked again for manage, to tell
// admins apart (decision D4): an admin sees and decides every request and
// approves without a code, another user only the requests linked to them,
// with the code. A Worker identity and a key bound to a Worker are refused,
// so a credential on a machine never decides a request.
func RegisterRegistrationRequestHandlers(r *Registry, svc RegistrationRequestService, dec Decider) error {
	if svc == nil || dec == nil {
		return errors.New("api: the registration request handlers need a service and a decider")
	}
	h := registrationHandlers{svc: svc, callers: invitationHandlers{dec: dec}}
	for _, reg := range []func() error{
		func() error { return HandleTyped(r, ops.OpRegistrationRequestList, h.list) },
		func() error { return HandleTyped(r, ops.OpRegistrationRequestApprove, h.approve) },
		func() error { return HandleTyped(r, ops.OpRegistrationRequestReject, h.reject) },
	} {
		if err := reg(); err != nil {
			return err
		}
	}
	return nil
}

type registrationHandlers struct {
	svc RegistrationRequestService
	// callers tells admins apart (invitationHandlers.isAdmin).
	callers invitationHandlers
}

// caller builds the service caller from the authorised request. An admin's
// API key keeps the rights of an admin only when its scope reaches every
// user; otherwise it decides the requests of its owner, as its owner would
// without them.
func (h registrationHandlers) caller(ctx context.Context, c *Call) (workers.RegistrationCaller, error) {
	p := c.Principal
	if p.UserID == "" || c.Identity.Actor == "" || p.Kind == authz.KindWorker || (p.Kind == authz.KindAPIKey && p.WorkerID != "") {
		return workers.RegistrationCaller{}, NewError(proto.CodeForbidden, "not allowed")
	}
	admin, err := h.callers.isAdmin(ctx, p)
	if err != nil {
		return workers.RegistrationCaller{}, err
	}
	if admin && p.Kind == authz.KindAPIKey {
		admin = holdsHubWideManage(p)
	}
	return workers.RegistrationCaller{
		UserID: p.UserID, Actor: c.Identity.Actor, ActingAs: c.Identity.ActingAs, Admin: admin, IP: c.IP,
	}, nil
}

func (h registrationHandlers) list(ctx context.Context, c *Call, a ops.RegistrationRequestListArgs) (ops.RegistrationRequestListResult, error) {
	caller, err := h.caller(ctx, c)
	if err != nil {
		return ops.RegistrationRequestListResult{}, err
	}
	infos, err := h.svc.ListRequests(ctx, caller, a.State)
	if err != nil {
		return ops.RegistrationRequestListResult{}, err
	}
	out := ops.RegistrationRequestListResult{Requests: make([]ops.RegistrationRequestInfo, 0, len(infos))}
	for _, in := range infos {
		row := ops.RegistrationRequestInfo{
			ID: in.ID, WorkerName: in.Name, SourceAddress: in.SourceAddr,
			Identity:     ops.RegistrationIdentity{Provider: in.ProviderID, Email: in.Email},
			LinkedUserID: in.LinkedUserID, Origin: in.Origin, SignInMethod: in.SignInMethod,
			WorkerFingerprint: string(in.WorkerFingerprint), State: in.State,
			CreatedAt: ops.Timestamp(time.UnixMilli(in.CreatedAt)), ExpiresAt: ops.Timestamp(time.UnixMilli(in.ExpiresAt)),
		}
		if in.OS != "" || in.Arch != "" {
			row.Platform = in.OS + "/" + in.Arch
		}
		if caller.Admin {
			row.ConfirmationCode = in.ConfirmationCode
		}
		out.Requests = append(out.Requests, row)
	}
	return out, nil
}

func (h registrationHandlers) approve(ctx context.Context, c *Call, a ops.RegistrationRequestApproveArgs) (ops.RegistrationRequestApproveResult, error) {
	caller, err := h.caller(ctx, c)
	if err != nil {
		return ops.RegistrationRequestApproveResult{}, err
	}
	w, err := h.svc.Approve(ctx, caller, workers.RegistrationApproval{
		ID: a.ID, WorkerFingerprint: a.WorkerFingerprint, ConfirmationCode: a.ConfirmationCode, OwnerID: a.OwnerID,
	})
	if err != nil {
		var ra interface{ RetryAfter() time.Duration }
		if errors.As(err, &ra) {
			e := *ErrorOf(err)
			e.RetryAfter = ra.RetryAfter()
			return ops.RegistrationRequestApproveResult{}, &e
		}
		return ops.RegistrationRequestApproveResult{}, err
	}
	return ops.RegistrationRequestApproveResult{WorkerID: w.ID, OwnerID: w.OwnerID}, nil
}

func (h registrationHandlers) reject(ctx context.Context, c *Call, a ops.RegistrationRequestRejectArgs) (ops.WriteResult, error) {
	caller, err := h.caller(ctx, c)
	if err != nil {
		return ops.WriteResult{}, err
	}
	if err := h.svc.Reject(ctx, caller, a.ID, a.Reason); err != nil {
		return ops.WriteResult{}, err
	}
	return ops.WriteResult{Outcome: ops.OutcomeDelivered}, nil
}
