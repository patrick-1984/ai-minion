package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// WorkerUnattendedStore is the port of worker_unattended_set; *store.Store
// implements it.
type WorkerUnattendedStore interface {
	SetWorkerUnattended(ctx context.Context, workerID string, on, hiddenUserControlled bool, by string) (bool, store.UnattendedHidden, error)
}

var _ WorkerUnattendedStore = (*store.Store)(nil)

// WorkerUnattendedDeps are the live parts of worker_unattended_set.
type WorkerUnattendedDeps struct {
	// HubHidden returns the Hub setting hidden_sessions as it applies now.
	HubHidden func() string
	// Platform returns the operating system of the Worker as authenticated
	// facts tell it: the signed hello of its connection, or of its last one
	// (D10). "" when the Hub has not seen one. Nil skips the check.
	Platform func(ctx context.Context, workerID string) (string, error)
	// Deliver sends a changed preset to the connected Worker live on its
	// authenticated connection (workers.PolicyDelivery); nil delivers on the
	// next connect only.
	Deliver func(workerID string)
	// State is the delivery state after the change (applied, pending, saved,
	// unsupported); nil reports none.
	State func(ctx context.Context, workerID string) string
}

// RegisterWorkerUnattended registers worker_unattended_set (contract C1) in r.
//
// The dispatcher has decided manage on the Worker named by worker_id (an
// administrator) and audits the call with the new value. The handler stores
// the user id of the administrator with the time. An act-as session and a
// Worker identity are refused, like worker_app_update_set.
func RegisterWorkerUnattended(r *Registry, st WorkerUnattendedStore, deps WorkerUnattendedDeps) error {
	if st == nil || deps.HubHidden == nil {
		return errors.New("api: worker_unattended_set needs a store and the hidden_sessions policy")
	}
	h := workerUnattendedHandlers{st: st, deps: deps}
	if err := HandleTyped(r, ops.OpWorkerUnattendedSet, h.set); err != nil {
		return fmt.Errorf("api: register worker unattended: %w", err)
	}
	return nil
}

type workerUnattendedHandlers struct {
	st   WorkerUnattendedStore
	deps WorkerUnattendedDeps
}

var errWorkerUnattendedNotAllowed = NewError(proto.CodeForbidden,
	"only an administrator, acting as themselves, can make this Worker unattended")

func (h workerUnattendedHandlers) set(ctx context.Context, c *Call, a ops.WorkerUnattendedSetArgs) (ops.WriteResult, error) {
	p := c.Principal
	if c.Identity.Actor == "" || p.UserID == "" || p.Kind == authz.KindWorker || p.ActorID != "" {
		return ops.WriteResult{}, errWorkerUnattendedNotAllowed
	}
	// D10: assigning needs an Android Worker as its authenticated facts say;
	// removal is always allowed.
	if a.Unattended && h.deps.Platform != nil {
		os, err := h.deps.Platform(ctx, a.WorkerID)
		switch {
		case err != nil:
			return ops.WriteResult{}, err
		case os == "":
			return ops.WriteResult{}, NewError(proto.CodeConflict,
				"the Hub has not seen this Worker connect yet, so it cannot tell that it is an Android Worker; assign the preset once it has connected")
		case os != "android":
			return ops.WriteResult{}, NewError(proto.CodeInvalidArgument,
				"the Unattended preset is for an Android Worker (the Minion app); this Worker runs "+os)
		}
	}
	c.AuditDetail = fmt.Sprintf("unattended=%t", a.Unattended)
	hub := h.deps.HubHidden()
	changed, hidden, err := h.st.SetWorkerUnattended(ctx, a.WorkerID, a.Unattended, hub == config.HiddenSessionsUserControlled, p.UserID)
	switch {
	case errors.Is(err, store.ErrWorkerNotFound):
		return ops.WriteResult{}, NewError(proto.CodeNotFound, "the Worker does not exist")
	case errors.Is(err, store.ErrWorkerPending):
		return ops.WriteResult{}, NewError(proto.CodeConflict, "approve this Worker first; the Unattended preset applies to an approved Worker")
	case err != nil:
		return ops.WriteResult{}, err
	}
	res := delivered()
	if changed && h.deps.Deliver != nil {
		h.deps.Deliver(a.WorkerID)
	}
	if a.Unattended {
		res.Warnings = unattendedRefusals(hub, hidden)
	}
	if h.deps.State != nil {
		if w := deliveryNote(h.deps.State(ctx, a.WorkerID)); w != nil {
			res.Warnings = append(res.Warnings, *w)
		}
	}
	return res, nil
}

// WarnPolicyDelivery is the warning code of a preset the device has not
// applied yet (D10).
const WarnPolicyDelivery = "policy_delivery"

// deliveryNote says where the change is when the device has not applied it.
func deliveryNote(state string) *ops.Warning {
	msg := ""
	switch state {
	case "saved":
		msg = "saved on the Hub; the device applies it when it connects"
	case "pending":
		msg = "sent to the device; it is applied once the device confirms it stored it"
	case "unsupported":
		msg = "saved on the Hub, but the device's Minion app is too old to take it live; update the app"
	default:
		return nil
	}
	return &ops.Warning{Code: WarnPolicyDelivery, Message: msg}
}

// unattendedRefusals names the hidden-session refusal that stays in force on
// an unattended Worker (AND-24: show explicit refusals on assignment).
func unattendedRefusals(hub string, hidden store.UnattendedHidden) []ops.Warning {
	switch {
	case hub == config.HiddenSessionsDisabled:
		return []ops.Warning{{Code: WarnHubPolicy,
			Message: "new sessions on this Worker stay refused: hidden sessions are disabled on this Hub for everybody (Hub setting hidden_sessions)"}}
	case hidden == store.UnattendedHiddenKeptRefuse:
		return []ops.Warning{{Code: WarnHubPolicy,
			Message: "new sessions on this Worker stay refused: its own Hidden sessions choice is Refuse (change it under Hidden sessions on this page)"}}
	}
	return nil
}

// WorkerUnattendedReadDeps are the live parts of worker_unattended and
// worker_unattended_panel.
type WorkerUnattendedReadDeps struct {
	// Worker returns one Worker as the principal's workers_list shows it
	// (workers.Router.ListWorkers): the stored preset with its delivery
	// state from the delivery record, the live connection and features, and
	// the effective update policy. ok is false when the principal cannot
	// see it.
	Worker func(ctx context.Context, p authz.Principal, workerID string) (w ops.WorkerInfo, ok bool, err error)
	// Preset returns who assigned the preset and when; nil reports neither.
	Preset func(ctx context.Context, workerID string) (store.WorkerUnattended, bool, error)
}

// RegisterWorkerUnattendedRead registers worker_unattended and its alias
// worker_unattended_panel (one read handler) in r. The dispatcher has decided
// read on the Worker named by worker_id.
func RegisterWorkerUnattendedRead(r *Registry, deps WorkerUnattendedReadDeps) error {
	if deps.Worker == nil {
		return errors.New("api: worker_unattended needs the Worker list")
	}
	for _, name := range []string{ops.OpWorkerUnattended, ops.OpWorkerUnattendedPanel} {
		if err := HandleTyped(r, name, deps.read); err != nil {
			return fmt.Errorf("api: register worker unattended read: %w", err)
		}
	}
	return nil
}

func (d WorkerUnattendedReadDeps) read(ctx context.Context, c *Call, a ops.WorkerUnattendedArgs) (ops.WorkerUnattendedResult, error) {
	w, ok, err := d.Worker(ctx, c.Principal, a.WorkerID)
	switch {
	case err != nil:
		return ops.WorkerUnattendedResult{}, err
	case !ok:
		return ops.WorkerUnattendedResult{}, NewError(proto.CodeNotFound, "the Worker does not exist")
	}
	res := ops.WorkerUnattendedResult{WorkerID: w.ID, Unattended: w.Unattended, State: w.UnattendedState,
		UpdateMode: w.AppUpdate, UpdateModeSource: w.AppUpdateSource,
		SessionsHidden: w.SessionsHidden, NewSessionRefused: w.NewSessionRefused, Online: w.Online}
	if res.UpdateMode == "" {
		// No policy assigned: the Update button only (legacy manual).
		res.UpdateMode, res.UpdateModeSource = ops.WorkerAppUpdateManual, store.AppUpdateSourceLegacyManual
	}
	if w.AllowHiddenSessions != nil {
		res.HiddenSessions = "refuse"
		if *w.AllowHiddenSessions {
			res.HiddenSessions = "allow"
		}
	}
	if w.Unattended && d.Preset != nil {
		if u, ok, err := d.Preset(ctx, w.ID); err == nil && ok {
			res.SetBy = u.By
			if u.At > 0 {
				at := ops.Timestamp(time.UnixMilli(u.At))
				res.SetAt = &at
			}
		}
	}
	return res, nil
}
