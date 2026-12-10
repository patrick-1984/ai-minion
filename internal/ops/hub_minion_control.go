package ops

import (
	"reflect"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Names of the Minion control operations (v0.9.0, A17). On a Hub that still
// runs on the old rules a session controls sessions on other Workers when it
// is a master session on its Worker and the target Worker accepts control
// from that Worker. On a Hub that converted them into grants (v0.34.0, the
// one access model) only the user-managed switch is left: the operations for
// master sessions, acceptances and terminal nominations are refused with
// conflict and a pointer to grant_set, and they are removed in the next
// release. All of them are administrator operations.
const (
	OpControlList           = "control_list"
	OpControlSetWorker      = "control_set_worker"
	OpControlSetMaster      = "control_set_master"
	OpControlSetBoundMaster = "control_set_bound_master"
	OpControlSetAccept      = "control_set_accept"
	OpControlCheck          = "control_check"
)

// ControlListArgs are the arguments of control_list (none).
type ControlListArgs struct{}

// ControlMaster is one master session of a Worker.
type ControlMaster struct {
	SessionName string `json:"session_name"`
	// Legacy is true for a migrated v0.8 grant, whose old targets still limit it.
	Legacy bool `json:"legacy,omitempty"`
}

// ControlBoundMaster is the durable revision of one Worker session name.
// Inactive revisions protect against delayed mutations, including old creates.
type ControlBoundMaster struct {
	SessionName   string `json:"session_name"`
	IncarnationID string `json:"incarnation_id"`
	Generation    uint64 `json:"generation"`
	Master        bool   `json:"master"`
	Attachment    string `json:"attachment"`
}

// ControlMasterCandidate is a live candidate with the current revision of
// its session name. A newly observed name starts at generation zero.
type ControlMasterCandidate struct {
	proto.MasterCandidate
	Generation uint64 `json:"generation"`
	Master     bool   `json:"master"`
	Attachment string `json:"attachment"`
}

// ControlAccept is one Worker a Worker accepts control from.
type ControlAccept struct {
	SourceWorkerID string `json:"source_worker_id"`
	// Sessions limits the acceptance to some sessions; absent means all
	// shared sessions, an empty list means none (the last allowed session
	// ended). A pointer, so that the two never look the same in JSON.
	Sessions *[]string `json:"sessions,omitempty"`
	// FilesPull and FilesPush are the file transfer flags of this acceptance
	// (files.v1): master sessions of the source Worker may list and pull
	// files from, or push files into, the accepted sessions. A flag applies
	// only through this acceptance; one stored before v0.24 has neither.
	FilesPull bool `json:"files_pull,omitempty"`
	FilesPush bool `json:"files_push,omitempty"`
	// AppsInstall lets master sessions of the source Worker install apps on
	// this Android Worker from its Minion files folder (app_install,
	// v0.25.0). Default off; never implied by files_push.
	AppsInstall bool `json:"apps_install,omitempty"`
}

// ControlWorker is the Minion control state of one Worker.
type ControlWorker struct {
	WorkerID    string `json:"worker_id"`
	Name        string `json:"name"`
	Owner       string `json:"owner"`
	Online      bool   `json:"online"`
	UserManaged bool   `json:"user_managed"`
	// AcceptAll: the Worker accepts control from every Worker.
	AcceptAll bool            `json:"accept_all"`
	Accepts   []ControlAccept `json:"accepts"`
	Masters   []ControlMaster `json:"masters"`
	// CanBeMaster is false for a Worker that cannot originate control calls
	// (a thin Worker, or one older than 0.8.0).
	CanBeMaster      bool                     `json:"can_be_master"`
	MasterSessionV1  bool                     `json:"master_session_v1,omitempty"`
	MasterCandidates []ControlMasterCandidate `json:"master_candidates,omitempty"`
	BoundMasters     []ControlBoundMaster     `json:"bound_masters,omitempty"`
}

// ControlListResult lists every Worker's Minion control state.
type ControlListResult struct {
	Workers []ControlWorker `json:"workers"`
}

// ControlSetWorkerArgs change the switches of one Worker; absent members stay.
type ControlSetWorkerArgs struct {
	WriteArgs
	WorkerID    string `json:"worker_id"`
	UserManaged *bool  `json:"user_managed,omitempty"`
	AcceptAll   *bool  `json:"accept_all,omitempty"`
	// IfUserManaged and IfAcceptAll state the values the caller saw (optional
	// preconditions): the change answers conflict when a stored switch is no
	// longer that, because someone else changed it.
	IfUserManaged *bool `json:"if_user_managed,omitempty"`
	IfAcceptAll   *bool `json:"if_accept_all,omitempty"`
}

// ControlSetMasterArgs nominate (master true) or end a master session.
type ControlSetMasterArgs struct {
	WriteArgs
	WorkerID    string `json:"worker_id"`
	SessionName string `json:"session_name"`
	Master      bool   `json:"master"`
	// IfMaster states whether the caller saw the session as a name-only
	// master (an optional precondition): conflict when it is no longer so.
	IfMaster *bool `json:"if_master,omitempty"`
}

// ControlSetBoundMasterArgs changes one session-bound nomination with a
// precondition. The administrative mutation requires an explicit revision,
// even for the first nomination at revision zero.
type ControlSetBoundMasterArgs struct {
	WriteArgs
	WorkerID      string  `json:"worker_id"`
	SessionName   string  `json:"session_name"`
	IncarnationID string  `json:"incarnation_id"`
	Master        bool    `json:"master"`
	IfGeneration  *uint64 `json:"if_generation"`
}

func (a ControlSetBoundMasterArgs) Validate() error {
	if err := a.WriteArgs.Validate(); err != nil {
		return err
	}
	if a.Force {
		return invalid("force", "a bound nomination cannot be forced")
	}
	if err := (Target{WorkerID: a.WorkerID, SessionName: a.SessionName}).Validate(); err != nil {
		return err
	}
	if !ValidUUIDv7(a.WorkerID) {
		return invalid("worker_id", "must be a UUIDv7")
	}
	if !proto.ValidMasterIdentity(a.IncarnationID) {
		return invalid("incarnation_id", "invalid master session identity")
	}
	if a.IfGeneration == nil || *a.IfGeneration > proto.MaxMasterGeneration {
		return invalid("if_generation", "a valid expected nomination revision is required")
	}
	return nil
}

// ControlSetAcceptArgs let the target Worker accept (or stop accepting)
// control from the source Worker.
type ControlSetAcceptArgs struct {
	WriteArgs
	WorkerID       string `json:"worker_id"` // the target Worker
	SourceWorkerID string `json:"source_worker_id"`
	Accept         bool   `json:"accept"`
	// Sessions limits the acceptance to these sessions of the target; absent
	// (null) means all its shared sessions. An empty list is refused.
	Sessions *[]string `json:"sessions,omitempty"`
	// IfState states what the caller saw stored for this pair (an optional
	// precondition): "absent" (no entry), "all", "limited" or "none" (an
	// entry that allows nothing). The change answers conflict when the stored
	// acceptance is in another state, because someone else changed it.
	IfState string `json:"if_state,omitempty"`
	// FilesPull and FilesPush set the file transfer flags of the acceptance
	// (see ControlAccept.FilesPull). Absent keeps the stored flags (unset on a
	// new acceptance); they are refused with accept false.
	FilesPull *bool `json:"files_pull,omitempty"`
	FilesPush *bool `json:"files_push,omitempty"`
	// AppsInstall sets the app install flag of the acceptance (see
	// ControlAccept.AppsInstall). Absent keeps the stored flag; refused with
	// accept false.
	AppsInstall *bool `json:"apps_install,omitempty"`
}

// Validate checks the request id and the file transfer flags: a flag set to
// true needs accept true. Everything else is the handler's question.
func (a ControlSetAcceptArgs) Validate() error {
	if err := a.WriteArgs.Validate(); err != nil {
		return err
	}
	if !a.Accept && ((a.FilesPull != nil && *a.FilesPull) || (a.FilesPush != nil && *a.FilesPush)) {
		return invalid("files_pull", "file transfer flags need accept true")
	}
	if !a.Accept && a.AppsInstall != nil && *a.AppsInstall {
		return invalid("apps_install", "the app install flag needs accept true")
	}
	return nil
}

// The values of ControlSetAcceptArgs.IfState.
const (
	ControlAcceptAbsent  = "absent"
	ControlAcceptAll     = "all"
	ControlAcceptLimited = "limited"
	ControlAcceptNone    = "none"
)

// ControlCheckArgs ask who may control one session.
type ControlCheckArgs struct {
	WorkerID    string `json:"worker_id"`
	SessionName string `json:"session_name"`
}

// ControlChain is one master session that reaches the session, with the
// steps of the chain of trust it passed.
type ControlChain struct {
	WorkerID    string `json:"worker_id"`
	Worker      string `json:"worker"`
	SessionName string `json:"session_name"`
}

// ControlCheckResult explains who may control the session.
type ControlCheckResult struct {
	Controllers []ControlChain `json:"controllers"`
	// Note says why nobody can, when Controllers is empty.
	Note string `json:"note,omitempty"`
}

// guardControlOwner is KEEP: a change is stored only while the Workers it
// names still have the owners it was decided for (a removal or reassignment
// in between is never undone).
var guardControlOwner = Guard{Name: "control_owner_unchanged", Class: GuardKeep, Reads: "worker.owner"}

func init() {
	manage := MustActionSet(ActionManage)
	Register(Op{Name: OpControlList, Summary: "List every Worker's user-managed switch (people and API keys may use its sessions) and, on a Hub that still runs on the old rules, its acceptances and master sessions (admin only).",
		Scope: ScopeHub, Actions: manage,
		Args: reflect.TypeFor[ControlListArgs](), Result: reflect.TypeFor[ControlListResult]()})
	// The setters are writes: the dispatcher audits each one (also when it is
	// refused) with the changed Worker as target, and a request id makes a
	// repeat safe.
	Register(Op{Name: OpControlSetWorker, Summary: "Set whether people and API keys may use a Worker's sessions (user-managed; never about sessions of other Workers). accept_all works only on a Hub that still runs on the old rules and is removed in the next release (admin only).",
		Scope: ScopeHub, Actions: manage, Write: true, Guards: []Guard{guardWorkerKnown, guardControlOwner},
		Args: reflect.TypeFor[ControlSetWorkerArgs](), Result: reflect.TypeFor[WriteResult]()})
	Register(Op{Name: OpControlSetMaster, Summary: "Deprecated, removed in the next release: nominate a master session on a Hub that still runs on the old rules. Refused (conflict) once master sessions became grants (v0.34.0): use grant_set (admin only).",
		Scope: ScopeHub, Actions: manage, Write: true, Guards: []Guard{guardWorkerKnown, guardControlOwner},
		Args: reflect.TypeFor[ControlSetMasterArgs](), Result: reflect.TypeFor[WriteResult]()})
	Register(Op{Name: OpControlSetBoundMaster, Summary: "Deprecated, removed in the next release: nominate or revoke a verified terminal on a Hub that still runs on the old rules. Refused (conflict) once master sessions became grants (v0.34.0): use grant_set with verified, or grant_bind (admin only).",
		Scope: ScopeHub, Actions: manage, Write: true, Guards: []Guard{guardWorkerKnown, guardControlOwner},
		Args: reflect.TypeFor[ControlSetBoundMasterArgs](), Result: reflect.TypeFor[WriteResult]()})
	Register(Op{Name: OpControlSetAccept, Summary: "Deprecated, removed in the next release: let a Worker accept another Worker's master sessions on a Hub that still runs on the old rules. Refused (conflict) once master sessions became grants (v0.34.0): use grant_set (admin only).",
		Scope: ScopeHub, Actions: manage, Write: true, Guards: []Guard{guardWorkerKnown, guardControlOwner},
		Args: reflect.TypeFor[ControlSetAcceptArgs](), Result: reflect.TypeFor[WriteResult]()})
	Register(Op{Name: OpControlCheck, Summary: "Deprecated, removed in the next release: explain which master sessions reach a session on a Hub that still runs on the old rules. Refused (conflict) once master sessions became grants (v0.34.0): use access_explain (admin only).",
		Scope: ScopeHub, Actions: manage,
		Args: reflect.TypeFor[ControlCheckArgs](), Result: reflect.TypeFor[ControlCheckResult]()})
}
