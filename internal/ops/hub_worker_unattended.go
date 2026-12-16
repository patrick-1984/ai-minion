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

// OpWorkerUnattended reads the Unattended preset of one Worker as its Worker
// page shows it: whether it is assigned, by whom and when, where the last
// change is on the device, the effective update mode and the hidden-sessions
// facts. OpWorkerUnattendedPanel is the same read under the name of the
// page's panel. Read access on the Worker (like workers_list); it changes
// nothing.
const (
	OpWorkerUnattended      = "worker_unattended"
	OpWorkerUnattendedPanel = "worker_unattended_panel"
)

// WorkerUnattendedArgs name the Worker of worker_unattended.
type WorkerUnattendedArgs struct {
	WorkerID string `json:"worker_id"`
}

// Validate checks the Worker id.
func (a WorkerUnattendedArgs) Validate() error {
	if !ValidUUIDv7(a.WorkerID) {
		return invalid("worker_id", "must be a UUIDv7")
	}
	return nil
}

// WorkerUnattendedResult is the answer of worker_unattended, computed live
// like the Worker page: the stored preset, the delivery state from the
// delivery record, the connection and the features the Worker announced, and
// the effective update policy.
type WorkerUnattendedResult struct {
	WorkerID   string `json:"worker_id"`
	Unattended bool   `json:"unattended"`
	// State is where the last change of the preset is: applied (the device
	// stored it), pending (sent, not confirmed yet), saved (offline: applied
	// when it connects), unsupported (its app does not take it live), or ""
	// when nothing was delivered.
	State string `json:"state"`
	// SetBy is the user id of the administrator who assigned the preset and
	// SetAt when; absent when it is not assigned.
	SetBy string     `json:"set_by,omitempty"`
	SetAt *Timestamp `json:"set_at,omitempty"`
	// UpdateMode is the effective update policy (auto, manual or off) and
	// UpdateModeSource what decides it (hub_off, hub_manual, legacy_ask,
	// unattended, hub_auto, legacy_manual): an explicit Manual or Off wins
	// over the preset.
	UpdateMode       string `json:"update_mode,omitempty"`
	UpdateModeSource string `json:"update_mode_source,omitempty"`
	// HiddenSessions is the Worker's own hidden-sessions choice (allow or
	// refuse); absent when it has none. SessionsHidden: a new session would
	// be hidden; NewSessionRefused why session_create would be refused for
	// the caller.
	HiddenSessions    string `json:"hidden_sessions,omitempty"`
	SessionsHidden    bool   `json:"sessions_hidden,omitempty"`
	NewSessionRefused string `json:"new_session_refused,omitempty"`
	// Online is whether the Worker is connected now.
	Online bool `json:"online"`
}

func init() {
	for _, name := range []string{OpWorkerUnattended, OpWorkerUnattendedPanel} {
		Register(Op{
			Name:    name,
			Summary: "Show the Unattended preset of one Worker as its page shows it: assigned or not, by whom and when, where the change is on the device (applied, pending, saved, unsupported), the effective update mode and the hidden-sessions facts.",
			Scope:   ScopeHub, Actions: MustActionSet(ActionRead),
			Args: reflect.TypeFor[WorkerUnattendedArgs](), Result: reflect.TypeFor[WorkerUnattendedResult](),
		})
	}
	Register(Op{
		Name:    OpWorkerUnattendedSet,
		Summary: "Assign or remove the Unattended preset of one approved Android Worker (one policy action for the whole device; hidden sessions are allowed where it has no own choice). Administrators only.",
		Scope:   ScopeHub, Actions: MustActionSet(ActionManage), Write: true,
		Guards: []Guard{guardWorkerKnown},
		Args:   reflect.TypeFor[WorkerUnattendedSetArgs](), Result: reflect.TypeFor[WriteResult](),
	})
}
