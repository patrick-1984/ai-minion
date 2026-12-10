package workers

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// fakePipeGrants is a GrantStore of a Hub on the one access model: the pipe
// grants by source session.
type fakePipeGrants struct {
	fakeGrants
	pmu       sync.Mutex
	converted bool
	pipe      map[[2]string][]store.SessionGrantRow
	pipeErr   error
}

func (g *fakePipeGrants) AccessConverted() bool {
	g.pmu.Lock()
	defer g.pmu.Unlock()
	return g.converted
}

func (g *fakePipeGrants) PipeGrantsFor(_ context.Context, workerID, session string) ([]store.SessionGrantRow, error) {
	g.pmu.Lock()
	defer g.pmu.Unlock()
	if g.pipeErr != nil {
		return nil, g.pipeErr
	}
	return append([]store.SessionGrantRow(nil), g.pipe[[2]string{workerID, session}]...), nil
}

func (g *fakePipeGrants) setPipe(workerID, session string, rows ...store.SessionGrantRow) {
	g.pmu.Lock()
	defer g.pmu.Unlock()
	if g.pipe == nil {
		g.pipe = map[[2]string][]store.SessionGrantRow{}
	}
	g.pipe[[2]string{workerID, session}] = rows
}

// pipeGrant is a pipe grant of alice's pi-1 "agent" to pi-2 "build".
func pipeGrant() store.SessionGrantRow {
	g := aliceGrant(authz.LevelControl)
	g.Pipe = true
	return g
}

func newPipeGrantRig(t *testing.T) (*callRig, *fakePipeGrants) {
	t.Helper()
	g := &fakePipeGrants{converted: true}
	var r *callRig
	r = newCallRig(t, func(c *CallServerConfig) { c.Grants = g })
	r.cs.cfg.Authz = r.az
	return r, g
}

func pipeSendReq(tgt ops.Target, key, source string) map[string]any {
	return scRequest(ops.OpPipeSend, map[string]any{"request_id": ops.NewUUIDv7(), "target": tgt, "text": "hi"}, key, source)
}

// A pipe grant decides a pipe_send to the target it covers: the call runs on
// the session principal of the pipe grants (origin.grant, the target's
// pipe_accept_from is not asked), its audit row names the grant and the
// grant is counted as used.
func TestPipeGrantDecidesACoveredTarget(t *testing.T) {
	r, g := newPipeGrantRig(t)
	g.setPipe(wAlicePi1.ID, "agent", pipeGrant())
	r.rt.grantIDs = []string{"g-1"}
	frames := r.call(t, wAlicePi1.ID, pipeSendReq(grantedBuild, keyBoundPi1, "agent"))
	if typ, body := lastFrame(t, frames); typ != proto.TypeOpResult {
		t.Fatalf("covered send = %s", body)
	}
	req := r.rt.last()
	if req.Principal.Kind != authz.KindWorker || len(req.Principal.DirectGrants()) != 1 || req.admit == nil {
		t.Fatalf("routed principal = %+v (admit %v); want the pipe grant", req.Principal, req.admit != nil)
	}
	if !req.Principal.DirectGrants()[0].Pipe {
		t.Fatal("the routed grant has no pipe box")
	}
	var found bool
	for _, ev := range r.audit.all() {
		if ev.Action == ops.OpPipeSend && ev.GrantID == "g-1" && ev.Outcome == "success" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no audit row names the pipe grant: %+v", r.audit.all())
	}
	// The final admission reads the grants again: revoked since, refused.
	g.setPipe(wAlicePi1.ID, "agent")
	if _, err := req.admit(context.Background(), Online{}); proto.CodeOf(err) != proto.CodeForbidden {
		t.Fatalf("admission after the revoke: %v", err)
	}
}

// A pipe grant for one target changes nothing for another: that call is
// decided by the call key, or by the bare identity, as if the session held
// no pipe grant.
func TestPipeGrantDoesNotReachAnotherTarget(t *testing.T) {
	r, g := newPipeGrantRig(t)
	g.setPipe(wAlicePi1.ID, "agent", pipeGrant())
	other := ops.Target{WorkerID: wAlicePi2.ID, SessionName: "other"}
	// Without a key: the bare Worker identity holds nothing on pi-2.
	frames := r.call(t, wAlicePi1.ID, pipeSendReq(other, "", "agent"))
	if c := errCodeOf(t, frames); c != proto.CodeNotFound && c != proto.CodeForbidden {
		t.Fatalf("unrelated target without a key: %q", c)
	}
	// With the call key: the key decides (the target's pipe_accept_from then
	// applies at the Worker).
	before := r.rt.count()
	frames = r.call(t, wAlicePi1.ID, pipeSendReq(other, keyBoundPi1, "agent"))
	if typ, body := lastFrame(t, frames); typ != proto.TypeOpResult {
		t.Fatalf("unrelated target with a key = %s", body)
	}
	if r.rt.count() != before+1 || r.rt.last().Principal.Kind != authz.KindAPIKey || r.rt.last().admit != nil {
		t.Fatalf("routed = %+v", r.rt.last().Principal)
	}
}

// A grant that does not stand, or does not give the operation, decides
// nothing: expired, suspended, revoked, a level below what the operation
// needs. A failing lookup refuses the call.
func TestPipeGrantThatDoesNotStandChangesNothing(t *testing.T) {
	expired := pipeGrant()
	past := int64(1)
	expired.ExpiresAt = &past
	suspended := pipeGrant()
	suspended.SuspendedAt = &past
	view := pipeGrant()
	view.Level = authz.LevelView
	for name, rows := range map[string][]store.SessionGrantRow{
		"expired": {expired}, "suspended": {suspended}, "revoked": nil, "view": {view},
	} {
		t.Run(name, func(t *testing.T) {
			r, g := newPipeGrantRig(t)
			g.setPipe(wAlicePi1.ID, "agent", rows...)
			frames := r.call(t, wAlicePi1.ID, pipeSendReq(grantedBuild, "", "agent"))
			if c := errCodeOf(t, frames); c != proto.CodeNotFound && c != proto.CodeForbidden {
				t.Fatalf("without a key: %q", c)
			}
			frames = r.call(t, wAlicePi1.ID, pipeSendReq(grantedBuild, keyBoundPi1, "agent"))
			if typ, body := lastFrame(t, frames); typ != proto.TypeOpResult || r.rt.last().Principal.Kind != authz.KindAPIKey {
				t.Fatalf("with a key = %s by %+v", body, r.rt.last().Principal)
			}
		})
	}
	r, g := newPipeGrantRig(t)
	g.setPipe(wAlicePi1.ID, "agent", pipeGrant())
	g.pmu.Lock()
	g.pipeErr = errors.New("disk on fire")
	g.pmu.Unlock()
	if c := errCodeOf(t, r.call(t, wAlicePi1.ID, pipeSendReq(grantedBuild, keyBoundPi1, "agent"))); c != proto.CodeInternal {
		t.Fatalf("failing lookup: %q", c)
	}
}

// On a Hub that is not converted a pipe grant row decides nothing.
func TestPipeGrantNeedsAConvertedHub(t *testing.T) {
	r, g := newPipeGrantRig(t)
	g.setPipe(wAlicePi1.ID, "agent", pipeGrant())
	g.pmu.Lock()
	g.converted = false
	g.pmu.Unlock()
	frames := r.call(t, wAlicePi1.ID, pipeSendReq(grantedBuild, "", "agent"))
	if c := errCodeOf(t, frames); c != proto.CodeNotFound && c != proto.CodeForbidden {
		t.Fatalf("pipe grant on a Hub on the old rules: %q", c)
	}
}

// pipe_read and pipe_wait are answered by the Hub under the pipe grant for
// the covered target only; target_resolve resolves among what it reaches.
func TestPipeGrantReadWaitAndResolve(t *testing.T) {
	r, g := newPipeGrantRig(t)
	g.setPipe(wAlicePi1.ID, "agent", pipeGrant())
	read := scRequest(ops.OpPipeRead, map[string]any{"target": grantedBuild}, "", "agent")
	if typ, body := lastFrame(t, r.call(t, wAlicePi1.ID, read)); typ != proto.TypeOpResult {
		t.Fatalf("covered read = %s", body)
	}
	other := scRequest(ops.OpPipeRead, map[string]any{"target": ops.Target{WorkerID: wAlicePi2.ID, SessionName: "other"}}, "", "agent")
	if c := errCodeOf(t, r.call(t, wAlicePi1.ID, other)); c != proto.CodeNotFound && c != proto.CodeForbidden {
		t.Fatalf("uncovered read: %q", c)
	}
	// An uncovered wait is refused by the decision (not by the trust check).
	otherWait := scRequest(ops.OpPipeWait, map[string]any{"target": ops.Target{WorkerID: wAlicePi2.ID, SessionName: "other"}, "timeout_ms": 20}, "", "agent")
	if c := errCodeOf(t, r.call(t, wAlicePi1.ID, otherWait)); c != proto.CodeNotFound && c != proto.CodeForbidden {
		t.Fatalf("uncovered wait: %q", c)
	}
	if err := r.ts.PutTrust(context.Background(), idAlice, wAlicePi2.ID, "build", 1); err != nil {
		t.Fatal(err)
	}
	wait := scRequest(ops.OpPipeWait, map[string]any{"target": grantedBuild, "timeout_ms": 20}, "", "agent")
	done := make(chan string, 1)
	go func() {
		typ, body := lastFrame(t, r.call(t, wAlicePi1.ID, wait))
		done <- typ + " " + string(body)
	}()
	select {
	case got := <-done:
		if !strings.HasPrefix(got, proto.TypeOpResult+" ") {
			t.Fatalf("covered wait = %s", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the covered wait did not end")
	}
	resolve := scRequest(ops.OpTargetResolve, map[string]any{"target": "pi-2:build", "op": ops.OpPipeSend}, "", "agent")
	var got ops.Target
	resultOf(t, r.call(t, wAlicePi1.ID, resolve), &got)
	if got != grantedBuild {
		t.Fatalf("resolved = %+v", got)
	}
}

// A session that holds no grant is told where a person adds one (v0.34.0);
// on a Hub on the old rules the answer stays "not allowed".
func TestNoGrantRefusalNamesAccess(t *testing.T) {
	g := &fakePipeGrants{converted: true}
	cs := NewCallServer(CallServerConfig{Grants: g})
	if got := cs.noGrantText("agent"); !strings.Contains(got, "holds no grant for another Worker") || !strings.Contains(got, "Access") {
		t.Fatalf("converted: %q", got)
	}
	if got := cs.noGrantText(""); got != "not allowed" {
		t.Fatalf("no source session: %q", got)
	}
	g.converted = false
	if got := cs.noGrantText("agent"); got != "not allowed" {
		t.Fatalf("old rules: %q", got)
	}
}
