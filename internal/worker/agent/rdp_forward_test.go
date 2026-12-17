package agent

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/localapi"
)

func TestDesktopForwardUsesWorkerIdentityAndPreservesImage(t *testing.T) {
	e := newEnv(t)
	attached := e.host.addSession("local-session", "claude")
	image := strings.Repeat("Z", ops.RDPMaxImageBytes*4/3)
	h := startCallHub(t, func(st *transport.Stream, _ map[string]json.RawMessage) {
		reply(st, map[string]any{"type": proto.TypeOpResult, "result": ops.RDPObserveResult{Image: image}})
	})
	var keyReads atomic.Int64
	cc := NewCallClient(CallConfig{Key: func() (string, error) {
		keyReads.Add(1)
		return "synthetic-default-key", nil
	}})
	t.Cleanup(h.link(cc))
	l := localExecutor{ex: e.ex, log: discardLogger(), calls: func() PipeCaller { return cc }}

	args := ops.RDPObserveArgs{DesktopID: ops.NewUUIDv7(), WaitMS: 10000}
	payload := mustJSON(t, args)
	op := localapi.QualifiedOp(ops.OpRDPObserve, ops.LocalRequiredFeatures(ops.OpRDPObserve, payload))
	if op != "rdp_observe+rdp.forward.v1" {
		t.Fatalf("local operation = %q", op)
	}
	rq := localapiRequest(op, payload)
	rq.Pane = attached.ID
	rq.ClientRule = ops.NewUUIDv7()
	ctx := WithSourceSession(context.Background(), "another-session")
	got, err := l.Execute(ctx, rq, func(json.RawMessage) {})
	var result ops.RDPObserveResult
	if err != nil || json.Unmarshal(got, &result) != nil || result.Image != image {
		t.Fatal("local observation did not preserve the maximum image payload")
	}
	fwd := h.requestAt(0)
	if string(fwd["op"]) != `"rdp_observe"` || !json.Valid(fwd["args"]) {
		t.Fatal("the local feature suffix was not stripped before forwarding")
	}
	var forwarded ops.RDPObserveArgs
	if err := json.Unmarshal(fwd["args"], &forwarded); err != nil || forwarded != args {
		t.Fatal("forwarded observation arguments were changed")
	}
	for _, field := range []string{"api_key", "source_session", "caller", "client_rule"} {
		if len(fwd[field]) != 0 {
			t.Errorf("desktop call carried %s", field)
		}
	}
	if keyReads.Load() != 0 {
		t.Fatal("desktop call read the Worker's default key")
	}
}

func TestDesktopForwardRejectsManagementAndCannotFallBack(t *testing.T) {
	e := newEnv(t)
	l := localExecutor{ex: e.ex, log: discardLogger()}
	ctx := context.Background()
	publish := func(json.RawMessage) {}
	if _, err := l.Execute(ctx, localapiRequest(ops.OpRDPList, nil), publish); proto.CodeOf(err) != proto.CodeWorkerOffline {
		t.Fatalf("offline desktop list returned %v", err)
	}

	h := startCallHub(t, func(st *transport.Stream, _ map[string]json.RawMessage) {
		reply(st, proto.NewError(proto.CodeUnsupportedOp, "desktop operations are unavailable on this Hub").Frame())
	})
	cc := NewCallClient(CallConfig{})
	t.Cleanup(h.link(cc))
	l.calls = func() PipeCaller { return cc }

	manage := localapiRequest(ops.OpRDPManage, mustJSON(t, ops.RDPManageArgs{Action: "disconnect", DesktopID: ops.NewUUIDv7()}))
	if _, err := l.Execute(ctx, manage, publish); proto.CodeOf(err) != proto.CodeUnsupportedOp {
		t.Fatalf("local management returned %v", err)
	}
	args := mustJSON(t, ops.RDPInputArgs{DesktopID: ops.NewUUIDv7(), Layout: 1, Kind: "key", Key: "KeyA"})
	input := localapiRequest(ops.OpRDPInput, args)
	input.Actions = []ops.Action{ops.ActionRead}
	if _, err := l.Execute(ctx, input, publish); proto.CodeOf(err) != proto.CodeForbidden {
		t.Fatalf("local desktop write as read-only caller returned %v", err)
	}
	if _, err := l.Execute(ctx, localapiRequest(ops.OpRDPList+"+rdp.forward.future", nil), publish); proto.CodeOf(err) != proto.CodeUnsupportedOp {
		t.Fatalf("unknown local capability returned %v", err)
	}
	op := localapi.QualifiedOp(ops.OpRDPList, ops.LocalRequiredFeatures(ops.OpRDPList, nil))
	if _, err := l.Execute(ctx, localapiRequest(op, nil), publish); proto.CodeOf(err) != proto.CodeUnsupportedOp {
		t.Fatalf("older Hub returned %v", err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.requests) != 1 || string(h.requests[0]["op"]) != `"rdp_list"` || len(e.host.pastes()) != 0 {
		t.Fatal("a refused or offline operation took another path")
	}
}

func TestDesktopForwardCancelledWriteKeepsUncertainOutcome(t *testing.T) {
	e := newEnv(t)
	started := make(chan struct{})
	done := make(chan struct{})
	h := startCallHub(t, func(st *transport.Stream, _ map[string]json.RawMessage) {
		defer close(done)
		close(started)
		_, _ = st.ReadFrame()
	})
	cc := NewCallClient(CallConfig{})
	t.Cleanup(h.link(cc))
	l := localExecutor{ex: e.ex, log: discardLogger(), calls: func() PipeCaller { return cc }}
	args := ops.RDPClipboardSetArgs{
		WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()},
		DesktopID: ops.NewUUIDv7(), Text: "synthetic value",
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type response struct {
		raw json.RawMessage
		err error
	}
	answered := make(chan response, 1)
	raw := mustJSON(t, args)
	go func() {
		result, err := l.Execute(ctx, localapiRequest(ops.OpRDPClipboardSet, raw), func(json.RawMessage) {})
		answered <- response{result, err}
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("desktop write did not reach the Hub")
	}
	cancel()
	select {
	case reply := <-answered:
		var result ops.WriteResult
		if reply.err != nil || json.Unmarshal(reply.raw, &result) != nil || result.Outcome != ops.OutcomeUnknown {
			t.Fatal("cancelled desktop write did not preserve uncertainty")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("desktop write did not cancel")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled desktop write left the call stream open")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.requests) != 1 {
		t.Fatal("cancelled desktop write was sent again")
	}
}
