package agent

import (
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// TestUnsignedRefused: a target of this release refuses a request whose
// origin names a calling Worker and that carries no proof with
// caller_proof_required (epic E5/2, change map item A19), whatever its map
// (signs_calls) and its welcome (call_sign_v1) say, and in the legacy model
// too; nothing of it runs. A calling Worker that its map does not list is
// forbidden first (the device). A request the Hub makes on its own, a
// person's request and that of an unbound API key need no proof and run. The
// test plays the modified Hub that relays an unsigned request anyway.
func TestUnsignedRefused(t *testing.T) {
	pipeArgs := func() map[string]any {
		return map[string]any{"request_id": ops.NewUUIDv7(), "target": workTarget(), "text": "hi"}
	}
	unsigned := func(op string, origin proto.Origin, args any) map[string]any {
		rq := relayedRequest(op, origin, nil, nil)
		rq["args"] = args
		return rq
	}
	boundKey := proto.Origin{Kind: proto.OriginAPIKey, UserID: ownerA, KeyID: "key-bound", KeyBoundWorkerID: peerWorker,
		SourceWorkerID: peerWorker, SourceWorkerFP: "fp-" + peerWorker, SourceWorkerOwnerID: ownerB}
	fromWorkers := map[string]proto.Origin{
		"a peer's session":   workerSession(peerWorker, ownerB, "agent"),
		"its own session":    workerSession(selfWorker, ownerA, "own"),
		"its own call":       *workerOrigin(selfWorker, "fp-"+selfWorker, ownerA),
		"a peer's bound key": boundKey,
	}

	for _, callSign := range []bool{true, false} {
		for _, signs := range []bool{true, false} {
			r := newVerifyRig(t, callSign, func(m *policymap.Map) { m.Peers[0].SignsCalls = signs })
			for name, origin := range fromWorkers {
				if typ, code := r.serve(unsigned(ops.OpPipeSend, origin, pipeArgs())); typ != proto.TypeError || code != proto.CodeCallerProofRequired {
					t.Errorf("%s (call_sign_v1 %v, signs_calls %v): %s %s, want caller_proof_required", name, callSign, signs, typ, code)
				}
			}
			if n := len(r.ex.requests()); n != 0 {
				t.Errorf("call_sign_v1 %v, signs_calls %v: the executor got %d unsigned requests", callSign, signs, n)
			}
		}
	}

	t.Run("the legacy model", func(t *testing.T) {
		r := newVerifyRig(t, true, nil)
		r.l = &Link{Welcome: HubWelcome{WorkerID: selfWorker, CallSignV1: true}, key: r.self}
		for name, origin := range fromWorkers {
			if typ, code := r.serve(unsigned(ops.OpPipeSend, origin, pipeArgs())); typ != proto.TypeError || code != proto.CodeCallerProofRequired {
				t.Errorf("%s: %s %s, want caller_proof_required", name, typ, code)
			}
		}
		if n := len(r.ex.requests()); n != 0 {
			t.Errorf("the executor got %d unsigned requests", n)
		}
	})

	t.Run("a Worker the map does not list", func(t *testing.T) {
		r := newVerifyRig(t, true, nil)
		stranger := workerSession(otherWorker, ownerB, "agent")
		if typ, code := r.serve(unsigned(ops.OpPipeSend, stranger, pipeArgs())); typ != proto.TypeError || code != proto.CodeForbidden {
			t.Fatalf("%s %s, want forbidden", typ, code)
		}
	})

	t.Run("requests that need no proof", func(t *testing.T) {
		r := newVerifyRig(t, true, func(m *policymap.Map) {
			m.Users[0].Keys = []policymap.Key{{KeyID: "key-free", Name: "free", Actions: []ops.Action{ops.ActionRead}}}
		})
		hub := *workerOrigin(selfWorker, "fp-"+selfWorker, ownerA)
		if typ, code := r.serve(unsigned(ops.OpWorkerUsage, hub, map[string]any{"worker_id": selfWorker})); typ != proto.TypeOpResult {
			t.Fatalf("the Hub's own request: %s %s", typ, code)
		}
		user := proto.Origin{Kind: proto.OriginUser, UserID: ownerA}
		if typ, code := r.serve(unsigned(ops.OpSessionsList, user, map[string]any{})); typ != proto.TypeOpResult {
			t.Fatalf("a person: %s %s", typ, code)
		}
		key := proto.Origin{Kind: proto.OriginAPIKey, UserID: ownerA, KeyID: "key-free"}
		if typ, code := r.serve(unsigned(ops.OpSessionsList, key, map[string]any{})); typ != proto.TypeOpResult {
			t.Fatalf("an unbound API key: %s %s", typ, code)
		}
		// A signed peer's request still runs.
		_, rq := r.peerPipeSend("hi")
		if typ, code := r.serve(rq); typ != proto.TypeOpResult {
			t.Fatalf("a signed peer's request: %s %s", typ, code)
		}
	})
}
