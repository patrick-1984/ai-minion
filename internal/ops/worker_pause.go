package ops

import "reflect"

// Names of the connected pause operations of a Worker (AND-09). The Worker
// keeps its Hub link while work is paused; the Hub reads the state and can
// resume work. Pausing work stays a local choice on the device.
const (
	// OpWorkerPauseState reads whether work is paused on a Worker, with the
	// revision of that state.
	OpWorkerPauseState = "worker_pause_state"
	// OpWorkerResumeWork resumes work on a Worker whose work is paused. It is
	// idempotent: a Worker that is not paused answers its state unchanged.
	OpWorkerResumeWork = "worker_resume_work"
)

// WorkPauseState is the authoritative work pause of a Worker.
type WorkPauseState struct {
	// Paused is true while the Worker takes no new work.
	Paused bool `json:"paused"`
	// Revision grows by one with every change; a client compares it to tell
	// a fresh answer from a stale one.
	Revision int64 `json:"revision"`
	// UpdatedAt is when the state last changed; absent before the first
	// change.
	UpdatedAt *Timestamp `json:"updated_at,omitempty"`
	// Source is who changed it last: "local" (the device) or "hub".
	Source string `json:"source,omitempty"`
	// Error is "corrupt" or "unreadable" when the saved state could not be
	// read: work then stays paused until it is resumed, which repairs it.
	Error string `json:"error,omitempty"`
}

// WorkerPauseStateArgs are the arguments of worker_pause_state.
type WorkerPauseStateArgs struct {
	WorkerID string `json:"worker_id"`
}

// WorkerResumeWorkArgs are the arguments of worker_resume_work.
type WorkerResumeWorkArgs struct {
	WorkerID string `json:"worker_id"`
}

func init() {
	owner := MustActionSet(ActionOperate, ActionManage)
	Register(Op{
		Name:    OpWorkerPauseState,
		Summary: "Read whether work is paused on a Worker (it stays connected but takes no new work), with the revision of that state.",
		Scope:   ScopeWorker, Actions: owner,
		Args: reflect.TypeFor[WorkerPauseStateArgs](), Result: reflect.TypeFor[WorkPauseState](),
	})
	Register(Op{
		Name:    OpWorkerResumeWork,
		Summary: "Resume work on a Worker whose work is paused; idempotent, answers the state in force with its revision.",
		Scope:   ScopeWorker, Actions: owner, Mutates: true,
		Args: reflect.TypeFor[WorkerResumeWorkArgs](), Result: reflect.TypeFor[WorkPauseState](),
	})
}
