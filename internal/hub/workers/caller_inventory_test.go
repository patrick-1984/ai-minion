package workers

import (
	"context"
	"slices"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// TestCallerInventoryCallOps keeps the caller inventory (ops.CallerInventory)
// equal to what the Hub serves on call streams: every op a call stream serves
// has a row with the classes its authentication admits, and every row with a
// call stream class is served there.
func TestCallerInventoryCallOps(t *testing.T) {
	cs := NewCallServer(CallServerConfig{})
	if err := (&Pipe{}).RegisterCalls(cs); err != nil {
		t.Fatal(err)
	}
	if err := RegisterSessionControlCalls(cs, nil); err != nil {
		t.Fatal(err)
	}
	for _, op := range ops.All() {
		if ops.RDPClientOp(op.Name) {
			if err := cs.Handle(op.Name, func(context.Context, *CallContext, func(any) error) (any, error) {
				return nil, nil
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	has := func(r ops.OpCallers, c ops.CallerClass) bool { return slices.Contains(r.Classes, c) }
	served := map[string]bool{}
	for _, op := range cs.Ops() {
		served[op] = true
		r, ok := ops.LookupCallers(op)
		if !ok {
			t.Errorf("%s is served on call streams but has no row in the caller inventory", op)
			continue
		}
		if ops.RDPClientOp(op) {
			if !slices.Equal(r.Classes, []ops.CallerClass{ops.CallerUser, ops.CallerWorkerSelf}) ||
				!r.HubAnswers || r.Resource != ops.CallResourceDesktop || r.Target != ops.TargetFromNone || proofRequired(op) {
				t.Errorf("%s must be a Hub-answered bare Worker call", op)
			}
			continue
		}
		// Every caller of a call stream may hold a session-control
		// nomination: it wins over a key and adds to the own-Worker rule.
		if !has(r, ops.CallerNomination) {
			t.Errorf("%s: a nominated calling session (K4) is not listed", op)
		}
		// Direct grants are read exactly for directGrantOps.
		if has(r, ops.CallerDirectGrant) != directGrantOps[op] {
			t.Errorf("%s: class K5 is %t, the call server reads direct grants: %t", op, has(r, ops.CallerDirectGrant), directGrantOps[op])
		}
		// A grant-only op refuses the bare Worker identity and a bound key.
		grantOnly := cs.grantOnly[op]
		if has(r, ops.CallerWorkerSelf) == grantOnly || has(r, ops.CallerBoundKey) == grantOnly {
			t.Errorf("%s: classes K3 and K6 must be listed exactly when the op is not grant-only (grant-only: %t)", op, grantOnly)
		}
	}
	// The ops the call loop and the Hub modules serve themselves
	// (Handler.HandleCallOp): for the Worker identity of the connection.
	for _, op := range []string{ops.OpWorkerRetire, proto.OpLocalAuditV1, proto.OpDiagReportV1, ops.OpFileReceipt, proto.OpAppJobV1} {
		served[op] = true
		if r, ok := ops.LookupCallers(op); !ok || !has(r, ops.CallerWorkerSelf) || !r.HubAnswers {
			t.Errorf("%s: the inventory must list it for the calling Worker (K3), answered by the Hub", op)
		}
	}
	for op := range directGrantOps {
		if !served[op] {
			t.Errorf("%s: direct grants are read for it, but no call stream serves it", op)
		}
	}
	for _, r := range ops.CallerInventory() {
		for _, c := range r.Classes {
			switch c {
			case ops.CallerWorkerSelf, ops.CallerNomination, ops.CallerDirectGrant, ops.CallerBoundKey:
				if !served[r.Op] {
					t.Errorf("%s lists the call stream class %s, but no call stream serves it", r.Op, c)
				}
			}
		}
	}
}
