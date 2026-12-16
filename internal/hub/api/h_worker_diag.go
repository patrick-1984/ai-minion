package api

import (
	"context"
	"errors"
	"fmt"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// WorkerDiagSource answers worker_diag_status; *workers.Diag implements it.
type WorkerDiagSource interface {
	Status(ctx context.Context, workerID string) (ops.WorkerDiagStatusResult, error)
}

// RegisterWorkerDiag registers worker_diag_status (AND-08, AND-29, AND-32,
// contract C2) in r. The dispatcher has decided operate or manage on the
// Worker named by worker_id: its current owner, an administrator, or an API
// key scoped to it with that action. The answer holds no terminal content.
func RegisterWorkerDiag(r *Registry, src WorkerDiagSource) error {
	if src == nil {
		return errors.New("api: worker_diag_status needs a source")
	}
	if err := HandleTyped(r, ops.OpWorkerDiagStatus, func(ctx context.Context, _ *Call, a ops.WorkerDiagStatusArgs) (ops.WorkerDiagStatusResult, error) {
		res, err := src.Status(ctx, a.WorkerID)
		if errors.Is(err, store.ErrWorkerNotFound) {
			return ops.WorkerDiagStatusResult{}, NewError(proto.CodeNotFound, "the Worker does not exist")
		}
		return res, err
	}); err != nil {
		return fmt.Errorf("api: register worker diag status: %w", err)
	}
	return nil
}
