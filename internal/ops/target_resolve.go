package ops

import "reflect"

// OpTargetResolve is the call operation with which a Worker that signs its
// calls (epic E5, change map item H31) resolves a target given as text
// ("worker-name:session-name", "owner/worker-name:session-name" or a session
// code) into {worker_id, session_name, pane} before it signs the call that
// names it: the target Worker can check a signature only over a target that
// names its own Worker id. The Hub answers it itself, on the call stream of
// the Worker only, with the resolution it applies to a target given as text in
// any call of that stream. It is in no catalog: not in REST, the command line
// or MCP.
const OpTargetResolve = "target_resolve"

// TargetResolveArgs are the arguments of target_resolve. The caller gives
// Target as text; the Hub resolves it before the operation runs. Op is the
// operation of the call the target is resolved for: the Hub resolves it
// under the credential that call is decided on, so that both find the same
// target.
type TargetResolveArgs struct {
	Target Target `json:"target"`
	Op     string `json:"op,omitempty"`
}

// Validate checks the resolved target: it names a Worker and a session.
func (a TargetResolveArgs) Validate() error {
	if a.Target.WorkerID == "" {
		return invalid("target", "must be given as text, for example worker-name:session-name")
	}
	return a.Target.Validate()
}

// TargetResolveOp returns the declaration of target_resolve: its result is
// the resolved target. The call server of the Hub serves it; it is not
// registered in the Default catalog.
func TargetResolveOp() Op {
	return Op{
		Name:    OpTargetResolve,
		Summary: "Resolve a target given as text into the Worker id, the session name and the pane, for the calling Worker.",
		Scope:   ScopeHub,
		// The resolution finds only the Workers the caller may read.
		Actions: MustActionSet(ActionRead),
		Args:    reflect.TypeFor[TargetResolveArgs](), Result: reflect.TypeFor[Target](),
	}
}
