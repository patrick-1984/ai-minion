package ops

import "reflect"

// OpAccessMatrix is the read-only "who reaches what" matrix: every master
// session and the sessions on other Workers it reaches, with the layer that
// blocks a pair an acceptance covers. Nothing decides from it; it is a
// snapshot with an "as of" time.
const OpAccessMatrix = "access_matrix"

// Values of AccessSource.Proof: how the Hub knows the source session.
const (
	AccessProofClaimed  = "claimed"  // a name the Worker reports
	AccessProofVerified = "verified" // a kernel-proven terminal (a grant tied to it)
)

// Levels of AccessCell.Granted and InEffect. A name-only master session holds
// control; a session-bound (verified) master holds message, because its
// catalog is sessions_list, session_snapshot and a submitted prompt to an
// agent pane; a direct grant holds any of the three.
const (
	AccessLevelView    = "view"
	AccessLevelMessage = "message"
	AccessLevelControl = "control"
)

// OpAccessExplain answers "why can (or cannot) this session reach that one":
// the layers of one pair, in order, computed by the code of the matrix.
const OpAccessExplain = "access_explain"

// Values of AccessCheck.State.
const (
	AccessCheckPass    = "pass"
	AccessCheckFail    = "fail"
	AccessCheckSkip    = "skip" // not evaluated: nothing to judge (no grant covers the pair)
	AccessCheckUnknown = "unknown"
	// AccessCheckInfo is a note that decides nothing (v0.34.0): the people
	// switch of the target Worker.
	AccessCheckInfo = "info"
)

// Values of AccessCheck.ID, in the order access_explain reports them.
const (
	AccessCheckCaller    = "caller"
	AccessCheckGrant     = "grant"
	AccessCheckAuthority = "authority"
	AccessCheckTime      = "time"
	AccessCheckSharing   = "sharing"
	AccessCheckWorkers   = "workers"
	// AccessCheckPeople is the note on the people switch of the target
	// Worker: it is about persons and API keys, never about sessions.
	AccessCheckPeople      = "people"
	AccessCheckPreviewOnly = "preview_only"
)

// Values of AccessCell.BlockedBy: the first layer that fails, in this order.
// A master cell starts at owner_rule; a grant cell goes suspended, expired,
// authority and then the Worker layers.
const (
	AccessBlockedSuspended     = "suspended"
	AccessBlockedExpired       = "expired"
	AccessBlockedAuthority     = "authority"
	AccessBlockedOwnerRule     = "owner_rule"
	AccessBlockedWorkerPending = "worker_pending"
	AccessBlockedNotShared     = "not_shared"
	AccessBlockedWorkerOffline = "worker_offline"
	// AccessBlockedOwnerInactive: the owner of the source Worker is not an
	// active account, so the Hub refuses every call of that Worker.
	AccessBlockedOwnerInactive = "owner_inactive"
	// AccessBlockedSourceIncarnation: the grant is bound to one incarnation
	// of the source session; the call path does not read such grants yet.
	AccessBlockedSourceIncarnation = "source_incarnation"
	// AccessBlockedPreviewOnlyUnknown is reserved: the Hub does not know a
	// Worker's preview-only policy yet.
	AccessBlockedPreviewOnlyUnknown = "preview_only_unknown"
)

// AccessMatrixArgs are the arguments of access_matrix.
type AccessMatrixArgs struct {
	// WorkerID keeps only the pairs with this Worker at either end.
	WorkerID string `json:"worker_id,omitempty"`
}

// AccessSource is one session that reaches (or would reach) other Workers.
type AccessSource struct {
	WorkerID   string `json:"worker_id"`
	WorkerName string `json:"worker_name"`
	Owner      string `json:"owner"`
	Session    string `json:"session"`
	Proof      string `json:"proof"`
	// Masked: the session belongs to another owner; Session is then
	// "a session of <owner>", not its name.
	Masked bool `json:"masked,omitempty"`
}

// AccessTarget is one session a source reaches or is blocked from.
type AccessTarget struct {
	WorkerID   string `json:"worker_id"`
	WorkerName string `json:"worker_name"`
	Owner      string `json:"owner"`
	Online     bool   `json:"online"`
	Session    string `json:"session"`
	// Masked: see AccessSource.Masked.
	Masked bool `json:"masked,omitempty"`
}

// AccessCell is one source-target pair an acceptance covers. Source and
// Target index AccessMatrixResult.Sources and Targets; a pair without a cell
// has no access.
type AccessCell struct {
	Source  int    `json:"source"`
	Target  int    `json:"target"`
	Granted string `json:"granted"`
	// InEffect is the level that works now; empty while a layer blocks it.
	InEffect string `json:"in_effect"`
	// Via is "master" or, later, the id of a direct grant.
	Via       string `json:"via"`
	BlockedBy string `json:"blocked_by"`
	// CommandShell is true when the direct grant of the cell marks the target
	// as a command shell of the source (A116): typing there from the source
	// needs no force on a Worker that knows the flag.
	CommandShell bool `json:"command_shell,omitempty"`
}

// AccessMatrixResult is the matrix at one moment.
type AccessMatrixResult struct {
	AsOf    Timestamp      `json:"as_of"`
	Sources []AccessSource `json:"sources"`
	Targets []AccessTarget `json:"targets"`
	Cells   []AccessCell   `json:"cells"`
	// Converted is true when the Hub runs on the one access model (v0.34.0):
	// every route is a grant. Since v0.34.1 a Hub always does.
	Converted bool `json:"converted"`
	// Workers are the Workers the caller may see (an administrator every
	// one, anyone else their own), with what they share and the grants that
	// touch them: the Workers table of the Access page.
	Workers []AccessWorkerFacts `json:"workers"`
	// Grants are what each grant the caller may see gives by itself now
	// (v0.34.1): a cell names only the grant that wins its pair, so a grant
	// that another one outranks has no cell of its own. A grant that covers
	// no live session now is not listed.
	Grants []AccessGrantEffect `json:"grants,omitempty"`
}

// AccessGrantEffect is what one grant gives by itself now, over the live
// target sessions it covers (counted once each, whatever the number of
// source sessions).
type AccessGrantEffect struct {
	ID string `json:"id"`
	// InEffect is the highest level it gives now on any covered session;
	// empty when every one is blocked.
	InEffect string `json:"in_effect,omitempty"`
	// Covered and Reached count the target sessions it covers and those on
	// which it is in effect now.
	Covered int `json:"covered"`
	Reached int `json:"reached"`
	// BlockedBy is the first blocking layer of a grant in effect nowhere.
	BlockedBy string `json:"blocked_by,omitempty"`
}

// AccessWorkerFacts is one Worker of the Access page.
type AccessWorkerFacts struct {
	WorkerID   string `json:"worker_id"`
	WorkerName string `json:"worker_name"`
	Owner      string `json:"owner"`
	Online     bool   `json:"online"`
	Pending    bool   `json:"pending,omitempty"`
	// Shares is the number of live sessions its share rule includes;
	// SharesKnown is false while the Worker is offline (its list is not
	// known), Shares is then 0.
	Shares      int  `json:"shares"`
	SharesKnown bool `json:"shares_known"`
	// Sessions are the names of the live sessions it shares now (the Shares
	// of them), in natural order: the choices of the pickers of the Access
	// page. Empty while the Worker is offline.
	Sessions []string `json:"sessions,omitempty"`
	// NoSessions is true for an online Worker that lists no session at all
	// while its share rule includes new ones: it shares nothing only because
	// nobody has started a session on it yet.
	NoSessions bool `json:"no_sessions,omitempty"`
	// PeopleAndKeys is the user-managed switch: persons and API keys may use
	// its sessions. It is never about sessions of other Workers.
	PeopleAndKeys bool `json:"people_and_keys"`
	// GrantsIn are the grants that reach it (its sessions are their target),
	// GrantsOut the grants from its sessions.
	GrantsIn  int `json:"grants_in"`
	GrantsOut int `json:"grants_out"`
}

// AccessExplainArgs name one pair. TargetSession may be empty: the question
// is then about the whole target Worker (v0.34.0), also one that shares no
// session.
type AccessExplainArgs struct {
	SourceWorkerID string `json:"source_worker_id"`
	SourceSession  string `json:"source_session"`
	TargetWorkerID string `json:"target_worker_id"`
	TargetSession  string `json:"target_session,omitempty"`
}

// AccessCheck is one layer of the answer. Code is the stable reason of the
// state (one of the AccessCode* values or, for a failing layer, the
// AccessBlocked* value the matrix names); Text says the same for a person.
// Fix, when set, is a relative URL of the page where the failing layer can be
// changed.
type AccessCheck struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Code  string `json:"code"`
	Text  string `json:"text"`
	Fix   string `json:"fix,omitempty"`
}

// Values of AccessCheck.Code that are not an AccessBlocked* value.
const (
	AccessCodeCallerClaimed  = "caller_claimed"
	AccessCodeCallerVerified = "caller_verified"
	AccessCodeGrant          = "grant"
	AccessCodeNoGrant        = "no_grant"
	AccessCodeSameWorker     = "same_worker"
	AccessCodeNoSuchSession  = "no_such_session"
	AccessCodeAuthorityOK    = "authority_ok"
	AccessCodeTimeOK         = "time_ok"
	AccessCodeShared         = "shared"
	AccessCodeWorkersOK      = "workers_ok"
	// AccessCodeMessageAsView: the workers check passes, but the target
	// Worker does not announce prompts to agent panes only, so a Message
	// level works as View.
	AccessCodeMessageAsView = "message_as_view"
	AccessCodeSkipped       = "skipped"
	// AccessCodeNoSharedSession: the target Worker is online and shares no
	// session, so a grant to it reaches nothing (v0.34.0).
	AccessCodeNoSharedSession = "no_shared_session"
	// AccessCodeShareUnknown: the target Worker is offline; what it shares
	// is not known.
	AccessCodeShareUnknown = "share_unknown"
	// AccessCodeSourceNotShared: grants for every shared session of the
	// source Worker, or for everyone, cover the pair but the calling session
	// is not shared by its Worker.
	AccessCodeSourceNotShared = "source_not_shared"
	// AccessCodePeopleOn and AccessCodePeopleOff are the people switch of
	// the target Worker (AccessCheckPeople).
	AccessCodePeopleOn  = "people_on"
	AccessCodePeopleOff = "people_off"
)

// AccessGrantReach is one grant that covers the pair of an access_explain,
// with what it gives by itself: so it is plain which grants keep access when
// one of them is revoked (v0.34.0).
type AccessGrantReach struct {
	ID string `json:"id"`
	// SourceScope is "session", "worker" or "everyone"; TargetSession is
	// empty for every shared session of the target Worker.
	SourceScope   string `json:"source_scope"`
	TargetSession string `json:"target_session,omitempty"`
	// Level is the level of the grant; for a grant tied to a terminal the
	// level the master lane serves (at most message).
	Level string `json:"level"`
	// InEffect is what the grant gives now by itself; empty while one of its
	// layers (BlockedBy) blocks it.
	InEffect  string `json:"in_effect"`
	BlockedBy string `json:"blocked_by,omitempty"`
	// Blockers are every layer that blocks the grant, the first one
	// (BlockedBy) included.
	Blockers []string `json:"blockers,omitempty"`
	// Proof is "claimed" or "verified" (tied to one prepared terminal).
	Proof string `json:"proof"`
	// Serves names what the route of the grant serves, for a person.
	Serves       string `json:"serves"`
	FilesPull    bool   `json:"files_pull,omitempty"`
	FilesPush    bool   `json:"files_push,omitempty"`
	AppsInstall  bool   `json:"apps_install,omitempty"`
	Pipe         bool   `json:"pipe,omitempty"`
	CommandShell bool   `json:"command_shell,omitempty"`
	// ConvertedFrom is "master" for a grant imported from Minion control.
	ConvertedFrom string `json:"converted_from,omitempty"`
}

// AccessExplainResult is the answer for one pair: what works now, through
// which grant ("master" or a grant id), and every layer in order. Every
// failing layer is reported, not only the first (v0.34.0); authority and
// time are "skip" when no grant covers the pair. Grants lists every grant
// that covers the pair, each with what it gives by itself; Notes are remarks
// for a person (an app install needs no shared session).
type AccessExplainResult struct {
	Source   AccessSource       `json:"source"`
	Target   AccessTarget       `json:"target"`
	InEffect string             `json:"in_effect"`
	Via      string             `json:"via"`
	Checks   []AccessCheck      `json:"checks"`
	Grants   []AccessGrantReach `json:"grants"`
	Notes    []string           `json:"notes,omitempty"`
}

func init() {
	Register(Op{Name: OpAccessExplain,
		Summary: "Explain why one session can or cannot reach a session, or a whole Worker, on another Worker: every layer in order, every one that fails, and every grant that covers the pair with what it gives by itself.",
		Scope:   ScopeHub, Actions: MustActionSet(ActionRead),
		Args: reflect.TypeFor[AccessExplainArgs](), Result: reflect.TypeFor[AccessExplainResult]()})
	Register(Op{Name: OpAccessMatrix,
		Summary: "Show which sessions reach which sessions on other Workers through grants, and the layer that blocks a pair (an admin sees every Worker, others their own).",
		Scope:   ScopeHub, Actions: MustActionSet(ActionRead),
		Args: reflect.TypeFor[AccessMatrixArgs](), Result: reflect.TypeFor[AccessMatrixResult]()})
}
