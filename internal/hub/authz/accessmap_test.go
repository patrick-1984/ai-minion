package authz_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/apikey"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// amWorld is one generated Hub: users, approved Workers with the same
// sessions, API keys, direct grants, acceptances and nominations. Every
// session is shared and still the terminal its rules were made for: those
// facts stay with the Hub.
type amWorld struct {
	now         time.Time
	users       []authz.AccessUser
	workers     []authz.AccessWorker
	sessions    []string
	keys        []authz.AccessKey
	grants      []authz.AccessGrant
	accepts     []authz.AccessAcceptance
	acceptAll   map[string]bool
	nominations []authz.AccessNomination
	userManaged map[string]bool
}

var amAll = []ops.Action{ops.ActionRead, ops.ActionOperate, ops.ActionMessage, ops.ActionManage,
	ops.ActionFileRead, ops.ActionFileWrite, ops.ActionAppInstall}

// amDirectOps are the operations for which a call stream reads the direct
// grants of the calling session (directGrantOps of internal/hub/workers).
var amDirectOps = map[string]bool{
	ops.OpWorkersList: true, ops.OpSessionsList: true, ops.OpSessionSnapshot: true, ops.OpSessionCapture: true,
	ops.OpSendText: true, ops.OpSendKeys: true, ops.OpSetTask: true, ops.OpAnswer: true, ops.OpSessionKeepSet: true,
	ops.OpFileList: true, ops.OpFilePull: true, ops.OpFilePush: true, ops.OpAppInstall: true, ops.OpAppInstallStatus: true, ops.OpAppInstallCancel: true,
}

// amPipeOps are the pipe operations a Worker serves: a grant with the pipe
// box decides them on a converted Hub (v0.34.0, pipe_grant.go of
// internal/hub/workers).
var amPipeOps = map[string]bool{ops.OpPipeSend: true}

// amFileOps are the operations decided with the master acceptances of the
// calling session (Router.withFileAuthority).
var amFileOps = map[string]bool{
	ops.OpFileList: true, ops.OpFilePull: true, ops.OpFilePush: true, ops.OpAppInstall: true, ops.OpAppInstallStatus: true, ops.OpAppInstallCancel: true,
}

func amPick[T any](r *rand.Rand, in []T) T { return in[r.IntN(len(in))] }

func amChance(r *rand.Rand, percent int) bool { return r.IntN(100) < percent }

// amGenerate makes one world from r.
func amGenerate(r *rand.Rand) *amWorld {
	w := &amWorld{now: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC), sessions: []string{"main", "build", "logs"},
		acceptAll: map[string]bool{}, userManaged: map[string]bool{}}
	past, future := w.now.Add(-time.Hour), w.now.Add(time.Hour)
	expiry := func() *time.Time {
		switch n := r.IntN(100); {
		case n < 15:
			return &past
		case n < 35:
			return &future
		}
		return nil
	}
	var userIDs []string
	for i := range 5 {
		id := fmt.Sprintf("u-%d", i+1)
		st := authz.UserState{Active: amChance(r, 85)}
		switch n := r.IntN(100); {
		case n < 30:
			st.Role = authz.RoleAdmin
		case n < 85:
			st.Role = authz.RoleUser
		}
		w.users = append(w.users, authz.AccessUser{ID: id, Name: "user " + id, State: st})
		userIDs = append(userIDs, id)
	}
	var workerIDs []string
	owner := map[string]string{}
	for i := range 4 {
		id := fmt.Sprintf("w-%d", i+1)
		pub := make([]byte, 32)
		for j := range pub {
			pub[j] = byte(r.IntN(256))
		}
		w.workers = append(w.workers, authz.AccessWorker{ID: id, Pub: pub, Name: "worker " + id, OwnerID: amPick(r, userIDs)})
		owner[id] = w.workers[i].OwnerID
		workerIDs = append(workerIDs, id)
		w.userManaged[id] = amChance(r, 85)
		w.acceptAll[id] = amChance(r, 20)
	}
	other := func(not string) string {
		for {
			if id := amPick(r, workerIDs); id != not {
				return id
			}
		}
	}
	for i := range 7 {
		k := authz.AccessKey{ID: fmt.Sprintf("k-%d", i+1), Name: fmt.Sprintf("key %d", i+1), OwnerID: amPick(r, userIDs),
			Revoked: amChance(r, 15), ExpiresAt: expiry()}
		if amChance(r, 35) {
			k.BoundWorkerID = amPick(r, workerIDs)
		}
		for range 1 + r.IntN(2) {
			switch r.IntN(4) {
			case 0:
				k.Scope = append(k.Scope, ops.KeyResource{Kind: ops.KeyResourceEverything})
			case 1:
				k.Scope = append(k.Scope, ops.KeyResource{Kind: ops.KeyResourceUser, UserID: amPick(r, userIDs)})
			case 2:
				k.Scope = append(k.Scope, ops.KeyResource{Kind: ops.KeyResourceWorker, WorkerID: amPick(r, workerIDs)})
			default:
				k.Scope = append(k.Scope, ops.KeyResource{Kind: ops.KeyResourceSession, WorkerID: amPick(r, workerIDs), SessionName: amPick(r, w.sessions)})
			}
		}
		for _, a := range amAll {
			if amChance(r, 50) {
				k.Actions = append(k.Actions, a)
			}
		}
		w.keys = append(w.keys, k)
	}
	for i := range 7 {
		target := amPick(r, workerIDs)
		g := authz.AccessGrant{DirectGrant: authz.DirectGrant{ID: fmt.Sprintf("g-%d", i+1), TargetWorkerID: target,
			Level: 1 + r.IntN(3), GrantedBy: amPick(r, userIDs), TargetOwnerID: owner[target], ExpiresAt: expiry(),
			Suspended: amChance(r, 10)}}
		if amChance(r, 40) {
			g.TargetSession = amPick(r, w.sessions)
		}
		if amChance(r, 10) {
			g.TargetOwnerID = amPick(r, userIDs)
		}
		switch n := r.IntN(100); {
		case n < 25:
			g.AnySource = true
		default:
			g.SourceWorkerID = other(target)
			g.SourceOwnerID = owner[g.SourceWorkerID]
			if amChance(r, 10) {
				g.SourceOwnerID = amPick(r, userIDs)
			}
			if n < 75 {
				g.SourceSession = amPick(r, w.sessions)
				g.Pinned = amChance(r, 20)
			}
		}
		g.Authority = authz.AuthorityAdmin
		if !g.AnySource && g.SourceOwnerID == g.TargetOwnerID && amChance(r, 70) {
			g.Authority = authz.AuthorityOwner
		}
		g.FilesPull = amChance(r, 40)
		if g.Level == authz.LevelControl {
			g.FilesPush, g.AppsInstall = amChance(r, 40), amChance(r, 40)
			g.CommandShell = g.TargetSession != "" && amChance(r, 50)
		}
		w.grants = append(w.grants, g)
	}
	for _, target := range workerIDs {
		for _, source := range workerIDs {
			if target == source || !amChance(r, 35) {
				continue
			}
			a := authz.AccessAcceptance{SourceWorkerID: source, FileAcceptance: authz.FileAcceptance{
				ID: target + "/" + source, TargetWorkerID: target,
				FilesPull: amChance(r, 40), FilesPush: amChance(r, 40), AppsInstall: amChance(r, 40)}}
			a.FilesPullBound = a.FilesPull && amChance(r, 30)
			a.FilesPushBound = a.FilesPush && amChance(r, 30)
			a.AppsInstallBound = a.AppsInstall && amChance(r, 30)
			if amChance(r, 50) {
				a.Sessions = []string{}
				for _, s := range w.sessions {
					if amChance(r, 50) {
						a.Sessions = append(a.Sessions, s)
					}
				}
				if len(a.Sessions) == 0 {
					a.Sessions = []string{amPick(r, w.sessions)}
				}
			}
			w.accepts = append(w.accepts, a)
		}
	}
	admin := func(id string) bool {
		for _, u := range w.users {
			if u.ID == id {
				return u.State.Role == authz.RoleAdmin
			}
		}
		return false
	}
	for _, source := range workerIDs {
		for _, s := range w.sessions {
			if amChance(r, 20) {
				targets := w.controlTargets(source)
				if amChance(r, 20) {
					// A migrated v0.8 grant: it also reaches its own Worker.
					targets = append(targets, ops.KeyResource{Kind: ops.KeyResourceWorker, WorkerID: source})
				}
				w.nominations = append(w.nominations, authz.AccessNomination{WorkerID: source, Session: s, Targets: targets})
			}
			if amChance(r, 20) {
				// BoundMasterTargets: Workers of the same owner, or every
				// Worker for an administrator.
				var targets []ops.KeyResource
				for _, t := range w.controlTargets(source) {
					if admin(owner[source]) || owner[t.WorkerID] == owner[source] {
						targets = append(targets, t)
					}
				}
				w.nominations = append(w.nominations, authz.AccessNomination{WorkerID: source, Session: s, Bound: true, Targets: targets})
			}
		}
	}
	// The pipe box (v0.34.0): only on a Control grant from one named session
	// that is not tied, and only where no nomination by name exists (a Hub
	// with pipe grants is converted and reads no nomination).
	for i, g := range w.grants {
		if _, nominated := w.nomination(g.SourceWorkerID, g.SourceSession, false); nominated || g.AnySource ||
			g.SourceSession == "" || g.Pinned || g.Level != authz.LevelControl {
			continue
		}
		w.grants[i].Pipe = amChance(r, 50)
	}
	return w
}

// pipeOf returns the grants with the pipe box of session of source.
func (w *amWorld) pipeOf(source, session string) []authz.DirectGrant {
	var out []authz.DirectGrant
	for _, g := range w.grants {
		if g.Pipe && g.SourceWorkerID == source && g.SourceSession == session {
			out = append(out, g.DirectGrant)
		}
	}
	return out
}

// controlTargets computes what a master session of source reaches, as the
// store does: every other Worker that accepts it (narrowed to the accepted
// sessions) or accepts every Worker.
func (w *amWorld) controlTargets(source string) []ops.KeyResource {
	var out []ops.KeyResource
	for _, t := range w.workers {
		if t.ID == source {
			continue
		}
		i := slices.IndexFunc(w.accepts, func(a authz.AccessAcceptance) bool {
			return a.TargetWorkerID == t.ID && a.SourceWorkerID == source
		})
		switch {
		case i >= 0 && w.accepts[i].Sessions != nil:
			for _, s := range w.accepts[i].Sessions {
				out = append(out, ops.KeyResource{Kind: ops.KeyResourceSession, WorkerID: t.ID, SessionName: s})
			}
		case i >= 0 || w.acceptAll[t.ID]:
			out = append(out, ops.KeyResource{Kind: ops.KeyResourceWorker, WorkerID: t.ID})
		}
	}
	return out
}

func (w *amWorld) inputs(receiver string) authz.AccessInputs {
	return authz.AccessInputs{Revision: 7, WorkerID: receiver, Now: w.now, Workers: w.workers, Users: w.users,
		Keys: w.keys, Grants: w.grants, Nominations: w.nominations, Acceptances: w.accepts}
}

func (w *amWorld) authorizer() *authz.Authorizer {
	st := &fakeStore{users: map[string]authz.UserState{}, workers: map[string]string{}}
	for _, u := range w.users {
		st.users[u.ID] = u.State
	}
	for _, x := range w.workers {
		st.workers[x.ID] = x.OwnerID
	}
	a := authz.New(st, st, authz.WithClock(func() time.Time { return w.now }))
	a.SetUserManagedLookup(func(_ context.Context, id string) (bool, error) { return w.userManaged[id], nil })
	return a
}

func (w *amWorld) owner(workerID string) string {
	for _, x := range w.workers {
		if x.ID == workerID {
			return x.OwnerID
		}
	}
	return ""
}

func (w *amWorld) state(userID string) authz.UserState {
	for _, u := range w.users {
		if u.ID == userID {
			return u.State
		}
	}
	return authz.UserState{}
}

// keyAuthenticates reports whether the key service accepts k: live, and an
// owner with access.
func (w *amWorld) keyAuthenticates(k authz.AccessKey) bool {
	st := w.state(k.OwnerID)
	return !k.Revoked && (k.ExpiresAt == nil || w.now.Before(*k.ExpiresAt)) &&
		st.Active && (st.Role == authz.RoleUser || st.Role == authz.RoleAdmin)
}

// directOf returns the direct grants a call of session of source stands on:
// on a call stream the grants whose source covers the session, not pinned;
// on the master lane also the pinned ones (store.VerifiedSessionGrants).
func (w *amWorld) directOf(source, session string, lane bool) []authz.DirectGrant {
	var out []authz.DirectGrant
	for _, g := range w.grants {
		cover := g.AnySource && g.TargetWorkerID != source ||
			!g.AnySource && g.SourceWorkerID == source && (g.SourceSession == "" || g.SourceSession == session && (lane || !g.Pinned))
		if cover {
			out = append(out, g.DirectGrant)
		}
	}
	return out
}

func (w *amWorld) acceptsOf(source string) []authz.FileAcceptance {
	var out []authz.FileAcceptance
	for _, a := range w.accepts {
		if a.SourceWorkerID == source {
			out = append(out, a.FileAcceptance)
		}
	}
	return out
}

func (w *amWorld) nomination(source, session string, bound bool) (authz.AccessNomination, bool) {
	for _, n := range w.nominations {
		if n.WorkerID == source && n.Session == session && n.Bound == bound {
			return n, true
		}
	}
	return authz.AccessNomination{}, false
}

// amMasterScope is the reach of a bound master lease (masterScope of
// internal/hub/workers): a Worker when at least one of its sessions is
// reached, a session when it is named.
type amMasterScope map[string]map[string]bool

func (s amMasterScope) Actions(r authz.ResolvedResource) []ops.Action {
	names := s[r.WorkerID]
	if len(names) != 0 && (r.Kind == authz.ResourceWorker || r.Kind == authz.ResourceSession && names[r.SessionName]) {
		return authz.GrantActions()
	}
	return nil
}

func (w *amWorld) masterScope(targets []ops.KeyResource) amMasterScope {
	s := amMasterScope{}
	add := func(worker, name string) {
		if s[worker] == nil {
			s[worker] = map[string]bool{}
		}
		s[worker][name] = true
	}
	for _, t := range targets {
		if t.Kind == ops.KeyResourceWorker {
			for _, name := range w.sessions {
				add(t.WorkerID, name)
			}
		} else {
			add(t.WorkerID, t.SessionName)
		}
	}
	return s
}

// amCaller is one way a request reaches the Hub, with the principal the Hub
// builds for an operation and the origin it sends.
type amCaller struct {
	name string
	// device is the calling Worker, "" for none.
	device string
	// lane is the master lane.
	lane bool
	// person and key mark the callers the user-managed switch applies to;
	// keyScope is the scope of a key (see exact).
	person, key bool
	keyScope    []ops.KeyResource
	origin      proto.Origin
	// build returns the principal and the caller classes of op.
	build func(op string) (authz.Principal, []ops.CallerClass)
}

func workerOriginOf(w *amWorld, worker, session, proof string) proto.Origin {
	o := proto.Origin{Kind: proto.OriginWorker, SourceWorkerID: worker, SourceWorkerFP: "fp-" + worker, SourceWorkerOwnerID: w.owner(worker)}
	if session != "" {
		o.SourceSession, o.SourceProof = session, proof
	}
	return o
}

// callers are the callers of the world, as the Hub's paths build them.
func (w *amWorld) callers() []amCaller {
	var out []amCaller
	for _, u := range w.users {
		p := authz.NewSessionPrincipal(u.ID)
		out = append(out, amCaller{name: "user " + u.ID, person: true, origin: proto.Origin{Kind: proto.OriginUser, UserID: u.ID},
			build: func(string) (authz.Principal, []ops.CallerClass) { return p, []ops.CallerClass{ops.CallerUser} }})
		for _, actor := range w.users {
			if actor.ID == u.ID || !actor.State.Active || actor.State.Role != authz.RoleAdmin {
				continue
			}
			p := authz.NewActAsPrincipal(actor.ID, u.ID, w.now.Add(time.Hour))
			out = append(out, amCaller{name: actor.ID + " as " + u.ID, person: true,
				origin: proto.Origin{Kind: proto.OriginUser, UserID: u.ID, ActorID: actor.ID},
				build:  func(string) (authz.Principal, []ops.CallerClass) { return p, []ops.CallerClass{ops.CallerUser} }})
			break
		}
	}
	for _, k := range w.keys {
		if !w.keyAuthenticates(k) {
			continue // the key service refuses it
		}
		p := authz.NewAPIKeyPrincipal(k.OwnerID, apikey.NewScope(k.Scope, k.Actions), k.BoundWorkerID).WithKeyID(k.ID)
		if k.BoundWorkerID == "" {
			out = append(out, amCaller{name: "key " + k.ID, key: true, keyScope: k.Scope,
				origin: proto.Origin{Kind: proto.OriginAPIKey, UserID: k.OwnerID, KeyID: k.ID},
				build:  func(string) (authz.Principal, []ops.CallerClass) { return p, []ops.CallerClass{ops.CallerAPIKey} }})
			continue
		}
		o := workerOriginOf(w, k.BoundWorkerID, "", "")
		o.Kind, o.UserID, o.KeyID, o.KeyBoundWorkerID = proto.OriginAPIKey, k.OwnerID, k.ID, k.BoundWorkerID
		out = append(out, amCaller{name: "bound key " + k.ID, device: k.BoundWorkerID, key: true, keyScope: k.Scope, origin: o,
			build: func(string) (authz.Principal, []ops.CallerClass) { return p, []ops.CallerClass{ops.CallerBoundKey} }})
	}
	for _, x := range w.workers {
		for _, s := range append([]string{""}, w.sessions...) {
			out = append(out, w.callStream(x.ID, s))
			if c, ok := w.masterLane(x.ID, s); ok {
				out = append(out, c)
			}
		}
	}
	return out
}

// callStream is the caller of a call stream of worker that names session
// (CallServer.authenticate): direct grants for the operations that read them,
// beside the nomination by name, which wins over a bare Worker identity.
func (w *amWorld) callStream(worker, session string) amCaller {
	return amCaller{name: fmt.Sprintf("call stream %s:%s", worker, session), device: worker,
		origin: workerOriginOf(w, worker, session, proto.OriginProofClaimed),
		build: func(op string) (authz.Principal, []ops.CallerClass) {
			var scope authz.Scope
			n, nominated := w.nomination(worker, session, false)
			if session != "" && nominated {
				scope = apikey.NewScope(n.Targets, authz.GrantActions())
			}
			var direct []authz.DirectGrant
			if session != "" && amDirectOps[op] {
				direct = w.directOf(worker, session, false)
			}
			if pipe := w.pipeOf(worker, session); session != "" && amPipeOps[op] && !nominated && len(pipe) > 0 {
				// A pipe grant decides a pipe call to a target it covers; to
				// any other target the call is decided as by the bare
				// identity, which holds what this principal holds there.
				return authz.NewWorkerSessionPrincipal(worker, session, nil, pipe), []ops.CallerClass{ops.CallerNomination}
			}
			var p authz.Principal
			var classes []ops.CallerClass
			switch {
			case len(direct) > 0:
				p, classes = authz.NewWorkerSessionPrincipal(worker, session, scope, direct), []ops.CallerClass{ops.CallerDirectGrant}
				if scope != nil {
					classes = append(classes, ops.CallerNomination)
				}
			case scope != nil:
				p, classes = authz.NewWorkerGrantPrincipal(worker, scope), []ops.CallerClass{ops.CallerNomination}
			default:
				p, classes = authz.NewWorkerPrincipal(worker), []ops.CallerClass{ops.CallerWorkerSelf}
			}
			if session != "" && amFileOps[op] {
				p = p.WithFileAcceptances(session, false, w.acceptsOf(worker))
			}
			return p, classes
		}}
}

// masterLane is the caller of a bound master lease of session on worker
// (masterAuth.principal), when the session holds a bound nomination or a
// verified grant.
func (w *amWorld) masterLane(worker, session string) (amCaller, bool) {
	st := w.state(w.owner(worker))
	if session == "" || !st.Active {
		return amCaller{}, false
	}
	n, nominated := w.nomination(worker, session, true)
	nominated = nominated && st.Role != ""
	direct := w.directOf(worker, session, true)
	if !nominated && len(direct) == 0 {
		return amCaller{}, false
	}
	return amCaller{name: fmt.Sprintf("master lane %s:%s", worker, session), device: worker, lane: true,
		origin: workerOriginOf(w, worker, session, proto.OriginProofVerified),
		build: func(op string) (authz.Principal, []ops.CallerClass) {
			var p authz.Principal
			if len(direct) == 0 {
				p = authz.NewBoundMasterPrincipal(worker, w.masterScope(n.Targets))
			} else {
				var legacy authz.Scope
				if nominated {
					legacy = w.masterScope(n.Targets)
				}
				p = authz.NewWorkerSessionPrincipal(worker, session, legacy, direct)
			}
			if amFileOps[op] {
				p = p.WithFileAcceptances(session, true, w.acceptsOf(worker))
			}
			return p, []ops.CallerClass{ops.CallerMasterLease}
		}}, true
}

// hubCaller is the Hub's own request to receiver (K9).
func (w *amWorld) hubCaller(receiver string) amCaller {
	p := authz.NewWorkerPrincipal(receiver)
	return amCaller{name: "the Hub", origin: workerOriginOf(w, receiver, "", ""),
		build: func(string) (authz.Principal, []ops.CallerClass) { return p, []ops.CallerClass{ops.CallerHub} }}
}

// exact reports whether the map alone, without the actions of the request,
// must decide exactly as Decide for caller c on res of receiver. It need not
// where the narrower answer is a fact the Hub keeps: the user-managed switch
// for a person or a key on a session, and the sessions a key's scope names.
func (w *amWorld) exact(c amCaller, receiver, session string) bool {
	if (c.person || c.key) && session != "" && !w.userManaged[receiver] {
		return false
	}
	if !c.key {
		return true
	}
	for _, r := range c.keyScope {
		if r.Kind == ops.KeyResourceEverything || r.Kind == ops.KeyResourceUser && r.UserID == w.owner(receiver) ||
			r.Kind == ops.KeyResourceWorker && r.WorkerID == receiver {
			return true
		}
	}
	return false
}

// TestAccessMapEqualsDecide: for generated Hubs, the map of every approved
// Worker decides every operation of the caller inventory in every caller
// class of its row as Decide does (before the Worker's local vetoes): with
// the actions the Hub sends it refuses nothing Decide allows, and on its own,
// with every action, it allows nothing Decide refuses, except on the facts
// the Hub keeps (exact). API keys bound and unbound; only live keys are in a
// map.
func TestAccessMapEqualsDecide(t *testing.T) {
	ctx := context.Background()
	r := rand.New(rand.NewPCG(4, 2026))
	allowed := map[ops.CallerClass]int{}
	refused := map[ops.CallerClass]int{}
	pipeAllowed, pipeRefused := 0, 0
	for world := range 150 {
		w := amGenerate(r)
		a := w.authorizer()
		callers := w.callers()
		for _, recv := range w.workers {
			m, err := authz.BuildAccessMap(w.inputs(recv.ID))
			if err != nil {
				t.Fatalf("world %d, %s: %v", world, recv.ID, err)
			}
			doc, err := policymap.Encode(m)
			if err != nil {
				t.Fatalf("world %d, %s: the map does not encode: %v", world, recv.ID, err)
			}
			// The unchanged decoder of a Worker reads it.
			if back, err := policymap.Decode(doc); err != nil || back.WorkerID != m.WorkerID {
				t.Fatalf("world %d, %s: the map does not decode: %v", world, recv.ID, err)
			}
			if m.Serial != 7 || m.WorkerID != recv.ID {
				t.Fatalf("world %d: serial %d, worker %s", world, m.Serial, m.WorkerID)
			}
			w.checkKeys(t, world, recv.ID, m)
			for _, row := range ops.CallerInventory() {
				op, ok := ops.Lookup(row.Op)
				if !ok || row.HubAnswers || row.Resource != ops.CallResourceSession && row.Resource != ops.CallResourceWorker {
					continue
				}
				sessions := []string{""}
				if row.Resource == ops.CallResourceSession {
					sessions = w.sessions
				}
				for _, c := range append(slices.Clone(callers), w.hubCaller(recv.ID)) {
					if c.lane && (!proto.IsMasterOperation(row.Op) || c.device == recv.ID) {
						continue // the master lane never serves its own Worker
					}
					p, classes := c.build(row.Op)
					if !slices.ContainsFunc(classes, func(k ops.CallerClass) bool { return slices.Contains(row.Classes, k) }) {
						continue // not a class of the row: the Hub's path refuses it
					}
					for _, s := range sessions {
						var res authz.Resource = authz.WorkerResource{ID: recv.ID}
						if s != "" {
							res = authz.SessionResource{WorkerID: recv.ID, Name: s}
						}
						derr := a.Decide(ctx, p, op.Actions, res)
						if derr != nil && proto.CodeOf(derr) != proto.CodeForbidden && proto.CodeOf(derr) != proto.CodeNotFound {
							t.Fatalf("world %d: Decide failed: %v", world, derr)
						}
						held, err := a.EffectiveActions(ctx, p, res)
						if err != nil {
							t.Fatal(err)
						}
						rq := policymap.Request{Op: row.Op, Origin: c.origin, Session: s, Actions: held}
						_, withRequest := policymap.Evaluate(&m, rq)
						rq.Actions = amAll
						_, alone := policymap.Evaluate(&m, rq)
						where := fmt.Sprintf("world %d, %s on %s:%s by %s (%v)", world, row.Op, recv.ID, s, c.name, classes)
						if derr == nil && withRequest != nil {
							t.Errorf("%s: Decide allows, the map refuses: %v", where, withRequest)
						}
						if w.exact(c, recv.ID, s) && (derr == nil) != (alone == nil) {
							t.Errorf("%s: Decide %v, the map alone %v", where, derr, alone)
						}
						for _, k := range classes {
							if derr == nil {
								allowed[k]++
							} else {
								refused[k]++
							}
						}
						if row.Op == ops.OpPipeSend && len(p.DirectGrants()) > 0 && recv.ID != c.device {
							if derr == nil {
								pipeAllowed++
							} else {
								pipeRefused++
							}
						}
					}
				}
			}
		}
	}
	if pipeAllowed == 0 || pipeRefused == 0 {
		t.Errorf("pipe grants: %d allowed, %d refused sends to another Worker; the generated Hubs do not exercise them", pipeAllowed, pipeRefused)
	}
	// The worlds reach every class both ways.
	for _, k := range []ops.CallerClass{ops.CallerUser, ops.CallerAPIKey, ops.CallerWorkerSelf, ops.CallerNomination,
		ops.CallerDirectGrant, ops.CallerBoundKey, ops.CallerMasterLease, ops.CallerHub} {
		if allowed[k] == 0 || refused[k] == 0 {
			t.Errorf("class %s: %d allowed, %d refused decisions; the generated Hubs do not exercise it", k, allowed[k], refused[k])
		}
	}
}

// keyListed reports whether the map of receiver must list the live key k:
// its scope reaches the Worker (everything, its owner, the Worker or one of
// its sessions), and its actions meet what its owner holds there (an
// administrator everything, the Worker's owner everything but manage).
func (w *amWorld) keyListed(k authz.AccessKey, receiver string) bool {
	owner := ""
	for _, x := range w.workers {
		if x.ID == receiver {
			owner = x.OwnerID
		}
	}
	reaches := false
	for _, r := range k.Scope {
		switch r.Kind {
		case ops.KeyResourceEverything:
			reaches = true
		case ops.KeyResourceUser:
			reaches = reaches || r.UserID != "" && r.UserID == owner
		case ops.KeyResourceWorker:
			reaches = reaches || r.WorkerID == receiver
		case ops.KeyResourceSession:
			reaches = reaches || r.WorkerID == receiver && r.SessionName != ""
		}
	}
	st := w.state(k.OwnerID)
	var base []ops.Action
	switch {
	case st.Role == authz.RoleAdmin:
		base = amAll
	case st.Role == authz.RoleUser && k.OwnerID == owner:
		base = []ops.Action{ops.ActionRead, ops.ActionOperate, ops.ActionMessage, ops.ActionFileRead, ops.ActionFileWrite, ops.ActionAppInstall}
	}
	meets := slices.ContainsFunc(k.Actions, func(a ops.Action) bool { return slices.Contains(base, a) })
	return reaches && meets
}

// checkKeys: a map lists exactly the keys the key service accepts whose
// scope gives an action on the Worker, a bound key with the Worker that holds
// it, which is in peers.
func (w *amWorld) checkKeys(t *testing.T, world int, receiver string, m policymap.Map) {
	t.Helper()
	listed := map[string]policymap.Key{}
	for _, u := range m.Users {
		for _, k := range u.Keys {
			listed[k.KeyID] = k
		}
	}
	peer := func(id string) bool {
		return id == receiver || slices.ContainsFunc(m.Peers, func(p policymap.Peer) bool { return p.WorkerID == id })
	}
	for _, k := range w.keys {
		e, ok := listed[k.ID]
		if !w.keyAuthenticates(k) {
			if ok {
				t.Errorf("world %d, %s: key %s is not live and is in the map", world, receiver, k.ID)
			}
			continue
		}
		if want := w.keyListed(k, receiver); ok != want {
			t.Errorf("world %d, %s: key %s listed %v, want %v", world, receiver, k.ID, ok, want)
			continue
		}
		if !ok {
			continue
		}
		if e.WorkerID != k.BoundWorkerID || k.BoundWorkerID != "" && !peer(k.BoundWorkerID) {
			t.Errorf("world %d, %s: key %s: %+v, bound to %q", world, receiver, k.ID, e, k.BoundWorkerID)
		}
	}
}

// TestAccessMapEqualsDecideOnlyApproved: the map is built for an approved
// Worker only, and a grant, a nomination or a bound key of a Worker that is
// not approved puts nothing into it.
func TestAccessMapEqualsDecideOnlyApproved(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	pub := make([]byte, 32)
	in := authz.AccessInputs{Revision: 1, WorkerID: "w-1", Now: now,
		Workers: []authz.AccessWorker{{ID: "w-1", Pub: pub, OwnerID: "u-1"}},
		Users:   []authz.AccessUser{{ID: "u-1", State: authz.UserState{Role: authz.RoleUser, Active: true}}},
		Keys: []authz.AccessKey{{ID: "k-1", OwnerID: "u-1", BoundWorkerID: "w-pending",
			Scope: []ops.KeyResource{{Kind: ops.KeyResourceEverything}}, Actions: amAll}},
		Grants: []authz.AccessGrant{{SourceWorkerID: "w-pending", DirectGrant: authz.DirectGrant{ID: "g-1", TargetWorkerID: "w-1",
			Level: authz.LevelControl, Authority: authz.AuthorityOwner, SourceOwnerID: "u-1", TargetOwnerID: "u-1"}}},
		Nominations: []authz.AccessNomination{{WorkerID: "w-pending", Session: "main",
			Targets: []ops.KeyResource{{Kind: ops.KeyResourceWorker, WorkerID: "w-1"}}}},
	}
	m, err := authz.BuildAccessMap(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Peers) != 0 || len(m.Users) != 1 || len(m.Users[0].Keys) != 0 {
		t.Fatalf("map = %+v", m)
	}
	if !slices.Equal(m.Self.WorkerActions, []ops.Action{ops.ActionMessage, ops.ActionRead}) {
		t.Fatalf("self = %+v", m.Self)
	}
	in.WorkerID = "w-pending"
	if _, err := authz.BuildAccessMap(in); err == nil {
		t.Fatal("a map for a Worker that is not approved")
	}
}

// TestAccessMapRepeatedTargetsGiveOneRule: a nomination whose stored targets
// name the same session twice gives one rule, so a repeated list cannot grow
// a map towards its size limit (e4 followups 6).
func TestAccessMapRepeatedTargetsGiveOneRule(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	pub := make([]byte, 32)
	work := ops.KeyResource{Kind: ops.KeyResourceSession, WorkerID: "w-1", SessionName: "work"}
	in := authz.AccessInputs{Revision: 1, WorkerID: "w-1", Now: now,
		Workers: []authz.AccessWorker{{ID: "w-1", Pub: pub, OwnerID: "u-1"}, {ID: "w-2", Pub: pub, OwnerID: "u-1"}},
		Users:   []authz.AccessUser{{ID: "u-1", State: authz.UserState{Role: authz.RoleUser, Active: true}}},
		Nominations: []authz.AccessNomination{{WorkerID: "w-2", Session: "main",
			Targets: []ops.KeyResource{work, work, work}}},
	}
	m, err := authz.BuildAccessMap(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Peers) != 1 || len(m.Peers[0].Rules) != 1 {
		t.Fatalf("peers = %+v, want one peer with one rule", m.Peers)
	}
}

// TestAccessMapPipeGrantRules: a grant with the pipe box gives its direct
// rule and a control rule without flags for the same pair (a Worker of v0.31
// to v0.33 accepts pipe_send in class K4 only); a pinned grant never gets
// the control rule, and neither does a grant below Control.
func TestAccessMapPipeGrantRules(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	pub := make([]byte, 32)
	g := authz.AccessGrant{SourceWorkerID: "w-src", SourceSession: "boss", DirectGrant: authz.DirectGrant{ID: "g-1",
		TargetWorkerID: "w-1", TargetSession: "build", Level: authz.LevelControl, Authority: authz.AuthorityOwner,
		SourceOwnerID: "u-1", TargetOwnerID: "u-1", FilesPull: true, AppsInstall: true, Pipe: true}}
	in := authz.AccessInputs{Revision: 1, WorkerID: "w-1", Now: now,
		Workers: []authz.AccessWorker{{ID: "w-1", Pub: pub, OwnerID: "u-1"}, {ID: "w-src", Pub: pub, OwnerID: "u-1"}},
		Users:   []authz.AccessUser{{ID: "u-1", State: authz.UserState{Role: authz.RoleUser, Active: true}}},
		Grants:  []authz.AccessGrant{g}}
	m, err := authz.BuildAccessMap(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Peers) != 1 || len(m.Peers[0].Rules) != 2 {
		t.Fatalf("peers = %+v", m.Peers)
	}
	var control, direct int
	for _, r := range m.Peers[0].Rules {
		switch r.Kind {
		case policymap.KindControl:
			control++
			if len(r.Flags) != 0 || r.VerifiedSource || r.SourceSession != "boss" || r.TargetSession != "build" || r.Level != policymap.LevelControl {
				t.Fatalf("control rule = %+v", r)
			}
		case policymap.KindDirect:
			direct++
		}
	}
	if control != 1 || direct != 1 {
		t.Fatalf("rules = %+v", m.Peers[0].Rules)
	}
	doc, err := policymap.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	back, err := policymap.Decode(doc)
	if err != nil {
		t.Fatal(err)
	}
	o := proto.Origin{Kind: proto.OriginWorker, SourceWorkerID: "w-src", SourceWorkerFP: "fp", SourceWorkerOwnerID: "u-1",
		SourceSession: "boss", SourceProof: proto.OriginProofClaimed}
	if _, err := policymap.Evaluate(&back, policymap.Request{Op: ops.OpPipeSend, Origin: o, Session: "build", Actions: amAll}); err != nil {
		t.Fatalf("pipe_send under the pipe grant: %v", err)
	}
	if _, err := policymap.Evaluate(&back, policymap.Request{Op: ops.OpPipeSend, Origin: o, Session: "other", Actions: amAll}); err == nil {
		t.Fatal("pipe_send to another session allowed")
	}
	for name, mut := range map[string]func(*authz.AccessGrant){
		"pinned":  func(x *authz.AccessGrant) { x.Pinned = true },
		"message": func(x *authz.AccessGrant) { x.Level = authz.LevelMessage },
		"no box":  func(x *authz.AccessGrant) { x.Pipe = false },
	} {
		x := g
		mut(&x)
		in.Grants = []authz.AccessGrant{x}
		m, err := authz.BuildAccessMap(in)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range m.Peers[0].Rules {
			if r.Kind == policymap.KindControl {
				t.Errorf("%s: a control rule %+v", name, r)
			}
		}
	}
}
