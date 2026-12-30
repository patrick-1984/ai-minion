package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/quota"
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
			mustHave(t, body, "Claude Code", "Account unknown", "Hub owner hub-owner@example.test", `<td class="usage-choice" data-usage-choice><input type="checkbox" name="member" value="`+sid+`" form="usage-selected"`, `Move to bucket`, `id="usage-selected-count"`)
			mustHave(t, body, `id="usage-batch-open" aria-expanded="false" aria-controls="usage-batch" hidden>`)
			mustNotHave(t, body, "Start monitoring", `/usage/monitor"`, `data-usage-choice hidden`)
		case "accounts":
			mustHave(t, body, "Display name</dt><dd>Work alias<", `<td class="usage-choice" data-usage-choice><input type="checkbox" name="member" value="`+accountID+`" form="usage-selected"`, `Destination bucket`, `Move to bucket`, "Move in bulk")
			mustHave(t, body, `id="usage-batch-open" aria-expanded="false" aria-controls="usage-batch" hidden>`)
			mustNotHave(t, body, `class="usage-identity">Work alias`, `data-usage-choice hidden`)
		case "monitors":
			mustHave(t, body, `id="usage-saved-monitors"`, `data-control="start-monitor">Manage`, "Claude Code", "Account unknown")
			mustNotHave(t, body, "Move to bucket", `type="checkbox"`)
		}
	}
}

// The name of an account comes first wherever the account is listed, and its
// login stays in the details of the row.
func TestUsageAccountNameOnEveryList(t *testing.T) {
	const name, login = "Team plan", "team-login@example.test"
	account, binding := ops.UsageID("account", "named"), ops.UsageID("binding", "named")
	session := func(id string) ops.UsageSessionRow {
		return ops.UsageSessionRow{WorkerID: onbWorkerID, NativeLabel: login, AccountAlias: name, UsageSession: ops.UsageSession{
			ID: ops.UsageID("session", id), Name: id, Harness: "claude", Provider: "Anthropic", AuthMode: "subscription", AccountID: account, MonitorBinding: binding}}
	}
	saved := ops.UsageMonitor{WorkerID: onbWorkerID, SessionID: ops.UsageID("session", "managed"), Name: "managed", NativeLabel: login, AccountAlias: name,
		AccountID: account, Binding: binding, Revision: onbInviteID, Harness: "claude", Provider: "Anthropic", AuthMode: "subscription"}
	f := usagePageFixtures().reply(ops.OpWorkersList, ops.WorkersListResult{Workers: []ops.WorkerInfo{
		{ID: onbWorkerID, Name: "Build Worker", OwnerID: onbUserID, Online: true, Features: []string{proto.FeatureUsageMonitorV1}},
	}}).on(ops.OpUsageList, func(args map[string]any) (any, error) {
		if args["section"] == "workers" {
			return ops.UsageListResult{Workers: []ops.UsageWorkerRow{{ID: onbWorkerID, Name: "Build Worker", Online: true, Status: "ready",
				Profiles: []ops.UsageProfileSummary{{Harness: "claude", NativeLabel: login, AccountAlias: name, Sessions: 2}}}}}, nil
		}
		return ops.UsageListResult{Sessions: []ops.UsageSessionRow{session("managed"), session("candidate")}, Monitors: []ops.UsageMonitor{saved}}, nil
	})
	connect(t, f)
	srv := onbUser(t)
	for view, want := range map[string][]string{
		"sessions": {`<span class="usage-identity">` + name + `</span>`, `<dt>Account name</dt><dd>` + name + `</dd>`, `<dt>Native account</dt><dd>` + login + `</dd>`},
		"workers":  {`<strong>Claude Code</strong> · ` + name + `</div>`, `<span>` + name + ` · ` + login + `</span>`},
		"monitors": {`<td class="usage-monitor-account"><span class="usage-identity">` + name + `</span>`, `<span>` + name + ` · ` + login + `</span>`,
			`data-usage-candidate="candidate Build Worker Claude Code ` + name + ` ` + login + `"`},
	} {
		body := mainOf(t, onbGet(t, srv, "/usage?view="+view).Body.String())
		mustHave(t, body, want...)
		mustNotHave(t, body, `class="usage-identity">`+login)
		if rows := strings.Count(body, `<td class="usage-monitor-account"><span class="usage-identity">`+name+`<`); view == "monitors" && rows != 2 {
			t.Fatalf("the name is on %d of 2 monitor rows", rows)
		}
	}
}

// Subscriptions lists one row per provider account, so a row can be ticked
// and moved with the same provider-bucket form as Accounts. The checkbox is
// always there in the member's own view; the delegated view has none.
func TestUsageSubscriptionsRowsMoveToProviderBucket(t *testing.T) {
	f := usagePageFixtures()
	connect(t, f)
	body := mainOf(t, onbGet(t, onbUser(t), "/usage?view=overview").Body.String())
	ids := []string{ops.UsageID("account", "example"), ops.UsageID("account", "empty")}
	if n := strings.Count(body, `name="member"`); n != len(ids) {
		t.Fatalf("Subscriptions shows %d row checkboxes, want one per account (%d)", n, len(ids))
	}
	for _, id := range ids {
		mustHave(t, body, `<tr data-key="subscription-`+id+`" tabindex="-1">
  <td class="usage-choice" data-usage-choice><input type="checkbox" name="member" value="`+id+`" form="usage-selected"`)
	}
	mustHave(t, body, `aria-label="Select OpenAI Personal subscription"`, `id="usage-select-all" data-usage-select-all`,
		`<form id="usage-selected"`, `<input type="hidden" name="kind" value="provider">`, `<input type="hidden" name="view" value="overview">`,
		`<option value="b">Personal accounts</option>`, `id="usage-batch" hidden`)
	mustHave(t, body, `id="usage-batch-open" aria-expanded="false" aria-controls="usage-batch" hidden>`)
	mustNotHave(t, body, `<option value="a">Release validation</option>`, "Move in bulk", `data-usage-choice hidden`)

	res := onbPost(t, onbUser(t), "/usage/bucket", url.Values{"for_user": {onbUserID}, "view": {"overview"}, "kind": {"provider"},
		"action": {"assign"}, "selection": {"selected"}, "bucket": {"b"}, "member": ids})
	if got := res.Header().Get("HX-Redirect"); got != "/usage" {
		t.Fatalf("moving subscription rows left Subscriptions: %q %s", got, res.Body)
	}
	calls := f.called(ops.OpUsageBucketSet)
	if len(calls) != 1 || calls[0].Args["kind"] != "provider" || calls[0].Args["bucket_id"] != "b" || len(calls[0].Args["members"].([]any)) != 2 {
		t.Fatalf("subscription move = %+v", calls)
	}

	delegated := mainOf(t, onbGet(t, onbServer(t, onbSessions{role: authz.RoleAdmin, target: "alice"}), "/usage?view=overview").Body.String())
	mustNotHave(t, delegated, `name="member"`, "usage-selected", "data-usage-select-all")
}

// A tab opened before the upgrade keeps the previous usage.js, while its
// automatic refresh swaps in the new table. The new HTML keeps the hidden
// Move to bucket opener, so that script falls back to its own mode and can
// still move a row (testdata/usage_previous_script_test.js drives the old
// script against the elements rendered here; the form it submits is posted
// below as the old script would send it).
func TestUsagePreviousScriptStillMovesRows(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	f := usagePageFixtures()
	connect(t, f)
	srv := onbUser(t)
	for _, view := range []string{"accounts", "sessions", "overview"} {
		doc, err := html.Parse(strings.NewReader(onbGet(t, srv, "/usage?view="+view).Body.String()))
		if err != nil {
			t.Fatal(err)
		}
		type element struct {
			Tag   string            `json:"tag"`
			Attrs map[string]string `json:"attrs"`
		}
		var elements []element
		form := url.Values{}
		var member string
		for _, n := range find(doc, func(n *html.Node) bool { return n.Type == html.ElementNode }) {
			id, name, owner := attr(n, "id"), attr(n, "name"), attr(n, "form")
			_, choice := attrOf(n, "data-usage-choice")
			_, all := attrOf(n, "data-usage-select-all")
			inForm := false
			for p := n.Parent; p != nil; p = p.Parent {
				inForm = inForm || attr(p, "id") == "usage-selected"
			}
			if strings.HasPrefix(id, "usage-") || choice || all || (name == "member" && owner == "usage-selected") || (inForm && n.Data == "option") {
				e := element{Tag: n.Data, Attrs: map[string]string{}}
				for _, a := range n.Attr {
					e.Attrs[a.Key] = a.Val
				}
				if inForm && n.Data == "option" {
					e.Attrs["parent"] = attr(n.Parent, "name")
				}
				elements = append(elements, e)
			}
			if inForm && n.Data == "input" && attr(n, "type") == "hidden" {
				form.Add(name, attr(n, "value"))
			}
			if name == "member" && owner == "usage-selected" && member == "" {
				member = attr(n, "value")
			}
		}
		fragment, err := json.Marshal(elements)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "fragment.json")
		if err := os.WriteFile(path, fragment, 0o600); err != nil {
			t.Fatal(err)
		}
		script, _ := filepath.Abs(filepath.Join("testdata", "usage_previous_script_test.js"))
		if out, err := exec.Command(node, script, path).CombinedOutput(); err != nil {
			t.Fatalf("%s: previous script against the new fragment: %v\n%s", view, err, strings.TrimSpace(string(out)))
		}
		if member == "" || form.Get("selection") != "selected" || form.Get("action") != "assign" {
			t.Fatalf("%s: the move form lost its fields: %v member %q", view, form, member)
		}
		form.Set("bucket", "__unassigned__")
		form.Add("member", member)
		before := len(f.called(ops.OpUsageBucketSet))
		res := onbPost(t, srv, "/usage/bucket", form)
		calls := f.called(ops.OpUsageBucketSet)
		if res.Header().Get("HX-Redirect") == "" || len(calls) != before+1 || calls[len(calls)-1].Args["members"].([]any)[0] != member {
			t.Fatalf("%s: the previous script's move failed: %q %+v", view, res.Body.String(), calls)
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
	mustHave(t, body, "verified@example.test", "Stop managing", `data-control="quick-update" checked`, "Keep harness updated",
		"Update installed; restarts when the session is idle.", "Running version</dt><dd>1.2.3", "Available version</dt><dd>1.2.4", "Last maintenance check")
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
	if c := page.accountCard(row); c.Freshness == "Fresh" || c.LiveWindows[0].Pace != "Read 1h ago" {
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

func TestUsageResetForecastListsAndDetails(t *testing.T) {
	// This read crosses the Warsaw autumn clock change. It occurs ten
	// minutes after the latest balance used for the supplied estimate.
	end := time.Date(2026, time.October, 25, 1, 30, 0, 0, time.UTC)
	now := end.Add(10 * time.Minute)
	window := ops.UsageWindow{Scope: "general", Period: "rolling", UsedPercent: new(32.0),
		DurationMS: new((168 * time.Hour).Milliseconds()), ResetsAt: new(end.Add(90 * time.Minute).UnixMilli())}
	model, other, hidden := window, window, window
	model.Scope, other.Scope, hidden.Scope = "model Fable", "model Sonnet", "model Opus"
	row := ops.UsageAccountRow{WorkerID: onbWorkerID, UsageAccount: ops.UsageAccount{
		ID: ops.UsageID("reset-forecast"), Provider: "Anthropic", AuthMode: "subscription", NativeLabel: "synthetic@example.test",
		Source: "claude-usage", ObservedAt: end.UnixMilli(), Windows: []ops.UsageWindow{window, model, other, hidden},
	}}
	full := ops.UsageResetForecast{Status: "estimated", Evidence: "measured", LookbackHours: 6, Risk: "green",
		From: end.Add(-6 * time.Hour).UnixMilli(), To: end.UnixMilli(), CoveredMS: (6 * time.Hour).Milliseconds(),
		UsedPoints: new(12.0), UsedPercent: new(35.0), DemandPercent: new(35.0)}
	conditional := full
	conditional.Evidence, conditional.Partial, conditional.Risk = "if_unchanged", true, "red"
	conditional.From, conditional.CoveredMS, conditional.UsedPoints = end.Add(-2*time.Hour).UnixMilli(), (2 * time.Hour).Milliseconds(), new(25.0)
	conditional.UsedPercent, conditional.DemandPercent = new(100.0), new(1250.25)
	native := full
	native.Evidence, native.Risk, native.UsedPercent, native.DemandPercent = "native_reported", "red", new(100.0), new(116.25)
	for i, forecast := range []ops.UsageResetForecast{full, conditional, native, {Status: "insufficient_history", LookbackHours: 6}} {
		in := quota.Insight(row.Windows[i], end.UnixMilli(), now.UnixMilli(), quota.Trend{})
		in.ResetForecast = new(forecast)
		row.WindowInsights = append(row.WindowInsights, in)
	}
	rows := []ops.UsageAccountRow{row}
	info := ops.SummarizeUsage(rows, now)
	connect(t, usagePageFixtures().reply(ops.OpUsageList, ops.UsageListResult{AsOf: now.UnixMilli(), Accounts: rows, Overview: &info}))
	srv := adminServer(t)
	for _, view := range []string{"overview", "accounts"} {
		t.Run(view, func(t *testing.T) {
			res := get(t, srv, "/usage?view="+view, "X-Test-Session", userHeader)
			if res.Code != http.StatusOK {
				t.Fatalf("usage request = %d", res.Code)
			}
			doc := parse(t, res.Body.String())
			byClass := func(n *html.Node, class string) []*html.Node {
				return find(n, func(c *html.Node) bool { return attr(c, "class") == class })
			}
			head := byClass(doc, "usage-reset-forecast-head")
			if len(head) != 1 || text(head[0]) != "At reset" {
				t.Fatal("At reset is missing from the forecast heading")
			}
			cells := byClass(doc, "usage-reset-forecast")
			details := byClass(doc, "usage-reset-forecast-details")
			if len(cells) != 3 || len(details) != 4 {
				t.Fatalf("reset forecast coverage = %d preview cells and %d details", len(cells), len(details))
			}
			for i, want := range []struct{ value, evidence, risk, result string }{
				{"35%", "measured", "green", "35% used"},
				{"≈>999%* demand", "if_unchanged", "red", "1250.25% projected demand · usage capped at 100%"},
				{"116.25% demand", "native_reported", "red", "116.25% projected demand · usage capped at 100%"},
			} {
				cell := cells[i]
				if attr(cell, "data-status") != "estimated" || attr(cell, "data-evidence") != want.evidence || attr(cell, "data-risk") != want.risk ||
					attr(details[i], "data-evidence") != want.evidence {
					t.Fatalf("forecast %d lost its status, evidence or risk", i)
				}
				values := byClass(cell, "usage-reset-value")
				if len(values) != 1 || text(values[0]) != want.value {
					t.Fatalf("forecast %d rendered as %q, want %q", i, text(cell), want.value)
				}
				fixed := byClass(cell.Parent, "usage-forecast")
				if len(fixed) != 3 {
					t.Fatalf("forecast %d displaced one of the three fixed horizons", i)
				}
				for j, horizon := range []string{"+6h", "+12h", "+24h"} {
					if !strings.HasPrefix(text(fixed[j]), horizon+" Reset") {
						t.Fatalf("fixed forecast %d changed: %q", j, text(fixed[j]))
					}
				}
				mustHave(t, attr(cell, "title"), want.result)
				mustHave(t, text(details[i]), "At reset", want.result)
			}
			mustHave(t, text(details[0]), "6h covered", "24 Oct 21:30 CEST", "25 Oct 02:30 CET", "Change of 12 percentage points")
			mustHave(t, text(details[1]), "Short history", "2h covered", "If unchanged", "may be cached", "Reported change of 25 percentage points")
			mustNotHave(t, text(details[1]), "Change of 0 percentage points")
			mustHave(t, text(details[2]), "balances reported by the provider")
			mustHave(t, text(details[3]), "Forecast unavailable", "Waiting for more comparable readings")
			mustHave(t, text(doc), "At cycle-average pace", "Last balance + (points gained ÷ hours covered)", "1h 30m left projects 35%")
		})
	}
}

func TestUsageResetForecastDisclosesEvidenceAndUnavailableStates(t *testing.T) {
	from := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC).UnixMilli()
	span := (6 * time.Hour).Milliseconds()
	repeat := describeUsageResetForecast(&ops.UsageResetForecast{Status: "estimated", Evidence: "if_unchanged", LookbackHours: 6,
		From: from, To: from + span, CoveredMS: span, UsedPoints: new(0.0), UsedPercent: new(32.0), DemandPercent: new(32.0), Risk: "green"})
	mustHave(t, repeat.Description, "32% used", "If unchanged", "Reported balances matched")
	mustNotHave(t, repeat.Description, "Change of 0 percentage points")
	full := ops.UsageResetForecast{Status: "exhausted", Evidence: "if_unchanged", UsedPercent: new(100.0), Risk: "red"}
	conditionalFull := describeUsageResetForecast(&full)
	if conditionalFull.Qualifier != "full" || conditionalFull.Interval != "" {
		t.Fatalf("an exhausted balance without history shows a projection: %+v", conditionalFull)
	}
	mustHave(t, conditionalFull.Description, "100% used", "reported balance is at the allowance limit", "If unchanged", "may be cached")
	mustNotHave(t, conditionalFull.Description, "projected demand")
	full.From, full.To, full.CoveredMS, full.UsedPoints, full.DemandPercent = from, from+span, span, new(18.0), new(175.5)
	conditionalDemand := describeUsageResetForecast(&full)
	mustHave(t, conditionalDemand.Description, "175.5% projected demand · 100% reported used", "If unchanged", "6h covered")
	full.Evidence = "measured"
	measuredDemand := describeUsageResetForecast(&full)
	if measuredDemand.Value != "175.5%" || measuredDemand.Qualifier != "demand" {
		t.Fatalf("an exhausted balance hid projected demand: %+v", measuredDemand)
	}
	mustHave(t, measuredDemand.Description, "175.5% projected demand · 100% already used", "6h covered")

	for _, tc := range []struct {
		forecast                   *ops.UsageResetForecast
		status, value, description string
	}{
		{nil, "unknown", "—", "Needs a known balance and reset time"},
		{&ops.UsageResetForecast{Status: "unknown"}, "unknown", "—", "Needs a known balance and reset time"},
		{&ops.UsageResetForecast{Status: "insufficient_history"}, "insufficient_history", "—", "Waiting for more comparable readings"},
		{&ops.UsageResetForecast{Status: "stale"}, "stale", "—", "Waiting for a recent reading"},
		{&ops.UsageResetForecast{Status: "reset"}, "reset", "—", "This allowance has already reset"},
		{&ops.UsageResetForecast{Status: "exhausted", UsedPercent: new(100.0), Risk: "red"}, "exhausted", "100%", "Already at the allowance limit"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			v := describeUsageResetForecast(tc.forecast)
			if v.Status != tc.status || v.Value != tc.value || v.Interval != "" || v.Evidence != "" || v.Partial {
				t.Fatalf("forecast invented a result or interval: %+v", v)
			}
			mustHave(t, v.Description, "At reset", tc.description)
		})
	}
}
