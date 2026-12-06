package api

import (
	"context"
	"errors"
	"fmt"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// WorkerAccessSource answers worker_access_get (epic E4, change map item
// H30); *workers.Service implements it.
type WorkerAccessSource interface {
	WorkerAccess(ctx context.Context, workerID string) (ops.WorkerAccessGetResult, error)
}

// WorkerOwnerStore names the owner of a Worker; *store.Store implements it.
type WorkerOwnerStore interface {
	WorkerOwner(ctx context.Context, id string) (string, error)
}

var _ WorkerOwnerStore = (*store.Store)(nil)

// RegisterWorkerAccess registers worker_access_get in r: who can access a
// Worker, from the access map the Hub would send it now, and the serial of
// the map the Worker acknowledged. Without the operation in the catalog of r
// it fails.
//
// The dispatcher has decided read on the Worker named by worker_id. The
// handler asks more: the caller is the Worker's owner, or holds manage on the
// Worker (an administrator). Anyone who reads the Worker only through a
// grant, and a Worker identity, are refused: the map names every person, API
// key and Worker with a right on it.
func RegisterWorkerAccess(r *Registry, src WorkerAccessSource, st WorkerOwnerStore, dec Decider) error {
	if src == nil || st == nil || dec == nil {
		return errors.New("api: worker_access_get needs the access maps, a store and a decider")
	}
	h := workerAccessHandler{src: src, st: st, dec: dec}
	if err := HandleTyped(r, ops.OpWorkerAccessGet, h.get); err != nil {
		return fmt.Errorf("api: register worker_access_get: %w", err)
	}
	return nil
}

type workerAccessHandler struct {
	src WorkerAccessSource
	st  WorkerOwnerStore
	dec Decider
}

var errWorkerAccessNotAllowed = NewError(proto.CodeForbidden,
	"only the owner of this Worker or an administrator can see who can access it")

func (h workerAccessHandler) get(ctx context.Context, c *Call, a ops.WorkerAccessGetArgs) (ops.WorkerAccessGetResult, error) {
	p := c.Principal
	if p.UserID == "" || p.Kind == authz.KindWorker {
		return ops.WorkerAccessGetResult{}, errWorkerAccessNotAllowed
	}
	owner, err := h.st.WorkerOwner(ctx, a.WorkerID)
	switch {
	case errors.Is(err, store.ErrWorkerNotFound):
		return ops.WorkerAccessGetResult{}, NewError(proto.CodeNotFound, "the Worker does not exist")
	case err != nil:
		return ops.WorkerAccessGetResult{}, err
	case owner != p.UserID:
		err := h.dec.Decide(ctx, p, ops.MustActionSet(ops.ActionManage), authz.WorkerResource{ID: a.WorkerID})
		if err != nil {
			if e := ErrorOf(err); e.Code != proto.CodeForbidden && e.Code != proto.CodeNotFound {
				return ops.WorkerAccessGetResult{}, err
			}
			return ops.WorkerAccessGetResult{}, errWorkerAccessNotAllowed
		}
		return h.src.WorkerAccess(ctx, a.WorkerID)
	}
	res, err := h.src.WorkerAccess(ctx, a.WorkerID)
	if err != nil {
		return ops.WorkerAccessGetResult{}, err
	}
	// The map is read after the owner: a Worker reassigned in between shows
	// the new owner's people and keys, which the former owner may not see.
	if now, err := h.st.WorkerOwner(ctx, a.WorkerID); err != nil || now != owner {
		return ops.WorkerAccessGetResult{}, errWorkerAccessNotAllowed
	}
	return res, nil
}
