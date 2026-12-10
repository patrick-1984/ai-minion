package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// newPipeGrantStack registers grant_set and grant_bind over the real store
// with the live lane and the conversion state of the test.
func newPipeGrantStack(t *testing.T, lane GrantBindLane, converted *atomic.Bool) *kindStack {
	t.Helper()
	k := newKindStack(t)
	cat := ops.NewRegistry()
	for _, n := range []string{ops.OpGrantList, ops.OpGrantSet, ops.OpGrantRevoke, ops.OpGrantApprove, ops.OpGrantBind} {
		op, ok := ops.Lookup(n)
		if !ok {
			t.Fatalf("ops.Default lacks %s", n)
		}
		cat.Register(op)
	}
	handlers := NewRegistry(cat)
	list := func(ctx context.Context) ([]GrantWorker, error) {
		rows, err := k.st.ListWorkers(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]GrantWorker, 0, len(rows))
		for _, w := range rows {
			out = append(out, GrantWorker{ID: w.ID, Name: w.Name, OwnerID: w.OwnerID, Approved: true, CanBeSource: true})
		}
		return out, nil
	}
	lg := audit.New(k.st)
	if err := RegisterGrants(handlers, k.st, list, k.az, lg, WithGrantLane(lane), WithAccessConverted(converted.Load)); err != nil {
		t.Fatal(err)
	}
	if err := RegisterGrantBind(handlers, k.st, lane, list, k.az, lg); err != nil {
		t.Fatal(err)
	}
	k.mux = http.NewServeMux()
	d := &Dispatcher{Catalog: cat, Handlers: handlers, Auth: k.authn, Authz: k.az, Audit: lg, Log: testLogger(&strings.Builder{})}
	if _, err := NewRouter(d, k.mux); err != nil {
		t.Fatal(err)
	}
	if _, err := k.st.DB().ExecContext(t.Context(), `UPDATE workers SET approval='approved'`); err != nil {
		t.Fatal(err)
	}
	return k
}

func TestGrantSetPipeBox(t *testing.T) {
	var converted atomic.Bool
	k := newPipeGrantStack(t, &fakeBindLane{live: map[string]string{}}, &converted)
	a1, a2 := k.worker(k.u1, "a1", store.WorkerKindPrivate), k.worker(k.u1, "a2", store.WorkerKindPrivate)
	if _, err := k.st.DB().ExecContext(t.Context(), `UPDATE workers SET approval='approved'`); err != nil {
		t.Fatal(err)
	}
	args := grantArgs(a1, a2, ops.GrantLevelControl)
	args["pipe"] = true

	// A Hub on the old rules has no pipe box.
	k.as(k.admin)
	if code, body := k.call(ops.OpGrantSet, args); code != http.StatusConflict || !strings.Contains(body, "old rules") {
		t.Fatalf("pipe on a Hub that is not converted = %d %s", code, body)
	}
	converted.Store(true)
	// An owner may not tick it, also between their own Workers.
	k.as(k.u1)
	if code, body := k.call(ops.OpGrantSet, args); code != http.StatusForbidden {
		t.Fatalf("owner ticks the pipe = %d %s", code, body)
	}
	// Below Control, Worker-wide and tied: refused by the arguments.
	for name, mut := range map[string]func(map[string]any){
		"message":  func(m map[string]any) { m["level"] = ops.GrantLevelMessage },
		"worker":   func(m map[string]any) { m["source_scope"] = ops.GrantSourceWorker; delete(m, "source_session") },
		"verified": func(m map[string]any) { m["verified"] = true },
	} {
		bad := map[string]any{}
		for kk, v := range args {
			bad[kk] = v
		}
		mut(bad)
		k.as(k.admin)
		if code, body := k.call(ops.OpGrantSet, bad); code != http.StatusBadRequest {
			t.Errorf("%s with the pipe = %d %s", name, code, body)
		}
	}
	k.as(k.admin)
	g := k.setGrant(args)
	if !g.Pipe || g.ConvertedFrom != "" {
		t.Fatalf("created = %+v", g)
	}
	// An owner edits the note: an absent pipe member keeps the box (an older
	// client knows no pipe member).
	k.as(k.u1)
	edit := map[string]any{"id": g.ID, "if_revision": g.Revision, "source_worker_id": a1.ID, "source_session": "agent",
		"target_worker_id": a2.ID, "target_session": "build", "level": ops.GrantLevelControl, "note": "kept"}
	g2 := k.setGrant(edit)
	if !g2.Pipe || g2.Note != "kept" {
		t.Fatalf("edit without the pipe member = %+v", g2)
	}
	// A lower level clears it.
	edit["if_revision"], edit["level"] = g2.Revision, ops.GrantLevelView
	g3 := k.setGrant(edit)
	if g3.Pipe {
		t.Fatalf("view keeps the pipe: %+v", g3)
	}
	if evs := k.grantEvents(AuditActionGrantCreate); len(evs) == 0 || !strings.Contains(evs[len(evs)-1].Detail, "pipe=true") {
		t.Fatalf("create audit = %+v", evs)
	}
}

func TestGrantSetVerifiedAndTieAllOfOneSession(t *testing.T) {
	var converted atomic.Bool
	converted.Store(true)
	lane := &fakeBindLane{live: map[string]string{}}
	k := newPipeGrantStack(t, lane, &converted)
	a1, a2, a3 := k.worker(k.u1, "a1", store.WorkerKindPrivate), k.worker(k.u1, "a2", store.WorkerKindPrivate),
		k.worker(k.u1, "a3", store.WorkerKindPrivate)
	if _, err := k.st.DB().ExecContext(t.Context(), `UPDATE workers SET approval='approved'`); err != nil {
		t.Fatal(err)
	}
	k.as(k.u1)
	args := map[string]any{"source_worker_id": a1.ID, "source_session": "agent", "level": ops.GrantLevelControl, "verified": true,
		"targets": []map[string]any{{"worker_id": a2.ID}, {"worker_id": a3.ID}}}
	// No prepared terminal: refused, nothing stored.
	if code, body := k.call(ops.OpGrantSet, args); code != http.StatusConflict || !strings.Contains(body, "prepared terminal") {
		t.Fatalf("verified without a terminal = %d %s", code, body)
	}
	if n := len(k.listGrants()); n != 0 {
		t.Fatalf("grants after the refusal = %d", n)
	}
	lane.live["agent"] = "inc-1"
	code, body := k.call(ops.OpGrantSet, args)
	if code != http.StatusOK {
		t.Fatalf("verified = %d %s", code, body)
	}
	gs := k.listGrants()
	if len(gs) != 2 {
		t.Fatalf("grants = %+v", gs)
	}
	for _, g := range gs {
		if g.SourceProof != ops.GrantProofVerified {
			t.Fatalf("not tied: %+v", g)
		}
	}
	if len(lane.refreshed) == 0 {
		t.Fatal("the leases were not refreshed")
	}
	// The terminal is replaced: tie both grants to the new one in one step.
	lane.live["agent"] = "inc-2"
	refs := []map[string]any{}
	for _, g := range gs {
		refs = append(refs, map[string]any{"id": g.ID, "if_revision": g.Revision})
	}
	code, body = k.call(ops.OpGrantBind, map[string]any{"grants": refs, "bind": true})
	if code != http.StatusOK {
		t.Fatalf("tie all = %d %s", code, body)
	}
	var res ops.GrantSetResult
	if err := json.Unmarshal([]byte(body), &res); err != nil || len(res.Grants) != 2 {
		t.Fatalf("tie all = %s (%v)", body, err)
	}
	for _, g := range res.Grants {
		row, err := k.st.SessionGrant(t.Context(), g.ID)
		if err != nil || row.SourceIncarnation != "inc-2" {
			t.Fatalf("tied to = %+v, %v", row, err)
		}
	}
	// A stale revision of one of them changes none.
	refs[0]["if_revision"] = res.Grants[0].Revision
	refs[1]["if_revision"] = res.Grants[1].Revision + 5
	if code, body := k.call(ops.OpGrantBind, map[string]any{"grants": refs, "bind": false}); code != http.StatusConflict {
		t.Fatalf("stale untie = %d %s", code, body)
	}
	if row, _ := k.st.SessionGrant(t.Context(), res.Grants[0].ID); row.SourceIncarnation != "inc-2" {
		t.Fatalf("the first grant changed although the second failed: %+v", row)
	}
}

// grant_list says whether the terminal of a tied grant runs now, and whether
// another prepared terminal of its session is ready to tie it to.
func TestGrantListReportsTheTerminalOfATiedGrant(t *testing.T) {
	var converted atomic.Bool
	converted.Store(true)
	lane := &fakeBindLane{live: map[string]string{"agent": "inc-1"}}
	k := newPipeGrantStack(t, lane, &converted)
	a1, a2 := k.worker(k.u1, "a1", store.WorkerKindPrivate), k.worker(k.u1, "a2", store.WorkerKindPrivate)
	if _, err := k.st.DB().ExecContext(t.Context(), `UPDATE workers SET approval='approved'`); err != nil {
		t.Fatal(err)
	}
	k.as(k.u1)
	args := grantArgs(a1, a2, ops.GrantLevelControl)
	args["verified"] = true
	g := k.setGrant(args)
	if gs := k.listGrants(); len(gs) != 1 || !gs[0].TerminalRunning || gs[0].TerminalReady || gs[0].ID != g.ID {
		t.Fatalf("running: %+v", gs)
	}
	lane.live["agent"] = "inc-2"
	if gs := k.listGrants(); gs[0].TerminalRunning || !gs[0].TerminalReady {
		t.Fatalf("replaced: %+v", gs)
	}
	delete(lane.live, "agent")
	if gs := k.listGrants(); gs[0].TerminalRunning || gs[0].TerminalReady {
		t.Fatalf("gone: %+v", gs)
	}
}

// The live state of a tied grant's terminal is given only to a viewer who
// sees its source session: the owner of the target alone gets none.
func TestGrantListMasksTheTerminalOfAnotherOwner(t *testing.T) {
	var converted atomic.Bool
	converted.Store(true)
	lane := &fakeBindLane{live: map[string]string{"agent": "inc-1"}}
	k := newPipeGrantStack(t, lane, &converted)
	a1, b1 := k.worker(k.u1, "a1", store.WorkerKindPrivate), k.worker(k.u2, "b1", store.WorkerKindPrivate)
	if _, err := k.st.DB().ExecContext(t.Context(), `UPDATE workers SET approval='approved'`); err != nil {
		t.Fatal(err)
	}
	k.as(k.admin)
	args := grantArgs(a1, b1, ops.GrantLevelControl)
	args["verified"] = true
	k.setGrant(args)
	if gs := k.listGrants(); len(gs) != 1 || !gs[0].TerminalRunning {
		t.Fatalf("administrator: %+v", gs)
	}
	k.as(k.u2)
	gs := k.listGrants()
	if len(gs) != 1 || !gs[0].SourceMasked || gs[0].TerminalRunning || gs[0].TerminalReady {
		t.Fatalf("owner of the target: %+v", gs)
	}
	k.as(k.u1)
	if gs := k.listGrants(); len(gs) != 1 || gs[0].SourceMasked || !gs[0].TerminalRunning {
		t.Fatalf("owner of the source: %+v", gs)
	}
}
