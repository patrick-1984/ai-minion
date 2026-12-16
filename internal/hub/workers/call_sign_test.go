package workers

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// signCall returns the arguments in the form of the call frame and the proof
// of key over them, as a Worker that signs its calls makes them.
func signCall(t *testing.T, key *identity.Key, caller, target, op, source string, args any) (json.RawMessage, proto.CallerProof) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	b, err := proto.CallArgsBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, proto.CallProofNonceLen)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	data, err := proto.CallProofData(caller, target, op, source, b, nonce)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := key.Sign(identity.PurposeCallProof, data)
	if err != nil {
		t.Fatal(err)
	}
	p, err := proto.NewCallerProof(nonce, sig)
	if err != nil {
		t.Fatal(err)
	}
	return b, p
}

// checkRelayed checks that req is the request of a signed call as a target
// that verifies callers gets it: no args, the proof p unchanged with exactly
// the bytes args, which verify with key for the caller, the target, the
// operation of the request and the calling session. It returns the Hub-owned
// members of the request.
func checkRelayed(t *testing.T, req OpRequest, key *identity.Key, caller, target, source string, args json.RawMessage, p proto.CallerProof) map[string]json.RawMessage {
	t.Helper()
	if len(req.Args) != 0 {
		t.Fatalf("a signed request carries args: %s", req.Args)
	}
	if req.Caller == nil || req.Caller.V != proto.CallProofV1 || req.Caller.Nonce != p.Nonce || req.Caller.Sig != p.Sig {
		t.Fatalf("caller = %+v, want the proof %+v", req.Caller, p)
	}
	nonce, sig, got, err := req.Caller.Decode()
	if err != nil || !bytes.Equal(got, args) {
		t.Fatalf("the relayed arguments are %q (%v), want the caller's bytes %q", got, err, args)
	}
	data, err := proto.CallProofData(caller, target, req.Op, source, got, nonce)
	if err != nil {
		t.Fatal(err)
	}
	if err := identity.Verify(key.Public(), identity.PurposeCallProof, data, sig); err != nil {
		t.Fatalf("the relayed proof does not verify at the target: %v", err)
	}
	hub := map[string]json.RawMessage{}
	if err := json.Unmarshal(req.HubArgs, &hub); err != nil {
		t.Fatalf("hub_args = %s: %v", req.HubArgs, err)
	}
	return hub
}

// TestCallRelayWelcome: the welcome states call_sign_v1 to a Worker that
// announced call.sign, and to no other Worker.
func TestCallRelayWelcome(t *testing.T) {
	h := newTestHub(t, nil)
	owner := seedUser(t, h.st, "alice", false)
	signer, plain := newKey(t), newKey(t)
	h.enrol(signer, owner, "alice-signer")
	h.enrol(plain, owner, "alice-plain")

	if w := h.dialMapped(t, signer, proto.FeatureCallSign); !w.welcome.CallSignV1 {
		t.Fatalf("welcome of a Worker that announced call.sign = %+v", w.welcome)
	}
	if w := h.dialMapped(t, plain, proto.FeaturePolicyMap); w.welcome.CallSignV1 {
		t.Fatal("call_sign_v1 is stated to a Worker that did not announce call.sign")
	}
}

// TestCallRelayPipeSend: a signed pipe_send over a real call stream reaches a
// target that announced call.sign with the proof and the caller's argument
// bytes unchanged (characters that the frame codec escapes included), the
// message id the Hub stored in hub_args (not the one the caller put into its
// arguments) and no args; the target verifies the proof. A target that did
// not announce the feature gets the request as before. A retry with a new
// proof is answered from the stored answer: nothing is relayed.
func TestCallRelayPipeSend(t *testing.T) {
	key := newKey(t)
	for _, verifies := range []bool{true, false} {
		t.Run("target verifies="+strconv.FormatBool(verifies), func(t *testing.T) {
			features := allFeatures()
			if verifies {
				features = append(features, proto.FeatureCallSign)
			}
			w := newWorld(t)
			pi1 := w.connectWith(t, wAlicePi1, features)
			// A self call (K3): pi-1 sends to its own session.
			args := map[string]any{"request_id": ops.NewUUIDv7(), "target": target(wAlicePi1, "minion-1"),
				"text": "<run> the tests & report   back", "message_id": 99}
			raw, proof := signCall(t, key, wAlicePi1.ID, wAlicePi1.ID, ops.OpPipeSend, "", args)
			req := request(ops.OpPipeSend, raw, "")
			req["caller"] = proof
			code, res := pi1.callFrame(t, req)
			var wr ops.WriteResult
			if code != "" || json.Unmarshal(res, &wr) != nil || wr.Outcome != ops.OutcomeDelivered {
				t.Fatalf("signed pipe_send: code %q, result %s", code, res)
			}
			reqs := pi1.requests()
			if len(reqs) != 1 || reqs[0].Op != ops.OpPipeSend || reqs[0].RequestID != args["request_id"] {
				t.Fatalf("pi-1 received %+v", reqs)
			}
			rq := reqs[0]
			if verifies {
				hub := checkRelayed(t, rq, key, wAlicePi1.ID, wAlicePi1.ID, "", raw, proof)
				var id int64
				if len(hub) != 1 || json.Unmarshal(hub["message_id"], &id) != nil || id <= 0 || id == 99 {
					t.Fatalf("hub_args = %s, want the message id the Hub stored", rq.HubArgs)
				}
			} else {
				var a ops.PipeSendArgs
				if rq.Caller != nil || len(rq.HubArgs) != 0 || json.Unmarshal(rq.Args, &a) != nil || a.MessageID <= 0 || a.MessageID == 99 {
					t.Fatalf("a target that does not verify got %+v", rq)
				}
			}

			// A retry: the same request id and arguments with a new proof.
			_, again := signCall(t, key, wAlicePi1.ID, wAlicePi1.ID, ops.OpPipeSend, "", args)
			req = request(ops.OpPipeSend, raw, "")
			req["caller"] = again
			if code, res := pi1.callFrame(t, req); code != "" || json.Unmarshal(res, &wr) != nil || wr.Outcome != ops.OutcomeDelivered {
				t.Fatalf("retry: code %q, result %s", code, res)
			}
			if n := len(pi1.requests()); n != 1 {
				t.Fatalf("the retry was relayed: %d requests", n)
			}
		})
	}
}

// TestCallRelayOutsideSignerBytes: a caller that signs valid JSON bytes the
// Go encoder would write differently (space between members, members out of
// order, a literal <, > and &, a \u escape, U+2028) reaches the target with
// exactly those bytes, and the proof verifies there (finding D14): the relay
// passes the signed bytes through unchanged.
func TestCallRelayOutsideSignerBytes(t *testing.T) {
	key := newKey(t)
	w := newWorld(t)
	pi1 := w.connectWith(t, wAlicePi1, append(allFeatures(), proto.FeatureCallSign))
	id := ops.NewUUIDv7()
	raw := json.RawMessage(`{ "text" : "<run> the tests & caf\u00e9 \u2028 > done",` + "\n\t" +
		`"target":{"session_name":"minion-1", "worker_id":"` + wAlicePi1.ID + `"},  "request_id":"` + id + `" }`)
	if !json.Valid(raw) {
		t.Fatalf("test arguments are not JSON: %s", raw)
	}
	if again, _ := json.Marshal(raw); bytes.Equal(again, raw) {
		t.Fatal("the test arguments do not change under re-encoding; the test proves nothing")
	}
	nonce := make([]byte, proto.CallProofNonceLen)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	data, err := proto.CallProofData(wAlicePi1.ID, wAlicePi1.ID, ops.OpPipeSend, "", raw, nonce)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := key.Sign(identity.PurposeCallProof, data)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := proto.NewCallerProof(nonce, sig)
	if err != nil {
		t.Fatal(err)
	}
	pb, _ := json.Marshal(proof)
	// The caller's frame as an outside signer writes it, byte for byte.
	frame := `{"type":"` + proto.TypeOpRequest + `","op":"` + ops.OpPipeSend + `","request_id":"` + ops.NewUUIDv7() +
		`","args":` + string(raw) + `,"caller":` + string(pb) + `}`
	code, res := pi1.callFrame(t, proto.EncodedFrame(frame))
	var wr ops.WriteResult
	if code != "" || json.Unmarshal(res, &wr) != nil || wr.Outcome != ops.OutcomeDelivered {
		t.Fatalf("signed pipe_send: code %q, result %s", code, res)
	}
	reqs := pi1.requests()
	if len(reqs) != 1 {
		t.Fatalf("pi-1 received %+v", reqs)
	}
	checkRelayed(t, reqs[0], key, wAlicePi1.ID, wAlicePi1.ID, "", raw, proof)
}

// TestCallRelayHubMembers: hub_args holds the members the Hub set, also on
// the members of the caller's own arguments: a send_text under a Message
// grant is sent as a prompt with agent_only and submit of the Hub, while the
// caller's bytes stay as they were. An operation without Hub members gets an
// empty hub_args. A proof that cannot be relayed is refused for a target that
// verifies, with nothing sent, and not looked at for a target that does not.
func TestCallRelayHubMembers(t *testing.T) {
	key := newKey(t)
	r := newSCRig(t)
	r.targetOnline(proto.NormaliseFeatures([]string{proto.FeatureSendTextAgentOnly, proto.FeatureCallSign})...)
	r.grants.setDirect(wAlicePi1.ID, "agent", aliceGrant(authz.LevelMessage))

	args := map[string]any{"request_id": ops.NewUUIDv7(), "target": grantedBuild, "text": "hi"}
	raw, proof := signCall(t, key, wAlicePi1.ID, wAlicePi2.ID, ops.OpSendText, "agent", args)
	req := scRequest(ops.OpSendText, raw, "", "agent")
	req["caller"] = proof
	frames, sent := r.call(t, wAlicePi1.ID, req, ops.WriteResult{Outcome: ops.OutcomeDelivered})
	var wr ops.WriteResult
	resultOf(t, frames, &wr)
	rq := sent.request(t)
	hub := checkRelayed(t, rq, key, wAlicePi1.ID, wAlicePi2.ID, "agent", raw, proof)
	if len(hub) != 2 || string(hub["agent_only"]) != "true" || string(hub["submit"]) != "true" {
		t.Fatalf("hub_args = %s, want agent_only and submit of the prompt", rq.HubArgs)
	}
	if rq.RequestID != args["request_id"] || !rq.Actions.Permits(ops.ActionOperate) || rq.Origin.SourceSession != "agent" {
		t.Fatalf("request = %+v", rq)
	}

	// No Hub members: an empty hub_args.
	snap := map[string]any{"target": grantedBuild}
	raw, proof = signCall(t, key, wAlicePi1.ID, wAlicePi2.ID, ops.OpSessionSnapshot, "agent", snap)
	req = scRequest(ops.OpSessionSnapshot, raw, "", "agent")
	req["caller"] = proof
	frames, sent = r.call(t, wAlicePi1.ID, req, map[string]any{})
	var res ops.SessionSnapshotResult
	resultOf(t, frames, &res)
	rq = sent.request(t)
	if hub := checkRelayed(t, rq, key, wAlicePi1.ID, wAlicePi2.ID, "agent", raw, proof); len(hub) != 0 || string(rq.HubArgs) != "{}" {
		t.Fatalf("hub_args = %s, want {}", rq.HubArgs)
	}

	// A proof that cannot be relayed (a signature of another length) is
	// refused at the Hub's gate, before any target: one that verifies, and
	// one that does not and would get no proof.
	bad := proof
	bad.Sig = bad.Sig[:20]
	req = scRequest(ops.OpSessionSnapshot, raw, "", "agent")
	req["caller"] = bad
	for _, verifies := range []bool{true, false} {
		if !verifies {
			r.targetOnline(proto.FeatureSendTextAgentOnly)
		}
		frames, sent = r.call(t, wAlicePi1.ID, req, map[string]any{})
		if c := errCodeOf(t, frames); c != proto.CodeCallerProofInvalid {
			t.Fatalf("an unusable proof (target verifies %t): %q, want caller_proof_invalid", verifies, c)
		}
		sent.mu.Lock()
		written := len(sent.written)
		sent.mu.Unlock()
		if written != 0 {
			t.Fatalf("%d frames were sent for an unusable proof (target verifies %t)", written, verifies)
		}
	}
}

// TestCallRelayMasterLane: a signed call on the master lane reaches a target
// that verifies with the proof and the bytes of the arguments of the
// envelope, and with agent_only and submit of the Hub in hub_args.
func TestCallRelayMasterLane(t *testing.T) {
	key := newKey(t)
	r := newMasterRig(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	r.endNomination(t)
	r.verifiedGrant(t, "first") // Message: read and message, no operate
	r.backend.on.Features = proto.NormaliseFeatures([]string{proto.FeatureSendTextAgentOnly, proto.FeatureCallSign})
	close(r.backend.goOn)
	close(r.stream.release)

	c := r.call(ops.OpSendText)
	args := ops.SendTextArgs{WriteArgs: ops.WriteArgs{RequestID: c.RequestID},
		Target: ops.Target{WorkerID: r.target.ID, SessionName: "build"}, Text: "Run the tests", Submit: true}
	raw, proof := signCall(t, key, r.source.ID, r.target.ID, ops.OpSendText, "prepared", args)
	c.Master.Arguments, c.Caller = raw, &proof
	out, err := r.master.runMasterCall(ctx, c)
	if w, ok := out.(ops.WriteResult); err != nil || !ok || w.Outcome != ops.OutcomeDelivered {
		t.Fatalf("a signed prompt on the master lane = %+v, %v", out, err)
	}
	rq := r.stream.request(t)
	hub := checkRelayed(t, rq, key, r.source.ID, r.target.ID, "prepared", raw, proof)
	if len(hub) != 2 || string(hub["agent_only"]) != "true" || string(hub["submit"]) != "true" {
		t.Fatalf("hub_args = %s, want agent_only and submit", rq.HubArgs)
	}
	if rq.Origin.SourceProof != proto.OriginProofVerified || rq.RequestID != c.RequestID {
		t.Fatalf("request = %+v", rq)
	}
}

// TestCallRelayTargetResolve: target_resolve answers, on the call stream, the
// resolution of a target given as text that every call of that stream gets:
// its own Worker for the Worker identity, the Workers of the key's owner for a
// bound key, the targets of a nomination for a nominated session. A Worker
// out of reach is not found, a target object is refused, and no Worker is
// asked.
func TestCallRelayTargetResolve(t *testing.T) {
	r := newSCRig(t)
	r.grants.grantTargets(wRootLab.ID, "boss", gAlicePi2, gBobBuild)
	cases := []struct {
		name, worker, key, source string
		target                    any
		want                      ops.Target
		code                      proto.Code
	}{
		{"own identity, own Worker, with pane", wAlicePi1.ID, "", "", "pi-1:main:0.1",
			ops.Target{WorkerID: wAlicePi1.ID, SessionName: "main", Pane: "0.1"}, ""},
		{"own identity, another Worker of the owner", wAlicePi1.ID, "", "", "pi-2:main", ops.Target{}, proto.CodeTargetNotFound},
		{"bound key", wAlicePi1.ID, keyBoundPi1, "", "pi-2:main", ops.Target{WorkerID: wAlicePi2.ID, SessionName: "main"}, ""},
		{"nominated session: among its targets", wRootLab.ID, "", "boss", "pi-1:build",
			ops.Target{WorkerID: wBobPi1.ID, SessionName: "build"}, ""},
		{"foreign Worker", wAlicePi1.ID, keyBoundPi1, "", "box:main", ops.Target{}, proto.CodeTargetNotFound},
		{"target object", wAlicePi1.ID, "", "", ops.Target{WorkerID: wAlicePi2.ID, SessionName: "main"}, ops.Target{}, proto.CodeInvalidArgument},
		{"no target", wAlicePi1.ID, "", "", nil, ops.Target{}, proto.CodeInvalidArgument},
	}
	for _, c := range cases {
		args := map[string]any{}
		if c.target != nil {
			args["target"] = c.target
		}
		frames, _ := r.call(t, c.worker, scRequest(ops.OpTargetResolve, args, c.key, c.source), nil)
		if c.code != "" {
			if got := errCodeOf(t, frames); got != c.code {
				t.Errorf("%s: %q, want %q", c.name, got, c.code)
			}
			continue
		}
		var got ops.Target
		resultOf(t, frames, &got)
		if got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	if n := r.be.openCount(); n != 0 {
		t.Fatalf("%d op streams were opened", n)
	}
}

// TestCallRelayHubAnswered: a call the Hub answers itself uses no proof: with
// a proof it is answered as without one, and no Worker is asked.
func TestCallRelayHubAnswered(t *testing.T) {
	key := newKey(t)
	r := newSCRig(t)
	r.grants.grantTargets(wRootLab.ID, "boss", gAlicePi2)
	signed := func(op, worker, source string, args any) map[string]any {
		raw, proof := signCall(t, key, worker, worker, op, source, args)
		req := scRequest(op, raw, "", source)
		req["caller"] = proof
		return req
	}
	frames, _ := r.call(t, wRootLab.ID, signed(ops.OpWorkersList, wRootLab.ID, "boss", map[string]any{}), nil)
	var list ops.WorkersListResult
	resultOf(t, frames, &list)
	if len(list.Workers) == 0 {
		t.Fatal("workers_list answered nothing")
	}
	frames, _ = r.call(t, wAlicePi1.ID, signed(ops.OpTargetResolve, wAlicePi1.ID, "", map[string]any{"target": "pi-1:main"}), nil)
	var tgt ops.Target
	resultOf(t, frames, &tgt)
	if tgt.WorkerID != wAlicePi1.ID {
		t.Fatalf("target_resolve = %+v", tgt)
	}
	if n := r.be.openCount(); n != 0 {
		t.Fatalf("%d op streams were opened", n)
	}

	pr := newCallRig(t, nil)
	args := map[string]any{"target": map[string]any{"worker_id": wAlicePi1.ID, "session_name": "minion-1"}}
	raw, proof := signCall(t, key, wAlicePi1.ID, wAlicePi1.ID, ops.OpPipeRead, "", args)
	req := request(ops.OpPipeRead, raw, "")
	req["caller"] = proof
	if typ, body := lastFrame(t, pr.call(t, wAlicePi1.ID, req)); typ != proto.TypeOpResult {
		t.Fatalf("signed pipe_read: %s", body)
	}
	if n := pr.rt.count(); n != 0 {
		t.Fatalf("pipe_read was routed %d times", n)
	}
}

// TestCallRelaySignsCalls: the access map lists a peer with signs_calls from
// the features of its connection the registry admitted last: a connection
// that changes it gives the other Workers a new map, in either direction.
func TestCallRelaySignsCalls(t *testing.T) {
	f := newMapFixture(t, 0)
	h := f.h
	// c may call a: a direct grant of its session main.
	cKey := newKey(t)
	c := h.enrol(cKey, f.owner, "alice-c")
	if _, err := h.st.PutSessionGrant(t.Context(), store.SessionGrantRow{SourceWorkerID: c.ID, SourceSession: "main",
		TargetWorkerID: f.a.ID, Level: 1, Authority: store.GrantAuthorityOwner, SourceOwnerID: f.owner, TargetOwnerID: f.owner},
		0, store.GrantWrite{ActorID: f.owner}); err != nil {
		t.Fatal(err)
	}
	signs := func(m policymap.Map) bool {
		t.Helper()
		for _, p := range m.Peers {
			if p.WorkerID == c.ID {
				return p.SignsCalls
			}
		}
		t.Fatalf("c is not a peer of a: %+v", m.Peers)
		return false
	}
	a := h.dialMapped(t, f.aKey, proto.FeaturePolicyMap)
	m1, st := a.nextMap()
	if signs(m1) {
		t.Fatal("c signs before it connected")
	}
	a.ack(st, m1.Serial)

	cw := h.dialMapped(t, cKey, proto.FeatureCallSign)
	if !cw.welcome.CallSignV1 {
		t.Fatalf("welcome of c = %+v", cw.welcome)
	}
	m2, st := a.nextMap()
	if m2.Serial <= m1.Serial || !signs(m2) {
		t.Fatalf("after c connected with call.sign: serial %d after %d, signs_calls %t", m2.Serial, m1.Serial, signs(m2))
	}
	a.ack(st, m2.Serial)

	// c comes back as a build that does not sign.
	_ = cw.sess.Close()
	eventually(t, "c to be offline", func() bool { return !h.svc.Registry().IsOnline(c.ID) })
	cw = h.dialMapped(t, cKey)
	if cw.welcome.CallSignV1 {
		t.Fatal("call_sign_v1 is stated to a Worker that no longer announces call.sign")
	}
	m3, st := a.nextMap()
	if m3.Serial <= m2.Serial || signs(m3) {
		t.Fatalf("after c reconnected without call.sign: serial %d after %d, signs_calls %t", m3.Serial, m2.Serial, signs(m3))
	}
	a.ack(st, m3.Serial)
}

// signsStore is an AccessMapStore whose MarkPolicy counts the marks and fails
// while fail is set.
type signsStore struct {
	marks int
	fail  bool
	// during, when set, runs inside the next mark before it commits.
	during func()
}

func (s *signsStore) AccessMapFacts(context.Context) (store.AccessMapFacts, error) {
	return store.AccessMapFacts{}, nil
}

func (s *signsStore) MarkPolicy(context.Context, bool, ...string) error {
	if s.during != nil {
		s.during()
	}
	if s.fail {
		return errors.New("store write failed")
	}
	s.marks++
	return nil
}

func (s *signsStore) SetPolicyObserver(store.PolicyObserver) {}

// admitMark admits a connection of workerID with signs in p and makes the
// mark it needs, if any.
func admitMark(t *testing.T, p *policyPush, workerID string, signs bool) error {
	t.Helper()
	if mark := p.admitSigns(workerID, signs); mark != nil {
		return mark(t.Context())
	}
	return nil
}

// TestCallRelaySignsAdmitted: signs_calls is the value of the connection the
// registry admitted last; a handshake that is not admitted changes nothing,
// and a value that does not change marks nothing.
func TestCallRelaySignsAdmitted(t *testing.T) {
	st := &signsStore{}
	p := newPolicyPush(st, slog.New(slog.DiscardHandler))
	if err := admitMark(t, p, "w", false); err != nil || p.signsCalls("w") || st.marks != 0 {
		t.Fatalf("a first connection that does not sign: %v, signs %t, marks %d", err, p.signsCalls("w"), st.marks)
	}
	if err := admitMark(t, p, "w", true); err != nil || !p.signsCalls("w") || st.marks != 1 {
		t.Fatalf("a connection that signs: %v, signs %t, marks %d", err, p.signsCalls("w"), st.marks)
	}
	if err := admitMark(t, p, "w", true); err != nil || st.marks != 1 {
		t.Fatalf("the same value marked again: %v, marks %d", err, st.marks)
	}
	if err := admitMark(t, p, "w", false); err != nil || p.signsCalls("w") || st.marks != 2 {
		t.Fatalf("a connection that does not sign: %v, signs %t, marks %d", err, p.signsCalls("w"), st.marks)
	}
}

// TestCallRelaySignsRemark: a mark that fails is made by the next admitted
// connection, even one that does not change signs_calls, and a mark that
// began before a later one failed does not clear it.
func TestCallRelaySignsRemark(t *testing.T) {
	st := &signsStore{}
	p := newPolicyPush(st, slog.New(slog.DiscardHandler))
	st.fail = true
	if err := admitMark(t, p, "w", true); err == nil {
		t.Fatal("the failed mark was not reported")
	}
	st.fail = false
	if err := admitMark(t, p, "x", false); err != nil || st.marks != 1 {
		t.Fatalf("the next connection did not mark: %v, marks %d", err, st.marks)
	}
	if err := admitMark(t, p, "x", false); err != nil || st.marks != 1 {
		t.Fatalf("marked again after the repair: %v, marks %d", err, st.marks)
	}
	// A mark that began before a later one failed, and succeeds after it,
	// leaves the repair to the next connection.
	older := p.admitSigns("w", false)
	st.during = func() {
		st.during, st.fail = nil, true
		if err := admitMark(t, p, "y", true); err == nil {
			t.Error("the failed mark was not reported")
		}
		st.fail = false
	}
	if err := older(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !p.signsRemark {
		t.Fatal("an older mark cleared the repair of a newer failure")
	}
}

// TestCallRelayProofRefusalAudit: the Hub's write audit records a caller
// proof refusal of the target as any other error of the target ("failed");
// "denied" stays the Hub's own forbidden and not_found.
func TestCallRelayProofRefusalAudit(t *testing.T) {
	for _, c := range []proto.Code{proto.CodeCallerProofRequired, proto.CodeCallerProofInvalid, proto.CodeCallerProofReplayed} {
		if got := writeAuditOutcome(nil, proto.NewError(c, "")); got != "failed" {
			t.Fatalf("%s: %q, want failed", c, got)
		}
	}
	if got := writeAuditOutcome(nil, proto.NewError(proto.CodeForbidden, "")); got != "denied" {
		t.Fatalf("forbidden: %q", got)
	}
}

// TestCallRelayOwnEnd: the admission of a signed file transfer carries the
// proof of the call with the caller's argument bytes, for the caller's end;
// an unsigned call and any other result get nothing.
func TestCallRelayOwnEnd(t *testing.T) {
	key := newKey(t)
	args := map[string]any{"target": target(wAlicePi1, "main"), "path": "a.txt"}
	raw, proof := signCall(t, key, wAlicePi1.ID, wAlicePi2.ID, ops.OpFilePull, "main", args)
	adm := ops.FileTransferResult{Stage: ops.FileStageAdmitted, TransferID: ops.NewUUIDv7()}
	out, err := newCallerRelay(&proof, raw, "main").ownEnd(adm)
	if err != nil {
		t.Fatal(err)
	}
	got := out.(ops.FileTransferResult)
	nonce, sig, b, err := got.Caller.Decode()
	if err != nil || !bytes.Equal(b, raw) || got.TransferID != adm.TransferID {
		t.Fatalf("admission %+v: %v", got, err)
	}
	if n, s, _ := proof.Decode(); !bytes.Equal(n, nonce) || !bytes.Equal(s, sig) {
		t.Fatal("the relayed proof is not the proof of the call")
	}
	if out, _ := (*callerRelay)(nil).ownEnd(adm); out.(ops.FileTransferResult).Caller != nil {
		t.Fatal("an unsigned call got a proof")
	}
	if out, _ := newCallerRelay(&proof, raw, "main").ownEnd(ops.WriteResult{Outcome: ops.OutcomeDelivered}); out.(ops.WriteResult).Outcome != ops.OutcomeDelivered {
		t.Fatalf("another result was changed: %+v", out)
	}
}

// TestCallRelayOwnEndOutsideSignerBytes: the admission of a signed file
// transfer reaches the caller's end with the argument bytes the caller signed,
// byte for byte, also when the caller's encoder wrote them differently from
// the Go encoder (space, a literal & < >, U+2028), and the proof verifies
// there; encoding the admission as an ordinary result would rewrite them.
func TestCallRelayOwnEndOutsideSignerBytes(t *testing.T) {
	key := newKey(t)
	raw := []byte(`{ "path" : "notes & <draft> ` + " " + `.txt",` + "\n\t" +
		`"target":{"session_name":"main", "worker_id":"` + wAlicePi1.ID + `"} }`)
	if again, _ := json.Marshal(json.RawMessage(raw)); bytes.Equal(again, raw) {
		t.Fatal("the test arguments do not change under re-encoding; the test proves nothing")
	}
	nonce := make([]byte, proto.CallProofNonceLen)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	data, err := proto.CallProofData(wAlicePi2.ID, wAlicePi1.ID, ops.OpFilePull, "main", raw, nonce)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := key.Sign(identity.PurposeCallProof, data)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := proto.NewCallerProof(nonce, sig)
	if err != nil {
		t.Fatal(err)
	}
	adm := ops.FileTransferResult{Stage: ops.FileStageAdmitted, TransferID: ops.NewUUIDv7(), LegPath: "/files/leg?a=1&b=2"}
	out, err := newCallerRelay(&proof, raw, "main").ownEnd(adm)
	if err != nil {
		t.Fatal(err)
	}
	// verifies reports whether the caller's end, reading the frame body as
	// the frame codec wrote it, verifies the relayed proof.
	verifies := func(frame any) bool {
		t.Helper()
		body, err := proto.EncodeFrame(proto.StreamFrameLimit, frame)
		if err != nil {
			t.Fatal(err)
		}
		var f struct {
			Result struct {
				ops.FileTransferResult
			} `json:"result"`
		}
		if err := json.Unmarshal(body[4:], &f); err != nil || f.Result.Caller == nil {
			t.Fatalf("result frame %s: %v", body[4:], err)
		}
		if f.Result.TransferID != adm.TransferID || f.Result.LegPath != adm.LegPath {
			t.Fatalf("the admission changed: %+v", f.Result)
		}
		n, s, args, err := f.Result.Caller.Decode()
		if err != nil {
			t.Fatal(err)
		}
		d, err := proto.CallProofData(wAlicePi2.ID, wAlicePi1.ID, ops.OpFilePull, "main", args, n)
		return err == nil && identity.Verify(key.Public(), identity.PurposeCallProof, d, s) == nil
	}
	b, err := resultJSON(out)
	if err != nil {
		t.Fatal(err)
	}
	if !verifies(opResultFrame(b)) {
		t.Fatal("the caller's end does not verify the relayed proof")
	}
	if verifies(map[string]any{"type": proto.TypeOpResult, "result": out}) {
		t.Fatal("an ordinary encoding keeps the bytes; the test proves nothing")
	}
	// Any other result is encoded as before.
	wr := ops.WriteResult{Outcome: ops.OutcomeDelivered}
	if b, err := resultJSON(wr); err != nil || !json.Valid(b) {
		t.Fatalf("another result: %s, %v", b, err)
	}
}
