package workers

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Check the encoded frame, including pointer, broker and raw argument paths.
func carriesUsageMonitor(op string, args []byte) bool {
	if op == ops.OpUsageMaintenance || op == ops.OpUsageContextClear || op == ops.OpHarnessUpdates {
		return true
	}
	if op != ops.OpSendText && op != ops.OpWorkerUsage {
		return false
	}
	var a struct {
		Monitor *json.RawMessage `json:"monitor"`
	}
	return json.Unmarshal(args, &a) != nil || a.Monitor != nil
}

// CallUsageMonitor accepts only the typed steps of a scheduled check. The
// collector reads under the Worker's own identity. Input uses the owner who
// designated the session, with ordinary operate rights and no grant elevation.
// It cannot follow a reconnect or survive a stale claim before dispatch.
func (rt *Router) CallUsageMonitor(ctx context.Context, expected Online, args any, current func(context.Context) (bool, error)) (any, error) {
	denied := proto.NewError(proto.CodeForbidden, "the monitor or its Worker connection changed")
	if current == nil || expected.Pending || expected.WorkerID == "" || expected.OwnerID == "" ||
		len(expected.TranscriptHash) == 0 || !expected.HasFeature(proto.FeatureUsageMonitorV1) {
		return nil, denied
	}
	req := CallRequest{WorkerID: expected.WorkerID, Args: args, monitor: true}
	var target *ops.UsageMonitorTarget
	switch a := args.(type) {
	case ops.WorkerUsageArgs:
		if a.Monitor == nil || a.WorkerID != expected.WorkerID || a.Validate() != nil {
			return nil, denied
		}
		target = a.Monitor
		req.Op, req.Principal = ops.OpWorkerUsage, authz.NewWorkerPrincipal(expected.WorkerID)
	case ops.UsageMaintenanceArgs:
		if a.Target.WorkerID != expected.WorkerID || a.Validate() != nil || !expected.HasFeature(proto.FeatureUsageMaintenanceV1) {
			return nil, denied
		}
		target = &a.Monitor
		req.Op, req.Session, req.Principal = ops.OpUsageMaintenance, target.Name, authz.NewSessionPrincipal(expected.OwnerID)
	case ops.UsageContextClearArgs:
		if a.Target.WorkerID != expected.WorkerID || a.Validate() != nil || !expected.HasFeature(proto.FeatureUsageContextClearV1) {
			return nil, denied
		}
		target = &a.Monitor
		req.Op, req.Session, req.Principal = ops.OpUsageContextClear, target.Name, authz.NewSessionPrincipal(expected.OwnerID)
	case ops.SendTextArgs:
		if !expected.HasFeature(proto.FeatureUsageMonitorModelV1) {
			return nil, proto.NewError(proto.CodeUnsupportedOp, "update the Worker to use an isolated quota check")
		}
		if a.Monitor == nil || a.Target.WorkerID != expected.WorkerID || a.Validate() != nil {
			return nil, denied
		}
		target = a.Monitor
		req.Op, req.Session, req.Principal = ops.OpSendText, target.Name, authz.NewSessionPrincipal(expected.OwnerID)
	default:
		return nil, denied
	}
	if target.PrivatePrompt && !expected.HasFeature(proto.FeatureUsagePrivateMonitorV1) {
		return nil, proto.NewError(proto.CodeUnsupportedOp, "the Worker does not support private subscription checks")
	}
	req.admit = func(_ context.Context, on Online) (authz.Principal, error) {
		if on.Pending || on.WorkerID != expected.WorkerID || on.OwnerID != expected.OwnerID {
			return authz.Principal{}, denied
		}
		if !bytes.Equal(on.TranscriptHash, expected.TranscriptHash) {
			// A reconnect retires this attempt, never the owner's selection.
			return authz.Principal{}, proto.NewError(proto.CodeWorkerOffline, "the monitor connection was replaced")
		}
		if !on.HasFeature(proto.FeatureUsageMonitorV1) || req.Op == ops.OpSendText && !on.HasFeature(proto.FeatureUsageMonitorModelV1) ||
			req.Op == ops.OpUsageMaintenance && !on.HasFeature(proto.FeatureUsageMaintenanceV1) ||
			req.Op == ops.OpUsageContextClear && !on.HasFeature(proto.FeatureUsageContextClearV1) ||
			target.PrivatePrompt && !on.HasFeature(proto.FeatureUsagePrivateMonitorV1) {
			return authz.Principal{}, proto.NewError(proto.CodeUnsupportedOp, "the connected Worker does not support monitoring")
		}
		return req.Principal, nil
	}
	req.beforeSend = func(string) error {
		ok, err := current(ctx)
		if err != nil {
			return err
		}
		if !ok {
			return denied
		}
		if ctx.Err() != nil || !target.Live(time.Now()) {
			return context.DeadlineExceeded
		}
		return nil
	}
	return rt.Call(ctx, req)
}
