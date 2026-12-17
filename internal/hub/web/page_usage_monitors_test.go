package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func TestUsageMonitorOwnerControlsAndSignInAlert(t *testing.T) {
	active := ops.UsageSession{
		ID: ops.UsageID("session", "monitor"), Name: "Research", Harness: "claude",
		AuthMode: "subscription", Provider: "Anthropic", AccountID: ops.UsageID("account", "monitor"),
		MonitorBinding: ops.UsageID("binding", "monitor"),
	}
	row := ops.UsageSessionRow{WorkerID: onbWorkerID, UsageSession: active}
	api := row
	api.ID, api.Name, api.AuthMode = ops.UsageID("session", "api"), "Gateway", "api"
	old := row
	old.ID, old.Name, old.WorkerID = ops.UsageID("session", "old"), "Legacy", onbWorker2ID
	foreign := row
	foreign.ID, foreign.Name, foreign.WorkerID = ops.UsageID("session", "foreign"), "Foreign", "foreign-worker"
	otherHarness := row
	otherHarness.ID, otherHarness.Name, otherHarness.Harness = ops.UsageID("session", "unsupported"), "Other harness", "gemini"
	endedAt := onbNow.UnixMilli()
	ended := row
	ended.ID, ended.Name, ended.StoppedAt = ops.UsageID("session", "ended"), "Ended", &endedAt

	savedID := ops.UsageID("session", "saved")
	saved := ops.UsageMonitor{WorkerID: onbWorkerID, SessionID: savedID, Name: "Saved <plan>", Status: "offline",
		Revision: onbInviteID, LoginRequired: true, LastCheck: endedAt, LastEvidence: endedAt, LastPrompt: endedAt}
	monitorEnded := ops.UsageMonitor{WorkerID: onbWorkerID, SessionID: ended.ID, Name: ended.Name, Status: "ended", Revision: onbInviteID}
	f := usagePageFixtures().
		reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{
			{ID: onbWorkerID, Name: "Workstation", OwnerID: onbUserID, Online: true, Features: []string{proto.FeatureUsageMonitorV1}},
			{ID: onbWorker2ID, Name: "Old Worker", OwnerID: onbUserID, Online: true},
			{ID: foreign.WorkerID, Name: "Other user's Worker", OwnerID: otherUserID, Online: true},
		}}).
		on(ops.OpUsageList, func(args map[string]any) (any, error) {
			rows := ops.UsageListResult{Monitors: []ops.UsageMonitor{saved, monitorEnded}}
			if args["section"] == "sessions" {
				rows.Sessions = []ops.UsageSessionRow{row, api, old, ended, foreign, otherHarness}
			}
			return rows, nil
		})
	connect(t, f)
	srv := onbAdmin(t)
	res := onbGet(t, srv, "/usage?view=sessions")
	if res.Code != http.StatusOK {
		t.Fatalf("Sessions: HTTP %d: %s", res.Code, res.Body)
	}
	body := res.Body.String()
	mustHave(t, body,
		"Subscription sign-in required", "Saved &lt;plan&gt;", "Workstation", "Session ended",
		"Other monitored sessions", "Last quota reading", "Last refresh attempt",
		"about every five minutes", "past 15 minutes", "consume quota for the conversation context", ops.UsageMonitorPrompt,
		"May send a short refresh prompt to this Claude Code session",
		"Passive tracking for API keys and custom endpoints. Automatic quota checks, refresh prompts and sign-in alerts are unavailable.",
		"Passive tracking on this Worker version. Update the Worker and select the session again for guarded refresh and sign-in checks.",
		`name="monitor_account" value="`+active.AccountID+`"`,
		`name="monitor_binding" value="`+active.MonitorBinding+`"`,
		`name="monitor_revision" value="`+saved.Revision+`"`,
		`hx-trigger="every 60s" hx-swap="none"`, `#usage-monitor-`+saved.SessionID+`:innerHTML`,
		`hx-select-oob="#usage-monitor-alerts:innerHTML"`)
	if got := strings.Count(body, "Mark for monitoring"); got != 3 {
		t.Errorf("mark buttons = %d, want one each for the current subscription, key and legacy sessions", got)
	}
	if got := strings.Count(body, "Stop monitoring"); got != 2 {
		t.Errorf("stop buttons = %d, want one each for the ended and saved sessions", got)
	}
	if strings.Contains(body, `name="monitor_session" value="`+foreign.ID) {
		t.Error("administrator can mark another user's session")
	}
	if strings.Contains(body, `name="monitor_session" value="`+otherHarness.ID) {
		t.Error("owner can mark an unsupported harness")
	}
	for _, id := range []string{active.AccountID, active.MonitorBinding, savedID, saved.Revision} {
		if strings.Contains(body, ">"+id+"<") {
			t.Errorf("opaque monitor field rendered as visible text: %s", id)
		}
	}
	if strings.Contains(body, "hx-confirm") {
		t.Error("monitor designation added a second confirmation")
	}
	if problems := htmxInheritProblems(t, body); len(problems) > 0 {
		t.Errorf("invalid htmx inheritance: %v", problems)
	}

	for _, view := range []string{"overview", "accounts", "workers", "events", "history"} {
		res := onbGet(t, srv, "/usage?view="+view)
		if res.Code != http.StatusOK {
			t.Fatalf("%s: HTTP %d", view, res.Code)
		}
		mustHave(t, res.Body.String(), "Subscription sign-in required", "Saved &lt;plan&gt;", `hx-select-oob="#usage-monitor-alerts:innerHTML"`)
	}
	acting := onbServer(t, onbSessions{role: authz.RoleAdmin, target: "alice"})
	res = onbGet(t, acting, "/usage?view=sessions")
	if res.Code != http.StatusOK {
		t.Fatalf("act-as Sessions: HTTP %d", res.Code)
	}
	for _, private := range []string{"Subscription sign-in required", "Saved &lt;plan&gt;", "/usage/monitor"} {
		if strings.Contains(res.Body.String(), private) {
			t.Errorf("act-as rendered private control or designation: %q", private)
		}
	}
	saved.LoginRequired = false
	saved.Status = "unavailable"
	res = onbGet(t, srv, "/usage?view=sessions")
	mustHave(t, res.Body.String(), "Refresh check unavailable", `id="usage-monitor-alerts" aria-live="polite"></div>`)
	if strings.Contains(res.Body.String(), "Subscription sign-in required") {
		t.Error("unavailable check manufactured a sign-in warning")
	}
}

func TestUsageMonitorPostSendsOnlyDesignation(t *testing.T) {
	sessionID := ops.UsageID("session", "monitor")
	account := ops.UsageID("account", "monitor")
	binding := ops.UsageID("binding", "monitor")
	f := usagePageFixtures().on(ops.OpUsageMonitorSet, func(args map[string]any) (any, error) {
		if args["revision"] == onbWorker2ID {
			return nil, &OpError{Status: http.StatusConflict, Message: "This monitor changed. Reload the Usage page."}
		}
		return ops.UsageMonitorSetResult{Enabled: args["enabled"] == true}, nil
	})
	connect(t, f)
	srv := onbUser(t)
	form := url.Values{
		"for_user": {onbUserID}, "view": {"sessions"}, "filter_worker": {onbWorkerID}, "filter_bucket": {"unassigned"},
		"monitor_worker": {onbWorkerID}, "monitor_session": {sessionID}, "monitor_action": {"enable"},
		"monitor_account": {account}, "monitor_binding": {binding},
	}
	const path = "/usage/monitor"
	wantRedirect := "/usage?bucket=unassigned&view=sessions&worker=" + onbWorkerID
	res := onbPost(t, srv, path, form)
	if got := res.Header().Get("HX-Redirect"); got != wantRedirect {
		t.Fatalf("mark redirect = %q, want %q; response %s", got, wantRedirect, res.Body)
	}
	form.Set("monitor_action", "disable")
	form.Set("monitor_revision", onbInviteID)
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res = httptest.NewRecorder()
	srv.ServeHTTP(res, req)
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != wantRedirect {
		t.Fatalf("stop without htmx = %d %q", res.Code, res.Header().Get("Location"))
	}
	calls := f.called(ops.OpUsageMonitorSet)
	want := []map[string]any{
		{"worker_id": onbWorkerID, "session_id": sessionID, "account_id": account, "binding": binding, "enabled": true},
		{"worker_id": onbWorkerID, "session_id": sessionID, "revision": onbInviteID, "enabled": false},
	}
	if len(calls) != 2 || !reflect.DeepEqual(calls[0].Args, want[0]) || !reflect.DeepEqual(calls[1].Args, want[1]) || f.total() != 2 {
		t.Fatalf("monitor actions should call only the typed designation operation: %+v", calls)
	}

	form.Set("monitor_revision", onbWorker2ID)
	res = onbPost(t, srv, path, form)
	mustHave(t, res.Body.String(), `role="alert"`, "This monitor changed. Reload the Usage page.")
	if res.Header().Get("HX-Redirect") != "" {
		t.Fatal("stale removal redirected as if successful")
	}
	acting := onbServer(t, onbSessions{role: authz.RoleAdmin, target: "alice"})
	form.Set("for_user", adminUserID)
	res = onbPost(t, acting, path, form)
	mustHave(t, res.Body.String(), "your own signed-in account")
	form.Set("for_user", onbUserID)
	form.Set("monitor_action", "")
	res = onbPost(t, srv, path+"?monitor_action=enable", form)
	mustHave(t, res.Body.String(), "Choose whether to mark or stop monitoring")
	form.Set("for_user", otherUserID)
	form.Set("monitor_action", "enable")
	res = onbPost(t, srv, path, form)
	mustHave(t, res.Body.String(), "The signed-in account changed.")
	if f.total() != 3 {
		t.Fatalf("rejected form attempted a new operation: %+v", f.called(ops.OpUsageMonitorSet))
	}
}

func TestUsageMonitorRetiredSelectionDoesNotAskForSignIn(t *testing.T) {
	for _, status := range []string{"changed", "reselect", "forbidden", "ended", "paused"} {
		m := ops.UsageMonitor{SessionID: ops.UsageID("old"), Name: "Old selection", Revision: onbInviteID,
			WorkerID: onbWorkerID, Status: status, LoginRequired: true}
		v := newUsageMonitors(true, onbUserID, []ops.WorkerInfo{{ID: onbWorkerID, OwnerID: onbUserID}}, ops.UsageListResult{Monitors: []ops.UsageMonitor{m}})
		if len(v.OtherMonitors) != 1 || len(v.MonitorAlerts) != 0 || v.OtherMonitors[0].StatusLabel() == "Sign in again" {
			t.Fatalf("retired %s selection prompted for credentials", status)
		}
	}
}
