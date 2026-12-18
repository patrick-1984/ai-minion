package workers

import (
	"bytes"
	"context"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// CallHarnessUpdates sends the Hub's switch of the scheduled harness updates
// to the exact connection the scheduler read and returns the Worker's record.
// It runs under the Worker owner's ordinary operate rights and cannot follow
// a reconnect; no other caller can send harness_updates.
func (rt *Router) CallHarnessUpdates(ctx context.Context, expected Online, args ops.HarnessUpdatesArgs) (ops.HarnessUpdatesResult, error) {
	denied := proto.NewError(proto.CodeForbidden, "the Worker connection changed")
	if expected.Pending || expected.WorkerID == "" || expected.OwnerID == "" || len(expected.TranscriptHash) == 0 ||
		!expected.HasFeature(proto.FeatureHarnessUpdatesV1) || args.WorkerID != expected.WorkerID || args.Validate() != nil {
		return ops.HarnessUpdatesResult{}, denied
	}
	req := CallRequest{WorkerID: expected.WorkerID, Args: args, monitor: true, Op: ops.OpHarnessUpdates,
		Principal: authz.NewSessionPrincipal(expected.OwnerID)}
	req.admit = func(_ context.Context, on Online) (authz.Principal, error) {
		if on.Pending || on.WorkerID != expected.WorkerID || on.OwnerID != expected.OwnerID {
			return authz.Principal{}, denied
		}
		if !bytes.Equal(on.TranscriptHash, expected.TranscriptHash) {
			return authz.Principal{}, proto.NewError(proto.CodeWorkerOffline, "the Worker connection was replaced")
		}
		if !on.HasFeature(proto.FeatureHarnessUpdatesV1) {
			return authz.Principal{}, proto.NewError(proto.CodeUnsupportedOp, "the connected Worker does not support harness updates")
		}
		return req.Principal, nil
	}
	res, err := rt.Call(ctx, req)
	if err != nil {
		return ops.HarnessUpdatesResult{}, err
	}
	switch r := res.(type) {
	case ops.HarnessUpdatesResult:
		return r, r.Validate()
	case *ops.HarnessUpdatesResult:
		if r != nil {
			return *r, r.Validate()
		}
	}
	return ops.HarnessUpdatesResult{}, proto.NewError(proto.CodeInternal, "the Worker returned no harness update record")
}
