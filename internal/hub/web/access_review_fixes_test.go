package web

import (
	"net/url"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// A grant row shows only what the matrix credits to that grant: a cell of
// the same endpoints held by another grant says nothing about it, and a
// suspended or expired grant is blocked whatever the matrix says.
func TestGrantEffectCountsOnlyTheCellsOfThatGrant(t *testing.T) {
	m := &ops.AccessMatrixResult{
		Sources: []ops.AccessSource{{WorkerID: "wA", Session: "s"}},
		Targets: []ops.AccessTarget{{WorkerID: "wB", Session: "t1"}, {WorkerID: "wB", Session: "t2"}},
		Cells: []ops.AccessCell{
			{Source: 0, Target: 0, Granted: "control", InEffect: "control", Via: "g-other"},
			{Source: 0, Target: 1, Granted: "control", InEffect: "control", Via: "g-third"},
		},
	}
	wildcard := GrantRow{Grant: ops.Grant{ID: "g-view", SourceWorkerID: "wA", SourceSession: "s", TargetWorkerID: "wB",
		Level: ops.GrantLevelView, State: ops.GrantStateActive}}
	if e := grantEffect(wildcard, m); e.Known || e.Level != "" {
		t.Errorf("a wildcard View grant took the cells of another grant: %+v", e)
	}
	for _, state := range []string{ops.GrantStateSuspended, ops.GrantStateExpired} {
		g := wildcard
		g.ID, g.State = "g-other", state
		e := grantEffect(g, m)
		if !e.Known || e.Level != "" || e.BlockedBy != state {
			t.Errorf("%s grant with an in-effect cell = %+v, want blocked by %s", state, e, state)
		}
	}
	own := wildcard
	own.ID = "g-other"
	if e := grantEffect(own, m); !e.Known || e.Level != "control" || e.Covered != 1 {
		t.Errorf("the grant's own cell = %+v", e)
	}
}

// The session panel shows the granted level and the level in effect apart
// when they differ.
func TestSessionAccessPaneShowsGrantedAndEffectiveApart(t *testing.T) {
	s, f := sessionOps(t)
	m := sessionAccessMatrix()
	m.Cells[0] = ops.AccessCell{Source: 0, Target: 2, Granted: ops.AccessLevelView, InEffect: ops.AccessLevelView, Via: "g1"}
	f.reply(ops.OpGrantList, sessionAccessGrants()).reply(ops.OpAccessMatrix, m)
	pane := accessPaneOf(t, sessGet(t, s, "/s/pi-1/minion-1", sessUser).Body.String())
	// the same level once
	mustHave(t, pane, `<span class="badge plain">View</span> <span class="badge" data-tone="positive">In effect</span>`)

	state, _, eff := accessGrantState(ops.Grant{Level: ops.GrantLevelControl, State: ops.GrantStateActive},
		&ops.AccessCell{Granted: ops.AccessLevelControl, InEffect: ops.AccessLevelMessage, Via: "g"})
	if state != "In effect: Message" || eff != "Message" {
		t.Errorf("a Control grant with Message in effect = %q / %q", state, eff)
	}
}

// One rule decides what a row offers and what the handler accepts: the
// level of an administrator grant is for administrators; either owner may
// revoke.
func TestGrantEditabilityIsOneRuleForRowAndHandler(t *testing.T) {
	f := newFakeOps().reply(ops.OpGrantList, grantFixture()).reply(ops.OpGrantSet, ops.GrantSetResult{}).reply(ops.OpGrantRevoke, ops.WriteResult{})
	connect(t, f)
	s := adminServer(t)
	body := get(t, s, pathAccess, "X-Test-Session", ownerHeader).Body.String()
	g1, g2, _ := strings.Cut(body, `<tr id="grant-g2"`)
	// g1: owner authority, alice owns both Workers.
	mustHave(t, g1, `id="grant-g1-level"`, `id="grant-g1-revoke"`)
	// g2: an administrator's wildcard grant from alice's Worker to anna's.
	mustHave(t, g2, `id="grant-g2-revoke"`)
	mustNotHave(t, g2, `id="grant-g2-level"`, `id="grant-g2-save"`, `id="grant-g2-approve"`)
	rec := post(t, s, pathAccessGrants+"/set-level", ownerHeader, url.Values{"id": {"g2"}, "if_revision": {"7"}, "level": {"view"}, "confirm": {"1"}})
	mustHave(t, rec.Body.String(), `<tr id="grant-g2"`, "only an administrator")
	if len(f.called(ops.OpGrantSet)) != 0 {
		t.Error("the handler sent an edit the row does not offer")
	}
	// bob owns neither Worker of g1: nothing is offered and nothing is sent.
	rec = post(t, s, pathAccessGrants+"/revoke", userHeader, url.Values{"id": {"g1"}, "if_revision": {"3"}})
	mustHave(t, rec.Body.String(), `<tr id="grant-g1"`, "only an administrator or the owner of one of its Workers")
	if len(f.called(ops.OpGrantRevoke)) != 0 {
		t.Error("a revoke by a stranger was sent")
	}
	post(t, s, pathAccessGrants+"/revoke", ownerHeader, url.Values{"id": {"g2"}, "if_revision": {"7"}})
	if len(f.called(ops.OpGrantRevoke)) != 1 {
		t.Error("the source owner could not revoke")
	}
	// An administrator may edit every grant.
	admin := get(t, s, pathAccess, "X-Test-Session", adminHeader).Body.String()
	mustHave(t, admin, `id="grant-g1-level"`, `id="grant-g2-level"`)
}
