package web

import (
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/quota"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

func TestUsageConditionalEstimateKeepsBothDates(t *testing.T) {
	// The Warsaw offset changes between the two native checks.
	now := time.Date(2026, time.October, 25, 1, 30, 0, 0, time.UTC)
	week := (168 * time.Hour).Milliseconds()
	w := ops.UsageWindow{Scope: "general", Period: "rolling", DurationMS: &week, ResetsAt: new(now.Add(84 * time.Hour).UnixMilli()), UsedPercent: new(57.5)}
	row := ops.UsageAccountRow{WorkerID: "one", UsageAccount: ops.UsageAccount{
		ID: "one", Provider: "Anthropic", Source: "claude-usage", TimeSource: "worker_measured", AuthMode: "subscription",
		ObservedAt: now.Add(-3 * time.Hour).UnixMilli(), Plan: "ultra", Windows: []ops.UsageWindow{w},
	}}
	earlier := row.UsageAccount
	earlier.ObservedAt = now.Add(-time.Hour).UnixMilli()
	later := row.UsageAccount
	later.ObservedAt = now.UnixMilli()
	checked := quota.RecordNative(nil, earlier, earlier.ObservedAt)
	checked = quota.RecordNative(checked, later, later.ObservedAt)
	result := quota.Insight(w, row.ObservedAt, now.UnixMilli(), quota.Trend{})
	result.NativeCheck = quota.MatchNative(row.UsageAccount, w, checked, now.UnixMilli())
	row.WindowInsights = []ops.UsageWindowInsight{result}
	p := usagePage{Rows: ops.UsageListResult{AsOf: now.UnixMilli()}}
	card := p.accountCard(row)
	v := card.LiveWindows[0]
	if card.CheckTime() != later.ObservedAt || card.Freshness != "Checked again" || v.Measured != p.At(row.ObservedAt) ||
		v.RecheckedAt != p.At(later.ObservedAt) || v.OriginalBudget == "" || v.Rate != "15% too fast" || v.BudgetText != "7.5 pts ahead" {
		t.Fatalf("unlabelled or wrong conditional comparison: %+v", v)
	}
	if v.Lookbacks[0].Value != "Same" || !strings.Contains(v.Lookbacks[0].Info, "02:30 CEST") ||
		!strings.Contains(v.Lookbacks[0].Info, "02:30 CET") || v.Lookbacks[0].Text != "" {
		t.Errorf("a repeated native value became a consumption claim: %+v", v.Lookbacks[0])
	}
	for _, f := range v.Forecasts {
		if f.Value == "—" || !strings.Contains(f.Description, "If unchanged") || f.Risk != "amber" {
			t.Fatalf("conditional forecast lost qualification: %+v", f)
		}
	}
	if row.WindowInsights[0].Forecasts[0].UsedPercent != nil || row.WindowInsights[0].Pace != "stale" ||
		row.ObservedAt == card.CheckTime() {
		t.Fatal("the view rewrote the measured data")
	}
	row.WindowInsights[0].NativeCheck = nil
	if v := p.accountCard(row).LiveWindows[0]; v.RecheckedAt != "" || v.Rate != "Read 3h ago" || v.Forecasts[0].Value != "—" {
		t.Fatal("absent check left an estimate behind")
	}
}

func TestUsageReactivatedBalanceKeepsReportedHistory(t *testing.T) {
	now := time.Date(2026, time.January, 8, 12, 0, 0, 0, time.UTC)
	at := now.UnixMilli()
	week := (168 * time.Hour).Milliseconds()
	w := ops.UsageWindow{Scope: "general", Period: "rolling", DurationMS: &week,
		ResetsAt: new(now.Add(84 * time.Hour).UnixMilli()), UsedPercent: new(57.5)}
	end := ops.UsageAccount{ID: "one", Provider: "Anthropic", Source: "claude-usage", AuthMode: "subscription",
		Plan: "ultra", TimeSource: "worker_measured", ObservedAt: at, Windows: []ops.UsageWindow{w}}
	earlier := end
	old := w
	old.UsedPercent = new(55.5)
	earlier.ObservedAt, earlier.Windows = now.Add(-time.Hour).UnixMilli(), []ops.UsageWindow{old}
	history := quota.RecordNative(nil, earlier, earlier.ObservedAt)
	history = quota.RecordNative(history, end, at)
	checked := quota.MatchNative(end, w, history, at)
	in := quota.Insight(w, at, at, quota.Trend{})
	in.NativeCheck = checked
	p := usagePage{Rows: ops.UsageListResult{AsOf: at}}
	render := func() usageWindowView {
		return p.windowViews(end.Windows, at, end.Provider, []ops.UsageWindowInsight{in})[0]
	}
	v := render()
	if v.RecheckedAt != "" || v.Rate != "15% too fast" || v.Lookbacks[0].Value != "+1.40" ||
		!strings.Contains(v.Lookbacks[0].Info, "Reported by native checks") || v.Lookbacks[1].Value != "—" ||
		in.Lookbacks[0].Status != "insufficient_history" {
		t.Fatalf("new reading lost its earlier comparison or fabricated measured history: %+v", v)
	}
	// A genuine comparison is a stronger source, even if a separate native
	// pair spans slightly different endpoints.
	in = quota.Insight(w, at, at, quota.Trend{Points: []quota.Point{{At: earlier.ObservedAt, Used: 57.0}}})
	in.NativeCheck = checked
	if current := render().Lookbacks[0]; current.Value != "-0.10" || strings.Contains(current.Info, "Reported by native checks") {
		t.Fatal(current)
	}
}

func TestUsageQueryStartDoesNotRedateCheck(t *testing.T) {
	now := time.Date(2026, time.August, 5, 10, 15, 0, 0, time.UTC)
	at := now.UnixMilli()
	last := now.Add(-6 * time.Minute).UnixMilli()
	begin := now.Add(-20 * time.Second).UnixMilli()
	w := ops.UsageWindow{Scope: "general", Period: "rolling", DurationMS: new((168 * time.Hour).Milliseconds()),
		ResetsAt: new(now.Add(84 * time.Hour).UnixMilli()), UsedPercent: new(57.5)}
	row := ops.UsageAccountRow{WorkerID: "first", UsageAccount: ops.UsageAccount{
		ID: "one", Provider: "Anthropic", AuthMode: "subscription", Plan: "ultra", TimeSource: "worker_measured", Source: "claude-usage",
		ObservedAt: now.Add(-3 * time.Hour).UnixMilli(), Windows: []ops.UsageWindow{w},
	}, Collector: &ops.UsageCollector{Status: "querying", ActiveWorker: "first", LastProbe: &begin}}
	raw := row.UsageAccount
	raw.ObservedAt = last
	in := quota.Insight(w, row.ObservedAt, at, quota.Trend{})
	in.NativeCheck = quota.MatchNative(row.UsageAccount, w, quota.RecordNative(nil, raw, last), at)
	row.WindowInsights = []ops.UsageWindowInsight{in}
	page := usagePage{Rows: ops.UsageListResult{AsOf: at, Accounts: []ops.UsageAccountRow{row}}}
	card := page.accountCard(row)
	page.Accounts = []usageAccountCard{card}
	if card.CheckTime() != last || card.ShortTime() != page.ShortTime(last) || page.LastChecked() == nil || *page.LastChecked() != last {
		t.Fatalf("the in-progress query redated the previous reply: %s", card.ShortTime())
	}
	if card.Freshness != "Checked again" || card.LiveWindows[0].RecheckedAt != page.At(last) ||
		card.LiveWindows[0].Measured != page.At(row.ObservedAt) || *row.Collector.LastProbe != begin {
		t.Fatal("lost the original measurement, completed check or newer pending attempt")
	}
}
