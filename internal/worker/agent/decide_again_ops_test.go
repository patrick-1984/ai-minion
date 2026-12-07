package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// withdrawnCall is the context of a request of the Hub whose access map in
// force no longer allows it: its connection holds no map.
func withdrawnCall(op string) context.Context {
	return context.WithValue(context.Background(), mapCallKey{}, &mapCall{maps: &linkMap{}, rq: policymap.Request{Op: op}})
}

func wantWithdrawnErr(t *testing.T, what string, err error) {
	t.Helper()
	ae, ok := AsAPIError(err)
	if !ok || ae.Code != proto.CodeForbidden || ae.Reason != proto.CodeAccessWithdrawn {
		t.Fatalf("%s: %v, want forbidden access_withdrawn", what, err)
	}
}

// The actions of the Hub that are not writes of a session are decided again
// by the access map in force right before they act (e4 followups 4).
func TestHubActionsDecidedAgainByTheMap(t *testing.T) {
	t.Run("worker_debug", func(t *testing.T) {
		d, _, _, _ := newTestDebug(t, true)
		rq := debugRequest(ops.OpWorkerDebug, ops.WorkerDebugArgs{WorkerID: "w-self", Enabled: true})
		_, err := d.handleDebug(withdrawnCall(rq.Op), rq)
		wantWithdrawnErr(t, "worker_debug", err)
		if d.state().Debug {
			t.Fatal("debug logging was switched on")
		}
	})
	t.Run("worker_update", func(t *testing.T) {
		withVersion(t, "v0.9.0")
		inst := &fakeInstaller{}
		u, _ := newTestUpdate(t, inst)
		rq := updateRequest(ops.OpWorkerUpdate, ops.WorkerUpdateArgs{WorkerID: "w-self", Version: "v0.9.1"})
		_, err := u.handleUpdate(withdrawnCall(rq.Op), rq)
		wantWithdrawnErr(t, "worker_update", err)
		if u.busy.Load() {
			t.Fatal("the update started")
		}
	})
	t.Run("adb_disable", func(t *testing.T) {
		e, fake := adbEnv(t)
		_, err := e.ex.Execute(withdrawnCall(ops.OpAdbDisable), Request{Op: ops.OpAdbDisable, Actions: allActions,
			Args: mustJSON(t, ops.AdbDisableArgs{WorkerID: shareWorkerID}), Origin: &proto.Origin{}})
		wantWithdrawnErr(t, "adb_disable", err)
		if !fake.Status().Enabled {
			t.Fatal("device control was disabled")
		}
	})
}

// worker_logs is decided again as a running read: a withdrawal ends it with
// access_withdrawn (e4 followups 12, worker_logs not tracked as a read).
func TestWorkerLogsIsARunningRead(t *testing.T) {
	r := newMapRig(t, 1, mapEnforcement)
	started, start := onceSignal()
	r.setRun(func(ctx context.Context, _ Request) (json.RawMessage, error) {
		start()
		<-ctx.Done()
		return json.RawMessage(`{"lines":["secret"]}`), nil
	})
	all := []ops.Action{ops.ActionManage, ops.ActionMessage, ops.ActionOperate, ops.ActionRead}
	r.sendMap(0, mapOf(5, reader(all...)))
	frames := r.startOp(0, opRequest(ops.OpWorkerLogs, all, ops.WorkerLogsArgs{WorkerID: "w-1"}))
	awaitSignal(t, started, "the log read")
	r.sendMap(0, mapOf(6))
	got := streamFrames(t, frames)
	wantWithdrawn(t, got[len(got)-1])
}
