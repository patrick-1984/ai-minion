package policymap

import (
	"slices"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Request is one op.request of the Hub, as the map decides it.
type Request struct {
	// Op is the operation of the request.
	Op string
	// Origin is the origin of the request (the device and the authority).
	Origin proto.Origin
	// Session is the target session of an operation whose resource is a
	// session (ops.CallResourceSession). It is not read for an operation
	// whose resource is the Worker.
	Session string
	// Actions are the actions of the request: what the Hub computed for this
	// caller on this target.
	Actions []ops.Action
	// PromptOnly is set for a send_text whose arguments make it a prompt:
	// agent-only, submitted and not forced. A Message grant may send it
	// (design D3): the Hub accepts message or operate for it and adds operate
	// for the executor, whose agent-only guard keeps it a prompt.
	PromptOnly bool
	// WorkerScope is set when the file operation targets the Minion files
	// folder. A direct grant must name the whole target Worker and carry the
	// corresponding file flag.
	WorkerScope bool
}

// Decision is what the map allows for one request.
type Decision struct {
	// Actions are the actions of the caller's map entry intersected with the
	// request's actions, sorted. They permit the operation; the Worker's
	// local checks still follow.
	Actions []ops.Action
	// Granted is true when a rule of the calling Worker permits the
	// operation by itself, not only the Worker's own rights on itself (the
	// map's counterpart of origin.grant).
	Granted bool
	// ShellOK is true when a direct rule at level control with the flag
	// command_shell names exactly the target session and gives operate (the
	// map's counterpart of origin.shell_ok).
	ShellOK bool
}

// Evaluate decides rq by the map m: what a Worker in map enforcement decides
// before its own local checks (design 3.4):
//
//  1. A Worker without a map refuses with not_ready (retryable).
//  2. The operation must have a row in the caller inventory and reach a
//     Worker; only the caller classes of its row count.
//  3. Device: a request that names a calling Worker needs that Worker in
//     peers, or the receiver itself.
//  4. Authority, by class: a person (K1) by its user entry; an API key by the
//     entry of the key the origin names, not bound for K2, bound to the
//     calling Worker for K6; the receiver's own call (K3, a calling session
//     of K4 or K5 on its own Worker, and the Hub's own request K9) by self,
//     the own-Worker rule that Decide gives every Worker identity off the
//     master lane; a calling session (K4, K5, K7) by the rules of its Worker
//     that cover its name and the target. A rule of kind control without
//     VerifiedSource counts on a call stream only, a rule with VerifiedSource
//     on the master lane only, a direct rule without it on both.
//
// The result is the union of what counts, intersected with rq.Actions; it
// must permit the operation. Anything else is forbidden: an empty map allows
// nothing.
func Evaluate(m *Map, rq Request) (Decision, error) {
	if m == nil {
		return Decision{}, proto.NewError(proto.CodeNotReady, "this Worker has no access map from the Hub yet; retry shortly")
	}
	row, inInventory := ops.LookupCallers(rq.Op)
	op, inCatalog := ops.Lookup(rq.Op)
	if !inInventory || !inCatalog || row.HubAnswers {
		return Decision{}, refuse()
	}
	session := ""
	resource := row.Resource
	if rq.WorkerScope {
		if !ops.IsFileOp(rq.Op) || rq.Session != "" {
			return Decision{}, refuse()
		}
		resource = ops.CallResourceWorker
	}
	switch resource {
	case ops.CallResourceSession:
		if !ops.ValidSessionName(rq.Session) {
			return Decision{}, proto.NewError(proto.CodeInvalidArgument, "the request names no target session")
		}
		session = rq.Session
	case ops.CallResourceWorker:
	default:
		return Decision{}, refuse()
	}
	o := rq.Origin
	if err := o.Validate(); err != nil {
		return Decision{}, err
	}
	in := func(c ops.CallerClass) bool { return slices.Contains(row.Classes, c) }
	var own, ruled []ops.Action
	shell, prompt := false, false
	switch o.Kind {
	case proto.OriginUser:
		if u := m.user(o.UserID); u != nil && in(ops.CallerUser) {
			own = u.Actions
		}
	case proto.OriginAPIKey:
		class := ops.CallerAPIKey
		if o.FromWorker() {
			if rq.WorkerScope || o.SourceWorkerID != m.WorkerID && m.peer(o.SourceWorkerID) == nil {
				return Decision{}, refuse()
			}
			class = ops.CallerBoundKey
		}
		// The origin of a bound key names the bound Worker as its source
		// (proto.Origin.Validate), and a key that is not bound names none.
		if k := m.key(o.UserID, o.KeyID); k != nil && k.WorkerID == o.SourceWorkerID && in(class) {
			own = k.Actions
		}
	case proto.OriginWorker:
		self := o.SourceWorkerID == m.WorkerID
		peer := m.peer(o.SourceWorkerID)
		if (!self && peer == nil) || (self && rq.WorkerScope) {
			return Decision{}, refuse()
		}
		if self && o.SourceProof != proto.OriginProofVerified && (in(ops.CallerWorkerSelf) ||
			o.SourceSession != "" && (in(ops.CallerNomination) || in(ops.CallerDirectGrant)) ||
			o.SourceSession == "" && in(ops.CallerHub)) {
			own = m.Self.WorkerActions
		}
		if peer != nil && o.SourceSession != "" {
			for _, r := range peer.Rules {
				class, ok := r.class(o.SourceProof)
				if !ok || !in(class) || r.SourceSession != "" && r.SourceSession != o.SourceSession {
					continue
				}
				if rq.WorkerScope {
					ruled = append(ruled, r.minionFileActions()...)
					continue
				}
				acts, shellRule := r.actions(session)
				ruled = append(ruled, acts...)
				shell = shell || shellRule && row.Flag == ops.FlagCommandShell &&
					slices.Contains(intersect(acts, rq.Actions), ops.ActionOperate)
				prompt = prompt || r.Kind == KindDirect && slices.Contains(intersect(acts, rq.Actions), ops.ActionMessage)
			}
		}
	}
	accepted := op.Actions
	// A prompt of a direct grant that gives message (a Message grant) is
	// accepted as the Hub accepts it (route.go, requestDecision).
	prompt = prompt && rq.PromptOnly && rq.Op == ops.OpSendText
	if prompt {
		accepted = ops.MustActionSet(ops.ActionOperate, ops.ActionMessage)
	}
	eff := intersect(append(slices.Clone(own), ruled...), rq.Actions)
	if rq.WorkerScope {
		// The Minion files folder needs only the operation's own action: a
		// running push re-decided after the pull flag was cleared keeps
		// running on its push flag alone.
		ruled, eff = intersect(ruled, accepted), intersect(eff, accepted)
	}
	if !accepted.Permits(eff...) {
		return Decision{}, refuse()
	}
	granted := accepted.Permits(intersect(ruled, rq.Actions)...)
	if prompt && !slices.Contains(eff, ops.ActionOperate) && slices.Contains(rq.Actions, ops.ActionOperate) {
		// The executor sends the prompt under the operate the Hub added; its
		// agent-only guard keeps it a prompt to an agent pane.
		eff = intersect(append(eff, ops.ActionOperate), rq.Actions)
	}
	return Decision{Actions: eff, Granted: granted, ShellOK: shell}, nil
}

// minionFileActions applies the file flags of one direct all-sessions grant
// to the Worker's Minion files folder. Each flag relies on its own grant.
func (r Rule) minionFileActions() []ops.Action {
	if r.Kind != KindDirect || r.TargetSession != "" {
		return nil
	}
	var actions []ops.Action
	if r.hasFlag(ops.FlagFilesPull) {
		actions = append(actions, ops.ActionFileRead)
	}
	if r.Level == LevelControl && r.hasFlag(ops.FlagFilesPush) {
		actions = append(actions, ops.ActionFileWrite)
	}
	return actions
}

// refuse is the refusal of the map: the existing forbidden error shape.
func refuse() error {
	return proto.NewError(proto.CodeForbidden, "this Worker's access list does not allow it")
}

// class returns the caller class in which r counts for a calling session with
// the source proof proof, and false when it counts in none.
func (r Rule) class(proof string) (ops.CallerClass, bool) {
	verified := proof == proto.OriginProofVerified
	switch {
	case verified && (r.VerifiedSource || r.Kind == KindDirect):
		return ops.CallerMasterLease, true
	case verified || r.VerifiedSource:
		return "", false
	case r.Kind == KindDirect:
		return ops.CallerDirectGrant, true
	case r.Kind == KindControl:
		return ops.CallerNomination, true
	}
	return "", false
}

// actions returns what r gives on the target session session, or on the
// Worker when session is empty, and whether it is the command shell rule of
// that session. On the Worker a direct rule gives read only (discovery), and
// app_install with the flag apps_install at level control; a control rule
// reaches the Worker without a target session, and with VerifiedSource also
// with one (the reach of a bound master includes the Worker of each session
// it reaches), and then gives its level and app_install with the flag. On a
// session a rule that reaches it gives its level, file_read with files_pull
// and file_write with files_push at level control.
func (r Rule) actions(session string) (acts []ops.Action, shell bool) {
	if session == "" {
		switch r.Kind {
		case KindDirect:
			acts = []ops.Action{ops.ActionRead}
			if r.hasFlag(ops.FlagAppsInstall) && r.Level == LevelControl {
				acts = append(acts, ops.ActionAppInstall)
			}
		case KindControl:
			if r.TargetSession != "" && !r.VerifiedSource {
				return nil, false
			}
			acts = levelActions(r.Level)
			if r.hasFlag(ops.FlagAppsInstall) {
				acts = append(acts, ops.ActionAppInstall)
			}
		}
		return acts, false
	}
	if r.TargetSession != "" && r.TargetSession != session {
		return nil, false
	}
	acts = levelActions(r.Level)
	if r.hasFlag(ops.FlagFilesPull) {
		acts = append(acts, ops.ActionFileRead)
	}
	if r.hasFlag(ops.FlagFilesPush) && r.Level == LevelControl {
		acts = append(acts, ops.ActionFileWrite)
	}
	shell = r.Kind == KindDirect && r.Level == LevelControl && r.TargetSession == session && r.hasFlag(ops.FlagCommandShell)
	return acts, shell
}

func (r Rule) hasFlag(f ops.RuleFlag) bool { return slices.Contains(r.Flags, f) }

func (m *Map) peer(workerID string) *Peer {
	for i := range m.Peers {
		if m.Peers[i].WorkerID == workerID {
			return &m.Peers[i]
		}
	}
	return nil
}

func (m *Map) user(userID string) *User {
	for i := range m.Users {
		if m.Users[i].UserID == userID {
			return &m.Users[i]
		}
	}
	return nil
}

// key returns the entry of key keyID of user userID.
func (m *Map) key(userID, keyID string) *Key {
	u := m.user(userID)
	if u == nil {
		return nil
	}
	for i := range u.Keys {
		if u.Keys[i].KeyID == keyID {
			return &u.Keys[i]
		}
	}
	return nil
}

// intersect returns the valid actions of held that req lists, sorted and
// without repeats; never nil.
func intersect(held, req []ops.Action) []ops.Action {
	out := []ops.Action{}
	for _, a := range held {
		if a.Valid() && slices.Contains(req, a) {
			out = append(out, a)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
