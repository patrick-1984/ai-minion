package server

import (
	"context"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/testutil/hubstore"
)

// TestCallerInventoryCoversTheWiredCallOps: every operation the assembled Hub
// serves on call streams (the call server's, the ones the modules register on
// the handler, and worker_retire of the call loop) has a row in the caller
// inventory, and every row of a call-stream class is served (e4 followups 13,
// coverage gate vs Hub-registered ops).
func TestCallerInventoryCoversTheWiredCallOps(t *testing.T) {
	reg := DefaultRegistry.Clone()
	var svc *workers.Service
	if err := reg.Register("grab-call-ops", 100000, func(_ context.Context, env *Env) error {
		var err error
		svc, err = Require[*workers.Service](env)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	startHub(t, &Config{DataDir: hubstore.Dir(t)}, reg)
	served := map[string]bool{ops.OpWorkerRetire: true}
	for _, op := range svc.Handler().CallOpNames() {
		served[op] = true
	}
	if len(served) < 3 {
		t.Fatalf("the Hub serves only %v on call streams: the wiring was not read", served)
	}
	for op := range served {
		if _, ok := ops.LookupCallers(op); !ok {
			t.Errorf("%s is served on call streams but has no row in the caller inventory", op)
		}
	}
	for _, r := range ops.CallerInventory() {
		for _, c := range r.Classes {
			switch c {
			case ops.CallerWorkerSelf, ops.CallerNomination, ops.CallerDirectGrant, ops.CallerBoundKey:
				if !served[r.Op] {
					t.Errorf("%s lists the call-stream class %s, but the Hub serves it on no call stream", r.Op, c)
				}
			}
		}
	}
}
