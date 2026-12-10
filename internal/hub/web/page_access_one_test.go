package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// oneMatrix is the matrix of a converted Hub with the Workers of the owner's
// case: work shares two sessions and holds a grant, linux-pc shares none and
// no grant reaches it, phone is offline.
func oneMatrix(converted bool) ops.AccessMatrixResult {
	return ops.AccessMatrixResult{Sources: []ops.AccessSource{}, Targets: []ops.AccessTarget{}, Cells: []ops.AccessCell{},
		Converted: converted, OldRules: "the conversion to grants was deferred by the operator",
		Workers: []ops.AccessWorkerFacts{
			{WorkerID: "wL", WorkerName: "linux-pc", Owner: "alice", Online: true, Shares: 0, SharesKnown: true, PeopleAndKeys: true},
			{WorkerID: "wP", WorkerName: "phone", Owner: "alice", PeopleAndKeys: false, GrantsIn: 2},
			{WorkerID: "wW", WorkerName: "work-with-a-really-long-name-for-the-layout", Owner: "alice", Online: true, Shares: 2, SharesKnown: true,
				PeopleAndKeys: true, GrantsOut: 1},
		}}
}

// The Workers section: what each shares (a number, 0 with a mark, unknown
// while offline), the people switch (a form for an administrator, words for
// anyone else), the grants that touch it, the two warnings of the owner's case
// with their links, and the note that the switch is about persons.
func TestAccessPageWorkersSection(t *testing.T) {
	connect(t, newFakeOps().reply(ops.OpAccessMatrix, oneMatrix(true)).reply(ops.OpGrantList, ops.GrantListResult{}))
	s := adminServer(t)
	body := get(t, s, pathAccess, "X-Test-Session", adminHeader).Body.String()
	mustHave(t, body, `<section class="panel access-section" id="workers" aria-labelledby="workers-h">`,
		`<td data-label="Shares">0 sessions <span class="access-warn-mark" title="shares no session">!</span></td>`,
		`<td data-label="Shares">unknown <span class="muted">(offline)</span></td>`, `<td data-label="Shares">2 sessions</td>`,
		`<form hx-post="/access/workers/people" hx-target="#workers" hx-select="#workers"`,
		`id="access-people-wL" aria-pressed="true"`, `[x] may use its sessions</button>`, `[ ] off</button>`,
		`<a href="/access?worker=wP#grants">2</a>`,
		`! linux-pc shares no session: no session of another Worker can read or type on it until it shares one. <a href="/workers/wL">Open sharing of linux-pc</a>`,
		`! No grant reaches linux-pc. <a href="/access?to=wL#add-access">Add access to linux-pc</a>`,
		`"People and API keys" is about persons: the browser, and the command line or MCP with an API key. It never lets a session in.`)
	mustNotHave(t, body, "No grant reaches phone", "No grant reaches work", "phone shares no session", "This Hub still runs on the old rules")
	// Anyone else reads the switch.
	user := get(t, s, pathAccess, "X-Test-Session", ownerHeader).Body.String()
	mustHave(t, user, `<span class="access-people-state">may use its sessions</span>`, `<span class="access-people-state">off</span>`)
	mustNotHave(t, user, `hx-post="/access/workers/people"`)
}

// The people switch saves through control_set_worker with the value the page
// showed, and answers the section with a sentence that says it is about
// persons, not sessions.
func TestAccessPagePeopleSwitch(t *testing.T) {
	f := newFakeOps().reply(ops.OpAccessMatrix, oneMatrix(true)).reply(ops.OpControlSetWorker, ops.WriteResult{Outcome: ops.OutcomeDelivered})
	connect(t, f)
	rec := post(t, adminServer(t), pathAccess+"/workers/people", adminHeader, url.Values{"worker_id": {"wL"}, "value": {"off"}, "if_value": {"on"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	calls := f.called(ops.OpControlSetWorker)
	if len(calls) != 1 || calls[0].Args["worker_id"] != "wL" || calls[0].Args["user_managed"] != false || calls[0].Args["if_user_managed"] != true {
		t.Fatalf("calls = %+v", calls)
	}
	mustHave(t, rec.Body.String(), `id="workers"`, "Persons and API keys may no longer use the sessions of linux-pc. Sessions of other Workers are not affected")
}

// A Hub that still runs on the old rules says so, with the reason; one that
// cannot tell (the matrix is unreadable) says nothing about it.
func TestAccessPageOldRulesBanner(t *testing.T) {
	connect(t, newFakeOps().reply(ops.OpAccessMatrix, oneMatrix(false)).reply(ops.OpGrantList, ops.GrantListResult{}))
	s := adminServer(t)
	body := get(t, s, pathAccess, "X-Test-Session", adminHeader).Body.String()
	mustHave(t, body, `<div class="notice notice-warning access-old-rules" role="note">`, "This Hub still runs on the old rules of Minion control.",
		"the conversion to grants was deferred by the operator.", `<a href="/access/control">Minion control</a>`)
	mustNotHave(t, get(t, s, pathAccess, "X-Test-Session", ownerHeader).Body.String(), `<a href="/access/control">`)
	connect(t, newFakeOps().reply(ops.OpGrantList, ops.GrantListResult{}))
	mustNotHave(t, get(t, adminServer(t), pathAccess, "X-Test-Session", adminHeader).Body.String(), "access-old-rules")
	connect(t, newFakeOps().reply(ops.OpAccessMatrix, oneMatrix(true)).reply(ops.OpGrantList, ops.GrantListResult{}))
	converted := get(t, adminServer(t), pathAccess, "X-Test-Session", adminHeader).Body.String()
	mustNotHave(t, converted, "access-old-rules")
	// The matrix of a converted Hub has no master reach: no star in its
	// legend.
	m := accessFixture()
	m.Converted = true
	connect(t, newFakeOps().reply(ops.OpAccessMatrix, m).reply(ops.OpGrantList, ops.GrantListResult{}))
	legend := get(t, adminServer(t), pathAccess, "X-Test-Session", adminHeader).Body.String()
	mustHave(t, legend, `<b>V</b> View`)
	mustNotHave(t, legend, `<b>★</b> via master`)
}

// The old addresses lead to their section, with their query; Minion control
// leads to the Workers on a converted Hub and stays on a Hub on the old rules.
func TestAccessPageOldAddressesRedirect(t *testing.T) {
	connect(t, newFakeOps().reply(ops.OpAccessMatrix, oneMatrix(true)).reply(ops.OpControlList, ops.ControlListResult{}))
	s := adminServer(t)
	for path, want := range map[string]string{
		pathAccessGrants + "?worker=w1":             "/access?worker=w1#grants",
		pathAccessGrants + "?source=w1%7Cboss":      "/access?from=w1%7Cboss#grants",
		pathAccessGrants:                            "/access#grants",
		pathAccessWhy + "?source=a%7Cb&target=c%7C": "/access?source=a%7Cb&target=c%7C#why",
		pathMinionControl:                           "/access#workers",
	} {
		rec := get(t, s, path, "X-Test-Session", adminHeader)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
			t.Errorf("GET %s = %d to %q, want 303 to %q", path, rec.Code, rec.Header().Get("Location"), want)
		}
	}
	connect(t, newFakeOps().reply(ops.OpAccessMatrix, oneMatrix(false)).reply(ops.OpControlList, ops.ControlListResult{}))
	if rec := get(t, adminServer(t), pathMinionControl, "X-Test-Session", adminHeader); rec.Code != http.StatusOK {
		t.Errorf("Minion control on the old rules = %d", rec.Code)
	}
}

// Add access: the Verified box for one session, the pipe box for an
// administrator on a converted Hub only, several target Workers with what each
// shares, the warnings of the summary, and what is sent to grant_set.
func TestAccessPageAddAccessForm(t *testing.T) {
	d := Dashboard{Workers: []WorkerRow{{ID: "wW", Name: "work", Owner: "alice", Online: true}, {ID: "wL", Name: "linux-pc", Owner: "alice", Online: true, Android: true},
		{ID: "wP", Name: "phone", Owner: "alice", Android: true}},
		Sessions: []SessionRow{{WorkerID: "wW", Worker: "work", Owner: "alice", Name: "wb-3"}, {WorkerID: "wW", Worker: "work", Owner: "alice", Name: "boss"}}}
	f := newFakeOps().reply(ops.OpAccessMatrix, oneMatrix(true)).reply(ops.OpGrantList, ops.GrantListResult{}).
		reply(ops.OpGrantSet, ops.GrantSetResult{Outcome: ops.OutcomeDelivered, CreatedIDs: []string{"n1", "n2"}})
	connect(t, f)
	s, _ := listServer(t, d, d)
	body := get(t, s, pathAccess+"?to=wL", "X-Test-Session", adminHeader).Body.String()
	mustHave(t, body, `<form id="grant-add-form" class="grant-form" data-grant-open`,
		`<input type="checkbox" name="verified" id="grant-add-verified" value="1"> Only from the prepared terminal running now (Verified)`,
		`<input type="radio" name="target_scope" id="grant-add-to-worker" value="worker" checked> Every shared session on`,
		`<input type="checkbox" name="target_workers" id="grant-add-to-wL" value="wL" data-android="linux-pc" checked>`,
		`<span class="muted grant-shares">(shares 0 sessions !)</span>`, `<span class="muted grant-shares">(offline: what it shares is not known)</span>`,
		`<span class="muted grant-shares">(shares 2 sessions)</span>`,
		`<input type="checkbox" name="pipe" id="grant-add-pipe" value="1" data-needs-control disabled> Pipe`)
	mustNotHave(t, get(t, s, pathAccess, "X-Test-Session", ownerHeader).Body.String(), `name="pipe"`)

	form := url.Values{"source_scope": {"session"}, "source_session": {"wW|wb-3"}, "target_scope": {"worker"},
		"target_workers": {"wL", "wP"}, "level": {"control"}, "apps_install": {"1"}}
	sum := post(t, s, pathAccessGrants+"/summary", adminHeader, form).Body.String()
	mustHave(t, sum, "linux-pc shares no session now. The grant is saved and reaches nothing until linux-pc shares a session.",
		"phone is offline: what it shares is not known.", "Install apps works without a shared session.")
	form.Del("apps_install")
	form.Set("pipe", "1")
	form.Set("verified", "1")
	mustHave(t, post(t, s, pathAccessGrants+"/summary", adminHeader, form).Body.String(), "The pipe is not for a grant tied to a terminal.")
	form.Del("verified")
	rec := post(t, s, pathAccessGrants+"/add", adminHeader, form)
	if rec.Code != http.StatusOK {
		t.Fatalf("add = %d %s", rec.Code, rec.Body)
	}
	calls := f.called(ops.OpGrantSet)
	if len(calls) != 1 {
		t.Fatalf("grant_set calls = %+v", calls)
	}
	a := calls[0].Args
	targets, _ := a["targets"].([]any)
	if len(targets) != 2 || a["pipe"] != true || a["verified"] != nil && a["verified"] != false {
		t.Errorf("grant_set = %v", a)
	}
	mustHave(t, rec.Body.String(), "Saved 2 grants")
	// A person who is no administrator cannot give the pipe.
	mustHave(t, post(t, s, pathAccessGrants+"/summary", ownerHeader, form).Body.String(), "Only an administrator can give the pipe.")
}

// A grant row: imported from Minion control (with whom it stands on), the
// pipe box, a tied grant whose terminal is gone (the warning, Tie to the
// terminal running now, Tie all), and Edit offers the pipe box only to an
// administrator.
func TestAccessPageGrantRowsOfTheOneModel(t *testing.T) {
	grants := ops.GrantListResult{Grants: []ops.Grant{
		{ID: "g1", SourceScope: "session", SourceWorkerID: "wW", SourceSession: "wb-3", SourceProof: ops.GrantProofClaimed, TargetWorkerID: "wL",
			Level: ops.GrantLevelControl, Authority: ops.GrantAuthorityAdmin, GrantedBy: "u-root", Revision: 1, Pipe: true, ConvertedFrom: "master",
			SourceWorkerName: "work", TargetWorkerName: "linux-pc", SourceOwner: "alice", TargetOwner: "alice", State: ops.GrantStateActive},
		{ID: "g2", SourceScope: "session", SourceWorkerID: "wW", SourceSession: "boss", SourceProof: ops.GrantProofVerified, TargetWorkerID: "wL",
			TargetSession: "shell", Level: ops.GrantLevelControl, Authority: ops.GrantAuthorityOwner, GrantedBy: "u-alice", Revision: 4,
			SourceWorkerName: "work", TargetWorkerName: "linux-pc", SourceOwner: "alice", TargetOwner: "alice", State: ops.GrantStateActive},
		{ID: "g3", SourceScope: "session", SourceWorkerID: "wW", SourceSession: "boss", SourceProof: ops.GrantProofVerified, TargetWorkerID: "wP",
			Level: ops.GrantLevelMessage, Authority: ops.GrantAuthorityOwner, GrantedBy: "u-alice", Revision: 2,
			SourceWorkerName: "work", TargetWorkerName: "phone", SourceOwner: "alice", TargetOwner: "alice", State: ops.GrantStateActive},
	}}
	m := oneMatrix(true)
	m.Sources = []ops.AccessSource{{WorkerID: "wW", WorkerName: "work", Owner: "alice", Session: "boss", Proof: ops.AccessProofVerified}}
	m.Targets = []ops.AccessTarget{{WorkerID: "wL", WorkerName: "linux-pc", Owner: "alice", Online: true, Session: "shell"}}
	m.Cells = []ops.AccessCell{{Source: 0, Target: 0, Granted: "message", Via: "g2", BlockedBy: ops.AccessBlockedSourceIncarnation}}
	f := newFakeOps().reply(ops.OpAccessMatrix, m).reply(ops.OpGrantList, grants).
		reply(ops.OpUsersList, ops.UsersListResult{Users: []ops.UserInfo{{ID: "u-root", Username: "root"}}}).
		reply(ops.OpGrantBind, ops.GrantSetResult{Outcome: ops.OutcomeDelivered}).reply(ops.OpGrantSet, ops.GrantSetResult{Outcome: ops.OutcomeDelivered})
	connect(t, f)
	s := adminServer(t)
	body := get(t, s, pathAccess, "X-Test-Session", adminHeader).Body.String()
	mustHave(t, body, `<span class="chip grant-imported" title="Imported from Minion control; it stands on root&#39;s administrator role.">imported from Minion control</span>`,
		`<span class="chip grant-perm">Pipe</span>`,
		"! This grant works only from one terminal, which is not running. Tie it to the terminal running now, or revoke it.",
		"! linux-pc shares no session now: this grant reaches nothing until it shares one.",
		`hx-post="/access/grants/tie"`, `id="grant-g2-tie">Tie to the terminal running now</button>`,
		`id="grant-g2-tie-all">Tie all 2 grants of boss</button>`,
		`<input type="hidden" name="pipe_offered" value="1">`, `id="grant-g1-pipe" value="1" data-needs-control checked> Pipe`)
	owner := get(t, s, pathAccess, "X-Test-Session", ownerHeader).Body.String()
	mustNotHave(t, owner, `name="pipe_offered"`, `id="grant-g1-pipe"`)

	// Tie one grant, then all of the session in one step.
	post(t, s, pathAccessGrants+"/tie", ownerHeader, url.Values{"id": {"g2"}, "if_revision": {"4"}})
	binds := f.called(ops.OpGrantBind)
	if len(binds) != 1 || binds[0].Args["id"] != "g2" || binds[0].Args["bind"] != true {
		t.Fatalf("grant_bind = %+v", binds)
	}
	rec := post(t, s, pathAccessGrants+"/tie-all", ownerHeader, url.Values{"id": {"g2"}, "if_revision": {"4"}})
	binds = f.called(ops.OpGrantBind)
	refs, _ := binds[len(binds)-1].Args["grants"].([]any)
	if len(binds) != 2 || len(refs) != 2 || !strings.Contains(rec.Body.String(), "Tied 2 grants of boss") {
		t.Fatalf("tie all = %+v, %s", binds, rec.Body)
	}
	// Edit by an owner sends no pipe member: the stored box stays.
	post(t, s, pathAccessGrants+"/set-level", adminHeader, url.Values{"id": {"g1"}, "if_revision": {"1"}, "level": {"control"},
		"flags": {"1"}, "pipe_offered": {"1"}})
	sets := f.called(ops.OpGrantSet)
	if len(sets) != 1 || sets[0].Args["pipe"] != false {
		t.Fatalf("an administrator's Edit without the box = %+v", sets)
	}
	post(t, s, pathAccessGrants+"/set-level", ownerHeader, url.Values{"id": {"g2"}, "if_revision": {"4"}, "level": {"control"}, "flags": {"1"}})
	sets = f.called(ops.OpGrantSet)
	if len(sets) != 2 || sets[1].Args["pipe"] != nil {
		t.Fatalf("an owner's Edit = %+v", sets)
	}
}

// Why? on the page: a whole Worker is a target, every failing check is
// marked, "Both ✘ have to be fixed.", the grants that cover the pair with
// what each gives, and the notes.
func TestAccessPageWhyForAWholeWorker(t *testing.T) {
	explain := ops.AccessExplainResult{
		Source: ops.AccessSource{WorkerID: "wW", WorkerName: "work", Owner: "alice", Session: "wb-3", Proof: ops.AccessProofClaimed},
		Target: ops.AccessTarget{WorkerID: "wL", WorkerName: "linux-pc", Owner: "alice", Online: true},
		Checks: []ops.AccessCheck{
			{ID: ops.AccessCheckCaller, State: ops.AccessCheckPass, Text: "the source session is named by its Worker (Claimed)"},
			{ID: ops.AccessCheckGrant, State: ops.AccessCheckFail, Code: ops.AccessCodeNoGrant, Text: "no grant covers linux-pc for wb-3 (wb-3 holds no grant at all)", Fix: "/access#add-access"},
			{ID: ops.AccessCheckAuthority, State: ops.AccessCheckSkip, Text: "not evaluated: no grant covers this pair"},
			{ID: ops.AccessCheckTime, State: ops.AccessCheckSkip, Text: "not evaluated: no grant covers this pair"},
			{ID: ops.AccessCheckSharing, State: ops.AccessCheckFail, Code: ops.AccessCodeNoSharedSession, Text: "linux-pc shares no session: a grant would reach nothing", Fix: "/workers/wL"},
			{ID: ops.AccessCheckWorkers, State: ops.AccessCheckPass, Text: "both Workers are approved and connected"},
			{ID: ops.AccessCheckPeople, State: ops.AccessCheckInfo, Text: "People and API keys is on for linux-pc. That is about persons in the browser or with an API key, not about wb-3."},
			{ID: ops.AccessCheckPreviewOnly, State: ops.AccessCheckUnknown, Text: "the target Worker decides this and does not report it"},
		},
		Grants: []ops.AccessGrantReach{{ID: "g9", SourceScope: "session", Level: "control", BlockedBy: ops.AccessBlockedNotShared,
			Proof: ops.AccessProofClaimed, Serves: "read, prompts, typing and the pipe", Pipe: true, AppsInstall: true, ConvertedFrom: "master"}},
		Notes: []string{"Install apps works on the Worker itself, without a shared session."},
	}
	d := Dashboard{Workers: []WorkerRow{{ID: "wW", Name: "work", Owner: "alice", Online: true}, {ID: "wL", Name: "linux-pc", Owner: "alice", Online: true}},
		Sessions: []SessionRow{{WorkerID: "wW", Worker: "work", Owner: "alice", Name: "wb-3"}}}
	f := newFakeOps().reply(ops.OpAccessMatrix, oneMatrix(true)).reply(ops.OpGrantList, ops.GrantListResult{}).reply(ops.OpAccessExplain, explain)
	connect(t, f)
	s, _ := listServer(t, d, d)
	body := get(t, s, pathAccess+"?source=wW%7Cwb-3&target=wL%7C", "X-Test-Session", adminHeader).Body.String()
	calls := f.called(ops.OpAccessExplain)
	if len(calls) != 1 || calls[0].Args["target_worker_id"] != "wL" || calls[0].Args["target_session"] != nil && calls[0].Args["target_session"] != "" {
		t.Fatalf("explain = %+v", calls)
	}
	why := whyPart(t, body)
	mustHave(t, why, `<option value="wL|" selected>linux-pc (the whole Worker)</option>`,
		`autofocus>Why can wb-3 on work not reach linux-pc?</h3>`,
		`<li class="access-why-fail access-why-blocking" data-check="grant" data-state="fail" data-code="no_grant">`,
		`<li class="access-why-fail access-why-blocking" data-check="sharing" data-state="fail" data-code="no_shared_session">`,
		`<a class="access-why-fix" href="/access#add-access">Fix this</a>`, `<a class="access-why-fix" href="/workers/wL">Fix this</a>`,
		`<p class="access-why-all"><strong>Both ✘ have to be fixed.</strong></p>`,
		`<li class="access-why-info" data-check="people" data-state="info"`, `<span class="access-why-id">People</span>`,
		`<p class="access-why-note">i Install apps works on the Worker itself, without a shared session.</p>`,
		`<li data-grant="g9"><span class="access-why-grant-level">Control</span> <span class="chip">◇ Claimed</span> <span class="chip grant-imported">imported from Minion control</span> <span class="access-why-grant-reach">gives nothing now: the session is not shared</span> <span class="muted">install apps, pipe</span> <span class="muted">serves read, prompts, typing and the pipe</span></li>`)
	if strings.Count(why, "access-why-first") != 1 {
		t.Error("exactly one check is the first blocker")
	}
}
