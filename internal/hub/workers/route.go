package workers

// Story 5.1: Hub op routing and target addressing (AD-2, AD-3, AD-11, AD-12,
// AD-15, AD-18).
//
// A [Router] is the Hub's faithful, permission-checked router for Worker ops:
//
//   - [Router.Resolve] turns the human target "worker-name:session-name" (or
//     "owner/worker-name:session-name") into the canonical ops.Target inside
//     the caller's space, or the act-as space;
//   - [Router.Call] and [Router.Stream] decide the call with authz.Decide,
//     compute the caller's effective actions for the resolved target, open one
//     new op stream, send one op.request that carries them, relay progress
//     and return the result. A write is never retried, and a stream that is
//     lost after the request left yields the outcome "unknown" (AD-15);
//   - [Router.ListWorkers] is the data behind workers_list.
//
// # Wire shape of an op stream (AD-3)
//
// Every frame is a uint32 big-endian length plus one UTF-8 JSON object with a
// "type" field (transport.Stream.WriteFrame). The Hub writes exactly one
// request and the Worker answers with progress frames and then exactly one
// result or error frame, after which the stream closes:
//
//	{"type":"op.request","op":"send_text","request_id":"<uuidv7>",
//	 "args":{...the op's Go argument struct...},"actions":["operate","read"],
//	 "origin":{"kind":"worker","source_worker_id":"...",...}}
//	{"type":"op.progress","data":{...}}      // zero or more; the elements of a streaming op
//	{"type":"op.result","result":{...}}      // exactly one, or:
//	{"type":"error","code":"forbidden","message":"..."}
//
// request_id is the request_id member of the arguments of a write (AD-15) and
// a fresh UUIDv7 for every other op. actions is the caller's effective action
// set on the resolved target (read, operate, message, manage); the Worker
// makes the final message versus operate check and applies its local policy
// whatever the Hub sends (AD-12). For a streaming op every element is an
// op.progress frame and the closing op.result carries no element.

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/obs/compliance"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// DefaultResultTimeout bounds how long the Hub waits for the answer of a
// non-streaming op once the request is sent. A write that runs out of time
// ends as "unknown": the Worker may still apply it.
const DefaultResultTimeout = 2 * time.Minute

// OpRequest is the op.request frame the Hub sends on an op stream.
type OpRequest struct {
	Type      string `json:"type"`
	Op        string `json:"op"`
	RequestID string `json:"request_id"`
	// Args are the arguments as the Hub decided them. A signed call to a
	// target that verifies callers (epic E5) has none: Caller carries the
	// caller's argument bytes and HubArgs the Hub's own members.
	Args    json.RawMessage `json:"args,omitempty"`
	Actions ops.ActionSet   `json:"actions"`
	// Origin is the server-derived provenance of the request (protocol 2.0,
	// mandatory). It is built from the authenticated principal and never from
	// caller JSON (see [Router.originOf]).
	Origin proto.Origin `json:"origin"`
	// TargetWorkerID is the Worker the request was authorized for and is
	// routed to (CallRequest.WorkerID). It is outside the arguments, so the
	// digest of a write's arguments does not change. A Worker that knows it
	// refuses a request that names another Worker; an older Worker ignores it.
	// It is left out when the arguments already name that Worker where the
	// Worker checks them ([routedTargetWorker]).
	TargetWorkerID string `json:"target_worker_id,omitempty"`
	// Caller is the proof of a signed call with the bytes of the caller's
	// arguments, unchanged, for a target that announced
	// proto.FeatureCallSign (epic E5, call_sign.go).
	Caller *proto.RelayedCallerProof `json:"caller,omitempty"`
	// HubArgs are the members of the arguments that are the Hub's own
	// (ops.HubOwnedMembers) on a signed call, as the Hub set them.
	HubArgs json.RawMessage `json:"hub_args,omitempty"`
}

// OpProgress is an op.progress frame: one element of a streaming op, or
// progress of a long op.
type OpProgress struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// OpResult is the op.result frame that ends an op stream.
type OpResult struct {
	Type   string          `json:"type"`
	Result json.RawMessage `json:"result"`
}

// OpStream is the part of a transport stream the Router uses.
// *transport.Stream implements it; tests use a fake.
type OpStream interface {
	WriteFrame(v any) error
	ReadFrame() (json.RawMessage, error)
	Close() error
	// Reset abandons the stream at once.
	Reset()
}

var _ OpStream = (*transport.Stream)(nil)

// Backend is the part of the [Registry] the Router uses.
type Backend interface {
	// Get returns the online record of a Worker.
	Get(workerID string) (Online, bool)
	// OpenOp opens an op stream for op. It returns worker_offline for a
	// Worker that is not connected and unsupported_op, without opening a
	// stream, for an op the Worker did not announce. check, when not nil,
	// decides on the record of the very connection that gets the stream (see
	// [Registry.OpenOpChecked]); its error is returned with nothing opened.
	OpenOp(ctx context.Context, workerID, op string, check func(Online) error, need ...string) (OpStream, error)
}

// RegistryBackend adapts a [Registry] to a [Backend].
func RegistryBackend(r *Registry) Backend { return registryBackend{r} }

type registryBackend struct{ *Registry }

func (b registryBackend) OpenOp(ctx context.Context, workerID, op string, check func(Online) error, need ...string) (OpStream, error) {
	st, link, err := b.openOpCurrent(ctx, workerID, op, check, need...)
	if err != nil {
		return nil, err
	}
	if link != nil {
		return mappedStream{Stream: st, link: link}, nil
	}
	return st, nil
}

// mappedStream is an op stream of a connection in map enforcement: the
// Router asks it, right before it writes the request, whether the Worker
// still holds a current access map ([mapFence]).
type mappedStream struct {
	*transport.Stream
	link *policyLink
}

func (s mappedStream) mapCurrent() bool { return s.link.isCurrent() }

// mapFence is an op stream that can tell whether the connection that took it
// still holds a current access map.
type mapFence interface{ mapCurrent() bool }

// errMapStale ends an attempt whose connection got a change mark (a key or
// a grant revoked) after its stream was opened and before the request was
// written: nothing was sent, and the request is opened and admitted again.
var errMapStale = errors.New("workers: the access map of the Worker changed before the request was sent")

// WorkerRecord is an enrolled Worker as the Hub stores it.
type WorkerRecord struct {
	ID      string
	Name    string
	OwnerID string
	Kind    string
	// Fingerprint is the fingerprint of the Worker's public key (AD-5). The
	// origin of a request from this Worker carries it.
	Fingerprint string
	CreatedAt   time.Time
	// Pending is true while the Worker waits for approval (F-02); EnrollAddr is
	// the client address it enrolled from. A [Directory] lists only approved
	// Workers from Workers; the pending ones come from [AllWorkersDirectory].
	Pending    bool
	EnrollAddr string
	// NeverConnected is true while the Worker has never completed a connect
	// handshake (no first_connected_at): a Worker that enrolled with a code
	// may then get a repair code (worker_enrollment_reissue).
	NeverConnected bool
	// HubCheck is the hub_check of the Worker's last hello ("" when none was
	// reported), kept so that an offline pending Worker still shows it.
	HubCheck string
	// ApprovedAtOnce is true for a Worker that the invitation code it enrolled
	// with approved at once (option "approve at once", epic E1).
	ApprovedAtOnce bool
	// InvitationID is the id of the invitation code the Worker enrolled with
	// ("" for any other way in).
	InvitationID string
}

// Directory lists the enrolled Workers that the Hub may route to: the
// approved ones. A pending Worker (F-02) is not in this list, so it cannot be
// resolved as a target, listed among sessions, or be the source of a request.
// It reads current state on every call.
type Directory interface {
	Workers(ctx context.Context) ([]WorkerRecord, error)
}

// AllWorkersDirectory is a [Directory] that can also list the Workers that
// wait for approval. Only the Workers list and the approval use it.
type AllWorkersDirectory interface {
	Directory
	AllWorkers(ctx context.Context) ([]WorkerRecord, error)
}

// WorkerStore is the part of the store the Hub's Directory reads;
// *store.Store implements it.
type WorkerStore interface {
	ListWorkers(ctx context.Context) ([]store.WorkerRow, error)
}

// StoreDirectory is a [Directory] on the enrolled Workers of the store. It
// holds no SQL (AD-16): it maps store rows to records.
type StoreDirectory struct{ Store WorkerStore }

// Workers returns every approved Worker, ordered by name, then id.
func (d StoreDirectory) Workers(ctx context.Context) ([]WorkerRecord, error) {
	all, err := d.AllWorkers(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(w WorkerRecord) bool { return w.Pending }), nil
}

// AllWorkers returns every enrolled Worker, the pending ones included, ordered
// by name, then id.
func (d StoreDirectory) AllWorkers(ctx context.Context) ([]WorkerRecord, error) {
	rows, err := d.Store.ListWorkers(ctx)
	if err != nil {
		return nil, fmt.Errorf("workers: list workers: %w", err)
	}
	out := make([]WorkerRecord, len(rows))
	for i, w := range rows {
		fp, _ := identity.FingerprintOf(ed25519.PublicKey(w.Pub)) // "" for an invalid key
		out[i] = WorkerRecord{
			ID: w.ID, Name: w.Name, OwnerID: w.OwnerID, Kind: w.Kind,
			Fingerprint: fp.String(),
			CreatedAt:   time.UnixMilli(w.CreatedAt).UTC(),
			Pending:     w.Pending, EnrollAddr: w.EnrollAddr,
			NeverConnected: w.FirstConnectedAt == 0,
			HubCheck:       w.HubCheck,
			ApprovedAtOnce: strings.HasPrefix(w.ApprovedBy, store.ApprovedByInvitation),
			InvitationID:   w.InvitationCodeID,
		}
	}
	return out, nil
}

// RouterConfig configures [NewRouter].
type RouterConfig struct {
	// Telemetry returns the traffic telemetry (op counts); nil: none.
	Telemetry func() Telemetry
	// Backend opens op streams and tells which Workers are online. Required;
	// use [RegistryBackend].
	Backend Backend
	// Directory lists the enrolled Workers. Required.
	Directory Directory
	// Authz is the one decision point. Required.
	Authz *authz.Authorizer
	// Catalog declares the ops; the default is ops.Default.
	Catalog *ops.Registry
	// OwnerName renders an owner id as the user name, for "owner/worker"
	// targets and workers_list. Without it the owner id is used.
	OwnerName func(ctx context.Context, ownerID string) string
	// ResultTimeout bounds the wait for the answer of a non-streaming op;
	// the default is [DefaultResultTimeout].
	ResultTimeout time.Duration
	// Logger receives routing problems. It never gets arguments, results or
	// terminal content. The default is slog.Default().
	Logger *slog.Logger
	// UserManaged reports whether people and API keys may control a Worker's
	// sessions (Minion control, v0.9.0). Nil means always.
	UserManaged func(ctx context.Context, workerID string) (bool, error)
	// HiddenSessions returns the hidden-sessions policy of a caller (Hub
	// setting hidden_sessions and the caller's own preference, v0.10.0).
	// Nil means hidden sessions are never refused.
	HiddenSessions HiddenSessionsPolicyFunc
	// WorkerHiddenSessions reads each Worker's own hidden-sessions choice
	// (v0.23.0), which wins over the caller's preference while the Hub
	// setting is user-controlled. Nil: no Worker has a choice of its own.
	WorkerHiddenSessions WorkerHiddenSessionsSource
	// WorkerAppUpdate reads how the Hub updates each Worker (v0.24.0): the
	// list shows it, and worker_update is refused for a Worker set to off.
	// Nil: every Worker is manual.
	WorkerAppUpdate WorkerAppUpdateSource
	// WorkerUnattended lists the Workers with the Unattended preset
	// (contract C1) for workers_list; nil lists none.
	WorkerUnattended WorkerUnattendedLister
	// HubFiles is the Hub's side of file transfer for a Worker (gate
	// finding 24), listed for the Worker page; nil lists none.
	HubFiles func(ctx context.Context, workerID string) (ops.HubFileRule, error)
	// Monitor records the calls routed to Workers for compliance monitoring;
	// nil: none.
	Monitor *compliance.Monitor
	// ContentManaged tells whether the content of a Worker's sessions may be
	// recorded; it must say no for a Worker it does not know. Nil: UserManaged.
	ContentManaged func(ctx context.Context, workerID string) (bool, error)
	// Codes gives out and resolves the short session codes ("5-667"); nil:
	// no codes, and a code is no target.
	Codes *SessionCodes
	// AccessConverted reports whether the Hub runs on the one access model
	// (v0.34.0): the refusal of a Worker that is not user-managed then names
	// grants, not master sessions. Nil: not converted.
	AccessConverted func() bool
}

// Router routes catalog Worker ops to the Workers that run them.
type Router struct {
	backend   Backend
	dir       Directory
	az        *authz.Authorizer
	catalog   *ops.Registry
	ownerName func(ctx context.Context, ownerID string) string
	timeout   time.Duration
	log       *slog.Logger
	userMgd   func(ctx context.Context, workerID string) (bool, error)
	hidden    HiddenSessionsPolicyFunc
	// workerHidden reads the Workers' own hidden-sessions choices.
	workerHidden WorkerHiddenSessionsSource
	// appUpdate reads the Workers' update policies (worker_app_update_set).
	appUpdate  WorkerAppUpdateSource
	unattended WorkerUnattendedLister
	hubFiles   func(ctx context.Context, workerID string) (ops.HubFileRule, error)
	// liveFiles is the Worker's own file switch as reported live (SetLiveFileTransfer).
	liveFiles  atomic.Pointer[func(workerID string) (string, bool)]
	mon        *compliance.Monitor
	contentMgd func(ctx context.Context, workerID string) (bool, error)
	// converted tells whether the Hub runs on the one access model.
	converted func() bool
	telemetry func() Telemetry
	codes     *SessionCodes
	// synced reports whether a Worker's current connection sent its session
	// list (the event hub, set after the Router is built).
	synced atomic.Pointer[func(workerID string) bool]
	// files admits file_pull and file_push (SetFileAdmitter); nil refuses
	// them.
	files atomic.Pointer[FileAdmitter]
	// appJobs records the authority of the app install jobs it routes
	// (SetAppJobs); nil records nothing.
	appJobs atomic.Pointer[AppJobs]
}

// SetAppJobs installs the app install job service (AND-06): every
// app_install the Worker accepts as a job is recorded with its authority.
func (rt *Router) SetAppJobs(a *AppJobs) { rt.appJobs.Store(a) }

// SetSessionsSynced sets the source of [ops.WorkerInfo.SessionsSynced]: the
// event hub, which a module builds after the Router.
func (rt *Router) SetSessionsSynced(fn func(workerID string) bool) {
	if fn == nil {
		rt.synced.Store(nil)
		return
	}
	rt.synced.Store(&fn)
}

// NewRouter returns a Router. It fails when a required dependency is missing.
func NewRouter(c RouterConfig) (*Router, error) {
	if c.Backend == nil || c.Directory == nil || c.Authz == nil {
		return nil, errors.New("workers: a Router needs a Backend, a Directory and an Authorizer")
	}
	rt := &Router{
		telemetry: c.Telemetry,
		userMgd:   c.UserManaged, hidden: c.HiddenSessions, workerHidden: c.WorkerHiddenSessions, mon: c.Monitor, contentMgd: c.ContentManaged,
		converted: c.AccessConverted,
		backend:   c.Backend, dir: c.Directory, az: c.Authz, catalog: c.Catalog,
		ownerName: c.OwnerName, timeout: c.ResultTimeout, log: c.Logger,
		codes: c.Codes, appUpdate: c.WorkerAppUpdate, unattended: c.WorkerUnattended, hubFiles: c.HubFiles,
	}
	if rt.catalog == nil {
		rt.catalog = ops.Default
	}
	if rt.timeout <= 0 {
		rt.timeout = DefaultResultTimeout
	}
	if rt.log == nil {
		rt.log = slog.Default()
	}
	return rt, nil
}

func (rt *Router) ownerLabel(ctx context.Context, ownerID string) string {
	if rt.ownerName == nil {
		return ownerID
	}
	if n := rt.ownerName(ctx, ownerID); n != "" {
		return n
	}
	return ownerID
}

// visibleFor returns the Workers the principal may read. Without all, only the
// Workers the principal's user owns (the act-as space); with all, every Worker,
// which the authorizer then narrows to those the principal may read. Each
// candidate is tested on a resource: the Worker itself, or, to resolve a session target, the session, which
// is what a key scoped to one session is allowed to read.
func (rt *Router) visibleFor(ctx context.Context, p authz.Principal, all bool, res func(WorkerRecord) authz.Resource) ([]WorkerRecord, error) {
	return rt.visibleFrom(ctx, rt.dir.Workers, p, all, res)
}

func (rt *Router) visibleFrom(ctx context.Context, list func(context.Context) ([]WorkerRecord, error), p authz.Principal, all bool, res func(WorkerRecord) authz.Resource) ([]WorkerRecord, error) {
	recs, err := list(ctx)
	if err != nil {
		return nil, fmt.Errorf("workers: read the Workers: %w", err)
	}
	if !all {
		recs = slices.DeleteFunc(slices.Clone(recs), func(w WorkerRecord) bool {
			return p.UserID == "" || w.OwnerID != p.UserID
		})
	}
	return authz.Filter(ctx, rt.az, p, recs, res)
}

// ListWorkers returns the Workers of workers_list: those visible to the
// principal (see [Router.visibleFor] for "mine" and all) with their online state,
// ordered by name, then owner, then id.
func (rt *Router) ListWorkers(ctx context.Context, p authz.Principal, all bool) ([]ops.WorkerInfo, error) {
	// The list is the one place that shows the Workers waiting for approval:
	// the owner and admins need them to approve or remove them.
	list := rt.dir.Workers
	if d, ok := rt.dir.(AllWorkersDirectory); ok {
		list = d.AllWorkers
	}
	recs, err := rt.visibleFrom(ctx, list, p, all, func(w WorkerRecord) authz.Resource { return authz.WorkerResource{ID: w.ID} })
	if err != nil {
		return nil, err
	}
	owners := map[string]string{}
	// The hidden-sessions policy of the caller, read once and only when a
	// Worker reports hidden sessions.
	var policy *HiddenSessionsPolicy
	policyFor := func() *HiddenSessionsPolicy {
		if policy == nil && rt.hidden != nil {
			pol, err := rt.hidden(ctx, p)
			if err != nil {
				pol = HiddenSessionsPolicy{Hub: config.HiddenSessionsDisabled}
			}
			policy = &pol
		}
		return policy
	}
	// The Workers' own choices, read once. A failed read shows no choice and
	// judges the hidden Workers as disabled (fail closed, as the policy).
	var choices map[string]bool
	choicesFailed := false
	if rt.workerHidden != nil {
		if choices, err = rt.workerHidden.ListWorkerHiddenSessions(ctx); err != nil {
			choices, choicesFailed = nil, true
		}
	}
	// The Hub's update policies, read once; a failed read shows none.
	var unattended map[string]bool
	var deliveries map[string]store.PolicyDelivery
	if rt.unattended != nil {
		unattended, _ = rt.unattended.UnattendedWorkers(ctx)
		deliveries, _ = rt.unattended.ListPolicyDeliveries(ctx)
	}
	var appUpdates map[string]string
	var effective map[string]store.WorkerAppUpdate
	if rt.appUpdate != nil {
		if eff, ok := rt.appUpdate.(interface {
			EffectiveWorkerAppUpdates(ctx context.Context) (map[string]store.WorkerAppUpdate, error)
		}); ok {
			effective, _ = eff.EffectiveWorkerAppUpdates(ctx)
		} else {
			appUpdates, _ = rt.appUpdate.WorkerAppUpdatePolicies(ctx)
		}
	}
	out := make([]ops.WorkerInfo, 0, len(recs))
	numbers := rt.codes.WorkerNumbers(ctx)
	for _, w := range recs {
		owner, ok := owners[w.OwnerID]
		if !ok {
			owner = rt.ownerLabel(ctx, w.OwnerID)
			owners[w.OwnerID] = owner
		}
		info := ops.WorkerInfo{ID: w.ID, Number: numbers[w.ID], Name: w.Name, OwnerID: w.OwnerID, Owner: owner, Kind: w.Kind,
			Pending: w.Pending, Fingerprint: w.Fingerprint, FingerprintWords: identity.Fingerprint(w.Fingerprint).Words(),
			EnrollAddr: w.EnrollAddr, NeverConnected: w.NeverConnected, HubCheck: w.HubCheck, ApprovedAtOnce: w.ApprovedAtOnce,
			InvitationID: w.InvitationID}
		if !w.CreatedAt.IsZero() {
			at := ops.Timestamp(w.CreatedAt)
			info.EnrolledAt = &at
		}
		if v, ok := choices[w.ID]; ok {
			info.AllowHiddenSessions = &v
		}
		info.AppUpdate = appUpdates[w.ID]
		if e, ok := effective[w.ID]; ok && e.Source != store.AppUpdateSourceLegacyManual {
			// AND-37: the effective policy, what decides it and whose choice it is.
			info.AppUpdate, info.AppUpdateSource, info.AppUpdateBy = e.Policy, e.Source, e.UpdatedBy
			if e.UpdatedBy != "" {
				name, ok := owners[e.UpdatedBy]
				if !ok {
					name = rt.ownerLabel(ctx, e.UpdatedBy)
					owners[e.UpdatedBy] = name
				}
				info.AppUpdateByName = name
			}
			if !e.UpdatedAt.IsZero() {
				at := ops.Timestamp(e.UpdatedAt)
				info.AppUpdateAt = &at
			}
			info.AppUpdateAskMigrated, info.AppUpdateAskAcked = e.MigratedAsk, e.AskAcked
		}
		info.Unattended = unattended[w.ID]
		if rt.hubFiles != nil {
			if rule, err := rt.hubFiles(ctx, w.ID); err == nil {
				info.HubFiles = &rule
			}
		}
		{
			on, online := rt.backend.Get(w.ID)
			del, ok := deliveries[w.ID]
			info.UnattendedState = PolicyState(del, ok, on, online)
		}
		if on, ok := rt.backend.Get(w.ID); ok {
			at := ops.Timestamp(on.ConnectedAt)
			info.Online, info.ProtoVersion, info.ConnectedAt, info.Ops = true, on.Version.String(), &at, on.Ops
			info.Features = on.Features
			info.Build, info.OS, info.Arch, info.UpdateBlock = on.Facts.Build, on.Facts.OS, on.Facts.Arch, on.Facts.UpdateBlock
			info.SessionHost, info.SessionsHidden, info.SessionHostReason = on.Facts.SessionHost, on.Facts.SessionsHidden, on.Facts.SessionHostReason
			info.SessionsListError = on.Facts.SessionsListError
			if fn := rt.synced.Load(); fn != nil {
				info.SessionsSynced = (*fn)(w.ID)
			}
			if newSessionsHost(on.Facts) != hostVisible {
				if pol := policyFor(); pol != nil {
					wp := *pol
					switch {
					case choicesFailed:
						wp.Hub = config.HiddenSessionsDisabled
					case wp.Hub == config.HiddenSessionsUserControlled:
						wp.Worker = info.AllowHiddenSessions
					}
					info.NewSessionRefused = HiddenSessionRefusal(w.Name, on.Facts, wp)
				}
			}
			info.DebugRemote = on.Facts.DebugRemote
			info.LoginStartupOutdated = on.Facts.LoginStartupOutdated
			info.LocalPreviewOnly, info.NewSessionsOff = on.Facts.LocalPreviewOnly, on.Facts.NewSessionsOff
			info.LocalFileTransfer = on.Facts.FileTransfer
			if f := rt.liveFiles.Load(); f != nil {
				// The switch as the Worker reported it last, live.
				if m, ok := (*f)(w.ID); ok {
					info.LocalFileTransfer = m
				}
			}
			info.HubCheck = on.Facts.HubCheck
			if w.Pending {
				// Nothing is routed to a pending Worker; do not offer what it announced.
				info.Ops, info.Features = nil, nil
			}
		}
		out = append(out, info)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.Owner != b.Owner {
			return a.Owner < b.Owner
		}
		return a.ID < b.ID
	})
	return out, nil
}

// Resolve resolves a human target "worker-name:session-name[:window.pane]"
// to the canonical target {worker_id, session_name} (AD-18).
//
// The Worker name is looked up among the Workers visible to the principal:
// the principal's own Workers, which for an act-as principal are the Workers
// of the target user. With all (an admin with the "mine" filter off) it is
// looked up among every Worker the principal may read, and a name that more
// than one owner uses is a conflict until it is written "owner/worker-name"
// (the owner's user name or id). A Worker id in place of the name is accepted
// when that Worker is visible. A name that matches no visible Worker is
// target_not_found, which is also what a foreign Worker looks like: the
// answer never says whether someone else's Worker exists. Whether the session
// exists is for the Worker to say.
//
// A session code ("5-667", "#5-667", "5-667:0.1"; see ops.ParseSessionCode)
// is read as the Worker and the current name of the session it was given to,
// and then resolved like that name: the same visibility and the same answer.
// A code that names no session is target_not_found like a session the
// principal cannot see.
func (rt *Router) Resolve(ctx context.Context, p authz.Principal, target string, all bool) (ops.Target, error) {
	if code, pane, ok := ops.ParseSessionCode(target); ok && rt.codes != nil {
		workerID, name, found, err := rt.codes.lookup(ctx, code)
		if err != nil {
			return ops.Target{}, err
		}
		if !found {
			return ops.Target{}, errNoVisibleWorker()
		}
		target = workerID + ":" + name
		if pane != "" {
			target += ":" + pane
		}
	}
	ht, qualified, err := parseTarget(target)
	if err != nil {
		return ops.Target{}, err
	}
	// The candidates are tested on the session the target names: a key scoped
	// to one session may use it although it cannot read the whole Worker.
	cands, err := rt.visibleFor(ctx, p, all, func(w WorkerRecord) authz.Resource {
		return authz.SessionResource{WorkerID: w.ID, Name: ht.SessionName}
	})
	if err != nil {
		return ops.Target{}, err
	}
	var matches []WorkerRecord
	if ops.ValidUUIDv7(qualified.literal) {
		matches = filterRecords(cands, func(w WorkerRecord) bool { return w.ID == qualified.literal })
	}
	if len(matches) == 0 {
		// A name that contains "/" is both a literal Worker name and, read as
		// owner/worker-name, an owner-qualified one. Both readings are collected
		// and deduplicated: more than one distinct Worker is a conflict, never
		// a silent pick of the literal one.
		seen := map[string]bool{}
		for _, w := range cands {
			literal := qualified.literalOK && w.Name == qualified.literal
			owned := qualified.owner != "" && w.Name == qualified.name &&
				(w.OwnerID == qualified.owner || strings.EqualFold(rt.ownerLabel(ctx, w.OwnerID), qualified.owner))
			if (literal || owned) && !seen[w.ID] {
				seen[w.ID] = true
				matches = append(matches, w)
			}
		}
	}
	switch len(matches) {
	case 0:
		return ops.Target{}, errNoVisibleWorker()
	case 1:
		return ht.Resolve(matches[0].ID), nil
	}
	forms := make([]string, len(matches))
	for i, w := range matches {
		forms[i] = rt.ownerLabel(ctx, w.OwnerID) + "/" + w.Name
	}
	sort.Strings(forms)
	details, _ := json.Marshal(map[string]any{"candidates": forms})
	return ops.Target{}, &proto.Error{
		Code:    proto.CodeConflict,
		Message: fmt.Sprintf("several Workers match %q; write owner/worker-name:session-name", qualified.literal),
		Details: details,
	}
}

// errNoVisibleWorker is the answer to a target whose Worker the principal
// cannot see, also to a session code that names nothing: the same answer, so
// that a code says nothing about a session the principal cannot see.
func errNoVisibleWorker() error {
	return proto.NewError(proto.CodeTargetNotFound, "no Worker of that name is visible to you")
}

// targetForms is how the Worker part of a human target can be read.
type targetForms struct {
	// literal is the whole Worker part; literalOK tells it is a valid Worker
	// name (at most 64 bytes in all).
	literal   string
	literalOK bool
	// owner and name are the parts of an owner/worker-name reading, each
	// validated on its own; owner is empty when the part has no "/".
	owner, name string
}

// parseTarget parses a human target. The owner qualifier and the Worker name
// of an owner/worker-name target are validated separately, so a 64-byte
// Worker name stays addressable behind a qualifier. The returned HumanTarget
// carries the session and the pane.
func parseTarget(target string) (ops.HumanTarget, targetForms, error) {
	ht, litErr := ops.ParseHumanTarget(target)
	head, rest, _ := strings.Cut(target, ":")
	f := targetForms{literal: head, literalOK: litErr == nil}
	owner, name, has := strings.Cut(head, "/")
	if has && owner != "" && name != "" {
		if _, ownerErr := ops.ParseHumanTarget(owner + ":x"); ownerErr == nil {
			if qht, err := ops.ParseHumanTarget(name + ":" + rest); err == nil {
				f.owner, f.name = owner, name
				if litErr != nil {
					ht = qht
				}
				return ht, f, nil
			}
		}
	}
	if litErr != nil {
		return ops.HumanTarget{}, f, litErr
	}
	return ht, f, nil
}

func filterRecords(in []WorkerRecord, keep func(WorkerRecord) bool) []WorkerRecord {
	var out []WorkerRecord
	for _, w := range in {
		if keep(w) {
			out = append(out, w)
		}
	}
	return out
}

// CallRequest is one op call to route.
type CallRequest struct {
	// monitor is set exclusively by CallUsageMonitor after binding a
	// scheduler attempt. Public and brokered calls cannot opt in via JSON.
	monitor bool
	// Principal is the caller; for act-as it is the act-as principal.
	Principal authz.Principal
	// Op is the catalog name of a Worker op.
	Op string
	// WorkerID is the Worker that runs the op. Required.
	WorkerID string
	// Session is the session the op acts on; empty for an op on the Worker
	// itself (sessions_list, session_create).
	Session string
	// Args is the op's argument struct (a value or a pointer), encoded as is.
	Args any
	// PromptOnly routes a send_text of a caller that holds message but not
	// operate on the session (a Message grant): the decision accepts message
	// too, and the Worker gets operate for this one agent-only, submitted,
	// unforced send. The caller (the name-only call handler) builds those
	// arguments; any other op or shape is an internal error.
	PromptOnly bool
	// admit is the last, private check on a dispatch that grants authorized,
	// after opening the exact destination connection and before sending any
	// bytes. It returns the caller's principal built from what it read now;
	// the Router decides the request again on it (the same decision as
	// before the dispatch) and refuses unless it is still allowed.
	admit func(context.Context, Online) (authz.Principal, error)
	// granted, when set, is told the direct grants that by themselves
	// authorize the request (authz.Authorizer.GrantIDs), once the decision
	// allowed it and before anything is sent; for the audit of the caller.
	granted func(ids []string)
	// appBasis, when set on an app_install, is told what authorizes it
	// (authz.Authorizer.AppInstallBasis: the apps_install grants or the
	// acceptance row), each time the request is decided (before the dispatch
	// and at the final admission); for the audit of the caller. It decides
	// nothing.
	appBasis func(authz.FileBasis)
	// beforeSend, when set, runs after the final admission and right
	// before the frame is written, with the frame's request id; an error
	// sends nothing (the app install's durable authority record).
	beforeSend func(frameRequestID string) error
	// source is the calling session as the admission path established it
	// (a verified bound master lease, or a session named on a call stream);
	// it only attributes the request in its origin.
	source originSource
	// fileRefresh, for a file op of a calling session, reads the caller's
	// principal again from its admission path (the lease or the call stream
	// and its grants, now): the transfer service re-decides a running
	// transfer on it, so a revoked grant or an ended lease stops the
	// transfer.
	fileRefresh func(context.Context) (authz.Principal, error)
	// CommandShell, when set, is told the command shell grant (A116) that let
	// the origin carry shell_ok, "" for none, each time the request is decided
	// (before the dispatch and at the final admission); for the audit of the
	// caller (the call stream and the REST dispatcher). It decides nothing.
	CommandShell func(grantID string)
	// caller is the proof of a signed Worker call with the bytes of its
	// arguments (epic E5); a target that verifies callers gets them in place
	// of the arguments the Hub decided on ([callerRelay.signed]).
	caller *callerRelay
}

// Call routes a non-streaming op and returns its result as a value of the
// op's Result type.
//
// The caller needs the op's accepted actions on the Worker or session: a
// failure is the *proto.Error of authz.Decide (not_found for a Worker the
// caller has no access to, forbidden otherwise). The Worker must be online
// (worker_offline) and must have announced the op (unsupported_op); both are
// answered without opening a stream. An error frame of the Worker is returned
// as the same code.
//
// A write is never retried. When the connection is lost, or no answer comes
// in time, after the request was sent, the write returns, with no error, the
// result {outcome: unknown, reason: worker_offline} and a no_answer warning:
// the Worker may or may not have applied it (AD-15). A read in the same
// situation returns worker_offline.
func (rt *Router) Call(ctx context.Context, req CallRequest) (any, error) {
	start := time.Now()
	var c *call
	res, err := rt.call(ctx, req, &c)
	rt.debugRouted(req, start, res, err, c)
	rt.observe(ctx, req, c, res, err)
	return res, err
}

// debugRouted writes, at debug level, one line about an op routed to a
// Worker: the op, the Worker, the outcome (ok, the write outcome or the error
// code) and the duration. Arguments and results are never logged.
func (rt *Router) debugRouted(req CallRequest, start time.Time, res any, err error, c *call) {
	outcome := "ok"
	if wr, ok := res.(ops.WriteResult); ok {
		outcome = string(wr.Outcome)
	}
	if err != nil {
		outcome = string(proto.CodeInternal)
		var pe *proto.Error
		if errors.As(err, &pe) {
			outcome = string(pe.Code)
		}
	}
	// The metric counts the ops that were sent to a Worker, for the Worker
	// that took them (captured when the stream opened, so a connection that
	// is gone by now keeps its attribution); a refusal before dispatch is
	// not an op sent and takes no Worker slot.
	if t := rt.tel(); t != nil && c != nil && c.dispatched.Load() {
		t.OpRouted(c.workerID, req.Op, outcome, time.Since(start))
	}
	rt.log.Debug("workers: op routed", "op", req.Op, "worker_id", req.WorkerID,
		"principal_kind", string(req.Principal.Kind), "outcome", outcome, "duration", time.Since(start).String())
}

func (rt *Router) call(ctx context.Context, req CallRequest, out **call) (any, error) {
	if req.Op == ops.OpFilePull || req.Op == ops.OpFilePush {
		return rt.callFile(ctx, req, out)
	}
	if req.Op == ops.OpFileList || ops.IsAppInstallOp(req.Op) {
		// The master acceptances of the calling session count for its
		// apps_install and file flags, as the direct grants it carries.
		var err error
		if req, err = rt.withFileAuthority(ctx, req); err != nil {
			return nil, err
		}
	}
	if aj := rt.appJobs.Load(); aj != nil && (req.Op == ops.OpAppInstall || req.Op == ops.OpAppInstallStatus) {
		var result any
		var err error
		if req.Op == ops.OpAppInstall {
			result, err = rt.callAppInstall(ctx, aj, req, out)
		} else {
			result, err = rt.callRouted(ctx, req, out)
		}
		if err != nil {
			return result, err
		}
		// A managed job is reported installed only with the controller's
		// verified result (gate B finding 6).
		return aj.proveAppResult(ctx, req.Op, req.WorkerID, result), nil
	}
	if req.Op == ops.OpDevicePackages {
		aj := rt.appJobs.Load()
		if aj == nil {
			aj = &AppJobs{}
		}
		return rt.callDevicePackages(ctx, aj, req, out)
	}
	return rt.callRouted(ctx, req, out)
}

// callAppInstall routes an app_install and records the job the Worker
// accepted with the authority that decided it (AND-06).
func (rt *Router) callAppInstall(ctx context.Context, aj *AppJobs, req CallRequest, out **call) (any, error) {
	submission, intent, digest, unattended, legacy := "", "", "", false, false
	switch a := req.Args.(type) {
	case ops.AppInstallArgs:
		submission, intent, digest, unattended, legacy = a.SubmissionID, a.EffectiveIntent(), a.SHA256, a.IsUnattended(), a.Intent == ""
	case *ops.AppInstallArgs:
		submission, intent, digest, unattended, legacy = a.SubmissionID, a.EffectiveIntent(), a.SHA256, a.IsUnattended(), a.Intent == ""
	}
	updateOnlyLegacy := legacy && intent == ops.AppInstallIntentUpdateOnly
	if digest == "" {
		if aj.expectedProof(ctx, req.WorkerID, unattended) != "" {
			// A managed install is bound to the chosen file's digest at
			// submission, never to what the Worker reports first (recheck
			// residual 03). Decided first, so a caller without the action
			// learns nothing about the Worker.
			if err := rt.decideOnly(ctx, req); err != nil {
				return nil, err
			}
			msg := "a managed install names the chosen APK's sha256 (minion apps status lists it; the Worker page sends it); nothing was sent"
			if legacy {
				msg += "; " + legacyDigestHint
			}
			return nil, proto.NewError(proto.CodeInvalidArgument, msg)
		}
	}
	source := ""
	if req.source.session != "" {
		source = req.Principal.WorkerID + ":" + req.source.session
	}
	var basis authz.FileBasis
	inner := req.appBasis
	req.appBasis = func(b authz.FileBasis) {
		basis = b // the latest decision: the final admission's
		if inner != nil {
			inner(b)
		}
	}
	// The submission's authority (from the final admission) is durable
	// before the frame is written, under the caller's submission id or the
	// id of the request frame; a failure to record it sends nothing
	// (Release A re-check: residual 04, finding 1).
	correlation := submission
	req.beforeSend = func(frameID string) error {
		if correlation == "" {
			correlation = ops.AppInstallFrameCorrelation(frameID)
		}
		if err := aj.RecordPending(ctx, req.WorkerID, req.Principal, source, basis, correlation, intent, digest, unattended); err != nil {
			aj.log.Error("workers: cannot record an app install before its forward", "worker_id", req.WorkerID, "error", err.Error())
			return proto.NewError(proto.CodeInternal, "the install could not be recorded, so it was not sent")
		}
		return nil
	}
	result, err := rt.callRouted(ctx, req, out)
	if err != nil {
		if correlation != "" && (*out == nil || !(*out).dispatched.Load()) {
			// Definitively not forwarded: the record of this attempt goes,
			// so a retry records its own current authority (finding 2).
			aj.Retire(ctx, req.WorkerID, correlation)
		}
		return result, err
	}
	res, ok := appInstallResultOf(result)
	if !ok {
		if raw, isRaw := result.(json.RawMessage); isRaw && json.Unmarshal(raw, &res) == nil {
			ok = true
		}
	}
	if ok && res.JobID != "" && !aj.BindJob(ctx, req.WorkerID, correlation, res) {
		res.Intent = intent
		aj.Record(ctx, req.WorkerID, req.Principal, source, basis, correlation, res)
	}
	if updateOnlyLegacy {
		result = withLegacyHint(result)
	}
	return result, err
}

// legacyUpdateOnlyHint is what the answer to a refused legacy app_install
// adds: a request without an intent and without allow_new comes from a
// minion CLI before v0.35.4, whose default means update only (the meaning
// stays, Astra verdict 9), so the person learns how to install a new app.
const legacyUpdateOnlyHint = "this request came from an older minion CLI without --allow-new, which asks for an update only; " +
	"run it again with --allow-new, or update the minion CLI, or use Install on the Hub"

// legacyDigestHint is what the refusal of a request without a digest adds
// for a caller without an intent (a minion CLI before v0.35.4, which never
// sends the APK's sha256).
const legacyDigestHint = "this request came from an older minion CLI, which does not send it; " +
	"update the minion CLI, or use Install on the Hub"

// legacyRefusal reports whether a refusal (or block) of a legacy update-only request
// is one that an install of a new app (or a reinstall) would have avoided:
// the app is not installed, Android hides whether it is, or the same version
// is installed. Every Android Worker version words these with "only an
// update" (v0.35.4+) or "is not installed" (v0.35.0). A signer or downgrade
// refusal gets no hint: --allow-new would not change it.
func legacyRefusal(r ops.AppInstallResult) bool {
	return (r.Outcome == ops.AppInstallRefused || r.Phase == ops.AppJobBlocked) &&
		(strings.Contains(r.Reason, "only an update") || strings.Contains(r.Reason, "is not installed"))
}

// withLegacyHint adds [legacyUpdateOnlyHint] to the reason (which every
// minion CLI prints) and the next action of a refused legacy update-only
// install. The result keeps its type; a raw result keeps its other fields
// as the Worker sent them.
func withLegacyHint(result any) any {
	hint := func(r *ops.AppInstallResult) {
		if strings.Contains(r.Reason, legacyUpdateOnlyHint) {
			return
		}
		r.Reason = strings.TrimSuffix(strings.TrimSpace(r.Reason), ".") + "; " + legacyUpdateOnlyHint
		r.NextAction = "run minion apps install again with --allow-new, update the minion CLI, or use Install on the Hub"
	}
	switch v := result.(type) {
	case ops.AppInstallResult:
		if legacyRefusal(v) {
			hint(&v)
		}
		return v
	case *ops.AppInstallResult:
		if v != nil && legacyRefusal(*v) {
			c := *v
			hint(&c)
			return &c
		}
	case json.RawMessage:
		var r ops.AppInstallResult
		var fields map[string]json.RawMessage
		if json.Unmarshal(v, &r) != nil || json.Unmarshal(v, &fields) != nil || !legacyRefusal(r) {
			return result
		}
		hint(&r)
		reason, _ := json.Marshal(r.Reason)
		next, _ := json.Marshal(r.NextAction)
		fields["reason"], fields["next_action"] = reason, next
		if b, err := json.Marshal(fields); err == nil {
			return json.RawMessage(b)
		}
	}
	return result
}

// callerSession is the calling session of req as its admission path
// established it (a bound master lease, or the session a call stream names),
// and whether the Hub verified it (a bound lease). The same rule decides
// both; bound only lets the acceptance flags from before v0.26.0 count.
func (req CallRequest) callerSession() (session string, bound bool) {
	return req.source.session, req.source.proof == proto.OriginProofVerified
}

// withFileAuthority gives the principal of a file_list or an app install op
// of a calling session the master acceptances of its Worker (their file and
// app flags), also at the final admission. A request without a calling
// session, or a Hub without a transfer service that can tell it, is returned
// as it is.
func (rt *Router) withFileAuthority(ctx context.Context, req CallRequest) (CallRequest, error) {
	verified, bound := req.callerSession()
	ap := rt.files.Load()
	if verified == "" || ap == nil {
		return req, nil
	}
	fa, ok := (*ap).(FileAuthorizer)
	if !ok {
		return req, nil
	}
	p, err := fa.FileAuthority(ctx, req.Principal, verified, bound)
	if err != nil {
		return req, err
	}
	req.Principal = p
	if inner := req.admit; inner != nil {
		req.admit = func(ctx context.Context, on Online) (authz.Principal, error) {
			p, err := inner(ctx, on)
			if err != nil {
				return p, err
			}
			return fa.FileAuthority(ctx, p, verified, bound)
		}
	}
	return req, nil
}

// FileCall is a file_pull or file_push as the Router got it, before the Hub's
// transfer service admitted it (files.v1, BRD 5.6).
type FileCall struct {
	// Principal is the caller as its path authenticated it.
	Principal authz.Principal
	Op        string
	WorkerID  string
	Session   string
	// Args are the caller's arguments (ops.FilePullArgs or ops.FilePushArgs,
	// a value or a pointer).
	Args any
	// CallerSession is the calling session as its admission path established
	// it (a bound master lease or the session a call stream names); "" for no
	// session (a REST caller, or a bare Worker identity, which holds no file
	// action through flags).
	CallerSession string
	// Bound is true when the Hub verified CallerSession (a bound master
	// lease); only then do acceptance flags from before v0.26.0 count.
	Bound bool
	// Refresh, when set, reads the caller's principal again from its
	// admission path (its lease or its call stream grants, now);
	// the transfer service re-decides a running transfer on it. Nil: the
	// principal of the admission is re-decided as it is.
	Refresh func(ctx context.Context) (authz.Principal, error)
}

// FileDispatch is what the transfer service answers to an admitted
// [FileCall]: the request the Router sends to the target Worker, and what
// happens with its answer.
type FileDispatch struct {
	// Principal is the principal the request is decided on (with the verified
	// file authority of its calling session, if any).
	Principal authz.Principal
	// Args are the arguments with the Hub's hidden members (transfer id, the
	// target's leg token, limits) set.
	Args any
	// Reprincipal, when set, turns the principal a final admission rebuilt
	// from what it read now into the one the request is decided on again.
	Reprincipal func(ctx context.Context, p authz.Principal) (authz.Principal, error)
	// Finish gets the Worker's answer (result or error) and returns what the
	// caller gets. Required.
	Finish func(ctx context.Context, result any, err error) (any, error)
}

// FileAdmitter admits file_pull and file_push before the Router sends them
// (the Hub's transfer service, internal/hub/files).
type FileAdmitter interface {
	AdmitFile(ctx context.Context, c FileCall) (FileDispatch, error)
}

// FileAuthorizer is the optional part of a [FileAdmitter] that gives a
// Worker principal the master acceptances of its calling session (their file
// and app flags, read now), for file_list, the app install ops and the
// re-decisions of a file op.
type FileAuthorizer interface {
	FileAuthority(ctx context.Context, p authz.Principal, session string, bound bool) (authz.Principal, error)
}

// SetLiveFileTransfer makes workers_list show the Worker's own file switch
// as it reported it last on its connection (Diag.LiveFileTransfer, gate
// finding 24) instead of only the value of its hello.
func (rt *Router) SetLiveFileTransfer(f func(workerID string) (string, bool)) {
	if f == nil {
		rt.liveFiles.Store(nil)
		return
	}
	rt.liveFiles.Store(&f)
}

// SetFileAdmitter installs the transfer service. Without one the Router
// refuses file_pull and file_push with unsupported_op: their hidden members
// are the Hub's, and a request that bypassed the admission would carry the
// caller's.
func (rt *Router) SetFileAdmitter(a FileAdmitter) {
	if a == nil {
		rt.files.Store(nil)
		return
	}
	rt.files.Store(&a)
}

// callFile routes a file_pull or file_push through the transfer service.
func (rt *Router) callFile(ctx context.Context, req CallRequest, out **call) (any, error) {
	ap := rt.files.Load()
	if ap == nil {
		return nil, proto.NewError(proto.CodeUnsupportedOp, "file transfer is not available on this Hub")
	}
	session, bound := req.callerSession()
	fc := FileCall{
		Principal: req.Principal, Op: req.Op, WorkerID: req.WorkerID, Session: req.Session,
		Args: req.Args, CallerSession: session, Bound: bound, Refresh: req.fileRefresh,
	}
	d, err := (*ap).AdmitFile(ctx, fc)
	if err != nil {
		return nil, err
	}
	if d.Finish == nil {
		return nil, proto.NewError(proto.CodeInternal, "the file transfer admission is incomplete")
	}
	req.Principal, req.Args = d.Principal, d.Args
	if inner := req.admit; inner != nil && d.Reprincipal != nil {
		req.admit = func(ctx context.Context, on Online) (authz.Principal, error) {
			p, err := inner(ctx, on)
			if err != nil {
				return p, err
			}
			return d.Reprincipal(ctx, p)
		}
	}
	res, err := rt.callRouted(ctx, req, out)
	if res, err = d.Finish(ctx, res, err); err != nil {
		return res, err
	}
	return req.caller.ownEnd(res)
}

func (rt *Router) callRouted(ctx context.Context, req CallRequest, out **call) (any, error) {
	c, err := rt.prepare(ctx, req, false)
	if err != nil {
		return nil, err
	}
	*out = c
	ctx, cancel := context.WithTimeout(ctx, rt.timeout)
	defer cancel()
	body, err := rt.exchange(ctx, c, nil)
	if err != nil {
		var le *lostError
		if c.op.Write && errors.As(err, &le) {
			rt.log.Warn("workers: write ended unknown", "op", c.op.Name, "worker_id", req.WorkerID,
				"request_id", c.frame.RequestID, "cause", le.Error())
			return unknownWrite(), nil
		}
		if c.op.Mutates && errors.As(err, &le) {
			rt.log.Warn("workers: a state change ended unknown", "op", c.op.Name, "worker_id", req.WorkerID, "cause", le.Error())
			return nil, &OutcomeUnknownError{Err: proto.NewError(proto.CodeConnectionLost, unknownChangeMessage)}
		}
		return nil, rt.readError(err)
	}
	res, err := decodeResult(c.op, body)
	if err != nil {
		if c.op.Mutates {
			rt.log.Warn("workers: a state change was answered with an unusable result", "op", c.op.Name, "worker_id", req.WorkerID)
			return nil, &OutcomeUnknownError{Err: proto.NewError(proto.CodeConnectionLost, unknownChangeMessage)}
		}
		if c.op.Write {
			rt.log.Warn("workers: write answered with an unusable result", "op", c.op.Name,
				"worker_id", req.WorkerID, "request_id", c.frame.RequestID)
			return unknownWrite(), nil
		}
		return nil, proto.NewError(proto.CodeInternal, "the Worker sent a result the Hub cannot read")
	}
	if lr, ok := res.(ops.SessionsListResult); ok {
		rt.codes.Annotate(ctx, req.WorkerID, lr.Sessions)
	}
	if wr, ok := res.(ops.WriteResult); ok && wr.Validate() != nil {
		rt.log.Warn("workers: write answered with an invalid result", "op", c.op.Name,
			"worker_id", req.WorkerID, "request_id", c.frame.RequestID)
		return unknownWrite(), nil
	}
	return res, nil
}

// unknownChangeMessage is what a caller is told of a state change (an op that
// Mutates and is not a Write) whose request went out and whose answer did not
// come.
const unknownChangeMessage = "the connection to the Worker ended before it answered; the change may or may not have been made. The Hub hides what the change would hide until the Worker confirms its current state; ask for the current state before changing it again"

// OutcomeUnknownError is the error of a state change that is not a Write op
// (share_set) whose request was or may have been delivered and whose answer was
// lost or unusable (AD-15). The Worker may or may not have applied it. It is
// told apart from every error that was returned before anything could change
// (a refusal, a Worker that was not reached) so that its caller can protect
// what the change would have protected until the outcome is known. On the wire
// it is the *proto.Error connection_lost.
type OutcomeUnknownError struct{ Err *proto.Error }

func (e *OutcomeUnknownError) Error() string { return e.Err.Error() }

// Unwrap returns the wire error.
func (e *OutcomeUnknownError) Unwrap() error { return e.Err }

// Stream routes a streaming op. It calls emit with each element, a value of
// the op's Result type, in order, and returns when the Worker ends the
// stream. Errors are as for [Router.Call]; a stream that is lost midway ends
// with worker_offline. A failing emit abandons the stream and its error is
// returned. The wait for the next element has no time limit of its own: it
// ends with ctx, with the Worker's own timeout or with the connection.
func (rt *Router) Stream(ctx context.Context, req CallRequest, emit func(any) error) error {
	start := time.Now()
	var c *call
	err := rt.stream(ctx, req, emit, &c)
	rt.debugRouted(req, start, nil, err, c)
	return err
}

func (rt *Router) stream(ctx context.Context, req CallRequest, emit func(any) error, out **call) error {
	c, err := rt.prepare(ctx, req, true)
	if err != nil {
		return err
	}
	*out = c
	_, err = rt.exchange(ctx, c, func(data json.RawMessage) error {
		el, err := decodeResult(c.op, data)
		if err != nil {
			return &lostError{cause: errors.New("unreadable stream element")}
		}
		return emit(el)
	})
	return rt.readError(err)
}

// errStaleOwner refuses remote debug on a connection admitted under another
// owner than the current one.
var errStaleOwner = proto.NewError(proto.CodeConflict, "the Worker is reconnecting after an owner change; try again")

// debugOwnerCheck returns the check of worker_debug and worker_logs, nil for
// any other op. The caller was authorised on the Worker's current owner, but
// the connection that gets the op carries the owner recorded at its welcome:
// a reconnect that read the previous owner before a reassignment committed can
// register after it, and that Worker still keeps the previous owner's log
// lines and debug switch. The op goes only to a connection whose welcome owner
// is the current owner (read here, right before dispatch); otherwise it is
// refused and the caller retries once the Worker has reconnected.
func (rt *Router) debugOwnerCheck(ctx context.Context, op, workerID string) (func(Online) error, error) {
	if op != ops.OpWorkerDebug && op != ops.OpWorkerLogs && op != ops.OpWorkerUsage {
		return nil, nil
	}
	recs, err := rt.dir.Workers(ctx)
	if err != nil {
		return nil, err
	}
	owner := ""
	for _, w := range recs {
		if w.ID == workerID {
			owner = w.OwnerID
			break
		}
	}
	return func(on Online) error {
		if owner == "" || on.OwnerID != owner {
			return errStaleOwner
		}
		return nil
	}, nil
}

// call is a prepared op call: the op, the request frame and the worker.
type call struct {
	op       ops.Op
	frame    OpRequest
	workerID string
	// need are the features of the Worker that the request relies on
	// (requiredFeatures); the Backend checks them with the session it opens.
	need []string
	// check, when set, decides on the connection that gets the op (the
	// hidden-session refusal of session_create).
	check func(Online) error
	admit func(context.Context, Online) (authz.Principal, error)
	// principal, accepted and res are what the request was decided on;
	// granted is CallRequest.granted. The final admission decides again on
	// them.
	principal authz.Principal
	accepted  ops.ActionSet
	res       authz.Resource
	granted   func(ids []string)
	// appBasis is CallRequest.appBasis.
	appBasis func(authz.FileBasis)
	// beforeSend is CallRequest.beforeSend.
	beforeSend func(string) error
	// shell is set for a request that may carry shell_ok (shellCandidate);
	// the final admission decides it again. report is
	// CallRequest.CommandShell.
	shell  bool
	report func(grantID string)
	// caller is CallRequest.caller.
	caller *callerRelay
	// dispatched is set when the Worker's connection took the op (the
	// stream opened): from then on it counts as an op sent to that Worker.
	dispatched atomic.Bool
}

// CanReadSession reports whether p may read the session of the Worker now.
// A refusal is false, only a failing lookup is an error.
func (rt *Router) CanReadSession(ctx context.Context, p authz.Principal, workerID, session string) (bool, error) {
	err := rt.az.Decide(ctx, p, ops.MustActionSet(ops.ActionRead), authz.SessionResource{WorkerID: workerID, Name: session})
	if err == nil {
		return true, nil
	}
	if c := proto.CodeOf(err); c == proto.CodeForbidden || c == proto.CodeNotFound {
		return false, nil
	}
	return false, err
}

// HoldsMessageOnly reports whether p holds message but not operate on the
// session now, and holds that message by a direct grant: the holder of a
// Message grant, whose send_text is a prompt. The message a Worker identity
// holds on the sessions of its own Worker does not count (D3: a prompt is
// what a Message grant gives, on its target only).
func (rt *Router) HoldsMessageOnly(ctx context.Context, p authz.Principal, workerID, session string) (bool, error) {
	res := authz.SessionResource{WorkerID: workerID, Name: session}
	held, err := rt.az.EffectiveActions(ctx, p, res)
	if err != nil {
		return false, err
	}
	if !slices.Contains(held, ops.ActionMessage) || slices.Contains(held, ops.ActionOperate) {
		return false, nil
	}
	ids, err := rt.az.GrantIDs(ctx, p, ops.MustActionSet(ops.ActionMessage), res)
	return len(ids) > 0, err
}

// promptOnlyRequest reports whether req is the one shape PromptOnly allows:
// send_text on a session, agent-only, submitted and not forced.
func promptOnlyRequest(op string, req CallRequest) bool {
	if op != ops.OpSendText || req.Session == "" {
		return false
	}
	var a ops.SendTextArgs
	switch v := req.Args.(type) {
	case ops.SendTextArgs:
		a = v
	case *ops.SendTextArgs:
		if v == nil {
			return false
		}
		a = *v
	default:
		return false
	}
	return a.AgentOnly && a.Submit && !a.Force
}

// requestDecision is what a request is decided on: the actions it accepts
// and the resource.
func requestDecision(op ops.Op, req CallRequest) (ops.ActionSet, authz.Resource, error) {
	var res authz.Resource = authz.WorkerResource{ID: req.WorkerID}
	if req.Session != "" {
		res = authz.SessionResource{WorkerID: req.WorkerID, Name: req.Session}
	}
	accepted := op.Actions
	if req.PromptOnly {
		if !promptOnlyRequest(op.Name, req) {
			return ops.ActionSet{}, nil, proto.NewError(proto.CodeInternal, "a prompt-only request must be an agent-only, submitted send_text")
		}
		accepted = ops.MustActionSet(ops.ActionOperate, ops.ActionMessage)
	}
	return accepted, res, nil
}

// Redecide decides req again for the principal p, exactly as the Router
// decided it before the dispatch (the op's accepted actions on its Worker or
// session); a running call that p no longer may make ends. Only a failing
// lookup is an error that is not a refusal.
func (rt *Router) Redecide(ctx context.Context, p authz.Principal, req CallRequest) error {
	op, ok := rt.catalog.Lookup(req.Op)
	if !ok || op.Scope != ops.ScopeWorker {
		return proto.NewError(proto.CodeUnsupportedOp, "not a Worker operation")
	}
	accepted, res, err := requestDecision(op, req)
	if err != nil {
		return err
	}
	if req.Op == ops.OpFileList || req.Op == ops.OpFilePull || req.Op == ops.OpFilePush ||
		ops.IsAppInstallOp(req.Op) {
		// A file op (and an app install op) is decided on the file authority of the verified
		// calling session, as at its dispatch.
		req.Principal, req.admit = p, nil
		if req, err = rt.withFileAuthority(ctx, req); err != nil {
			return err
		}
		p = req.Principal
	}
	return rt.az.Decide(ctx, p, accepted, res)
}

// prepare validates the request, decides it and computes the request frame.
// Nothing has been sent yet when it returns an error.
func (rt *Router) prepare(ctx context.Context, req CallRequest, wantStream bool) (*call, error) {
	op, ok := rt.catalog.Lookup(req.Op)
	if !ok || op.Scope != ops.ScopeWorker {
		return nil, proto.NewError(proto.CodeUnsupportedOp, "not a Worker operation")
	}
	if op.Stream != wantStream {
		return nil, proto.NewError(proto.CodeInternal, "the operation was routed through the wrong call kind")
	}
	if req.WorkerID == "" {
		return nil, proto.NewError(proto.CodeInvalidArgument, "the Worker is not named")
	}
	accepted, res, err := requestDecision(op, req)
	if err != nil {
		return nil, err
	}
	if err := rt.az.Decide(ctx, req.Principal, accepted, res); err != nil {
		return nil, err
	}
	if err := rt.checkUserManaged(ctx, req.Principal, op.Name, req.WorkerID); err != nil {
		return nil, err
	}
	if err := rt.checkAppUpdate(ctx, op.Name, req.WorkerID); err != nil {
		return nil, err
	}
	check, err := rt.hiddenSessionCheck(ctx, req.Principal, op.Name, req.WorkerID)
	if err != nil {
		return nil, err
	}
	if check == nil {
		if check, err = rt.debugOwnerCheck(ctx, op.Name, req.WorkerID); err != nil {
			return nil, err
		}
	}
	actions, err := rt.az.EffectiveActions(ctx, req.Principal, res)
	if err != nil {
		return nil, err
	}
	if req.PromptOnly {
		// The Worker executes send_text under operate; the agent-only guard
		// of the arguments keeps the send a prompt to an agent pane.
		if !slices.Contains(actions, ops.ActionOperate) {
			if actions, err = ops.NewActionSet(append(slices.Clone(actions), ops.ActionOperate)...); err != nil {
				return nil, proto.NewError(proto.CodeInternal, "")
			}
		}
		inner := check
		check = func(on Online) error {
			if !on.HasFeature(proto.FeatureSendTextAgentOnly) {
				return proto.NewError(proto.CodeUnsupportedOp, "the Worker does not support prompts to agent panes only; update it")
			}
			if inner != nil {
				return inner(on)
			}
			return nil
		}
	}
	args, err := json.Marshal(req.Args)
	if err != nil {
		return nil, proto.NewError(proto.CodeInvalidArgument, "the arguments cannot be encoded")
	}
	if req.Args == nil || (reflect.ValueOf(req.Args).Kind() == reflect.Pointer && reflect.ValueOf(req.Args).IsNil()) {
		args = []byte("{}")
	}
	if grant := req.Principal.Kind == authz.KindWorker; ops.IsWorkerScopedFileOp(op.Name, args) && (grant || op.Name == ops.OpFilePull) {
		inner := check
		check = func(on Online) error {
			if err := minionFilesCheck(on, grant); err != nil {
				return err
			}
			if inner != nil {
				return inner(on)
			}
			return nil
		}
	}
	if !req.monitor && carriesUsageMonitor(op.Name, args) {
		return nil, proto.NewError(proto.CodeForbidden, "subscription checks require a scheduled monitor")
	}
	// The direct grants that authorize the request, read once by the
	// admission for the caller's audit; the origin names them from here and
	// never reads them again.
	var grantIDs []string
	if req.granted != nil {
		if grantIDs, err = rt.az.GrantIDs(ctx, req.Principal, accepted, res); err != nil {
			return nil, err
		}
	}
	origin, err := rt.originOf(ctx, req.Principal, accepted, res, req.source, grantIDs)
	if err != nil {
		return nil, err
	}
	if req.granted != nil {
		req.granted(grantIDs)
	}
	if req.appBasis != nil {
		if err := rt.reportAppBasis(ctx, req.Principal, res, req.appBasis); err != nil {
			return nil, err
		}
	}
	shell := shellCandidate(op.Name, req)
	if shell {
		if err := rt.decideShell(ctx, &origin, req.Principal, res, req.CommandShell); err != nil {
			return nil, err
		}
	}
	id := ops.NewUUIDv7()
	if op.Write {
		var w struct {
			RequestID string `json:"request_id"`
		}
		if err := json.Unmarshal(args, &w); err != nil || !ops.ValidUUIDv7(w.RequestID) {
			return nil, proto.NewError(proto.CodeInvalidArgument, "a write needs a request_id that is a UUIDv7")
		}
		id = w.RequestID
	}
	return &call{
		op:         op,
		workerID:   req.WorkerID,
		need:       requiredFeatures(op.Name, args),
		check:      check,
		admit:      req.admit,
		principal:  req.Principal,
		accepted:   accepted,
		res:        res,
		granted:    req.granted,
		appBasis:   req.appBasis,
		beforeSend: req.beforeSend,
		shell:      shell,
		report:     req.CommandShell,
		caller:     req.caller,
		frame: OpRequest{
			Type: proto.TypeOpRequest, Op: op.WireName(), RequestID: id,
			Args: args, Actions: actions, Origin: origin, TargetWorkerID: routedTargetWorker(op.Name, args, req.WorkerID),
		},
	}, nil
}

// minionFilesCheck checks the connection that gets a Worker-scoped file op
// (the Minion files folder, no session). A calling session (grant) reaches
// that folder only over device access, which the Minion Android app alone
// offers: an approved connection of the app's own session host that
// announces files.worker_grant.v1. An owner or API key keeps the Worker
// scope of any Worker that offers it; its pull needs files.worker_grant.v1.
func minionFilesCheck(on Online, grant bool) error {
	switch {
	case grant && on.Pending:
		return proto.NewError(proto.CodeWorkerPending, "the target Worker is waiting for approval; approve it first")
	case !on.HasFeature(proto.FeatureFilesWorkerScopeV1):
		return proto.NewError(proto.CodeUnsupportedOp, "the target Worker does not offer a Minion files area")
	case grant && !ManagedAndroidSessionHost(on.Facts):
		return proto.NewError(proto.CodeForbidden, "a session grant reaches the Minion files folder without a session only on the Minion Android app; "+
			"the target Worker is not the Android app: name a shared session instead")
	case !on.HasFeature(proto.FeatureFilesWorkerGrantV1):
		return proto.NewError(proto.CodeUnsupportedOp, "update the Android Worker to use this Minion files operation without a session")
	}
	return nil
}

// routedTargetWorker is the target_worker_id of an op.request: workerID, the
// Worker the request was authorized for, unless the typed arguments already
// name exactly that Worker where the Worker checks them (target.worker_id, or
// worker_id of sessions_list and session_create; Executor.requireTargetWorker).
// Then it is "": the member would be redundant, and its bytes could push a
// frame that fit before over the stream limit (review r2). Arguments that do
// not decode, or that name no Worker or another one, keep it.
func routedTargetWorker(op string, args []byte, workerID string) string {
	var a struct {
		WorkerID string `json:"worker_id"`
		Target   struct {
			WorkerID string `json:"worker_id"`
		} `json:"target"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return workerID
	}
	named := a.Target.WorkerID
	if op == ops.OpSessionsList || op == ops.OpSessionCreate {
		named = a.WorkerID
	}
	if named != "" && named == workerID {
		return ""
	}
	return workerID
}

// userControlOps are the session operations that a Worker which is not
// user-managed refuses from people and API keys (Minion control, v0.9.0).
// Managing the Worker itself (sharing, update) stays with its owner and admins.
var userControlOps = map[string]bool{
	ops.OpSessionsList: true, ops.OpSessionSnapshot: true, ops.OpSessionCapture: true,
	ops.OpSendText: true, ops.OpSendKeys: true, ops.OpSetTask: true, ops.OpAnswer: true,
	ops.OpSessionCreate: true, ops.OpPipeSend: true, ops.OpSessionKeepSet: true,
}

// checkUserManaged refuses a person or an API key on the sessions of a Worker
// that is not user-managed. A Worker principal (a master session's grant) is
// not affected. A failed lookup refuses (fail closed).
func (rt *Router) checkUserManaged(ctx context.Context, p authz.Principal, op, workerID string) error {
	if rt.userMgd == nil || p.Kind == authz.KindWorker || !userControlOps[op] {
		return nil
	}
	ok, err := rt.userMgd(ctx, workerID)
	if err != nil {
		return fmt.Errorf("workers: read the Minion control of the Worker: %w", err)
	}
	if !ok {
		return rt.errNotUserManaged()
	}
	return nil
}

// errNotUserManaged is the refusal of a person or an API key on the sessions
// of a Worker that is not user-managed. It names what still reaches them:
// sessions of other Workers with a grant (and, on a Hub that still runs on
// the old rules, master sessions).
func (rt *Router) errNotUserManaged() error {
	if rt.converted != nil && rt.converted() {
		return proto.NewError(proto.CodeForbidden, "this Worker is not user-managed: people and API keys may not use its sessions; only sessions of other Workers that hold a grant for it reach them (Access)")
	}
	return proto.NewError(proto.CodeForbidden, "this Worker is not user-managed: people and API keys may not use its sessions; only sessions of other Workers with a grant, and master sessions of the Workers it accepts control from, reach them (Access)")
}

// checkUserManagedAgain holds the request c of a person or an API key to the
// user-managed switch as it is when the request is sent, on its sessions and
// in its session operations (the checks of authz held and checkUserManaged).
// The access map leaves the switch to the Hub (epic E4), and a change of it
// marks the Worker: a request may have waited for the Worker's new map since
// it was decided. Only a destination connection in map enforcement is
// checked: a legacy connection never waits for a map.
func (rt *Router) checkUserManagedAgain(ctx context.Context, c *call, destination Online) error {
	if rt.userMgd == nil || !destination.mapped || c.principal.Kind == authz.KindWorker {
		return nil
	}
	if _, onSession := c.res.(authz.SessionResource); !onSession && !userControlOps[c.op.Name] {
		return nil
	}
	ok, err := rt.userMgd(ctx, c.workerID)
	if err != nil {
		return fmt.Errorf("workers: read the Minion control of the Worker: %w", err)
	}
	if !ok {
		return rt.errNotUserManaged()
	}
	return nil
}

// originOf derives the structured origin of a request from the authenticated
// principal (AD-12, F-01). Nothing of it comes from the caller's JSON. A Worker
// identity, and an API key bound to a Worker, name that Worker as the source
// Worker, with its fingerprint and the id of its owner (for a bound key the
// owner of the bound Worker, whoever owns the key). A Worker identity whose
// session-control grant by itself authorizes the op (accepted actions on res)
// is marked Grant (authz.Authorizer.GrantedByScope); the own-Worker rule, a
// key and a user never are. The origin is validated before it is sent: a
// request whose origin cannot be derived is not sent.
//
// src and grantIDs are what the admission established of a Worker call: its
// calling session and the direct grants that authorize it; they only attribute
// ([Router.originAttribution]).
func (rt *Router) originOf(ctx context.Context, p authz.Principal, accepted ops.ActionSet, res authz.Resource, src originSource, grantIDs []string) (proto.Origin, error) {
	var o proto.Origin
	sourceID := ""
	switch p.Kind {
	case authz.KindBrowserSession:
		o = proto.Origin{Kind: proto.OriginUser, UserID: p.UserID}
	case authz.KindActAs:
		o = proto.Origin{Kind: proto.OriginUser, UserID: p.UserID, ActorID: p.ActorID}
	case authz.KindAPIKey:
		o = proto.Origin{Kind: proto.OriginAPIKey, UserID: p.UserID, KeyID: p.KeyID, KeyBoundWorkerID: p.WorkerID}
		sourceID = p.WorkerID
	case authz.KindWorker:
		granted, err := rt.az.GrantedByScope(ctx, p, accepted, res)
		if err != nil {
			return proto.Origin{}, err
		}
		o = proto.Origin{Kind: proto.OriginWorker, Grant: granted}
		rt.originAttribution(&o, p, src, grantIDs)
		sourceID = p.WorkerID
	}
	if sourceID != "" {
		recs, err := rt.dir.Workers(ctx)
		if err != nil {
			return proto.Origin{}, fmt.Errorf("workers: read the Workers: %w", err)
		}
		i := slices.IndexFunc(recs, func(w WorkerRecord) bool { return w.ID == sourceID })
		if i < 0 {
			return proto.Origin{}, proto.NewError(proto.CodeForbidden, "the calling Worker is not enrolled")
		}
		o.SourceWorkerID, o.SourceWorkerFP, o.SourceWorkerOwnerID = sourceID, recs[i].Fingerprint, recs[i].OwnerID
	}
	if err := o.Validate(); err != nil {
		rt.log.Warn("workers: the origin of a request cannot be derived", "kind", string(p.Kind), "cause", err.Error())
		return proto.Origin{}, proto.NewError(proto.CodeInternal, "the origin of the request could not be derived")
	}
	return o, nil
}

// admit runs the final admission of c on the opened destination: the fence
// of the caller, then the decision of the request again on the principal the
// fence built from what it read now. The grants that authorize the request
// at this point are the ones the caller is told (granted).
func (rt *Router) admit(ctx context.Context, c *call, destination Online) error {
	p, err := c.admit(ctx, destination)
	if err != nil {
		return err
	}
	if err := rt.az.Decide(ctx, p, c.accepted, c.res); err != nil {
		return err
	}
	if c.granted != nil {
		ids, err := rt.az.GrantIDs(ctx, p, c.accepted, c.res)
		if err != nil {
			return err
		}
		c.granted(ids)
		// The origin names the grant this final admission found, not a
		// grant of the earlier decision.
		rt.originGrant(&c.frame.Origin, p, ids)
	}
	if c.appBasis != nil {
		// The audit names what this final admission found.
		if err := rt.reportAppBasis(ctx, p, c.res, c.appBasis); err != nil {
			return err
		}
	}
	if c.shell {
		// A command shell grant revoked or changed since the first decision
		// no longer lets the request skip the shell_pane guard (A116).
		if err := rt.decideShell(ctx, &c.frame.Origin, p, c.res, c.report); err != nil {
			return err
		}
	}
	return nil
}

// reportAppBasis tells report what authorizes the app_install of p on res
// now (authz.Authorizer.AppInstallBasis).
func (rt *Router) reportAppBasis(ctx context.Context, p authz.Principal, res authz.Resource, report func(authz.FileBasis)) error {
	b, err := rt.az.AppInstallBasis(ctx, p, res)
	if err != nil {
		return err
	}
	report(b)
	return nil
}

// lostError means the request was (or may have been) sent and no answer came:
// the connection ended, the Worker sent something unreadable, or time ran out.
type lostError struct {
	cause   error
	timeout bool
}

func (e *lostError) Error() string { return "lost the op stream: " + e.cause.Error() }
func (e *lostError) Unwrap() error { return e.cause }

// exchange opens the op stream, sends the request and reads frames until the
// result. It returns the body of the op.result. onElement, when set, gets the
// data of every op.progress frame (the elements of a streaming op); an error
// it returns abandons the stream and is returned as is. Failures before
// anything was sent are returned as they are; every failure after that is a
// *lostError, except an error frame of the Worker (a *proto.Error) and an
// error of onElement.
func (rt *Router) exchange(ctx context.Context, c *call, onElement func(json.RawMessage) error) (json.RawMessage, error) {
	for {
		out, err := rt.exchangeOnce(ctx, c, onElement)
		if err != errMapStale {
			return out, err
		}
	}
}

func (rt *Router) exchangeOnce(ctx context.Context, c *call, onElement func(json.RawMessage) error) (json.RawMessage, error) {
	var destination Online
	check := func(on Online) error {
		destination = on
		if c.check != nil {
			return c.check(on)
		}
		return nil
	}
	st, err := rt.backend.OpenOp(ctx, c.workerID, c.frame.Op, check, c.need...)
	if err != nil {
		if pe, ok := err.(*proto.Error); ok && pe == errStaleOwner {
			// A connection admitted under the previous owner: close it, so
			// that the Worker reconnects, learns its owner from the new
			// welcome and clears what the previous owner may read.
			if d, ok := rt.backend.(interface{ Disconnect(string) bool }); ok {
				d.Disconnect(c.workerID)
			}
		}
		var pe *proto.Error
		if errors.As(err, &pe) {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, proto.NewError(proto.CodeWorkerOffline, "the Worker connection could not take a new operation")
	}
	// The context ending abandons the stream, which ends the blocked read.
	stopWatch := context.AfterFunc(ctx, st.Reset)
	defer stopWatch()

	lost := func(err error) error {
		st.Reset()
		return &lostError{cause: err, timeout: errors.Is(ctx.Err(), context.DeadlineExceeded)}
	}
	if err := rt.checkUserManagedAgain(ctx, c, destination); err != nil {
		st.Reset()
		return nil, err
	}
	if c.admit != nil {
		if err := rt.admit(ctx, c, destination); err != nil {
			st.Reset()
			return nil, err
		}
	}
	if f, ok := st.(mapFence); ok && !f.mapCurrent() {
		// A change was marked for the Worker while the request was being
		// admitted: the Worker holds an older map. Nothing is sent; the
		// request waits for the new map and is admitted again.
		st.Reset()
		return nil, errMapStale
	}
	var frame any = c.frame
	if c.caller != nil && destination.HasFeature(proto.FeatureCallSign) {
		// The connection that took the op verifies callers: it gets the
		// proof of this attempt (epic E5).
		if frame, err = c.caller.signed(c.frame); err != nil {
			st.Reset()
			return nil, err
		}
	}
	if c.beforeSend != nil {
		if err := c.beforeSend(c.frame.RequestID); err != nil {
			st.Reset()
			return nil, err
		}
	}
	if err := st.WriteFrame(frame); err != nil {
		var pe *proto.Error
		if errors.As(err, &pe) {
			// The frame was refused before a byte was written: nothing is sent.
			st.Reset()
			return nil, err
		}
		c.dispatched.Store(true) // bytes may have reached the Worker
		return nil, lost(err)
	}
	c.dispatched.Store(true)
	for {
		body, err := readFrame(ctx, st)
		if err != nil {
			return nil, lost(err)
		}
		typ, err := proto.FrameType(body)
		if err != nil {
			return nil, lost(err)
		}
		switch typ {
		case proto.TypeOpProgress:
			if onElement == nil {
				continue
			}
			var f OpProgress
			if err := proto.DecodeFrame(body, &f); err != nil {
				return nil, lost(err)
			}
			if err := onElement(f.Data); err != nil {
				st.Reset()
				var le *lostError
				if errors.As(err, &le) {
					return nil, lost(le.cause)
				}
				return nil, err
			}
		case proto.TypeOpResult:
			var f OpResult
			if err := proto.DecodeFrame(body, &f); err != nil {
				return nil, lost(err)
			}
			_ = st.Close()
			return f.Result, nil
		case proto.TypeError:
			var f proto.ErrorFrame
			if err := proto.DecodeFrame(body, &f); err != nil {
				return nil, lost(err)
			}
			_ = st.Close()
			return nil, f.Err()
		}
		// Any other frame type is ignored: minor protocol changes are additive.
	}
}

// readFrame reads one frame and gives up when ctx ends. Resetting a real
// transport stream half-closes it and drains the rest, so the read in flight
// can stay blocked on a silent peer for the stream close timeout; the caller
// must not wait for it. The read still ends once the stream is gone.
func readFrame(ctx context.Context, st OpStream) (json.RawMessage, error) {
	type result struct {
		body json.RawMessage
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		body, err := st.ReadFrame()
		ch <- result{body, err}
	}()
	select {
	case r := <-ch:
		return r.body, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// readError turns the failure of an exchange into the error a caller sees
// where there is no outcome to report.
func (rt *Router) readError(err error) error {
	var le *lostError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &le):
		if le.timeout {
			return proto.NewError(proto.CodeWorkerOffline, "the Worker did not answer in time")
		}
		return proto.NewError(proto.CodeWorkerOffline, "the connection to the Worker ended before it answered")
	}
	return err
}

// unknownWrite is the result of a write whose fate cannot be told (AD-15).
func unknownWrite() ops.WriteResult {
	return ops.WriteResult{
		Outcome: ops.OutcomeUnknown,
		Reason:  string(proto.CodeWorkerOffline),
		Warnings: []ops.Warning{{
			Code:    ops.WarnNoAnswer,
			Message: "The connection to the Worker ended before it answered; the write may or may not have been applied. Do not repeat it blindly.",
		}},
	}
}

// decodeResult decodes an op.result or a stream element into a value of the
// op's Result type. Unknown fields are ignored (AD-4).
func decodeResult(op ops.Op, body json.RawMessage) (any, error) {
	if len(body) == 0 || string(body) == "null" {
		return nil, errors.New("no result")
	}
	ptr := op.NewResult()
	if err := json.Unmarshal(body, ptr); err != nil {
		return nil, err
	}
	return reflect.ValueOf(ptr).Elem().Interface(), nil
}

// tel returns the Router's telemetry, or nil.
func (rt *Router) tel() Telemetry {
	if rt.telemetry == nil {
		return nil
	}
	return rt.telemetry()
}
