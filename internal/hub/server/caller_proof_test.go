package server

import (
	"crypto/rand"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// The test Workers of this package call as Workers of this release do (epic
// E5/2): a call that can reach a Worker carries a caller proof, or the Hub
// relays nothing. The Hub does not verify the proof (the target does), and
// the targets here do not announce call.sign, so they get the request
// without it: a well-formed proof of a new nonce is enough.

// callFrame returns the call frame of op with args from the calling session
// source ("" for none), with a caller proof when op can reach a Worker.
func callFrame(t *testing.T, op string, args any, source string) map[string]any {
	t.Helper()
	f := map[string]any{"type": proto.TypeOpRequest, "op": op, "request_id": ops.NewUUIDv7(), "args": args}
	if source != "" {
		f["source_session"] = source
	}
	if r, ok := ops.LookupCallers(op); ok && !r.HubAnswers && r.Target != ops.TargetFromInner {
		f["caller"] = testCallerProof(t)
	}
	return f
}

// testCallerProof returns a well-formed caller proof under a new nonce,
// signed with a throwaway key over that nonce.
func testCallerProof(t *testing.T) proto.CallerProof {
	t.Helper()
	key, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, proto.CallProofNonceLen)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	sig, err := key.Sign(identity.PurposeCallProof, nonce)
	if err != nil {
		t.Fatal(err)
	}
	p, err := proto.NewCallerProof(nonce, sig)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
