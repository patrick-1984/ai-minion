package store

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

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
	args := ops.UsageListArgs{Section: "accounts", Limit: 200}
	var seen []string
	for pageIndex := 0; ; pageIndex++ {
		page, err := s.ReadUsage(t.Context(), workers[:1], w.OwnerID, args, now)
		if err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(page)
		if err != nil || len(body) > ops.UsageReportMaxBytes || len(page.Accounts) == 0 || pageIndex >= len(ids) {
			t.Fatalf("invalid account page %d: %d bytes, %d accounts, err %v", pageIndex, len(body), len(page.Accounts), err)
		}
		for _, a := range page.Accounts {
			if len(a.WindowInsights) != len(windows) || a.WindowInsights[0].MeasuredAt != now.UnixMilli() {
				t.Fatalf("page %d account %s was not enriched", pageIndex, a.ID)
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
}
