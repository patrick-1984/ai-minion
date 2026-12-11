package workers

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"sync"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// fakeGrants holds session grants in memory.
type fakeGrants struct {
	mu sync.Mutex
	// direct are the session grants by (source worker, source session).
	direct map[[2]string][]store.SessionGrantRow
	// directErr, when set, fails every read of the direct grants.
	directErr error
}

func (g *fakeGrants) failDirect(err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.directErr = err
}

func (g *fakeGrants) SessionGrantsFor(_ context.Context, workerID, session string) ([]store.SessionGrantRow, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.directErr != nil {
		return nil, g.directErr
	}
	return append([]store.SessionGrantRow(nil), g.direct[[2]string{workerID, session}]...), nil
}

// setDirect replaces the direct grants of a source session.
func (g *fakeGrants) setDirect(workerID, session string, rows ...store.SessionGrantRow) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.direct == nil {
		g.direct = map[[2]string][]store.SessionGrantRow{}
	}
	g.direct[[2]string{workerID, session}] = rows
}

// scRig is a call server with the session ops on a real Router.
type scRig struct {
	*rig
	cs     *CallServer
	grants *fakeGrants
	audit  *memAudit
}

func newSCRig(t *testing.T) *scRig {
	t.Helper()
	r := newRig(t, nil)
	g := &fakeGrants{}
	au := &memAudit{}
	cs := NewCallServer(CallServerConfig{
		Keys: newFakeKeys(), Resolver: r.rt, Owners: r.dir, Auditor: au, Grants: g,
		Logger: slog.New(slog.DiscardHandler),
	})
	if err := RegisterSessionControlCalls(cs, r.rt); err != nil {
		t.Fatal(err)
	}
	return &scRig{rig: r, cs: cs, grants: g, audit: au}
}

// call serves one call stream of workerID; the Worker answers with answer.
func (r *scRig) call(t *testing.T, workerID string, req map[string]any, answer any) (frames []json.RawMessage, sent *fakeStream) {
	t.Helper()
	sent = newFakeStream(resultFrame(t, answer))
	r.script(sent)
	st := newCallStream(t, req)
	r.cs.Serve(context.Background(), workerID, st)
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]json.RawMessage(nil), st.written...), sent
}

func scRequest(op string, args any, key, source string) map[string]any {
	return withCallerProof(scRequestUnsigned(op, args, key, source))
}

// scRequestUnsigned is scRequest without a caller proof.
func scRequestUnsigned(op string, args any, key, source string) map[string]any {
	m := unsignedRequest(op, args, key)
	if source != "" {
		m["source_session"] = source
	}
	return m
}

func resultOf(t *testing.T, frames []json.RawMessage, into any) {
	t.Helper()
	typ, body := lastFrame(t, frames)
	if typ != proto.TypeOpResult {
		t.Fatalf("answer = %s, want a result", body)
	}
	var f struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(body, &f); err != nil || json.Unmarshal(f.Result, into) != nil {
		t.Fatalf("answer = %s", body)
	}
}

var (
	gAlicePi2 = ops.KeyResource{Kind: ops.KeyResourceWorker, WorkerID: wAlicePi2.ID}
	gBobBuild = ops.KeyResource{Kind: ops.KeyResourceSession, WorkerID: wBobPi1.ID, SessionName: "build"}
)

func scArgs(op string, target any) map[string]any {
	switch op {
	case ops.OpSessionsList:
		if tg, ok := target.(ops.Target); ok {
			return map[string]any{"worker_id": tg.WorkerID}
		}
		return map[string]any{}
	case ops.OpWorkersList:
		return map[string]any{}
	case ops.OpSendText:
		return map[string]any{"request_id": ops.NewUUIDv7(), "target": target, "text": "hi"}
	case ops.OpSendKeys:
		return map[string]any{"request_id": ops.NewUUIDv7(), "target": target, "keys": []string{"Enter"}}
	case ops.OpSetTask:
		return map[string]any{"request_id": ops.NewUUIDv7(), "target": target, "task": "t"}
	case ops.OpAnswer:
		return map[string]any{"request_id": ops.NewUUIDv7(), "target": target, "choice": "1"}
	case ops.OpSessionKeepSet:
		return map[string]any{"request_id": ops.NewUUIDv7(), "target": target, "keep": true}
	}
	return map[string]any{"target": target}
}

// grantTargets gives the session one Control grant by name per target (a
// Worker or one session), decided by root, an administrator: what a master
// session's reach was before v0.34.1.
func (g *fakeGrants) grantTargets(workerID, session string, targets ...ops.KeyResource) {
	owner := func(id string) string {
		for _, w := range []WorkerRecord{wAlicePi1, wAlicePi2, wBobPi1, wBobBox, wRootLab} {
			if w.ID == id {
				return w.OwnerID
			}
		}
		return ""
	}
	var rows []store.SessionGrantRow
	for i, t := range targets {
		row := store.SessionGrantRow{ID: "g-" + session + "-" + strconv.Itoa(i), SourceScope: store.GrantSourceSession,
			SourceWorkerID: workerID, SourceSession: session, TargetWorkerID: t.WorkerID, Level: authz.LevelControl,
			Authority: store.GrantAuthorityAdmin, GrantedBy: idRoot, SourceOwnerID: owner(workerID), TargetOwnerID: owner(t.WorkerID), Revision: 1}
		if t.Kind == ops.KeyResourceSession {
			row.TargetSession = t.SessionName
		}
		rows = append(rows, row)
	}
	g.setDirect(workerID, session, rows...)
}
