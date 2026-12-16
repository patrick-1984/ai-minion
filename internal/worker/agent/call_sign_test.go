package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// signHub is a fake Hub for signed calls: it answers target_resolve with
// resolved, or with the error resolveErr, and every other call with a
// delivered write result. check, when set, sees every request while its call
// is still open.
func signHub(t *testing.T, resolved ops.Target, resolveErr *proto.Error, check func(req map[string]json.RawMessage)) *callHub {
	t.Helper()
	return startCallHub(t, func(st *transport.Stream, req map[string]json.RawMessage) {
		var op string
		_ = json.Unmarshal(req["op"], &op)
		if op == ops.OpTargetResolve {
			if resolveErr != nil {
				reply(st, resolveErr.Frame())
				return
			}
			reply(st, map[string]any{"type": proto.TypeOpResult, "result": resolved})
			return
		}
		if check != nil {
			check(req)
		}
		if row, _ := ops.LookupCallers(op); row.TwoEnds {
			// The caller's end of a transfer gets the proof of its call.
			var p proto.CallerProof
			if json.Unmarshal(req["caller"], &p) == nil {
				if r, err := p.Relay(req["args"]); err == nil {
					reply(st, map[string]any{"type": proto.TypeOpResult, "result": map[string]any{"outcome": ops.OutcomeDelivered, "caller": r}})
					return
				}
			}
		}
		reply(st, map[string]any{"type": proto.TypeOpResult, "result": ops.WriteResult{Outcome: ops.OutcomeDelivered}})
	})
}

// signLink gives the call client c a Link over the Worker end of h whose
// welcome is w (with the Worker id self) and whose identity key is key.
func signLink(t *testing.T, h *callHub, c *CallClient, w HubWelcome, self string, key *identity.Key) (*Link, func()) {
	t.Helper()
	ctx, cancel := context.WithCancelCause(context.Background())
	w.WorkerID = self
	l := &Link{Session: h.worker, Welcome: w, ctx: ctx, key: key}
	done := make(chan struct{})
	go func() { c.Serve(l); close(done) }()
	waitFor2(t, c.Connected)
	return l, func() { cancel(ErrLinkLost); <-done }
}

func signKey(t *testing.T) *identity.Key {
	t.Helper()
	k, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// checkProof checks that the call frame req carries a proof that verifies
// with key for the caller self, the Worker target, the operation of the
// frame, the calling session source and exactly the argument bytes of the
// frame. It returns the nonce.
func checkProof(t *testing.T, req map[string]json.RawMessage, key *identity.Key, self, target, source string) []byte {
	t.Helper()
	var op string
	_ = json.Unmarshal(req["op"], &op)
	var p proto.CallerProof
	if err := json.Unmarshal(req["caller"], &p); err != nil {
		t.Fatalf("%s: no proof: %v (%s)", op, err, req["caller"])
	}
	nonce, sig, err := p.Decode()
	if err != nil {
		t.Fatalf("%s: %v", op, err)
	}
	data, err := proto.CallProofData(self, target, op, source, req["args"], nonce)
	if err != nil {
		t.Fatalf("%s: %v", op, err)
	}
	if err := identity.Verify(key.Public(), identity.PurposeCallProof, data, sig); err != nil {
		t.Fatalf("%s: the proof does not verify for the target %s: %v", op, target, err)
	}
	return nonce
}

// requestsOf returns the requests the fake Hub received.
func requestsOf(h *callHub) []map[string]json.RawMessage {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]map[string]json.RawMessage(nil), h.requests...)
}

// TestCallSignEveryCallOp: on a connection whose welcome states call_sign_v1
// every operation that can reach a Worker (its row of the caller inventory
// says that the Hub does not always answer it itself) carries a proof made
// with the identity key of the connection over the Worker the arguments
// name (target.worker_id, worker_id, or this Worker), the operation, the
// calling session and the bytes of the frame. The nonce is among the open
// calls of the connection, with that target, while the call is open, and
// leaves them when it ends.
func TestCallSignEveryCallOp(t *testing.T) {
	key, self, other := signKey(t), ops.NewUUIDv7(), ops.NewUUIDv7()
	var (
		mu   sync.Mutex
		l    *Link
		open = map[string]string{}
	)
	h := signHub(t, ops.Target{}, nil, func(req map[string]json.RawMessage) {
		var p proto.CallerProof
		if json.Unmarshal(req["caller"], &p) != nil {
			return
		}
		nonce, _, err := p.Decode()
		if err != nil {
			return
		}
		var op string
		_ = json.Unmarshal(req["op"], &op)
		mu.Lock()
		defer mu.Unlock()
		open[op], _ = l.open.target(nonce)
	})
	c := NewCallClient(CallConfig{})
	link, end := signLink(t, h, c, HubWelcome{CallSignV1: true}, self, key)
	defer end()
	mu.Lock()
	l = link
	mu.Unlock()

	ctx := WithSourceSession(context.Background(), "agent")
	signed := map[string]bool{}
	for _, r := range ops.CallerInventory() {
		if r.HubAnswers || r.Target == ops.TargetFromInner {
			continue
		}
		var args map[string]any
		want := other
		switch r.Target {
		case ops.TargetFromTarget:
			args = map[string]any{"target": ops.Target{WorkerID: other, SessionName: "main"}, "text": "<a&b>"}
		case ops.TargetFromWorkerID, ops.TargetFromRequest:
			args = map[string]any{"worker_id": other}
		default:
			args, want = map[string]any{}, self
		}
		n := len(requestsOf(h))
		if err := c.Do(ctx, r.Op, args, nil); err != nil {
			t.Fatalf("%s: %v", r.Op, err)
		}
		req := requestsOf(h)[n]
		nonce := checkProof(t, req, key, self, want, "agent")
		mu.Lock()
		during := open[r.Op]
		mu.Unlock()
		if during != want {
			t.Errorf("%s: the open call has the target %q while it runs, want %q", r.Op, during, want)
		}
		if got, ok := link.open.target(nonce); ok {
			t.Errorf("%s: the call ended, its nonce is still open (target %q)", r.Op, got)
		}
		signed[r.Op] = true
	}
	for _, op := range []string{ops.OpPipeSend, ops.OpSendText, ops.OpSendKeys, ops.OpSessionSnapshot, ops.OpSessionsList,
		ops.OpFilePull, ops.OpFilePush, ops.OpFileList, ops.OpAppInstall} {
		if !signed[op] {
			t.Errorf("%s was not signed", op)
		}
	}
}

// TestCallSignSelfCall: a call to this Worker itself is signed like any
// other, with this Worker's id as the target: a target object that names it,
// and arguments that name no Worker.
func TestCallSignSelfCall(t *testing.T) {
	key, self := signKey(t), ops.NewUUIDv7()
	h := signHub(t, ops.Target{}, nil, nil)
	c := NewCallClient(CallConfig{})
	_, end := signLink(t, h, c, HubWelcome{CallSignV1: true}, self, key)
	defer end()

	send := ops.PipeSendArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()},
		Target: ops.Target{WorkerID: self, SessionName: "main"}, Text: "hi"}
	if err := c.Do(context.Background(), ops.OpPipeSend, send, nil); err != nil {
		t.Fatal(err)
	}
	checkProof(t, h.requestAt(0), key, self, self, "")
	if err := c.Do(context.Background(), ops.OpSessionsList, map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	checkProof(t, h.requestAt(1), key, self, self, "")
}

// TestCallSignRetrySignsAnew: a retry of a write, the same request id with
// the same arguments, is sent with the same argument bytes and a new proof
// under a new nonce.
func TestCallSignRetrySignsAnew(t *testing.T) {
	key, self, other := signKey(t), ops.NewUUIDv7(), ops.NewUUIDv7()
	h := signHub(t, ops.Target{}, nil, nil)
	c := NewCallClient(CallConfig{})
	_, end := signLink(t, h, c, HubWelcome{CallSignV1: true}, self, key)
	defer end()

	send := ops.SendTextArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()},
		Target: ops.Target{WorkerID: other, SessionName: "build"}, Text: "make test", Submit: true}
	for range 2 {
		if err := c.Do(context.Background(), ops.OpSendText, send, nil); err != nil {
			t.Fatal(err)
		}
	}
	first, second := h.requestAt(0), h.requestAt(1)
	if !bytes.Equal(first["args"], second["args"]) {
		t.Fatalf("the retry changed the arguments: %s, then %s", first["args"], second["args"])
	}
	var got ops.SendTextArgs
	if err := json.Unmarshal(second["args"], &got); err != nil || got.RequestID != send.RequestID {
		t.Fatalf("the retry has the arguments %s", second["args"])
	}
	a := checkProof(t, first, key, self, other, "")
	b := checkProof(t, second, key, self, other, "")
	if bytes.Equal(a, b) || bytes.Equal(first["caller"], second["caller"]) {
		t.Fatal("the retry reuses the proof of the first attempt")
	}
}

// TestCallSignResolveFirst: a target given as text is resolved with
// target_resolve first, with the API key, the calling session and the
// operation of the call and without a proof; the call then names the resolved target, keeps its
// other arguments and is signed for the resolved Worker. A target that does
// not resolve ends the call with the Hub's error, and the call is not sent.
func TestCallSignResolveFirst(t *testing.T) {
	key, self, other := signKey(t), ops.NewUUIDv7(), ops.NewUUIDv7()
	resolved := ops.Target{WorkerID: other, SessionName: "main", Pane: "0.1"}
	h := signHub(t, resolved, nil, nil)
	c := NewCallClient(CallConfig{Key: func() (string, error) { return "mn_bound_key", nil }})
	_, end := signLink(t, h, c, HubWelcome{CallSignV1: true}, self, key)
	defer end()

	ctx := WithSourceSession(context.Background(), "agent")
	rid := ops.NewUUIDv7()
	args := map[string]any{"request_id": rid, "target": "pi-2:main:0.1", "text": "hi"}
	if err := c.Do(ctx, ops.OpPipeSend, args, nil); err != nil {
		t.Fatal(err)
	}
	reqs := requestsOf(h)
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want target_resolve and the call", len(reqs))
	}
	res, call := reqs[0], reqs[1]
	if string(res["op"]) != `"`+ops.OpTargetResolve+`"` || string(res["args"]) != `{"op":"pipe_send","target":"pi-2:main:0.1"}` ||
		string(res["api_key"]) != `"mn_bound_key"` || string(res["source_session"]) != `"agent"` {
		t.Fatalf("the resolution = %v", res)
	}
	if _, has := res["caller"]; has {
		t.Fatal("target_resolve carries a proof")
	}
	var got ops.PipeSendArgs
	if err := json.Unmarshal(call["args"], &got); err != nil || got.Target != resolved || got.Text != "hi" || got.RequestID != rid {
		t.Fatalf("the call has the arguments %s", call["args"])
	}
	checkProof(t, call, key, self, other, "agent")

	nf := signHub(t, ops.Target{}, proto.NewError(proto.CodeTargetNotFound, "no such target"), nil)
	c2 := NewCallClient(CallConfig{})
	_, end2 := signLink(t, nf, c2, HubWelcome{CallSignV1: true}, self, key)
	defer end2()
	if err := c2.Do(ctx, ops.OpPipeSend, args, nil); proto.CodeOf(err) != proto.CodeTargetNotFound {
		t.Fatalf("a target that does not resolve: %v", err)
	}
	if reqs := requestsOf(nf); len(reqs) != 1 {
		t.Fatalf("%d requests reached the Hub, want target_resolve only", len(reqs))
	}
}

// TestCallSignHubAnswered: a call of an operation that the Hub always answers
// itself carries no proof and is sent as it is, a target given as text
// included: no target_resolve.
func TestCallSignHubAnswered(t *testing.T) {
	key, self := signKey(t), ops.NewUUIDv7()
	h := signHub(t, ops.Target{}, nil, nil)
	c := NewCallClient(CallConfig{})
	_, end := signLink(t, h, c, HubWelcome{CallSignV1: true}, self, key)
	defer end()

	n := 0
	for _, r := range ops.CallerInventory() {
		if !r.HubAnswers {
			continue
		}
		args := json.RawMessage(`{"target":"pi-2:main"}`)
		if err := c.Do(context.Background(), r.Op, args, nil); err != nil {
			t.Fatalf("%s: %v", r.Op, err)
		}
		req := h.requestAt(n)
		n++
		if _, has := req["caller"]; has || string(req["op"]) != `"`+r.Op+`"` || string(req["args"]) != string(args) {
			t.Fatalf("%s: the Hub got %v", r.Op, req)
		}
	}
	if len(requestsOf(h)) != n || n == 0 {
		t.Fatalf("%d requests for %d calls", len(requestsOf(h)), n)
	}
}

// TestCallSignWithoutCallSignV1: on a connection whose welcome does not
// state call_sign_v1 (a Hub of E4) the Worker calls as before: no proof, and
// a target given as text goes to the Hub as text, without target_resolve.
func TestCallSignWithoutCallSignV1(t *testing.T) {
	key, self := signKey(t), ops.NewUUIDv7()
	h := signHub(t, ops.Target{}, nil, nil)
	c := NewCallClient(CallConfig{})
	_, end := signLink(t, h, c, HubWelcome{}, self, key)
	defer end()

	args := json.RawMessage(`{"request_id":"` + ops.NewUUIDv7() + `","target":"pi-2:main","text":"hi"}`)
	if err := c.Do(context.Background(), ops.OpPipeSend, args, nil); err != nil {
		t.Fatal(err)
	}
	reqs := requestsOf(h)
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want the call only", len(reqs))
	}
	if _, has := reqs[0]["caller"]; has || string(reqs[0]["op"]) != `"`+ops.OpPipeSend+`"` || string(reqs[0]["args"]) != string(args) {
		t.Fatalf("the Hub got %v", reqs[0])
	}
}

// TestCallSignMasterEnvelope: on the master lane the proof covers the
// operation the envelope carries and the bytes of its arguments, for the
// calling session of the lease; workers_list, which the Hub answers itself,
// and a connection without call_sign_v1 carry none.
func TestCallSignMasterEnvelope(t *testing.T) {
	key, self, other := signKey(t), ops.NewUUIDv7(), ops.NewUUIDv7()
	l := &Link{Welcome: HubWelcome{WorkerID: self, CallSignV1: true}, key: key}
	raw, err := json.Marshal(ops.SessionSnapshotArgs{Target: ops.Target{WorkerID: other, SessionName: "build"}})
	if err != nil {
		t.Fatal(err)
	}
	envelope := func(op string, args json.RawMessage) proto.MasterCallRequest {
		return proto.MasterCallRequest{Type: proto.TypeOpRequest, Op: proto.OpMasterCallV1, RequestID: ops.NewUUIDv7(),
			Args: proto.MasterCallArgs{IncarnationID: "incarnation", Generation: 1, LeaseID: "lease", Operation: op, Arguments: args}}
	}

	req := envelope(ops.OpSessionSnapshot, raw)
	release, err := l.signMaster(&req, "boss")
	if err != nil || req.Caller == nil {
		t.Fatalf("signMaster = %+v, %v", req.Caller, err)
	}
	nonce, sig, err := req.Caller.Decode()
	if err != nil {
		t.Fatal(err)
	}
	data, err := proto.CallProofData(self, other, ops.OpSessionSnapshot, "boss", req.Args.Arguments, nonce)
	if err != nil {
		t.Fatal(err)
	}
	if err := identity.Verify(key.Public(), identity.PurposeCallProof, data, sig); err != nil {
		t.Fatalf("the master proof does not verify: %v", err)
	}
	if target, ok := l.open.target(nonce); !ok || target != other {
		t.Fatalf("the open call = %q, %v", target, ok)
	}
	release()
	if _, ok := l.open.target(nonce); ok {
		t.Fatal("the nonce is open after the call ended")
	}

	list := envelope(ops.OpWorkersList, json.RawMessage(`{}`))
	if release, err := l.signMaster(&list, "boss"); err != nil || list.Caller != nil {
		t.Fatalf("workers_list: %+v, %v", list.Caller, err)
	} else {
		release()
	}
	plain := &Link{Welcome: HubWelcome{WorkerID: self}, key: key}
	snap := envelope(ops.OpSessionSnapshot, raw)
	if release, err := plain.signMaster(&snap, "boss"); err != nil || snap.Caller != nil || !bytes.Equal(snap.Args.Arguments, raw) {
		t.Fatalf("without call_sign_v1: %+v, %v", snap.Caller, err)
	} else {
		release()
	}
}

// TestCallSignRoutingSpelling: a sessions_list on the call stream whose
// arguments name worker_id in another spelling is refused before anything is
// sent (the call server reads worker_id by its exact name), so that the
// Worker signs no target the Hub could read differently.
func TestCallSignRoutingSpelling(t *testing.T) {
	key, self, a, b := signKey(t), ops.NewUUIDv7(), ops.NewUUIDv7(), ops.NewUUIDv7()
	h := signHub(t, ops.Target{}, nil, nil)
	c := NewCallClient(CallConfig{})
	_, end := signLink(t, h, c, HubWelcome{CallSignV1: true}, self, key)
	defer end()

	for _, args := range []string{
		`{"worker_id":"` + a + `","Worker_ID":"` + b + `"}`,
		`{"WORKER_ID":"` + b + `"}`,
	} {
		err := c.Do(context.Background(), ops.OpSessionsList, json.RawMessage(args), nil)
		if proto.CodeOf(err) != proto.CodeInvalidArgument {
			t.Fatalf("%s: err = %v, want invalid_argument", args, err)
		}
	}
	if n := len(requestsOf(h)); n != 0 {
		t.Fatalf("%d requests reached the Hub", n)
	}
	// The exact spelling is signed for the Worker it names.
	if err := c.Do(context.Background(), ops.OpSessionsList, json.RawMessage(`{"worker_id":"`+a+`"}`), nil); err != nil {
		t.Fatal(err)
	}
	checkProof(t, h.requestAt(0), key, self, a, "")
}

// TestCallSignOwnEnd: the caller's end of a file transfer between two
// Workers runs the whole check of design 3.5 over the admission of its call:
// the proof the Hub relays back must be of the call this Worker has open,
// verify with its own key over itself, the target it signed for, the
// operation, the calling session and the relayed argument bytes. Otherwise
// the call fails and no admission is returned.
func TestCallSignOwnEnd(t *testing.T) {
	key, self, other := signKey(t), ops.NewUUIDv7(), ops.NewUUIDv7()
	var mode string
	h := startCallHub(t, func(st *transport.Stream, req map[string]json.RawMessage) {
		var p proto.CallerProof
		_ = json.Unmarshal(req["caller"], &p)
		args := []byte(req["args"])
		res := ops.FileTransferResult{Stage: ops.FileStageAdmitted, TransferID: ops.NewUUIDv7(), Kind: ops.FileKindFile}
		switch mode {
		case "changed args":
			args = bytes.Replace(args, []byte(`a.txt`), []byte(`b.txt`), 1)
		case "other nonce":
			n := make([]byte, proto.CallProofNonceLen)
			p.Nonce = base64.RawURLEncoding.EncodeToString(n)
		}
		if mode != "missing" {
			r, err := p.Relay(args)
			if err != nil {
				t.Error(err)
			}
			res.Caller = &r
		}
		reply(st, map[string]any{"type": proto.TypeOpResult, "result": res})
	})
	c := NewCallClient(CallConfig{})
	_, end := signLink(t, h, c, HubWelcome{CallSignV1: true}, self, key)
	defer end()

	args := ops.FilePullArgs{Target: ops.Target{WorkerID: other, SessionName: "main"}, Path: "a.txt"}
	for _, c2 := range []struct {
		mode string
		want proto.Code
	}{{"", ""}, {"missing", proto.CodeCallerProofRequired}, {"changed args", proto.CodeCallerProofInvalid}, {"other nonce", proto.CodeCallerProofInvalid}} {
		mode = c2.mode
		var res ops.FileTransferResult
		err := c.Do(WithSourceSession(context.Background(), "main"), ops.OpFilePull, args, &res)
		if (c2.want == "") != (err == nil) || (err != nil && proto.CodeOf(err) != c2.want) {
			t.Fatalf("%q: err = %v, want %q", c2.mode, err, c2.want)
		}
		if c2.want == "" && res.TransferID == "" {
			t.Fatalf("%q: no admission", c2.mode)
		}
	}
	// A call without two ends is not checked.
	mode = "missing"
	if err := c.Do(context.Background(), ops.OpSessionSnapshot, map[string]any{"target": map[string]any{"worker_id": other, "session_name": "main"}}, nil); err != nil {
		t.Fatal(err)
	}
}

// TestCallSignOwnEndCrossed: the caller's end accepts only the proof of its
// own call, not the proof of another call that is open on the same
// connection: two admissions the Hub crosses are both refused.
func TestCallSignOwnEndCrossed(t *testing.T) {
	key, self, other := signKey(t), ops.NewUUIDv7(), ops.NewUUIDv7()
	proofs := make(chan proto.RelayedCallerProof, 2)
	h := startCallHub(t, func(st *transport.Stream, req map[string]json.RawMessage) {
		var p proto.CallerProof
		_ = json.Unmarshal(req["caller"], &p)
		r, err := p.Relay(req["args"])
		if err != nil {
			t.Error(err)
		}
		proofs <- r
		// Wait for the other call, then answer with its proof.
		var crossed proto.RelayedCallerProof
		for crossed = range proofs {
			if crossed.Nonce != r.Nonce {
				break
			}
			proofs <- crossed
		}
		proofs <- r
		reply(st, map[string]any{"type": proto.TypeOpResult, "result": ops.FileTransferResult{
			Stage: ops.FileStageAdmitted, TransferID: ops.NewUUIDv7(), Kind: ops.FileKindFile, Caller: &crossed}})
	})
	c := NewCallClient(CallConfig{})
	_, end := signLink(t, h, c, HubWelcome{CallSignV1: true}, self, key)
	defer end()

	errs := make(chan error, 2)
	for range 2 {
		go func() {
			args := ops.FilePullArgs{Target: ops.Target{WorkerID: other, SessionName: "main"}, Path: "a.txt"}
			errs <- c.Do(WithSourceSession(context.Background(), "main"), ops.OpFilePull, args, nil)
		}()
	}
	for range 2 {
		if err := <-errs; proto.CodeOf(err) != proto.CodeCallerProofInvalid {
			t.Fatalf("a crossed admission: %v, want caller_proof_invalid", err)
		}
	}
}

// TestCallSignRetryKeepsTarget: a retry of a signed write (the same request
// id, operation, calling session and arguments) goes to the target its first
// attempt resolved to, without target_resolve, also when the name now
// resolves elsewhere (finding D13b). The request id used for another write is
// refused before anything is sent; a new write resolves anew, and so does a
// retry once the target no longer keeps the result of the write.
func TestCallSignRetryKeepsTarget(t *testing.T) {
	key, self := signKey(t), ops.NewUUIDv7()
	first := ops.Target{WorkerID: ops.NewUUIDv7(), SessionName: "main"}
	renamed := ops.Target{WorkerID: ops.NewUUIDv7(), SessionName: "main"}
	var mu sync.Mutex
	resolved := first
	h := startCallHub(t, func(st *transport.Stream, req map[string]json.RawMessage) {
		var op string
		_ = json.Unmarshal(req["op"], &op)
		if op == ops.OpTargetResolve {
			mu.Lock()
			r := resolved
			mu.Unlock()
			reply(st, map[string]any{"type": proto.TypeOpResult, "result": r})
			return
		}
		reply(st, map[string]any{"type": proto.TypeOpResult, "result": ops.WriteResult{Outcome: ops.OutcomeDelivered}})
	})
	c := NewCallClient(CallConfig{})
	now := time.Now()
	c.pins.now = func() time.Time { return now }
	_, end := signLink(t, h, c, HubWelcome{CallSignV1: true}, self, key)
	defer end()

	ctx := WithSourceSession(context.Background(), "agent")
	rid := ops.NewUUIDv7()
	args := map[string]any{"request_id": rid, "target": "main", "text": "hi"}
	callTo := func(n int, want ops.Target) {
		t.Helper()
		reqs := requestsOf(h)
		if len(reqs) != n {
			t.Fatalf("%d requests, want %d", len(reqs), n)
		}
		call := reqs[n-1]
		var got ops.PipeSendArgs
		if err := json.Unmarshal(call["args"], &got); err != nil || got.Target != want {
			t.Fatalf("the call went to %s, want %v", call["args"], want)
		}
		checkProof(t, call, key, self, want.WorkerID, "agent")
	}
	if err := c.Do(ctx, ops.OpPipeSend, args, nil); err != nil {
		t.Fatal(err)
	}
	callTo(2, first)

	// The name now resolves to another Worker: the retry keeps the first.
	mu.Lock()
	resolved = renamed
	mu.Unlock()
	if err := c.Do(ctx, ops.OpPipeSend, args, nil); err != nil {
		t.Fatal(err)
	}
	callTo(3, first)

	// The same request id for another write: refused, nothing sent.
	other := map[string]any{"request_id": rid, "target": "main", "text": "something else"}
	if err := c.Do(ctx, ops.OpPipeSend, other, nil); proto.CodeOf(err) != proto.CodeConflict {
		t.Fatalf("the request id of another write: %v", err)
	}
	if n := len(requestsOf(h)); n != 3 {
		t.Fatalf("%d requests after the refusal, want 3", n)
	}

	// A new write resolves anew.
	if err := c.Do(ctx, ops.OpPipeSend, map[string]any{"request_id": ops.NewUUIDv7(), "target": "main", "text": "hi"}, nil); err != nil {
		t.Fatal(err)
	}
	callTo(5, renamed)

	// pipe_send: the Hub keeps the message (7 days), so the pin outlives the
	// result cache of a target.
	now = now.Add(writePinTTL)
	if err := c.Do(ctx, ops.OpPipeSend, args, nil); err != nil {
		t.Fatal(err)
	}
	callTo(6, first)

	// Once the Hub no longer keeps the message, the retry is a new write.
	now = now.Add(pipeSendPinTTL)
	if err := c.Do(ctx, ops.OpPipeSend, args, nil); err != nil {
		t.Fatal(err)
	}
	callTo(8, renamed)
}

// TestCallSignConcurrentRetryKeepsTarget: two overlapping attempts of one
// signed write (the same request id) bind one target: the second waits for the
// resolution of the first and goes to the same target, also when the name
// resolves elsewhere by then (finding D13b).
func TestCallSignConcurrentRetryKeepsTarget(t *testing.T) {
	key, self := signKey(t), ops.NewUUIDv7()
	first := ops.Target{WorkerID: ops.NewUUIDv7(), SessionName: "main"}
	renamed := ops.Target{WorkerID: ops.NewUUIDv7(), SessionName: "main"}
	var mu sync.Mutex
	resolves := 0
	resolving, release := make(chan struct{}), make(chan struct{})
	h := startCallHub(t, func(st *transport.Stream, req map[string]json.RawMessage) {
		var op string
		_ = json.Unmarshal(req["op"], &op)
		if op == ops.OpTargetResolve {
			mu.Lock()
			resolves++
			n := resolves
			mu.Unlock()
			r := renamed
			if n == 1 {
				close(resolving)
				<-release
				r = first
			}
			reply(st, map[string]any{"type": proto.TypeOpResult, "result": r})
			return
		}
		reply(st, map[string]any{"type": proto.TypeOpResult, "result": ops.WriteResult{Outcome: ops.OutcomeDelivered}})
	})
	c := NewCallClient(CallConfig{})
	_, end := signLink(t, h, c, HubWelcome{CallSignV1: true}, self, key)
	defer end()

	ctx := WithSourceSession(context.Background(), "agent")
	args := map[string]any{"request_id": ops.NewUUIDv7(), "target": "main", "text": "hi"}
	errs := make(chan error, 2)
	go func() { errs <- c.Do(ctx, ops.OpPipeSend, args, nil) }()
	<-resolving
	go func() { errs <- c.Do(ctx, ops.OpPipeSend, args, nil) }()
	time.Sleep(100 * time.Millisecond) // the second attempt reaches the pin
	close(release)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	n := resolves
	mu.Unlock()
	if n != 1 {
		t.Fatalf("%d target resolutions, want 1", n)
	}
	for _, call := range requestsOf(h) {
		var op string
		_ = json.Unmarshal(call["op"], &op)
		if op != ops.OpPipeSend {
			continue
		}
		var got ops.PipeSendArgs
		if err := json.Unmarshal(call["args"], &got); err != nil || got.Target != first {
			t.Fatalf("an attempt went to %s, want %v", call["args"], first)
		}
	}
}
