package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// TestAccessViewWorkerPage: the Worker page shows the owner and an
// administrator who can access the Worker, from worker_access_get: the Workers
// with their rules, the people with their actions, the API keys with their
// person and the Worker that holds a bound one, and the serial the Worker
// acknowledged. Someone who may not operate the Worker gets no section and
// causes no call. A Worker that is not approved and a refusal are said in the
// section.
func TestAccessViewWorkerPage(t *testing.T) {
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
}

// AND-23: the Worker page shows the person looking their own rights on the
// Worker, read, write and install separately, and offers one action that
// creates an API key for this Worker only with those actions; the form's
// values build exactly that key (never operate, never another Worker).
func TestWorkerPageShowsYourRightsAndOneAutomationKeyAction(t *testing.T) {
	res := ops.WorkerAccessGetResult{Map: &ops.WorkerAccessMap{Serial: 1, WorkerID: "w1", IssuedAt: ops.Timestamp(time.Now()),
		Users: []ops.WorkerAccessUser{{UserID: "u-alice", Name: "alice", Actions: []ops.Action{ops.ActionRead, ops.ActionOperate,
			ops.ActionFileRead, ops.ActionFileWrite}}}}}
	f := newFakeOps().
		reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{wAliceInfo, wBobInfo}}).
		reply(ops.OpWorkerAccessGet, res).
		reply(ops.OpWorkerRightsGet, ops.WorkerRightsGetResult{Rights: []ops.WorkerRight{
			{Action: ops.ActionRead, Allowed: true}, {Action: ops.ActionOperate, Reason: "People and API keys is off for this Worker"},
			{Action: ops.ActionFileRead, Allowed: true}, {Action: ops.ActionFileWrite, Allowed: true}, {Action: ops.ActionAppInstall}}})
	connect(t, f)
	s, _ := listServer(t, snapMine, snapAll)
	body := get(t, s, "/workers/w1", "X-Test-Session", "alice:user").Body.String()
	// D9: the Hub's decision per action, not the map entry (which says operate).
	mustHave(t, body, "Your rights here", "Sessions: view yes; type no (People and API keys is off for this Worker)",
		"Files: list and pull yes; push yes", "Apps: install no",
		`data-control="automation-key"`, `name="resource" value="worker:w1"`, `name="action" value="app_install"`)
	mustNotHave(t, body, `name="action" value="operate"`)

	form := map[string][]string{"name": {"laptop automation"}, "resource": {"worker:w1"},
		"action": {"read", "file_read", "file_write", "app_install"}}
	args, err := buildAPIKeyArgs(form, pageUser{ID: "alice"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(args.Resources) != 1 || args.Resources[0].Kind != ops.KeyResourceWorker || args.Resources[0].WorkerID != "w1" ||
		len(args.Actions) != 4 || args.Never || args.ExpiresAt == nil {
		t.Fatalf("key args = %+v", args)
	}
	if calls := f.called(ops.OpWorkerRightsGet); len(calls) != 1 || calls[0].Args["worker_id"] != "w1" || calls[0].User != "alice" {
		t.Errorf("worker_rights_get calls = %+v", calls)
	}
	exp := ops.Timestamp(time.Date(2027, 1, 2, 3, 4, 0, 0, time.UTC))
	got := strings.Join(yourRights(ops.WorkerRightsGetResult{KeyExpiresAt: &exp,
		Grants: []ops.WorkerRightsGrant{{ID: "g1", Level: "control", TargetSession: "work", ExpiresAt: &exp}}}), "\n")
	if !strings.Contains(got, "Your API key expires 2027-01-02 03:04 UTC") || !strings.Contains(got, "Grant g1: control on session work, expires 2027-01-02 03:04 UTC") {
		t.Errorf("expiry lines = %s", got)
	}
}

// AND-25: create, view, type, upload and install are shown separately, and
// a refusal names its side: the Hub's preview only, the device's own
// preview_only or allow_new_sessions, the Hub's hidden-sessions policy.
func TestWorkerCapabilitiesNameTheSide(t *testing.T) {
	tablet := WorkerRow{Android: true, InstallsApps: true, Online: true}
	got := strings.Join(workerCapabilities(tablet, false), "\n")
	for _, want := range []string{"Create sessions: allowed", "View sessions:", "Type in sessions: allowed", "Upload files: allowed", "Install apps: allowed"} {
		if !strings.Contains(got, want) {
			t.Errorf("plain tablet lacks %q:\n%s", want, got)
		}
	}
	if got := strings.Join(workerCapabilities(tablet, true), "\n"); strings.Count(got, "the Hub made this Worker preview only") != 4 {
		t.Errorf("Hub preview only:\n%s", got)
	}
	local := tablet
	local.LocalPreviewOnly = true
	if got := strings.Join(workerCapabilities(local, false), "\n"); !strings.Contains(got, "this device is set to preview only") || strings.Contains(got, "the Hub made") {
		t.Errorf("device preview only:\n%s", got)
	}
	off := tablet
	off.NewSessionsOff = true
	got = strings.Join(workerCapabilities(off, false), "\n")
	if !strings.Contains(got, "Create sessions: refused by this device (allow_new_sessions is off); existing sessions keep working") || !strings.Contains(got, "Type in sessions: allowed") {
		t.Errorf("new sessions off:\n%s", got)
	}
	hidden := tablet
	hidden.NewSessionRefused = "New sessions on tv would be hidden"
	if got := strings.Join(workerCapabilities(hidden, false), "\n"); !strings.Contains(got, "hidden-sessions policy") {
		t.Errorf("hidden refusal:\n%s", got)
	}
	if got := workerCapabilities(WorkerRow{}, false); len(got) != 5 {
		t.Errorf("desktop Worker shows install: %v", got)
	}
}

// Gate finding 24: upload and download show the effective intersection of
// the Hub-wide file_transfer_policy, the Hub's setting for the Worker and the
// device's own switch, naming the layer that refuses.
func TestWorkerFileLinesShowTheEffectiveLayer(t *testing.T) {
	row := func(policy, local string) WorkerRow {
		r := ops.HubFileRuleOf(policy, "")
		return WorkerRow{Android: true, Online: true, LocalFileTransfer: local, HubFiles: &r}
	}
	for _, c := range []struct {
		name, policy, local, upload, download string
	}{
		{"all on", ops.FileModeOn, ops.FileModeOn, "Upload files: allowed", "Download files: allowed"},
		{"Hub off", ops.FileModeOff, ops.FileModeOn, "Upload files: refused by the Hub's file transfer policy", "Download files: refused by the Hub's file transfer policy"},
		{"push only", ops.FilePolicyPushOnly, ops.FileModeOn, "Upload files: allowed", "Download files: refused by the Hub's file transfer policy"},
		{"pull only", ops.FilePolicyPullOnly, ops.FileModeOn, "Upload files: refused by the Hub's file transfer policy", "Download files: allowed"},
		{"admins only", ops.FilePolicyAdminsOnly, ops.FileModeOn, "Upload files: administrators only", "Download files: administrators only"},
		{"device send only", ops.FileModeOn, ops.FileModeSendOnly, "Upload files: refused by this device (its file_transfer setting is send_only)", "Download files: allowed"},
		{"Hub before device", ops.FileModeOff, ops.FileModeSendOnly, "Upload files: refused by the Hub's", "Download files: refused by the Hub's"},
	} {
		got := strings.Join(workerCapabilities(row(c.policy, c.local), false), "\n")
		if !strings.Contains(got, c.upload) || !strings.Contains(got, c.download) {
			t.Errorf("%s:\n%s", c.name, got)
		}
	}
	w := ops.HubFileRuleOf(ops.FileModeOn, ops.FileModeReceiveOnly)
	if got := strings.Join(workerCapabilities(WorkerRow{HubFiles: &w, LocalFileTransfer: ops.FileModeOn}, false), "\n"); !strings.Contains(got, "Download files: refused by the Hub's file transfer setting for this Worker") {
		t.Errorf("per-Worker override:\n%s", got)
	}
}
