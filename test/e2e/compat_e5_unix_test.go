//go:build e2e && unix

package e2e

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/hubid"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/testutil/tmuxtest"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	wstore "github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term/tmux"
)

// TestCompatE5 holds the rows of the table of mixed versions of epic E5
// (signed Worker calls; design 3.5, G11), as they stand in step 2 (epic E5/2,
// P18), against the default Hub of this release and real Workers (connector,
// op server, executor over a private tmux, event stream, call client):
//
//   - a caller that signs and a target that verifies: the call carries the
//     proof (a target given as text is resolved first), and the target
//     requires it: a request that names the caller without a proof is refused
//     with caller_proof_required; also for a call of the Worker to itself;
//   - a caller that signs and a target that does not verify (a Worker of a
//     release before the access map): the Hub sends it today's request, and
//     the call is delivered;
//   - a caller that does not sign (a Worker of the release before) and a
//     target that verifies: the Hub relays nothing and answers the caller
//     caller_proof_required; the caller gains call.sign at its next connect,
//     and its signed calls are delivered while the target still refuses a
//     request without a proof; it loses call.sign again, and its calls are
//     refused again;
//   - a person: no proof;
//   - a Worker of this release at a Hub of E4, also a Hub rolled back from E5
//     to E4: the welcome does not state call_sign_v1, the Worker calls as a
//     Worker of E4 (no proof, the target as text, no target_resolve), but as
//     a target it refuses a request of a Worker without a proof, also of its
//     own calls; back at a Hub of this release the welcome states it again.
func TestCompatE5(t *testing.T) {
	ph := startShareHub(t)
	ownerID, owner := (&shareE2E{t: t, ph: ph}).user("carol")

	t.Run("a caller that signs and a target that verifies", func(t *testing.T) {
		a := startE5Peer(t, ph, ownerID, "caller-1", true, true)
		b := startE5Peer(t, ph, ownerID, "target-1", true, true)
		e5Grant(t, ph, a, b, ownerID)
		b.waitPeer(t, a, true)
		if w, ok := a.cc.Welcome(); !ok || !w.CallSignV1 {
			t.Fatalf("the caller's welcome = %+v, want call_sign_v1", w)
		}
		// A target given as text: the caller resolves it first.
		if err := a.sendText("target-1:work", "SIGNED-CROSS-PROMPT"); err != nil {
			t.Fatalf("a signed send_text to another Worker: %v", err)
		}
		b.waitPane(t, "SIGNED-CROSS-PROMPT")
		if typ, code := e5Unsigned(t, ph, a, b, "UNSIGNED-PROMPT"); typ != proto.TypeError || code != proto.CodeCallerProofRequired {
			t.Fatalf("a request that names the caller without a proof: %s %s, want caller_proof_required", typ, code)
		}
		// A call of the Worker to itself, with no grant.
		if err := a.pipeSend(a.wid, "SIGNED-SELF-MESSAGE"); err != nil {
			t.Fatalf("a signed pipe_send of the Worker to itself: %v", err)
		}
		a.waitPane(t, "SIGNED-SELF-MESSAGE")
		if typ, code := e5Unsigned(t, ph, a, a, "UNSIGNED-SELF-PROMPT"); typ != proto.TypeError || code != proto.CodeCallerProofRequired {
			t.Fatalf("a request of the Worker to itself without a proof: %s %s, want caller_proof_required", typ, code)
		}
		time.Sleep(200 * time.Millisecond)
		if strings.Contains(b.pane(t), "UNSIGNED-PROMPT") || strings.Contains(a.pane(t), "UNSIGNED-SELF-PROMPT") {
			t.Fatal("a request without the required proof reached a pane")
		}
	})

	t.Run("a caller that signs and a target that does not verify", func(t *testing.T) {
		a := startE5Peer(t, ph, ownerID, "caller-2", true, true)
		old := startOlderE5Peer(t, ph, ownerID, "target-2")
		e5GrantLevel(t, ph, a, old, ownerID, e5Control) // the thin client has no Message prompts
		if err := a.sendText(map[string]any{"worker_id": old.wid, "session_name": "work"}, "TODAYS-REQUEST"); err != nil {
			t.Fatalf("a signed send_text to an older Worker: %v", err)
		}
		old.waitPane(t, "TODAYS-REQUEST")
	})

	t.Run("a caller that does not sign, then gains call.sign and loses it", func(t *testing.T) {
		a := startE5Peer(t, ph, ownerID, "caller-3", true, false)
		b := startE5Peer(t, ph, ownerID, "target-3", true, true)
		e5Grant(t, ph, a, b, ownerID)
		target := map[string]any{"worker_id": b.wid, "session_name": "work"}
		unsigned := func(text string) {
			t.Helper()
			b.waitPeer(t, a, false)
			if w, ok := a.cc.Welcome(); !ok || w.CallSignV1 {
				t.Fatalf("the welcome of a caller that does not sign = %+v", w)
			}
			if err := a.sendText(target, text); proto.CodeOf(err) != proto.CodeCallerProofRequired {
				t.Fatalf("send_text without a proof: %v, want caller_proof_required", err)
			}
		}
		unsigned("BEFORE-THE-UPDATE")

		a.reconnect(t, ph, true)
		b.waitPeer(t, a, true)
		if err := a.sendText(target, "AFTER-THE-UPDATE"); err != nil {
			t.Fatalf("send_text after the update: %v", err)
		}
		b.waitPane(t, "AFTER-THE-UPDATE")
		if typ, code := e5Unsigned(t, ph, a, b, "UNSIGNED-AFTER-THE-UPDATE"); typ != proto.TypeError || code != proto.CodeCallerProofRequired {
			t.Fatalf("a request without a proof after the update: %s %s, want caller_proof_required", typ, code)
		}

		a.reconnect(t, ph, false)
		unsigned("AFTER-THE-ROLLBACK")
		time.Sleep(200 * time.Millisecond)
		if p := b.pane(t); strings.Contains(p, "BEFORE-THE-UPDATE") || strings.Contains(p, "AFTER-THE-ROLLBACK") {
			t.Fatal("an unsigned call reached the target's pane")
		}
	})

	t.Run("a person: no proof", func(t *testing.T) {
		b := startE5Peer(t, ph, ownerID, "target-4", true, true)
		code, body := ph.do("POST", "/api/v1/ops/send_text", map[string]any{"request_id": ops.NewUUIDv7(),
			"target": map[string]any{"worker_id": b.wid, "session_name": "work"}, "text": "FROM-A-PERSON", "submit": true}, owner)
		if code != http.StatusOK || !strings.Contains(body, string(ops.OutcomeDelivered)) {
			t.Fatalf("send_text of the owner: %d %s", code, body)
		}
		b.waitPane(t, "FROM-A-PERSON")
	})

	t.Run("a Worker of this release at a Hub of E4, and after the Hub was rolled back to E4", func(t *testing.T) {
		h := newConnHub(t)
		seedOwner(t, h)
		w := startE4Worker(t, h.url(), h.pin(), proto.FeaturePolicyMap, proto.FeatureCallSign)
		cc := agent.NewCallClient(agent.CallConfig{})
		w.conn.OnLink("hub-call", cc.Serve)
		row := h.enrol(w.key.Public(), "build-box")
		welcome := func(what string, callSign bool) {
			t.Helper()
			eventually(t, what, func() bool {
				wl, ok := cc.Welcome()
				mode, m := w.conn.AccessMap()
				return ok && wl.CallSignV1 == callSign && mode == agent.AccessMapEnforced && m != nil
			})
		}
		w.waitMap(t, h, row.ID)
		welcome("the welcome of this release to state call_sign_v1", true)

		// The Hub is rolled back to E4 on its address and identity.
		snap, err := h.service().Identity().Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		h.stop()
		h.mu.Lock()
		addr := h.addr
		h.mu.Unlock()
		e4 := startE4Hub(t, h, snap, addr, row.ID)
		welcome("the welcome of the Hub of E4 without call_sign_v1", false)
		ctx, cancel := context.WithTimeout(agent.WithSourceSession(context.Background(), "agent"), 15*time.Second)
		defer cancel()
		var res ops.WriteResult
		if err := cc.Do(ctx, ops.OpPipeSend, map[string]any{"request_id": ops.NewUUIDv7(), "target": "build-box:work", "text": "hi"}, &res); err != nil || res.Outcome != ops.OutcomeDelivered {
			t.Fatalf("pipe_send at the Hub of E4: %+v %v", res, err)
		}
		calls := e4.calls()
		if len(calls) != 1 {
			t.Fatalf("the Hub of E4 got %d calls, want the pipe_send alone (no target_resolve): %s", len(calls), calls)
		}
		var call map[string]json.RawMessage
		var args struct {
			Target json.RawMessage `json:"target"`
		}
		if err := json.Unmarshal(calls[0], &call); err != nil || json.Unmarshal(call["args"], &args) != nil {
			t.Fatalf("the call frame %s", calls[0])
		}
		if _, signed := call["caller"]; signed || string(call["op"]) != `"`+ops.OpPipeSend+`"` || string(args.Target) != `"build-box:work"` {
			t.Fatalf("the call at the Hub of E4 = %s, want pipe_send without a proof and with the target as text", calls[0])
		}
		// As a target it requires proofs whatever the Hub states: a call of
		// the Worker to itself without a proof is refused.
		ran := w.ran.Load()
		if typ, code := e4.selfCall(t, sessionOrigin(t, row.ID, w.key, "owner-1", "agent")); typ != proto.TypeError || code != proto.CodeCallerProofRequired {
			t.Fatalf("a call of the Worker to itself without a proof at the Hub of E4: %s %s, want caller_proof_required", typ, code)
		}
		if w.ran.Load() != ran {
			t.Fatal("the refused call ran")
		}

		// Forward to this release again: the next connect states it.
		e4.stop()
		h.start(addr)
		welcome("the welcome of this release to state call_sign_v1 again", true)
	})
}

// TestCompatE5Step2 holds the new row of the table of mixed versions of step
// 2 (epic E5/2, P18; G14): a caller of an older release, any target. Against
// the default Hub of this release and real Workers:
//
//   - an older Worker that does not announce call.sign gets
//     caller_proof_required for a call to another Worker, which the Hub does
//     not relay: nothing reaches the target, whose grant would allow it;
//     calls the Hub answers itself still work for it;
//   - a Worker of this release, which signs, still reaches that older Worker:
//     the Hub sends it today's request, as to a thin client, which only
//     receives requests;
//   - a person still reaches it as well.
func TestCompatE5Step2(t *testing.T) {
	ph := startShareHub(t)
	ownerID, owner := (&shareE2E{t: t, ph: ph}).user("dora")
	old := startOlderE5Peer(t, ph, ownerID, "old-box")
	cur := startE5Peer(t, ph, ownerID, "current-box", true, true)
	e5Grant(t, ph, old, cur, ownerID)
	e5GrantLevel(t, ph, cur, old, ownerID, e5Control) // the thin client has no Message prompts
	cur.waitPeer(t, old, false)
	if w, ok := old.cc.Welcome(); !ok || w.CallSignV1 {
		t.Fatalf("the welcome of the older Worker = %+v, want no call_sign_v1", w)
	}

	// The older Worker's call to another Worker is refused by the Hub.
	err := old.sendText(map[string]any{"worker_id": cur.wid, "session_name": "work"}, "FROM-AN-OLDER-WORKER")
	if proto.CodeOf(err) != proto.CodeCallerProofRequired || !strings.Contains(err.Error(), "update the calling Worker") {
		t.Fatalf("send_text of the older Worker: %v, want caller_proof_required naming the update", err)
	}
	ctx, cancel := context.WithTimeout(agent.WithSourceSession(context.Background(), "agent"), 20*time.Second)
	defer cancel()
	var list ops.WorkersListResult
	if err := old.cc.Do(ctx, ops.OpWorkersList, map[string]any{}, &list); err != nil {
		t.Fatalf("workers_list of the older Worker, which the Hub answers: %v", err)
	}

	// A Worker that signs reaches the older Worker, and so does a person.
	if err := cur.sendText(map[string]any{"worker_id": old.wid, "session_name": "work"}, "FROM-A-SIGNING-WORKER"); err != nil {
		t.Fatalf("a signed send_text to the older Worker: %v", err)
	}
	old.waitPane(t, "FROM-A-SIGNING-WORKER")
	code, body := ph.do("POST", "/api/v1/ops/send_text", map[string]any{"request_id": ops.NewUUIDv7(),
		"target": map[string]any{"worker_id": old.wid, "session_name": "work"}, "text": "FROM-A-PERSON", "submit": true}, owner)
	if code != http.StatusOK || !strings.Contains(body, string(ops.OutcomeDelivered)) {
		t.Fatalf("send_text of the owner to the older Worker: %d %s", code, body)
	}
	old.waitPane(t, "FROM-A-PERSON")

	time.Sleep(200 * time.Millisecond)
	if strings.Contains(cur.pane(t), "FROM-AN-OLDER-WORKER") {
		t.Fatal("the unsigned call of the older Worker reached the target")
	}
}

// e5Peer is a Worker as its modules wire it: connector, op server that
// decides by the access maps it hands the connector, executor over a private
// tmux whose sessions "agent" and "work" run an agent (a script named claude
// that echoes what it is typed), event stream and call client. mapped makes
// it announce policy.map; signs (switchable) call.sign. A Worker with neither
// plays a Worker of a release before the access map, which does not verify
// callers.
type e5Peer struct {
	wid   string
	owner string
	key   *identity.Key
	tmux  *tmuxtest.Server
	conn  *agent.Connector
	cc    *agent.CallClient
	signs atomic.Bool
}

func startE5Peer(t *testing.T, ph *shareHub, ownerID, name string, mapped, signs bool) *e5Peer {
	t.Helper()
	return startE5PeerWith(t, ph, ownerID, name, mapped, signs, false)
}

// startOlderE5Peer starts a Worker of a release before the access map and
// before E5, as a target: it announces neither policy.map nor call.sign, and
// its op server (olderOpServer) runs what the Hub relays without checking a
// caller's proof. It plays the thin clients as well, which only receive
// requests: it announces exactly their operations and features, so a grant
// that reaches it is one a thin client supports (Control; a Message prompt
// needs send_text.agent_only, which the thin clients lack).
func startOlderE5Peer(t *testing.T, ph *shareHub, ownerID, name string) *e5Peer {
	t.Helper()
	return startE5PeerWith(t, ph, ownerID, name, false, false, true)
}

func startE5PeerWith(t *testing.T, ph *shareHub, ownerID, name string, mapped, signs, older bool) *e5Peer {
	t.Helper()
	dir := t.TempDir()
	st, err := wstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.SaveShare(wstore.ShareSelection{Mode: wstore.ShareAll}); err != nil {
		t.Fatal(err)
	}
	enr := agent.NewEnrollments(st, dir)
	p := &e5Peer{wid: store.NewID(), owner: ownerID, tmux: tmuxtest.New(t)}
	p.signs.Store(signs)
	if p.key, err = enr.LoadOrCreateKey(); err != nil {
		t.Fatal(err)
	}
	if err := enr.Commit(context.Background(), agent.Enrollment{Pin: identity.Pin{Pub: ph.wsv.Identity().Public()}}); err != nil {
		t.Fatal(err)
	}
	if err := ph.st.InsertWorker(context.Background(), nil, store.WorkerRow{ID: p.wid, Pub: p.key.Public(), Name: name, OwnerID: ownerID,
		Kind: store.WorkerKindPrivate, CreatedAt: time.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	claude := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(claude, []byte("#!/bin/sh\ncat\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"agent", "work"} {
		p.tmux.NewSession(s, claude)
	}
	host, err := tmux.New(p.tmux.Socket())
	if err != nil {
		t.Fatal(err)
	}
	policy := agent.NewPolicy(st)
	ex, err := agent.NewExecutor(agent.Config{Host: host, Classifier: agentdetect.New(), State: st, Policy: policy, LockWait: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	opList := ex.Ops
	if older {
		// The operations the thin client serves (clients/core/mt_worker.c).
		opList = func() []string {
			return []string{ops.OpSessionsList, ops.OpSessionSnapshot, ops.OpSessionCapture, ops.OpSendText, ops.OpSendKeys,
				ops.OpShareGet, ops.OpShareSet}
		}
	}
	features := func() []string {
		if older {
			// Exactly what the thin client announces (clients/core/mt_worker.c).
			return proto.NormaliseFeatures([]string{proto.FeatureSendTextSubmit, proto.FeatureTextVerbatim})
		}
		f := slices.Clone(ex.Features())
		if mapped {
			f = append(f, proto.FeaturePolicyMap)
		}
		if p.signs.Load() {
			f = append(f, proto.FeatureCallSign)
		}
		return proto.NormaliseFeatures(f)
	}
	p.conn, err = agent.NewConnector(agent.ConnectorConfig{
		HubURL: "https://" + ph.addr, Name: name, Ops: opList, Features: features, Key: enr.LoadKey, Enrollment: enr,
		Policy: policy, PolicyLog: st, Dialer: agent.NewHubDialer(),
		Backoff:  &transport.Backoff{Initial: 5 * time.Millisecond, Max: 40 * time.Millisecond},
		IdlePoll: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := agent.NewOpServer(agent.OpServerConfig{Executor: ex, Policy: policy, Maps: p.conn})
	if err != nil {
		t.Fatal(err)
	}
	obs, err := agent.NewHostObserver(agent.HostObserverConfig{Host: host, Classifier: agentdetect.New(), Policy: policy})
	if err != nil {
		t.Fatal(err)
	}
	pub, err := agent.NewEventPublisher(agent.EventConfig{Observer: obs, Interval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	p.cc = agent.NewCallClient(agent.CallConfig{})
	if older {
		p.conn.OnLink("op-server", olderOpServer(ex))
	} else {
		p.conn.OnLink("op-server", srv.Serve)
	}
	p.conn.OnLink("events", pub.Serve)
	p.conn.OnLink("hub-call", p.cc.Serve)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); p.conn.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
		_ = srv.Stop(context.Background())
	})
	waitFor(t, name+" online", func() bool { return ph.wsv.Registry().IsOnline(p.wid) })
	waitFor(t, name+" call stream", p.cc.Connected)
	waitFor(t, name+" sessions in the Hub", func() bool {
		ws, ok := ph.events.Sessions(p.wid)
		return ok && len(ws.Sessions) == 2
	})
	return p
}

// olderOpServer is the op server of a Worker of a release before E5 on a
// link: it runs every op.request the Hub relays on the executor ex with the
// request's actions, arguments and origin, and checks no caller's proof (the
// Hub decides alone). It answers op.result or the error of the executor.
func olderOpServer(ex *agent.Executor) func(*agent.Link) {
	return func(l *agent.Link) {
		for {
			st, err := l.Session.Accept(l.Context())
			if err != nil {
				return
			}
			if st.Kind() != transport.KindOp {
				st.Reset()
				continue
			}
			go func() {
				defer func() { _ = st.Close() }()
				_ = st.SetReadDeadline(time.Now().Add(10 * time.Second))
				body, err := st.ReadFrame()
				if err != nil {
					return
				}
				var f struct {
					Op      string          `json:"op"`
					Actions []ops.Action    `json:"actions"`
					Args    json.RawMessage `json:"args"`
					Origin  *proto.Origin   `json:"origin"`
				}
				if err := json.Unmarshal(body, &f); err != nil {
					_ = st.WriteFrame(proto.ErrorFrame{Type: proto.TypeError, Code: proto.CodeInvalidArgument, Message: err.Error()})
					return
				}
				res, err := ex.Execute(l.Context(), agent.Request{Op: f.Op, Actions: f.Actions, Args: f.Args, Origin: f.Origin})
				if err != nil {
					_ = st.WriteFrame(proto.ErrorFrame{Type: proto.TypeError, Code: proto.CodeOf(err), Message: err.Error()})
					return
				}
				_ = st.WriteFrame(map[string]any{"type": proto.TypeOpResult, "result": res})
			}()
		}
	}
}

// reconnect ends the Worker's connection and waits for the next one, which
// announces call.sign when signs: the Worker was updated, or rolled back.
func (p *e5Peer) reconnect(t *testing.T, ph *shareHub, signs bool) {
	t.Helper()
	p.signs.Store(signs)
	ph.wsv.Registry().Disconnect(p.wid)
	waitFor(t, "the next connection", func() bool {
		w, ok := p.cc.Welcome()
		return ok && w.CallSignV1 == signs && ph.wsv.Registry().IsOnline(p.wid)
	})
}

// waitPeer waits until the access map of p lists the Worker q with
// signs_calls set to signs.
func (p *e5Peer) waitPeer(t *testing.T, q *e5Peer, signs bool) {
	t.Helper()
	waitFor(t, "the map to list the caller with its signs_calls", func() bool {
		mode, m := p.conn.AccessMap()
		if mode != agent.AccessMapEnforced || m == nil {
			return false
		}
		return slices.ContainsFunc(m.Peers, func(peer policymap.Peer) bool { return peer.WorkerID == q.wid && peer.SignsCalls == signs })
	})
}

func (p *e5Peer) pane(t *testing.T) string {
	t.Helper()
	return p.tmux.Capture("=work:")
}

func (p *e5Peer) waitPane(t *testing.T, text string) {
	t.Helper()
	waitFor(t, text+" in the pane", func() bool { return strings.Contains(p.pane(t), text) })
}

// sendText sends text as a submitted prompt from the session "agent" of p to
// target (a target object or text).
func (p *e5Peer) sendText(target any, text string) error {
	return p.call(ops.OpSendText, map[string]any{"request_id": ops.NewUUIDv7(), "target": target, "text": text, "submit": true})
}

// pipeSend sends text from the session "agent" of p to the session "work" of
// the Worker workerID.
func (p *e5Peer) pipeSend(workerID, text string) error {
	return p.call(ops.OpPipeSend, map[string]any{"request_id": ops.NewUUIDv7(),
		"target": map[string]any{"worker_id": workerID, "session_name": "work"}, "text": text})
}

func (p *e5Peer) call(op string, args any) error {
	ctx, cancel := context.WithTimeout(agent.WithSourceSession(context.Background(), "agent"), 20*time.Second)
	defer cancel()
	var res ops.WriteResult
	if err := p.cc.Do(ctx, op, args, &res); err != nil {
		return err
	}
	if res.Outcome != ops.OutcomeDelivered {
		return proto.NewError(proto.CodeInternal, "outcome "+string(res.Outcome)+": "+res.Reason)
	}
	return nil
}

// e5Grant gives the session "agent" of a a Message grant on the session
// "work" of b (both Workers of owner).
func e5Grant(t *testing.T, ph *shareHub, a, b *e5Peer, owner string) {
	t.Helper()
	e5GrantLevel(t, ph, a, b, owner, e5Message)
}

// The grant levels of e5GrantLevel.
const (
	e5Message = 2
	e5Control = 3
)

// e5GrantLevel is e5Grant at the level level.
func e5GrantLevel(t *testing.T, ph *shareHub, a, b *e5Peer, owner string, level int) {
	t.Helper()
	if _, err := ph.st.PutSessionGrant(context.Background(), store.SessionGrantRow{SourceWorkerID: a.wid, SourceSession: "agent",
		TargetWorkerID: b.wid, TargetSession: "work", Level: level, Authority: store.GrantAuthorityOwner, GrantedBy: owner,
		SourceOwnerID: owner, TargetOwnerID: owner, UpdatedAt: store.UnixMS(time.Now())}, 0, store.GrantWrite{ActorID: owner}); err != nil {
		t.Fatal(err)
	}
}

// e5Unsigned plays a Hub that relays a send_text of the session "agent" of
// from to the session "work" of to without the caller's proof, and returns
// the type of the answer and, for an error, its code.
func e5Unsigned(t *testing.T, ph *shareHub, from, to *e5Peer, text string) (string, proto.Code) {
	t.Helper()
	return opAsk(t, ph.wsv, to.wid, map[string]any{"type": proto.TypeOpRequest, "op": ops.OpSendText, "actions": []ops.Action{ops.ActionMessage},
		"origin": sessionOrigin(t, from.wid, from.key, from.owner, "agent"),
		"args": map[string]any{"request_id": ops.NewUUIDv7(), "target": map[string]any{"worker_id": to.wid, "session_name": "work"},
			"text": text, "submit": true, "agent_only": true}})
}

// sessionOrigin is the origin of a call of the session session of the Worker
// workerID, whose key is key and whose owner is owner.
func sessionOrigin(t *testing.T, workerID string, key *identity.Key, owner, session string) proto.Origin {
	t.Helper()
	fp, err := identity.FingerprintOf(key.Public())
	if err != nil {
		t.Fatal(err)
	}
	return proto.Origin{Kind: proto.OriginWorker, SourceWorkerID: workerID, SourceWorkerFP: fp.String(), SourceWorkerOwnerID: owner,
		SourceSession: session, SourceProof: proto.OriginProofClaimed}
}

// opAsk writes the op.request rq on an op stream of the Hub to the Worker
// workerID and returns the type of the answer and, for an error, its code.
func opAsk(t *testing.T, svc *workers.Service, workerID string, rq map[string]any) (string, proto.Code) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	st, err := svc.Registry().OpenOp(ctx, workerID, rq["op"].(string))
	if err != nil {
		t.Fatalf("open an op stream: %v", err)
	}
	defer func() { _ = st.Close() }()
	if err := st.WriteFrame(rq); err != nil {
		t.Fatal(err)
	}
	_ = st.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		body, err := st.ReadFrame()
		if err != nil {
			t.Fatalf("reading the answer: %v", err)
		}
		typ, _ := proto.FrameType(body)
		switch typ {
		case proto.TypeOpProgress:
			continue
		case proto.TypeError:
			var e proto.ErrorFrame
			if err := json.Unmarshal(body, &e); err != nil {
				t.Fatal(err)
			}
			return typ, e.Code
		}
		return typ, ""
	}
}

// e4Hub plays a Hub of E4 (also one rolled back from E5 to E4) on an address,
// with the identity of the e2e Hub h: the real handshake, a welcome in map
// enforcement without call_sign_v1, the signed map of the Worker (it may read
// and message on itself), and a call loop that records the call frames and
// answers each with a delivered write.
type e4Hub struct {
	srv  *httptest.Server
	once sync.Once

	mu     sync.Mutex
	frames []json.RawMessage
	sess   *transport.Session
}

func startE4Hub(t *testing.T, h *connHub, snap hubid.Snapshot, addr, workerID string) *e4Hub {
	t.Helper()
	e := &e4Hub{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+transport.ConnectPath, func(rw http.ResponseWriter, r *http.Request) {
		conn, err := transport.Accept(rw, r)
		if err != nil {
			return
		}
		res, err := transport.HubHandshake(conn, transport.HubConfig{Key: snap.OpKey, Cert: snap.Cert, Timeout: 10 * time.Second})
		if err != nil {
			return
		}
		defer func() { _ = res.Channel.Close() }()
		if err := proto.WriteFrame(res.Channel, proto.StreamFrameLimit, workers.Welcome{
			Type: proto.TypeWelcome, WorkerID: workerID, Name: res.Worker.Name, Owner: "alice", OwnerID: "owner-1",
			Kind: store.WorkerKindPrivate, Enforcement: proto.EnforcementMap, Range: proto.SupportedRange(proto.Current),
		}); err != nil {
			return
		}
		sess, err := transport.NewSession(res.Channel, transport.RoleHub, transport.SessionOptions{})
		if err != nil {
			return
		}
		defer func() { _ = sess.Close() }()
		if err := e.sendMap(sess, snap.OpKey, snap.Cert.Serial, workerID); err != nil {
			return
		}
		e.mu.Lock()
		e.sess = sess
		e.mu.Unlock()
		for {
			st, err := sess.Accept(r.Context())
			if err != nil {
				return
			}
			if st.Kind() != transport.KindCall {
				continue
			}
			go e.serveCall(st)
		}
	})
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	e.srv = httptest.NewUnstartedServer(mux)
	_ = e.srv.Listener.Close()
	e.srv.Listener = l
	e.srv.TLS = &tls.Config{Certificates: []tls.Certificate{h.cert}, MinVersion: tls.VersionTLS13}
	e.srv.StartTLS()
	t.Cleanup(e.stop)
	return e
}

// sendMap sends the Worker its signed map on an op stream and reads its
// acknowledgement.
func (e *e4Hub) sendMap(sess *transport.Session, op *identity.Key, serial uint64, workerID string) error {
	f, err := policymap.Seal(op, serial, policymap.Map{Serial: 1, WorkerID: workerID, IssuedAt: time.Now().UnixMilli(),
		Self: policymap.Self{WorkerActions: []ops.Action{ops.ActionMessage, ops.ActionRead}}})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := sess.OpenOp(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	if err := st.WriteFrame(f); err != nil {
		return err
	}
	_ = st.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, err = st.ReadFrame()
	return err
}

// serveCall records the op.request of a call stream and answers it with a
// delivered write.
func (e *e4Hub) serveCall(st *transport.Stream) {
	defer func() { _ = st.Close() }()
	_ = st.SetReadDeadline(time.Now().Add(10 * time.Second))
	body, err := st.ReadFrame()
	if err != nil {
		return
	}
	e.mu.Lock()
	e.frames = append(e.frames, body)
	e.mu.Unlock()
	_ = st.WriteFrame(map[string]any{"type": proto.TypeOpResult, "result": ops.WriteResult{Outcome: ops.OutcomeDelivered}})
}

func (e *e4Hub) calls() []json.RawMessage {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.frames)
}

// selfCall sends the Worker a call of its own session "agent" to itself
// (origin), as the Hub of E4 relays it: without a proof.
func (e *e4Hub) selfCall(t *testing.T, origin proto.Origin) (string, proto.Code) {
	t.Helper()
	e.mu.Lock()
	sess := e.sess
	e.mu.Unlock()
	if sess == nil {
		t.Fatal("the Hub of E4 has no connection")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	st, err := sess.OpenOp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if err := st.WriteFrame(map[string]any{"type": proto.TypeOpRequest, "op": ops.OpSessionsList, "actions": []ops.Action{ops.ActionRead},
		"origin": origin}); err != nil {
		t.Fatal(err)
	}
	_ = st.SetReadDeadline(time.Now().Add(10 * time.Second))
	body, err := st.ReadFrame()
	if err != nil {
		t.Fatal(err)
	}
	typ, _ := proto.FrameType(body)
	if typ != proto.TypeError {
		return typ, ""
	}
	var f proto.ErrorFrame
	if err := json.Unmarshal(body, &f); err != nil {
		t.Fatal(err)
	}
	return typ, f.Code
}

// stop ends the Worker's connection (the server does not track it once it
// is taken over by the handshake) and the server.
func (e *e4Hub) stop() {
	e.once.Do(func() {
		e.mu.Lock()
		sess := e.sess
		e.mu.Unlock()
		if sess != nil {
			_ = sess.Close()
		}
		e.srv.CloseClientConnections()
		e.srv.Close()
	})
}
