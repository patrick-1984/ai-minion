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
// reachable. The same rule resolves a target given as text, admits the call
// at its final dispatch (admitPipe) and re-checks a running pipe_wait (the key
// of the grants it was decided on).

import (
	"context"
	"encoding/json"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// pipeOps are the operations a grant with the pipe box can decide.
var pipeOps = map[string]bool{ops.OpPipeSend: true, ops.OpPipeRead: true, ops.OpPipeWait: true}

// pipeAuth is what the pipe grants of a calling session are, read once.
type pipeAuth struct {
	// principal carries the pipe grants of the session (and nothing else).
	principal authz.Principal
	// key identifies the grants at the time of the read (directDigest).
	key string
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
	return &pipeAuth{principal: authz.NewWorkerSessionPrincipal(workerID, source, nil, directGrantsOf(rows)),
		key: "#pipe" + directDigest(rows, s.cfg.Now())}, nil
}

// decodeArgsPipe is [CallServer.decodeArgs] for a call whose session holds
// pipe grants: a target given as text is resolved first among what the pipe
// grants reach, and, when no such Worker is visible to them, as the call
// would be resolved without them.
func (s *CallServer) decodeArgsPipe(ctx context.Context, pr authz.Principal, pipe *pipeAuth, workerID string, op ops.Op, raw json.RawMessage) (any, string, error) {
	if pipe == nil {
		return s.decodeArgs(ctx, pr, workerID, op, raw)
	}
	args, reqWorker, err := s.decodeArgs(ctx, pipe.principal, workerID, op, raw)
	if err == nil {
		if decided, jerr := s.pipeDecides(ctx, pipe, op.Name, args); jerr == nil && decided {
			return args, reqWorker, nil
		}
	} else if proto.CodeOf(err) != proto.CodeTargetNotFound {
		return nil, "", err
	}
	return s.decodeArgs(ctx, pr, workerID, op, raw)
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

// pipeDecides reports whether a pipe grant of pipe covers the target of the
// arguments and stands now for the operation op (the operation a
// target_resolve resolves for): it by itself authorizes one of the accepted
// actions of op there.
func (s *CallServer) pipeDecides(ctx context.Context, pipe *pipeAuth, op string, args any) (bool, error) {
	t, ok := pipeTarget(args)
	if !ok || t.WorkerID == "" || t.SessionName == "" {
		return false, nil
	}
	if a, isResolve := args.(*ops.TargetResolveArgs); isResolve {
		op = a.Op
	}
	o, ok := s.cfg.Catalog.Lookup(op)
	if !ok || !pipeOps[op] {
		return false, nil
	}
	judge, ok := s.cfg.Authz.(GrantJudge)
	if !ok {
		return false, nil
	}
	ids, err := judge.GrantIDs(ctx, pipe.principal, o.Actions, authz.SessionResource{WorkerID: t.WorkerID, Name: t.SessionName})
	if err != nil {
		return false, err
	}
	return len(ids) > 0, nil
}

// admitPipe is the dispatch fence of a pipe call that a pipe grant decided:
// the pipe grants are read again and must be the ones (key) the call was
// decided on; the principal built from them is decided on again by the
// Router before it writes the request.
func (s *CallServer) admitPipe(workerID, source, key string) func(context.Context, Online) (authz.Principal, error) {
	return func(ctx context.Context, _ Online) (authz.Principal, error) {
		cur, err := s.lookupPipe(ctx, workerID, source)
		if err != nil {
			return authz.Principal{}, err
		}
		if cur == nil || cur.key != key {
			return authz.Principal{}, proto.NewError(proto.CodeForbidden, "the pipe grant was removed, changed or expired")
		}
		return cur.principal, nil
	}
}
