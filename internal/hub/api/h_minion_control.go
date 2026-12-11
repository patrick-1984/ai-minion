package api

// The switch "People and API keys" of a Worker (v0.9.0 Minion control,
// worker_control.user_managed): persons and API keys may use the Worker's
// sessions. Since v0.34.1 it is all that is left of Minion control: master
// sessions and acceptances became grants (grant_set, access_explain) and
// their operations are removed.

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// ControlWorkerBase is what the handlers know of a Worker.
type ControlWorkerBase struct {
	ID, Name, Owner string
	// OwnerID is the owning user's id: a change is stored only while the
	// Worker still has this owner.
	OwnerID string
	Online  bool
	// CanBeMaster is false for a Worker that cannot originate control calls.
	CanBeMaster     bool
	MasterSessionV1 bool
}

// MinionControlStore is what the handlers need; *store.Store implements it.
type MinionControlStore interface {
	ListWorkerControl(ctx context.Context) (map[string]store.WorkerControlRow, error)
	// SetWorkerControlIfSeen checks the owner the change was decided for and
	// what the caller saw (its optional precondition) in the transaction of
	// the write.
	SetWorkerControlIfSeen(ctx context.Context, workerID, owner string, userManaged, ifUserManaged *bool) error
}

var _ MinionControlStore = (*store.Store)(nil)

// RegisterMinionControl registers control_list and control_set_worker
// (manage: admins).
func RegisterMinionControl(r *Registry, st MinionControlStore, workers func(context.Context) ([]ControlWorkerBase, error)) error {
	if st == nil || workers == nil {
		return errors.New("api: the Minion control handlers need a store and the Workers")
	}
	h := controlHandlers{st: st, workers: workers, pinW: newOwnerPins[ops.ControlSetWorkerArgs]()}
	// The setter is decided (and audited) on the Worker it changes.
	for _, reg := range []error{
		HandleTyped(r, ops.OpControlList, h.list),
		HandleTyped(r, ops.OpControlSetWorker, h.setWorker, WithResource(h.resource)),
	} {
		if reg != nil {
			return reg
		}
	}
	return nil
}

type controlHandlers struct {
	st      MinionControlStore
	workers func(context.Context) ([]ControlWorkerBase, error)
	// The owner the setter was decided for, captured with the decision
	// (resource) and checked again in the store's write transaction.
	pinW *ownerPins[ops.ControlSetWorkerArgs]
}

func (h controlHandlers) list(ctx context.Context, c *Call, _ ops.ControlListArgs) (ops.ControlListResult, error) {
	// The list covers every Worker: an API key limited to some resources
	// may not read it.
	if err := requireHubWideScope(c.Principal); err != nil {
		return ops.ControlListResult{}, err
	}
	base, err := h.workers(ctx)
	if err != nil {
		return ops.ControlListResult{}, err
	}
	ctl, err := h.st.ListWorkerControl(ctx)
	if err != nil {
		return ops.ControlListResult{}, err
	}
	out := make([]ops.ControlWorker, 0, len(base))
	for _, b := range base {
		c, ok := ctl[b.ID]
		if !ok {
			c = store.WorkerControlRow{UserManaged: true}
		}
		out = append(out, ops.ControlWorker{WorkerID: b.ID, Name: b.Name, Owner: b.Owner, Online: b.Online,
			UserManaged: c.UserManaged, CanBeMaster: b.CanBeMaster, MasterSessionV1: b.MasterSessionV1})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return ops.ControlListResult{Workers: out}, nil
}

func ownerErr(err error) error {
	switch {
	case errors.Is(err, store.ErrControlChanged):
		return NewError(proto.CodeConflict, "changed by someone else meanwhile; nothing was saved, decide again on what the Hub has now")
	case errors.Is(err, store.ErrWorkerOwnerChanged):
		return NewError(proto.CodeConflict, "the Worker changed owner meanwhile; reload and decide again")
	case errors.Is(err, store.ErrWorkerNotFound):
		return NewError(proto.CodeNotFound, "no such Worker")
	}
	return err
}

func (h controlHandlers) setWorker(ctx context.Context, c *Call, a ops.ControlSetWorkerArgs) (ops.WriteResult, error) {
	var owners []string
	var err error
	if p, ok := c.Args.(*ops.ControlSetWorkerArgs); ok {
		owners, err = pinned(h.pinW.take(p))
	} else {
		owners, err = pinned("", false)
	}
	if err != nil {
		return ops.WriteResult{}, err
	}
	c.AuditDetail = workerControlDetail(a)
	if err := h.st.SetWorkerControlIfSeen(ctx, a.WorkerID, owners[0], a.UserManaged, a.IfUserManaged); err != nil {
		return ops.WriteResult{}, ownerErr(err)
	}
	return delivered(), nil
}

// resource derives the Worker the setter changes and captures its owner.
func (h controlHandlers) resource(_ authz.Principal, args any) (authz.Resource, error) {
	ctx, cancel := context.WithTimeout(context.Background(), trustCaptureTimeout)
	defer cancel()
	a, ok := args.(*ops.ControlSetWorkerArgs)
	if !ok || a.WorkerID == "" {
		return nil, NewError(proto.CodeInvalidArgument, "worker_id is required")
	}
	owner := ""
	if base, err := h.workers(ctx); err == nil {
		for _, b := range base {
			if b.ID == a.WorkerID {
				owner = b.OwnerID
			}
		}
	}
	h.pinW.put(a, owner)
	return authz.WorkerResource{ID: a.WorkerID}, nil
}

// pinned returns the owners captured with the decision; a Worker unknown then
// fails closed.
func pinned(owners string, ok bool) ([]string, error) {
	parts := strings.Split(owners, "\x00")
	if !ok {
		return nil, NewError(proto.CodeNotFound, "not found")
	}
	for _, p := range parts {
		if p == "" {
			return nil, NewError(proto.CodeNotFound, "not found")
		}
	}
	return parts, nil
}

// workerControlDetail is the audit detail of control_set_worker: the switch
// the call set.
func workerControlDetail(a ops.ControlSetWorkerArgs) string {
	if a.UserManaged == nil {
		return ""
	}
	return "user_managed=" + strconv.FormatBool(*a.UserManaged)
}
