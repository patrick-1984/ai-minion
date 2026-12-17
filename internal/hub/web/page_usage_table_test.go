package web

import (
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func TestUsageTablesSeparateNativeAccountsAndBucketActions(t *testing.T) {
	sid := ops.UsageID("session", "profile")
	accountID := ops.UsageID("account", "profile")
	binding := ops.UsageID("binding", "profile")
	verified := ops.UsageSessionRow{WorkerID: onbWorkerID, NativeLabel: "actual-profile@example.test", UsageSession: ops.UsageSession{
		ID: sid, Name: "Release task", Harness: "claude", Provider: "Anthropic", AuthMode: "subscription", AccountID: accountID, MonitorBinding: binding,
	}}
	unknown := verified
	unknown.ID, unknown.Name, unknown.Harness, unknown.NativeLabel = ops.UsageID("session", "unknown"), "No current profile", "codex", ""
	account := ops.UsageAccountRow{WorkerID: onbWorkerID, Alias: "Work alias", UsageAccount: ops.UsageAccount{
		ID: accountID, Provider: "Anthropic", AuthMode: "subscription", Label: "former-presentation@example.test", NativeLabel: verified.NativeLabel,
	}}
	f := usagePageFixtures().reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{
		{ID: onbWorkerID, Name: "Build Worker", Owner: "hub-owner@example.test", OwnerID: onbUserID, Online: true, Features: []string{proto.FeatureUsageMonitorV1}},
	}}).on(ops.OpUsageList, func(args map[string]any) (any, error) {
		switch args["section"] {
		case "sessions":
			return ops.UsageListResult{Sessions: []ops.UsageSessionRow{verified, unknown}}, nil
		case "accounts":
			return ops.UsageListResult{Accounts: []ops.UsageAccountRow{account}}, nil
		default:
			return ops.UsageListResult{}, nil
		}
	})
	connect(t, f)
	srv := onbAdmin(t)
	for _, view := range []string{"sessions", "accounts", "monitors"} {
		res := onbGet(t, srv, "/usage?view="+view)
		if res.Code != http.StatusOK {
			t.Fatalf("%s page = %d", view, res.Code)
		}
		body := mainOf(t, res.Body.String())
		mustHave(t, body, `<table class="usage-table"`, `data-sortable`, `>actual-profile@example.test<`, `Subscription monitors`)
		mustNotHave(t, body, `class="usage-cards"`, `class="usage-identity">hub-owner@example.test`, "former-presentation@example.test")
		switch view {
		case "sessions":
			mustHave(t, body, "Claude Code", "Account unknown", "Hub owner hub-owner@example.test", `data-usage-choice hidden`, `Move to bucket`, `id="usage-selected-count"`)
			mustNotHave(t, body, "Start monitoring", `/usage/monitor"`)
		case "accounts":
			mustHave(t, body, "Display name Work alias", `data-usage-choice hidden`, `Destination bucket`, `Move to bucket`)
			mustNotHave(t, body, `class="usage-identity">Work alias`)
		case "monitors":
			mustHave(t, body, "Available sessions", "Start monitoring", "Claude Code", "Account unknown")
			mustNotHave(t, body, "Move to bucket", `type="checkbox"`)
		}
	}
}

func TestUsageMonitorMaintenancePreference(t *testing.T) {
	sid := ops.UsageID("session", "maintenance")
	account := ops.UsageID("account", "maintenance")
	binding := ops.UsageID("binding", "maintenance")
	monitor := ops.UsageMonitor{WorkerID: onbWorkerID, SessionID: sid, Name: "Managed research", NativeLabel: "verified@example.test",
		AccountID: account, Binding: binding, Revision: onbInviteID, Harness: "claude", AuthMode: "subscription", AutoUpdate: true,
		UpdateStatus: "installed", RunningVersion: "1.2.3", AvailableVersion: "1.2.4", LastUpdateCheck: onbNow.UnixMilli()}
	f := usagePageFixtures().reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{{ID: onbWorkerID, Name: "Workstation", OwnerID: onbUserID,
		Features: []string{proto.FeatureUsageMonitorV1, proto.FeatureUsageMaintenanceV1}, Online: true}}}).
		reply(ops.OpUsageList, ops.UsageListResult{Monitors: []ops.UsageMonitor{monitor}}).
		on(ops.OpUsageMonitorSet, func(args map[string]any) (any, error) {
			if args["revision"] == onbWorker2ID {
				return nil, &OpError{Status: http.StatusConflict, Message: "This monitor changed. Reload the Usage page."}
			}
			return ops.UsageMonitorSetResult{Enabled: true}, nil
		})
	connect(t, f)
	srv := onbUser(t)
	body := mainOf(t, onbGet(t, srv, "/usage?view=monitors").Body.String())
	mustHave(t, body, "verified@example.test", "Stop monitoring", `data-control="quick-update" checked`, "Auto-update and restart", "Update and restart this harness automatically", "Save maintenance setting",
		"Update installed. Waiting for a verified restart.", "Running 1.2.3", "Available 1.2.4", "Last maintenance check")
	for _, enabled := range []bool{true, false} {
		form := url.Values{"for_user": {onbUserID}, "view": {"monitors"}, "monitor_worker": {onbWorkerID}, "monitor_session": {sid},
			"monitor_account": {account}, "monitor_binding": {binding}, "monitor_revision": {onbInviteID}, "monitor_action": {"maintenance"}}
		if enabled {
			form.Set("monitor_auto_update", "yes")
		}
		res := onbPost(t, srv, "/usage/monitor", form)
		if res.Header().Get("HX-Trigger") != "usage-monitor-changed" {
			t.Fatalf("maintenance response = %q", res.Body.String())
		}
		calls := f.called(ops.OpUsageMonitorSet)
		args := calls[len(calls)-1].Args
		if args["auto_update"] != enabled || args["enabled"] != true || args["account_id"] != account || args["binding"] != binding || args["revision"] != onbInviteID {
			t.Fatalf("maintenance action did not send the exact saved selection: %+v", args)
		}
		if !enabled {
			form.Set("monitor_revision", onbWorker2ID)
			res = onbPost(t, srv, "/usage/monitor", form)
			mustHave(t, res.Body.String(), "This monitor changed", `role="alert"`)
			if res.Header().Get("HX-Trigger") != "" {
				t.Fatal("a stale maintenance response announced a successful update")
			}
		}
	}
}

func TestUsageBucketNamedRowMoveDoesNotNominate(t *testing.T) {
	f := usagePageFixtures()
	connect(t, f)
	form := url.Values{"for_user": {onbUserID}, "view": {"accounts"}, "kind": {"provider"}, "action": {"assign"},
		"selection": {"selected"}, "bucket": {"__unassigned__"}, "member": {"account-1", "account-2"}}
	res := onbPost(t, onbUser(t), "/usage/bucket", form)
	if res.Header().Get("HX-Redirect") != "/usage?view=accounts" || len(f.called(ops.OpUsageMonitorSet)) != 0 {
		t.Fatalf("moving accounts did not stay in Accounts: %d %q", res.Code, res.Body)
	}
	calls := f.called(ops.OpUsageBucketSet)
	if len(calls) != 1 || calls[0].Args["bucket_id"] == "__unassigned__" {
		t.Fatalf("unassign operation used a display-only destination: %+v", calls)
	}
}

func TestUsageInteractionScript(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	script, _ := filepath.Abs(filepath.Join("testdata", "usage_table_test.js"))
	out, err := exec.Command(node, script).CombinedOutput()
	if err != nil {
		t.Fatalf("usage table interaction script: %v\n%s", err, strings.TrimSpace(string(out)))
	}
}

func TestUsageQuotaSeparatesIdentityFromMeasurement(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	page := usagePage{Rows: ops.UsageListResult{AsOf: now.UnixMilli()}}
	five := (5 * time.Hour).Milliseconds()
	reset := now.Add(time.Hour).UnixMilli()
	base := ops.UsageAccountRow{WorkerID: onbWorkerID, UsageAccount: ops.UsageAccount{
		ID: ops.UsageID("login"), NativeLabel: "subscriber@example.invalid", Provider: "Anthropic",
		Source: "native-account", ObservedAt: now.UnixMilli(), AuthMode: "subscription"}}
	for _, tc := range []struct{ status, note string }{
		{"passive", "No Claude reading"}, {"waiting", "Awaiting limits"}, {"querying", "Checking limits"},
		{"unavailable", "Limits unavailable"}, {"unsupported", "Update Claude Code"}, {"account_changed", "Login changed"}, {"rate_limited", "Waiting to retry"},
	} {
		a := base
		a.Collector = &ops.UsageCollector{Status: tc.status, CanStart: tc.status != "passive"}
		c := page.accountCard(a)
		if c.Freshness != "Login only" || c.LimitNote != tc.note || c.LimitHelp == "" || len(c.LiveWindows) != 0 {
			t.Errorf("missing data %s appeared as %s / %s", tc.status, c.Freshness, c.LimitNote)
		}
	}
	seen := new(now.Add(-time.Hour).UnixMilli())
	row := base
	row.Source = "claude-usage"
	row.Windows = []ops.UsageWindow{{Scope: "general", Period: "rolling", DurationMS: &five, UsedPercent: new(0.0), ResetsAt: &reset}}
	c := page.accountCard(row)
	if c.Freshness != "Fresh" || len(c.LiveWindows) != 1 || c.LiveWindows[0].Used != "0.0%" || c.LimitNote != "" {
		t.Fatal("actual zero was hidden")
	}
	row.Windows[0].UsedPercent = new(100.0)
	row.Windows[0].ResetsAt = nil
	c = page.accountCard(row)
	if v := c.LiveWindows[0]; v.Used != "100.0%" || v.Pace != "Limit reached" || v.Projected != "" || v.Elapsed != "" || v.Reset != "Unknown" {
		t.Fatal("unknown reset hid exhaustion or fabricated pace")
	}
	row.Windows[0].ResetsAt = &reset
	if v := page.accountCard(row).LiveWindows[0]; v.Pace != "Limit reached" || v.Projected != "" || v.RemainingPercent != "0.0%" {
		t.Fatal("full limit was presented as an extrapolation")
	}
	row.Windows[0].ResetsAt = seen
	if c := page.accountCard(row); len(c.LiveWindows) > 0 || c.Freshness == "Fresh" || len(c.Windows) != 1 {
		t.Fatal("expired reading displayed as a current window")
	}
	row.Windows[0].ResetsAt = &reset
	row.Windows[0].MeasuredAt = *seen
	if c := page.accountCard(row); c.Freshness == "Fresh" || c.LiveWindows[0].Pace != "Stale window" {
		t.Fatal("other window refreshed an old sample")
	}
	f := usagePageFixtures().reply(ops.OpUsageList, ops.UsageListResult{Version: 1, AsOf: now.UnixMilli(), Accounts: []ops.UsageAccountRow{base}})
	connect(t, f)
	srv := onbUser(t)
	for _, view := range []string{"overview", "accounts"} {
		body := mainOf(t, onbGet(t, srv, "/usage?view="+view).Body.String())
		mustHave(t, body, "subscriber@example.invalid", "Login only", "No Claude reading", "needs no console sharing")
		mustNotHave(t, body, ">Fresh<", "0.0%", "100.0%")
	}
}

func TestUsageWorkerShowsVerifiedProfiles(t *testing.T) {
	ids := []ops.UsageProfileSummary{{Harness: "claude", NativeLabel: "claude-profile@example.invalid", Sessions: 2},
		{Harness: "codex", NativeLabel: "codex-profile@example.invalid", Sessions: 1}, {Harness: "codex", Sessions: 1}}
	workers := ops.WorkersListResult{Workers: []ops.WorkerInfo{{ID: onbWorkerID, OwnerID: onbUserID, Name: "Workstation", Owner: "owner@example.invalid", Online: true}}}
	list := ops.UsageListResult{Version: 1, AsOf: time.Now().UnixMilli(), Workers: []ops.UsageWorkerRow{{ID: onbWorkerID, Online: true, Status: "ready", Profiles: ids, ProfilesOmitted: 3}}}
	f := usagePageFixtures().reply(ops.OpWorkersList, workers).reply(ops.OpUsageList, list)
	connect(t, f)
	body := mainOf(t, onbGet(t, onbAdmin(t), "/usage?view=workers").Body.String())
	mustHave(t, body, "Active subscription accounts", "Claude Code", "claude-profile@example.invalid", "Codex", "codex-profile@example.invalid", "Account unknown", "3 additional accounts", "2 sessions", "Hub owner owner@example.invalid", "See all sessions")
	mustNotHave(t, body, `class="usage-identity">owner@example.invalid`)
}
