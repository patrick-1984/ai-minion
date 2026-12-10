package authz

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
)

// The access map of a Worker (epic E4, change map item H16): what the Hub
// sends an approved Worker so that the Worker decides "who can access me" by
// itself (policymap). It is built from the stored facts [Authorizer.Decide]
// reads, by the same rules, so that the decision of the map
// (policymap.Evaluate) allows what Decide allows. Facts that only the Hub has
// at the time of a call stay with the Hub, and on them the map is wider than
// Decide, never narrower:
//
//   - whether a session is shared, and whether a session a rule names is still
//     the terminal the rule was made for;
//   - the incarnation of a verified calling session (a pinned grant counts for
//     every incarnation of its session in the map);
//   - the user-managed switch of the Worker: a person and an API key keep
//     their entry also when the Worker is not user-managed;
//   - the sessions an API key's scope names: the entry of a key is the most
//     it may do anywhere on the Worker, and the actions of each request carry
//     the narrower result for one session;
//   - the act-as period and its administrator.
//
// Expiry is judged at AccessInputs.Now; a grant or a key that expires later
// leaves the map with the map built after that time.

// AccessInputs are the stored facts the access map of one Worker is built
// from, as one snapshot: the caller reads them with the policy revision in one
// read transaction. Every list may hold rows of other Workers; the builder
// takes what concerns WorkerID.
type AccessInputs struct {
	// Revision is the policy revision read with these facts. It is the serial
	// of the map.
	Revision uint64
	// WorkerID is the Worker the map is for. It must be one of Workers.
	WorkerID string
	// PreviewOnly is the Hub's preview-only restriction of that Worker.
	PreviewOnly bool
	// Now is the time at which grants and keys are judged.
	Now time.Time
	// Workers are the approved Workers. A Worker that is not listed is in no
	// map and gets none.
	Workers []AccessWorker
	// Users are the user accounts with their current state.
	Users []AccessUser
	// Keys are the API keys, revoked and expired ones included.
	Keys []AccessKey
	// Grants are the direct session grants.
	Grants []AccessGrant
	// Nominations are the session-control nominations by name and the bound
	// master nominations, with their computed targets.
	Nominations []AccessNomination
	// Acceptances are the master acceptance rows (control_accept), with the
	// Worker that accepts as FileAcceptance.TargetWorkerID.
	Acceptances []AccessAcceptance
}

// AccessWorker is an approved Worker.
type AccessWorker struct {
	ID string
	// Pub is the Ed25519 public key of the Worker.
	Pub     []byte
	Name    string
	OwnerID string
	// SignsCalls is true when the latest connection of the Worker signs its
	// calls (epic E5): signs_calls of its entry in the maps of others.
	SignsCalls bool
}

// AccessUser is a user account and its current state.
type AccessUser struct {
	ID    string
	Name  string
	State UserState
}

// AccessKey is a stored API key.
type AccessKey struct {
	ID      string
	Name    string
	OwnerID string
	// BoundWorkerID is the Worker the key is bound to; empty for a key that
	// is not bound.
	BoundWorkerID string
	// Scope and Actions are the stored scope and actions of the key, as the
	// key service builds its scope from them.
	Scope   []ops.KeyResource
	Actions []ops.Action
	Revoked bool
	// ExpiresAt ends the key; nil means it does not expire.
	ExpiresAt *time.Time
}

// AccessGrant is a stored direct session grant with its source selector.
type AccessGrant struct {
	DirectGrant
	// SourceWorkerID and SourceSession are the source of the grant: one
	// session of a Worker, or every session of that Worker when SourceSession
	// is empty. A grant for everyone (DirectGrant.AnySource) names neither.
	SourceWorkerID string
	SourceSession  string
	// Pinned marks a legacy grant pinned to one incarnation of its source
	// session: it counts on the master lane only.
	Pinned bool
}

// AccessNomination is a nomination of a calling session.
type AccessNomination struct {
	// WorkerID and Session are the nominated session.
	WorkerID string
	Session  string
	// Bound is true for the bound master nomination of a verified session
	// (master lane only), false for the nomination by name (call streams
	// only).
	Bound bool
	// Targets are the computed targets of the nomination: Worker and session
	// resources.
	Targets []ops.KeyResource
}

// AccessAcceptance is a master acceptance row: FileAcceptance.TargetWorkerID
// accepts control from SourceWorkerID.
type AccessAcceptance struct {
	SourceWorkerID string
	FileAcceptance
}

// errNotApproved refuses a map for a Worker that is not approved.
var errNotApproved = errors.New("authz: an access map is only built for an approved Worker")

// BuildAccessMap returns the access map of the Worker in.WorkerID, built from
// in by the rules of [Authorizer.Decide]:
//
//   - self: read and message while the owner of the Worker has access (the
//     own-Worker rule of a Worker identity);
//   - users: every user with access who holds an action on the Worker (an
//     administrator everything, the owner read, operate, message and the file
//     and app actions), with one entry for each live key of that user (not
//     revoked, not expired) whose scope reaches the Worker: its actions
//     intersected with the user's, and the Worker that holds a bound key;
//   - peers: every other approved Worker whose owner is active and that a
//     rule names, and the Worker that holds a listed bound key. A direct
//     grant is a direct rule (verified source when pinned) while it is valid:
//     known level, not suspended, not expired, the owners it was made for,
//     and the authority behind it. A nomination is a control rule at level
//     control (verified source for a bound one) on each of its targets while
//     the owner of the nominated Worker has access and is an administrator or
//     owns this Worker; it carries the flags of this Worker's acceptance row
//     for that Worker that count for it (a flag stored before v0.26.0 only
//     for a bound one). The Worker lists itself for a nomination by name that
//     reaches it (a migrated v0.8 grant).
//
// It returns an error when in.WorkerID is not one of in.Workers.
func BuildAccessMap(in AccessInputs) (policymap.Map, error) {
	b := accessBuild{in: in, workers: map[string]AccessWorker{}, users: map[string]AccessUser{}, rules: map[string][]policymap.Rule{}, listed: map[string]bool{}}
	for _, w := range in.Workers {
		b.workers[w.ID] = w
	}
	for _, u := range in.Users {
		b.users[u.ID] = u
	}
	recv, ok := b.workers[in.WorkerID]
	if !ok {
		return policymap.Map{}, errNotApproved
	}
	b.recv = recv
	m := policymap.Map{
		Serial: in.Revision, WorkerID: recv.ID, IssuedAt: in.Now.UnixMilli(),
		Self:  policymap.Self{PreviewOnly: in.PreviewOnly, WorkerActions: []ops.Action{}},
		Peers: []policymap.Peer{}, Users: []policymap.User{},
	}
	if b.hasAccess(recv.OwnerID) {
		m.Self.WorkerActions = canonical(workerActions)
	}
	m.Users = b.userEntries()
	b.grantRules()
	b.nominationRules()
	ids := make([]string, 0, len(b.listed))
	for id := range b.listed {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		w := b.workers[id]
		rules := b.rules[id]
		if rules == nil {
			rules = []policymap.Rule{}
		}
		m.Peers = append(m.Peers, policymap.Peer{WorkerID: w.ID, WorkerPub: identity.B64(slices.Clone(w.Pub)), Name: w.Name,
			OwnerID: w.OwnerID, SignsCalls: w.SignsCalls, Rules: rules})
	}
	return m, nil
}

// accessBuild is one run of [BuildAccessMap].
type accessBuild struct {
	in      AccessInputs
	recv    AccessWorker
	workers map[string]AccessWorker
	users   map[string]AccessUser
	// rules are the rules of each peer; listed are the Workers in peers.
	rules  map[string][]policymap.Rule
	listed map[string]bool
}

func (b *accessBuild) user(id string) (UserState, bool) {
	u, ok := b.users[id]
	return u.State, ok
}

func (b *accessBuild) hasAccess(id string) bool {
	u, ok := b.user(id)
	return ok && u.hasAccess()
}

// addRule adds r to the rules of the peer workerID, once: a stored list that
// names the same session twice (control_set_accept) gives one rule.
func (b *accessBuild) addRule(workerID string, r policymap.Rule) {
	b.listed[workerID] = true
	if slices.ContainsFunc(b.rules[workerID], func(o policymap.Rule) bool { return sameRule(o, r) }) {
		return
	}
	b.rules[workerID] = append(b.rules[workerID], r)
}

func sameRule(a, b policymap.Rule) bool {
	return a.SourceSession == b.SourceSession && a.TargetSession == b.TargetSession && a.Kind == b.Kind &&
		a.VerifiedSource == b.VerifiedSource && a.Level == b.Level && slices.Equal(a.Flags, b.Flags)
}

// userEntries are the users with an action on the Worker and their live keys
// that reach it, in id order.
func (b *accessBuild) userEntries() []policymap.User {
	keys := map[string][]AccessKey{}
	for _, k := range b.in.Keys {
		keys[k.OwnerID] = append(keys[k.OwnerID], k)
	}
	out := []policymap.User{}
	for _, u := range b.in.Users {
		if !u.State.hasAccess() {
			continue
		}
		var base []ops.Action
		switch {
		case u.State.Role == RoleAdmin:
			base = allActions
		case u.State.Role == RoleUser && u.ID == b.recv.OwnerID:
			base = ownerActions
		default:
			continue
		}
		e := policymap.User{UserID: u.ID, Name: u.Name, Actions: canonical(base), Keys: []policymap.Key{}}
		for _, k := range keys[u.ID] {
			if !b.keyLive(k) || !b.keyReaches(k) {
				continue
			}
			acts := canonical(intersect(base, k.Actions))
			if len(acts) == 0 {
				continue
			}
			if k.BoundWorkerID != "" {
				if _, ok := b.workers[k.BoundWorkerID]; !ok {
					continue // its Worker cannot call: it is not approved
				}
				if k.BoundWorkerID != b.recv.ID {
					b.listed[k.BoundWorkerID] = true
				}
			}
			e.Keys = append(e.Keys, policymap.Key{KeyID: k.ID, Name: k.Name, Actions: acts, WorkerID: k.BoundWorkerID})
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(x, y policymap.User) int { return strings.Compare(x.UserID, y.UserID) })
	return out
}

// keyLive reports whether k authenticates at Now: not revoked and not
// expired (the owner's access is the user entry's).
func (b *accessBuild) keyLive(k AccessKey) bool {
	return !k.Revoked && (k.ExpiresAt == nil || b.in.Now.Before(*k.ExpiresAt))
}

// keyReaches reports whether the scope of k covers the Worker or one of its
// sessions: everything, the Worker's owner, the Worker, or a session of it.
func (b *accessBuild) keyReaches(k AccessKey) bool {
	for _, r := range k.Scope {
		switch r.Kind {
		case ops.KeyResourceEverything:
			return true
		case ops.KeyResourceUser:
			if r.UserID != "" && r.UserID == b.recv.OwnerID {
				return true
			}
		case ops.KeyResourceWorker:
			if r.WorkerID == b.recv.ID {
				return true
			}
		case ops.KeyResourceSession:
			if r.WorkerID == b.recv.ID && r.SessionName != "" {
				return true
			}
		}
	}
	return false
}

// grantRules adds a direct rule for every valid grant on the Worker to each
// Worker its source covers.
func (b *accessBuild) grantRules() {
	for _, g := range b.in.Grants {
		if g.TargetWorkerID != b.recv.ID || !b.grantStands(g.DirectGrant) {
			continue
		}
		r := policymap.Rule{SourceSession: g.SourceSession, TargetSession: g.TargetSession, Kind: policymap.KindDirect,
			VerifiedSource: g.Pinned, Level: ruleLevel(g.Level), Flags: grantFlags(g.DirectGrant)}
		if g.AnySource {
			r.SourceSession, r.VerifiedSource = "", false
			for _, w := range b.in.Workers {
				if b.sourceUsable(g.DirectGrant, w) {
					b.addRule(w.ID, r)
				}
			}
			continue
		}
		if w, ok := b.workers[g.SourceWorkerID]; ok && b.sourceUsable(g.DirectGrant, w) {
			b.addRule(w.ID, r)
			if g.Pipe && g.SourceSession != "" && !g.Pinned && g.Level == LevelControl {
				// A grant with the pipe box (v0.34.0) also gets a control
				// rule, without flags: a Worker of v0.31 to v0.33 accepts
				// pipe_send only in the class of a control rule (K4). Never
				// for a grant tied to a terminal.
				b.addRule(w.ID, policymap.Rule{SourceSession: g.SourceSession, TargetSession: g.TargetSession,
					Kind: policymap.KindControl, Level: policymap.LevelControl, Flags: []ops.RuleFlag{}})
			}
		}
	}
}

// grantStands reports the part of the validity of g that does not depend on
// the calling Worker (directUsable, directFor): a known level, not suspended,
// not expired, this Worker's owner the one of decision time, and the
// authority behind it.
func (b *accessBuild) grantStands(g DirectGrant) bool {
	if LevelActions(g.Level) == nil || g.Suspended || g.ExpiresAt != nil && !b.in.Now.Before(*g.ExpiresAt) {
		return false
	}
	if b.recv.OwnerID == "" || g.TargetOwnerID != b.recv.OwnerID {
		return false
	}
	switch g.Authority {
	case AuthorityOwner:
		return !g.AnySource && g.SourceOwnerID == g.TargetOwnerID
	case AuthorityAdmin:
		u, ok := b.user(g.GrantedBy)
		return ok && u.Active && u.Role == RoleAdmin
	}
	return false
}

// sourceUsable reports whether g counts for a calling session of the Worker
// w: another Worker, whose owner is active and, unless g is for everyone, the
// one g was made for.
func (b *accessBuild) sourceUsable(g DirectGrant, w AccessWorker) bool {
	if w.ID == b.recv.ID {
		return false
	}
	if u, ok := b.user(w.OwnerID); !ok || !u.Active {
		return false
	}
	return g.AnySource || g.SourceOwnerID != "" && g.SourceOwnerID == w.OwnerID
}

// nominationRules adds a control rule for every target on the Worker of every
// nomination that reaches it.
func (b *accessBuild) nominationRules() {
	accepts := map[string]FileAcceptance{}
	for _, a := range b.in.Acceptances {
		if a.TargetWorkerID == b.recv.ID {
			accepts[a.SourceWorkerID] = a.FileAcceptance
		}
	}
	for _, n := range b.in.Nominations {
		w, ok := b.workers[n.WorkerID]
		if !ok || n.Session == "" || n.Bound && w.ID == b.recv.ID || !b.nominationReaches(w) {
			continue
		}
		var flags []ops.RuleFlag
		if a, ok := accepts[w.ID]; ok && w.ID != b.recv.ID {
			pull, push, apps := a.flags(n.Bound)
			flags = ruleFlags(false, pull, push, apps)
		}
		for _, t := range n.Targets {
			if t.WorkerID != b.recv.ID {
				continue
			}
			target := ""
			switch t.Kind {
			case ops.KeyResourceWorker:
			case ops.KeyResourceSession:
				if t.SessionName == "" {
					continue
				}
				target = t.SessionName
			default:
				continue
			}
			b.addRule(w.ID, policymap.Rule{SourceSession: n.Session, TargetSession: target, Kind: policymap.KindControl,
				VerifiedSource: n.Bound, Level: policymap.LevelControl, Flags: slices.Clone(flags)})
		}
	}
}

// nominationReaches reports whether a nomination of a session of w gives
// anything on this Worker: the owner of w has access and is an administrator
// or owns this Worker (the owner's base permission ∩ GrantActions).
func (b *accessBuild) nominationReaches(w AccessWorker) bool {
	u, ok := b.user(w.OwnerID)
	if !ok || !u.hasAccess() {
		return false
	}
	return u.Role == RoleAdmin || u.Role == RoleUser && w.OwnerID == b.recv.OwnerID
}

// ruleLevel is the map level of a direct-grant level.
func ruleLevel(level int) policymap.Level {
	switch level {
	case LevelView:
		return policymap.LevelView
	case LevelMessage:
		return policymap.LevelMessage
	}
	return policymap.LevelControl
}

func grantFlags(g DirectGrant) []ops.RuleFlag {
	return ruleFlags(g.CommandShell, g.FilesPull, g.FilesPush, g.AppsInstall)
}

func ruleFlags(shell, pull, push, apps bool) []ops.RuleFlag {
	out := []ops.RuleFlag{}
	for _, f := range []struct {
		on   bool
		flag ops.RuleFlag
	}{{shell, ops.FlagCommandShell}, {pull, ops.FlagFilesPull}, {push, ops.FlagFilesPush}, {apps, ops.FlagAppsInstall}} {
		if f.on {
			out = append(out, f.flag)
		}
	}
	return out
}
