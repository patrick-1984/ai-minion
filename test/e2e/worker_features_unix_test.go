//go:build e2e && unix

package e2e

import (
	"crypto/rand"
	"encoding/json"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// productionFeatures returns base with the features that the connector
// module of a production Worker adds (internal/worker/agent/mod_connector.go):
// policy.map (epic E4) and call.sign (epic E5). A Worker of this release
// signs its calls and, as a target, verifies the caller's proof with the
// key its access map lists; since epic E5/2 it refuses a Worker's request
// without one, so a test Worker that plays a Worker of this release
// announces both.
func productionFeatures(base func() []string) func() []string {
	return func() []string {
		var f []string
		if base != nil {
			f = base()
		}
		return proto.NormaliseFeatures(append(f, proto.FeaturePolicyMap, proto.FeatureCallSign))
	}
}

// signedArgs signs a call of op from the session source of the Worker
// caller, whose identity key is key, with the arguments args, as the call
// client of a Worker of this release signs it (internal/worker/agent/call.go):
// a call that can reach a Worker carries the proof over the bytes of its
// arguments, the operation, the calling session and the target Worker the
// arguments name (target.worker_id or worker_id, else the caller itself). It
// returns the argument bytes the proof signs, and no proof for a call the Hub
// answers itself. A target given as text is not resolved here: the tests that
// sign by hand name their targets as objects.
func signedArgs(key *identity.Key, caller, op, source string, args json.RawMessage) (json.RawMessage, *proto.CallerProof, error) {
	row, ok := ops.LookupCallers(op)
	if !ok || row.HubAnswers || row.Target == ops.TargetFromInner {
		return args, nil, nil
	}
	b, err := proto.CallArgsBytes(args)
	if err != nil {
		return nil, nil, err
	}
	var a struct {
		Target   json.RawMessage `json:"target"`
		WorkerID json.RawMessage `json:"worker_id"`
	}
	_ = json.Unmarshal(b, &a)
	target := caller
	switch row.Target {
	case ops.TargetFromTarget:
		var t struct {
			WorkerID string `json:"worker_id"`
		}
		if json.Unmarshal(a.Target, &t) == nil && t.WorkerID != "" {
			target = t.WorkerID
		}
	case ops.TargetFromWorkerID, ops.TargetFromRequest:
		var id string
		if json.Unmarshal(a.WorkerID, &id) == nil && id != "" {
			target = id
		}
	}
	nonce := make([]byte, proto.CallProofNonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, err
	}
	data, err := proto.CallProofData(caller, target, op, source, b, nonce)
	if err != nil {
		return nil, nil, err
	}
	sig, err := key.Sign(identity.PurposeCallProof, data)
	if err != nil {
		return nil, nil, err
	}
	p, err := proto.NewCallerProof(nonce, sig)
	if err != nil {
		return nil, nil, err
	}
	return b, &p, nil
}
