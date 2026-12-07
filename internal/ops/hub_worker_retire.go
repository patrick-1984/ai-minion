package ops

import "reflect"

// OpWorkerRetire is the name of the Hub operation with which a Worker retires
// its own enrollment (AD-8, AD-9, Story 4.7; integrator amendment A-16).
//
// Authorization: the op is served only on a Worker's own `ca` stream, and the
// decision is the KEEP guard retire_self_only on the identity that the
// handshake authenticated. There is no authz.Decide call: authz never grants
// operate to a Worker principal, and the op names no Worker. Story 7.4's call
// authentication must keep it that way. The catalog entry therefore carries the
// action operate only as its classification; it is not a REST, MCP or CLI
// operation (worker_remove is the one for users).
const OpWorkerRetire = "worker_retire"

// guardRetireSelf is KEEP: the Hub removes only the enrollment of the key that
// authenticated the connection the request arrived on, never another Worker's.
var guardRetireSelf = Guard{Name: "retire_self_only", Class: GuardKeep, Reads: "call.principal"}

// The reasons a Worker gives for leaving its Hub with worker_retire (P6). The
// Hub records them in the audit record as reason=<value>.
const (
	// RetireReasonReset: `minion worker reset` on the Worker's machine.
	RetireReasonReset = "reset"
	// RetireReasonReplace: `minion worker up --replace` on the Worker's
	// machine.
	RetireReasonReplace = "replace"
)

// WorkerRetireArgs are the arguments of worker_retire. The Worker is not
// named: the Hub acts on the Worker identity that authenticated the `call`
// stream (AD-10), so a Worker can retire only itself.
type WorkerRetireArgs struct {
	WriteArgs
	// Reason says why the Worker leaves: [RetireReasonReset] or
	// [RetireReasonReplace]; empty for a key renewal. It only labels the audit
	// record: the Hub retires the Worker whatever it says.
	Reason string `json:"reason,omitempty"`
}

// AuditReason returns the reason the Hub records: Reason when it is one of
// the known reasons, otherwise "".
func (a WorkerRetireArgs) AuditReason() string {
	switch a.Reason {
	case RetireReasonReset, RetireReasonReplace:
		return a.Reason
	}
	return ""
}

func init() {
	Register(Op{
		Name: OpWorkerRetire,
		Summary: "Retire the calling Worker's identity: remove its enrollment and leave a tombstone, " +
			"so that the old key gets a signed revoke on its next connect.",
		Scope: ScopeHub, Actions: MustActionSet(ActionOperate), Write: true,
		Guards: []Guard{guardRetireSelf},
		Args:   reflect.TypeFor[WorkerRetireArgs](), Result: reflect.TypeFor[WriteResult](),
	})
}
