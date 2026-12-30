package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func contextMonitorFixture(features []string, change func(*ops.UsageMonitor)) (*fakeOps, ops.UsageMonitor) {
	monitor := ops.UsageMonitor{WorkerID: onbWorkerID, SessionID: ops.UsageID("session", "context"), Name: "Managed research",
		NativeLabel: "verified@example.test", AccountID: ops.UsageID("account", "context"), Binding: ops.UsageID("binding", "context"),
		Revision: onbInviteID, Harness: "claude", Provider: "Anthropic", AuthMode: "subscription", Status: "fresh",
		NextCheck: onbNow.UnixMilli(), KeepSmall: true, ClearStatus: "cleared", LastClear: onbNow.UnixMilli(),
		NextClear: onbNow.Add(ops.UsageContextClearInterval).UnixMilli()}
	if change != nil {
		change(&monitor)
	}
	f := usagePageFixtures().reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{{ID: onbWorkerID, Name: "Workstation",
		OwnerID: onbUserID, Features: features, Ops: []string{ops.OpWorkerUsage, ops.OpUsageContextClear}, Online: true}}}).
		reply(ops.OpUsageList, ops.UsageListResult{Monitors: []ops.UsageMonitor{monitor}}).
		on(ops.OpUsageMonitorSet, func(args map[string]any) (any, error) {
			if args["revision"] == onbWorker2ID {
				return nil, &OpError{Status: http.StatusConflict, Message: "This monitor changed. Reload the Usage page."}
			}
			return ops.UsageMonitorSetResult{Enabled: true}, nil
		})
	return f, monitor
}

// TestUsageMonitorKeepContextSmall shows the default-on setting with one
// passive line, the last outcome and the next check, and sends only the
// revisioned preference without a confirmation step.
func TestUsageMonitorKeepContextSmall(t *testing.T) {
	capable := []string{proto.FeatureUsageContextClearV1, proto.FeatureUsageMonitorV1} // sorted, as announced
	f, monitor := contextMonitorFixture(capable, nil)
	connect(t, f)
	srv := onbUser(t)
	body := mainOf(t, onbGet(t, srv, "/usage?view=monitors").Body.String())
	mustHave(t, body, "Conversation context", `data-control="keep-small" checked`, "Keep context small",
		"Minion types /clear about every 12 hours, only when the session has been idle for 10 minutes", "Switch it off here.",
		"Context cleared", "Last cleared</dt>", "Next clear check</dt>")
	if strings.Count(body, "data-context-line") != 1 {
		t.Fatal("the setting needs exactly one passive line")
	}
	for _, enabled := range []bool{true, false} {
		form := url.Values{"for_user": {onbUserID}, "view": {"monitors"}, "monitor_worker": {onbWorkerID}, "monitor_session": {monitor.SessionID},
			"monitor_account": {monitor.AccountID}, "monitor_binding": {monitor.Binding}, "monitor_revision": {onbInviteID}, "monitor_action": {"context"}}
		if enabled {
			form.Set("monitor_keep_small", "yes")
		}
		res := onbPost(t, srv, "/usage/monitor", form)
		if res.Header().Get("HX-Trigger") != "usage-monitor-changed" {
			t.Fatalf("context response = %q", res.Body.String())
		}
		calls := f.called(ops.OpUsageMonitorSet)
		args := calls[len(calls)-1].Args
		if args["keep_small"] != enabled || args["enabled"] != true || args["revision"] != onbInviteID ||
			args["auto_update"] != nil || args["private_prompt"] != nil {
			t.Fatalf("context action did not send only the saved preference: %+v", args)
		}
		if !enabled {
			form.Set("monitor_revision", onbWorker2ID)
			res = onbPost(t, srv, "/usage/monitor", form)
			mustHave(t, res.Body.String(), "This monitor changed", `role="alert"`)
			if res.Header().Get("HX-Trigger") != "" {
				t.Fatal("a stale context response announced success")
			}
		}
	}
}

func TestUsageMonitorContextExplainsWhyNot(t *testing.T) {
	capable := []string{proto.FeatureUsageContextClearV1, proto.FeatureUsageMonitorV1} // sorted, as announced
	for _, tc := range []struct {
		name     string
		features []string
		change   func(*ops.UsageMonitor)
		want     string
	}{
		{"older worker", []string{proto.FeatureUsageMonitorV1}, nil, "Needs a newer Linux Worker to clear the context automatically"},
		{"watched only", capable, func(m *ops.UsageMonitor) { m.ClearStatus = "not_shared" },
			"Context cannot be cleared automatically: the session does not allow input"},
		{"codex", capable, func(m *ops.UsageMonitor) { m.Harness, m.Provider = "codex", "OpenAI" },
			"Only Claude Code conversations can be cleared automatically"},
		{"held", capable, func(m *ops.UsageMonitor) { m.ClearStatus, m.NextClear = "uncertain", 0 },
			"The last clear could not be confirmed; tried again at the next one"},
		{"off", capable, func(m *ops.UsageMonitor) { m.KeepSmall, m.ClearStatus, m.NextClear = false, "off", 0 },
			"Off. The conversation keeps its context until you clear it."},
		{"off with a sent clear", capable, func(m *ops.UsageMonitor) { m.KeepSmall, m.ClearStatus, m.NextClear = false, "checking", 0 },
			"Off. A clear sent before you switched it off is still being confirmed."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := contextMonitorFixture(tc.features, tc.change)
			connect(t, f)
			body := mainOf(t, onbGet(t, onbUser(t), "/usage?view=monitors").Body.String())
			mustHave(t, body, tc.want, "Keep context small")
			if strings.HasPrefix(tc.name, "off") {
				mustNotHave(t, body, `data-control="keep-small" checked`)
			}
		})
	}
}

func TestUsageMonitorContextOffReportsAnUnrecalledClear(t *testing.T) {
	capable := []string{proto.FeatureUsageContextClearV1, proto.FeatureUsageMonitorV1} // sorted, as announced
	f, monitor := contextMonitorFixture(capable, nil)
	f.on(ops.OpUsageMonitorSet, func(map[string]any) (any, error) {
		return ops.UsageMonitorSetResult{Enabled: true, ClearUnresolved: true}, nil
	})
	connect(t, f)
	form := url.Values{"for_user": {onbUserID}, "view": {"monitors"}, "monitor_worker": {onbWorkerID}, "monitor_session": {monitor.SessionID},
		"monitor_revision": {onbInviteID}, "monitor_action": {"context"}}
	res := onbPost(t, onbUser(t), "/usage/monitor", form)
	mustHave(t, res.Body.String(), "Keep context small turned off", "already sent to the Worker and cannot be recalled")
}

// TestUsageMonitorPlainFormsReportAnUnrecalledClear submits Stop managing and
// the no-script checkbox without htmx: the redirected page shows the notice.
func TestUsageMonitorPlainFormsReportAnUnrecalledClear(t *testing.T) {
	capable := []string{proto.FeatureUsageContextClearV1, proto.FeatureUsageMonitorV1} // sorted, as announced
	for _, action := range []string{"disable", "context"} {
		t.Run(action, func(t *testing.T) {
			f, monitor := contextMonitorFixture(capable, nil)
			f.on(ops.OpUsageMonitorSet, func(map[string]any) (any, error) {
				return ops.UsageMonitorSetResult{Enabled: action != "disable", ClearUnresolved: true}, nil
			})
			connect(t, f)
			srv := onbUser(t)
			form := url.Values{"for_user": {onbUserID}, "view": {"monitors"}, "monitor_worker": {onbWorkerID}, "monitor_session": {monitor.SessionID},
				"monitor_revision": {onbInviteID}, "monitor_action": {action}}
			req := httptest.NewRequest(http.MethodPost, "/usage/monitor", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			res := httptest.NewRecorder()
			srv.ServeHTTP(res, req)
			if res.Code != http.StatusSeeOther {
				t.Fatalf("plain form answered %d: %s", res.Code, res.Body.String())
			}
			next := httptest.NewRequest(http.MethodGet, res.Header().Get("Location"), nil)
			for _, c := range res.Result().Cookies() {
				next.AddCookie(c)
			}
			page := httptest.NewRecorder()
			srv.ServeHTTP(page, next)
			mustHave(t, page.Body.String(), "already sent to the Worker and cannot be recalled")
		})
	}
}
