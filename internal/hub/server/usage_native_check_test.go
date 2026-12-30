package server

import (
	"encoding/json"
	"html"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// Decode the public wire shape even on a Hub from before native_check existed.
type nativeCheckWire struct {
	CheckedAt           int64               `json:"checked_at"`
	WorkerID            string              `json:"worker_id"`
	PaceDeltaPercent    *float64            `json:"pace_delta_percent"`
	BudgetDeltaPoints   *float64            `json:"budget_delta_points"`
	ExpectedUsedPercent *float64            `json:"expected_used_percent"`
	Pace                string              `json:"pace"`
	Forecasts           []ops.UsageForecast `json:"forecasts"`
	Lookbacks           []ops.UsageLookback `json:"lookbacks"`
}

type nativeCheckWindowWire struct {
	ops.UsageWindowInsight
	Native *nativeCheckWire `json:"native_check"`
}

type nativeCheckAccountWire struct {
	ops.UsageAccountRow
	Insights []nativeCheckWindowWire `json:"window_insights"`
}

type nativeCheckUsageWire struct {
	ops.UsageListResult
	Rows []nativeCheckAccountWire `json:"accounts"`
}

func nativeCheckRead(t *testing.T, d *dashHub, headers map[string]string, query string, privateValues ...string) nativeCheckUsageWire {
	t.Helper()
	code, body, _ := d.hc.do(http.MethodGet, ops.RESTPrefix+ops.OpUsageList+"?"+query, nil, headers)
	if code != http.StatusOK {
		t.Fatalf("usage_list returned %d for %s: %s", code, query, body)
	}
	for _, key := range []string{`"quota_trends"`, `"points"`, `"native_windows"`, `"native_answer"`, `"probe_at"`} {
		if strings.Contains(body, key) {
			t.Errorf("usage_list returned private source history key %s", key)
		}
	}
	for _, value := range privateValues {
		if strings.Contains(body, value) {
			t.Error("usage_list returned out-of-scope source data")
		}
	}
	var got nativeCheckUsageWire
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func nativeCheckAccountRow(t *testing.T, list nativeCheckUsageWire, id string) nativeCheckAccountWire {
	t.Helper()
	for _, a := range list.Rows {
		if a.ID == id {
			return a
		}
	}
	t.Fatalf("account %s is missing from authorized result", id)
	return nativeCheckAccountWire{}
}

func (a nativeCheckAccountWire) limit(t *testing.T, scope string) nativeCheckWindowWire {
	t.Helper()
	if len(a.Windows) != len(a.Insights) {
		t.Fatalf("%d allowances with %d insights", len(a.Windows), len(a.Insights))
	}
	for i, w := range a.Windows {
		if w.Scope == scope {
			return a.Insights[i]
		}
	}
	t.Fatalf("no %s allowance in account %s", scope, a.ID)
	return nativeCheckWindowWire{}
}

func nativeCheckQuota(scope string, reset time.Time, percent float64) ops.UsageWindow {
	return ops.UsageWindow{Scope: scope, Period: "rolling", DurationMS: new((7 * 24 * time.Hour).Milliseconds()),
		ResetsAt: new(reset.UnixMilli()), UsedPercent: new(percent)}
}

func nativeCheckFixtureAccount(id string, at time.Time, source string, windows ...ops.UsageWindow) ops.UsageAccount {
	return ops.UsageAccount{ID: id, Provider: "Anthropic", AuthMode: "subscription", NativeLabel: "fixture@example.test",
		Source: source, Plan: "max", TimeSource: "worker_measured", ObservedAt: at.UnixMilli(), Windows: windows}
}

func nativeCheckSave(t *testing.T, d *dashHub, worker, owner string, at time.Time, a ops.UsageAccount, session bool) {
	t.Helper()
	r := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: at.UnixMilli(), Accounts: []ops.UsageAccount{a}}
	if session {
		r.Sessions = []ops.UsageSession{{ID: ops.UsageID("native check pane", worker), Name: "fixture-quota-pane", Source: "fixture",
			Provider: "Anthropic", Harness: "claude", AuthMode: "subscription", ObservedAt: at.UnixMilli(),
			AccountID: a.ID, MonitorBinding: ops.UsageID("native check binding", worker)}}
	}
	if err := d.st.SaveUsage(t.Context(), worker, owner, r, at); err != nil {
		t.Fatal(err)
	}
}

func nativeCheckRun(t *testing.T, d *dashHub, worker, owner, id string, at time.Time, windows ...ops.UsageWindow) {
	t.Helper()
	lease, err := d.st.ClaimUsagePollFor(t.Context(), worker, owner, at, true)
	if err != nil || lease.ID == "" || lease.AccountID != id || lease.WorkerID != worker {
		t.Fatalf("could not claim the intended native lease: %+v / %v", lease, err)
	}
	a := nativeCheckFixtureAccount(id, at, "claude-usage", windows...)
	if err := d.st.CompleteUsagePoll(t.Context(), lease, &a, "ready", 0, at); err != nil {
		t.Fatal(err)
	}
}

func TestUsageHTTPNativeCheckKeepsMeasurementAndForecastSeparate(t *testing.T) {
	d, _ := startUsageHTTPHub(t)
	owner := d.user("bob")
	bob, _ := d.login("bob")
	worker := d.enrol("Fixture allowance checks", owner, store.WorkerKindPrivate)
	id, legacy := ops.UsageID("native check", "weekly"), ops.UsageID("native check", "legacy redraw")
	checked := time.Now().UTC().Truncate(time.Minute).Add(-2 * time.Minute)
	measured, prior := checked.Add(-30*time.Minute), checked.Add(-90*time.Minute)
	reset, fableReset := checked.Add(84*time.Hour), checked.Add(30*time.Hour)
	discovered := prior.Add(-time.Minute)
	nativeCheckSave(t, d, worker, owner, discovered, nativeCheckFixtureAccount(id, discovered, "claude-account"), true)
	monitor := ops.UsageMonitorSetArgs{WorkerID: worker, SessionID: ops.UsageID("hub-session", worker, ops.UsageID("native check pane", worker)),
		AccountID: id, Binding: ops.UsageID("native check binding", worker), Enabled: true}
	status, body, _ := d.hc.do(http.MethodPost, ops.RESTPrefix+ops.OpUsageMonitorSet, monitor, bob)
	if status != http.StatusOK {
		t.Fatalf("mark test account: %d %s", status, body)
	}
	nativeCheckRun(t, d, worker, owner, id, prior, nativeCheckQuota("general", reset, 40))
	nativeCheckRun(t, d, worker, owner, id, checked.Add(-time.Hour), nativeCheckQuota("general", reset, 50))
	weekly := nativeCheckQuota("general", reset, 57.5)
	nativeCheckRun(t, d, worker, owner, id, measured, weekly, nativeCheckQuota("model Fable", fableReset, 23))
	oldRedraw := nativeCheckFixtureAccount(legacy, measured, "claude-statusline", nativeCheckQuota("model Sonnet", reset, 33))
	nativeCheckSave(t, d, worker, owner, measured, oldRedraw, false)
	redrawAt := checked.Add(-time.Second)
	oldRedraw.ObservedAt = redrawAt.UnixMilli()
	nativeCheckSave(t, d, worker, owner, redrawAt, oldRedraw, false)

	query := "section=accounts&worker_id=" + worker
	initial := nativeCheckAccountRow(t, nativeCheckRead(t, d, bob, query), id).limit(t, "general")
	if initial.Native != nil || initial.Reading != "older" || initial.MeasuredAt != measured.UnixMilli() ||
		len(initial.Lookbacks) != 4 || initial.Lookbacks[0].Status != "measured" || initial.Lookbacks[0].Observation == nil ||
		initial.Lookbacks[0].Observation.From != prior.UnixMilli() || initial.Lookbacks[0].Observation.UsedPoints != 17.5 {
		t.Fatalf("old genuine reading and history were not established: %+v", initial)
	}
	monitors := nativeCheckRead(t, d, bob, "section=sessions&worker_id="+worker).Monitors
	if len(monitors) != 1 || monitors[0].LastEvidence != measured.UnixMilli() || monitors[0].PrivatePrompt {
		t.Fatalf("genuine monitor evidence was not established: %+v", monitors)
	}
	oldOverview := nativeCheckRead(t, d, bob, "section=overview&worker_id="+worker).Overview
	if oldOverview == nil || len(oldOverview.Groups) != 3 {
		t.Fatalf("overview omitted established groups: %+v", oldOverview)
	}
	// The native lease only returned the general allowance this time.
	nativeCheckRun(t, d, worker, owner, id, checked, weekly)
	result := nativeCheckRead(t, d, bob, query)
	a := nativeCheckAccountRow(t, result, id)
	updated := a.limit(t, "general")
	check := updated.Native
	if check == nil || check.CheckedAt != checked.UnixMilli() || check.WorkerID != worker || check.Pace != "too_fast" ||
		check.BudgetDeltaPoints == nil || *check.BudgetDeltaPoints != 7.5 || check.PaceDeltaPercent == nil || *check.PaceDeltaPercent != 15 ||
		check.ExpectedUsedPercent == nil || *check.ExpectedUsedPercent != 50 {
		t.Fatalf("expected a separate midpoint native check with conditional +7.5 points and +15%% pace: %+v", check)
	}
	if len(check.Forecasts) != 3 || len(updated.Forecasts) != 3 {
		t.Fatalf("unexpected forecast horizons: %+v / %+v", updated.Forecasts, check.Forecasts)
	}
	for i, hours := range []int{6, 12, 24} {
		if f := check.Forecasts[i]; f.Hours != hours || f.Status != "if_unchanged" || f.UsedPercent == nil || *f.UsedPercent <= 57.5 || f.Risk != "amber" {
			t.Errorf("unexpected conditional forecast: %+v", f)
		}
		if f := updated.Forecasts[i]; f.Hours != hours || f.Status != "stale" || f.UsedPercent != nil || f.Risk != "" {
			t.Errorf("the original forecast became current: %+v", f)
		}
	}
	if len(check.Lookbacks) != 4 || check.Lookbacks[0].Hours != 1 || check.Lookbacks[0].Status != "reported" ||
		check.Lookbacks[0].Observation == nil || check.Lookbacks[0].Observation.From != checked.Add(-time.Hour).UnixMilli() ||
		check.Lookbacks[0].Observation.To != checked.UnixMilli() || check.Lookbacks[0].Observation.UsedPoints != 7.5 {
		t.Errorf("conditional comparisons did not use independently reported prior values: %+v", check.Lookbacks)
	}
	if a.ObservedAt != measured.UnixMilli() || updated.Reading != "older" || updated.MeasuredAt != measured.UnixMilli() ||
		!reflect.DeepEqual(initial.Lookbacks, updated.Lookbacks) || a.Collector == nil || a.Collector.LastProbe == nil ||
		*a.Collector.LastProbe != checked.UnixMilli() || a.Collector.LastSuccess == nil || *a.Collector.LastSuccess != measured.UnixMilli() {
		t.Fatal("a repeated result overwrote a measurement, its observed history or the collector watermark")
	}
	for _, limit := range []nativeCheckWindowWire{a.limit(t, "model Fable"), nativeCheckAccountRow(t, result, legacy).limit(t, "model Sonnet")} {
		if limit.Native != nil || limit.MeasuredAt != measured.UnixMilli() || limit.Reading != "older" {
			t.Errorf("an omitted allowance or legacy redraw qualified: %+v", limit)
		}
	}
	laterMonitors := nativeCheckRead(t, d, bob, "section=sessions&worker_id="+worker).Monitors
	if len(laterMonitors) != 1 || laterMonitors[0].LastEvidence != monitors[0].LastEvidence || laterMonitors[0].Revision != monitors[0].Revision || laterMonitors[0].PrivatePrompt {
		t.Fatalf("display-only evidence changed the monitor: %+v", laterMonitors)
	}
	newOverview := nativeCheckRead(t, d, bob, "section=overview&worker_id="+worker).Overview
	if newOverview == nil {
		t.Fatal("overview lost its quota groups")
	}
	if !reflect.DeepEqual(oldOverview.Groups, newOverview.Groups) {
		before, _ := json.Marshal(oldOverview.Groups)
		after, _ := json.Marshal(newOverview.Groups)
		t.Fatalf("a repeat changed aggregate coverage from %s to %s", before, after)
	}
	for _, group := range newOverview.Groups {
		if group.Known != 0 || group.Stale != 1 || group.MeanUsedPercent != nil || group.LatestKnown == nil {
			t.Errorf("the older group entered the fresh mean: %+v", group)
		}
	}
	for _, page := range []struct{ path, key string }{{"/usage?worker=" + worker, "subscription-"}, {"/usage?view=accounts&worker=" + worker, "account-"}} {
		body := d.page(page.path, bob)
		row := func(id string) string {
			t.Helper()
			_, rest, found := strings.Cut(body, `data-key="`+page.key+id+`"`)
			text, _, closed := strings.Cut(rest, "</tr>")
			if !found || !closed {
				t.Fatalf("%s did not render the account row", page.path)
			}
			return html.UnescapeString(text)
		}
		text := row(id)
		for _, part := range []string{"Checked again", "If unchanged", "15%", "7.5"} {
			if !strings.Contains(text, part) {
				t.Errorf("%s omitted conditional disclosure %q", page.path, part)
			}
		}
		if !strings.Contains(text, `data-risk="amber"`) && !strings.Contains(text, "Above budget") {
			t.Errorf("%s omitted the conditional elevated risk", page.path)
		}
		if old := row(legacy); strings.Contains(old, "Checked again") || strings.Contains(old, "If unchanged") {
			t.Errorf("%s assigned conditional estimates to a legacy redraw", page.path)
		}
		if page.key == "subscription-" && !strings.Contains(body, "Last known") {
			t.Error("the older average lost its historical label")
		}
		fableShown := false
		for _, window := range strings.Split(text, `<li class="usage-limit">`)[1:] {
			window, _, _ = strings.Cut(window, "</li>")
			if strings.Contains(window, "Fable · Weekly") {
				fableShown = true
				if strings.Contains(window, "Checked again") || strings.Contains(window, "If unchanged") {
					t.Errorf("%s attributed the general native check to the omitted Fable allowance", page.path)
				}
			}
		}
		if !fableShown {
			t.Errorf("%s hid the older Fable allowance", page.path)
		}
	}

	// A fresh peer affects the fresh mean independently of checked old values.
	freshAt := checked.Add(time.Second)
	fresh := nativeCheckFixtureAccount(ops.UsageID("native check", "current peer"), freshAt, "claude-statusline", nativeCheckQuota("general", reset, 31))
	nativeCheckSave(t, d, worker, owner, freshAt, fresh, false)
	mixed := nativeCheckRead(t, d, bob, "section=overview&worker_id="+worker).Overview
	if mixed == nil {
		t.Fatal("mixed view omitted the quota overview")
	}
	for _, group := range mixed.Groups {
		if group.Scope == "general" {
			if group.Known != 1 || group.Stale != 1 || group.MeanUsedPercent == nil || *group.MeanUsedPercent != 31 || group.LatestKnown != nil {
				t.Errorf("the fresh mean included the older checked account: %+v", group)
			}
			return
		}
	}
	t.Fatal("mixed group missing general allowance")
}

func TestUsageHTTPNativeCheckFollowsAuthorizedWorker(t *testing.T) {
	d, _ := startUsageHTTPHub(t)
	root, bob := d.userID("root"), d.user("bob")
	adminHeaders, _ := d.login("root")
	memberHeaders, _ := d.login("bob")
	private := d.enrol("Unshared native checker", root, store.WorkerKindPrivate)
	visible := d.enrol("Member quota source", bob, store.WorkerKindPrivate)
	id := ops.UsageID("native check", "same subscription across Workers")
	checked := time.Now().UTC().Truncate(time.Minute).Add(-2 * time.Minute)
	measured := checked.Add(-time.Hour)
	discovered := measured.Add(-time.Minute)
	reset := checked.Add(84 * time.Hour)
	weekly := nativeCheckQuota("general", reset, 43)
	nativeCheckSave(t, d, private, root, discovered, nativeCheckFixtureAccount(id, discovered, "claude-account"), true)
	nativeCheckRun(t, d, private, root, id, measured, weekly)
	memberSample := checked.Add(-25 * time.Minute)
	nativeCheckSave(t, d, visible, bob, memberSample, nativeCheckFixtureAccount(id, memberSample, "claude-usage", weekly), true)
	nativeCheckRun(t, d, private, root, id, checked, weekly)

	query := "section=accounts&worker_id="
	privateRow := nativeCheckAccountRow(t, nativeCheckRead(t, d, adminHeaders, query+private), id)
	check := privateRow.limit(t, "general").Native
	if check == nil || check.WorkerID != private || check.CheckedAt != checked.UnixMilli() || len(check.Lookbacks) != 4 ||
		check.Lookbacks[0].Status != "unchanged" || check.Lookbacks[0].Observation != nil {
		t.Fatalf("expected an authorized repeat with no manufactured zero-spend history: %+v", check)
	}
	if rows := nativeCheckRead(t, d, memberHeaders, query+private, private).Rows; len(rows) != 0 {
		t.Fatalf("a guessed Worker ID exposed private allowance evidence: %+v", rows)
	}
	for _, read := range []struct {
		headers map[string]string
		query   string
	}{{memberHeaders, "section=accounts"}, {memberHeaders, query + visible}, {adminHeaders, query + visible}} {
		row := nativeCheckAccountRow(t, nativeCheckRead(t, d, read.headers, read.query, private), id)
		if limit := row.limit(t, "general"); row.WorkerID != visible || limit.MeasuredAt != memberSample.UnixMilli() || limit.Reading != "older" || limit.Native != nil {
			t.Errorf("another Worker's report escaped the selected source: %+v / %+v", row, limit)
		}
	}
}

func TestUsageHTTPRefreshRetainsPreviousCheck(t *testing.T) {
	d, _ := startUsageHTTPHub(t)
	owner := d.user("bob")
	bob, _ := d.login("bob")
	worker := d.enrol("Fixture allowance refresh", owner, store.WorkerKindPrivate)
	legacyLink := d.connectReadbackWorker(worker, owner, nil, false, nil)
	id := ops.UsageID("manual refresh retained native check")
	checked := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	measured, prior := checked.Add(-30*time.Minute), checked.Add(-time.Hour)
	reset := checked.Add(84 * time.Hour)
	discovered := prior.Add(-time.Minute)
	nativeCheckSave(t, d, worker, owner, discovered, nativeCheckFixtureAccount(id, discovered, "claude-account"), true)
	nativeCheckRun(t, d, worker, owner, id, prior, nativeCheckQuota("general", reset, 50))
	weekly := nativeCheckQuota("general", reset, 57.5)
	nativeCheckRun(t, d, worker, owner, id, measured, weekly, nativeCheckQuota("model Fable", reset, 23))
	nativeCheckRun(t, d, worker, owner, id, checked, weekly)

	query := "section=accounts&worker_id=" + worker
	before := nativeCheckAccountRow(t, nativeCheckRead(t, d, bob, query), id)
	previous := before.limit(t, "general")
	if previous.Native == nil || previous.Native.CheckedAt != checked.UnixMilli() || previous.Reading != "older" ||
		previous.MeasuredAt != measured.UnixMilli() || before.Collector == nil || before.Collector.NextDue == nil ||
		*before.Collector.NextDue <= time.Now().UnixMilli() || before.Collector.Status != "ready" {
		t.Fatalf("fixture lacked a current repeat in cooldown: %+v / %+v", previous, before.Collector)
	}
	if omitted := before.limit(t, "model Fable"); omitted.Native != nil || omitted.MeasuredAt != measured.UnixMilli() {
		t.Fatalf("fixture accidentally confirmed the omitted model: %+v", omitted)
	}
	overviewQuery := "section=overview&worker_id=" + worker
	previousOverview := nativeCheckRead(t, d, bob, overviewQuery).Overview
	if previousOverview == nil || previousOverview.Budget == nil || previousOverview.Budget.Rechecked != 1 ||
		len(previousOverview.Groups) != 2 || previousOverview.Groups[0].LatestKnown == nil {
		t.Fatalf("fixture lacked checked and historical overview data: %+v", previousOverview)
	}
	allowanceHTML := func(path, prefix string) (string, string) {
		t.Helper()
		body := d.page(path, bob)
		_, row, found := strings.Cut(body, `data-key="`+prefix+id+`"`)
		row, _, closed := strings.Cut(row, "</tr>")
		if !found || !closed {
			t.Fatalf("%s did not render the checked account", path)
		}
		return html.UnescapeString(row), body
	}
	checkViews := func() {
		t.Helper()
		for _, v := range []struct{ path, prefix string }{{"/usage?worker=" + worker, "subscription-"}, {"/usage?view=accounts&worker=" + worker, "account-"}} {
			row, body := allowanceHTML(v.path, v.prefix)
			for _, want := range []string{"Checked again", "If unchanged", "15% too fast", "7.5 pts ahead", `data-risk="amber"`, "Fable · Weekly"} {
				if !strings.Contains(row, want) {
					t.Errorf("%s omitted %q from the checked account row", v.path, want)
				}
			}
			for _, li := range strings.Split(row, `<li class="usage-limit">`)[1:] {
				limit, _, _ := strings.Cut(li, "</li>")
				if strings.Contains(limit, "Fable · Weekly") && strings.Contains(limit, "If unchanged") {
					t.Errorf("%s attributed the general check to Fable", v.path)
				}
			}
			if v.prefix == "account-" && (!strings.Contains(row, "Last native reply") || !strings.Contains(row, "Last query attempt") ||
				!strings.Contains(row, "Last collector measurement") || strings.Contains(row, "Last successful query")) {
				t.Error("Accounts must distinguish the measurement, reply and attempt")
			}
			if v.prefix == "subscription-" && (!strings.Contains(body, `data-level="rechecked"><b>1</b> checked again`) || !strings.Contains(body, "Last known")) {
				t.Error("Subscriptions lost the checked count or historical mean")
			}
		}
	}
	checkViews()

	// This is the owner form's actual route and filtered view. The approved old
	// link advertises no usage operation, so no inventory or provider call is possible.
	form := "for_user=" + owner + "&view=overview&filter_worker=" + worker
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, d.hc.base+"/usage/refresh", strings.NewReader(form))
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range bob {
		req.Header.Set(key, value)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	response, err := d.hc.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var receipt strings.Builder
	err = response.Write(&receipt)
	_ = response.Body.Close()
	if err != nil || response.StatusCode != http.StatusOK || response.Header.Get("X-Usage-Refresh") != "ready" ||
		!strings.Contains(receipt.String(), "1 waiting for their next eligible check") {
		t.Fatalf("expected eligible refresh held by cooldown: %v / %s", err, receipt.String())
	}

	after := nativeCheckAccountRow(t, nativeCheckRead(t, d, bob, query), id)
	current := after.limit(t, "general")
	if current.Native == nil {
		t.Error("Refresh discarded the prior confirmed native check during cooldown")
	} else {
		got, want := current.Native, previous.Native
		if got.CheckedAt != want.CheckedAt || got.WorkerID != want.WorkerID || got.Pace != want.Pace ||
			!reflect.DeepEqual(got.BudgetDeltaPoints, want.BudgetDeltaPoints) || !reflect.DeepEqual(got.PaceDeltaPercent, want.PaceDeltaPercent) ||
			!reflect.DeepEqual(got.ExpectedUsedPercent, want.ExpectedUsedPercent) || !reflect.DeepEqual(got.Lookbacks, want.Lookbacks) ||
			len(got.Forecasts) != len(want.Forecasts) {
			t.Errorf("Refresh changed the earlier native check or its conditional figures: %+v / %+v", want, got)
		}
		for i, f := range got.Forecasts {
			if i >= len(want.Forecasts) {
				break
			}
			old := want.Forecasts[i]
			// Projections advance with the page clock, even though their source is fixed.
			if f.Hours != old.Hours || f.Status != old.Status || f.Risk != old.Risk || f.UsedPercent == nil || old.UsedPercent == nil ||
				*f.UsedPercent < *old.UsedPercent-0.02 || *f.UsedPercent > *old.UsedPercent+0.02 {
				t.Errorf("Refresh changed the %dh forecast: %+v / %+v", old.Hours, old, f)
			}
		}
	}
	if after.ObservedAt != before.ObservedAt || current.MeasuredAt != previous.MeasuredAt || current.Reading != previous.Reading ||
		!reflect.DeepEqual(current.Lookbacks, previous.Lookbacks) || !reflect.DeepEqual(current.Forecasts, previous.Forecasts) {
		t.Error("Refresh overwrote the measured reading or its history")
	}
	if omitted := after.limit(t, "model Fable"); omitted.Native != nil || omitted.MeasuredAt != measured.UnixMilli() {
		t.Errorf("Refresh confirmed the omitted model: %+v", omitted)
	}
	if c := after.Collector; c == nil || c.NextDue == nil || *c.NextDue < checked.Add(5*time.Minute).UnixMilli() ||
		c.ActiveWorker != before.Collector.ActiveWorker || c.PreferredWorker != before.Collector.PreferredWorker ||
		!reflect.DeepEqual(c.LastProbe, before.Collector.LastProbe) || !reflect.DeepEqual(c.LastSuccess, before.Collector.LastSuccess) {
		t.Errorf("Refresh extended the observation, skipped cooldown or changed source: %+v", c)
	}
	if lease, err := d.st.ClaimUsagePollFor(t.Context(), worker, owner, checked.Add(4*time.Minute), true); err != nil || lease.ID != "" {
		t.Errorf("Refresh permitted an early native lease: %+v / %v", lease, err)
	}
	if n := legacyLink.opened(); n != 0 {
		t.Errorf("Refresh opened %d unexpected streams to a Worker without usage support", n)
	}
	overview := nativeCheckRead(t, d, bob, overviewQuery).Overview
	if overview == nil || !reflect.DeepEqual(overview.Budget, previousOverview.Budget) || !reflect.DeepEqual(overview.Groups, previousOverview.Groups) {
		t.Errorf("Refresh changed the checked count or historical averages: %+v", overview)
	}
	checkViews()
	d.user("separate-viewer")
	viewer, _ := d.login("separate-viewer")
	if leaked := nativeCheckRead(t, d, viewer, query, id, worker); len(leaked.Rows) != 0 {
		t.Error("Refresh exposed the checked account to a different owner")
	}
	if after.Collector == nil || after.Collector.NextDue == nil {
		t.Fatal("Refresh did not leave a native check scheduled")
	}
	// The store clock now advances to the next deadline, while the HTTP
	// view is still at wall time. A future lease cannot qualify a check
	// before its start. The store test covers the actual in-flight interval.
	due := time.UnixMilli(*after.Collector.NextDue).Add(time.Second)
	replacement, err := d.st.ClaimUsagePollFor(t.Context(), worker, owner, due, true)
	if err != nil || replacement.ID == "" || replacement.AccountID != id {
		t.Fatalf("next eligible native check was not claimable: %+v / %v", replacement, err)
	}
	during := nativeCheckAccountRow(t, nativeCheckRead(t, d, bob, query), id).limit(t, "general")
	if during.Native != nil || during.MeasuredAt != measured.UnixMilli() {
		t.Errorf("a future lease qualified a check before its start: %+v", during)
	}
	if err := d.st.CompleteUsagePoll(t.Context(), replacement, nil, "unavailable", 0, due); err != nil {
		t.Fatal(err)
	}
	failed := nativeCheckAccountRow(t, nativeCheckRead(t, d, bob, query), id).limit(t, "general")
	if failed.Native != nil || failed.MeasuredAt != measured.UnixMilli() {
		t.Errorf("an unavailable replacement restored the old check or erased the reading: %+v", failed)
	}
}

// An answer the store refuses ends its check with a visible status and is
// reported. It does not stay an open query without a trace.
func TestUsageRefusedNativeAnswerSettlesTheCheck(t *testing.T) {
	d, _ := startUsageHTTPHub(t)
	owner := d.user("bob")
	bob, _ := d.login("bob")
	worker := d.enrol("Fixture refused answer", owner, store.WorkerKindPrivate)
	id, at := ops.UsageID("native check", "refused"), time.Now().UTC()
	nativeCheckSave(t, d, worker, owner, at, nativeCheckFixtureAccount(id, at, "claude-account"), true)
	lease, err := d.st.ClaimUsagePollFor(t.Context(), worker, owner, at, true)
	if err != nil || lease.AccountID != id {
		t.Fatalf("lease %+v, %v", lease, err)
	}
	u := &usageCollector{db: d.st}
	answer := nativeCheckFixtureAccount(id, at.Add(time.Hour), "claude-usage", nativeCheckQuota("general", at.Add(24*time.Hour), 21))
	if err := u.settle(t.Context(), lease, &answer, "ready", 0); err == nil {
		t.Fatal("the refused answer was not reported")
	}
	row := nativeCheckAccountRow(t, nativeCheckRead(t, d, bob, "section=accounts"), id)
	if row.Collector == nil || row.Collector.Status != "unavailable" || len(row.Windows) != 0 {
		t.Fatalf("after a refused answer: %+v", row)
	}
	// Nothing is left to settle once another check has taken over.
	if err := u.settle(t.Context(), lease, &answer, "ready", 0); err == nil {
		t.Fatal("a refused answer of an ended check was not reported")
	}
	if err := u.settle(t.Context(), lease, nil, "unavailable", 0); err != nil {
		t.Fatalf("an ended check: %v", err)
	}
}
