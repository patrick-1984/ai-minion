package ops

// The caller inventory of the access map (epic E4, change map item I1). For
// every operation that the Hub routes to a Worker, and every operation a
// Worker sends on its call stream or its master lane, it states the facts a
// Worker's own decision stands on: the caller classes a request can arrive in
// (K1 to K10 of the access map design), the device and the authority of each
// class, the resource and where the target Worker comes from, the members the
// Hub sets or changes between the call and the request, whether the Hub
// answers the operation itself, whether it has two ends, whether one call can
// reach several Workers, the largest arguments and the enforcement point.
//
// A Worker in map enforcement decides a request of the Hub by the row of its
// operation, so every operation that reaches Workers needs a row; the test
// TestCallerInventory fails when one is added without it. Operations that
// never reach a Worker (Hub operations served only over REST, MCP and the web
// pages, and the device control operations that only a local caller may run)
// have none. The inventory with its findings is
// docs/architecture/proposals/access-map-caller-inventory.md; it shows these
// rows as tables, and the test keeps it equal to them.

import (
	"slices"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// CallerClass is one combination of the device a request comes from and the
// authority it runs under. The values are the class names of the access map
// design. Two classes of the design are facts of an operation instead:
// K8, the two ends of a file transfer ([OpCallers.TwoEnds]), and K10, the
// calls the Hub answers itself ([OpCallers.HubAnswers]).
type CallerClass string

const (
	// CallerUser (K1) is a person: the browser, REST or MCP with a session, or
	// an administrator acting as a user.
	CallerUser CallerClass = "K1"
	// CallerAPIKey (K2) is an API key that is not bound to a Worker, over REST
	// or MCP.
	CallerAPIKey CallerClass = "K2"
	// CallerWorkerSelf (K3) is a Worker's call under its bare identity: read
	// and message on its own Worker, without any grant.
	CallerWorkerSelf CallerClass = "K3"
	// CallerNomination (K4) is a Worker's call under the session-control
	// nomination of the calling session (a name-only master session).
	CallerNomination CallerClass = "K4"
	// CallerDirectGrant (K5) is a Worker's call under a direct session grant
	// whose source covers the calling session.
	CallerDirectGrant CallerClass = "K5"
	// CallerBoundKey (K6) is a Worker's call with an API key bound to that
	// Worker.
	CallerBoundKey CallerClass = "K6"
	// CallerMasterLease (K7) is a call on the master lane of a calling session
	// whose bound master lease the Hub verified.
	CallerMasterLease CallerClass = "K7"
	// CallerHub (K9) is a request the Hub makes on its own, for no caller.
	CallerHub CallerClass = "K9"
)

// CallerPath is how a request of a class enters the Hub.
type CallerPath string

const (
	// PathREST is the REST API, MCP over REST and the web pages of the Hub.
	PathREST CallerPath = "rest"
	// PathCallStream is a call stream ("ca") of a Worker connection.
	PathCallStream CallerPath = "call_stream"
	// PathMasterLane is the master lane of a Worker connection
	// (proto.OpMasterCallV1).
	PathMasterLane CallerPath = "master_lane"
	// PathHub means no caller: the Hub makes the request itself.
	PathHub CallerPath = "hub"
)

// CallerDevice is the device a request of a class comes from.
type CallerDevice string

const (
	// DeviceNone: a person or a script that talks to the Hub directly.
	DeviceNone CallerDevice = "none"
	// DeviceCallingWorker: the Worker whose connection carries the call.
	DeviceCallingWorker CallerDevice = "calling_worker"
	// DeviceHub: the Hub itself.
	DeviceHub CallerDevice = "hub"
)

// OriginSource is the Worker that the origin of a routed request names as its
// source Worker (proto.Origin.SourceWorkerID).
type OriginSource string

const (
	// SourceNone: the origin names no source Worker.
	SourceNone OriginSource = "none"
	// SourceCaller: the calling Worker (for K3 the receiver itself, for K6 the
	// Worker the key is bound to).
	SourceCaller OriginSource = "caller"
	// SourceReceiver: the receiving Worker, named by the Hub although that
	// Worker made no call.
	SourceReceiver OriginSource = "receiver"
)

// RuleKind is a stored rule, or a standing, that can authorize a request.
type RuleKind string

const (
	// RuleUser is a user's own standing: the owner of the Worker, or an
	// administrator (also acting as another user).
	RuleUser RuleKind = "user"
	// RuleAPIKey is an API key: its stored scope and actions intersected with
	// its owner's standing.
	RuleAPIKey RuleKind = "api_key"
	// RuleOwnWorker is the read and message a Worker identity holds on its own
	// Worker and that Worker's sessions.
	RuleOwnWorker RuleKind = "own_worker"
	// RuleNomination was the session-control nomination of a calling session
	// by its name (a master session). Since v0.34.1 the class keeps its name
	// for what took its place: a Control grant by name with the pipe box,
	// which the Hub converted from each nomination.
	RuleNomination RuleKind = "nomination"
	// RuleBoundNomination was the bound master nomination of one verified
	// incarnation of a session; since v0.34.1 a grant tied to that terminal.
	// It counts on the master lane only.
	RuleBoundNomination RuleKind = "bound_nomination"
	// RuleAcceptanceFlags were the file and app flags of an acceptance of the
	// target Worker; since v0.34.1 the boxes of the converted grants.
	RuleAcceptanceFlags RuleKind = "acceptance_flags"
	// RuleDirectGrant is a direct session grant whose source (a session by
	// name, a whole Worker or everyone) covers the calling session: its level
	// and its flags.
	RuleDirectGrant RuleKind = "direct_grant"
	// RulePinnedGrant is a legacy direct grant pinned to one incarnation of a
	// session. It counts on the master lane only.
	RulePinnedGrant RuleKind = "pinned_grant"
	// RuleHub is the Hub's own request.
	RuleHub RuleKind = "hub"
)

// RuleFlag is a flag of a direct grant or of an acceptance row that an
// operation reads from the rule of a calling Worker.
type RuleFlag string

const (
	// FlagNone: the operation reads no flag.
	FlagNone RuleFlag = ""
	// FlagCommandShell lets typed input of a Control grant skip the shell_pane
	// guard of its one target session (proto.Origin.ShellOK). It authorizes
	// nothing by itself.
	FlagCommandShell RuleFlag = "command_shell"
	// FlagFilesPull gives file_read (list and pull).
	FlagFilesPull RuleFlag = "files_pull"
	// FlagFilesPush gives file_write (push).
	FlagFilesPush RuleFlag = "files_push"
	// FlagAppsInstall gives app_install.
	FlagAppsInstall RuleFlag = "apps_install"
)

// CallResource is what the decision of an operation names.
type CallResource string

const (
	// CallResourceSession is one session of the target Worker.
	CallResourceSession CallResource = "session"
	// CallResourceWorker is the target Worker.
	CallResourceWorker CallResource = "worker"
	// CallResourceCaller is the calling Worker's own enrollment; no decision
	// of authz is made, the connection names it.
	CallResourceCaller CallResource = "caller"
	// CallResourceWorkers is every Worker the caller may read (a listing).
	CallResourceWorkers CallResource = "workers"
	// CallResourceDesktop is a Hub-owned RDP desktop available through an explicit grant.
	CallResourceDesktop CallResource = "desktop"
	// CallResourceInner is the resource of the operation an envelope carries.
	CallResourceInner CallResource = "inner"
)

// TargetSource says where the target Worker of a request comes from.
type TargetSource string

const (
	// TargetFromTarget is target.worker_id of the arguments. The Hub resolves
	// a target given as text ("worker:session") into the object first.
	TargetFromTarget TargetSource = "target"
	// TargetFromWorkerID is the worker_id member of the arguments.
	TargetFromWorkerID TargetSource = "worker_id"
	// TargetFromRequest is the worker_id of the request, outside the typed
	// arguments; the routed request carries it as target_worker_id.
	TargetFromRequest TargetSource = "request"
	// TargetFromCaller is the Worker whose connection carries the call.
	TargetFromCaller TargetSource = "caller"
	// TargetFromTransfer is the stored transfer that transfer_id names.
	TargetFromTransfer TargetSource = "transfer"
	// TargetFromNone: the operation has no target Worker.
	TargetFromNone TargetSource = "none"
	// TargetFromInner is the target of the operation an envelope carries.
	TargetFromInner TargetSource = "inner"
)

// EnforcementPoint is where a request is decided at its target.
type EnforcementPoint string

const (
	// EnforceOpServer is the op server and the executor of the target Worker:
	// the origin, the request actions intersected with the local policy, the
	// action of the operation and its local checks. A write checks the policy
	// again before it records its request id.
	EnforceOpServer EnforcementPoint = "op_server"
	// EnforceFileEnd is the op server, then the file end of the target
	// Worker: its local file switch, preview-only for a receive, and the data
	// leg bound to the transfer id and the leg token.
	EnforceFileEnd EnforcementPoint = "file_end"
	// EnforceHub means no Worker takes part: the Hub alone decides.
	EnforceHub EnforcementPoint = "hub"
	// EnforceInner is the enforcement point of the operation an envelope
	// carries.
	EnforceInner EnforcementPoint = "inner"
)

// CallerClassFacts are the facts of one caller class.
type CallerClassFacts struct {
	Class CallerClass
	// Path is how a request of the class enters the Hub.
	Path CallerPath
	// Device is the device the request comes from.
	Device CallerDevice
	// Origin is the kind of the origin the Hub sends with the routed request.
	Origin proto.OriginKind
	// Source is the Worker the origin names as its source Worker.
	Source OriginSource
	// Proof is the source_proof of the calling session in the origin when the
	// class names one (proto.OriginProofClaimed or proto.OriginProofVerified),
	// "" when it names none.
	Proof string
	// Rules are the stored rules that can authorize a request of the class.
	Rules []RuleKind
}

// OpCallers is the row of one operation.
type OpCallers struct {
	// Op is the wire name of the operation: an operation of the catalog, or a
	// call operation of internal/proto.
	Op string
	// Classes are the caller classes in which a request of the operation is
	// accepted, sorted.
	Classes []CallerClass
	// Flag is the flag the operation reads from the rule of a calling Worker.
	Flag RuleFlag
	// Resource is what the decision names.
	Resource CallResource
	// Target is where the target Worker comes from.
	Target TargetSource
	// HubMembers are the argument members the Hub sets or changes between the
	// call and the request it routes, sorted.
	HubMembers []string
	// HubAnswers is true when no Worker receives the operation: the Hub
	// answers it itself on every path (K10).
	HubAnswers bool
	// TwoEnds is true for an operation with two ends (K8): the target Worker
	// and the caller, which is always the other end.
	TwoEnds bool
	// SeveralWorkers is true when one call makes requests on more than one
	// Worker.
	SeveralWorkers bool
	// MaxArgs bounds the encoded arguments, in bytes, that reach the target
	// Worker (for an operation the Hub answers: the arguments it reads):
	// 64 KiB when every member has a limit the Hub checks before it routes,
	// the frame limit when a member is bounded by the frame only.
	MaxArgs int
	// Enforcement is where the request is decided at its target.
	Enforcement EnforcementPoint
}

// smallArgs bounds the arguments of an operation whose members all have a
// limit that the Hub checks before it routes the request.
const smallArgs = 64 << 10

var callerClasses = []CallerClassFacts{
	{Class: CallerUser, Path: PathREST, Device: DeviceNone, Origin: proto.OriginUser, Source: SourceNone,
		Rules: []RuleKind{RuleUser}},
	{Class: CallerAPIKey, Path: PathREST, Device: DeviceNone, Origin: proto.OriginAPIKey, Source: SourceNone,
		Rules: []RuleKind{RuleAPIKey}},
	{Class: CallerWorkerSelf, Path: PathCallStream, Device: DeviceCallingWorker, Origin: proto.OriginWorker, Source: SourceCaller,
		Proof: proto.OriginProofClaimed, Rules: []RuleKind{RuleOwnWorker}},
	{Class: CallerNomination, Path: PathCallStream, Device: DeviceCallingWorker, Origin: proto.OriginWorker, Source: SourceCaller,
		Proof: proto.OriginProofClaimed, Rules: []RuleKind{RuleNomination, RuleAcceptanceFlags}},
	{Class: CallerDirectGrant, Path: PathCallStream, Device: DeviceCallingWorker, Origin: proto.OriginWorker, Source: SourceCaller,
		Proof: proto.OriginProofClaimed, Rules: []RuleKind{RuleDirectGrant}},
	{Class: CallerBoundKey, Path: PathCallStream, Device: DeviceCallingWorker, Origin: proto.OriginAPIKey, Source: SourceCaller,
		Rules: []RuleKind{RuleAPIKey}},
	{Class: CallerMasterLease, Path: PathMasterLane, Device: DeviceCallingWorker, Origin: proto.OriginWorker, Source: SourceCaller,
		Proof: proto.OriginProofVerified, Rules: []RuleKind{RuleBoundNomination, RuleAcceptanceFlags, RuleDirectGrant, RulePinnedGrant}},
	{Class: CallerHub, Path: PathHub, Device: DeviceHub, Origin: proto.OriginWorker, Source: SourceReceiver,
		Rules: []RuleKind{RuleHub}},
}

// The members the Hub sets on the file transfer it admitted.
var fileLegMembers = []string{"leg_token", "max_bytes", "max_entries", "transfer_id"}

var callerInventory = []OpCallers{
	{Op: OpAdbDisable, Classes: []CallerClass{CallerUser, CallerAPIKey},
		Resource: CallResourceWorker, Target: TargetFromWorkerID, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpAdbStatus, Classes: []CallerClass{CallerUser, CallerAPIKey},
		Resource: CallResourceWorker, Target: TargetFromWorkerID, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpAnswer, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerNomination, CallerDirectGrant},
		Resource: CallResourceSession, Target: TargetFromTarget, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpAppInstall, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerNomination, CallerDirectGrant, CallerMasterLease},
		Flag: FlagAppsInstall, Resource: CallResourceWorker, Target: TargetFromWorkerID, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpAppInstallCancel, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerNomination, CallerDirectGrant, CallerMasterLease},
		Flag: FlagAppsInstall, Resource: CallResourceWorker, Target: TargetFromWorkerID, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpAppInstallStatus, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerNomination, CallerDirectGrant, CallerMasterLease},
		Flag: FlagAppsInstall, Resource: CallResourceWorker, Target: TargetFromWorkerID, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: proto.OpAppJobV1, Classes: []CallerClass{CallerWorkerSelf},
		Resource: CallResourceCaller, Target: TargetFromCaller, HubAnswers: true, MaxArgs: smallArgs, Enforcement: EnforceHub},
	{Op: OpDeviceHandsoff, Classes: []CallerClass{CallerUser, CallerAPIKey}, Flag: FlagAppsInstall,
		Resource: CallResourceWorker, Target: TargetFromWorkerID, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpDevicePackages, Classes: []CallerClass{CallerUser, CallerAPIKey}, Flag: FlagAppsInstall,
		Resource: CallResourceWorker, Target: TargetFromWorkerID, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: proto.OpDiagReportV1, Classes: []CallerClass{CallerWorkerSelf},
		Resource: CallResourceCaller, Target: TargetFromCaller, HubAnswers: true, MaxArgs: proto.StreamFrameLimit, Enforcement: EnforceHub},
	{Op: OpFileList, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerNomination, CallerDirectGrant, CallerMasterLease},
		Flag: FlagFilesPull, Resource: CallResourceSession, Target: TargetFromTarget, MaxArgs: proto.StreamFrameLimit, Enforcement: EnforceFileEnd},
	{Op: OpFilePull, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerNomination, CallerDirectGrant, CallerMasterLease},
		Flag: FlagFilesPull, Resource: CallResourceSession, Target: TargetFromTarget, HubMembers: fileLegMembers, TwoEnds: true,
		MaxArgs: proto.StreamFrameLimit, Enforcement: EnforceFileEnd},
	{Op: OpFilePush, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerNomination, CallerDirectGrant, CallerMasterLease},
		Flag: FlagFilesPush, Resource: CallResourceSession, Target: TargetFromTarget, HubMembers: fileLegMembers, TwoEnds: true,
		MaxArgs: proto.StreamFrameLimit, Enforcement: EnforceFileEnd},
	{Op: OpFileReceipt, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerWorkerSelf},
		Resource: CallResourceSession, Target: TargetFromTransfer, HubAnswers: true, MaxArgs: proto.StreamFrameLimit, Enforcement: EnforceHub},
	{Op: OpHarnessUpdates, Classes: []CallerClass{CallerUser},
		Resource: CallResourceWorker, Target: TargetFromWorkerID, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: proto.OpLocalAuditV1, Classes: []CallerClass{CallerWorkerSelf},
		Resource: CallResourceCaller, Target: TargetFromCaller, HubAnswers: true, MaxArgs: smallArgs, Enforcement: EnforceHub},
	{Op: proto.OpMasterCallV1, Classes: []CallerClass{CallerMasterLease},
		Resource: CallResourceInner, Target: TargetFromInner, MaxArgs: proto.MasterFrameLimit, Enforcement: EnforceInner},
	{Op: OpPipeRead, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerWorkerSelf, CallerNomination, CallerBoundKey},
		Resource: CallResourceSession, Target: TargetFromTarget, HubAnswers: true, MaxArgs: smallArgs, Enforcement: EnforceHub},
	{Op: OpPipeSend, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerWorkerSelf, CallerNomination, CallerBoundKey},
		Resource: CallResourceSession, Target: TargetFromTarget, HubMembers: []string{"message_id"}, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpPipeWait, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerWorkerSelf, CallerNomination, CallerBoundKey},
		Resource: CallResourceSession, Target: TargetFromTarget, HubAnswers: true, MaxArgs: smallArgs, Enforcement: EnforceHub},
	{Op: OpRDPClipboardCopy, Classes: []CallerClass{CallerUser, CallerWorkerSelf},
		Resource: CallResourceDesktop, Target: TargetFromNone, HubAnswers: true, MaxArgs: smallArgs, Enforcement: EnforceHub},
	{Op: OpRDPClipboardGet, Classes: []CallerClass{CallerUser, CallerWorkerSelf},
		Resource: CallResourceDesktop, Target: TargetFromNone, HubAnswers: true, MaxArgs: smallArgs, Enforcement: EnforceHub},
	{Op: OpRDPClipboardSet, Classes: []CallerClass{CallerUser, CallerWorkerSelf},
		Resource: CallResourceDesktop, Target: TargetFromNone, HubAnswers: true, MaxArgs: proto.StreamFrameLimit, Enforcement: EnforceHub},
	{Op: OpRDPInput, Classes: []CallerClass{CallerUser, CallerWorkerSelf},
		Resource: CallResourceDesktop, Target: TargetFromNone, HubAnswers: true, MaxArgs: proto.StreamFrameLimit, Enforcement: EnforceHub},
	{Op: OpRDPList, Classes: []CallerClass{CallerUser, CallerWorkerSelf},
		Resource: CallResourceDesktop, Target: TargetFromNone, HubAnswers: true, MaxArgs: smallArgs, Enforcement: EnforceHub},
	{Op: OpRDPObserve, Classes: []CallerClass{CallerUser, CallerWorkerSelf},
		Resource: CallResourceDesktop, Target: TargetFromNone, HubAnswers: true, MaxArgs: smallArgs, Enforcement: EnforceHub},
	{Op: OpSendKeys, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerNomination, CallerDirectGrant},
		Flag: FlagCommandShell, Resource: CallResourceSession, Target: TargetFromTarget, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpSendText, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerNomination, CallerDirectGrant, CallerMasterLease},
		Flag: FlagCommandShell, Resource: CallResourceSession, Target: TargetFromTarget, HubMembers: []string{"agent_only", "submit"},
		MaxArgs: proto.StreamFrameLimit, Enforcement: EnforceOpServer},
	{Op: OpSessionCapture, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerNomination, CallerDirectGrant},
		Resource: CallResourceSession, Target: TargetFromTarget, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpSessionCreate, Classes: []CallerClass{CallerUser, CallerAPIKey},
		Resource: CallResourceWorker, Target: TargetFromRequest, MaxArgs: proto.StreamFrameLimit, Enforcement: EnforceOpServer},
	{Op: OpSessionKeepSet, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerNomination, CallerDirectGrant},
		Resource: CallResourceSession, Target: TargetFromTarget, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpSessionSnapshot, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerNomination, CallerDirectGrant, CallerMasterLease},
		Resource: CallResourceSession, Target: TargetFromTarget, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpSessionsList, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerNomination, CallerDirectGrant, CallerMasterLease},
		Resource: CallResourceWorker, Target: TargetFromRequest, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpSetTask, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerNomination, CallerDirectGrant},
		Resource: CallResourceSession, Target: TargetFromTarget, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpShareGet, Classes: []CallerClass{CallerUser, CallerAPIKey},
		Resource: CallResourceWorker, Target: TargetFromWorkerID, HubMembers: []string{"with_revision"}, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpShareSet, Classes: []CallerClass{CallerUser, CallerAPIKey},
		Resource: CallResourceWorker, Target: TargetFromWorkerID, HubMembers: []string{"op_seq", "with_revision"},
		MaxArgs: proto.StreamFrameLimit, Enforcement: EnforceOpServer},
	{Op: OpTargetResolve, Classes: []CallerClass{CallerWorkerSelf, CallerNomination, CallerDirectGrant, CallerBoundKey},
		Resource: CallResourceWorkers, Target: TargetFromNone, HubAnswers: true, MaxArgs: smallArgs, Enforcement: EnforceHub},
	{Op: OpUsageContextClear, Classes: []CallerClass{CallerUser},
		Resource: CallResourceSession, Target: TargetFromTarget, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpUsageMaintenance, Classes: []CallerClass{CallerUser},
		Resource: CallResourceSession, Target: TargetFromTarget, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpWorkerDebug, Classes: []CallerClass{CallerUser, CallerAPIKey},
		Resource: CallResourceWorker, Target: TargetFromWorkerID, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpWorkerLogs, Classes: []CallerClass{CallerUser, CallerAPIKey},
		Resource: CallResourceWorker, Target: TargetFromWorkerID, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpWorkerPauseState, Classes: []CallerClass{CallerUser, CallerAPIKey},
		Resource: CallResourceWorker, Target: TargetFromWorkerID, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpWorkerResumeWork, Classes: []CallerClass{CallerUser, CallerAPIKey},
		Resource: CallResourceWorker, Target: TargetFromWorkerID, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpWorkerRetire, Classes: []CallerClass{CallerWorkerSelf},
		Resource: CallResourceCaller, Target: TargetFromCaller, HubAnswers: true, MaxArgs: smallArgs, Enforcement: EnforceHub},
	{Op: OpWorkerUpdate, Classes: []CallerClass{CallerUser, CallerAPIKey},
		Resource: CallResourceWorker, Target: TargetFromWorkerID, MaxArgs: proto.StreamFrameLimit, Enforcement: EnforceOpServer},
	{Op: OpWorkerUpdateStatus, Classes: []CallerClass{CallerUser, CallerAPIKey},
		Resource: CallResourceWorker, Target: TargetFromWorkerID, MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpWorkerUsage, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerHub},
		Resource: CallResourceWorker, Target: TargetFromWorkerID, HubMembers: []string{"account_id", "after_event", "claude_quota"},
		MaxArgs: smallArgs, Enforcement: EnforceOpServer},
	{Op: OpWorkersList, Classes: []CallerClass{CallerUser, CallerAPIKey, CallerNomination, CallerDirectGrant, CallerMasterLease},
		Resource: CallResourceWorkers, Target: TargetFromNone, HubAnswers: true, MaxArgs: smallArgs, Enforcement: EnforceHub},
}

// CallerClasses returns the facts of every caller class, in class order.
func CallerClasses() []CallerClassFacts {
	out := make([]CallerClassFacts, len(callerClasses))
	for i, c := range callerClasses {
		c.Rules = slices.Clone(c.Rules)
		out[i] = c
	}
	return out
}

// CallerInventory returns the row of every operation, sorted by name.
func CallerInventory() []OpCallers {
	out := make([]OpCallers, len(callerInventory))
	for i, r := range callerInventory {
		out[i] = r.clone()
	}
	return out
}

// LookupCallers returns the row of the operation op.
func LookupCallers(op string) (OpCallers, bool) {
	for _, r := range callerInventory {
		if r.Op == op {
			return r.clone(), true
		}
	}
	return OpCallers{}, false
}

// HubOwnedMembers returns the argument members of op that are the Hub's own
// on a signed call (epic E5): the members the Hub sets or changes between the
// call and the request (the column HubMembers of the inventory, not the
// producer list of [HiddenMember]), sorted. The Hub relays them in hub_args;
// the target takes each of them from hub_args, or its default, and never
// from the caller's signed bytes, and every other member from those bytes
// only. One exception: submit of send_text stays the caller's signed member;
// in map enforcement the Hub's submit counts only for the prompt of a Message
// grant, a send_text the target's access map allows as that prompt and not as
// signed, and in the legacy model (no map) the Hub's submit applies (caller
// inventory, finding 3). nil for an operation that has none or no row.
func HubOwnedMembers(op string) []string {
	r, ok := LookupCallers(op)
	if !ok || len(r.HubMembers) == 0 {
		return nil
	}
	return r.HubMembers
}

// clone returns a copy that shares no slice memory with r.
func (r OpCallers) clone() OpCallers {
	r.Classes = slices.Clone(r.Classes)
	r.HubMembers = slices.Clone(r.HubMembers)
	return r
}
