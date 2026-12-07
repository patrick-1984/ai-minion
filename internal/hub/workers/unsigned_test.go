package workers

import (
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Test Workers sign their calls as Workers of this release do (epic E5/2):
// the Hub relays no call that can reach a Worker without a caller proof. The
// Hub does not verify the proof (the target does), and the targets of these
// tests do not announce call.sign, so they get the request without it: a
// well-formed proof of a random nonce is enough here. A test whose target
// verifies signs the call properly (signCall, call_sign_test.go).

// testCallerProof returns a well-formed caller proof under a new nonce,
// signed with a throwaway key over that nonce.
func testCallerProof() proto.CallerProof {
	key, err := identity.GenerateKey()
	if err != nil {
		panic(err)
	}
	nonce := make([]byte, proto.CallProofNonceLen)
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	sig, err := key.Sign(identity.PurposeCallProof, nonce)
	if err != nil {
		panic(err)
	}
	p, err := proto.NewCallerProof(nonce, sig)
	if err != nil {
		panic(err)
	}
	return p
}

// withCallerProof gives the call frame m a caller proof when its operation
// can reach a Worker (proofRequired), as a Worker that signs its calls does;
// a frame that has one keeps it.
func withCallerProof(m map[string]any) map[string]any {
	op, _ := m["op"].(string)
	if _, ok := m["caller"]; !ok && proofRequired(op) {
		m["caller"] = testCallerProof()
	}
	return m
}

// signedCall gives the master call c a caller proof when the operation it
// carries can reach a Worker.
func signedCall(c Call) Call {
	if c.Caller == nil && c.Master != nil && proofRequired(c.Master.Operation) {
		p := testCallerProof()
		c.Caller = &p
	}
	return c
}

// TestUnsignedRefused: the Hub does not relay a Worker's call that can reach
// a Worker and carries no caller proof; it answers caller_proof_required and
// names the update of the calling Worker, on the call stream and as the
// operation of a master call. Calls the Hub answers itself need no proof, and
// the same calls with a proof are relayed.
func TestUnsignedRefused(t *testing.T) {
	t.Run("call stream", func(t *testing.T) {
		w := newWorld(t, wAlicePi1, wAlicePi2)
		sender, receiver := w.workers[wAlicePi2.ID], w.workers[wAlicePi1.ID]
		args := map[string]any{"request_id": ops.NewUUIDv7(), "target": "pi-1:minion-1", "text": "hi"}
		code, _ := sender.callFrame(t, unsignedRequest(ops.OpPipeSend, args, keyBoundPi2))
		if code != proto.CodeCallerProofRequired {
			t.Fatalf("an unsigned pipe_send: %q, want caller_proof_required", code)
		}
		if n := len(receiver.requests()); n != 0 {
			t.Fatalf("the Hub relayed an unsigned call %d times", n)
		}
		// With its proof the same call is relayed.
		args["request_id"] = ops.NewUUIDv7()
		if code, _ := sender.callFrame(t, request(ops.OpPipeSend, args, keyBoundPi2)); code != "" {
			t.Fatalf("a signed pipe_send: %q", code)
		}
		if n := len(receiver.requests()); n != 1 {
			t.Fatalf("the signed call reached the target %d times, want 1", n)
		}
	})

	t.Run("the answer names the update", func(t *testing.T) {
		r := newCallRig(t, nil)
		args := map[string]any{"request_id": ops.NewUUIDv7(),
			"target": map[string]any{"worker_id": wAlicePi1.ID, "session_name": "minion-1"}, "text": "hi"}
		frames := r.call(t, wAlicePi1.ID, unsignedRequest(ops.OpPipeSend, args, ""))
		_, body := lastFrame(t, frames)
		if code := errCodeOf(t, frames); code != proto.CodeCallerProofRequired {
			t.Fatalf("an unsigned pipe_send: %q, want caller_proof_required", code)
		}
		var f proto.ErrorFrame
		if err := json.Unmarshal(body, &f); err != nil || !strings.Contains(f.Message, "update the calling Worker") {
			t.Fatalf("answer %s does not name the update", body)
		}
		if n := r.rt.count(); n != 0 {
			t.Fatalf("an unsigned pipe_send was routed %d times", n)
		}
		// pipe_read of the Hub's pipe store is answered by the Hub.
		read := map[string]any{"target": map[string]any{"worker_id": wAlicePi1.ID, "session_name": "minion-1"}}
		if typ, body := lastFrame(t, r.call(t, wAlicePi1.ID, unsignedRequest(ops.OpPipeRead, read, ""))); typ != proto.TypeOpResult {
			t.Fatalf("an unsigned pipe_read: %s", body)
		}
	})

	t.Run("calls the Hub answers itself", func(t *testing.T) {
		r := newSCRig(t)
		r.grants.set(t, wRootLab.ID, "boss", gAlicePi2)
		frames, _ := r.call(t, wRootLab.ID, scRequestUnsigned(ops.OpWorkersList, map[string]any{}, "", "boss"), nil)
		var list ops.WorkersListResult
		resultOf(t, frames, &list)
		if len(list.Workers) == 0 {
			t.Fatal("workers_list answered nothing")
		}
		frames, _ = r.call(t, wAlicePi1.ID, scRequestUnsigned(ops.OpTargetResolve, map[string]any{"target": "pi-1:main"}, "", ""), nil)
		var tgt ops.Target
		resultOf(t, frames, &tgt)
		if tgt.WorkerID != wAlicePi1.ID {
			t.Fatalf("target_resolve = %+v", tgt)
		}
	})

	t.Run("master lane", func(t *testing.T) {
		r := newMasterRig(t)
		ctx := t.Context()
		// workers_list is answered by the Hub: no proof needed.
		if _, err := r.master.runMasterCall(ctx, r.unsignedCall(ops.OpWorkersList)); err != nil {
			t.Fatalf("an unsigned workers_list on the master lane: %v", err)
		}
		c := r.prompt(t)
		c.Caller = nil
		if _, err := r.master.runMasterCall(ctx, c); proto.CodeOf(err) != proto.CodeCallerProofRequired {
			t.Fatalf("an unsigned send_text on the master lane: %v, want caller_proof_required", err)
		}
		if r.wrote() {
			t.Fatal("the Hub relayed an unsigned master call")
		}
	})
}
