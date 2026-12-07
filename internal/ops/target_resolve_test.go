package ops

import (
	"errors"
	"slices"
	"testing"
)

// TestCallRelayTargetResolveOp: target_resolve is a valid declaration in no
// catalog (not in REST, the command line or MCP), whose arguments name a
// resolved target and whose result is that target.
func TestCallRelayTargetResolveOp(t *testing.T) {
	op := TargetResolveOp()
	if err := op.validate(); err != nil {
		t.Fatal(err)
	}
	if op.Name != OpTargetResolve || op.Scope != ScopeHub || op.ChangesState() || op.Stream {
		t.Fatalf("declaration = %+v", op)
	}
	if _, ok := Lookup(OpTargetResolve); ok {
		t.Error("target_resolve is in the Default catalog")
	}
	if slices.ContainsFunc(All(), func(o Op) bool { return o.Name == OpTargetResolve }) {
		t.Error("target_resolve is listed by the Default catalog")
	}
	if _, ok := op.NewResult().(*Target); !ok {
		t.Errorf("result type = %T, want the target", op.NewResult())
	}
	ok := TargetResolveArgs{Target: Target{WorkerID: NewUUIDv7(), SessionName: "main", Pane: "0.1"}}
	if err := ok.Validate(); err != nil {
		t.Errorf("a resolved target: %v", err)
	}
	for name, a := range map[string]TargetResolveArgs{
		"no Worker":     {Target: Target{SessionName: "main"}},
		"bad session":   {Target: Target{WorkerID: NewUUIDv7(), SessionName: "a:b"}},
		"bad Worker id": {Target: Target{WorkerID: "w-1", SessionName: "main"}},
	} {
		if err := a.Validate(); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%s: %v, want invalid_argument", name, err)
		}
	}
}
