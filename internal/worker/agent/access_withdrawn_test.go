package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// A new access map decides the running requests of the Hub again (epic E4,
// change map item A18; design 3.6): a read and a stream the map no longer
// allows are cancelled and end with forbidden, reason access_withdrawn; a
// write is refused at its second policy check and finishes once past it; a
// request whose entry stays in the map runs on.

// startOp opens an op stream on connection i, sends rq and returns the frames
// the Worker writes on it. The channel is closed when the stream ends.
func (r *mapRig) startOp(i int, rq any) <-chan json.RawMessage {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := r.hubs[i].hubSess.OpenOp(ctx)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(st.Reset)
	_ = st.SetDeadline(time.Now().Add(30 * time.Second))
	if err := st.WriteFrame(rq); err != nil {
		r.t.Fatal(err)
	}
	out := make(chan json.RawMessage, 16)
	go func() {
		defer close(out)
		for {
			body, err := st.ReadFrame()
			if err != nil {
				return
			}
			out <- body
		}
	}()
	return out
}

// streamFrames waits for the end of a stream of startOp and returns its
// frames.
func streamFrames(t *testing.T, ch <-chan json.RawMessage) []json.RawMessage {
	t.Helper()
	var out []json.RawMessage
	deadline := time.After(30 * time.Second)
	for {
		select {
		case f, ok := <-ch:
			if !ok {
				if len(out) == 0 {
					t.Fatal("the stream ended without a frame")
				}
				return out
			}
			out = append(out, f)
		case <-deadline:
			t.Fatalf("the stream did not end; frames so far: %s", out)
		}
	}
}

// wantWithdrawn asserts that frame is the end of a withdrawn request:
// forbidden with the reason access_withdrawn.
func wantWithdrawn(t *testing.T, frame json.RawMessage) {
	t.Helper()
	var e proto.ErrorFrame
	if err := json.Unmarshal(frame, &e); err != nil || e.Type != proto.TypeError || e.Code != proto.CodeForbidden {
		t.Fatalf("final frame %s, want forbidden", frame)
	}
	var d map[string]string
	if err := json.Unmarshal(e.Details, &d); err != nil || d[ErrorDetailReason] != proto.CodeAccessWithdrawn.String() {
		t.Fatalf("details %s, want the reason access_withdrawn", e.Details)
	}
}

// setRun sets the script of the rig's executor.
func (r *mapRig) setRun(run func(ctx context.Context, rq Request) (json.RawMessage, error)) {
	r.ex.mu.Lock()
	defer r.ex.mu.Unlock()
	r.ex.run = run
}

// onceSignal returns a channel and a function that closes it once.
func onceSignal() (chan struct{}, func()) {
	ch := make(chan struct{})
	var once sync.Once
	return ch, func() { once.Do(func() { close(ch) }) }
}

func awaitSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(30 * time.Second):
		t.Fatalf("%s did not happen", what)
	}
}

// writeEnv is an executor with an agent session "work" and a request lock wait
// that outlasts the steps of a test.
func writeEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t, func(c *Config) { c.LockWait = 30 * time.Second })
	ref := e.host.addSession("work", "claude")
	e.host.setScreen(ref, "prompt")
	e.cls.set("claude", "agent:claude", ops.PaneStateStable)
	return e
}

// lockRefs returns the holders and waiters of the lock named key.
func lockRefs(l *Locks, key string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.m[key]; e != nil {
		return e.refs
	}
	return 0
}

func TestAccessWithdrawn(t *testing.T) {
	read := []ops.Action{ops.ActionRead}
	all := []ops.Action{ops.ActionMessage, ops.ActionOperate, ops.ActionRead}

	t.Run("a running read ends", func(t *testing.T) {
		r := newMapRig(t, 1, mapEnforcement)
		started, start := onceSignal()
		cancelled, cancelSeen := onceSignal()
		r.setRun(func(ctx context.Context, _ Request) (json.RawMessage, error) {
			start()
			<-ctx.Done()
			cancelSeen()
			return nil, ctx.Err()
		})
		r.sendMap(0, mapOf(5, reader()))
		frames := r.startOp(0, opRequest(ops.OpSessionsList, read, nil))
		awaitSignal(t, started, "the read")
		if got := r.sendMap(0, mapOf(6)); got != 6 {
			t.Fatalf("acknowledged %d, want 6", got)
		}
		got := streamFrames(t, frames)
		wantWithdrawn(t, got[len(got)-1])
		awaitSignal(t, cancelled, "the cancellation of the read")
		if typ, code := r.request(0); typ != proto.TypeError || code != proto.CodeForbidden {
			t.Fatalf("a new request after the withdrawal = %s %s, want forbidden", typ, code)
		}
	})

	t.Run("a running stream ends and sends nothing more", func(t *testing.T) {
		r := newMapRig(t, 1, mapEnforcement)
		started, start := onceSignal()
		r.setRun(func(ctx context.Context, _ Request) (json.RawMessage, error) {
			_ = EmitProgress(ctx, map[string]string{"line": "before"})
			start()
			<-ctx.Done()
			// A handler that reports once more before it notices the end.
			_ = EmitProgress(ctx, map[string]string{"line": "after"})
			return nil, ctx.Err()
		})
		r.sendMap(0, mapOf(5, reader()))
		frames := r.startOp(0, opRequest(ops.OpSessionsList, read, nil))
		awaitSignal(t, started, "the stream")
		r.sendMap(0, mapOf(6))
		got := streamFrames(t, frames)
		if typ, _ := proto.FrameType(got[0]); typ != proto.TypeOpProgress || !bytes.Contains(got[0], []byte("before")) {
			t.Fatalf("first frame %s, want the progress before the withdrawal", got[0])
		}
		for _, f := range got {
			if bytes.Contains(f, []byte("after")) {
				t.Fatalf("a progress frame after the withdrawal reached the Hub: %s", f)
			}
		}
		wantWithdrawn(t, got[len(got)-1])
	})

	t.Run("a write before its second policy check is refused", func(t *testing.T) {
		e := writeEnv(t)
		r := newMapRig(t, 1, mapEnforcement, func(c *OpServerConfig) { c.Executor, c.Policy = e.ex, e.policy })
		r.sendMap(0, mapOf(5, reader(all...)))
		args := sendText("work", "hi", false)
		key := requestKey(args.RequestID)
		unlock, err := e.ex.locks.Lock(context.Background(), key, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		frames := r.startOp(0, opRequest(ops.OpSendText, all, args))
		// The write passed the map and its first policy check and waits for
		// the lock of its request id.
		eventually(t, func() bool { return lockRefs(e.ex.locks, key) == 2 })
		r.sendMap(0, mapOf(6, reader()))
		unlock()
		got := streamFrames(t, frames)
		wantWithdrawn(t, got[len(got)-1])
		if n := len(e.host.pastes()); n != 0 {
			t.Fatalf("the refused write pasted %d times", n)
		}
		if _, hit, err := e.st.GetResult(context.Background(), args.RequestID); err != nil || hit {
			t.Fatalf("the request id of the refused write was reserved: hit %v, err %v", hit, err)
		}
	})

	t.Run("a write past its second policy check finishes", func(t *testing.T) {
		e := writeEnv(t)
		pasting, paste := onceSignal()
		release, letGo := onceSignal()
		t.Cleanup(letGo)
		e.host.onPaste = func() { paste(); <-release }
		r := newMapRig(t, 1, mapEnforcement, func(c *OpServerConfig) { c.Executor, c.Policy = e.ex, e.policy })
		r.sendMap(0, mapOf(5, reader(all...)))
		frames := r.startOp(0, opRequest(ops.OpSendText, all, sendText("work", "hi", false)))
		awaitSignal(t, pasting, "the paste")
		r.sendMap(0, mapOf(6, reader()))
		letGo()
		got := streamFrames(t, frames)
		last := got[len(got)-1]
		if typ, _ := proto.FrameType(last); typ != proto.TypeOpResult {
			t.Fatalf("final frame %s, want the write result", last)
		}
		if res := writeOutcome(t, last); res.Outcome != ops.OutcomeDelivered {
			t.Fatalf("write result %+v, want delivered", res)
		}
	})

	t.Run("a file pull being prepared ends", func(t *testing.T) {
		// file_pull changes state by its API classification, but its
		// preparation only reads: it is decided again as a running read.
		fileRead := []ops.Action{ops.ActionFileRead}
		r := newMapRig(t, 1, mapEnforcement)
		started, start := onceSignal()
		r.setRun(func(ctx context.Context, _ Request) (json.RawMessage, error) {
			start()
			<-ctx.Done()
			return json.RawMessage(`{"stage":"admitted","transfer_id":"x","target_root":"/srv"}`), nil
		})
		r.sendMap(0, mapOf(5, reader(ops.ActionRead, ops.ActionFileRead)))
		frames := r.startOp(0, opRequest(ops.OpFilePull, fileRead,
			map[string]any{"target": map[string]any{"session_name": "work"}, "path": "a.txt"}))
		awaitSignal(t, started, "the preparation")
		r.sendMap(0, mapOf(6, reader()))
		got := streamFrames(t, frames)
		if len(got) != 1 {
			t.Fatalf("frames %s, want only the withdrawal", got)
		}
		wantWithdrawn(t, got[0])
	})

	t.Run("a queued write on a closed transport is refused", func(t *testing.T) {
		// The transport ended while the context of the link is still live
		// (the teardown has not cancelled it yet): the write's second check
		// refuses it.
		lm := &linkMap{}
		m := mapOf(5, reader(all...))
		lm.cur.Store(&m)
		done := make(chan struct{})
		c := &mapCall{maps: lm, link: context.Background(), done: done,
			rq: policymap.Request{Op: ops.OpSendText, Origin: proto.Origin{Kind: proto.OriginUser, UserID: "user-1"},
				Session: "work", Actions: all}}
		ctx := context.WithValue(context.Background(), mapCallKey{}, c)
		if err := decideWriteAgain(ctx); err != nil {
			t.Fatalf("live transport: %v", err)
		}
		close(done)
		if err := decideWriteAgain(ctx); err == nil || !c.withdrawn.Load() {
			t.Fatalf("closed transport: %v, want access withdrawn", err)
		}
	})

	t.Run("a queued write whose actions shrank is refused", func(t *testing.T) {
		// pipe_send needs message; the first decision also gave operate,
		// which the executor checks the pane with. A map that keeps message
		// but drops operate refuses the write at its second check.
		lm := &linkMap{}
		m := mapOf(5, reader(all...))
		lm.cur.Store(&m)
		rq := policymap.Request{Op: ops.OpPipeSend, Origin: proto.Origin{Kind: proto.OriginUser, UserID: "user-1"},
			Session: "work", Actions: all}
		d, err := policymap.Evaluate(&m, rq)
		if err != nil {
			t.Fatal(err)
		}
		c := &mapCall{maps: lm, link: context.Background(), rq: rq, actions: d.Actions}
		ctx := context.WithValue(context.Background(), mapCallKey{}, c)
		if err := decideWriteAgain(ctx); err != nil {
			t.Fatalf("unchanged map: %v", err)
		}
		less := mapOf(6, reader(ops.ActionMessage, ops.ActionRead))
		lm.cur.Store(&less)
		if _, err := policymap.Evaluate(&less, rq); err != nil {
			t.Fatalf("the smaller map should still allow pipe_send: %v", err)
		}
		if err := decideWriteAgain(ctx); err == nil {
			t.Fatal("a write kept operate after the map withdrew it")
		}
	})

	t.Run("a withdrawn read releases what it prepared", func(t *testing.T) {
		r := newMapRig(t, 1, mapEnforcement)
		released := make(chan struct{})
		started, start := onceSignal()
		r.setRun(func(ctx context.Context, _ Request) (json.RawMessage, error) {
			mapCallOf(ctx).release = func() { close(released) }
			start()
			<-ctx.Done()
			return json.RawMessage(`{"stage":"admitted"}`), nil
		})
		r.sendMap(0, mapOf(5, reader(ops.ActionRead, ops.ActionFileRead)))
		frames := r.startOp(0, opRequest(ops.OpFilePull, []ops.Action{ops.ActionFileRead},
			map[string]any{"target": map[string]any{"session_name": "work"}, "path": "a.txt"}))
		awaitSignal(t, started, "the preparation")
		r.sendMap(0, mapOf(6, reader()))
		wantWithdrawn(t, streamFrames(t, frames)[0])
		awaitSignal(t, released, "the release of the preparation")
	})

	t.Run("a queued share change is refused", func(t *testing.T) {
		e := shareEnv(t, store.ShareSelection{Mode: store.ShareNone}, "a")
		lm := &linkMap{}
		m := mapOf(6, reader()) // the caller's operate was withdrawn
		lm.cur.Store(&m)
		c := &mapCall{maps: lm, link: context.Background(),
			rq: policymap.Request{Op: ops.OpShareSet, Origin: proto.Origin{Kind: proto.OriginUser, UserID: "user-1"}, Actions: operateActions}}
		ctx := context.WithValue(context.Background(), mapCallKey{}, c)
		_, err := e.ex.Execute(ctx, Request{Op: ops.OpShareSet, Actions: operateActions, Args: mustJSON(t, shareSetArgs("all"))})
		wantAPIError(t, err, "forbidden", "access_withdrawn")
		if got := e.saved(); got.Mode != store.ShareNone {
			t.Fatalf("the refused change was saved: %+v", got)
		}
	})

	t.Run("a read whose entry stays runs on", func(t *testing.T) {
		r := newMapRig(t, 1, mapEnforcement)
		started := make(chan string, 2)
		release, letGo := onceSignal()
		t.Cleanup(letGo)
		r.setRun(func(ctx context.Context, rq Request) (json.RawMessage, error) {
			started <- rq.Origin.KeyID
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return json.RawMessage(`{"sessions":[]}`), nil
			}
		})
		keys := func(ids ...string) policymap.User {
			u := reader()
			for _, id := range ids {
				u.Keys = append(u.Keys, policymap.Key{KeyID: id, Name: id, Actions: read})
			}
			return u
		}
		byKey := func(id string) map[string]any {
			rq := opRequest(ops.OpSessionsList, read, nil)
			rq["origin"] = proto.Origin{Kind: proto.OriginAPIKey, UserID: "user-1", KeyID: id}
			return rq
		}
		r.sendMap(0, mapOf(5, keys("key-a", "key-b")))
		revoked := r.startOp(0, byKey("key-a"))
		live := r.startOp(0, byKey("key-b"))
		for range 2 {
			select {
			case <-started:
			case <-time.After(30 * time.Second):
				t.Fatal("the reads did not start")
			}
		}
		// The key key-a is revoked; key-b of the same user stays.
		r.sendMap(0, mapOf(6, keys("key-b")))
		got := streamFrames(t, revoked)
		wantWithdrawn(t, got[len(got)-1])
		letGo()
		got = streamFrames(t, live)
		if typ, _ := proto.FrameType(got[len(got)-1]); typ != proto.TypeOpResult {
			t.Fatalf("the read of the live key ended with %s, want its result", got[len(got)-1])
		}
	})
}

// TestMinionFilesPushKeepsItsOwnFlag: a Minion files push over a wildcard
// Control grant with both file flags is decided on file_write alone, so its
// second check survives clearing Receive files (files_pull) and stops once
// Send files (files_push) is cleared.
func TestMinionFilesPushKeepsItsOwnFlag(t *testing.T) {
	peer := "w-peer"
	withFlags := func(serial uint64, flags ...ops.RuleFlag) *policymap.Map {
		m := mapOf(serial, reader())
		m.Peers = []policymap.Peer{{WorkerID: peer, Name: "caller", OwnerID: "user-1", Rules: []policymap.Rule{
			{SourceSession: "caller", Kind: policymap.KindDirect, Level: policymap.LevelControl, Flags: flags}}}}
		return &m
	}
	rq := policymap.Request{Op: ops.OpFilePush, WorkerScope: true,
		Origin: proto.Origin{Kind: proto.OriginWorker, SourceWorkerID: peer, SourceWorkerFP: "fp-peer",
			SourceWorkerOwnerID: "user-1", SourceSession: "caller", SourceProof: proto.OriginProofClaimed},
		Actions: []ops.Action{ops.ActionFileRead, ops.ActionFileWrite, ops.ActionMessage, ops.ActionOperate, ops.ActionRead}}
	lm := &linkMap{}
	lm.cur.Store(withFlags(5, ops.FlagFilesPull, ops.FlagFilesPush))
	d, err := policymap.Evaluate(lm.cur.Load(), rq)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.Actions, []ops.Action{ops.ActionFileWrite}) {
		t.Fatalf("first decision = %v, want only file_write", d.Actions)
	}
	c := &mapCall{maps: lm, link: context.Background(), rq: rq, actions: d.Actions}
	ctx := context.WithValue(context.Background(), mapCallKey{}, c)
	lm.cur.Store(withFlags(6, ops.FlagFilesPush))
	if err := decideWriteAgain(ctx); err != nil {
		t.Fatalf("Receive files cleared: %v, want the push to keep running", err)
	}
	lm.cur.Store(withFlags(7, ops.FlagFilesPull))
	if err := decideWriteAgain(ctx); err == nil || !c.withdrawn.Load() {
		t.Fatalf("Send files cleared: %v, want access withdrawn", err)
	}
}

// TestAccessWithdrawnDoesNotWaitForTheHandler: the withdrawal of a running
// read is answered at once, even while its handler is stuck (in a system
// call) and does not see the cancellation (e4 followups 12, C21).
func TestAccessWithdrawnDoesNotWaitForTheHandler(t *testing.T) {
	r := newMapRig(t, 1, mapEnforcement)
	started, start := onceSignal()
	stuck, unstick := onceSignal()
	t.Cleanup(unstick)
	r.setRun(func(ctx context.Context, _ Request) (json.RawMessage, error) {
		start()
		<-stuck // ignores ctx
		return json.RawMessage(`{"leak":true}`), nil
	})
	r.sendMap(0, mapOf(5, reader()))
	frames := r.startOp(0, opRequest(ops.OpSessionsList, []ops.Action{ops.ActionRead}, nil))
	awaitSignal(t, started, "the read")
	r.sendMap(0, mapOf(6))
	select {
	case f, ok := <-frames:
		if !ok {
			t.Fatal("the stream ended without the withdrawal")
		}
		wantWithdrawn(t, f)
	case <-time.After(5 * time.Second):
		t.Fatal("the withdrawal waited for the stuck handler")
	}
	unstick()
	for f := range frames {
		t.Fatalf("a frame after the withdrawal: %s", f)
	}
}

// TestAccessWithdrawnCutsABlockedResultWrite: a read whose result is being
// written while the Hub does not take it, and that a new map withdraws, never
// delivers that result (v031 gate #4).
func TestAccessWithdrawnCutsABlockedResultWrite(t *testing.T) {
	r := newMapRig(t, 1, mapEnforcement)
	returned, ret := onceSignal()
	big := `{"data":"` + strings.Repeat("x", 700<<10) + `"}`
	r.setRun(func(ctx context.Context, _ Request) (json.RawMessage, error) {
		defer ret()
		return json.RawMessage(big), nil
	})
	r.sendMap(0, mapOf(5, reader()))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := r.hubs[0].hubSess.OpenOp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Reset)
	if err := st.WriteFrame(opRequest(ops.OpSessionsList, []ops.Action{ops.ActionRead}, nil)); err != nil {
		t.Fatal(err)
	}
	// The Hub reads nothing: the result (larger than the stream window)
	// blocks in its write.
	awaitSignal(t, returned, "the handler's return")
	time.Sleep(100 * time.Millisecond)
	if got := r.sendMap(0, mapOf(6)); got != 6 {
		t.Fatalf("acknowledged %d, want 6", got)
	}
	_ = st.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		body, err := st.ReadFrame()
		if err != nil {
			return // cut: nothing of the result was delivered
		}
		if typ, _ := proto.FrameType(body); typ == proto.TypeOpResult {
			t.Fatal("the result of a withdrawn read reached the Hub")
		}
	}
}

// TestWithdrawnOutputRefusesTheResult: once the read is withdrawn, a result
// that reaches the output (the handler passed its own check just before the
// new map) is not written: the withdrawal is the final frame, and progress is
// dropped (v0.33.1 gate, delivery race).
func TestWithdrawnOutputRefusesTheResult(t *testing.T) {
	var withdrawn atomic.Bool
	st := &fakeOpStream{}
	out := &opOutput{st: st, timeout: time.Second, sent: make(chan struct{}),
		withdrawn: withdrawn.Load, withdrawnFrame: newOpServer(t, &fakeExec{}).errorOf(Request{}, nil, errAccessWithdrawn()).Frame()}
	out.progress(json.RawMessage(`{"n":1}`))
	withdrawn.Store(true)
	out.progress(json.RawMessage(`{"n":2}`))
	out.result(json.RawMessage(`{"leak":true}`))
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.frames) != 2 || bytes.Contains(st.frames[1], []byte("leak")) || bytes.Contains(st.frames[1], []byte(`"n":2`)) {
		t.Fatalf("frames %s, want the progress before the withdrawal, then the withdrawal", st.frames)
	}
	wantWithdrawn(t, st.frames[1])
}

// TestWithdrawalWhileTheReadStarts: a map that withdraws a read while it is
// being registered ends it cleanly; run with -race (v0.33.1 gate: the
// withdrawal callback was published before the output watcher was set).
func TestWithdrawalWhileTheReadStarts(t *testing.T) {
	r := newMapRig(t, 1, mapEnforcement)
	r.setRun(func(ctx context.Context, _ Request) (json.RawMessage, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	serial := uint64(5)
	for i := 0; i < 20; i++ {
		r.sendMap(0, mapOf(serial, reader()))
		frames := r.startOp(0, opRequest(ops.OpSessionsList, []ops.Action{ops.ActionRead}, nil))
		r.sendMap(0, mapOf(serial+1))
		serial += 2
		got := streamFrames(t, frames)
		// On a slow runner the withdrawing map can arrive before the request is decided: then the
		// new map refuses it as forbidden at once, which ends the read cleanly too.
		var e proto.ErrorFrame
		if err := json.Unmarshal(got[len(got)-1], &e); err != nil || e.Type != proto.TypeError || e.Code != proto.CodeForbidden {
			t.Fatalf("final frame %s, want forbidden", got[len(got)-1])
		}
	}
}
