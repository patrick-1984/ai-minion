package ops

import "reflect"

// OpWorkerRightsGet answers what the caller may do on one Worker, or one of
// its sessions, now (AND-23, D9): each action decided by the Hub's own
// authorization for this exact caller and destination, the People and API
// keys switch included, with the reason of a refusal; the expiry and session
// limit of the caller's API key; and the direct grants the caller's calling
// session carries there, with their expiry. It changes nothing.
const OpWorkerRightsGet = "worker_rights_get"

// WorkerRightsGetArgs name the destination.
type WorkerRightsGetArgs struct {
	WorkerID string `json:"worker_id"`
	// Session narrows the destination to one session; empty is the Worker
	// itself. (Not session_name: the call itself is decided on the Worker,
	// so that a session the caller may not use is still answered with why.)
	Session string `json:"session,omitempty"`
}

// Validate checks the Worker id and the session name.
func (a WorkerRightsGetArgs) Validate() error {
	if !ValidUUIDv7(a.WorkerID) {
		return invalid("worker_id", "must be a UUIDv7")
	}
	if a.Session != "" && !ValidSessionName(a.Session) {
		return invalid("session", "invalid session name")
	}
	return nil
}

// WorkerRight is one action as the Hub decides it now.
type WorkerRight struct {
	Action  Action `json:"action"`
	Allowed bool   `json:"allowed"`
	// Reason says why it is refused; empty when allowed.
	Reason string `json:"reason,omitempty"`
}

// WorkerRightsGrant is a direct grant the caller's calling session carries on
// the destination.
type WorkerRightsGrant struct {
	ID            string     `json:"id"`
	TargetSession string     `json:"target_session,omitempty"`
	Level         string     `json:"level"`
	Flags         []RuleFlag `json:"flags,omitempty"`
	ExpiresAt     *Timestamp `json:"expires_at,omitempty"`
	Suspended     bool       `json:"suspended,omitempty"`
}

// WorkerRightsGetResult is the answer of worker_rights_get.
type WorkerRightsGetResult struct {
	Rights []WorkerRight `json:"rights"`
	// KeyExpiresAt is when the caller's API key expires (absent: none, or
	// not a key); KeySessions are the sessions of this Worker a
	// session-limited key is restricted to.
	KeyExpiresAt *Timestamp `json:"key_expires_at,omitempty"`
	KeySessions  []string   `json:"key_sessions,omitempty"`
	// Grants are the direct grants of the caller's calling session that
	// reach the destination (a Worker caller only).
	Grants []WorkerRightsGrant `json:"grants,omitempty"`
}

// WorkerRightsActions are the actions worker_rights_get reports, in order.
var WorkerRightsActions = []Action{ActionRead, ActionOperate, ActionFileRead, ActionFileWrite, ActionAppInstall}

func init() {
	Register(Op{
		Name:    OpWorkerRightsGet,
		Summary: "Show what you may do on one Worker or session now: each action as the Hub decides it for you, why one is refused, your key's expiry and the grants your session carries there.",
		Scope:   ScopeHub,
		Actions: MustActionSet(ActionRead, ActionOperate, ActionFileRead, ActionFileWrite, ActionAppInstall),
		Args:    reflect.TypeFor[WorkerRightsGetArgs](), Result: reflect.TypeFor[WorkerRightsGetResult](),
	})
}
