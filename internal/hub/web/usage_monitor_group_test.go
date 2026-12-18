package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

func savedMonitorFixture(name, worker string) usageMonitorView {
	return usageMonitorView{UsageMonitor: ops.UsageMonitor{WorkerID: worker, Revision: onbInviteID,
		SessionID: ops.UsageID("saved-session", name), AccountID: ops.UsageID("saved-account", name),
		Binding: ops.UsageID("saved-binding", name)}, ResumeBinding: ops.UsageID("resume-binding", name)}
}

func savedMonitorGroupForm(worker string, targets ...string) url.Values {
	return url.Values{"for_user": {onbUserID}, "view": {"monitors"}, "monitor_action": {"saved"}, "filter_worker": {worker}, "monitor_target": targets}
}

func TestUsageSavedMonitorTargetUsesExactBinding(t *testing.T) {
	m := savedMonitorFixture("subject", onbWorkerID)
	for _, test := range []struct {
		action, binding string
		updates         bool
	}{{"resume", m.ResumeBinding, false}, {"resume_and_update", m.ResumeBinding, true}, {"updates_on", m.Binding, true}} {
		value := m.SavedTarget(test.action)
		want := strings.Join([]string{test.action, m.WorkerID, m.SessionID, m.Revision, m.AccountID, test.binding}, "|")
		if value != want {
			t.Fatalf("%s target = %q, want %q", test.action, value, want)
		}
		a, err := decodeSavedMonitorTarget(value)
		if err != nil || !a.Enabled || a.PrivatePrompt || a.SavedAction != test.action || a.Binding != test.binding ||
			(a.AutoUpdate != nil) != test.updates || a.AutoUpdate != nil && !*a.AutoUpdate {
			t.Fatalf("typed target = %+v, %v", a, err)
		}
	}
	if got := m.SavedTarget("disable"); got != "" {
		t.Fatalf("unsupported choice exposed a tuple: %q", got)
	}
	m.FirstAccount = true
	if got := m.SavedTarget("resume"); got != "" {
		t.Fatalf("first-time account selection exposed a saved-resume tuple: %q", got)
	}
}

func TestUsageSavedMonitorApplyReportsPartialResults(t *testing.T) {
	active := savedMonitorFixture("active", onbWorkerID)
	retired := savedMonitorFixture("retired", onbWorkerID)
	refused := savedMonitorFixture("refused", onbWorkerID)
	unsupported := savedMonitorFixture("unsupported", onbWorkerID)
	unconfirmed := savedMonitorFixture("unconfirmed", onbWorkerID)
	f := usagePageFixtures().on(ops.OpUsageMonitorSet, func(args map[string]any) (any, error) {
		switch args["session_id"] {
		case refused.SessionID:
			return nil, &OpError{Status: http.StatusForbidden, Message: "private error detail must never appear"}
		case unsupported.SessionID:
			return nil, &OpError{Status: http.StatusConflict, Message: "This Worker does not support <automatic> harness updates."}
		case unconfirmed.SessionID:
			return ops.UsageMonitorSetResult{}, nil
		default:
			return ops.UsageMonitorSetResult{Enabled: true}, nil
		}
	})
	connect(t, f)
	srv := onbUser(t)
	form := savedMonitorGroupForm(onbWorkerID, active.SavedTarget("updates_on"), refused.SavedTarget("updates_on"),
		retired.SavedTarget("resume_and_update"), unsupported.SavedTarget("updates_on"), unconfirmed.SavedTarget("updates_on"))
	post := onbPost(t, srv, "/usage/monitor", form)
	if post.Code != http.StatusOK || post.Header().Get("HX-Trigger") != "usage-monitor-changed" {
		t.Fatalf("partial update = %d / %q: %s", post.Code, post.Header().Get("HX-Trigger"), post.Body.String())
	}
	mustHave(t, post.Body.String(), "Resumed 1 monitor. Enabled auto-updates for 2 monitors.", "No new private Haiku permission was granted",
		"Could not confirm 3 of 5", "Selection 2. The saved selection is unavailable.",
		"Selection 4. This Worker does not support &lt;automatic&gt; harness updates.", "Selection 5. The Hub did not confirm the change.")
	mustNotHave(t, post.Body.String(), "private error detail", refused.SessionID, refused.AccountID, "<automatic>")
	page := onbGet(t, srv, "/usage?view=monitors&worker="+onbWorkerID)
	if page.Code != http.StatusOK {
		t.Fatalf("filtered monitor readback returned %d", page.Code)
	}
	beforeRows, afterRows, ok := strings.Cut(page.Body.String(), `id="usage-data"`)
	if !ok || !strings.Contains(beforeRows, `id="usage-result"`) || strings.Contains(afterRows, `id="usage-result"`) {
		t.Fatal("the row refresh would replace the result receipt")
	}
	mustHave(t, afterRows, `hx-get="/usage?view=monitors&amp;worker=`+onbWorkerID+`"`,
		`usage-monitor-changed from:body"`, `hx-target="#usage-data"`, `hx-select="#usage-data > *"`)
	calls := f.called(ops.OpUsageMonitorSet)
	if len(calls) != 5 {
		t.Fatalf("expected one operation per selected row, got %d", len(calls))
	}
	for i, m := range []usageMonitorView{active, refused, retired, unsupported, unconfirmed} {
		action, binding := "updates_on", m.Binding
		if i == 2 {
			action, binding = "resume_and_update", m.ResumeBinding
		}
		a := calls[i].Args
		if a["worker_id"] != m.WorkerID || a["session_id"] != m.SessionID || a["account_id"] != m.AccountID || a["revision"] != m.Revision ||
			a["binding"] != binding || a["saved_action"] != action || a["enabled"] != true || a["auto_update"] != true || a["private_prompt"] != nil {
			t.Errorf("operation %d submitted a different choice: %+v", i, a)
		}
	}

	post = onbPost(t, srv, "/usage/monitor", savedMonitorGroupForm(onbWorkerID, refused.SavedTarget("updates_on")))
	mustHave(t, post.Body.String(), "Could not confirm 1 of 1")
	mustNotHave(t, post.Body.String(), "notice-positive", "private error detail")
	if got := post.Header().Get("HX-Trigger"); got != "" {
		t.Errorf("a completely rejected selection emitted %q", got)
	}
}

func TestUsageSavedMonitorApplyRejectsMixedOrMalformedSelections(t *testing.T) {
	a := savedMonitorFixture("first", onbWorkerID)
	b := savedMonitorFixture("second", onbWorkerID)
	c := savedMonitorFixture("outside filter", onbWorker2ID)
	f := newFakeOps().reply(ops.OpUsageMonitorSet, ops.UsageMonitorSetResult{Enabled: true})
	connect(t, f)
	srv := onbUser(t)
	for _, test := range []struct {
		name    string
		targets []string
		want    string
	}{
		{"none selected", nil, "select between 1 and 50 saved monitors"},
		{"wrong arity", []string{a.SavedTarget("updates_on"), b.SavedTarget("updates_on") + "|extra"}, "select current saved sessions"},
		{"missing action", []string{a.SavedTarget("updates_on"), strings.TrimPrefix(b.SavedTarget("updates_on"), "updates_on")}, "select current saved sessions"},
		{"invented action", []string{a.SavedTarget("updates_on"), strings.Replace(b.SavedTarget("updates_on"), "updates_on", "disable", 1)}, "select current saved sessions"},
		{"invalid revision", []string{a.SavedTarget("updates_on"), strings.Replace(b.SavedTarget("updates_on"), b.Revision, "stale", 1)}, "select current saved sessions"},
		{"duplicate with different binding", []string{a.SavedTarget("updates_on"), a.SavedTarget("resume_and_update")}, "select each saved monitor once"},
		{"different Worker", []string{a.SavedTarget("updates_on"), c.SavedTarget("updates_on")}, "choose only monitors on the filtered Worker"},
		{"inconsistent update intent", []string{a.SavedTarget("resume"), b.SavedTarget("updates_on")}, "resuming without updates separately"},
	} {
		t.Run(test.name, func(t *testing.T) {
			res := onbPost(t, srv, "/usage/monitor", savedMonitorGroupForm(onbWorkerID, test.targets...))
			mustHave(t, res.Body.String(), test.want)
			if trigger := res.Header().Get("HX-Trigger"); trigger != "" {
				t.Errorf("invalid selection emitted %q", trigger)
			}
		})
	}
	if calls := f.called(ops.OpUsageMonitorSet); len(calls) != 0 {
		t.Fatalf("invalid selections changed a valid row before validation finished: %+v", calls)
	}
}

func TestUsageSavedMonitorApplyNativeRedirectAndDeniedScope(t *testing.T) {
	m := savedMonitorFixture("first", onbWorkerID)
	f := newFakeOps().reply(ops.OpUsageMonitorSet, ops.UsageMonitorSetResult{Enabled: true})
	connect(t, f)
	srv := onbUser(t)
	acting := onbServer(t, onbSessions{role: authz.RoleAdmin, target: "alice"})
	for _, test := range []struct {
		server             *Server
		field, value, want string
	}{
		{srv, "view", "accounts", "in your own signed-in account"},
		{srv, "filter_bucket", "unassigned", "review the current filter"},
		{srv, "for_user", adminUserID, "signed-in account changed"},
		{acting, "for_user", adminUserID, "in your own signed-in account"},
	} {
		v := savedMonitorGroupForm(onbWorkerID, m.SavedTarget("resume_and_update"))
		v.Set(test.field, test.value)
		post := onbPost(t, test.server, "/usage/monitor", v)
		mustHave(t, post.Body.String(), test.want)
		if trigger := post.Header().Get("HX-Trigger"); trigger != "" {
			t.Errorf("scope rejection emitted %q", trigger)
		}
	}
	if calls := f.called(ops.OpUsageMonitorSet); len(calls) != 0 {
		t.Fatalf("refused scope made writes: %+v", calls)
	}
	form := savedMonitorGroupForm(onbWorkerID, m.SavedTarget("resume_and_update"))
	req := httptest.NewRequest(http.MethodPost, "/usage/monitor", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res := httptest.NewRecorder()
	srv.ServeHTTP(res, req)
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/usage?view=monitors&worker="+onbWorkerID {
		t.Fatalf("native response failed to keep the Worker filter: %d / %q", res.Code, res.Header().Get("Location"))
	}
	flashes := flashesOf(res)
	if len(flashes) != 1 || flashes[0].Level != FlashInfo {
		t.Fatalf("expected a visible browser fallback receipt: %+v", flashes)
	}
	mustHave(t, flashes[0].Text, "Resumed 1 monitor. Enabled auto-updates for 1 monitor.", "No new private Haiku permission was granted")
	if calls := f.called(ops.OpUsageMonitorSet); len(calls) != 1 || calls[0].Args["saved_action"] != "resume_and_update" {
		t.Fatalf("single paused row did not make one combined operation: %+v", calls)
	}
}

func TestUsageSavedMonitorApplyFiftyTargetLimit(t *testing.T) {
	var targets []string
	for i := range maxSavedMonitorTargets + 1 {
		m := savedMonitorFixture(fmt.Sprint(i), onbWorkerID)
		targets = append(targets, m.SavedTarget("resume"))
	}
	if _, err := savedMonitorSelections(targets, onbWorkerID); err == nil {
		t.Fatal("accepted 51 targets")
	}
	f := newFakeOps().reply(ops.OpUsageMonitorSet, ops.UsageMonitorSetResult{Enabled: true})
	connect(t, f)
	res := onbPost(t, onbUser(t), "/usage/monitor", savedMonitorGroupForm(onbWorkerID, targets[:maxSavedMonitorTargets]...))
	mustHave(t, res.Body.String(), "Resumed 50 monitors")
	calls := f.called(ops.OpUsageMonitorSet)
	if len(calls) != maxSavedMonitorTargets {
		t.Fatalf("accepted 50 targets from the form but made %d operations", len(calls))
	}
	for _, call := range calls {
		if a := call.Args; a["saved_action"] != "resume" || a["auto_update"] != nil || a["private_prompt"] != nil {
			t.Fatalf("resume-only changed maintenance or prompt permission: %+v", a)
		}
	}
}
