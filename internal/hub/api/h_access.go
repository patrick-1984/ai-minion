package api

// The access matrix: a read-only view of who reaches what. On a Hub that runs
// on the one access model (v0.34.0) every route is a grant; a Hub that still
// runs on the old rules also shows master sessions and the Workers that
// accept them. Nothing decides from it. It applies the owner rule and the
// target's sharing, and names the first layer that blocks a pair; the
// explainer names every one.

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// AccessWorker is what the matrix knows of one Worker.
type AccessWorker struct {
	ID, Name, Owner, OwnerID string
	// OwnerAdmin: the owner is an active administrator. OwnerActive: the
	// owner is an active account with a role; the Hub refuses every call of
	// a Worker whose owner is not.
	OwnerAdmin, OwnerActive bool
	Pending                 bool
	Online                  bool
	// AgentOnly: the connected Worker announces send_text.agent_only, which
	// a Message level needs to deliver its prompt.
	AgentOnly bool
	// Sessions are the live session names the Hub lists for the Worker.
	Sessions []string
}

// AccessFacts is one reading of the durable tables plus the live sessions.
type AccessFacts struct {
	Workers []AccessWorker
	Masters []store.MasterRow
	Bound   []store.BoundMasterRow
	Accepts []store.AcceptRow
	Control map[string]store.WorkerControlRow
	Shares  map[string]ops.ShareDecl
	// Pending are the dispatched, unsettled share restrictions: a session one
	// of them excludes is not shared (store requireMasterShare).
	Pending []store.PendingShare
	// Grants are the direct session grants (every row, also suspended and
	// expired ones); Admins the ids of the active administrators.
	Grants []store.SessionGrantRow
	Admins map[string]bool
	// Attached tells, per (Worker, session) of a session-bound master,
	// whether its terminal holds a lease for the nominated incarnation now.
	// A missing entry is "not attached": the broker would refuse.
	Attached map[[2]string]bool
	// Leases tells, per (Worker, session, incarnation), whether the terminal
	// incarnation is a live, eligible candidate of its Worker's master lane
	// now: the lane then holds a lease for it as soon as a verified grant
	// (source_incarnation) names it. A missing entry is "no lease": the
	// master broker refuses every call of that incarnation.
	Leases map[[3]string]bool
	// Now (Unix milliseconds) decides expiry; 0 means the current time.
	Now int64
	// Converted and OldRules are the state of the access model (v0.34.0).
	Converted bool
	OldRules  string
	// Withdrawn are the converted grants on the withdrawal list: a Hub on the
	// old rules skips the master reach they cover, and so does the matrix.
	Withdrawn store.ConvertWithdrawn
}

// AccessLive is the part of the facts that is not in the store, by Worker id
// (Attached: by Worker id and session name; Leases: by Worker id, session
// name and incarnation id).
type AccessLive struct {
	Online    map[string]bool
	AgentOnly map[string]bool
	Sessions  map[string][]string
	Attached  map[[2]string]bool
	Leases    map[[3]string]bool
}

// AccessFactsFrom joins one store snapshot with the live state.
func AccessFactsFrom(s store.AccessSnapshot, live AccessLive) AccessFacts {
	f := AccessFacts{Masters: s.Masters, Bound: s.Bound, Accepts: s.Accepts, Control: s.Control, Shares: s.Shares,
		Pending: s.Pending, Grants: s.Grants, Admins: map[string]bool{}, Attached: live.Attached, Leases: live.Leases,
		Converted: s.Converted, OldRules: s.OldRules, Withdrawn: s.Withdrawn}
	for id, u := range s.Users {
		if u.Admin {
			f.Admins[id] = true
		}
	}
	for _, w := range s.Workers {
		u := s.Users[w.OwnerID]
		f.Workers = append(f.Workers, AccessWorker{ID: w.ID, Name: w.Name, Owner: u.Username, OwnerID: w.OwnerID,
			OwnerAdmin: u.Admin, OwnerActive: u.Active, Pending: w.Pending, Online: live.Online[w.ID],
			AgentOnly: live.AgentOnly[w.ID], Sessions: live.Sessions[w.ID]})
	}
	return f
}

// RegisterAccessMatrix registers access_matrix. It is decided on the caller's
// own user resource (every signed-in user may ask); the result is limited to
// the Workers the caller owns unless the caller is an administrator.
func RegisterAccessMatrix(r *Registry, facts func(context.Context) (AccessFacts, error),
	isAdmin func(ctx context.Context, userID string) (bool, error)) error {
	if facts == nil || isAdmin == nil {
		return errors.New("api: the access matrix needs its facts")
	}
	return HandleTyped(r, ops.OpAccessMatrix, func(ctx context.Context, c *Call, a ops.AccessMatrixArgs) (ops.AccessMatrixResult, error) {
		if err := requireHubWideScope(c.Principal); err != nil {
			return ops.AccessMatrixResult{}, err
		}
		f, err := facts(ctx)
		if err != nil {
			return ops.AccessMatrixResult{}, err
		}
		user := c.Principal.UserID
		if c.Principal.Kind == authz.KindWorker {
			user = ""
		}
		all := false
		if user != "" {
			if all, err = isAdmin(ctx, user); err != nil {
				return ops.AccessMatrixResult{}, err
			}
		}
		res := AccessMatrix(f, user, all, a.WorkerID)
		res.AsOf = ops.Timestamp(time.Now())
		return res, nil
	}, WithResource(func(p authz.Principal, _ any) (authz.Resource, error) {
		// The optional worker_id is a filter, not the resource: the result is
		// limited per Worker below.
		if p.UserID == "" {
			return nil, NewError(proto.CodeForbidden, "not allowed")
		}
		return authz.UserResource{ID: p.UserID}, nil
	}))
}

// RegisterAccessExplain registers access_explain with the accepted action and
// the visibility rule of access_matrix.
func RegisterAccessExplain(r *Registry, facts func(context.Context) (AccessFacts, error),
	isAdmin func(ctx context.Context, userID string) (bool, error)) error {
	if facts == nil || isAdmin == nil {
		return errors.New("api: the access explainer needs its facts")
	}
	return HandleTyped(r, ops.OpAccessExplain, func(ctx context.Context, c *Call, a ops.AccessExplainArgs) (ops.AccessExplainResult, error) {
		var none ops.AccessExplainResult
		if err := requireHubWideScope(c.Principal); err != nil {
			return none, err
		}
		if a.SourceWorkerID == "" || a.SourceSession == "" || a.TargetWorkerID == "" {
			return none, NewError(proto.CodeInvalidArgument, "the source needs a Worker and a session, the target a Worker")
		}
		f, err := facts(ctx)
		if err != nil {
			return none, err
		}
		user := c.Principal.UserID
		if c.Principal.Kind == authz.KindWorker {
			user = ""
		}
		all := false
		if user != "" {
			if all, err = isAdmin(ctx, user); err != nil {
				return none, err
			}
		}
		res, ok := AccessExplain(f, user, all, a)
		if !ok {
			return none, NewError(proto.CodeNotFound, "no such pair")
		}
		return res, nil
	}, WithResource(func(p authz.Principal, _ any) (authz.Resource, error) {
		if p.UserID == "" {
			return nil, NewError(proto.CodeForbidden, "not allowed")
		}
		return authz.UserResource{ID: p.UserID}, nil
	}))
}

type accessMaster struct {
	worker, session, proof string
	// owner is the owner a session-bound nomination was decided under.
	owner string
	limit func(worker, session string) bool
}

// accessEval is one set of facts prepared for the matrix and the explainer.
// Both ask pair, so they cannot disagree.
type accessEval struct {
	f       AccessFacts
	now     int64
	workers map[string]AccessWorker
	accepts map[[2]string]store.AcceptRow
	masters map[[2]string]accessMaster
	grants  map[[2]string][]store.SessionGrantRow
	// wide are the grants for every shared session of a source Worker, by
	// that Worker; every the grants for everyone.
	wide  map[string][]store.SessionGrantRow
	every []store.SessionGrantRow
}

// accessVerdict is what one grant or one master reach gives for one pair.
type accessVerdict struct {
	Covered  bool
	Via      string // "master" or the grant id
	Granted  string
	InEffect string
	Blocked  string // the first failing layer, in the matrix order
	// The layers one by one ("" = passes), for the explainer.
	Authority, Time, Sharing, Pending, Offline string
	// SharingWorker and PendingWorker name the Worker a failing layer is on.
	SharingWorker, PendingWorker string
	// Limited: a Message level that works as View, because the target Worker
	// cannot deliver a prompt to an agent pane only.
	Limited bool
	// Proof is how the route that gives this verdict knows the source
	// session: Verified for a session-bound master and for a grant bound to
	// one terminal incarnation (both served by the master broker), Claimed
	// for a name-only master and a grant by name.
	Proof string
	// grant is the row behind a grant verdict.
	grant *store.SessionGrantRow
	// Expired is set beside a suspension when the grant has expired too.
	Expired bool
}

// blockers are every layer that blocks the verdict, in the matrix order.
func (v accessVerdict) blockers() []string {
	var out []string
	for _, b := range []string{v.Time, v.Authority, v.Pending, v.Sharing, v.Offline} {
		if b != "" {
			out = append(out, b)
		}
	}
	if v.Expired {
		out = append(out, ops.AccessBlockedExpired)
	}
	return out
}

// authorized is the level the Hub's decision (authz) gives, before the layers
// of the Workers.
func (v accessVerdict) authorized() string {
	if !v.Covered || v.Authority != "" || v.Time != "" {
		return ""
	}
	return v.Granted
}

func newAccessEval(f AccessFacts) *accessEval {
	e := &accessEval{f: f, now: f.Now, workers: map[string]AccessWorker{}, accepts: map[[2]string]store.AcceptRow{},
		masters: map[[2]string]accessMaster{}, grants: map[[2]string][]store.SessionGrantRow{},
		wide: map[string][]store.SessionGrantRow{}}
	if e.now == 0 {
		e.now = time.Now().UnixMilli()
	}
	for _, w := range f.Workers {
		e.workers[w.ID] = w
	}
	// An explicit acceptance row wins over accept_all, also when it names no
	// session at all.
	for _, a := range f.Accepts {
		e.accepts[[2]string{a.SourceWorkerID, a.TargetWorkerID}] = a
	}
	// Master sessions: session-bound nominations (verified) and name-only
	// rows (claimed). A bound row replaces the name-only row of its name.
	for _, b := range f.Bound {
		if b.Active {
			e.masters[[2]string{b.WorkerID, b.SessionName}] = accessMaster{b.WorkerID, b.SessionName, ops.AccessProofVerified, b.OwnerID, legacyLimit(b.LegacyTargetsJSON)}
		}
	}
	for _, m := range f.Masters {
		if _, ok := e.masters[[2]string{m.WorkerID, m.SessionName}]; !ok {
			e.masters[[2]string{m.WorkerID, m.SessionName}] = accessMaster{m.WorkerID, m.SessionName, ops.AccessProofClaimed, "", legacyLimit(m.LegacyTargetsJSON)}
		}
	}
	// Direct grants by name (the call path of the Worker's socket) and the
	// ones bound to one incarnation of the source (the master broker, while
	// that incarnation holds a lease).
	for _, g := range f.Grants {
		switch {
		case g.SourceWorkerID == g.TargetWorkerID:
		case g.Scope() == store.GrantSourceEveryone:
			e.every = append(e.every, g)
		case g.Scope() == store.GrantSourceWorker:
			e.wide[g.SourceWorkerID] = append(e.wide[g.SourceWorkerID], g)
		default:
			k := [2]string{g.SourceWorkerID, g.SourceSession}
			e.grants[k] = append(e.grants[k], g)
		}
	}
	return e
}

// shared tells whether the stored share rule of worker includes session and
// no pending restriction excludes it.
func (e *accessEval) shared(worker, session string) bool {
	d, ok := e.f.Shares[worker]
	if !ok || !d.Rule.Includes(session) {
		return false
	}
	for _, p := range e.f.Pending {
		if p.WorkerID == worker && !p.Rule.Includes(session) {
			return false
		}
	}
	return true
}

func (e *accessEval) accepted(source, target, session string) bool {
	if a, ok := e.accepts[[2]string{source, target}]; ok {
		return a.Sessions == nil || slices.Contains(a.Sessions, session)
	}
	return e.f.Control[target].AcceptAll
}

// proof tells how the Hub knows a source session when no route covers a
// pair: by its master nomination, else by name.
func (e *accessEval) proof(worker, session string) string {
	if m, ok := e.masters[[2]string{worker, session}]; ok {
		return m.proof
	}
	return ops.AccessProofClaimed
}

func accessGrantLevel(level int) string {
	switch level {
	case 1:
		return ops.AccessLevelView
	case 2:
		return ops.AccessLevelMessage
	case 3:
		return ops.AccessLevelControl
	}
	return ""
}

func accessRank(level string) int {
	switch level {
	case ops.AccessLevelControl:
		return 3
	case ops.AccessLevelMessage:
		return 2
	case ops.AccessLevelView:
		return 1
	}
	return 0
}

// workerLayers fills the layers both kinds of reach share.
func (e *accessEval) workerLayers(v *accessVerdict, src, t AccessWorker, session, name string, sourceShare bool) {
	switch {
	case src.Pending:
		v.Pending, v.PendingWorker = ops.AccessBlockedWorkerPending, src.ID
	case t.Pending:
		v.Pending, v.PendingWorker = ops.AccessBlockedWorkerPending, t.ID
	}
	switch {
	case !e.shared(t.ID, name):
		v.Sharing, v.SharingWorker = ops.AccessBlockedNotShared, t.ID
	case sourceShare && !e.shared(src.ID, session):
		v.Sharing, v.SharingWorker = ops.AccessBlockedNotShared, src.ID
	}
	if !t.Online || !src.Online {
		v.Offline = ops.AccessBlockedWorkerOffline
	}
	v.Limited = v.Granted == ops.AccessLevelMessage && !t.AgentOnly
}

// settle names the first failing layer in the matrix order.
func (v *accessVerdict) settle(order ...string) {
	v.Covered = true
	for _, b := range order {
		if b != "" {
			v.Blocked = b
			return
		}
	}
	v.InEffect = v.Granted
	if v.Limited {
		v.InEffect = ops.AccessLevelView
	}
}

// masterVerdict judges master reach as the call path does. A name-only master
// is decided by authz on its computed targets: the owner of the source Worker
// must be an active account and an administrator or the owner of the target.
// A session-bound master is served by the master catalog (list, snapshot and
// a prompt to an agent pane: the Message level) and only while its terminal
// holds a lease for the nominated incarnation.
func (e *accessEval) masterVerdict(m accessMaster, src, t AccessWorker, name string) accessVerdict {
	v := accessVerdict{Via: ops.AccessViaMaster, Granted: ops.AccessLevelControl, Proof: m.proof}
	verified := m.proof == ops.AccessProofVerified
	if verified {
		v.Granted = ops.AccessLevelMessage
	}
	switch {
	case !src.OwnerActive:
		v.Authority = ops.AccessBlockedOwnerInactive
	case !src.OwnerAdmin && src.OwnerID != t.OwnerID:
		v.Authority = ops.AccessBlockedOwnerRule
	case verified && m.owner != src.OwnerID:
		v.Authority = ops.AccessBlockedAuthority
	case verified && !e.f.Attached[[2]string{src.ID, m.session}]:
		v.Authority = ops.AccessBlockedMasterNotAttached
	}
	e.workerLayers(&v, src, t, m.session, name, verified)
	v.settle(v.Authority, v.Pending, v.Sharing, v.Offline)
	return v
}

// grantVerdict judges a direct grant as authz does (directUsable and
// directFor): the owner of the source Worker is an active account, both
// Workers still have the owners of decision time, and the authority stands.
// A grant by name is used on the Worker's socket (Claimed). A grant bound to
// one incarnation (Verified) is used by the master broker only, while that
// incarnation holds a lease (its source session is then shared), and within
// the master catalog: list, snapshot and a prompt to an agent pane, so at
// most Message.
func (e *accessEval) grantVerdict(g store.SessionGrantRow, src, t AccessWorker, name string) accessVerdict {
	v := accessVerdict{Via: g.ID, Granted: accessGrantLevel(g.Level), Proof: ops.AccessProofClaimed, grant: &g}
	verified := g.SourceIncarnation != ""
	if verified {
		v.Proof = ops.AccessProofVerified
		if accessRank(v.Granted) > accessRank(ops.AccessLevelMessage) {
			v.Granted = ops.AccessLevelMessage
		}
	}
	expired := g.ExpiresAt != nil && *g.ExpiresAt <= e.now
	switch {
	case g.SuspendedAt != nil:
		v.Time = ops.AccessBlockedSuspended
		// Approving it would not be enough: it has expired as well.
		v.Expired = expired
	case expired:
		v.Time = ops.AccessBlockedExpired
	}
	switch {
	case verified && !e.f.Leases[[3]string{src.ID, g.SourceSession, g.SourceIncarnation}]:
		v.Authority = ops.AccessBlockedSourceIncarnation
	case !src.OwnerActive:
		v.Authority = ops.AccessBlockedOwnerInactive
	case g.Scope() == store.GrantSourceEveryone && (v.Granted == "" || t.OwnerID == "" || g.TargetOwnerID != t.OwnerID ||
		g.Authority != store.GrantAuthorityAdmin):
		// Everyone pins no source owner; it stands on an administrator.
		v.Authority = ops.AccessBlockedAuthority
	case g.Scope() != store.GrantSourceEveryone && (v.Granted == "" || g.SourceOwnerID == "" || t.OwnerID == "" ||
		g.SourceOwnerID != src.OwnerID || g.TargetOwnerID != t.OwnerID):
		v.Authority = ops.AccessBlockedAuthority
	case g.Authority == store.GrantAuthorityAdmin:
		if !e.f.Admins[g.GrantedBy] {
			v.Authority = ops.AccessBlockedAuthority
		}
	case g.Authority != store.GrantAuthorityOwner || g.SourceOwnerID != g.TargetOwnerID:
		v.Authority = ops.AccessBlockedAuthority
	}
	e.workerLayers(&v, src, t, g.SourceSession, name, verified)
	v.settle(v.Time, v.Authority, v.Pending, v.Sharing, v.Offline)
	return v
}

// commandShell reports whether the verdict comes from a direct grant by name
// that marks its target as a command shell of the source (A116). A grant
// bound to an incarnation never types into a shell (the master catalog).
func (v accessVerdict) commandShell() bool {
	return v.grant != nil && v.grant.CommandShell && v.grant.SourceIncarnation == "" && v.grant.Level == authz.LevelControl
}

// pair is the one evaluator: the best reach session on src has to the live
// session name on t. A master reach and a grant may both cover the pair; the
// higher level in effect wins, then the higher level the Hub would authorize
// and, on a tie, the master.
func (e *accessEval) pair(src AccessWorker, session string, t AccessWorker, name string) accessVerdict {
	var best accessVerdict
	// Never the same Worker: its sessions reach each other anyway.
	if src.ID == t.ID || !slices.Contains(t.Sessions, name) {
		return best
	}
	better := func(v accessVerdict) bool {
		if !best.Covered {
			return true
		}
		if d := accessRank(v.InEffect) - accessRank(best.InEffect); d != 0 {
			return d > 0
		}
		return accessRank(v.authorized()) > accessRank(best.authorized())
	}
	if m, ok := e.masters[[2]string{src.ID, session}]; ok && e.accepted(src.ID, t.ID, name) && m.limit(t.ID, name) &&
		!e.masterWithdrawn(src.ID, session, t.ID, name) {
		best = e.masterVerdict(m, src, t, name)
	}
	for _, g := range e.sourceGrants(src.ID, session) {
		if g.TargetWorkerID != t.ID || g.TargetSession != "" && g.TargetSession != name {
			continue
		}
		if v := e.grantVerdict(g, src, t, name); better(v) {
			best = v
		}
	}
	return best
}

// masterWithdrawn reports whether the master reach of session on source to
// name on target is skipped as dispatch skips it on a Hub that runs on the
// old rules after a restore (store skipWithdrawnTargets): a withdrawn
// converted pair covers the target the acceptance gives (the whole Worker,
// or the named session).
func (e *accessEval) masterWithdrawn(source, session, target, name string) bool {
	if len(e.f.Withdrawn.IDs) == 0 && len(e.f.Withdrawn.Pairs) == 0 {
		return false
	}
	t := name
	if a, ok := e.accepts[[2]string{source, target}]; !ok || a.Sessions == nil {
		t = "" // a whole-Worker acceptance, or all Workers
	}
	return e.f.Withdrawn.Covers(source, session, "", target, t)
}

// sourceGrants are the grants whose source selector covers session on worker,
// as dispatch reads them: by name, by its Worker or everyone (a Worker-wide
// or everyone grant only while the session is shared).
func (e *accessEval) sourceGrants(worker, session string) []store.SessionGrantRow {
	out := e.grants[[2]string{worker, session}]
	// A Worker-wide or everyone grant counts for a session its Worker lists
	// now and shares (the share rule alone does not prove that it exists).
	if len(e.wide[worker]) == 0 && len(e.every) == 0 || !e.shared(worker, session) ||
		!slices.Contains(e.workers[worker].Sessions, session) {
		return out
	}
	out = append(slices.Clone(out), e.wide[worker]...)
	for _, g := range e.every {
		if g.TargetWorkerID != worker {
			out = append(out, g)
		}
	}
	return out
}

// grantsProof is the proof of a source that only holds grants: Verified when
// every one of them is bound to an incarnation.
func (e *accessEval) grantsProof(worker, session string) string {
	gs := e.sourceGrants(worker, session)
	for _, g := range gs {
		if g.SourceIncarnation == "" {
			return ops.AccessProofClaimed
		}
	}
	if len(gs) == 0 {
		return ops.AccessProofClaimed
	}
	return ops.AccessProofVerified
}

func accessMask(owner string) string { return "a session of " + owner }

// publicOldRules is why the Hub runs on the old rules, without the details
// after the first ": " (the differences a failed check found).
func publicOldRules(reason string) string {
	if i := strings.Index(reason, ": "); i > 0 {
		return reason[:i] + " (an administrator sees why in the Hub log)"
	}
	return reason
}

// AccessMatrix computes the matrix from one set of facts for a viewer: all
// sees every pair, otherwise only the pairs with a Worker owned by viewer at
// either end; a session of another owner is then shown without its name.
// only, when set, keeps the pairs with that Worker at either end.
func AccessMatrix(f AccessFacts, viewer string, all bool, only string) ops.AccessMatrixResult {
	res := ops.AccessMatrixResult{Sources: []ops.AccessSource{}, Targets: []ops.AccessTarget{}, Cells: []ops.AccessCell{},
		Converted: f.Converted, OldRules: f.OldRules, Workers: []ops.AccessWorkerFacts{}}
	if !all {
		// The details of a failed conversion name Workers and sessions of
		// every owner: only an administrator reads them.
		res.OldRules = publicOldRules(f.OldRules)
	}
	e := newAccessEval(f)
	own := func(w AccessWorker) bool { return all || viewer != "" && w.OwnerID == viewer }
	res.Workers = accessWorkers(e, own, only)

	// Sources: every master session, every session that holds a grant by
	// name, and every shared session a grant from its whole Worker or from
	// everyone covers now.
	type source struct {
		worker, session string
		master          bool
		// wide is a source only through a grant of its Worker or of
		// everyone: a row only where it covers a target.
		wide bool
	}
	var sources []source
	seen := map[[2]string]bool{}
	for k := range e.masters {
		sources, seen[k] = append(sources, source{k[0], k[1], true, false}), true
	}
	for k := range e.grants {
		if !seen[k] {
			sources, seen[k] = append(sources, source{k[0], k[1], false, false}), true
		}
	}
	for _, w := range f.Workers {
		if len(e.wide[w.ID]) == 0 && len(e.every) == 0 {
			continue
		}
		for _, name := range w.Sessions {
			k := [2]string{w.ID, name}
			if !seen[k] && e.shared(w.ID, name) && len(e.sourceGrants(w.ID, name)) > 0 {
				sources, seen[k] = append(sources, source{w.ID, name, false, true}), true
			}
		}
	}
	sort.Slice(sources, func(i, j int) bool {
		a, b := e.workers[sources[i].worker], e.workers[sources[j].worker]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		return ops.NaturalCompare(sources[i].session, sources[j].session) < 0
	})
	targets := append([]AccessWorker{}, f.Workers...)
	sort.SliceStable(targets, func(i, j int) bool {
		if targets[i].Name != targets[j].Name {
			return targets[i].Name < targets[j].Name
		}
		return targets[i].ID < targets[j].ID
	})

	type found struct {
		worker, session string
		cell            ops.AccessCell
		proof           string
	}
	var covered []found
	used := map[[2]string]bool{}
	for _, s := range sources {
		src, ok := e.workers[s.worker]
		if !ok {
			continue
		}
		var cells []found
		for _, t := range targets {
			if !own(src) && !own(t) || only != "" && only != src.ID && only != t.ID {
				continue
			}
			for _, name := range t.Sessions {
				v := e.pair(src, s.session, t, name)
				if !v.Covered {
					continue
				}
				cells = append(cells, found{t.ID, name, ops.AccessCell{Source: len(res.Sources), Granted: v.Granted,
					InEffect: v.InEffect, Via: v.Via, BlockedBy: v.Blocked, CommandShell: v.commandShell()}, v.Proof})
			}
		}
		// A source that covers nothing is still a row for its owner, unless
		// a filter asked for another Worker.
		if len(cells) == 0 && (s.wide || !own(src) || only != "" && only != src.ID) {
			continue
		}
		// The proof of a row is the weakest proof of the routes its cells
		// use: Verified only when every cell is served by a verified route.
		proof := e.proof(src.ID, s.session)
		if len(cells) == 0 && !s.master {
			proof = e.grantsProof(src.ID, s.session)
		}
		for i, c := range cells {
			if i == 0 || c.proof == ops.AccessProofClaimed {
				proof = c.proof
			}
		}
		row := ops.AccessSource{WorkerID: src.ID, WorkerName: src.Name, Owner: src.Owner,
			Session: s.session, Proof: proof, Master: s.master}
		if !own(src) {
			row.Session, row.Masked = accessMask(src.Owner), true
		}
		res.Sources = append(res.Sources, row)
		for _, c := range cells {
			used[[2]string{c.worker, c.session}] = true
		}
		covered = append(covered, cells...)
	}
	// Targets are the sessions some source covers, grouped by Worker.
	index := map[[2]string]int{}
	for _, t := range targets {
		for _, name := range t.Sessions {
			key := [2]string{t.ID, name}
			if _, dup := index[key]; used[key] && !dup {
				index[key] = len(res.Targets)
				tg := ops.AccessTarget{WorkerID: t.ID, WorkerName: t.Name, Owner: t.Owner, Online: t.Online, Session: name}
				if !own(t) {
					tg.Session, tg.Masked = accessMask(t.Owner), true
				}
				res.Targets = append(res.Targets, tg)
			}
		}
	}
	for _, c := range covered {
		c.cell.Target = index[[2]string{c.worker, c.session}]
		res.Cells = append(res.Cells, c.cell)
	}
	return res
}

// accessWorkers are the Workers the viewer may see, sorted by name, with
// what they share now and the grants that touch them.
func accessWorkers(e *accessEval, own func(AccessWorker) bool, only string) []ops.AccessWorkerFacts {
	in, out := map[string]int{}, map[string]int{}
	for _, g := range e.f.Grants {
		in[g.TargetWorkerID]++
		if g.SourceWorkerID != "" {
			out[g.SourceWorkerID]++
		}
	}
	res := []ops.AccessWorkerFacts{}
	for _, w := range e.f.Workers {
		if !own(w) || only != "" && only != w.ID {
			continue
		}
		n, known := e.sharedNow(w)
		var names []string
		if known {
			for _, name := range w.Sessions {
				if e.shared(w.ID, name) {
					names = append(names, name)
				}
			}
			slices.SortFunc(names, ops.NaturalCompare)
		}
		people := true
		if c, ok := e.f.Control[w.ID]; ok {
			people = c.UserManaged
		}
		res = append(res, ops.AccessWorkerFacts{WorkerID: w.ID, WorkerName: w.Name, Owner: w.Owner, Online: w.Online,
			Pending: w.Pending, Shares: n, SharesKnown: known, Sessions: names, PeopleAndKeys: people, GrantsIn: in[w.ID], GrantsOut: out[w.ID]})
	}
	sort.SliceStable(res, func(i, j int) bool {
		if c := ops.NaturalCompare(res[i].WorkerName, res[j].WorkerName); c != 0 {
			return c < 0
		}
		return res[i].WorkerID < res[j].WorkerID
	})
	return res
}

func accessLevelWord(level string) string {
	switch level {
	case ops.AccessLevelControl:
		return "Control"
	case ops.AccessLevelMessage:
		return "Message"
	case ops.AccessLevelView:
		return "View"
	}
	return "nothing"
}

// The pages a failing layer is changed on (relative URLs of the Hub): the
// grants of the one Access page, its form to add access, and the old Minion
// control page of a Hub that still runs on the old rules.
const (
	accessFixGrants  = "/access#grants"
	accessFixAdd     = "/access#add-access"
	accessFixControl = "/access/control"
)

func accessFixWorker(id string) string { return "/workers/" + url.PathEscape(id) }

// accessAuthority is the authority check of a covered pair: the stable code,
// the sentence and the page where it is changed.
func accessAuthority(e *accessEval, v accessVerdict) (code, text, fix string) {
	master := v.Via == ops.AccessViaMaster
	fix = accessFixGrants
	if master {
		fix = accessFixControl
	}
	switch v.Authority {
	case "":
		switch {
		case master:
			return ops.AccessCodeAuthorityOK, "the owner of the source Worker may reach this Worker", ""
		case v.grant != nil && v.grant.Authority == store.GrantAuthorityAdmin && v.grant.ConvertedFrom == store.GrantConvertedFromMaster &&
			v.grant.GrantedBy == v.grant.SourceOwnerID:
			return ops.AccessCodeAuthorityOK, "imported from Minion control; it stands on the administrator role of the owner of the source Worker", ""
		case v.grant != nil && v.grant.Authority == store.GrantAuthorityAdmin && v.grant.ConvertedFrom == store.GrantConvertedFromMaster:
			return ops.AccessCodeAuthorityOK, "imported from Minion control and approved; it stands on the administrator who approved it", ""
		case v.grant != nil && v.grant.Authority == store.GrantAuthorityAdmin:
			return ops.AccessCodeAuthorityOK, "an active administrator decided this grant", ""
		}
		return ops.AccessCodeAuthorityOK, "both Workers still belong to the owner who decided this grant", ""
	case ops.AccessBlockedOwnerInactive:
		return v.Authority, "the owner of the source Worker is not an active account", ""
	case ops.AccessBlockedOwnerRule:
		return v.Authority, "the owner of the source Worker is neither an administrator nor the owner of the target Worker", fix
	case ops.AccessBlockedMasterNotAttached:
		return v.Authority, "the terminal this master session was nominated on is not attached now", fix
	case ops.AccessBlockedSourceIncarnation:
		return v.Authority, "the grant is tied to one terminal of the source session, which is not running now; tie it to the terminal running now, or revoke it", fix
	}
	if master {
		return v.Authority, "the source Worker changed its owner since this master session was nominated", fix
	}
	if g := v.grant; g != nil && g.Authority == store.GrantAuthorityAdmin && !e.f.Admins[g.GrantedBy] {
		return v.Authority, "the administrator this grant stands on is no longer an active administrator", fix
	}
	return v.Authority, "a Worker changed its owner since this grant was decided", fix
}

// accessServes is what the route of a grant serves, for a person: from its
// level, its boxes and its path (a grant tied to a terminal is served by the
// verified path: list, read and, from Message, prompts to agent panes).
func accessServes(g store.SessionGrantRow) string {
	var parts []string
	switch {
	case g.Tied() && g.Level >= 2:
		parts = append(parts, "list, read and prompts to agent panes")
	case g.Tied():
		parts = append(parts, "list and read")
	case g.Level == 1:
		parts = append(parts, "read")
	case g.Level == 2:
		parts = append(parts, "read and prompts")
	default:
		parts = append(parts, "read, prompts and typing")
	}
	if g.FilesPull {
		parts = append(parts, "receiving files")
	}
	if g.FilesPush && g.Level == 3 {
		parts = append(parts, "sending files")
	}
	if g.AppsInstall && g.Level == 3 {
		parts = append(parts, "installing apps")
	}
	if g.Pipe && !g.Tied() && g.Level == 3 {
		parts = append(parts, "the pipe")
	}
	out := strings.Join(parts, ", ")
	if g.Tied() {
		out += " (the verified path of one terminal)"
	}
	return out
}

// covering are the grants of the source session that cover the target: a
// grant to the whole target Worker, or to the target session (to any session
// of it when the question is about the whole Worker). A Worker-wide or
// everyone grant counts only while the calling session is shared.
func (e *accessEval) covering(src AccessWorker, session string, t AccessWorker, name string) []store.SessionGrantRow {
	var out []store.SessionGrantRow
	for _, g := range e.sourceGrants(src.ID, session) {
		if g.TargetWorkerID == t.ID && (name == "" || g.TargetSession == "" || g.TargetSession == name) {
			out = append(out, g)
		}
	}
	return out
}

// sharedNow is how many live sessions of t its share rule includes; known is
// false while t is offline (its list is not known).
func (e *accessEval) sharedNow(t AccessWorker) (n int, known bool) {
	if !t.Online {
		return 0, false
	}
	for _, name := range t.Sessions {
		if e.shared(t.ID, name) {
			n++
		}
	}
	return n, true
}

// AccessExplain answers one pair from the same evaluator as the matrix. It
// is false when a Worker is unknown or when the viewer may not see both ends
// (they own one end, or neither): the request names the sessions in clear,
// so any answer about a hidden end, a covered pair or a suspended grant
// included, would confirm a name the matrix masks. A session of another
// owner is then answered the same whether it exists or not, whether a grant
// covers it or not, and whether or not it is a master.
//
// The target may be a whole Worker (an empty target session), also one that
// shares no session. Every failing layer is reported (v0.34.0): "no grant"
// and "shares no session" are both named when both hold; authority and time
// are skipped only when no grant covers the pair. Grants lists every grant
// that covers the pair with what it gives by itself.
func AccessExplain(f AccessFacts, viewer string, all bool, a ops.AccessExplainArgs) (ops.AccessExplainResult, bool) {
	e := newAccessEval(f)
	src, ok := e.workers[a.SourceWorkerID]
	t, ok2 := e.workers[a.TargetWorkerID]
	own := func(w AccessWorker) bool { return all || viewer != "" && w.OwnerID == viewer }
	if !ok || !ok2 || !own(src) || !own(t) {
		return ops.AccessExplainResult{}, false
	}
	whole := a.TargetSession == ""
	// The verdict of the pair: for a whole Worker the best over its live
	// sessions.
	var v accessVerdict
	if whole {
		for _, name := range t.Sessions {
			c := e.pair(src, a.SourceSession, t, name)
			if !c.Covered {
				continue
			}
			if !v.Covered || accessRank(c.InEffect) > accessRank(v.InEffect) ||
				accessRank(c.InEffect) == accessRank(v.InEffect) && accessRank(c.authorized()) > accessRank(v.authorized()) {
				v = c
			}
		}
	} else {
		v = e.pair(src, a.SourceSession, t, a.TargetSession)
	}
	covering := e.covering(src, a.SourceSession, t, a.TargetSession)
	if !v.Covered && len(covering) > 0 && src.ID != t.ID {
		// A grant covers the pair but no live session of it: judge the best
		// grant alone, so that its own layers are named.
		for _, g := range covering {
			name := a.TargetSession
			if name == "" {
				name = g.TargetSession
			}
			c := e.grantVerdict(g, src, t, name)
			if !v.Covered || accessRank(c.authorized()) > accessRank(v.authorized()) {
				v = c
			}
		}
		v.InEffect = ""
	}
	_, master := e.masters[[2]string{src.ID, a.SourceSession}]
	// The proof of the route that covers the pair; without one, how the Hub
	// knows the source session.
	proof := e.proof(src.ID, a.SourceSession)
	if v.Covered {
		proof = v.Proof
	}
	res := ops.AccessExplainResult{
		Source: ops.AccessSource{WorkerID: src.ID, WorkerName: src.Name, Owner: src.Owner, Session: a.SourceSession, Proof: proof, Master: master},
		Target: ops.AccessTarget{WorkerID: t.ID, WorkerName: t.Name, Owner: t.Owner, Online: t.Online, Session: a.TargetSession},
		Grants: []ops.AccessGrantReach{},
	}
	res.InEffect, res.Via = v.InEffect, v.Via
	if v.Covered && v.Blocked != "" {
		res.InEffect = ""
	}

	// add appends one check: pass with its code and text, or fail with the
	// failing code, text and fix. Every check is evaluated.
	add := func(id, state, code, text, fix string) {
		c := ops.AccessCheck{ID: id, State: state, Code: code, Text: text}
		if state == ops.AccessCheckFail {
			c.Fix = fix
		}
		res.Checks = append(res.Checks, c)
	}
	pass := func(id, code, text string) { add(id, ops.AccessCheckPass, code, text, "") }
	fail := func(id, code, text, fix string) { add(id, ops.AccessCheckFail, code, text, fix) }

	// Grants for every shared session of the source Worker, or for everyone,
	// that would cover the pair if the calling session were shared.
	wideUnshared := false
	if !e.shared(src.ID, a.SourceSession) {
		for _, g := range append(slices.Clone(e.wide[src.ID]), e.every...) {
			if g.TargetWorkerID == t.ID && g.TargetWorkerID != src.ID && (whole || g.TargetSession == "" || g.TargetSession == a.TargetSession) {
				wideUnshared = true
			}
		}
	}
	switch {
	case wideUnshared:
		fail(ops.AccessCheckCaller, ops.AccessCodeSourceNotShared,
			"the calling session is not shared by its Worker: the grants for every shared session of its Worker, or for everyone, do not count for it", workerFixFor(e, own, src.ID))
	case proof == ops.AccessProofVerified:
		pass(ops.AccessCheckCaller, ops.AccessCodeCallerVerified, "the source session is a kernel-proven terminal (Verified)")
	default:
		pass(ops.AccessCheckCaller, ops.AccessCodeCallerClaimed, "the source session is named by its Worker (Claimed)")
	}
	target := "this session"
	if whole {
		target = t.Name
	}
	switch {
	case v.Covered && v.Via == ops.AccessViaMaster:
		pass(ops.AccessCheckGrant, ops.AccessCodeMaster, "master reach gives "+accessLevelWord(v.Granted)+": the target Worker accepts this master session")
	case v.Covered && len(covering) > 1:
		pass(ops.AccessCheckGrant, ops.AccessCodeGrant, strconv.Itoa(len(covering))+" grants cover "+target+"; grant "+v.Via+" gives "+accessLevelWord(v.Granted))
	case v.Covered:
		pass(ops.AccessCheckGrant, ops.AccessCodeGrant, "grant "+v.Via+" gives "+accessLevelWord(v.Granted))
	case src.ID == t.ID:
		fail(ops.AccessCheckGrant, ops.AccessCodeSameWorker,
			"no grant covers this pair: sessions of one Worker reach each other without a grant", "")
	default:
		text := "no grant covers " + target + " for " + a.SourceSession
		if len(e.sourceGrants(src.ID, a.SourceSession)) == 0 && !master {
			text += " (" + a.SourceSession + " holds no grant at all)"
		}
		fail(ops.AccessCheckGrant, ops.AccessCodeNoGrant, text, accessFixAdd)
	}
	skip := func(id string) {
		add(id, ops.AccessCheckSkip, ops.AccessCodeSkipped, "not evaluated: no grant covers this pair", "")
	}
	if v.Covered {
		code, text, fix := accessAuthority(e, v)
		if v.Authority != "" {
			fail(ops.AccessCheckAuthority, code, text, fix)
		} else {
			pass(ops.AccessCheckAuthority, code, text)
		}
		switch v.Time {
		case ops.AccessBlockedExpired:
			fail(ops.AccessCheckTime, v.Time, "the grant has expired", accessFixGrants)
		case ops.AccessBlockedSuspended:
			text := "the grant is suspended until an administrator approves it again"
			if v.grant != nil && v.grant.SuspendCause == store.SuspendCauseConvertedOwnerRule {
				text = "the grant was imported from Minion control, where it gave nothing (the owner rule); it is suspended until an administrator approves or revokes it"
			}
			if v.Expired {
				text += "; it has also expired, so an approval alone is not enough"
			}
			fail(ops.AccessCheckTime, v.Time, text, accessFixGrants)
		default:
			pass(ops.AccessCheckTime, ops.AccessCodeTimeOK, "not expired and not suspended")
		}
	} else {
		skip(ops.AccessCheckAuthority)
		skip(ops.AccessCheckTime)
	}
	// Sharing: from the stored share rule and the live list; unknown while
	// the target Worker is offline.
	n, known := e.sharedNow(t)
	switch {
	case src.ID == t.ID:
		pass(ops.AccessCheckSharing, ops.AccessCodeShared, "sessions of one Worker reach each other")
	case !known:
		add(ops.AccessCheckSharing, ops.AccessCheckUnknown, ops.AccessCodeShareUnknown, t.Name+" is offline: what it shares is not known", "")
	case whole && n == 0:
		fail(ops.AccessCheckSharing, ops.AccessCodeNoSharedSession, t.Name+" shares no session: a grant would reach nothing", workerFixFor(e, own, t.ID))
	case whole:
		pass(ops.AccessCheckSharing, ops.AccessCodeShared, t.Name+" shares "+strconv.Itoa(n)+" session(s)")
	case !slices.Contains(t.Sessions, a.TargetSession):
		fail(ops.AccessCheckSharing, ops.AccessCodeNoSuchSession, "the target Worker does not list a session of that name now", "")
	case v.Sharing != "" && v.SharingWorker == src.ID:
		fail(ops.AccessCheckSharing, v.Sharing, "the source session is not shared by its Worker", workerFixFor(e, own, src.ID))
	case !e.shared(t.ID, a.TargetSession):
		fail(ops.AccessCheckSharing, ops.AccessBlockedNotShared, "the session is not shared by its Worker", workerFixFor(e, own, t.ID))
	default:
		pass(ops.AccessCheckSharing, ops.AccessCodeShared, "the target Worker shares the session")
	}
	switch {
	case src.Pending || t.Pending:
		id := t.ID
		if src.Pending {
			id = src.ID
		}
		text := "a Worker is waiting for approval"
		if !src.Online || !t.Online {
			text += ", and a Worker is offline"
		}
		fail(ops.AccessCheckWorkers, ops.AccessBlockedWorkerPending, text, workerFixFor(e, own, id))
	case !src.Online || !t.Online:
		fail(ops.AccessCheckWorkers, ops.AccessBlockedWorkerOffline, "a Worker is offline", "")
	case v.Covered && v.Limited:
		pass(ops.AccessCheckWorkers, ops.AccessCodeMessageAsView,
			"both Workers are approved and connected; the target Worker cannot take a prompt for agent panes only, so Message works as View until it is updated")
	default:
		pass(ops.AccessCheckWorkers, ops.AccessCodeWorkersOK, "both Workers are approved and connected")
	}
	people := e.f.Control[t.ID]
	if _, has := e.f.Control[t.ID]; !has || people.UserManaged {
		add(ops.AccessCheckPeople, ops.AccessCheckInfo, ops.AccessCodePeopleOn, "People and API keys is on for "+t.Name+
			". That is about persons in the browser or with an API key, not about "+a.SourceSession+".", "")
	} else {
		add(ops.AccessCheckPeople, ops.AccessCheckInfo, ops.AccessCodePeopleOff, "People and API keys is off for "+t.Name+
			". That keeps persons and API keys out of its sessions; it is not about "+a.SourceSession+".", "")
	}
	res.Checks = append(res.Checks, ops.AccessCheck{ID: ops.AccessCheckPreviewOnly, State: ops.AccessCheckUnknown,
		Code: ops.AccessBlockedPreviewOnlyUnknown, Text: "the target Worker decides this and does not report it"})

	apps := false
	for _, g := range covering {
		name := a.TargetSession
		if name == "" {
			name = g.TargetSession
		}
		if name == "" {
			// A grant to the whole Worker: judged on a shared live session
			// of it when there is one.
			for _, s := range t.Sessions {
				if e.shared(t.ID, s) {
					name = s
					break
				}
			}
		}
		gv := e.grantVerdict(g, src, t, name)
		r := ops.AccessGrantReach{ID: g.ID, SourceScope: g.Scope(), TargetSession: g.TargetSession, Level: gv.Granted,
			InEffect: gv.InEffect, BlockedBy: gv.Blocked, Blockers: gv.blockers(), Proof: gv.Proof, Serves: accessServes(g),
			FilesPull: g.FilesPull, FilesPush: g.FilesPush, AppsInstall: g.AppsInstall, Pipe: g.Pipe,
			CommandShell: gv.commandShell(), ConvertedFrom: g.ConvertedFrom}
		if !slices.Contains(t.Sessions, name) || name == "" {
			// No live session of the target to reach: a blocker of its own,
			// beside every layer of the grant.
			r.InEffect = ""
			if r.BlockedBy == "" {
				r.BlockedBy = ops.AccessBlockedNotShared
			}
			if !slices.Contains(r.Blockers, ops.AccessBlockedNotShared) {
				r.Blockers = append(r.Blockers, ops.AccessBlockedNotShared)
			}
		}
		// The note holds for a grant by name; the verified path of a tied
		// grant admits an app install only with a shared session.
		apps = apps || g.AppsInstall && g.Level == authz.LevelControl && !g.Tied()
		res.Grants = append(res.Grants, r)
	}
	if apps {
		res.Notes = append(res.Notes, "Install apps works on the Worker itself, without a shared session.")
	}
	return res, true
}

// workerFixFor is the page of a Worker for a viewer who may open it.
func workerFixFor(e *accessEval, own func(AccessWorker) bool, id string) string {
	if w, ok := e.workers[id]; ok && own(w) {
		return accessFixWorker(id)
	}
	return ""
}

// legacyLimit is the extra limit of a migrated v0.8 grant: nothing it did not
// name is reachable, and an unreadable limit allows nothing.
func legacyLimit(legacy string) func(worker, session string) bool {
	if legacy == "" {
		return func(string, string) bool { return true }
	}
	var lim []ops.KeyResource
	if err := json.Unmarshal([]byte(legacy), &lim); err != nil {
		return func(string, string) bool { return false }
	}
	return func(worker, session string) bool {
		for _, l := range lim {
			switch l.Kind {
			case ops.KeyResourceEverything:
				return true
			case ops.KeyResourceWorker:
				if l.WorkerID == worker {
					return true
				}
			case ops.KeyResourceSession:
				if l.WorkerID == worker && l.SessionName == session {
					return true
				}
			}
		}
		return false
	}
}
