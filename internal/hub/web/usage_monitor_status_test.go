package web

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func TestMonitorDashboardDistinguishesIntentAndOutcome(t *testing.T) {
	now := time.Now().UnixMilli()
	w := ops.WorkerInfo{ID: onbWorkerID, OwnerID: onbUserID, Name: "Private build host", Online: true,
		Features: proto.NormaliseFeatures([]string{proto.FeatureUsageMonitorV1, proto.FeatureUsageMaintenanceV1, proto.FeatureUsagePrivateMonitorV1, proto.FeatureUsageMonitorModelV1}),
		Ops:      []string{ops.OpWorkerUsage, ops.OpSendText, ops.OpUsageMaintenance}}
	rows := ops.UsageListResult{AsOf: now}
	for _, name := range []string{"build", "test", "release", "reports"} {
		provider, harness := "Anthropic", "claude"
		if len(rows.Monitors) >= 2 {
			provider, harness = "OpenAI", "codex"
		}
		account := ops.UsageID("account", name)
		r := ops.UsageSessionRow{WorkerID: w.ID, LastSeen: now, NativeLabel: name + "@example.invalid", UsageSession: ops.UsageSession{
			ID: ops.UsageID("session", name), Name: name, Harness: harness, Provider: provider, AuthMode: "subscription",
			StartedAt: &now, AccountID: account, MonitorBinding: ops.UsageID("current", name)}}
		rows.Sessions = append(rows.Sessions, r)
		m := ops.UsageMonitor{WorkerID: w.ID, SessionID: r.ID, Revision: ops.NewUUIDv7(), Name: r.Name, AccountID: r.AccountID, NativeLabel: r.NativeLabel,
			Harness: harness, Provider: provider, AuthMode: r.AuthMode, Status: "reselect", Binding: ops.UsageID("retired", name)}
		if name == "test" {
			m.Status = "not_shared"
			m.Binding = r.MonitorBinding
			m.NextCheck = now + 300000
			m.AutoUpdate = true
			m.UpdateStatus = "installer_layout"
			m.NextUpdate = now + 3600000
		}
		rows.Monitors = append(rows.Monitors, m)
	}
	f := usagePageFixtures().reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{w}}).
		reply(ops.OpUsageList, rows)
	connect(t, f)
	srv := onbUser(t)
	view := func() string { return mainOf(t, onbGet(t, srv, "/usage?view=monitors").Body.String()) }
	body := view()
	mustHave(t, body, "1</strong> managed", "3</strong> paused", "1 update blocked", "Resume 3 verified sessions",
		"Resume 3 with auto-updates", "Allow Haiku", "Next update check", `data-monitor-issue>Installation not verified`, "No prompt needed for native reads")
	mustNotHave(t, body, "Check the installation and launch policy", "Checking eligibility")
	if n := strings.Count(body, `data-control="quick-update" checked`); n != 1 {
		t.Fatalf("expected one checked preference for the managed row, got %d", n)
	}
	if n := strings.Count(body, `data-control="resume-update"`); n != 3 {
		t.Fatalf("expected three paused sessions with optional resume and update, got %d", n)
	}
	doc := parse(t, body)
	issues := find(doc, func(n *html.Node) bool { return hasAttr(n, "data-monitor-issue") })
	if len(issues) != 1 || text(issues[0]) != "Installation not verified" {
		t.Fatalf("expected one actionable issue, got %d", len(issues))
	}
	batches := find(doc, func(n *html.Node) bool { return n.Data == "button" && attr(n, "data-control") == "update-verified" })
	if len(batches) != 1 {
		t.Fatal("missing explicit update choices")
	}
	bulk := find(doc, func(n *html.Node) bool {
		return n.Data == "details" && attr(n, "class") == "usage-monitor-bulk" && !hasAttr(n, "open")
	})
	if len(bulk) != 1 || len(find(bulk[0], func(n *html.Node) bool { return n == batches[0] })) != 1 {
		t.Fatal("bulk controls are outside the closed disclosure")
	}
	targets := find(batches[0].Parent, func(n *html.Node) bool { return n.Data == "input" && attr(n, "name") == "monitor_target" })
	if len(targets) != 3 {
		t.Fatalf("targets %d", len(targets))
	}
	for _, el := range targets {
		sel, err := decodeSavedMonitorTarget(attr(el, "value"))
		if err != nil || sel.PrivatePrompt || sel.AutoUpdate == nil || !*sel.AutoUpdate || sel.SavedAction != "resume_and_update" ||
			sel.SessionID == rows.Monitors[1].SessionID {
			t.Fatal("unexpected permission or active target")
		}
	}
	for i := range rows.Monitors {
		if i == 1 {
			continue
		}
		rows.Monitors[i].Binding = rows.Sessions[i].MonitorBinding
		rows.Monitors[i].NextCheck = now + 300000
		rows.Monitors[i].Status = "pending"
		rows.Monitors[i].AutoUpdate = true
		rows.Monitors[i].UpdateStatus = "pending"
	}
	rows.Monitors[0].Status = "handoff_pending"
	rows.Monitors[1].Status = "model_unavailable"
	f.reply(ops.OpUsageList, rows)
	active := view()
	mustHave(t, active, "Waiting for the restarted session",
		"Haiku check skipped", "Native · no model call", "No model turn was sent")
	mustNotHave(t, active, `data-control="update-verified"`, `data-control="resume-verified"`)
	if n := strings.Count(active, `data-control="quick-update" checked`); n != 4 {
		t.Fatalf("expected four checked preferences, got %d", n)
	}
	if n := strings.Count(active, `data-monitor-issue`); n != 1 {
		t.Fatalf("routine statuses appeared as issues: %d marked, want only the blocked installation", n)
	}
}

func TestMonitorMaintenanceExplainsBlockedPreferences(t *testing.T) {
	for _, reason := range []string{"managed", "protected", "launch_config", "installer_layout", "unsupported", "not_shared"} {
		v := usageMonitorView{UsageMonitor: ops.UsageMonitor{Harness: "claude", AutoUpdate: true, UpdateStatus: reason}}
		if !v.UpdateBlocked() || v.MaintenanceHelp() == "" || v.MaintenanceLabel() == "Maintenance check unavailable" {
			t.Fatalf("unexplained update reason %q", reason)
		}
		v.AutoUpdate = false
		if v.UpdateBlocked() {
			t.Fatalf("disabled preference appeared blocked for %q", reason)
		}
	}
}
