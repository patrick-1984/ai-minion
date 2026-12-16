package ops

import "reflect"

// OpWorkerUnattendedSet assigns or removes the Unattended preset of one
// approved Android Worker (remote management, contract C1): one policy
// action for the whole device, from its Worker page. The Hub stores it with
// the authorizing administrator and the time, and tells the Worker, which
// keeps the last value for the app. Assigning it also allows hidden sessions
// on that Worker where it has no explicit choice of its own and the Hub
// setting hidden_sessions is user-controlled; the result names any refusal
// that stays in force. Normal Install, Update, Logs, Files and terminal
// actions never depend on it. Administrators only (manage on the Worker),
// audited.
const OpWorkerUnattendedSet = "worker_unattended_set"

// WorkerUnattendedSetArgs are the arguments of worker_unattended_set.
type WorkerUnattendedSetArgs struct {
	WriteArgs
	WorkerID string `json:"worker_id"`
	// Unattended assigns the preset (true) or removes it (false).
	Unattended bool `json:"unattended"`
}

// Validate checks the request id and the Worker id.
func (a WorkerUnattendedSetArgs) Validate() error {
	if err := a.WriteArgs.Validate(); err != nil {
		return err
	}
	if !ValidUUIDv7(a.WorkerID) {
		return invalid("worker_id", "must be a UUIDv7")
	}
	return nil
}

func init() {
	Register(Op{
		Name:    OpWorkerUnattendedSet,
		Summary: "Assign or remove the Unattended preset of one approved Android Worker (one policy action for the whole device; hidden sessions are allowed where it has no own choice). Administrators only.",
		Scope:   ScopeHub, Actions: MustActionSet(ActionManage), Write: true,
		Guards: []Guard{guardWorkerKnown},
		Args:   reflect.TypeFor[WorkerUnattendedSetArgs](), Result: reflect.TypeFor[WriteResult](),
	})
}
