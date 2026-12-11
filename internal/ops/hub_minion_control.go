package ops

import "reflect"

// Names of the operations of the switch "People and API keys" of a Worker
// (v0.9.0 Minion control). Since v0.34.1 they are all that is left of Minion
// control: master sessions and acceptances became grants in v0.34.0, and
// their operations (control_set_master, control_set_accept,
// control_set_bound_master, control_check) are removed. Both are
// administrator operations.
const (
	OpControlList      = "control_list"
	OpControlSetWorker = "control_set_worker"
)

// ControlListArgs are the arguments of control_list (none).
type ControlListArgs struct{}

// ControlWorker is the switch of one Worker.
type ControlWorker struct {
	WorkerID    string `json:"worker_id"`
	Name        string `json:"name"`
	Owner       string `json:"owner"`
	Online      bool   `json:"online"`
	UserManaged bool   `json:"user_managed"`
	// CanBeMaster is false for a Worker that cannot originate control calls
	// (a thin Worker, or one older than 0.8.0).
	CanBeMaster     bool `json:"can_be_master"`
	MasterSessionV1 bool `json:"master_session_v1,omitempty"`
}

// ControlListResult lists every Worker's switch.
type ControlListResult struct {
	Workers []ControlWorker `json:"workers"`
}

// ControlSetWorkerArgs change the switch of one Worker; an absent member
// stays.
type ControlSetWorkerArgs struct {
	WriteArgs
	WorkerID    string `json:"worker_id"`
	UserManaged *bool  `json:"user_managed,omitempty"`
	// IfUserManaged states the value the caller saw (an optional
	// precondition): the change answers conflict when the stored switch is no
	// longer that, because someone else changed it.
	IfUserManaged *bool `json:"if_user_managed,omitempty"`
}

// guardControlOwner is KEEP: a change is stored only while the Workers it
// names still have the owners it was decided for (a removal or reassignment
// in between is never undone).
var guardControlOwner = Guard{Name: "control_owner_unchanged", Class: GuardKeep, Reads: "worker.owner"}

func init() {
	manage := MustActionSet(ActionManage)
	Register(Op{Name: OpControlList, Summary: "List every Worker's user-managed switch: people and API keys may use its sessions (admin only).",
		Scope: ScopeHub, Actions: manage,
		Args: reflect.TypeFor[ControlListArgs](), Result: reflect.TypeFor[ControlListResult]()})
	// The setter is a write: the dispatcher audits it (also when it is
	// refused) with the changed Worker as target, and a request id makes a
	// repeat safe.
	Register(Op{Name: OpControlSetWorker, Summary: "Set whether people and API keys may use a Worker's sessions (user-managed; never about sessions of other Workers, which reach it only through grants) (admin only).",
		Scope: ScopeHub, Actions: manage, Write: true, Guards: []Guard{guardWorkerKnown, guardControlOwner},
		Args: reflect.TypeFor[ControlSetWorkerArgs](), Result: reflect.TypeFor[WriteResult]()})
}
