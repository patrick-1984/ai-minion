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
	res := onbGet(t, srv, "/usage?view=monitors")
	if res.Code != http.StatusOK {
		t.Fatalf("Sessions: HTTP %d: %s", res.Code, res.Body)
	}
	body := res.Body.String()
	mustHave(t, body,
		"Subscription sign-in required", "Saved &lt;plan&gt;", "Workstation", "Session ended",
		"Monitored sessions", "Available sessions", "Last quota reading", "Last refresh attempt",
		"about every five minutes", "past 15 minutes", "consume quota for the conversation context", ops.UsageMonitorPrompt,
		"May send a short refresh prompt to this Claude Code session",
		"Passive tracking for API keys and custom endpoints. Automatic quota checks, refresh prompts and sign-in alerts are unavailable.",
		"Passive tracking on this Worker version. Update the Worker and select the session again for guarded refresh and sign-in checks.",
		`name="monitor_account" value="`+active.AccountID+`"`,
		`name="monitor_binding" value="`+active.MonitorBinding+`"`,
		`name="monitor_revision" value="`+saved.Revision+`"`,
		`usage-monitor-changed from:body`, `id="usage-saved-monitors"`,
		`hx-select-oob="#usage-monitor-alerts:innerHTML"`)
	if got := strings.Count(body, "Start monitoring"); got != 3 {
		t.Errorf("mark buttons = %d, want one each for the current subscription, key and legacy sessions", got)
	}
	if got := strings.Count(body, `data-control="stop-monitor"`); got != 2 {
		t.Errorf("withdrawal buttons = %d, want one each for the ended and saved sessions", got)
	}
	mustHave(t, body, "Stop monitoring", `data-control="stop-monitor">Remove`)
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

func TestUsageMonitorRetiredSelectionDoesNotAskForSignIn(t *testing.T) {
	for _, status := range []string{"changed", "reselect", "forbidden", "ended", "paused"} {
		m := ops.UsageMonitor{SessionID: ops.UsageID("old"), Name: "Old selection", Revision: onbInviteID,
			WorkerID: onbWorkerID, Status: status, LoginRequired: true}
		v := newUsageMonitors(true, onbUserID, []ops.WorkerInfo{{ID: onbWorkerID, OwnerID: onbUserID}}, ops.UsageListResult{Monitors: []ops.UsageMonitor{m}})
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
		mustHave(t, body, resume, "Resume monitoring", `data-control="stop-monitor">Remove`, "Account verified", "Monitoring stopped", current.NativeLabel, "Automatic updates stay off.")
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
		mustHave(t, onbGet(t, srv, path).Body.String(), resume, "Resume monitoring", `data-control="stop-monitor">Remove`, "Account verified")
	})

	t.Run("read_only_and_retry_statuses", func(t *testing.T) {
		for status, explanation := range map[string]string{
			"not_shared":  "Native quota checks run separately when available.",
			"unavailable": "The Hub will retry when it can verify the current session.",
		} {
			monitor := saved
			monitor.Status, monitor.NextCheck = status, onbNow.UnixMilli()
			srv, _ := fixture(t, worker, current, monitor)
			body := onbGet(t, srv, path).Body.String()
			mustHave(t, body, explanation)
			mustNotHave(t, body, resume, "Login changed")
		}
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
		{"missing-saved-evidence", func(_ *ops.WorkerInfo, _ *ops.UsageSessionRow, m *ops.UsageMonitor) { m.Binding = "" }},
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
