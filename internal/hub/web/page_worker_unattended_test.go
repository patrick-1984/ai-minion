package web

import (
	"net/url"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// Contract C1: an administrator assigns the Unattended preset with one
// button and sees a refusal that stays in force; the owner sees the state
// without a button and a POST by them calls nothing.
func TestWorkerUnattendedPanel(t *testing.T) {
	d := Dashboard{Workers: []WorkerRow{wPrivate}}
	w := wAliceInfo
	w.OS = "android"
	f := newFakeOps().
		reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{w, wBobInfo}}).
		reply(ops.OpWorkerUnattendedSet, ops.WriteResult{Outcome: ops.OutcomeDelivered,
			Warnings: []ops.Warning{{Code: "hub_policy", Message: "new sessions on this Worker stay refused: hidden sessions are disabled on this Hub for everybody"}}})
	connect(t, f)
	tablet := wPrivate
	tablet.Android = true
	page := Dashboard{Workers: []WorkerRow{tablet}}
	s, _ := listServer(t, page, page)
	// The Worker page of an Android Worker loads the panel; a desktop one
	// does not.
	mustHave(t, get(t, s, "/workers/w1", "X-Test-Session", "alice:user").Body.String(), `id="unattended-panel"`, `hx-get="/w/w1/unattended"`)
	plain, _ := listServer(t, d, d)
	mustNotHave(t, get(t, plain, "/workers/w1", "X-Test-Session", "alice:user").Body.String(), `id="unattended-panel"`)

	body := get(t, s, "/w/w1/unattended", "X-Test-Session", "alice:user").Body.String()
	mustHave(t, body, `data-unattended="false"`, "Only an administrator can change this.")
	mustNotHave(t, body, `data-control="unattended-assign"`)
	mustHave(t, post(t, s, "/w/w1/unattended", "alice:user", url.Values{"unattended": {"true"}}).Body.String(), "Only an administrator")
	if len(f.called(ops.OpWorkerUnattendedSet)) != 0 {
		t.Fatal("the owner's POST called worker_unattended_set")
	}

	body = get(t, s, "/w/w1/unattended", "X-Test-Session", "root:admin").Body.String()
	mustHave(t, body, `data-control="unattended-assign"`, `name="unattended" value="true"`)
	mustNotHave(t, body, `type="checkbox"`)
	body = post(t, s, "/w/w1/unattended", "root:admin", url.Values{"unattended": {"true"}}).Body.String()
	mustHave(t, body, "result-warning", "Saved: this worker is unattended on the Hub.", "hidden sessions are disabled on this Hub")
	calls := f.called(ops.OpWorkerUnattendedSet)
	if len(calls) != 1 || calls[0].Args["worker_id"] != w.ID || calls[0].Args["unattended"] != true || calls[0].User != "root" {
		t.Fatalf("calls = %+v", calls)
	}

	// An unattended Worker offers Remove, and the delivery state is shown (D10).
	w.Unattended, w.UnattendedState = true, "pending"
	f.reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{w, wBobInfo}})
	body = get(t, s, "/w/w1/unattended", "X-Test-Session", "root:admin").Body.String()
	mustHave(t, body, `data-unattended="true"`, `data-unattended-state="pending"`, `data-control="unattended-remove"`, `name="unattended" value="false"`)
}
