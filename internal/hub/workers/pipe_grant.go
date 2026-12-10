package workers

// The pipe box of a grant on call streams (v0.34.0, one access model, DESIGN
// section 2.4). On a converted Hub a pipe operation (pipe_send, pipe_read,
// pipe_wait, and target_resolve for one of them) is decided per call and per
// target:
//
//  1. when a grant of the calling session with the pipe box covers the
//     target of this call and stands now (not suspended, not expired, its
//     owners and its authority hold), the grant decides: the call runs on the
//     session principal that carries the pipe grants, and the target's
//     pipe_accept_from is not asked (origin.grant), as for a master session
//     before;
//  2. otherwise the call is decided exactly as if the session held no pipe
//     grant: by its call key, or by its bare identity (a send by call key
//     still has to pass the target's pipe_accept_from).
//
// So a pipe grant for B never changes a call to C, an expired or suspended
// pipe grant changes nothing, and revoking one never makes another target
// reachable. The pipe grants are judged before the call key of the frame is
// read: a call they decide does not depend on that key. The same rule
// resolves a target given as text (in the caller's own space first), admits
// the call at its final dispatch (admitPipe, on the grants of that target
// only), and is asked again before every page of a pipe_read and every turn
// of a pipe_wait.

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// pipeOps are the operations a grant with the pipe box can decide.
var pipeOps = map[string]bool{ops.OpPipeSend: true, ops.OpPipeRead: true, ops.OpPipeWait: true}

// pipeAuth is what the pipe grants of a calling session are, read once: all
// of them (to resolve a target among what they reach), or those that cover
// one target (to decide, admit and re-check a call to it).
type pipeAuth struct {
	rows []store.SessionGrantRow
	// principal carries the grants (and nothing else).
	principal authz.Principal
	// key identifies the grants at the time of the read (directDigest).
	key string
	// target is the target the grants were narrowed to; zero for all.
	target ops.Target
}

func newPipeAuth(workerID, source string, rows []store.SessionGrantRow, now time.Time) *pipeAuth {
	return &pipeAuth{rows: rows, principal: authz.NewWorkerSessionPrincipal(workerID, source, nil, directGrantsOf(rows)),
		key: "#pipe" + directDigest(rows, now)}
}

// forTarget narrows the pipe grants to those that cover t: a grant to its
// Worker, or to its session. Nil when none does.
func (p *pipeAuth) forTarget(workerID, source string, t ops.Target, now time.Time) *pipeAuth {
	var rows []store.SessionGrantRow
	for _, g := range p.rows {
		if g.TargetWorkerID == t.WorkerID && (g.TargetSession == "" || g.TargetSession == t.SessionName) {
			rows = append(rows, g)
		}
	}
	if len(rows) == 0 {
		return nil
	}
	out := newPipeAuth(workerID, source, rows, now)
	out.target = t
	return out
}

// lookupPipe reads the pipe grants of the calling session source of the
// Worker: nil on a Hub that is not converted, for a call without a source
// session, and for a session without a pipe grant. A grant whose named
// sessions are not the terminals it was made for (sameSessions) is left out,
// as for every grant by name.
func (s *CallServer) lookupPipe(ctx context.Context, workerID, source string) (*pipeAuth, error) {
	pg, ok := s.cfg.Grants.(PipeGrantStore)
	if source == "" || !ok || !pg.AccessConverted() {
		return nil, nil
	}
	rows, err := pg.PipeGrantsFor(ctx, workerID, source)
	if err != nil {
		return nil, err
	}
	if s.cfg.Sessions != nil {
		rows = sameSessionGrants(s.cfg.Sessions, rows)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return newPipeAuth(workerID, source, rows, s.cfg.Now()), nil
}

// pipeResolve decodes the arguments of a pipe call of a session that holds
// pipe grants and tells whether those grants decide it: it returns the
// grants that cover the target and stand for the operation (nil when they do
// not; the call is then decided as if the session held none, by its call key
// or its bare identity, and the arguments are decoded again for that
// principal). A target given as text is resolved first as own, the call's
// own credential (its call key, or its bare identity), would resolve it, so
// that a name the caller could already reach keeps its meaning; only a name
// that matches no Worker there is resolved among what the pipe grants reach.
// An error is a failure to judge (the store); a target that cannot be
// resolved is left to the normal path.
func (s *CallServer) pipeResolve(ctx context.Context, pipe *pipeAuth, own authz.Principal, workerID string, op ops.Op, authOp string, raw json.RawMessage) (any, string, *pipeAuth, error) {
	args, reqWorker, err := s.decodeArgs(ctx, own, workerID, op, raw)
	if err != nil && proto.CodeOf(err) == proto.CodeTargetNotFound {
		args, reqWorker, err = s.decodeArgs(ctx, pipe.principal, workerID, op, raw)
		if proto.CodeOf(err) == proto.CodeConflict {
			// Several Workers that the pipe grants reach take the name, and
			// the call's own credential reaches none of them: the caller gets
			// the qualified names to choose from.
			return nil, "", nil, err
		}
	}
	if err != nil {
		return nil, "", nil, nil
	}
	t, ok := pipeTarget(args)
	if !ok {
		return nil, "", nil, nil
	}
	forT, err := s.pipeFor(ctx, pipe, workerID, pipe.principal.SessionName(), t, authOp)
	if err != nil || forT == nil {
		return nil, "", nil, err
	}
	return args, reqWorker, forT, nil
}

// pipeFor narrows the pipe grants to those that by themselves authorize the
// operation op on the target t now (cover it and stand): the principal, the
// admission and the re-check of a call to t are built on them alone, so a
// grant that does not count (another target, expired, suspended) neither
// decides the call nor ends it when it changes. Nil when none does.
func (s *CallServer) pipeFor(ctx context.Context, pipe *pipeAuth, workerID, source string, t ops.Target, op string) (*pipeAuth, error) {
	if t.WorkerID == "" || t.SessionName == "" || !pipeOps[op] {
		return nil, nil
	}
	forT := pipe.forTarget(workerID, source, t, s.cfg.Now())
	if forT == nil {
		return nil, nil
	}
	o, ok := s.cfg.Catalog.Lookup(op)
	judge, ok2 := s.cfg.Authz.(GrantJudge)
	if !ok || !ok2 {
		return nil, nil
	}
	ids, err := judge.GrantIDs(ctx, forT.principal, o.Actions, authz.SessionResource{WorkerID: t.WorkerID, Name: t.SessionName})
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	var rows []store.SessionGrantRow
	for _, g := range forT.rows {
		if slices.Contains(ids, g.ID) {
			rows = append(rows, g)
		}
	}
	out := newPipeAuth(workerID, source, rows, s.cfg.Now())
	out.target = t
	return out, nil
}

// pipeTarget is the target of the arguments of a pipe operation (and of a
// target_resolve).
func pipeTarget(args any) (ops.Target, bool) {
	switch a := args.(type) {
	case *ops.PipeSendArgs:
		return a.Target, true
	case *ops.PipeReadArgs:
		return a.Target, true
	case *ops.PipeWaitArgs:
		return a.Target, true
	case *ops.TargetResolveArgs:
		return a.Target, true
	}
	return ops.Target{}, false
}

// admitPipe is the dispatch fence of a pipe call that a pipe grant decided:
// the pipe grants that cover its target t are read again and must be the
// ones (key) the call was decided on; the principal built from them is
// decided on again by the Router before it writes the request. Only the
// grants that authorize the operation on t count (pipeFor): a change to a
// grant of another target, or to one that does not stand, does not refuse it.
func (s *CallServer) admitPipe(workerID, source, op string, t ops.Target, key string) func(context.Context, Online) (authz.Principal, error) {
	return func(ctx context.Context, _ Online) (authz.Principal, error) {
		cur, err := s.lookupPipe(ctx, workerID, source)
		if err != nil {
			return authz.Principal{}, err
		}
		var forT *pipeAuth
		if cur != nil {
			if forT, err = s.pipeFor(ctx, cur, workerID, source, t, op); err != nil {
				return authz.Principal{}, err
			}
		}
		if forT == nil || forT.key != key {
			return authz.Principal{}, proto.NewError(proto.CodeForbidden, "the pipe grant was removed, changed or expired")
		}
		return forT.principal, nil
	}
}
