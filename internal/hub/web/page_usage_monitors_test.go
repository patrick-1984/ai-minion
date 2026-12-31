package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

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
	res := onbGet(t, srv, "/usage?view=monitors")
	if res.Code != http.StatusOK {
		t.Fatalf("Sessions: HTTP %d: %s", res.Code, res.Body)
	}
	body := res.Body.String()
	mustHave(t, body,
		"Subscription sign-in required", "Saved &lt;plan&gt;", "Workstation", "Session ended",
		`id="usage-monitored-h">Sessions`, "Last quota reading", "Last refresh attempt",
		"about every five minutes", "past 15 minutes", "one isolated Haiku turn", ops.UsageMonitorPrompt,
		"Native checks only. Update the Linux Worker for isolated Haiku checks.",
		"Passive tracking for API keys and custom endpoints. Automatic quota checks, refresh prompts and sign-in alerts are unavailable.",
		"Passive tracking on this Worker version. Update the Worker and select the session again for guarded refresh and sign-in checks.",
		`name="monitor_account" value="`+active.AccountID+`"`,
		`name="monitor_binding" value="`+active.MonitorBinding+`"`,
		`name="monitor_revision" value="`+saved.Revision+`"`,
		`usage-monitor-changed from:body`, `id="usage-saved-monitors"`,
		`hx-select-oob="#usage-monitor-alerts:innerHTML"`)
	if got := strings.Count(body, `data-control="start-monitor">Manage`); got != 3 {
		t.Errorf("mark buttons = %d, want one each for the current subscription, key and legacy sessions", got)
	}
	if got := strings.Count(body, `data-control="stop-monitor"`); got != 2 {
		t.Errorf("withdrawal buttons = %d, want one each for the ended and saved sessions", got)
	}
	mustHave(t, body, "Stop managing", `data-control="stop-monitor">Remove`)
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
	res = onbGet(t, srv, "/usage?view=monitors")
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

// A monitor names its account like the session it watches, which can know the
// name from a Worker of somebody else.
func TestUsageMonitorTakesTheAccountNameOfItsSession(t *testing.T) {
	account := ops.UsageID("named account")
	row := ops.UsageSessionRow{WorkerID: onbWorkerID, AccountAlias: "Team plan",
		UsageSession: ops.UsageSession{ID: ops.UsageID("named"), Name: "editor", Harness: "claude", AccountID: account}}
	for id, want := range map[string]string{account: "Team plan", ops.UsageID("other account"): ""} {
		m := ops.UsageMonitor{SessionID: row.ID, Name: row.Name, WorkerID: onbWorkerID, AccountID: id, Status: "fresh"}
		v := newUsageMonitors(true, onbUserID, []ops.WorkerInfo{{ID: onbWorkerID, OwnerID: onbUserID}},
			ops.UsageListResult{Monitors: []ops.UsageMonitor{m}, Sessions: []ops.UsageSessionRow{row}}, nil)
		if len(v.SavedMonitors) != 1 || v.SavedMonitors[0].AccountAlias != want {
			t.Fatalf("monitors %+v, want the name %q", v.SavedMonitors, want)
		}
	}
}

func TestUsageMonitorRetiredSelectionDoesNotAskForSignIn(t *testing.T) {
	for _, status := range []string{"changed", "reselect", "forbidden", "ended", "paused"} {
		m := ops.UsageMonitor{SessionID: ops.UsageID("old"), Name: "Old selection", Revision: onbInviteID,
			WorkerID: onbWorkerID, Status: status, LoginRequired: true}
		v := newUsageMonitors(true, onbUserID, []ops.WorkerInfo{{ID: onbWorkerID, OwnerID: onbUserID}}, ops.UsageListResult{Monitors: []ops.UsageMonitor{m}}, nil)
		if len(v.SavedMonitors) != 1 || len(v.MonitorAlerts) != 0 || v.SavedMonitors[0].StatusLabel() == "Sign in again" {
			t.Fatalf("retired %s selection prompted for credentials", status)
		}
		if status == "paused" && (v.SavedMonitors[0].StatusHint() != "Select again" || !strings.Contains(v.SavedMonitors[0].StatusHelp(), "Remove this saved monitor")) {
			t.Fatal("paused monitor did not explain how to choose the session again")
		}
	}
}

func TestUsageMonitorResumeCurrentSelection(t *testing.T) {
	worker := ops.WorkerInfo{ID: onbWorkerID, Name: "Workstation", OwnerID: onbUserID, Online: true,
		Ops: []string{ops.OpWorkerUsage}, Features: []string{proto.FeatureUsageMonitorV1}}
	current := ops.UsageSessionRow{WorkerID: worker.ID, NativeLabel: "subscription@example.test", UsageSession: ops.UsageSession{
		ID: ops.UsageID("session", "resume"), Name: "Research", Harness: "claude", Provider: "Anthropic", AuthMode: "subscription",
		AccountID: ops.UsageID("account", "resume"), MonitorBinding: ops.UsageID("binding", "current"),
	}}
	saved := ops.UsageMonitor{WorkerID: worker.ID, SessionID: current.ID, Name: current.Name,
		Harness: current.Harness, Provider: current.Provider, AuthMode: current.AuthMode, AccountID: current.AccountID,
		Binding: ops.UsageID("binding", "saved"), NativeLabel: current.NativeLabel, Revision: onbInviteID, Status: "reselect"}
	fixture := func(t *testing.T, w ops.WorkerInfo, row ops.UsageSessionRow, monitor ops.UsageMonitor) (*Server, *fakeOps) {
		t.Helper()
		f := usagePageFixtures().reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{w}}).
			on(ops.OpUsageList, func(args map[string]any) (any, error) {
				rows := ops.UsageListResult{}
				if args["section"] == "sessions" {
					rows.Sessions, rows.Monitors = []ops.UsageSessionRow{row}, []ops.UsageMonitor{monitor}
				}
				return rows, nil
			})
		connect(t, f)
		return onbUser(t), f
	}
	const resume = `data-control="resume-monitor"`
	const path = "/usage?view=monitors"
	t.Run("explicit_resume_and_conflict", func(t *testing.T) {
		srv, f := fixture(t, worker, current, saved)
		f.on(ops.OpUsageMonitorSet, func(args map[string]any) (any, error) {
			if args["revision"] != saved.Revision || args["binding"] != current.MonitorBinding {
				return nil, &OpError{Status: http.StatusConflict, Message: "The monitor changed. Reload Subscription monitors."}
			}
			return ops.UsageMonitorSetResult{Enabled: true}, nil
		})
		page := onbGet(t, srv, path)
		if page.Code != http.StatusOK {
			t.Fatalf("monitors page returned %d", page.Code)
		}
		body := page.Body.String()
		mustHave(t, body, resume, "Resume managing", `data-control="stop-monitor">Remove`, "Account verified", "Monitoring stopped", current.NativeLabel)
		mustNotHave(t, body, "Login changed", `hx-confirm`)
		_, action, ok := strings.Cut(body, `name="monitor_action" value="resume"`)
		if !ok {
			t.Fatal("resume button has no explicit form")
		}
		formHTML, _, _ := strings.Cut(action, "</form>")
		mustHave(t, formHTML, `name="monitor_worker" value="`+worker.ID+`"`, `name="monitor_session" value="`+current.ID+`"`,
			`name="monitor_revision" value="`+saved.Revision+`"`, `name="monitor_account" value="`+current.AccountID+`"`,
			`name="monitor_binding" value="`+current.MonitorBinding+`"`, resume)
		mustNotHave(t, formHTML, saved.Binding, `name="monitor_auto_update"`, `type="checkbox"`)

		form := url.Values{"for_user": {onbUserID}, "view": {"monitors"}, "monitor_action": {"resume"},
			"monitor_worker": {worker.ID}, "monitor_session": {current.ID}, "monitor_revision": {saved.Revision},
			"monitor_account": {current.AccountID}, "monitor_binding": {current.MonitorBinding}}
		res := onbPost(t, srv, "/usage/monitor", form)
		mustHave(t, res.Body.String(), "Monitoring resumed. Automatic updates are off.")
		if res.Header().Get("HX-Trigger") != "usage-monitor-changed" {
			t.Fatal("successful resume did not request readback")
		}
		want := map[string]any{"worker_id": worker.ID, "session_id": current.ID, "enabled": true, "revision": saved.Revision,
			"account_id": current.AccountID, "binding": current.MonitorBinding}
		if calls := f.called(ops.OpUsageMonitorSet); len(calls) != 1 || !reflect.DeepEqual(calls[0].Args, want) {
			t.Fatalf("resume changed the selected request: %+v", calls)
		}
		for key, stale := range map[string]string{"monitor_revision": onbWorker2ID, "monitor_binding": saved.Binding} {
			valid := form.Get(key)
			form.Set(key, stale)
			res = onbPost(t, srv, "/usage/monitor", form)
			mustHave(t, res.Body.String(), `role="alert"`, "The monitor changed. Reload Subscription monitors.")
			mustNotHave(t, res.Body.String(), "Monitoring resumed")
			if res.Header().Get("HX-Trigger") != "" || res.Header().Get("HX-Redirect") != "" {
				t.Fatal("a stale form was treated as successful")
			}
			form.Set(key, valid)
		}
		for _, key := range []string{"monitor_revision", "monitor_account", "monitor_binding"} {
			valid := form.Get(key)
			form.Del(key)
			res = onbPost(t, srv, "/usage/monitor", form)
			mustHave(t, res.Body.String(), `role="alert"`, "before resuming")
			if calls := f.called(ops.OpUsageMonitorSet); len(calls) != 3 {
				t.Fatalf("an incomplete resume reached the selection operation: %d calls", len(calls))
			}
			form.Set(key, valid)
		}
	})

	t.Run("changed_same_codex_binding", func(t *testing.T) {
		monitor, row := saved, current
		monitor.Status, row.MonitorBinding = "changed", saved.Binding
		monitor.Provider, row.Provider = "OpenAI", "OpenAI"
		monitor.Harness, row.Harness = "codex", "codex"
		srv, _ := fixture(t, worker, row, monitor)
		mustHave(t, onbGet(t, srv, path).Body.String(), resume, "Resume managing", `data-control="stop-monitor">Remove`, "Account verified")
	})

	t.Run("read_only_and_retry_statuses", func(t *testing.T) {
		for status, explanation := range map[string]string{
			"not_shared":  "Native quota checks run separately when available.",
			"unavailable": "The Hub will retry when it can verify the current session.",
		} {
			monitor := saved
			monitor.Status, monitor.NextCheck = status, onbNow.UnixMilli()
			monitor.Binding = current.MonitorBinding
			srv, _ := fixture(t, worker, current, monitor)
			body := onbGet(t, srv, path).Body.String()
			mustHave(t, body, explanation)
			mustNotHave(t, body, resume, "Login changed", "waiting for it")
		}
	})

	// The selection is kept while its session is gone or was started again:
	// the row says so and offers nothing to press.
	t.Run("waits_for_its_session", func(t *testing.T) {
		monitor := saved
		monitor.Status, monitor.NextCheck = "unavailable", onbNow.UnixMilli()
		monitor.LastEvidence = 0
		srv, _ := fixture(t, worker, current, monitor)
		body := onbGet(t, srv, path).Body.String()
		mustHave(t, body, "data-monitor-issue>Session restarted; checking it<", "continue by themselves", "Limits not read yet")
		mustNotHave(t, body, resume)
		gone := current
		gone.ID, gone.Name = ops.UsageID("some other session"), "Some other session"
		monitor.LastEvidence = onbNow.UnixMilli()
		srv, _ = fixture(t, worker, gone, monitor)
		body = onbGet(t, srv, path).Body.String()
		mustHave(t, body, "data-monitor-issue>Session closed; waiting for it<", "Limits read 9 Nov 09:30 CET<")
		mustNotHave(t, body, resume, "Limits not read yet", "unchanged since")
		// Another Worker read them later: this Worker's own date says nothing
		// about whether they changed.
		monitor.LimitsChecked = onbNow.Add(3 * time.Hour).UnixMilli()
		monitor.LimitsMeasured = monitor.LimitsChecked
		srv, _ = fixture(t, worker, gone, monitor)
		body = onbGet(t, srv, path).Body.String()
		mustHave(t, body, "Limits read 9 Nov 12:30 CET<")
		mustNotHave(t, body, "unchanged since")
		// An answer that repeats the limits is a reading too.
		monitor.LimitsMeasured = onbNow.UnixMilli()
		srv, _ = fixture(t, worker, gone, monitor)
		mustHave(t, onbGet(t, srv, path).Body.String(), "Limits read 9 Nov 12:30 CET · unchanged since 9 Nov 09:30 CET<")
	})

	for _, tc := range []struct {
		name   string
		change func(*ops.WorkerInfo, *ops.UsageSessionRow, *ops.UsageMonitor)
	}{
		{"offline", func(w *ops.WorkerInfo, _ *ops.UsageSessionRow, _ *ops.UsageMonitor) { w.Online = false }},
		{"pending", func(w *ops.WorkerInfo, _ *ops.UsageSessionRow, _ *ops.UsageMonitor) { w.Pending = true }},
		{"foreign", func(w *ops.WorkerInfo, _ *ops.UsageSessionRow, _ *ops.UsageMonitor) { w.OwnerID = otherUserID }},
		{"missing-operation", func(w *ops.WorkerInfo, _ *ops.UsageSessionRow, _ *ops.UsageMonitor) { w.Ops = nil }},
		{"missing-feature", func(w *ops.WorkerInfo, _ *ops.UsageSessionRow, _ *ops.UsageMonitor) { w.Features = nil }},
		{"different-session", func(_ *ops.WorkerInfo, r *ops.UsageSessionRow, _ *ops.UsageMonitor) {
			r.ID = ops.UsageID("different-session")
		}},
		{"different-name", func(_ *ops.WorkerInfo, r *ops.UsageSessionRow, _ *ops.UsageMonitor) { r.Name = "Different session" }},
		{"different-harness", func(_ *ops.WorkerInfo, r *ops.UsageSessionRow, _ *ops.UsageMonitor) { r.Harness = "codex" }},
		{"different-provider", func(_ *ops.WorkerInfo, r *ops.UsageSessionRow, _ *ops.UsageMonitor) { r.Provider = "OpenAI" }},
		{"different-account", func(_ *ops.WorkerInfo, r *ops.UsageSessionRow, _ *ops.UsageMonitor) {
			r.AccountID = ops.UsageID("different-account")
		}},
		{"missing-account", func(_ *ops.WorkerInfo, r *ops.UsageSessionRow, _ *ops.UsageMonitor) { r.AccountID = "" }},
		{"missing-binding", func(_ *ops.WorkerInfo, r *ops.UsageSessionRow, _ *ops.UsageMonitor) { r.MonitorBinding = "" }},
		{"missing-verified-label", func(_ *ops.WorkerInfo, r *ops.UsageSessionRow, m *ops.UsageMonitor) {
			r.NativeLabel, m.NativeLabel = "", "historical@example.test"
		}},
		{"api", func(_ *ops.WorkerInfo, r *ops.UsageSessionRow, _ *ops.UsageMonitor) { r.AuthMode = "api" }},
		{"custom-endpoint", func(_ *ops.WorkerInfo, r *ops.UsageSessionRow, _ *ops.UsageMonitor) { r.CustomEndpoint = true }},
		{"stopped-session", func(_ *ops.WorkerInfo, r *ops.UsageSessionRow, _ *ops.UsageMonitor) {
			r.StoppedAt = new(onbNow.UnixMilli())
		}},
		{"missing-both-bindings", func(_ *ops.WorkerInfo, r *ops.UsageSessionRow, m *ops.UsageMonitor) {
			m.Binding, r.MonitorBinding = "", ""
		}},
		{"missing-saved-native-label", func(_ *ops.WorkerInfo, _ *ops.UsageSessionRow, m *ops.UsageMonitor) {
			m.NativeLabel = ""
		}},
		{"ended-monitor", func(_ *ops.WorkerInfo, _ *ops.UsageSessionRow, m *ops.UsageMonitor) { m.Status = "ended" }},
		{"restored-monitor", func(_ *ops.WorkerInfo, _ *ops.UsageSessionRow, m *ops.UsageMonitor) { m.Status = "paused" }},
		{"prompt-hold", func(_ *ops.WorkerInfo, _ *ops.UsageSessionRow, m *ops.UsageMonitor) { m.Status = "uncertain" }},
		{"awaiting-retry", func(_ *ops.WorkerInfo, _ *ops.UsageSessionRow, m *ops.UsageMonitor) { m.Status = "unavailable" }},
		{"active-monitor", func(_ *ops.WorkerInfo, _ *ops.UsageSessionRow, m *ops.UsageMonitor) { m.NextCheck = onbNow.UnixMilli() }},
		{"prior-maintenance-enabled", func(_ *ops.WorkerInfo, _ *ops.UsageSessionRow, m *ops.UsageMonitor) { m.AutoUpdate = true }},
		{"login-warning", func(_ *ops.WorkerInfo, _ *ops.UsageSessionRow, m *ops.UsageMonitor) { m.LoginRequired = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, row, monitor := worker, current, saved
			tc.change(&w, &row, &monitor)
			srv, _ := fixture(t, w, row, monitor)
			res := onbGet(t, srv, path)
			if res.Code != http.StatusOK {
				t.Fatalf("monitors page returned %d", res.Code)
			}
			mustNotHave(t, res.Body.String(), resume, `name="monitor_action" value="resume"`)
			mustHave(t, res.Body.String(), `data-control="stop-monitor"`)
		})
	}
}

func TestMonitorPrivateActionsAndRecovery(t *testing.T) {
	now := time.Now().UnixMilli()
	w := ops.WorkerInfo{ID: onbWorkerID, OwnerID: onbUserID, Online: true, Ops: []string{ops.OpWorkerUsage, ops.OpSendText},
		Features: proto.NormaliseFeatures([]string{proto.FeatureUsageMonitorV1, proto.FeatureUsagePrivateMonitorV1, proto.FeatureUsageMonitorModelV1, proto.FeatureUsageMaintenanceV1})}
	r := ops.UsageSessionRow{WorkerID: w.ID, LastSeen: now, NativeLabel: "operator@example.invalid", UsageSession: ops.UsageSession{
		ID: ops.UsageID("current"), Name: "research", Harness: "claude", Provider: "Anthropic", AuthMode: "subscription",
		StartedAt: &now, AccountID: ops.UsageID("current-account"), MonitorBinding: ops.UsageID("new-process")}}
	m := ops.UsageMonitor{WorkerID: w.ID, SessionID: r.ID, Revision: onbInviteID, Name: r.Name, AccountID: r.AccountID, NativeLabel: r.NativeLabel,
		Harness: r.Harness, Provider: r.Provider, AuthMode: r.AuthMode, Status: "reselect"}
	for _, name := range []string{"new", "resume without old process", "survived", "same binding consent", "changed binding consent", "first account", "legacy", "active", "wrong process", "missing process", "offline", "old worker", "mismatch", "unknown", "blank current"} {
		t.Run(name, func(t *testing.T) {
			w, r, m := w, r, m
			switch name {
			case "survived":
				m.Status, m.Binding = "ended", r.MonitorBinding
			case "same binding consent":
				m.PrivatePrompt, m.Binding = true, r.MonitorBinding
			case "changed binding consent":
				m.PrivatePrompt, m.Binding = true, ops.UsageID("old-process")
			case "first account", "unknown":
				m.AuthMode, m.AccountID, m.NativeLabel = "unknown", "", ""
				if name == "unknown" {
					r.LastSeen = now - (11 * time.Minute).Milliseconds()
				}
			case "active", "wrong process":
				m.Binding, m.Status, m.NextCheck = r.MonitorBinding, "busy", now
				if name == "wrong process" {
					m.Binding = ops.UsageID("stale")
				}
			case "missing process":
				r.MonitorBinding = ""
			case "legacy":
				w.Features = []string{proto.FeatureUsageMonitorV1}
			case "offline":
				w.Online = false
			case "old worker":
				w.Features = nil
			case "mismatch":
				m.AccountID = ops.UsageID("other")
			case "blank current":
				r.AccountID = ""
			}
			rows := ops.UsageListResult{AsOf: now, Sessions: []ops.UsageSessionRow{r}}
			if name != "new" {
				rows.Monitors = []ops.UsageMonitor{m}
			}
			f := usagePageFixtures().reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{w}}).reply(ops.OpUsageList, rows)
			connect(t, f)
			body := onbGet(t, onbUser(t), "/usage?view=monitors").Body.String()
			const private = `name="monitor_private_prompt" value="yes"`
			const active = `data-control="quick-update"`
			const resume = `data-control="resume-monitor"`
			doc := parse(t, body)
			checkForm := func(control string, paid, inDetails bool) {
				t.Helper()
				buttons := find(doc, func(n *html.Node) bool { return n.Data == "button" && attr(n, "data-control") == control })
				if len(buttons) != 1 || buttons[0].Parent.Data != "form" {
					t.Fatalf("expected one %s form, found %d controls", control, len(buttons))
				}
				form := buttons[0].Parent
				fields := find(form, func(n *html.Node) bool { return n.Data == "input" && attr(n, "name") == "monitor_private_prompt" })
				if (len(fields) != 0) != paid {
					t.Errorf("unexpected private prompt permission in %s", control)
				}
				insidePopover := false
				for parent := form.Parent; parent != nil; parent = parent.Parent {
					insidePopover = insidePopover || hasAttr(parent, "popover")
				}
				if insidePopover != inDetails {
					t.Errorf("%s in Details = %t, want %t", control, insidePopover, inDetails)
				}
			}
			switch name {
			case "new":
				mustHave(t, body, `data-control="start-monitor">Manage`, "Console sharing stays as you set it")
				mustHave(t, body, `class="usage-monitor-account"><span class="usage-identity">`+r.NativeLabel+`</span>`,
					`class="usage-identity usage-monitor-account-inline">`+r.NativeLabel+`</small>`)
				mustNotHave(t, body, active)
				checkForm("start-monitor", false, false)
				checkForm("allow-refresh", true, true)
			case "resume without old process", "survived", "changed binding consent":
				mustHave(t, body, resume, private, "Resume to enable updates")
				checkForm("resume-monitor", false, false)
				checkForm("allow-refresh", true, true)
			case "same binding consent":
				checkForm("resume-monitor", true, false)
				mustNotHave(t, body, `data-control="allow-refresh"`)
			case "first account":
				mustHave(t, body, "Manage this account", r.NativeLabel, private, `name="monitor_account" value="`+r.AccountID+`"`)
				checkForm("resume-monitor", false, false)
				checkForm("allow-refresh", true, true)
			case "legacy":
				mustHave(t, body, resume)
				mustNotHave(t, body, private)
			case "active":
				mustHave(t, body, active, "Keep harness updated", "Session is busy")
				mustNotHave(t, body, private)
				mustNotHave(t, body, `data-monitor-issue`)
			default:
				mustNotHave(t, body, active, resume, private)
				if name == "missing process" {
					mustHave(t, body, "Waiting for process verification")
				}
				if name == "offline" {
					mustHave(t, body, "Worker offline")
				}
				if name == "mismatch" {
					mustHave(t, body, "Account differs")
				}
			}
		})
	}
}

func TestUsageMonitorAllowRefreshPreservesUpdates(t *testing.T) {
	now := time.Now().UnixMilli()
	w := ops.WorkerInfo{ID: onbWorkerID, OwnerID: onbUserID, Online: true, Ops: []string{ops.OpWorkerUsage, ops.OpSendText},
		Features: proto.NormaliseFeatures([]string{proto.FeatureUsageMonitorV1, proto.FeatureUsagePrivateMonitorV1, proto.FeatureUsageMonitorModelV1, proto.FeatureUsageMaintenanceV1})}
	r := ops.UsageSessionRow{WorkerID: w.ID, LastSeen: now, NativeLabel: "operator@example.invalid", UsageSession: ops.UsageSession{
		ID: ops.UsageID("renew"), Name: "testing", Harness: "claude", Provider: "Anthropic", AuthMode: "subscription",
		StartedAt: &now, AccountID: ops.UsageID("account"), MonitorBinding: ops.UsageID("same-process")}}
	m := ops.UsageMonitor{WorkerID: w.ID, SessionID: r.ID, Revision: onbInviteID, Name: r.Name, AccountID: r.AccountID, NativeLabel: r.NativeLabel,
		Harness: r.Harness, Provider: r.Provider, AuthMode: r.AuthMode, Status: "not_shared", AutoUpdate: true, Binding: r.MonitorBinding, NextCheck: now}
	f := usagePageFixtures().reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{w}}).
		reply(ops.OpUsageList, ops.UsageListResult{AsOf: now, Monitors: []ops.UsageMonitor{m}, Sessions: []ops.UsageSessionRow{r}}).
		reply(ops.OpUsageMonitorSet, ops.UsageMonitorSetResult{Enabled: true})
	connect(t, f)
	srv := onbUser(t)
	body := onbGet(t, srv, "/usage?view=monitors").Body.String()
	mustHave(t, body, `data-control="allow-refresh"`, "Allow Haiku", `name="monitor_private_prompt" value="yes"`, `data-control="quick-update" checked`)
	mustNotHave(t, body, `data-control="resume-monitor"`)
	form := url.Values{"for_user": {onbUserID}, "view": {"monitors"}, "monitor_worker": {w.ID}, "monitor_session": {r.ID},
		"monitor_account": {r.AccountID}, "monitor_binding": {r.MonitorBinding}, "monitor_revision": {m.Revision}, "monitor_action": {"resume"}, "monitor_private_prompt": {"yes"}}
	res := onbPost(t, srv, "/usage/monitor", form)
	mustNotHave(t, res.Body.String(), "updates are off")
	calls := f.called(ops.OpUsageMonitorSet)
	if len(calls) != 1 || calls[0].Args["private_prompt"] != true || calls[0].Args["auto_update"] != nil {
		t.Fatalf("permission edit changed maintenance: %+v", calls)
	}
}

func TestMonitorShowsCodexRestartBoundaryBeforeOptIn(t *testing.T) {
	now := time.Now().UnixMilli()
	w := ops.WorkerInfo{ID: onbWorkerID, OwnerID: onbUserID, Online: true, Ops: []string{ops.OpWorkerUsage}, Features: proto.NormaliseFeatures([]string{proto.FeatureUsageMonitorV1, proto.FeatureUsageMaintenanceV1})}
	r := ops.UsageSessionRow{WorkerID: w.ID, LastSeen: now, NativeLabel: "reader@example.invalid", UsageSession: ops.UsageSession{
		ID: ops.UsageID("codex"), Name: "code", Harness: "codex", Provider: "OpenAI", AuthMode: "subscription", StartedAt: &now, AccountID: ops.UsageID("subscriber"), MonitorBinding: ops.UsageID("native")}}
	m := ops.UsageMonitor{WorkerID: w.ID, SessionID: r.ID, Revision: onbInviteID, Name: r.Name, AccountID: r.AccountID, NativeLabel: r.NativeLabel, Harness: r.Harness, Provider: r.Provider, AuthMode: r.AuthMode, Status: "native", Binding: r.MonitorBinding, NextCheck: now}
	f := usagePageFixtures().reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{w}}).
		reply(ops.OpUsageList, ops.UsageListResult{AsOf: now, Monitors: []ops.UsageMonitor{m}, Sessions: []ops.UsageSessionRow{r}})
	connect(t, f)
	body := onbGet(t, onbUser(t), "/usage?view=monitors").Body.String()
	mustHave(t, body, `data-control="quick-update"`, "by its terminal's start command that resumes this conversation", "minion worker codex-monitor")
	mustNotHave(t, body, `name="monitor_private_prompt"`)
	m.AutoUpdate, m.UpdateStatus = true, "installed"
	if label := (usageMonitorView{UsageMonitor: m}).MaintenanceLabel(); !strings.Contains(label, "until you restart it") {
		t.Fatalf("misleading installed state: %s", label)
	}
}

func TestUsageMonitorPaginatedSavedSelections(t *testing.T) {
	w := ops.WorkerInfo{ID: onbWorkerID, OwnerID: onbUserID, Online: true, Ops: []string{ops.OpWorkerUsage, ops.OpSendText, ops.OpUsageMaintenance},
		Features: []string{proto.FeatureUsageMaintenanceV1, proto.FeatureUsageMonitorV1, proto.FeatureUsagePrivateMonitorV1, proto.FeatureUsageMonitorModelV1}}
	slices.Sort(w.Features)
	var records []ops.UsageMonitor
	live := map[string]ops.UsageSessionRow{}
	for _, name := range []string{"visible", "replacement", "two", "three", "four", "five", "six"} {
		m := ops.UsageMonitor{WorkerID: w.ID, SessionID: ops.UsageID(name), Name: name, Harness: "claude", Provider: "Anthropic", AccountID: ops.UsageID("account", name), Binding: ops.UsageID("process", name),
			NativeLabel: name + "@example.invalid", AuthMode: "subscription", NextCheck: onbNow.UnixMilli(), Status: "not_shared", Revision: onbInviteID}
		records = append(records, m)
		r := ops.UsageSessionRow{WorkerID: w.ID, LastSeen: onbNow.UnixMilli(), NativeLabel: m.NativeLabel, UsageSession: ops.UsageSession{
			ID: m.SessionID, Name: name, Harness: m.Harness, Provider: m.Provider, AccountID: m.AccountID, MonitorBinding: m.Binding, AuthMode: m.AuthMode}}
		if name == "replacement" {
			r.ID = ops.UsageID("new-incarnation")
		}
		live[name] = r
	}
	for _, tc := range []struct {
		name, after, next, section, review string
		expected                           int
	}{
		{"unpaginated", "", "", "monitors", "", 0}, {"accounts", "", "another", "accounts", "", 0},
		{"foreign", "", "another", "monitors", "", 0}, {"offline", "", "another", "monitors", "", 0},
		{"first", "", "another", "monitors", "", 4}, {"direct", "old", "", "monitors", records[6].SessionID, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker := w
			switch tc.name {
			case "foreign":
				worker.OwnerID = otherUserID
			case "offline":
				worker.Online = false
			}
			var asked []string
			f := usagePageFixtures().reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{worker}}).
				on(ops.OpUsageList, func(a map[string]any) (any, error) {
					out := ops.UsageListResult{AsOf: onbNow.UnixMilli(), Monitors: records}
					if name, _ := a["live_session"].(string); name != "" {
						if a["worker_id"] != w.ID || a["section"] != "sessions" {
							t.Fatal("unscoped lookup")
						}
						asked = append(asked, name)
						out.Sessions = []ops.UsageSessionRow{live[name]}
					} else if a["section"] == "sessions" {
						out.Sessions = []ops.UsageSessionRow{live["visible"]}
						out.Next = tc.next
					}
					return out, nil
				})
			connect(t, f)
			u := usageURL(tc.section, w.ID, "", tc.after)
			if tc.review != "" {
				u += "&review=" + tc.review
			}
			body := onbGet(t, onbUser(t), u).Body.String()
			if len(asked) != tc.expected || slices.Contains(asked, "visible") {
				t.Fatalf("incorrect bounded lookups: %v", asked)
			}
			row := func(name string) string {
				_, rest, ok := strings.Cut(body, `data-key="monitor-`+w.ID+"-"+ops.UsageID(name)+`"`)
				if !ok {
					t.Fatal("missing row", name)
				}
				part, _, _ := strings.Cut(rest, "</tr>")
				return part
			}
			if tc.name == "first" {
				mustHave(t, row("two"), `data-control="allow-refresh"`, `data-control="quick-update"`)
				mustNotHave(t, row("replacement"), `data-control="allow-refresh"`, `data-control="quick-update"`)
				mustHave(t, row("six"), "Review session", records[6].SessionID)
				mustNotHave(t, row("six"), "Session not detected")
			}
			if tc.name == "direct" {
				if asked[0] != "six" {
					t.Fatal("requested selection not prioritized", asked)
				}
				mustHave(t, row("six"), `data-control="allow-refresh"`, `data-control="quick-update"`)
			}
		})
	}
}

// An unconfirmed restart is checked again by the Hub: the row says so, shows
// the next check and is not counted as blocked. A changed session still is.
func TestUsageMonitorUnconfirmedRestartIsCheckedAgain(t *testing.T) {
	view := func(status string) usageMonitorView {
		return usageMonitorView{UsageMonitor: ops.UsageMonitor{Harness: "claude", AutoUpdate: true, UpdateStatus: status, NextUpdate: 1}}
	}
	if got := view("uncertain").MaintenanceLabel(); got != "Restart not confirmed yet; checking again" {
		t.Fatalf("label = %q", got)
	}
	if view("uncertain").UpdateBlocked() {
		t.Fatal("an unconfirmed restart counts as blocked")
	}
	if !view("changed").UpdateBlocked() || !view("launch_config").UpdateBlocked() {
		t.Fatal("a held selection is not blocked any more")
	}
}
