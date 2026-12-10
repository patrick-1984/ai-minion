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
	r := newCallRig(t, func(c *CallServerConfig) { c.Grants = g })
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

// bobPipeGrant is a pipe grant of alice's pi-2 "agent" to bob's pi-1
// "build", decided by the administrator.
func bobPipeGrant() store.SessionGrantRow {
	return store.SessionGrantRow{ID: "g-bob", SourceWorkerID: wAlicePi2.ID, SourceSession: "agent", TargetWorkerID: wBobPi1.ID,
		TargetSession: "build", Level: authz.LevelControl, Authority: store.GrantAuthorityAdmin, GrantedBy: idRoot,
		SourceOwnerID: idAlice, TargetOwnerID: idBob, Revision: 1, Pipe: true}
}

// A name the caller can reach in its own space keeps its meaning: alice's
// "pi-1" is not redirected to bob's Worker of the same name that a pipe grant
// reaches; bob's is reached by its owner-qualified name.
func TestPipeGrantDoesNotRedirectAName(t *testing.T) {
	r, g := newPipeGrantRig(t)
	g.setPipe(wAlicePi2.ID, "agent", bobPipeGrant())
	var got ops.Target
	resultOf(t, r.call(t, wAlicePi2.ID, scRequest(ops.OpTargetResolve, map[string]any{"target": "pi-1:build", "op": ops.OpPipeSend},
		keyBoundPi2, "agent")), &got)
	if got.WorkerID != wAlicePi1.ID {
		t.Fatalf("pi-1:build resolved to %s, want alice's pi-1", got.WorkerID)
	}
	resultOf(t, r.call(t, wAlicePi2.ID, scRequest(ops.OpTargetResolve, map[string]any{"target": "bob/pi-1:build", "op": ops.OpPipeSend},
		"", "agent")), &got)
	if got.WorkerID != wBobPi1.ID {
		t.Fatalf("bob/pi-1:build resolved to %s, want bob's pi-1", got.WorkerID)
	}
}

// A pipe grant that covers the target decides before the call key of the
// frame is read: a stale key does not block it, and the write is audited as
// the Worker's (the grant), not the key's.
func TestPipeGrantDecidesBeforeTheCallKey(t *testing.T) {
	r, g := newPipeGrantRig(t)
	g.setPipe(wAlicePi1.ID, "agent", pipeGrant())
	frames := r.call(t, wAlicePi1.ID, pipeSendReq(grantedBuild, "mn_no_such_key", "agent"))
	if typ, body := lastFrame(t, frames); typ != proto.TypeOpResult {
		t.Fatalf("covered send with a stale key = %s", body)
	}
	for _, ev := range r.audit.all() {
		if ev.Action == ops.OpPipeSend && ev.Actor != "worker:"+wAlicePi1.ID {
			t.Fatalf("audit actor = %q", ev.Actor)
		}
	}
	// An uncovered target with the stale key is refused by the key.
	other := ops.Target{WorkerID: wAlicePi2.ID, SessionName: "other"}
	if c := errCodeOf(t, r.call(t, wAlicePi1.ID, pipeSendReq(other, "mn_no_such_key", "agent"))); c != proto.CodeUnauthenticated {
		t.Fatalf("uncovered target with a stale key: %q", c)
	}
}

// The admission and the re-check of a pipe call look at the grants of its
// target only: a change to a grant of another target does not refuse it.
func TestPipeGrantAdmissionIgnoresOtherTargets(t *testing.T) {
	r, g := newPipeGrantRig(t)
	g.setPipe(wAlicePi1.ID, "agent", pipeGrant())
	if typ, body := lastFrame(t, r.call(t, wAlicePi1.ID, pipeSendReq(grantedBuild, "", "agent"))); typ != proto.TypeOpResult {
		t.Fatalf("covered send = %s", body)
	}
	req := r.rt.last()
	other := pipeGrant()
	other.ID, other.TargetSession = "g-other", "logs"
	g.setPipe(wAlicePi1.ID, "agent", pipeGrant(), other)
	if _, err := req.admit(context.Background(), Online{}); err != nil {
		t.Fatalf("admission after a grant of another target was added: %v", err)
	}
	changed := pipeGrant()
	changed.Revision = 2
	g.setPipe(wAlicePi1.ID, "agent", changed, other)
	if _, err := req.admit(context.Background(), Online{}); proto.CodeOf(err) != proto.CodeForbidden {
		t.Fatalf("admission after the grant of this target changed: %v", err)
	}
}

// pipe_read asks its principal again before it returns a page: a pipe grant
// revoked while the page is read ends the call.
func TestPipeReadAsksTheGrantBeforeThePage(t *testing.T) {
	r, _ := newPipeGrantRig(t)
	calls := 0
	pr := authz.NewWorkerSessionPrincipal(wAlicePi1.ID, "agent", nil, DirectGrantsOf([]store.SessionGrantRow{pipeGrant()}))
	who := func(context.Context) (authz.Principal, error) {
		calls++
		if calls > 1 {
			return authz.Principal{}, proto.NewError(proto.CodeForbidden, "the pipe grant was removed, changed or expired")
		}
		return pr, nil
	}
	if err := r.ts.PutTrust(context.Background(), idAlice, wAlicePi2.ID, "build", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := r.p.read(context.Background(), who, ops.PipeReadArgs{Target: grantedBuild}); proto.CodeOf(err) != proto.CodeForbidden || calls != 2 {
		t.Fatalf("read with a grant revoked during the page: %v after %d asks", err, calls)
	}
	calls = -10
	if _, err := r.p.read(context.Background(), who, ops.PipeReadArgs{Target: grantedBuild}); err != nil {
		t.Fatalf("read with a standing grant: %v", err)
	}
}

// Only the grants that authorize the operation on the target count for the
// admission: an expired overlapping grant that is cleaned up does not refuse
// the call.
func TestPipeGrantAdmissionIgnoresGrantsThatDoNotStand(t *testing.T) {
	r, g := newPipeGrantRig(t)
	expired := pipeGrant()
	past := int64(1)
	expired.ID, expired.ExpiresAt, expired.TargetSession = "g-old", &past, ""
	g.setPipe(wAlicePi1.ID, "agent", pipeGrant(), expired)
	if typ, body := lastFrame(t, r.call(t, wAlicePi1.ID, pipeSendReq(grantedBuild, "", "agent"))); typ != proto.TypeOpResult {
		t.Fatalf("covered send = %s", body)
	}
	req := r.rt.last()
	g.setPipe(wAlicePi1.ID, "agent", pipeGrant())
	if _, err := req.admit(context.Background(), Online{}); err != nil {
		t.Fatalf("admission after the expired grant was cleaned up: %v", err)
	}
}

// Two Workers that the pipe grants reach take one name, and the call's own
// credential reaches neither: the caller gets the conflict with the
// qualified names, not "not found".
func TestPipeGrantNameConflictIsAnswered(t *testing.T) {
	r, g := newPipeGrantRig(t)
	toBob := bobPipeGrant()
	toAlice := pipeGrant()
	toAlice.ID, toAlice.SourceWorkerID, toAlice.TargetWorkerID, toAlice.TargetSession = "g-alice", wAlicePi2.ID, wAlicePi1.ID, "build"
	g.setPipe(wAlicePi2.ID, "agent", toBob, toAlice)
	// The bare identity of pi-2 reaches no pi-1; both granted ones are named
	// pi-1.
	frames := r.call(t, wAlicePi2.ID, scRequest(ops.OpTargetResolve, map[string]any{"target": "pi-1:build", "op": ops.OpPipeSend}, "", "agent"))
	if c := errCodeOf(t, frames); c != proto.CodeConflict {
		t.Fatalf("a name of two granted Workers: %q", c)
	}
}

// A pipe_send without the proof it needs is refused as such (and audited),
// also when its target names several Workers of the pipe grants.
func TestPipeGrantConflictComesAfterTheProof(t *testing.T) {
	r, g := newPipeGrantRig(t)
	toBob := bobPipeGrant()
	toAlice := pipeGrant()
	toAlice.ID, toAlice.SourceWorkerID, toAlice.TargetWorkerID, toAlice.TargetSession = "g-alice", wAlicePi2.ID, wAlicePi1.ID, "build"
	g.setPipe(wAlicePi2.ID, "agent", toBob, toAlice)
	req := scRequestUnsigned(ops.OpPipeSend, map[string]any{"request_id": ops.NewUUIDv7(), "target": "pi-1:build", "text": "hi"}, "", "agent")
	if c := errCodeOf(t, r.call(t, wAlicePi2.ID, req)); c != proto.CodeCallerProofRequired {
		t.Fatalf("an unsigned send to a name of two granted Workers: %q", c)
	}
	denied := false
	for _, ev := range r.audit.all() {
		if ev.Action == ops.OpPipeSend && ev.Outcome == "denied" {
			denied = true
		}
	}
	if !denied {
		t.Fatalf("no denied write row: %+v", r.audit.all())
	}
	signed := scRequest(ops.OpPipeSend, map[string]any{"request_id": ops.NewUUIDv7(), "target": "pi-1:build", "text": "hi"}, "", "agent")
	if c := errCodeOf(t, r.call(t, wAlicePi2.ID, signed)); c != proto.CodeConflict {
		t.Fatalf("a signed send to a name of two granted Workers: %q", c)
	}
}

// With a call key that does not authenticate, a name of several pipe-granted
// Workers is still checked for its proof and answered with the conflict.
func TestPipeGrantConflictWithAStaleKey(t *testing.T) {
	r, g := newPipeGrantRig(t)
	toBob := bobPipeGrant()
	toAlice := pipeGrant()
	toAlice.ID, toAlice.SourceWorkerID, toAlice.TargetWorkerID, toAlice.TargetSession = "g-alice", wAlicePi2.ID, wAlicePi1.ID, "build"
	g.setPipe(wAlicePi2.ID, "agent", toBob, toAlice)
	args := func() map[string]any {
		return map[string]any{"request_id": ops.NewUUIDv7(), "target": "pi-1:build", "text": "hi"}
	}
	if c := errCodeOf(t, r.call(t, wAlicePi2.ID, scRequestUnsigned(ops.OpPipeSend, args(), "mn_no_such_key", "agent"))); c != proto.CodeCallerProofRequired {
		t.Fatalf("unsigned with a stale key: %q", c)
	}
	if c := errCodeOf(t, r.call(t, wAlicePi2.ID, scRequest(ops.OpPipeSend, args(), "mn_no_such_key", "agent"))); c != proto.CodeConflict {
		t.Fatalf("signed with a stale key: %q", c)
	}
}
