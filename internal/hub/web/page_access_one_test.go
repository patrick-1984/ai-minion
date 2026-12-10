package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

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
				Sessions: []string{"boss", "wb-3"}, PeopleAndKeys: true, GrantsOut: 1},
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
		// An administrator opens the sharing of a Worker in the All users
		// scope, where a Worker of another owner is found.
		`! linux-pc shares no session: no session of another Worker can read or type on it until it shares one. <a href="/workers/wL?scope=all">Open sharing of linux-pc</a>`,
		`! No grant reaches linux-pc. <a href="/access?to=wL#add-access">Add access to linux-pc</a>`,
		`"People and API keys" is about persons: the browser, and the command line or MCP with an API key. It never lets a session in.`)
	mustNotHave(t, body, "No grant reaches phone", "No grant reaches work", "phone shares no session", "This Hub still runs on the old rules")
	// Anyone else reads the switch.
	user := get(t, s, pathAccess, "X-Test-Session", ownerHeader).Body.String()
	mustHave(t, user, `<span class="access-people-state">may use its sessions</span>`, `<span class="access-people-state">off</span>`,
		`<a href="/workers/wL">Open sharing of linux-pc</a>`)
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
	// On a converted Hub Minion control is no page for anyone: a signed-in
	// person who is no administrator lands on the Workers of Access too.
	if rec := get(t, s, pathMinionControl, "X-Test-Session", userHeader); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/access#workers" {
		t.Errorf("a user's GET %s = %d to %q, want 303 to /access#workers", pathMinionControl, rec.Code, rec.Header().Get("Location"))
	}
	// The legacy page of a Hub on the old rules stays for administrators.
	connect(t, newFakeOps().reply(ops.OpAccessMatrix, oneMatrix(false)).reply(ops.OpControlList, ops.ControlListResult{}))
	s = adminServer(t)
	if rec := get(t, s, pathMinionControl, "X-Test-Session", adminHeader); rec.Code != http.StatusOK {
		t.Errorf("Minion control on the old rules = %d", rec.Code)
	}
	if rec := get(t, s, pathMinionControl, "X-Test-Session", userHeader); rec.Code != http.StatusNotFound {
		t.Errorf("a user's Minion control on the old rules = %d, want 404", rec.Code)
	}
}

// Add access: the Verified box for one session, the pipe box for an
// administrator on a converted Hub only, several target Workers with what each
// shares, the warnings of the summary, and what is sent to grant_set.
func TestAccessPageAddAccessForm(t *testing.T) {
	// The choices come from the Workers of the matrix: boss, which the
	// session list of the dashboard leaves out (as it does every session of a
	// Worker whose People and API keys are off), is still a choice, and work
	// shares 2 sessions. The dashboard only adds session codes and the
	// Android flag.
	d := Dashboard{Workers: []WorkerRow{{ID: "wW", Name: "work", Owner: "alice", Online: true}, {ID: "wL", Name: "linux-pc", Owner: "alice", Online: true, Android: true},
		{ID: "wP", Name: "phone", Owner: "alice", Android: true}},
		Sessions: []SessionRow{{WorkerID: "wW", Worker: "work", Owner: "alice", Name: "wb-3", Code: "3-1"}}}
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
		`<span class="muted grant-shares">(shares 2 sessions)</span>`, `id="grant-add-to-wP" value="wP" data-android="phone">`,
		`<option value="wW|wb-3">3-1 · wb-3</option>`, `<option value="wW|boss">boss</option>`,
		`<input type="checkbox" name="pipe" id="grant-add-pipe" value="1" data-needs-control disabled> Pipe`)
	mustNotHave(t, get(t, s, pathAccess, "X-Test-Session", ownerHeader).Body.String(), `name="pipe"`)

	form := url.Values{"source_scope": {"session"}, "source_session": {"wW|wb-3"}, "target_scope": {"worker"},
		"target_workers": {"wL", "wP"}, "level": {"control"}, "apps_install": {"1"}}
	sum := post(t, s, pathAccessGrants+"/summary", adminHeader, form).Body.String()
	mustHave(t, sum, "linux-pc shares no session now. The grant is saved and reaches nothing until linux-pc shares a session.",
		"phone is offline: what it shares is not known.", "Install apps works without a shared session.")
	// A grant tied to a terminal installs through the verified path, which
	// needs a shared session of the target: no such promise.
	form.Set("verified", "1")
	sum = post(t, s, pathAccessGrants+"/summary", adminHeader, form).Body.String()
	mustHave(t, sum, "linux-pc shares no session now.")
	mustNotHave(t, sum, "Install apps works without a shared session.")
	form.Del("verified")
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
			SourceWorkerName: "work", TargetWorkerName: "linux-pc", SourceOwner: "alice", TargetOwner: "alice", State: ops.GrantStateActive,
			TerminalReady: true},
		{ID: "g3", SourceScope: "session", SourceWorkerID: "wW", SourceSession: "boss", SourceProof: ops.GrantProofVerified, TargetWorkerID: "wP",
			Level: ops.GrantLevelMessage, Authority: ops.GrantAuthorityOwner, GrantedBy: "u-alice", Revision: 2,
			SourceWorkerName: "work", TargetWorkerName: "phone", SourceOwner: "alice", TargetOwner: "alice", State: ops.GrantStateActive,
			TerminalReady: true},
		// Tied, and its terminal runs: nothing to tie, whatever the matrix says.
		{ID: "g4", SourceScope: "session", SourceWorkerID: "wW", SourceSession: "boss", SourceProof: ops.GrantProofVerified, TargetWorkerID: "wP",
			TargetSession: "notes", Level: ops.GrantLevelView, Authority: ops.GrantAuthorityOwner, GrantedBy: "u-alice", Revision: 7,
			SourceWorkerName: "work", TargetWorkerName: "phone", SourceOwner: "alice", TargetOwner: "alice", State: ops.GrantStateActive,
			TerminalRunning: true},
		// Tied, its terminal is gone and no other one runs: no Tie button.
		{ID: "g5", SourceScope: "session", SourceWorkerID: "wW", SourceSession: "lead", SourceProof: ops.GrantProofVerified, TargetWorkerID: "wP",
			Level: ops.GrantLevelView, Authority: ops.GrantAuthorityOwner, GrantedBy: "u-alice", Revision: 3,
			SourceWorkerName: "work", TargetWorkerName: "phone", SourceOwner: "alice", TargetOwner: "alice", State: ops.GrantStateActive},
		// From every shared session of a Worker: no Why? (no named source).
		{ID: "g6", SourceScope: "worker", SourceWorkerID: "wW", TargetWorkerID: "wP", Level: ops.GrantLevelView, Authority: ops.GrantAuthorityOwner,
			Revision: 1, SourceWorkerName: "work", TargetWorkerName: "phone", SourceOwner: "alice", TargetOwner: "alice", State: ops.GrantStateActive,
			ExpiresAt: ptrTime(time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC))},
	}}
	m := oneMatrix(true)
	m.Sources = []ops.AccessSource{{WorkerID: "wW", WorkerName: "work", Owner: "alice", Session: "boss", Proof: ops.AccessProofVerified}}
	m.Targets = []ops.AccessTarget{{WorkerID: "wL", WorkerName: "linux-pc", Owner: "alice", Online: true, Session: "shell"},
		{WorkerID: "wP", WorkerName: "phone", Owner: "alice", Session: "notes"}}
	// The matrix credits g2 with nothing that names its terminal, and g4 with
	// "not running": the row follows grant_list, not the cell.
	m.Cells = []ops.AccessCell{{Source: 0, Target: 0, Granted: "message", Via: "g2", BlockedBy: ops.AccessBlockedWorkerOffline},
		{Source: 0, Target: 1, Granted: "view", Via: "g4", BlockedBy: ops.AccessBlockedSourceIncarnation}}
	f := newFakeOps().reply(ops.OpAccessMatrix, m).reply(ops.OpGrantList, grants).
		reply(ops.OpUsersList, ops.UsersListResult{Users: []ops.UserInfo{{ID: "u-root", Username: "root"}}}).
		reply(ops.OpGrantBind, ops.GrantSetResult{Outcome: ops.OutcomeDelivered}).reply(ops.OpGrantSet, ops.GrantSetResult{Outcome: ops.OutcomeDelivered})
	connect(t, f)
	s := adminServer(t)
	body := get(t, s, pathAccess, "X-Test-Session", adminHeader).Body.String()
	row := func(body, id string) string {
		t.Helper()
		_, r, ok := strings.Cut(body, `<tr id="grant-`+id+`"`)
		if !ok {
			t.Fatalf("no row %s", id)
		}
		r, _, _ = strings.Cut(r, "</tr>")
		return r
	}
	mustHave(t, body, `<span class="chip grant-imported" title="Imported from Minion control; it stands on root&#39;s administrator role.">imported from Minion control</span>`,
		`<span class="chip grant-perm">Pipe</span>`,
		"! linux-pc shares no session now: this grant reaches nothing until it shares one.",
		`<input type="hidden" name="pipe_offered" value="1">`, `id="grant-g1-pipe" value="1" data-needs-control checked> Pipe`)
	g2 := row(body, "g2")
	mustHave(t, g2, "! This grant works only from one terminal, which is not running. Tie it to the terminal running now, or revoke it.",
		`hx-post="/access/grants/tie"`, `id="grant-g2-tie">Tie to the terminal running now</button>`,
		// Tie all sends exactly the grants and revisions the list shows.
		`<input type="hidden" name="source_session" value="boss"><input type="hidden" name="grant" value="g2@4"><input type="hidden" name="grant" value="g3@2">`,
		`id="grant-g2-tie-all">Tie all 2 grants of boss</button>`)
	mustNotHave(t, row(body, "g4"), "grant-warn", "/access/grants/tie")
	mustHave(t, row(body, "g5"), "! This grant works only from one terminal, which is not running, and no other prepared terminal of lead runs now.")
	mustNotHave(t, row(body, "g5"), "/access/grants/tie")
	// Why? where both ends are seen: a session to a session, a session to a
	// whole Worker; not from every shared session of a Worker.
	mustHave(t, g2, `<a href="/access?source=wW%7Cboss&amp;target=wL%7Cshell#why" class="grant-why" id="grant-g2-why">Why?</a>`)
	mustHave(t, row(body, "g1"), `<a href="/access?source=wW%7Cwb-3&amp;target=wL%7C#why" class="grant-why" id="grant-g1-why">Why?</a>`)
	mustNotHave(t, row(body, "g6"), "grant-why")
	// Edit offers Until and the note: keep (with the end it keeps) or no end
	// for a grant with an end, no end for one without.
	mustHave(t, row(body, "g6"), `<input type="radio" name="until" value="keep" checked> Keep: 2 Jan 2027</label>`,
		`<input type="radio" name="until" value="none"> No end</label>`, `<input type="radio" name="until" value="30"> 30 days</label>`,
		`<input type="text" name="note" id="grant-g6-note" maxlength="200" value="" autocomplete="off"></label><input type="hidden" name="note_offered" value="1">`)
	mustHave(t, row(body, "g1"), `<input type="radio" name="until" value="keep" checked> No end</label>`)
	mustNotHave(t, row(body, "g1"), `value="none"`)
	owner := get(t, s, pathAccess, "X-Test-Session", ownerHeader).Body.String()
	mustNotHave(t, owner, `name="pipe_offered"`, `id="grant-g1-pipe"`)
	mustHave(t, row(owner, "g2"), `id="grant-g2-why">Why?</a>`)
	// A list of one Worker says that Tie all ties the grants it shows.
	mustHave(t, get(t, s, pathAccess+"?worker=wW", "X-Test-Session", ownerHeader).Body.String(), `id="grant-g2-tie-all">Tie the 2 grants of boss shown here</button>`)

	// A row answered alone (after an action on it) offers no Tie all: its
	// batch would come from a list the page does not show.
	shown := post(t, s, pathAccessGrants+"/show", ownerHeader, url.Values{"id": {"g2"}}).Body.String()
	mustHave(t, shown, `id="grant-g2-tie">Tie to the terminal running now</button>`)
	mustNotHave(t, shown, "tie-all")
	// Also a row answered for a refused (stale) Edit.
	stale := post(t, s, pathAccessGrants+"/set-level", ownerHeader, url.Values{"id": {"g2"}, "if_revision": {"99"}, "level": {"view"}}).Body.String()
	mustHave(t, stale, `<tr id="grant-g2"`)
	mustNotHave(t, stale, "tie-all")
	// Tie one grant, then all of the session in one step.
	post(t, s, pathAccessGrants+"/tie", ownerHeader, url.Values{"id": {"g2"}, "if_revision": {"4"}})
	binds := f.called(ops.OpGrantBind)
	if len(binds) != 1 || binds[0].Args["id"] != "g2" || binds[0].Args["bind"] != true {
		t.Fatalf("grant_bind = %+v", binds)
	}
	lists := len(f.called(ops.OpGrantList))
	tieAll := url.Values{"id": {"g2"}, "source_session": {"boss"}, "grant": {"g2@4", "g3@2"}}
	rec := post(t, s, pathAccessGrants+"/tie-all", ownerHeader, tieAll)
	binds = f.called(ops.OpGrantBind)
	refs, _ := binds[len(binds)-1].Args["grants"].([]any)
	if len(binds) != 2 || fmt.Sprint(refs) != "[map[id:g2 if_revision:4] map[id:g3 if_revision:2]]" || !strings.Contains(rec.Body.String(), "Tied 2 grants of boss") {
		t.Fatalf("tie all = %+v, %s", binds, rec.Body)
	}
	if n := len(f.called(ops.OpGrantList)); n != lists {
		t.Errorf("tie all read the grants again (%d grant_list calls)", n-lists)
	}
	// A stale batch is refused as a whole: the page says so and reloads the
	// list to review.
	f.on(ops.OpGrantBind, func(map[string]any) (any, error) {
		return nil, &OpError{Status: http.StatusConflict, Code: "conflict", Message: "the grant was changed meanwhile; reload and decide again"}
	})
	rec = post(t, s, pathAccessGrants+"/tie-all", ownerHeader, tieAll)
	mustHave(t, rec.Body.String(), "Nothing was changed: at least one of these grants changed after the list was shown. The list now shows the current grants: review them, then tie them again.")
	if rec.Header().Get("HX-Trigger") != grantsChangedEvent {
		t.Errorf("a stale batch does not reload the list: %v", rec.Header())
	}
	// A button without revisions sends nothing.
	before := len(f.called(ops.OpGrantBind))
	mustHave(t, post(t, s, pathAccessGrants+"/tie-all", ownerHeader, url.Values{"id": {"g2"}, "grant": {"g2"}}).Body.String(), "Nothing was changed")
	if len(f.called(ops.OpGrantBind)) != before {
		t.Error("tie all without revisions called grant_bind")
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
	// An administrator sets an end and a note on an imported grant, checked
	// against the revision the row showed.
	post(t, s, pathAccessGrants+"/set-level", adminHeader, url.Values{"id": {"g1"}, "if_revision": {"1"}, "level": {"control"},
		"flags": {"1"}, "until": {"30"}, "note_offered": {"1"}, "note": {"  ends with the migration  "}})
	sets = f.called(ops.OpGrantSet)
	a := sets[len(sets)-1].Args
	end, err := time.Parse(time.RFC3339, fmt.Sprint(a["expires_at"]))
	if len(sets) != 3 || err != nil || time.Until(end) < 29*24*time.Hour || time.Until(end) > 31*24*time.Hour ||
		a["note"] != "ends with the migration" || a["if_revision"] != float64(1) || a["id"] != "g1" {
		t.Fatalf("Until 30 days = %+v", a)
	}
	// Keep keeps the stored end and the note; No end removes the end.
	post(t, s, pathAccessGrants+"/set-level", ownerHeader, url.Values{"id": {"g6"}, "if_revision": {"1"}, "level": {"view"}, "flags": {"1"}, "until": {"keep"}})
	post(t, s, pathAccessGrants+"/set-level", ownerHeader, url.Values{"id": {"g6"}, "if_revision": {"1"}, "level": {"view"}, "flags": {"1"}, "until": {"none"}})
	sets = f.called(ops.OpGrantSet)
	if len(sets) != 5 || sets[3].Args["expires_at"] != "2027-01-02T03:04:05.000Z" || sets[4].Args["expires_at"] != nil {
		t.Fatalf("keep / no end = %+v / %+v", sets[3].Args, sets[4].Args)
	}
	// A widening change carries Until and the note to its second step.
	confirm := post(t, s, pathAccessGrants+"/set-level", ownerHeader, url.Values{"id": {"g6"}, "if_revision": {"1"}, "level": {"control"}, "flags": {"1"},
		"until": {"7"}, "note_offered": {"1"}, "note": {"for the week"}}).Body.String()
	if n := len(f.called(ops.OpGrantSet)); n != 5 {
		t.Fatalf("a widening change was saved without the second step (%d grant_set calls)", n)
	}
	mustHave(t, confirm, "for 7 days.", `<input type="hidden" name="until" value="7">`,
		`<input type="hidden" name="note_offered" value="1"><input type="hidden" name="note" value="for the week">`)
}

func ptrTime(t time.Time) *ops.Timestamp {
	ts := ops.Timestamp(t)
	return &ts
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
		`<a class="access-why-fix" href="/access#add-access">Fix this</a>`, `<a class="access-why-fix" href="/workers/wL?scope=all">Fix this</a>`,
		`<p class="access-why-all"><strong>Both ✘ have to be fixed.</strong></p>`,
		`<li class="access-why-info" data-check="people" data-state="info"`, `<span class="access-why-id">People</span>`,
		`<p class="access-why-note">i Install apps works on the Worker itself, without a shared session.</p>`,
		`<li data-grant="g9"><span class="access-why-grant-level">Control</span> <span class="chip">◇ Claimed</span> <span class="chip grant-imported">imported from Minion control</span> <span class="access-why-grant-reach">gives nothing now: the session is not shared</span> <span class="muted">install apps, pipe</span> <span class="muted">serves read, prompts, typing and the pipe</span></li>`)
	if strings.Count(why, "access-why-first") != 1 {
		t.Error("exactly one check is the first blocker")
	}
}

// One builder of Why? links: a named source session and a target session
// or whole Worker, only where the viewer sees both ends (gate finding C10).
func TestWhyLinkOnlyWhereTheViewerSeesBothEnds(t *testing.T) {
	bob, admin := whyViewer{User: "bob"}, whyViewer{Admin: true, User: "root"}
	mine := whyEnd{WorkerID: "w1", Session: "s", Owner: "bob"}
	carols := whyEnd{WorkerID: "w3", Session: "x", Owner: "carol"}
	masked := whyEnd{WorkerID: "w3", Session: "a session of carol", Owner: "carol", Masked: true}
	for i, c := range []struct {
		v       whyViewer
		src, tg whyEnd
		want    string
	}{
		{bob, mine, whyEnd{WorkerID: "w2", Session: "t", Owner: "bob"}, "/access?source=w1%7Cs&target=w2%7Ct#why"},
		{bob, mine, whyEnd{WorkerID: "w2", Owner: "bob"}, "/access?source=w1%7Cs&target=w2%7C#why"},
		{bob, mine, whyEnd{WorkerID: "w3", Owner: "carol"}, ""},
		{bob, mine, masked, ""},
		{bob, carols, mine, ""},
		{bob, whyEnd{WorkerID: "w1", Owner: "bob"}, whyEnd{WorkerID: "w2", Owner: "bob"}, ""},
		{admin, carols, whyEnd{WorkerID: "w2", Owner: "bob"}, "/access?source=w3%7Cx&target=w2%7C#why"},
		{admin, masked, mine, ""},
		{admin, mine, masked, ""},
		{whyViewer{}, mine, mine, ""},
	} {
		if got := c.v.whyLink(c.src, c.tg); got != c.want {
			t.Errorf("%d: %q, want %q", i, got, c.want)
		}
	}
	// A grant row asks the same builder: a masked end, another owner's
	// whole Worker or a source of a whole Worker is no link.
	g := GrantRow{Viewer: "bob", Grant: ops.Grant{SourceScope: "session", SourceWorkerID: "w1", SourceSession: "s", SourceOwner: "bob",
		TargetWorkerID: "w3", TargetOwner: "carol"}}
	if g.WhyURL() != "" {
		t.Errorf("a grant to a Worker of another owner links %q", g.WhyURL())
	}
	g.TargetOwner = "bob"
	if g.WhyURL() != "/access?source=w1%7Cs&target=w3%7C#why" {
		t.Errorf("a grant to a whole Worker of bob links %q", g.WhyURL())
	}
	g.SourceMasked = true
	if g.WhyURL() != "" {
		t.Errorf("a masked source links %q", g.WhyURL())
	}
	g.SourceMasked, g.SourceScope = false, "worker"
	if g.WhyURL() != "" {
		t.Errorf("a source of a whole Worker links %q", g.WhyURL())
	}
}
