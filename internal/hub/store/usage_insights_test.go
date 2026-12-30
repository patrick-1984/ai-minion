package store

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func TestUsageTelemetrySnapshotApprovalAndBound(t *testing.T) {
	s := openTest(t)
	workers, _, now := usageFixture(t, s, 0)
	a, b := workers[0], workers[1]
	account := func(id string, consumed float64) ops.UsageAccount {
		return ops.UsageAccount{ID: ops.UsageID("telemetry", id), Provider: "OpenAI", AuthMode: "subscription", Source: "codex-app-server",
			Windows: []ops.UsageWindow{insightReportWindow("general", 168*time.Hour, now.Add(100*time.Hour), consumed)}}
	}
	shared := account("both", 20)
	older := account("oldest", 11)
	saveInsightReport(t, s, a, now.Add(-time.Hour), nil, older)
	var batch []ops.UsageAccount
	for i := range usageTelemetryAccountsLimit - 1 {
		batch = append(batch, account(fmt.Sprint(i), 40))
	}
	batch = append(batch, shared)
	saveInsightReport(t, s, a, now.Add(-time.Minute), nil, batch...)
	other := shared
	other.Windows = account("both", 91).Windows
	unique := account("other-worker", 78)
	saveInsightReport(t, s, b, now, nil, other, unique)

	read := func(wantConsumed float64, wantUnique bool) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		got, err := s.ReadUsageTelemetry(ctx, now)
		if err != nil || len(got) != usageTelemetryAccountsLimit {
			t.Fatalf("snapshot size %d, error %v", len(got), err)
		}
		seen := map[string]bool{}
		for i, row := range got {
			if seen[row.ID] || row.ID == older.ID || len(row.WindowInsights) != 1 || row.WindowInsights[0].Reading != "current" {
				t.Fatalf("invalid or duplicate row %d: %+v", i, row)
			}
			seen[row.ID] = true
			if row.ID == shared.ID && (row.Windows[0].UsedPercent == nil || *row.Windows[0].UsedPercent != wantConsumed) {
				t.Fatalf("wrong source for shared account: %+v", row)
			}
		}
		if !seen[shared.ID] || seen[unique.ID] != wantUnique {
			t.Fatalf("unexpected source selection: shared %t, second Worker's unique account %t", seen[shared.ID], seen[unique.ID])
		}
	}
	// An unrelated write transaction can hold SQLite's write lock while the
	// telemetry reader takes a consistent deferred snapshot.
	writing, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writing.Rollback() }()
	read(91, true)
	if err := writing.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(t.Context(), `UPDATE workers SET approval='pending' WHERE id=?`, b.ID); err != nil {
		t.Fatal(err)
	}
	read(20, false)
}

func TestUsageTelemetryExpiredAccountsDoNotUseExportBudget(t *testing.T) {
	s := openTest(t)
	workers, _, now := usageFixture(t, s, 0)
	a, b := workers[0], workers[1]
	const week = 168 * time.Hour
	account := func(name string, scope string, reset time.Time, used float64) ops.UsageAccount {
		return ops.UsageAccount{ID: ops.UsageID("telemetry", name), Provider: "OpenAI", AuthMode: "subscription",
			Source: "codex-app-server", Windows: []ops.UsageWindow{insightReportWindow(scope, week, reset, used)}}
	}
	valid := account("older-current", "general", now.Add(100*time.Hour), 19)
	undated := account("no-reset", "general", now.Add(100*time.Hour), 0)
	undated.Windows[0].ResetsAt = nil
	selected := account("merged", "general", now.Add(-time.Minute), 98)
	selected.Provider, selected.Source, selected.Plan = "Anthropic", "claude-statusline", "max"
	peer := selected
	peer.Windows = []ops.UsageWindow{insightReportWindow("general", week, now.Add(100*time.Hour), 31)}
	saveInsightReport(t, s, b, now.Add(-5*time.Minute), nil, peer)
	saveInsightReport(t, s, a, now.Add(-4*time.Minute), nil, valid, undated)
	saveInsightReport(t, s, a, now.Add(-2*time.Minute), nil, selected)
	expired := make([]ops.UsageAccount, 0, usageTelemetryAccountsLimit+1)
	for i := range usageTelemetryAccountsLimit + 1 {
		expired = append(expired, account(fmt.Sprintf("expired-%d", i), "general", now, 75))
	}
	saveInsightReport(t, s, a, now, nil, expired...)

	read := func(want map[string]float64) {
		t.Helper()
		got, err := s.ReadUsageTelemetry(t.Context(), now)
		if err != nil || len(got) != len(want) {
			t.Fatalf("eligible account count %d, want %d, err %v", len(got), len(want), err)
		}
		for _, row := range got {
			used, ok := want[row.ID]
			if !ok || len(row.Windows) != 1 || row.Windows[0].UsedPercent == nil || *row.Windows[0].UsedPercent != used ||
				len(row.WindowInsights) != 1 || row.WindowInsights[0].Reading != "current" {
				t.Fatalf("expired window displaced eligible usage: %+v", row)
			}
			delete(want, row.ID)
		}
	}
	read(map[string]float64{valid.ID: 19, undated.ID: 0, selected.ID: 31})
	if _, err := s.SetUsageCollector(t.Context(), workers, ops.UsageCollectorSetArgs{AccountID: selected.ID, WorkerID: a.ID}); err != nil {
		t.Fatal(err)
	}
	// An explicitly selected source's expired balance is not revived by a
	// different Worker, even when that Worker's latest cycle is still open.
	read(map[string]float64{valid.ID: 19, undated.ID: 0})
}

func saveInsightReport(t *testing.T, s *Store, w ops.WorkerInfo, at time.Time, sessions []ops.UsageSession, accounts ...ops.UsageAccount) {
	t.Helper()
	stamp := at.UnixMilli()
	sessions = slices.Clone(sessions)
	for i := range sessions {
		sessions[i].ObservedAt = stamp
	}
	for i := range accounts {
		accounts[i].ObservedAt = stamp
	}
	if err := s.SaveUsage(t.Context(), w.ID, w.OwnerID, ops.UsageReport{
		Version: ops.UsageVersion, Complete: true, ObservedAt: stamp, Accounts: accounts, Sessions: sessions,
	}, at); err != nil {
		t.Fatal(err)
	}
}

func insightReportWindow(scope string, duration time.Duration, reset time.Time, used float64) ops.UsageWindow {
	return ops.UsageWindow{Scope: scope, Period: "rolling", DurationMS: new(duration.Milliseconds()), ResetsAt: new(reset.UnixMilli()), UsedPercent: new(used)}
}

func readInsightWindow(t *testing.T, s *Store, w ops.WorkerInfo, now time.Time, accountID string, duration time.Duration) (ops.UsageAccountRow, ops.UsageWindow, ops.UsageWindowInsight) {
	t.Helper()
	page, err := s.ReadUsage(t.Context(), []ops.WorkerInfo{w}, w.OwnerID, ops.UsageListArgs{Section: "accounts"}, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range page.Accounts {
		if a.ID != accountID {
			continue
		}
		if len(a.WindowInsights) != len(a.Windows) {
			t.Fatalf("account %s has %d insights for %d allowances", a.ID, len(a.WindowInsights), len(a.Windows))
		}
		for i, w := range a.Windows {
			if w.DurationMS != nil && *w.DurationMS == duration.Milliseconds() {
				return a, w, a.WindowInsights[i]
			}
		}
	}
	t.Fatalf("account %s missing allowance %s", accountID, duration)
	return ops.UsageAccountRow{}, ops.UsageWindow{}, ops.UsageWindowInsight{}
}

func TestUsageResetForecastStoredSelection(t *testing.T) {
	t.Run("first reply retained an older balance", func(t *testing.T) {
		testUsageResetForecastStoredSelection(t, 20, "if_unchanged", true)
	})
	t.Run("first reply changed the balance", func(t *testing.T) {
		testUsageResetForecastStoredSelection(t, 19, "measured", false)
	})
}

func testUsageResetForecastStoredSelection(t *testing.T, initialUsed float64, firstEvidence string, firstRepeat bool) {
	t.Helper()
	s := openTest(t)
	now, account, session := nativeCheckAccountFixture()
	const owner = "usage-reset-observer"
	w := ops.WorkerInfo{ID: monitorWorker(t, s, owner, 1), OwnerID: owner, Online: true}
	const week = 7 * 24 * time.Hour
	first := now.Add(time.Minute)
	measured := first.Add(6 * time.Hour)
	checked := measured.Add(30 * time.Minute)
	reset := measured.Add(90 * time.Minute)
	account.Windows = []ops.UsageWindow{insightReportWindow("general", week, reset, initialUsed)}
	seedNativeCheckAccount(t, s, w, now, account, session)

	check := func(at time.Time, used float64) {
		t.Helper()
		lease := claimNativeCheck(t, s, w, account.ID, at)
		reply := account
		reply.Windows = []ops.UsageWindow{insightReportWindow("general", week, reset, used)}
		reply.ObservedAt = at.UnixMilli()
		if err := s.CompleteUsagePoll(t.Context(), lease, &reply, "ready", 0, at); err != nil {
			t.Fatal(err)
		}
	}
	check(first, 20)
	var repeated bool
	if err := s.db.QueryRowContext(t.Context(), `SELECT json_extract(windows,'$[0].points[0].repeated') FROM usage_native_checks
		WHERE worker_id=? AND account_id=?`, w.ID, account.ID).Scan(&repeated); err != nil || repeated != firstRepeat {
		t.Fatalf("first accepted checkpoint repeat = %t, want %t (%v)", repeated, firstRepeat, err)
	}
	check(first.Add(30*time.Minute), 20)
	check(measured, 32)
	_, _, changed := readInsightWindow(t, s, w, measured, account.ID, week)
	if f := changed.ResetForecast; f == nil || f.Evidence != firstEvidence || f.From != first.UnixMilli() ||
		f.To != measured.UnixMilli() || f.DemandPercent == nil || *f.DemandPercent != 35 {
		t.Fatalf("change with a matching check and native history: %+v", f)
	}

	check(checked, 32)
	row, window, recent := readInsightWindow(t, s, w, checked, account.ID, week)
	if window.UsedPercent == nil || *window.UsedPercent != 32 || recent.MeasuredAt != measured.UnixMilli() || recent.Reading != "older" ||
		len(recent.Forecasts) != 3 || recent.Forecasts[0].Status != "reset" || recent.Forecasts[0].UsedPercent != nil || recent.NativeCheck == nil ||
		recent.NativeCheck.CheckedAt != checked.UnixMilli() {
		t.Fatalf("the check altered the measured or fixed-horizon evidence: %+v / %+v", window, recent)
	}
	f := recent.ResetForecast
	if f == nil || f.Status != "estimated" || f.Evidence != "if_unchanged" || f.Partial || f.LookbackHours != 6 ||
		f.From != first.Add(30*time.Minute).UnixMilli() || f.To != checked.UnixMilli() || f.CoveredMS != (6*time.Hour).Milliseconds() ||
		f.UsedPoints == nil || *f.UsedPoints != 12 || f.UsedPercent == nil || *f.UsedPercent != 34 ||
		f.DemandPercent == nil || *f.DemandPercent != 34 || f.Risk != "green" {
		t.Fatalf("stored forecast used the wrong history or amount: %+v", f)
	}
	encoded, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	var decoded ops.UsageAccountRow
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(encoded), `"reset_forecast"`) != 1 || len(decoded.WindowInsights) != 1 ||
		!reflect.DeepEqual(decoded.WindowInsights[0].ResetForecast, f) {
		t.Fatalf("serialized account has a different or duplicate reset forecast: %s", encoded)
	}
	telemetry, err := s.ReadUsageTelemetry(t.Context(), checked)
	if err != nil || len(telemetry) != 1 || len(telemetry[0].WindowInsights) != 1 ||
		!reflect.DeepEqual(telemetry[0].WindowInsights[0].ResetForecast, f) {
		t.Fatalf("telemetry snapshot disagrees with selected forecast: %+v, %v", telemetry, err)
	}

	expiredCheck := checked.Add(ops.UsageMeterMaxAge + time.Millisecond)
	_, _, old := readInsightWindow(t, s, w, expiredCheck, account.ID, week)
	if old.NativeCheck != nil || old.ResetForecast == nil || old.ResetForecast.Status != "stale" ||
		old.ResetForecast.UsedPercent != nil || old.ResetForecast.DemandPercent != nil {
		t.Fatalf("past freshness limit retained a forecast: %+v", old)
	}
	missing, err := json.Marshal(old.ResetForecast)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(missing, &fields); err != nil || len(fields) != 4 ||
		string(fields["used_percent"]) != "null" || string(fields["demand_percent"]) != "null" {
		t.Fatalf("unavailable projection must use null values and omit the evidence: %s (%v)", missing, err)
	}
}

func TestUsageInsightsLegacyRedrawKeepsMeasurementAge(t *testing.T) {
	s := openTest(t)
	workers, _, started := usageFixture(t, s, 0)
	w := workers[0]
	const week = 168 * time.Hour
	reset := started.Add(week / 2)
	accountID := ops.UsageID("insight", "legacy-account")
	session := ops.UsageSession{ID: ops.UsageID("insight", "legacy-session"), Name: "legacy-claude", Harness: "claude",
		AccountID: accountID, Provider: "Anthropic", AuthMode: "subscription", Source: "session-host"}
	a := ops.UsageAccount{ID: accountID, SourceSessionID: session.ID, Provider: "Anthropic", AuthMode: "subscription",
		Source: "claude-statusline", Windows: []ops.UsageWindow{insightReportWindow("general", week, reset, 20)}}
	saveInsightReport(t, s, w, started, []ops.UsageSession{session}, a)
	_, _, first := readInsightWindow(t, s, w, started, accountID, week)
	if first.MeasuredAt != started.UnixMilli() || first.Reading != "current" {
		t.Fatalf("the initial legacy reading was missing: %+v", first)
	}

	redrawn := started.Add(time.Hour)
	// This old source stamps the same reading again without a matching
	// process binding. Its display value remains usable as older evidence.
	saveInsightReport(t, s, w, redrawn, []ops.UsageSession{session}, a)
	_, window, in := readInsightWindow(t, s, w, redrawn, accountID, week)
	if len(in.Lookbacks) != 4 || in.Lookbacks[0].Hours != 1 {
		t.Fatalf("expected a one-hour lookback slot: %+v", in.Lookbacks)
	}
	if observation := in.Lookbacks[0].Observation; observation != nil {
		t.Errorf("the unbound redraw fabricated a one-hour comparison: %+v", observation)
	}
	if window.UsedPercent == nil || *window.UsedPercent != 20 || in.MeasuredAt != started.UnixMilli() || in.Reading != "older" || in.Pace != "stale" {
		t.Fatalf("the unbound redraw replaced or refreshed older usage: %+v / %+v", window, in)
	}
	for _, f := range in.Forecasts {
		if f.Status != "stale" || f.UsedPercent != nil || f.Risk != "" {
			t.Errorf("older evidence produced a live forecast: %+v", f)
		}
	}

	// An equal process-bound reading can establish a real idle interval.
	session.MonitorBinding = ops.UsageID("binding", "legacy-session")
	firstBound := redrawn.Add(time.Hour)
	saveInsightReport(t, s, w, firstBound, []ops.UsageSession{session}, a)
	_, _, nowBound := readInsightWindow(t, s, w, firstBound, accountID, week)
	if nowBound.Reading != "current" || nowBound.MeasuredAt != firstBound.UnixMilli() || nowBound.Lookbacks[0].Observation != nil {
		t.Fatalf("first matched exporter reading reused the unbound redraw: %+v", nowBound)
	}
	secondBound := firstBound.Add(time.Hour)
	saveInsightReport(t, s, w, secondBound, []ops.UsageSession{session}, a)
	_, _, next := readInsightWindow(t, s, w, secondBound, accountID, week)
	if ob := next.Lookbacks[0].Observation; ob == nil || ob.From != firstBound.UnixMilli() || ob.To != secondBound.UnixMilli() || ob.UsedPoints != 0 || ob.PaceDeltaPercent != -100 {
		t.Fatalf("a real process-bound idle interval was omitted or misdated: %+v", ob)
	}
}

func TestUsageInsightsCarriedWindowCannotSeedAnotherSession(t *testing.T) {
	s := openTest(t)
	workers, _, started := usageFixture(t, s, 0)
	w := workers[0]
	const week = 168 * time.Hour
	reset := started.Add(week / 2)
	accountID, controlID := ops.UsageID("insight", "verified-account"), ops.UsageID("insight", "control-account")
	const verifiedLogin = "profile@example.test"
	identity := ops.UsageAccount{ID: accountID, Provider: "Anthropic", AuthMode: "subscription", Source: "native-account", NativeLabel: verifiedLogin}
	saveInsightReport(t, s, w, started.Add(-time.Minute), nil, identity)
	session := func(name, account string) ops.UsageSession {
		return ops.UsageSession{ID: ops.UsageID("insight", name), Name: name, Harness: "claude", AccountID: account,
			Provider: "Anthropic", AuthMode: "subscription", Source: "session-host", MonitorBinding: ops.UsageID("binding", name)}
	}
	a, b, control := session("claude-a", accountID), session("claude-b", accountID), session("claude-control", controlID)
	sessions := []ops.UsageSession{a, b, control}
	report := func(p ops.UsageSession, window ops.UsageWindow) ops.UsageAccount {
		return ops.UsageAccount{ID: p.AccountID, SourceSessionID: p.ID, Provider: "Anthropic", AuthMode: "subscription",
			Source: "claude-statusline", Windows: []ops.UsageWindow{window}}
	}
	saveInsightReport(t, s, w, started, sessions, report(a, insightReportWindow("general", week, reset, 10)))
	partialAt := started.Add(20 * time.Minute)
	saveInsightReport(t, s, w, partialAt, sessions, report(b, insightReportWindow("general", 5*time.Hour, partialAt.Add(3*time.Hour), 30)))
	row, carried, in := readInsightWindow(t, s, w, partialAt, accountID, week)
	if row.NativeLabel != verifiedLogin || row.SourceSessionID != ops.UsageID("hub-session", w.ID, b.ID) ||
		len(row.Windows) != 2 || in.MeasuredAt != started.UnixMilli() || carried.UsedPercent == nil || *carried.UsedPercent != 10 {
		t.Fatalf("expected the same verified account with a carried weekly window next to B's short window: %+v / %+v", row, in)
	}

	for i, percent := range []float64{20, 22} {
		at := started.Add(time.Duration(i+1) * time.Hour)
		weekWindow := insightReportWindow("general", week, reset, percent)
		saveInsightReport(t, s, w, at, sessions, report(b, weekWindow), report(control, weekWindow))
		_, _, got := readInsightWindow(t, s, w, at, accountID, week)
		_, _, want := readInsightWindow(t, s, w, at, controlID, week)
		if len(got.Lookbacks) != 4 || got.Lookbacks[0].Hours != 1 || got.MeasuredAt != at.UnixMilli() {
			t.Fatalf("weekly reading missing for B: %+v", got)
		}
		lastHour := got.Lookbacks[0]
		if i == 0 {
			if lastHour.Status != "insufficient_history" || lastHour.Observation != nil || got.Basis != "cycle_average" {
				t.Errorf("B's first weekly sample borrowed A's history: %+v / basis %q", lastHour, got.Basis)
			}
		} else if ob := lastHour.Observation; lastHour.Status != "measured" || ob == nil || got.Basis != "recent_trend" ||
			ob.From != at.Add(-time.Hour).UnixMilli() || ob.To != at.UnixMilli() || ob.UsedPoints != 2 {
			t.Errorf("B's second weekly sample did not compare its own measured endpoints: %+v / %+v", lastHour, ob)
		}
		if !reflect.DeepEqual(got.Forecasts, want.Forecasts) || !reflect.DeepEqual(got.Lookbacks, want.Lookbacks) {
			t.Errorf("%dh: B's forecast or history differs from an independent account given only B's samples", i+1)
		}
		if f := got.ResetForecast; !reflect.DeepEqual(f, want.ResetForecast) || f == nil ||
			i == 0 && (f.Basis != "cycle_average" || f.From != reset.Add(-week).UnixMilli()) || i == 1 && (f.Evidence != "measured" || !f.Partial || f.From != at.Add(-time.Hour).UnixMilli()) {
			t.Errorf("%dh: reset forecast borrowed the carried endpoint or missed measured history: %+v", i+1, f)
		}
	}
}

func TestUsageInsightsByteLimitCursorIncludesEveryAccount(t *testing.T) {
	s := openTest(t)
	workers, _, now := usageFixture(t, s, 0)
	w := workers[0]
	windows := make([]ops.UsageWindow, 32)
	for i := range windows {
		scope := fmt.Sprintf("%s-%02d", strings.Repeat("model-", 12), i)
		windows[i] = insightReportWindow(scope, 168*time.Hour, now.Add(72*time.Hour), 45)
	}
	var accounts []ops.UsageAccount
	var ids []string
	unenrichedBytes := 0
	for i := range 72 {
		id := ops.UsageID("byte-page", fmt.Sprint(i))
		ids = append(ids, id)
		a := ops.UsageAccount{ID: id, Provider: "OpenAI", AuthMode: "subscription", Source: "codex-app-server", ObservedAt: now.UnixMilli(), Windows: windows}
		accounts = append(accounts, a)
		body, err := json.Marshal(ops.UsageAccountRow{UsageAccount: a, WorkerID: w.ID, WorkerName: w.Name, Sources: []ops.UsageSource{{WorkerID: w.ID, Label: w.Name}}})
		if err != nil {
			t.Fatal(err)
		}
		unenrichedBytes += len(body) + 1
	}
	if unenrichedBytes >= 700<<10 {
		t.Fatalf("unenriched fixture already exceeds the account page budget: %d bytes", unenrichedBytes)
	}
	saveInsightReport(t, s, w, now, nil, accounts...)
	slices.Sort(ids)
	for _, mode := range []string{"ordinary", "metric-keys"} {
		t.Run(mode, func(t *testing.T) {
			args := ops.UsageListArgs{Section: "accounts", Limit: 200}
			readPage := s.ReadUsage
			if mode == "metric-keys" {
				readPage = func(ctx context.Context, authorized []ops.WorkerInfo, owner string, args ops.UsageListArgs, now time.Time) (ops.UsageListResult, error) {
					return s.ReadUsageWithMetricKeys(ctx, authorized, owner, args, now, func(row *ops.UsageAccountRow) {
						const syntheticKey = "0123456789abcdef0123456789abcdef"
						row.MetricAccount = syntheticKey
						for i := range row.WindowInsights {
							row.WindowInsights[i].MetricWindow = syntheticKey
						}
					})
				}
			}
			var seen []string
			for pageIndex := 0; ; pageIndex++ {
				page, err := readPage(t.Context(), workers[:1], w.OwnerID, args, now)
				if err != nil {
					t.Fatal(err)
				}
				body, err := json.Marshal(page.Accounts)
				if err != nil || len(body) > (700<<10)+2 || len(page.Accounts) == 0 || pageIndex >= len(ids) {
					t.Fatalf("invalid account page %d: %d bytes, %d accounts, err %v", pageIndex, len(body), len(page.Accounts), err)
				}
				for _, a := range page.Accounts {
					if len(a.WindowInsights) != len(windows) || a.WindowInsights[0].MeasuredAt != now.UnixMilli() {
						t.Fatalf("page %d account %s was not enriched", pageIndex, a.ID)
					}
					if (a.MetricAccount != "" && a.WindowInsights[0].MetricWindow != "") != (mode == "metric-keys") {
						t.Fatalf("page %d account %s has missing or unexpected metric keys", pageIndex, a.ID)
					}
					seen = append(seen, a.ID)
				}
				if page.Next == "" {
					if pageIndex == 0 {
						t.Fatal("fixture did not exceed the enriched page byte budget")
					}
					break
				}
				args.After = page.Next
			}
			if !slices.Equal(seen, ids) {
				t.Fatalf("byte-limited pagination returned a gap, duplicate or wrong order: %d rows, want %d", len(seen), len(ids))
			}
		})
	}
}

// A row's own balance may fall back to its cycle average. A balance that the
// merge took from another source is dated by the merge and keeps its history
// with that source, so the merged row withholds the average as before.
func TestUsageResetForecastWithholdsMergedBalanceAverage(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	const week = 7 * 24 * time.Hour
	reset := now.Add(48 * time.Hour)
	own := insightReportWindow("general", week, reset, 4)
	merged := insightReportWindow("general", week, reset, 20)
	account := ops.UsageAccount{ID: ops.UsageID("insight", "merged-balance"), Provider: "Anthropic", AuthMode: "subscription",
		Source: "claude-statusline", ObservedAt: now.UnixMilli()}
	for _, tc := range []struct {
		name          string
		shown         ops.UsageWindow
		status, basis string
	}{
		{"own balance", own, "estimated", "cycle_average"},
		{"balance supplied by another source", merged, "insufficient_history", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := storedUsageAccount{UsageAccount: account}
			source.Windows = []ops.UsageWindow{own}
			row := ops.UsageAccountRow{UsageAccount: account}
			row.Windows = []ops.UsageWindow{tc.shown}
			addUsageWindowInsights(&row, source, usageNativeCheckSource{}, now.UnixMilli())
			if len(row.WindowInsights) != 1 {
				t.Fatalf("insights = %+v", row.WindowInsights)
			}
			f := row.WindowInsights[0].ResetForecast
			if f == nil || f.Status != tc.status || f.Basis != tc.basis || (tc.basis == "") != (f.UsedPercent == nil) || f.LookbackHours != 6 {
				t.Fatalf("reset forecast = %+v, want %s %q", f, tc.status, tc.basis)
			}
		})
	}
}

// The metrics choose the same reading as Accounts: a cycle that still runs
// before one that has ended.
func TestUsageTelemetryChoosesTheRunningCycle(t *testing.T) {
	s := openTest(t)
	at, account, session := nativeCheckAccountFixture()
	w := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-metric-native", 1), OwnerID: "usage-metric-native"}
	peer := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-metric-session", 2), OwnerID: "usage-metric-session"}
	const week = 7 * 24 * time.Hour
	answered := at.Add(-2 * time.Minute)
	account.Windows = []ops.UsageWindow{limitWindow(week, 31, at.Add(-time.Minute))}
	seedNativeCheckAccount(t, s, w, answered, account, session)
	lease := claimNativeCheck(t, s, w, account.ID, answered)
	account.ObservedAt = answered.UnixMilli()
	if err := s.CompleteUsagePoll(t.Context(), lease, &account, "ready", 0, answered); err != nil {
		t.Fatal(err)
	}
	read := func(used float64) {
		t.Helper()
		got, err := s.ReadUsageTelemetry(t.Context(), at.Add(time.Minute))
		if err != nil || len(got) > 1 || used < 0 && len(got) != 0 {
			t.Fatalf("telemetry %+v, %v", got, err)
		}
		if used >= 0 && (len(got) != 1 || len(got[0].Windows) != 1 || *got[0].Windows[0].UsedPercent != used || got[0].WindowInsights[0].Reading != "current") {
			t.Fatalf("telemetry %+v, want %v%%", got, used)
		}
	}
	read(-1)
	line := account
	line.Source, line.SourceSessionID, line.TimeSource = "claude-statusline", session.ID, ""
	session.MonitorBinding = ops.UsageID("metric binding")
	line.Windows = []ops.UsageWindow{limitWindow(week, 21, at.Add(week-time.Minute))}
	line.Windows[0].MeasuredAt, line.Windows[0].Basis = at.UnixMilli(), ops.UsageBasisSession
	saveInsightReport(t, s, peer, at, []ops.UsageSession{session}, line)
	read(21)
}

// A native answer about the week alone leaves the five-hour reading of a
// session as it is, with the history that session measured. Only that session
// continues it.
func TestUsageInsightsPartialAnswerKeepsTheHistoryOfASession(t *testing.T) {
	const five = 5 * time.Hour
	for _, sameSession := range []bool{true, false} {
		s := openTest(t)
		at, account, session := nativeCheckAccountFixture()
		w := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-partial-answer", 1), OwnerID: "usage-partial-answer", Online: true}
		session.MonitorBinding = ops.UsageID("partial answer")
		other := session
		other.ID, other.Name, other.MonitorBinding = ops.UsageID("another session"), "another", ops.UsageID("another binding")
		reset := at.Add(4 * time.Hour)
		identity := account
		identity.Source, identity.TimeSource, identity.Windows = "claude-account", "", nil
		report := func(from ops.UsageSession, at time.Time, used float64) ops.UsageWindowInsight {
			t.Helper()
			line := account
			line.Source, line.SourceSessionID, line.TimeSource = "claude-statusline", from.ID, ""
			line.Windows = []ops.UsageWindow{limitWindow(five, used, reset)}
			line.Windows[0].Basis, line.Windows[0].MeasuredAt = ops.UsageBasisSession, at.UnixMilli()
			saveInsightReport(t, s, w, at, []ops.UsageSession{session, other}, line, identity)
			_, _, in := readInsightWindow(t, s, w, at, account.ID, five)
			return in
		}
		report(session, at, 10)
		before := report(session, at.Add(time.Hour), 20)
		checked := at.Add(time.Hour + time.Minute)
		lease := claimNativeCheck(t, s, w, account.ID, checked)
		answer := account
		answer.ObservedAt, answer.Windows = checked.UnixMilli(), account.Windows[1:]
		if err := s.CompleteUsagePoll(t.Context(), lease, &answer, "ready", 0, checked); err != nil {
			t.Fatal(err)
		}
		_, window, after := readInsightWindow(t, s, w, checked, account.ID, five)
		if before.Basis != "recent_trend" || after.Basis != before.Basis || after.MeasuredAt != before.MeasuredAt || *window.UsedPercent != 20 {
			t.Fatalf("an answer about another window changed the forecast from %+v to %+v", before, after)
		}
		from, basis := session, "recent_trend"
		if !sameSession {
			from, basis = other, "cycle_average"
		}
		if in := report(from, at.Add(2*time.Hour), 30); in.Basis != basis {
			t.Fatalf("the next reading of the same session (%v) has the basis %q", sameSession, in.Basis)
		}
	}
}
