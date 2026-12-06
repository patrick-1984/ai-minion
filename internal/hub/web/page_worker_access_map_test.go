package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// accessMapOn switches the section "Who can access this Worker" on for one
// test (the build switch of epic E4).
func accessMapOn(t *testing.T, on bool) {
	t.Helper()
	was := accessMapViewOn
	accessMapViewOn = on
	t.Cleanup(func() { accessMapViewOn = was })
}

// TestAccessViewWorkerPage: the Worker page shows the owner and an
// administrator who can access the Worker, from worker_access_get: the Workers
// with their rules, the people with their actions, the API keys with their
// person and the Worker that holds a bound one, and the serial the Worker
// acknowledged. Someone who may not operate the Worker gets no section and
// causes no call; nor does anyone while the build switch is off. A Worker that
// is not approved and a refusal are said in the section.
func TestAccessViewWorkerPage(t *testing.T) {
	accessMapOn(t, true)
	acked := uint64(42)
	res := ops.WorkerAccessGetResult{AckedSerial: &acked, Map: &ops.WorkerAccessMap{
		Serial: 43, WorkerID: "w1", IssuedAt: ops.Timestamp(time.Now()),
		Self: ops.WorkerAccessSelf{PreviewOnly: true, WorkerActions: []ops.Action{ops.ActionMessage, ops.ActionRead}},
		Peers: []ops.WorkerAccessPeer{
			{WorkerID: "w2", Name: "buildbox", OwnerID: "u-bob", Rules: []ops.WorkerAccessRule{
				{SourceSession: "ci", Kind: ops.AccessRuleDirect, Level: "view", Flags: []ops.RuleFlag{ops.FlagFilesPull}}}},
			{WorkerID: "w3", Name: "phone", OwnerID: "u-alice", Rules: []ops.WorkerAccessRule{}},
		},
		Users: []ops.WorkerAccessUser{{UserID: "u-alice", Name: "alice", Actions: []ops.Action{ops.ActionOperate, ops.ActionRead},
			Keys: []ops.WorkerAccessKey{{KeyID: "k1", Name: "bot", Actions: []ops.Action{ops.ActionRead}, WorkerID: "w3"}}}},
	}}
	f := newFakeOps().
		reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{wAliceInfo, wBobInfo}}).
		reply(ops.OpWorkerAccessGet, res)
	connect(t, f)
	s, _ := listServer(t, snapMine, snapAll)

	rec := get(t, s, "/workers/w1", "X-Test-Session", "alice:user")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /workers/w1 = %d\n%s", rec.Code, rec.Body)
	}
	calls := f.called(ops.OpWorkerAccessGet)
	if len(calls) != 1 || calls[0].Args["worker_id"] != "w1" || calls[0].User != "alice" {
		t.Fatalf("calls = %+v", calls)
	}
	doc := parse(t, rec.Body.String())
	sec := find(doc, func(n *html.Node) bool { return hasAttr(n, "data-worker-access-map") })
	if len(sec) != 1 {
		t.Fatalf("sections = %d", len(sec))
	}
	got := text(sec[0])
	for _, want := range []string{
		"Who can access this Worker",
		"The Worker acknowledged the access map with serial 42.",
		"This Worker itself: message, read preview only",
		`buildbox w2 session "ci" -> every session: view (direct grant); files_pull`,
		"phone w3 no session rules: it holds a bound API key listed below",
		"alice u-alice operate, read",
		"bot k1 of alice read; held by phone",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("section lacks %q:\n%s", want, got)
		}
	}
	if acks := find(sec[0], func(n *html.Node) bool { return hasAttr(n, "data-acked-serial") }); len(acks) != 1 || text(acks[0]) != "42" {
		t.Errorf("acknowledged serial = %v", acks)
	}

	// Not acknowledged, not approved, refused.
	res.AckedSerial = nil
	f.reply(ops.OpWorkerAccessGet, res)
	mustHave(t, get(t, s, "/workers/w1", "X-Test-Session", "alice:user").Body.String(), "The Worker holds no acknowledged access map on a current connection.")
	f.reply(ops.OpWorkerAccessGet, ops.WorkerAccessGetResult{})
	mustHave(t, get(t, s, "/workers/w1", "X-Test-Session", "alice:user").Body.String(), "This Worker is not approved: it gets no access map")
	f.on(ops.OpWorkerAccessGet, func(map[string]any) (any, error) {
		return nil, &OpError{Status: 403, Code: "forbidden", Message: "only the owner of this Worker or an administrator can see who can access it"}
	})
	mustHave(t, get(t, s, "/workers/w1", "X-Test-Session", "alice:user").Body.String(), "Could not read who can access this Worker: ")

	// An administrator sees another user's Worker; someone who may not
	// operate it gets no section and causes no call.
	f.reply(ops.OpWorkerAccessGet, res)
	before := len(f.called(ops.OpWorkerAccessGet))
	mustHave(t, get(t, s, "/workers/w2?scope=all", "X-Test-Session", "root:admin").Body.String(), "data-worker-access-map")
	if calls := f.called(ops.OpWorkerAccessGet); len(calls) != before+1 || calls[before].Args["worker_id"] != "w2" {
		t.Fatalf("admin calls = %+v", calls)
	}
	before++
	mustNotHave(t, get(t, s, "/workers/w1", "X-Test-Session", "carol:user").Body.String(), "data-worker-access-map")
	if len(f.called(ops.OpWorkerAccessGet)) != before {
		t.Fatal("worker_access_get was called for a person who may not operate the Worker")
	}

	// The build switch off: no section, no call.
	accessMapOn(t, false)
	mustNotHave(t, get(t, s, "/workers/w1", "X-Test-Session", "alice:user").Body.String(), "data-worker-access-map", "Who can access this Worker")
	if len(f.called(ops.OpWorkerAccessGet)) != before {
		t.Fatal("worker_access_get was called with the switch off")
	}
}
