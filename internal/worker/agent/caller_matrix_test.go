package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// A Worker in map enforcement decides every request of the Hub by its access
// map (epic E4, change map item A6; design 3.4): the device and the authority
// by the caller class of the operation, intersected with the request's
// actions, then the local policy as a separate step. The rules of the map
// replace origin.grant and origin.shell_ok.

const (
	matrixFreeKey  = "key-free"
	matrixBoundKey = "key-bound"
)

var (
	matrixActions = []ops.Action{ops.ActionAppInstall, ops.ActionFileRead, ops.ActionFileWrite, ops.ActionManage,
		ops.ActionMessage, ops.ActionOperate, ops.ActionRead}
	matrixFlags = []ops.RuleFlag{ops.FlagAppsInstall, ops.FlagCommandShell, ops.FlagFilesPull, ops.FlagFilesPush}
	matrixPub   = bytes.Repeat([]byte{0xb}, 32)
)

// matrixMap is the map of selfWorker in which every caller class holds every
// action: the user ownerA with an unbound and a bound API key, the Worker's
// own calls, and the peer peerWorker with the nomination of its session
// "nominated" (K4), a direct grant of its session "granted" (K5) and the bound
// master nomination of its session "master" (K7).
func matrixMap() policymap.Map {
	return policymap.Map{Serial: 1, WorkerID: selfWorker, IssuedAt: 1700000000000,
		Self: policymap.Self{WorkerActions: matrixActions},
		Peers: []policymap.Peer{{WorkerID: peerWorker, WorkerPub: matrixPub, Name: "peer", OwnerID: ownerB, Rules: []policymap.Rule{
			{SourceSession: "nominated", Kind: policymap.KindControl, Level: policymap.LevelControl, Flags: matrixFlags},
			{SourceSession: "granted", Kind: policymap.KindDirect, Level: policymap.LevelControl, Flags: matrixFlags},
			{SourceSession: "master", Kind: policymap.KindControl, VerifiedSource: true, Level: policymap.LevelControl, Flags: matrixFlags},
		}}},
		Users: []policymap.User{{UserID: ownerA, Name: "alice", Actions: matrixActions, Keys: []policymap.Key{
			{KeyID: matrixFreeKey, Name: "free", Actions: matrixActions},
			{KeyID: matrixBoundKey, Name: "bound", Actions: matrixActions, WorkerID: peerWorker},
		}}},
	}
}

// matrixOrigins are the origins of the caller classes as the Hub derives them
// for the principals of matrixMap.
func matrixOrigins() map[ops.CallerClass]proto.Origin {
	from := func(o proto.Origin, worker, owner string) proto.Origin {
		o.SourceWorkerID, o.SourceWorkerFP, o.SourceWorkerOwnerID = worker, "fp-"+worker, owner
		return o
	}
	session := func(worker, owner, name, proof string) proto.Origin {
		o := from(proto.Origin{Kind: proto.OriginWorker}, worker, owner)
		o.SourceSession, o.SourceProof = name, proof
		return o
	}
	return map[ops.CallerClass]proto.Origin{
		ops.CallerUser:   {Kind: proto.OriginUser, UserID: ownerA},
		ops.CallerAPIKey: {Kind: proto.OriginAPIKey, UserID: ownerA, KeyID: matrixFreeKey},
		ops.CallerBoundKey: from(proto.Origin{Kind: proto.OriginAPIKey, UserID: ownerA, KeyID: matrixBoundKey,
			KeyBoundWorkerID: peerWorker}, peerWorker, ownerB),
		ops.CallerWorkerSelf:  session(selfWorker, ownerA, "own", proto.OriginProofClaimed),
		ops.CallerNomination:  session(peerWorker, ownerB, "nominated", proto.OriginProofClaimed),
		ops.CallerDirectGrant: session(peerWorker, ownerB, "granted", proto.OriginProofClaimed),
		ops.CallerMasterLease: session(peerWorker, ownerB, "master", proto.OriginProofVerified),
		ops.CallerHub:         from(proto.Origin{Kind: proto.OriginWorker}, selfWorker, ownerA),
	}
}

// matrixAllowed reports whether matrixMap lets the origin of class c through
// for an operation of row: the operation reaches a Worker and c is one of its
// classes. The own-Worker rule of the Worker's own calls counts for a calling
// session in K4 and K5 as well, and without one in K3 and K9.
func matrixAllowed(row ops.OpCallers, c ops.CallerClass) bool {
	if row.HubAnswers || row.Resource != ops.CallResourceSession && row.Resource != ops.CallResourceWorker {
		return false
	}
	in := func(k ops.CallerClass) bool { return slices.Contains(row.Classes, k) }
	switch c {
	case ops.CallerWorkerSelf:
		return in(ops.CallerWorkerSelf) || in(ops.CallerNomination) || in(ops.CallerDirectGrant)
	case ops.CallerHub:
		return in(ops.CallerWorkerSelf) || in(ops.CallerHub)
	}
	return in(c)
}

// matrixWithout returns matrixMap without the entry that admits class c.
func matrixWithout(c ops.CallerClass) policymap.Map {
	m := matrixMap()
	dropKey := func(id string) {
		m.Users[0].Keys = slices.DeleteFunc(m.Users[0].Keys, func(k policymap.Key) bool { return k.KeyID == id })
	}
	dropRule := func(session string) {
		m.Peers[0].Rules = slices.DeleteFunc(m.Peers[0].Rules, func(r policymap.Rule) bool { return r.SourceSession == session })
	}
	switch c {
	case ops.CallerUser:
		m.Users = nil
	case ops.CallerAPIKey:
		dropKey(matrixFreeKey)
	case ops.CallerBoundKey:
		dropKey(matrixBoundKey)
	case ops.CallerWorkerSelf, ops.CallerHub:
		m.Self.WorkerActions = nil
	case ops.CallerNomination:
		dropRule("nominated")
	case ops.CallerDirectGrant:
		dropRule("granted")
	case ops.CallerMasterLease:
		dropRule("master")
	}
	return m
}

// mapLink returns the context of a link in map enforcement that holds m, as
// the connector holds an applied map (encoded and decoded).
func mapLink(t *testing.T, m policymap.Map) context.Context {
	t.Helper()
	doc, err := policymap.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	held, err := policymap.Decode(doc)
	if err != nil {
		t.Fatal(err)
	}
	l := &Link{maps: &linkMap{}}
	l.maps.cur.Store(&held)
	return withLink(context.Background(), l)
}

// serveMapped serves one op.request of the Hub on a connection that holds m
// and returns the type of the final frame and, for an error, its code.
func serveMapped(t *testing.T, srv *OpServer, m policymap.Map, op string, actions []ops.Action, args any, origin any) (json.RawMessage, string, proto.Code) {
	t.Helper()
	rq := map[string]any{"type": proto.TypeOpRequest, "op": op, "actions": actions, "args": args, "origin": origin}
	st := newFakeOpStream(t, rq)
	srv.ServeStream(mapLink(t, m), st)
	types := st.types(t)
	last := types[len(types)-1]
	if last == proto.TypeError {
		return st.frame(len(types) - 1), last, st.errorFrame(t).Code
	}
	return st.frame(len(types) - 1), last, ""
}

// serveSigned is serveMapped for a request of the peer peerWorker as a target
// of this release gets it (epic E5/2): the map lists the peer under the key
// peer, the welcome states call_sign_v1, and the request carries the peer's
// proof over the arguments args and the Hub-owned members of args in
// hub_args. A bound key's origin names no session: the proof signs none.
func serveSigned(t *testing.T, srv *OpServer, m policymap.Map, peer *identity.Key, op string, actions []ops.Action, args any, origin *proto.Origin) (json.RawMessage, string, proto.Code) {
	t.Helper()
	return serveSignedHub(t, srv, m, peer, op, actions, args, nil, origin)
}

// serveSignedHub is serveSigned with hub_args set to hub; nil takes the
// Hub-owned members of args.
func serveSignedHub(t *testing.T, srv *OpServer, m policymap.Map, peer *identity.Key, op string, actions []ops.Action, args any, hub map[string]json.RawMessage, origin *proto.Origin) (json.RawMessage, string, proto.Code) {
	t.Helper()
	raw := callArgs(t, args)
	if hub == nil {
		var all map[string]json.RawMessage
		if err := json.Unmarshal(raw, &all); err != nil {
			t.Fatal(err)
		}
		hub = map[string]json.RawMessage{}
		for _, name := range ops.HubOwnedMembers(op) {
			if v, ok := all[name]; ok {
				hub[name] = v
			}
		}
	}
	pr := callProof{key: peer, caller: origin.SourceWorkerID, target: selfWorker, op: op, source: origin.SourceSession, args: raw, nonce: newNonce(t)}
	rq := map[string]any{"type": proto.TypeOpRequest, "op": op, "actions": actions, "origin": origin,
		"caller": pr.relayed(t), "hub_args": hub}
	st := newFakeOpStream(t, rq)
	srv.ServeStream(withLink(context.Background(), verifyLink(t, signKey(t), true, matrixSigning(m, peer))), st)
	types := st.types(t)
	last := types[len(types)-1]
	if last == proto.TypeError {
		return st.frame(len(types) - 1), last, st.errorFrame(t).Code
	}
	return st.frame(len(types) - 1), last, ""
}

// TestCallerMatrix: every operation of the caller inventory in every caller
// class, on a connection in map enforcement, with requests that carry no
// caller proof (epic E5/2). A request whose origin names a calling Worker (K3
// to K7, and K9 for an operation that also takes the Worker's own calls) is
// refused with caller_proof_required whatever the map says, and nothing of it
// runs; TestCallerMatrixWithProofs decides the same requests with their
// proofs. The others (a person, an unbound key, the Hub's own request): an
// operation that reaches a Worker runs in the classes of its row, with what
// the map entry allows intersected with the request's actions; it is refused
// with forbidden in every other class, when the map lacks the entry of the
// caller, when the request carries no action and with an empty map. An
// operation the Hub answers itself is refused in every class.
func TestCallerMatrix(t *testing.T) {
	ex := &fakeExec{}
	// The local pipe_accept_from accepts the peer: only the map decides.
	p := NewPolicy(nil)
	p.SetWorkerID(selfWorker)
	p.SetPipeAcceptFrom(config.PipeAcceptFrom{Allow: []string{peerWorker}})
	srv := newOpServer(t, ex, func(c *OpServerConfig) { c.Policy = p })
	origins := matrixOrigins()
	args := map[string]any{"worker_id": selfWorker, "target": map[string]any{"worker_id": selfWorker, "session_name": "work"}}
	empty := policymap.Map{Serial: 1, WorkerID: selfWorker}
	refusedWith := func(name string, m policymap.Map, op string, actions []ops.Action, origin proto.Origin, want proto.Code) {
		t.Helper()
		before := len(ex.requests())
		if _, typ, code := serveMapped(t, srv, m, op, actions, args, origin); typ != proto.TypeError || code != want {
			t.Errorf("%s: %s %s, want %s", name, typ, code, want)
		}
		if len(ex.requests()) != before {
			t.Errorf("%s: a refused request reached the executor", name)
		}
	}
	refused := func(name string, m policymap.Map, op string, actions []ops.Action, origin proto.Origin) {
		t.Helper()
		refusedWith(name, m, op, actions, origin, proto.CodeForbidden)
	}
	allowed, required := 0, 0
	for _, row := range ops.CallerInventory() {
		op, inCatalog := ops.Lookup(row.Op)
		// Scheduler-only operations use an owner's authenticated Hub delivery,
		// which is distinct from the user and Worker origins in this matrix.
		// TestUsageMaintenanceWireRefusesIndirectCallers covers their admission.
		if inCatalog && op.SchedulerOnly {
			continue
		}
		request := matrixActions
		if inCatalog {
			request = op.Actions
		}
		for class, origin := range origins {
			name := row.Op + " in " + string(class)
			if origin.SourceWorkerID != "" && (class != ops.CallerHub || !hubsOwn(row)) {
				required++
				refusedWith(name+" without its proof", matrixMap(), row.Op, request, origin, proto.CodeCallerProofRequired)
				continue
			}
			if !matrixAllowed(row, class) {
				refused(name, matrixMap(), row.Op, request, origin)
				continue
			}
			allowed++
			before := len(ex.requests())
			if _, typ, code := serveMapped(t, srv, matrixMap(), row.Op, request, args, origin); typ != proto.TypeOpResult {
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
			refused(name+" without its map entry", matrixWithout(class), row.Op, request, origin)
			refused(name+" without request actions", matrixMap(), row.Op, []ops.Action{}, origin)
			refused(name+" with an empty map", empty, row.Op, request, origin)
		}
	}
	if allowed == 0 || required == 0 {
		t.Fatalf("allowed %d, proofs required %d: the matrix tested nothing", allowed, required)
	}
}

// TestCallerMatrixRevokedKeyBesideALiveOne: the map lists only the live keys of
// a user. A request whose origin names a key without an entry (one that was
// revoked) is refused, while the live key of the same user runs.
func TestCallerMatrixRevokedKeyBesideALiveOne(t *testing.T) {
	ex := &fakeExec{}
	srv := newOpServer(t, ex)
	m := matrixMap()
	m.Users[0].Keys = []policymap.Key{{KeyID: "key-live", Name: "live", Actions: []ops.Action{ops.ActionRead}}}
	read := []ops.Action{ops.ActionRead}
	args := map[string]any{"worker_id": selfWorker}
	revoked := proto.Origin{Kind: proto.OriginAPIKey, UserID: ownerA, KeyID: "key-revoked"}
	if _, typ, code := serveMapped(t, srv, m, ops.OpSessionsList, read, args, revoked); typ != proto.TypeError || code != proto.CodeForbidden {
		t.Fatalf("the revoked key: %s %s, want forbidden", typ, code)
	}
	if n := len(ex.requests()); n != 0 {
		t.Fatalf("the revoked key reached the executor %d times", n)
	}
	live := proto.Origin{Kind: proto.OriginAPIKey, UserID: ownerA, KeyID: "key-live"}
	if _, typ, code := serveMapped(t, srv, m, ops.OpSessionsList, read, args, live); typ != proto.TypeOpResult {
		t.Fatalf("the live key: %s %s, want a result", typ, code)
	}
}

// writeOutcome decodes the write result of a final frame.
func writeOutcome(t *testing.T, frame json.RawMessage) ops.WriteResult {
	t.Helper()
	var f OpResultFrame
	var res ops.WriteResult
	if err := json.Unmarshal(frame, &f); err != nil || json.Unmarshal(f.Result, &res) != nil {
		t.Fatalf("frame %s is not a write result", frame)
	}
	return res
}

// TestCallerMatrixModifiedHub: a Hub that sends what the map does not allow
// gets a refusal from the Worker, and the Worker takes the grant and the
// command shell rule from its map, not from the Hub's flags. The local policy
// still decides after the map. A real executor serves the requests. The
// requests of the peer carry its proof (epic E5/2); the same requests without
// one are refused with caller_proof_required whatever the map says.
func TestCallerMatrixModifiedHub(t *testing.T) {
	all := []ops.Action{ops.ActionMessage, ops.ActionOperate, ops.ActionRead}
	newMapEnv := func(t *testing.T, accept string) *originEnv {
		o := newOriginEnv(t, accept)
		o.host.addSession("sh", "bash")
		o.cls.set("bash", ops.PaneKindShell, ops.PaneStateStable)
		return o
	}
	peerSession := func(session string, grant, shell bool) *proto.Origin {
		o := workerOrigin(peerWorker, "fp-peer", ownerB)
		o.SourceSession, o.SourceProof = session, proto.OriginProofClaimed
		if grant {
			o.Grant, o.GrantID = true, shellGrantID
		}
		o.ShellOK = shell
		return o
	}
	withRules := func(rules ...policymap.Rule) policymap.Map {
		m := matrixMap()
		m.Peers[0].Rules = rules
		return m
	}
	control := func(target string, flags ...ops.RuleFlag) policymap.Rule {
		return policymap.Rule{SourceSession: "master", TargetSession: target, Kind: policymap.KindDirect,
			Level: policymap.LevelControl, Flags: append([]ops.RuleFlag{}, flags...)}
	}
	shellArgs := func() any { return rawArgs("sh", false, map[string]any{"text": "ls", "submit": true}) }
	peerKey := signKey(t)

	t.Run("request actions wider than the map", func(t *testing.T) {
		o := newMapEnv(t, "none")
		m := matrixMap()
		m.Users[0].Actions = []ops.Action{ops.ActionRead}
		user := &proto.Origin{Kind: proto.OriginUser, UserID: ownerA}
		if _, typ, code := serveMapped(t, o.srv, m, ops.OpSendText, all, sendText("work", "hi", false), user); typ != proto.TypeError || code != proto.CodeForbidden {
			t.Fatalf("send_text of a reader: %s %s, want forbidden", typ, code)
		}
		if n := len(o.host.pastes()); n != 0 {
			t.Fatalf("a refused request pasted %d times", n)
		}
		// The same request in the legacy model runs: the map refused it.
		if typ, code := o.serve(ops.OpSendText, sendText("work", "hi", false), user); typ != proto.TypeOpResult {
			t.Fatalf("send_text in the legacy model: %s %s", typ, code)
		}
	})

	t.Run("a user the map does not list", func(t *testing.T) {
		o := newMapEnv(t, "none")
		stranger := &proto.Origin{Kind: proto.OriginUser, UserID: "user-x"}
		if _, typ, code := serveMapped(t, o.srv, matrixMap(), ops.OpSessionsList, all, map[string]any{}, stranger); typ != proto.TypeError || code != proto.CodeForbidden {
			t.Fatalf("a user without an entry: %s %s, want forbidden", typ, code)
		}
	})

	t.Run("grant and shell_ok of a Worker the map does not list", func(t *testing.T) {
		o := newMapEnv(t, "none")
		m := matrixMap()
		m.Peers = nil
		if _, typ, code := serveMapped(t, o.srv, m, ops.OpSendText, all, shellArgs(), peerSession("master", true, true)); typ != proto.TypeError || code != proto.CodeForbidden {
			t.Fatalf("a Worker without an entry: %s %s, want forbidden", typ, code)
		}
		if n := len(o.host.eventLog()); n != 0 {
			t.Fatalf("events after the refusal: %v", o.host.eventLog())
		}
	})

	t.Run("shell_ok without the command shell rule", func(t *testing.T) {
		o := newMapEnv(t, "none")
		frame, typ, code := serveSigned(t, o.srv, withRules(control("sh")), peerKey, ops.OpSendText, all, shellArgs(), peerSession("master", true, true))
		if typ != proto.TypeOpResult {
			t.Fatalf("send_text: %s %s", typ, code)
		}
		if res := writeOutcome(t, frame); res.Outcome != ops.OutcomeFailedNotSent || res.Reason != proto.CodeShellPane.String() {
			t.Fatalf("shell_ok without the rule: %+v, want the shell_pane refusal", res)
		}
		if n := len(o.host.eventLog()); n != 0 {
			t.Fatalf("events after the refusal: %v", o.host.eventLog())
		}
	})

	t.Run("the command shell rule without shell_ok", func(t *testing.T) {
		o := newMapEnv(t, "none")
		frame, typ, code := serveSigned(t, o.srv, withRules(control("sh", ops.FlagCommandShell)), peerKey, ops.OpSendText, all, shellArgs(), peerSession("master", false, false))
		if typ != proto.TypeOpResult {
			t.Fatalf("send_text: %s %s", typ, code)
		}
		if res := writeOutcome(t, frame); res.Outcome != ops.OutcomeDelivered || res.Forced {
			t.Fatalf("the command shell rule: %+v, want delivered and not forced", res)
		}
	})

	t.Run("the rule, not origin.grant, lifts pipe_accept_from", func(t *testing.T) {
		o := newMapEnv(t, "none")
		nominated := policymap.Rule{SourceSession: "master", Kind: policymap.KindControl, Level: policymap.LevelControl}
		frame, typ, code := serveSigned(t, o.srv, withRules(nominated), peerKey, ops.OpPipeSend, all, messageArgs(ops.OpPipeSend), peerSession("master", false, false))
		if typ != proto.TypeOpResult {
			t.Fatalf("pipe_send of a nominated session: %s %s, want a result", typ, code)
		}
		if res := writeOutcome(t, frame); res.Outcome != ops.OutcomeDelivered {
			t.Fatalf("pipe_send of a nominated session: %+v, want delivered", res)
		}
		if p := o.host.pastes(); len(p) != 1 || !strings.Contains(p[0].Text, "hi") {
			t.Fatalf("pipe_send of a nominated session pasted %+v, want the message once", p)
		}
		// A bound key has no rule: the local pipe_accept_from still refuses it.
		bound := &proto.Origin{Kind: proto.OriginAPIKey, UserID: ownerA, KeyID: matrixBoundKey, KeyBoundWorkerID: peerWorker,
			SourceWorkerID: peerWorker, SourceWorkerFP: "fp-peer", SourceWorkerOwnerID: ownerB}
		if _, typ, code := serveSigned(t, o.srv, matrixMap(), peerKey, ops.OpPipeSend, all, messageArgs(ops.OpPipeSend), bound); typ != proto.TypeError || code != proto.CodePipeOriginRefused {
			t.Fatalf("pipe_send of a bound key: %s %s, want pipe_origin_refused", typ, code)
		}
	})

	t.Run("a signed paste the Hub admitted only as a prompt", func(t *testing.T) {
		// The map still holds a Control rule the Hub did not apply (it
		// admitted a Message grant): the Worker neither adds the Enter the
		// caller did not sign nor pastes without the Enter the Hub requires.
		o := newMapEnv(t, "none")
		args := rawArgs("work", false, map[string]any{"text": "hi", "submit": false, "agent_only": true})
		prompt := map[string]json.RawMessage{"agent_only": json.RawMessage("true"), "submit": json.RawMessage("true")}
		frame, typ, code := serveSignedHub(t, o.srv, withRules(control("work")), peerKey, ops.OpSendText, all, args, prompt, peerSession("master", false, false))
		if typ != proto.TypeError || code != proto.CodeForbidden || !bytes.Contains(frame, []byte("submitted prompts")) {
			t.Fatalf("a paste admitted as a prompt: %s %s %s, want forbidden naming submitted prompts", typ, code, frame)
		}
		if n := len(o.host.eventLog()); n != 0 || len(o.host.pastes()) != 0 {
			t.Fatalf("the refused request reached the pane: %v", o.host.eventLog())
		}
		// The same paste admitted under the Control rule runs as signed.
		frame, typ, code = serveSigned(t, o.srv, withRules(control("work")), peerKey, ops.OpSendText, all, args, peerSession("master", false, false))
		if typ != proto.TypeOpResult {
			t.Fatalf("a paste admitted under Control: %s %s", typ, code)
		}
		if res := writeOutcome(t, frame); res.Outcome != ops.OutcomeDelivered {
			t.Fatalf("a paste admitted under Control: %+v, want delivered", res)
		}
		if ev := o.host.eventLog(); len(ev) != 1 || !strings.HasPrefix(ev[0], "paste ") {
			t.Fatalf("a paste admitted under Control: events %v, want one paste and no Enter", ev)
		}
		// Where the map allows only the prompt (a Message rule), it runs as
		// the Hub's submitted prompt, as the Message grant promises.
		o = newMapEnv(t, "none")
		message := policymap.Rule{SourceSession: "master", TargetSession: "work", Kind: policymap.KindDirect, Level: policymap.LevelMessage}
		frame, typ, code = serveSignedHub(t, o.srv, withRules(message), peerKey, ops.OpSendText, all, args, prompt, peerSession("master", false, false))
		if typ != proto.TypeOpResult {
			t.Fatalf("a prompt under a Message rule: %s %s", typ, code)
		}
		if res := writeOutcome(t, frame); res.Outcome != ops.OutcomeDelivered {
			t.Fatalf("a prompt under a Message rule: %+v, want delivered", res)
		}
		if ev := o.host.eventLog(); len(ev) != 2 || !strings.HasPrefix(ev[1], "keys ") {
			t.Fatalf("a prompt under a Message rule: events %v, want the paste and its Enter", ev)
		}
	})

	t.Run("a peer's request without its proof", func(t *testing.T) {
		o := newMapEnv(t, "none")
		for _, signs := range []bool{true, false} {
			m := matrixSigning(withRules(control("sh", ops.FlagCommandShell)), peerKey)
			m.Peers[0].SignsCalls = signs
			if _, typ, code := serveMapped(t, o.srv, m, ops.OpSendText, all, shellArgs(), peerSession("master", false, false)); typ != proto.TypeError || code != proto.CodeCallerProofRequired {
				t.Fatalf("signs_calls %v: %s %s, want caller_proof_required", signs, typ, code)
			}
		}
		if n := len(o.host.eventLog()); n != 0 || len(o.host.pastes()) != 0 {
			t.Fatalf("an unsigned request reached the pane: %v", o.host.eventLog())
		}
	})

	t.Run("the local policy after the map", func(t *testing.T) {
		o := newMapEnv(t, "none")
		o.policy.SetPreviewOnly(true)
		user := &proto.Origin{Kind: proto.OriginUser, UserID: ownerA}
		frame, typ, code := serveMapped(t, o.srv, matrixMap(), ops.OpSendText, all, sendText("work", "hi", false), user)
		if typ != proto.TypeError || code != proto.CodeForbidden || !bytes.Contains(frame, []byte(proto.CodePreviewOnly)) {
			t.Fatalf("send_text on a preview-only Worker: %s %s %s, want forbidden, preview_only", typ, code, frame)
		}
		if n := len(o.host.pastes()); n != 0 {
			t.Fatalf("a preview-only Worker pasted %d times", n)
		}
	})
}
