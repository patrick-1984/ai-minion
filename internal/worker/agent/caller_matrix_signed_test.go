package agent

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// The caller matrix with proofs (epic E5, G10; design 3.5): the matrix of
// TestCallerMatrix on a connection whose welcome states call_sign_v1 and
// whose map lists the peer as a Worker that signs its calls.

// matrixSigning returns m with the peer of matrixMap listed as signing its
// calls under the key peer.
func matrixSigning(m policymap.Map, peer *identity.Key) policymap.Map {
	for i := range m.Peers {
		m.Peers[i].SignsCalls = true
		m.Peers[i].WorkerPub = identity.B64(peer.Public())
	}
	return m
}

// hubsOwn reports whether a request of the Hub on its own (caller class K9:
// this Worker as the source, no calling session) is one of row's classes and
// not also a call of the Worker to itself: it carries no proof. Any other
// request whose origin names this Worker is a call of the Worker itself.
func hubsOwn(row ops.OpCallers) bool {
	return slices.Contains(row.Classes, ops.CallerHub) && !slices.Contains(row.Classes, ops.CallerWorkerSelf)
}

// TestCallerMatrixWithProofs: every operation of the caller inventory in
// every caller class, on a connection that signs. A request whose origin
// names a calling Worker (K3 to K7, and K9 for an operation that also takes
// the Worker's own calls) carries the proof of that Worker over its
// arguments: the Worker's own key for itself, the peer's key from the map for
// the peer, and for an operation with two ends that the Worker made to itself
// the nonce of a call it has open. With its proof it is decided as without
// proofs: it runs in the classes of its row, with what the map entry allows
// intersected with the request's actions, and is refused with forbidden in
// every other class, without its map entry, without request actions and with
// an empty map. Without its proof it is refused with caller_proof_required.
// A person, an unbound key and the Hub's own request carry none. Nothing of a
// refused request reaches the executor.
func TestCallerMatrixWithProofs(t *testing.T) {
	ex := &fakeExec{}
	// The local pipe_accept_from accepts the peer: only the map and the
	// proofs decide.
	p := NewPolicy(nil)
	p.SetWorkerID(selfWorker)
	p.SetPipeAcceptFrom(config.PipeAcceptFrom{Allow: []string{peerWorker}})
	srv := newOpServer(t, ex, func(c *OpServerConfig) { c.Policy = p })
	selfKey, peerKey := signKey(t), signKey(t)
	origins := matrixOrigins()
	args := callArgs(t, map[string]any{"worker_id": selfWorker, "target": map[string]any{"worker_id": selfWorker, "session_name": "work"}})
	empty := policymap.Map{Serial: 1, WorkerID: selfWorker}

	// serve serves op from origin on a connection that holds m. signed gives
	// the request the proof of the calling Worker of the origin.
	serve := func(m policymap.Map, row ops.OpCallers, actions []ops.Action, origin proto.Origin, signed bool) (string, proto.Code) {
		t.Helper()
		l := verifyLink(t, selfKey, true, m)
		rq := map[string]any{"type": proto.TypeOpRequest, "op": row.Op, "actions": actions, "origin": origin}
		if !signed {
			rq["args"] = json.RawMessage(args)
			return serveOn(t, srv, l, rq)
		}
		pr := callProof{key: peerKey, caller: origin.SourceWorkerID, target: selfWorker, op: row.Op,
			source: origin.SourceSession, args: args, nonce: newNonce(t)}
		if origin.SourceWorkerID == selfWorker {
			pr.key = selfKey
			if row.TwoEnds {
				defer l.open.add(pr.nonce, selfWorker)()
			}
		}
		rq["caller"], rq["hub_args"] = pr.relayed(t), map[string]any{}
		return serveOn(t, srv, l, rq)
	}
	refused := func(name string, m policymap.Map, row ops.OpCallers, actions []ops.Action, origin proto.Origin, signed bool, want proto.Code) {
		t.Helper()
		before := len(ex.requests())
		if typ, code := serve(m, row, actions, origin, signed); typ != proto.TypeError || code != want {
			t.Errorf("%s: %s %s, want %s", name, typ, code, want)
		}
		if len(ex.requests()) != before {
			t.Errorf("%s: a refused request reached the executor", name)
		}
	}
	allowed, required := 0, 0
	for _, row := range ops.CallerInventory() {
		op, inCatalog := ops.Lookup(row.Op)
		// An owner-authorized scheduler request cannot carry a caller proof.
		// It is exercised by the maintenance stream tests.
		if inCatalog && op.SchedulerOnly {
			continue
		}
		request := matrixActions
		if inCatalog {
			request = op.Actions
		}
		for class, origin := range origins {
			name := row.Op + " in " + string(class)
			signed := origin.SourceWorkerID != "" && (class != ops.CallerHub || !hubsOwn(row))
			if signed {
				required++
				refused(name+" without its proof", matrixSigning(matrixMap(), peerKey), row, request, origin, false, proto.CodeCallerProofRequired)
			}
			if !matrixAllowed(row, class) {
				refused(name, matrixSigning(matrixMap(), peerKey), row, request, origin, signed, proto.CodeForbidden)
				continue
			}
			allowed++
			before := len(ex.requests())
			if typ, code := serve(matrixSigning(matrixMap(), peerKey), row, request, origin, signed); typ != proto.TypeOpResult {
				t.Errorf("%s: %s %s, want a result", name, typ, code)
				continue
			}
			got := ex.requests()
			if len(got) != before+1 {
				t.Errorf("%s: the executor got %d requests, want 1", name, len(got)-before)
				continue
			}
			rq := got[len(got)-1]
			if rq.Map == nil || !slices.Equal(rq.Actions, rq.Map.Actions) || !op.Actions.Permits(rq.Actions...) {
				t.Errorf("%s: the executor got actions %v and decision %+v", name, rq.Actions, rq.Map)
			}
			for _, a := range rq.Actions {
				if !slices.Contains(request, a) {
					t.Errorf("%s: the action %s is not in the request", name, a)
				}
			}
			refused(name+" without its map entry", matrixSigning(matrixWithout(class), peerKey), row, request, origin, signed, proto.CodeForbidden)
			refused(name+" without request actions", matrixSigning(matrixMap(), peerKey), row, []ops.Action{}, origin, signed, proto.CodeForbidden)
			refused(name+" with an empty map", empty, row, request, origin, signed, proto.CodeForbidden)
		}
	}
	if allowed == 0 || required == 0 {
		t.Fatalf("allowed %d, proofs required %d: the matrix tested nothing", allowed, required)
	}
}
