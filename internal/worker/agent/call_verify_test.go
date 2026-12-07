package agent

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// A Worker verifies the callers of the Hub's requests (epic E5, change map
// item A8; design 3.5): the device, whether a proof is required, the
// signature over sender, target, operation, calling session and the caller's
// argument bytes, the caller's end of a call with two ends and the replay
// window, before its access map decides the authority. A signed request runs
// with the caller's arguments and the Hub's own members from hub_args only.

var verifyActions = []ops.Action{ops.ActionFileRead, ops.ActionMessage, ops.ActionOperate, ops.ActionRead}

// verifyMap is the map of selfWorker: its own calls may read, message and
// read files; the peer peerWorker, which signs its calls, has the nomination
// of its session "agent" at level control with the flag files_pull; the user
// ownerA may read.
func verifyMap(peer *identity.Key) policymap.Map {
	return policymap.Map{Serial: 1, WorkerID: selfWorker, IssuedAt: 1700000000000,
		Self: policymap.Self{WorkerActions: []ops.Action{ops.ActionFileRead, ops.ActionMessage, ops.ActionRead}},
		Peers: []policymap.Peer{{WorkerID: peerWorker, WorkerPub: identity.B64(peer.Public()), Name: "peer", OwnerID: ownerB, SignsCalls: true,
			Rules: []policymap.Rule{{SourceSession: "agent", Kind: policymap.KindControl, Level: policymap.LevelControl,
				Flags: []ops.RuleFlag{ops.FlagFilesPull}}}}},
		Users: []policymap.User{{UserID: ownerA, Name: "alice", Actions: []ops.Action{ops.ActionRead}, Keys: []policymap.Key{}}},
	}
}

// verifyLink returns a connection of selfWorker in map enforcement that holds
// m (encoded and decoded, as the connector holds an applied map), whose
// identity key is key and whose welcome states call_sign_v1 when callSign.
func verifyLink(t *testing.T, key *identity.Key, callSign bool, m policymap.Map) *Link {
	t.Helper()
	doc, err := policymap.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	held, err := policymap.Decode(doc)
	if err != nil {
		t.Fatal(err)
	}
	l := &Link{Welcome: HubWelcome{WorkerID: selfWorker, CallSignV1: callSign}, key: key, maps: &linkMap{}}
	l.maps.cur.Store(&held)
	return l
}

// verifyRig is a connection of selfWorker in map enforcement served by an op
// server with a recording executor. The local pipe_accept_from accepts the
// Worker itself: only the map and the proofs decide.
type verifyRig struct {
	t    *testing.T
	ex   *fakeExec
	srv  *OpServer
	l    *Link
	self *identity.Key // the Worker's own identity key
	peer *identity.Key // the identity key of peerWorker
}

func newVerifyRig(t *testing.T, callSign bool, mut func(*policymap.Map)) *verifyRig {
	t.Helper()
	r := &verifyRig{t: t, ex: &fakeExec{}, self: signKey(t), peer: signKey(t)}
	p := NewPolicy(nil)
	p.SetWorkerID(selfWorker)
	r.srv = newOpServer(t, r.ex, func(c *OpServerConfig) { c.Policy = p })
	m := verifyMap(r.peer)
	if mut != nil {
		mut(&m)
	}
	r.l = verifyLink(t, r.self, callSign, m)
	return r
}

// serve serves the op.request rq on the rig's connection and returns the type
// of the final frame and, for an error, its code.
func (r *verifyRig) serve(rq map[string]any) (string, proto.Code) {
	r.t.Helper()
	return serveOn(r.t, r.srv, r.l, rq)
}

func serveOn(t *testing.T, srv *OpServer, l *Link, rq map[string]any) (string, proto.Code) {
	t.Helper()
	st := newFakeOpStream(t, rq)
	srv.ServeStream(withLink(context.Background(), l), st)
	types := st.types(t)
	last := types[len(types)-1]
	if last == proto.TypeError {
		return last, st.errorFrame(t).Code
	}
	return last, ""
}

// callProof is what a calling Worker signs for one attempt.
type callProof struct {
	key                        *identity.Key
	purpose                    identity.Purpose
	caller, target, op, source string
	args, nonce                []byte
}

// relayed returns the member caller of the request the Hub relays: the proof
// with the argument bytes it signs.
func (p callProof) relayed(t *testing.T) *proto.RelayedCallerProof {
	t.Helper()
	return p.relayedWith(t, p.args)
}

// relayedWith returns the member caller of the request with the argument
// bytes args in place of the signed ones.
func (p callProof) relayedWith(t *testing.T, args []byte) *proto.RelayedCallerProof {
	t.Helper()
	purpose := p.purpose
	if purpose == "" {
		purpose = identity.PurposeCallProof
	}
	data, err := proto.CallProofData(p.caller, p.target, p.op, p.source, p.args, p.nonce)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := p.key.Sign(purpose, data)
	if err != nil {
		t.Fatal(err)
	}
	c, err := proto.NewCallerProof(p.nonce, sig)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Relay(args)
	if err != nil {
		t.Fatal(err)
	}
	return &r
}

func newNonce(t *testing.T) []byte {
	t.Helper()
	n := make([]byte, proto.CallProofNonceLen)
	if _, err := rand.Read(n); err != nil {
		t.Fatal(err)
	}
	return n
}

// callArgs returns v in the form a caller signs (proto.CallArgsBytes).
func callArgs(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if b, err = proto.CallArgsBytes(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func workerSession(worker, owner, session string) proto.Origin {
	o := *workerOrigin(worker, "fp-"+worker, owner)
	o.SourceSession, o.SourceProof = session, proto.OriginProofClaimed
	return o
}

// relayedRequest is the op.request the Hub relays: with caller and hub_args
// when caller is not nil.
func relayedRequest(op string, origin proto.Origin, caller *proto.RelayedCallerProof, hubArgs any) map[string]any {
	rq := map[string]any{"type": proto.TypeOpRequest, "op": op, "actions": verifyActions, "origin": origin}
	if caller != nil {
		rq["caller"] = caller
		rq["hub_args"] = hubArgs
	}
	return rq
}

func workTarget() map[string]any {
	return map[string]any{"worker_id": selfWorker, "session_name": "work"}
}

// peerPipeSend is a pipe_send of the session "agent" of peerWorker to the
// session "work" of selfWorker, signed with the peer's key, and its request.
func (r *verifyRig) peerPipeSend(text string) (callProof, map[string]any) {
	args := callArgs(r.t, map[string]any{"request_id": ops.NewUUIDv7(), "target": workTarget(), "text": text})
	p := callProof{key: r.peer, caller: peerWorker, target: selfWorker, op: ops.OpPipeSend, source: "agent", args: args, nonce: newNonce(r.t)}
	return p, relayedRequest(ops.OpPipeSend, workerSession(peerWorker, ownerB, "agent"), p.relayed(r.t), map[string]any{})
}

// TestCallVerifySignedCall: a signed call of a peer runs with the caller's
// arguments and, for the members that are the Hub's own, the values of
// hub_args or their defaults. A Hub-owned member in the caller's bytes, in any
// spelling, and an args member beside caller are not used.
func TestCallVerifySignedCall(t *testing.T) {
	r := newVerifyRig(t, true, nil)
	rid := ops.NewUUIDv7()
	args := callArgs(t, map[string]any{"request_id": rid, "target": workTarget(), "text": "hi", "message_id": 99, "Message_ID": 98})
	p := callProof{key: r.peer, caller: peerWorker, target: selfWorker, op: ops.OpPipeSend, source: "agent", args: args, nonce: newNonce(t)}
	rq := relayedRequest(ops.OpPipeSend, workerSession(peerWorker, ownerB, "agent"), p.relayed(t), map[string]any{"message_id": 7, "text": "the Hub's"})
	rq["args"] = map[string]any{"request_id": rid, "target": workTarget(), "text": "the Hub's", "message_id": 7}
	if typ, code := r.serve(rq); typ != proto.TypeOpResult {
		t.Fatalf("a signed call: %s %s", typ, code)
	}
	got := r.ex.requests()
	if len(got) != 1 {
		t.Fatalf("the executor got %d requests", len(got))
	}
	var a ops.PipeSendArgs
	if err := json.Unmarshal(got[0].Args, &a); err != nil || a.Text != "hi" || a.MessageID != 7 || a.RequestID != rid || a.Target.SessionName != "work" {
		t.Fatalf("the executor got the arguments %s", got[0].Args)
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(got[0].Args, &members); err != nil {
		t.Fatal(err)
	}
	for name, v := range members {
		if strings.EqualFold(name, "message_id") && (name != "message_id" || string(v) != "7") {
			t.Fatalf("a Hub-owned member of the caller's bytes reached the executor: %s", got[0].Args)
		}
	}
	// The local checks (pipe_accept_from) keep the fingerprint and owner the
	// Hub relayed in the origin: the proof verifies the sender, not them.
	if o := got[0].Origin; o == nil || o.SourceWorkerFP != "fp-"+peerWorker || o.SourceWorkerOwnerID != ownerB {
		t.Fatalf("the executor got the origin %+v", got[0].Origin)
	}

	// Without the member in hub_args the default applies.
	p.nonce = newNonce(t)
	if typ, code := r.serve(relayedRequest(ops.OpPipeSend, workerSession(peerWorker, ownerB, "agent"), p.relayed(t), map[string]any{})); typ != proto.TypeOpResult {
		t.Fatalf("a signed call without hub members: %s %s", typ, code)
	}
	got = r.ex.requests()
	var b ops.PipeSendArgs
	if err := json.Unmarshal(got[1].Args, &b); err != nil || b.MessageID != 0 || b.Text != "hi" {
		t.Fatalf("the executor got the arguments %s, want message_id 0", got[1].Args)
	}
}

// TestCallVerifyRefusals: each refusal of design 3.5 has its code, and nothing
// of a refused request reaches the executor.
func TestCallVerifyRefusals(t *testing.T) {
	r := newVerifyRig(t, true, nil)
	other := signKey(t)
	peerOrigin := workerSession(peerWorker, ownerB, "agent")
	signed := func(mut func(p *callProof)) *proto.RelayedCallerProof {
		p, _ := r.peerPipeSend("hi")
		if mut != nil {
			mut(&p)
		}
		return p.relayed(t)
	}
	unsignedArgs := map[string]any{"request_id": ops.NewUUIDv7(), "target": workTarget(), "text": "hi"}
	withArgs := func(rq map[string]any) map[string]any { rq["args"] = unsignedArgs; return rq }

	cases := []struct {
		name string
		rq   map[string]any
		want proto.Code
	}{
		{"no proof from a peer that signs", withArgs(relayedRequest(ops.OpPipeSend, peerOrigin, nil, nil)), proto.CodeCallerProofRequired},
		{"no proof on a call of the Worker to itself", withArgs(relayedRequest(ops.OpPipeSend, workerSession(selfWorker, ownerA, "own"), nil, nil)),
			proto.CodeCallerProofRequired},
		{"wrong signature", relayedRequest(ops.OpPipeSend, peerOrigin, func() *proto.RelayedCallerProof {
			p, _ := r.peerPipeSend("hi")
			c := p.relayed(t)
			nonce, sig, args, err := c.Decode()
			if err != nil {
				t.Fatal(err)
			}
			sig[0] ^= 1
			cp, err := proto.NewCallerProof(nonce, sig)
			if err != nil {
				t.Fatal(err)
			}
			bad, err := cp.Relay(args)
			if err != nil {
				t.Fatal(err)
			}
			return &bad
		}(), map[string]any{}), proto.CodeCallerProofInvalid},
		{"proof made with another Worker's key", relayedRequest(ops.OpPipeSend, peerOrigin, signed(func(p *callProof) { p.key = other }), map[string]any{}),
			proto.CodeCallerProofInvalid},
		{"proof of another sender", relayedRequest(ops.OpPipeSend, peerOrigin, signed(func(p *callProof) { p.caller = otherWorker }), map[string]any{}),
			proto.CodeCallerProofInvalid},
		{"changed target Worker", relayedRequest(ops.OpPipeSend, peerOrigin, signed(func(p *callProof) { p.target = otherWorker }), map[string]any{}),
			proto.CodeCallerProofInvalid},
		{"changed operation", relayedRequest(ops.OpPipeSend, peerOrigin, signed(func(p *callProof) { p.op = ops.OpSendText }), map[string]any{}),
			proto.CodeCallerProofInvalid},
		{"changed source session", relayedRequest(ops.OpPipeSend, workerSession(peerWorker, ownerB, "other"), signed(nil), map[string]any{}),
			proto.CodeCallerProofInvalid},
		{"changed byte of the arguments", relayedRequest(ops.OpPipeSend, peerOrigin, func() *proto.RelayedCallerProof {
			p, _ := r.peerPipeSend("hi")
			return p.relayedWith(t, []byte(strings.Replace(string(p.args), `"hi"`, `"ho"`, 1)))
		}(), map[string]any{}), proto.CodeCallerProofInvalid},
		{"signature of the handshake purpose", relayedRequest(ops.OpPipeSend, peerOrigin,
			signed(func(p *callProof) { p.purpose = identity.PurposeHandshakeWorker }), map[string]any{}), proto.CodeCallerProofInvalid},
		{"a proof on a request of a person", relayedRequest(ops.OpSessionsList, proto.Origin{Kind: proto.OriginUser, UserID: ownerA},
			signed(func(p *callProof) { p.op = ops.OpSessionsList }), map[string]any{}), proto.CodeCallerProofInvalid},
		{"a Worker the map does not list", relayedRequest(ops.OpPipeSend, workerSession(otherWorker, ownerB, "agent"),
			signed(func(p *callProof) { p.key, p.caller = other, otherWorker }), map[string]any{}), proto.CodeForbidden},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := len(r.ex.requests())
			if typ, code := r.serve(c.rq); typ != proto.TypeError || code != c.want {
				t.Fatalf("%s %s, want %s", typ, code, c.want)
			}
			if len(r.ex.requests()) != before {
				t.Fatal("a refused request reached the executor")
			}
		})
	}
}

// TestCallVerifyReplay: the same proof twice within the window is refused;
// the window is per calling Worker.
func TestCallVerifyReplay(t *testing.T) {
	r := newVerifyRig(t, true, nil)
	p, rq := r.peerPipeSend("hi")
	if typ, code := r.serve(rq); typ != proto.TypeOpResult {
		t.Fatalf("the first delivery: %s %s", typ, code)
	}
	if typ, code := r.serve(rq); typ != proto.TypeError || code != proto.CodeCallerProofReplayed {
		t.Fatalf("the second delivery: %s %s, want caller_proof_replayed", typ, code)
	}
	if n := len(r.ex.requests()); n != 1 {
		t.Fatalf("the executor got %d requests, want 1", n)
	}
	// The same nonce in a proof of another calling Worker is that Worker's.
	own := callProof{key: r.self, caller: selfWorker, target: selfWorker, op: ops.OpPipeSend, source: "own", args: p.args, nonce: p.nonce}
	if typ, code := r.serve(relayedRequest(ops.OpPipeSend, workerSession(selfWorker, ownerA, "own"), own.relayed(t), map[string]any{})); typ != proto.TypeOpResult {
		t.Fatalf("the same nonce of another caller: %s %s", typ, code)
	}
}

// TestCallVerifyReplayWindow: the window keeps a nonce for its time on the
// Worker's own clock, per calling Worker, and drops the oldest when full.
func TestCallVerifyReplayWindow(t *testing.T) {
	now := time.Unix(1700000000, 0)
	w := newReplayWindow()
	w.now = func() time.Time { return now }
	n1, n2, n3, n4 := []byte("nonce-0000000001"), []byte("nonce-0000000002"), []byte("nonce-0000000003"), []byte("nonce-0000000004")
	if !w.admit("a", n1) || w.admit("a", n1) {
		t.Fatal("a nonce is not kept")
	}
	if !w.admit("b", n1) {
		t.Fatal("a nonce of another caller was refused")
	}
	now = now.Add(proto.CallReplayWindow - time.Nanosecond)
	if w.admit("a", n1) {
		t.Fatal("a nonce left the window before its time")
	}
	now = now.Add(time.Nanosecond)
	if !w.admit("a", n1) {
		t.Fatal("a nonce stayed in the window after its time")
	}

	full := newReplayWindow()
	full.now = func() time.Time { return now }
	full.max = 3
	for _, n := range [][]byte{n1, n2, n3, n4} {
		if !full.admit("a", n) {
			t.Fatalf("%s was refused", n)
		}
	}
	if len(full.seen) != 3 {
		t.Fatalf("the window holds %d nonces, want 3", len(full.seen))
	}
	if full.admit("a", n4) || full.admit("a", n3) {
		t.Fatal("a newer nonce was dropped")
	}
	if !full.admit("a", n1) {
		t.Fatal("the oldest nonce was not dropped")
	}
}

// TestCallVerifyRetry: a retry of a write is the same request id with the
// same arguments and a new proof; it is answered from the record of its
// request id, as before.
func TestCallVerifyRetry(t *testing.T) {
	o := newOriginEnv(t, "none")
	peer := signKey(t)
	l := verifyLink(t, signKey(t), true, verifyMap(peer))
	args := callArgs(t, map[string]any{"request_id": ops.NewUUIDv7(), "target": workTarget(), "text": "hi"})
	attempt := func() (string, proto.Code) {
		p := callProof{key: peer, caller: peerWorker, target: selfWorker, op: ops.OpSendText, source: "agent", args: args, nonce: newNonce(t)}
		return serveOn(t, o.srv, l, relayedRequest(ops.OpSendText, workerSession(peerWorker, ownerB, "agent"), p.relayed(t), map[string]any{}))
	}
	for i := range 2 {
		if typ, code := attempt(); typ != proto.TypeOpResult {
			t.Fatalf("attempt %d: %s %s", i+1, typ, code)
		}
	}
	if n := len(o.host.pastes()); n != 1 {
		t.Fatalf("the write ran %d times, want once", n)
	}
}

// TestCallVerifySelfCall: a signed call of the Worker to itself runs with no
// rule and no grant; it verifies with the Worker's own key.
func TestCallVerifySelfCall(t *testing.T) {
	r := newVerifyRig(t, true, func(m *policymap.Map) { m.Peers = nil })
	args := callArgs(t, map[string]any{"request_id": ops.NewUUIDv7(), "target": workTarget(), "text": "hi"})
	p := callProof{key: r.self, caller: selfWorker, target: selfWorker, op: ops.OpPipeSend, source: "own", args: args, nonce: newNonce(t)}
	if typ, code := r.serve(relayedRequest(ops.OpPipeSend, workerSession(selfWorker, ownerA, "own"), p.relayed(t), map[string]any{})); typ != proto.TypeOpResult {
		t.Fatalf("a signed call to itself: %s %s", typ, code)
	}
	p.key, p.nonce = r.peer, newNonce(t)
	if typ, code := r.serve(relayedRequest(ops.OpPipeSend, workerSession(selfWorker, ownerA, "own"), p.relayed(t), map[string]any{})); typ != proto.TypeError || code != proto.CodeCallerProofInvalid {
		t.Fatalf("a call to itself signed with another key: %s %s, want caller_proof_invalid", typ, code)
	}
}

// TestCallVerifyTwoEnds: a file transfer started by a Worker. The target end
// verifies the caller's proof with the caller's key and takes the transfer's
// members from hub_args. When the Worker is both ends, its caller's end
// accepts only the proof of a call it has open, for itself, over the
// arguments it signed.
func TestCallVerifyTwoEnds(t *testing.T) {
	r := newVerifyRig(t, true, nil)
	tid := ops.NewUUIDv7()
	hub := map[string]any{"transfer_id": tid, "leg_token": "hub-token", "max_bytes": 10}
	args := callArgs(t, map[string]any{"target": workTarget(), "path": "a.txt", "leg_token": "forged", "transfer_id": ops.NewUUIDv7()})
	pull := func(p callProof, caller *proto.RelayedCallerProof) (string, proto.Code) {
		owner := ownerB
		if p.caller == selfWorker {
			owner = ownerA
		}
		return r.serve(relayedRequest(ops.OpFilePull, workerSession(p.caller, owner, "agent"), caller, hub))
	}

	// The target end of a peer's transfer.
	fromPeer := callProof{key: r.peer, caller: peerWorker, target: selfWorker, op: ops.OpFilePull, source: "agent", args: args, nonce: newNonce(t)}
	if typ, code := pull(fromPeer, fromPeer.relayed(t)); typ != proto.TypeOpResult {
		t.Fatalf("a peer's transfer: %s %s", typ, code)
	}
	var a ops.FilePullArgs
	if got := r.ex.requests(); json.Unmarshal(got[0].Args, &a) != nil || a.TransferID != tid || a.LegToken != "hub-token" || a.MaxBytes != 10 || a.Path != "a.txt" {
		t.Fatalf("the target end got the arguments %s", got[0].Args)
	}

	// The Worker's own transfer: its call is open.
	own := callProof{key: r.self, caller: selfWorker, target: selfWorker, op: ops.OpFilePull, source: "agent", args: args, nonce: newNonce(t)}
	release := r.l.open.add(own.nonce, selfWorker)
	if typ, code := pull(own, own.relayed(t)); typ != proto.TypeOpResult {
		t.Fatalf("its own open call: %s %s", typ, code)
	}
	// A nonce the Worker did not issue, and one whose call has ended.
	notIssued := own
	notIssued.nonce = newNonce(t)
	if typ, code := pull(notIssued, notIssued.relayed(t)); typ != proto.TypeError || code != proto.CodeCallerProofInvalid {
		t.Fatalf("a nonce it did not issue: %s %s, want caller_proof_invalid", typ, code)
	}
	release()
	ended := own
	ended.nonce = newNonce(t)
	r.l.open.add(ended.nonce, selfWorker)()
	if typ, code := pull(ended, ended.relayed(t)); typ != proto.TypeError || code != proto.CodeCallerProofInvalid {
		t.Fatalf("a call that has ended: %s %s, want caller_proof_invalid", typ, code)
	}
	// An open call signed for another target, and arguments that differ from
	// the signed ones.
	elsewhere := own
	elsewhere.nonce = newNonce(t)
	defer r.l.open.add(elsewhere.nonce, otherWorker)()
	if typ, code := pull(elsewhere, elsewhere.relayed(t)); typ != proto.TypeError || code != proto.CodeCallerProofInvalid {
		t.Fatalf("an open call for another target: %s %s, want caller_proof_invalid", typ, code)
	}
	changed := own
	changed.nonce = newNonce(t)
	defer r.l.open.add(changed.nonce, selfWorker)()
	other := []byte(strings.Replace(string(args), "a.txt", "b.txt", 1))
	if typ, code := pull(changed, changed.relayedWith(t, other)); typ != proto.TypeError || code != proto.CodeCallerProofInvalid {
		t.Fatalf("changed arguments: %s %s, want caller_proof_invalid", typ, code)
	}
	if n := len(r.ex.requests()); n != 2 {
		t.Fatalf("the executor got %d requests, want 2", n)
	}
}

// TestCallVerifyMixedVersions: the rows of the table of mixed versions, step
// 2 (epic E5/2, P18), at the target. A Worker that signs reaches it with its
// proof. A peer that does not sign, and a Worker of this release on a Hub that
// does not state call_sign_v1 (a Hub of E4), send no proof: the target refuses
// their requests with caller_proof_required whatever its map and its welcome
// say, and nothing runs. A person and the Hub's own request need no proof.
func TestCallVerifyMixedVersions(t *testing.T) {
	unsigned := func(op string, origin proto.Origin, args any) map[string]any {
		rq := relayedRequest(op, origin, nil, nil)
		rq["args"] = args
		return rq
	}
	pipeArgs := map[string]any{"request_id": ops.NewUUIDv7(), "target": workTarget(), "text": "hi"}

	t.Run("a peer that signs", func(t *testing.T) {
		r := newVerifyRig(t, true, nil)
		_, rq := r.peerPipeSend("hi")
		if typ, code := r.serve(rq); typ != proto.TypeOpResult {
			t.Fatalf("%s %s", typ, code)
		}
	})
	t.Run("a peer that does not sign", func(t *testing.T) {
		r := newVerifyRig(t, true, func(m *policymap.Map) { m.Peers[0].SignsCalls = false })
		if typ, code := r.serve(unsigned(ops.OpPipeSend, workerSession(peerWorker, ownerB, "agent"), pipeArgs)); typ != proto.TypeError || code != proto.CodeCallerProofRequired {
			t.Fatalf("%s %s, want caller_proof_required", typ, code)
		}
		if n := len(r.ex.requests()); n != 0 {
			t.Fatalf("the executor got %d requests", n)
		}
	})
	t.Run("a person", func(t *testing.T) {
		r := newVerifyRig(t, true, nil)
		user := proto.Origin{Kind: proto.OriginUser, UserID: ownerA}
		if typ, code := r.serve(unsigned(ops.OpSessionsList, user, map[string]any{})); typ != proto.TypeOpResult {
			t.Fatalf("%s %s", typ, code)
		}
	})
	t.Run("a Worker on a Hub that does not state call_sign_v1", func(t *testing.T) {
		r := newVerifyRig(t, false, func(m *policymap.Map) { m.Peers[0].SignsCalls = false })
		if typ, code := r.serve(unsigned(ops.OpPipeSend, workerSession(selfWorker, ownerA, "own"), pipeArgs)); typ != proto.TypeError || code != proto.CodeCallerProofRequired {
			t.Fatalf("its call to itself: %s %s, want caller_proof_required", typ, code)
		}
		if typ, code := r.serve(unsigned(ops.OpPipeSend, workerSession(peerWorker, ownerB, "agent"), pipeArgs)); typ != proto.TypeError || code != proto.CodeCallerProofRequired {
			t.Fatalf("a peer's call: %s %s, want caller_proof_required", typ, code)
		}
		if n := len(r.ex.requests()); n != 0 {
			t.Fatalf("the executor got %d requests", n)
		}
	})
	t.Run("the Hub's own request", func(t *testing.T) {
		r := newVerifyRig(t, true, nil)
		hub := *workerOrigin(selfWorker, "fp-"+selfWorker, ownerA)
		if typ, code := r.serve(unsigned(ops.OpWorkerUsage, hub, map[string]any{"worker_id": selfWorker})); typ != proto.TypeOpResult {
			t.Fatalf("%s %s", typ, code)
		}
	})
}

// refusalExec is a fakeExec that records the local audit rows of requests
// refused for their origin.
type refusalExec struct {
	fakeExec
	mu   sync.Mutex
	rows []refusalRow
}

type refusalRow struct {
	op, reason string
	args       json.RawMessage
}

func (e *refusalExec) AuditOriginRefusal(_ context.Context, op string, args json.RawMessage, _ *proto.Origin, reason string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rows = append(e.rows, refusalRow{op: op, reason: reason, args: args})
}

// TestCallVerifyOriginFirst: the origin is checked before the proof is read.
// A request without an origin leaves its local audit row whatever its member
// caller holds, and the row names the caller's arguments when the proof can
// be read; a proof of the wrong JSON type with a valid origin is
// caller_proof_invalid.
func TestCallVerifyOriginFirst(t *testing.T) {
	ex := &refusalExec{}
	p := NewPolicy(nil)
	p.SetWorkerID(selfWorker)
	srv := newOpServer(t, ex, func(c *OpServerConfig) { c.Policy = p })
	peer := signKey(t)
	l := verifyLink(t, signKey(t), true, verifyMap(peer))

	args := callArgs(t, map[string]any{"request_id": ops.NewUUIDv7(), "target": workTarget(), "text": "hi"})
	proof := callProof{key: peer, caller: peerWorker, target: selfWorker, op: ops.OpPipeSend, source: "agent", args: args, nonce: newNonce(t)}
	for _, c := range []struct {
		name     string
		caller   any
		wantArgs []byte
	}{
		{"proof of the wrong type", 5, nil},
		{"readable proof", proof.relayed(t), args},
	} {
		t.Run(c.name, func(t *testing.T) {
			rq := map[string]any{"type": proto.TypeOpRequest, "op": ops.OpPipeSend, "actions": verifyActions, "caller": c.caller, "hub_args": map[string]any{}}
			if typ, code := serveOn(t, srv, l, rq); typ != proto.TypeError || code != proto.CodePipeOriginRefused {
				t.Fatalf("%s %s, want pipe_origin_refused", typ, code)
			}
			ex.mu.Lock()
			row := ex.rows[len(ex.rows)-1]
			ex.mu.Unlock()
			if row.reason != "missing_origin" || string(row.args) != string(c.wantArgs) {
				t.Fatalf("audit row %+v, want missing_origin with %s", row, c.wantArgs)
			}
		})
	}
	rq := relayedRequest(ops.OpPipeSend, workerSession(peerWorker, ownerB, "agent"), nil, nil)
	rq["caller"], rq["hub_args"] = "proof", map[string]any{}
	if typ, code := serveOn(t, srv, l, rq); typ != proto.TypeError || code != proto.CodeCallerProofInvalid {
		t.Fatalf("%s %s, want caller_proof_invalid", typ, code)
	}
}

// TestCallVerifyUnlistedFirst: a Worker the map does not list is refused as
// forbidden with its local audit row, also when its proof cannot be read.
func TestCallVerifyUnlistedFirst(t *testing.T) {
	ex := &refusalExec{}
	p := NewPolicy(nil)
	p.SetWorkerID(selfWorker)
	srv := newOpServer(t, ex, func(c *OpServerConfig) { c.Policy = p })
	l := verifyLink(t, signKey(t), true, verifyMap(signKey(t)))
	for _, caller := range []any{5, map[string]any{"v": 1}} {
		rq := relayedRequest(ops.OpPipeSend, workerSession(otherWorker, ownerB, "agent"), nil, nil)
		rq["caller"], rq["hub_args"] = caller, map[string]any{}
		if typ, code := serveOn(t, srv, l, rq); typ != proto.TypeError || code != proto.CodeForbidden {
			t.Fatalf("%v: %s %s, want forbidden", caller, typ, code)
		}
		ex.mu.Lock()
		n, row := len(ex.rows), refusalRow{}
		if n > 0 {
			row = ex.rows[n-1]
		}
		ex.mu.Unlock()
		if row.reason != "access_map" {
			t.Fatalf("%v: audit rows %d, last %+v", caller, n, row)
		}
	}
}
