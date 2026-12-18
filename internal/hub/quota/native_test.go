package quota

import (
	"slices"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func nativeAccount(at int64, used float64) ops.UsageAccount {
	return ops.UsageAccount{ID: "subscriber", Provider: "Anthropic", Plan: "ultra", AuthMode: "subscription",
		TimeSource: "worker_measured", Source: "claude-usage", ObservedAt: at, Windows: []ops.UsageWindow{weekly(used, 84)}}
}

func TestNativeCheckIsSeparateFromAQuotaMeasurement(t *testing.T) {
	original := nativeAccount(instant-2*hourMS, 57.5)
	w := original.Windows[0]
	older := Insight(w, original.ObservedAt, instant, Trend{})
	check := nativeAccount(instant, 57.5)
	earlier := nativeAccount(instant-hourMS, 57.5)
	series := RecordNative(nil, earlier, earlier.ObservedAt)
	series = RecordNative(series, check, instant)
	repeated := MatchNative(original, w, series, instant)
	if repeated == nil || repeated.CheckedAt != instant || repeated.Pace != "too_fast" || *repeated.PaceDeltaPercent != 15 || *repeated.BudgetDeltaPoints != 7.5 {
		t.Fatal("missing separate rate from the checked value")
	}
	if repeated.Forecasts[0].Status != "if_unchanged" || repeated.Forecasts[0].Risk != "amber" ||
		repeated.Lookbacks[0].Status != "unchanged" || repeated.Lookbacks[0].ComparedAt != earlier.ObservedAt || repeated.Lookbacks[0].Observation != nil {
		t.Fatalf("an estimate or held value claimed measured spending: %+v", repeated)
	}
	if w.MeasuredAt != 0 || older.MeasuredAt != original.ObservedAt || older.Reading != "older" ||
		older.Forecasts[0].Risk != "" || older.Lookbacks[0].Observation != nil {
		t.Fatalf("an estimate replaced measured evidence: %+v", older)
	}
	older.NativeCheck = repeated
	rows := []ops.UsageAccountRow{{UsageAccount: original, WindowInsights: []ops.UsageWindowInsight{older}}}
	got := Summary(rows, instant)
	if got.Rechecked != 1 || got.Ahead != 0 || got.Older != 0 {
		t.Fatal(got)
	}
	group := ops.SummarizeUsage(rows, time.UnixMilli(instant)).Groups[0]
	if group.Known != 0 || group.LatestKnown == nil || group.LatestKnown.NewestAt != original.ObservedAt {
		t.Fatal("check appeared in a fresh average")
	}
}

func TestNativeCheckCannotCrossEvidenceBoundaries(t *testing.T) {
	a := nativeAccount(instant-hourMS, 25)
	b := nativeAccount(instant, 25)
	series := RecordNative(nil, b, instant)
	if len(series) != 1 {
		t.Fatal("missing native check")
	}
	for label, edit := range map[string]func(*ops.UsageAccount){
		"different allowance": func(a *ops.UsageAccount) { a.Windows[0].Scope = "fable" },
		"different balance":   func(a *ops.UsageAccount) { a.Windows[0].UsedPercent = new(29.0) },
		"new reset":           func(a *ops.UsageAccount) { a.Windows[0].ResetsAt = new(instant + 85*hourMS) },
		"different plan":      func(a *ops.UsageAccount) { a.Plan = "team" },
		"different identity":  func(a *ops.UsageAccount) { a.ID = "other" },
		"unknown":             func(a *ops.UsageAccount) { a.Windows[0].UsedPercent = nil },
		"changed units":       func(a *ops.UsageAccount) { a.Windows[0].Unit = "credits" },
		"newer measurement":   func(a *ops.UsageAccount) { a.ObservedAt = instant + 1 },
		"custom":              func(a *ops.UsageAccount) { a.CustomEndpoint = true },
	} {
		t.Run(label, func(t *testing.T) {
			changed := a
			changed.Windows = slices.Clone(a.Windows)
			edit(&changed)
			if MatchNative(changed, changed.Windows[0], series, instant+2) != nil {
				t.Error("wrong sample accepted")
			}
		})
	}
	for _, at := range []int64{instant - 1, instant + ops.UsageMeterMaxAge.Milliseconds() + 1, instant + 84*hourMS} {
		if MatchNative(a, a.Windows[0], series, at) != nil {
			t.Error("future, old or expired check accepted")
		}
	}
	if MatchNative(a, a.Windows[0], series, instant+ops.UsageMeterMaxAge.Milliseconds()) == nil {
		t.Fatal("check at age boundary lost")
	}
	b.Source = "claude-statusline"
	if len(RecordNative(nil, b, instant)) != 0 {
		t.Fatal("status line became a native check")
	}
	b = nativeAccount(instant+hourMS, 10)
	if n := RecordNative(series, b, b.ObservedAt); len(n) != 0 {
		t.Fatal("regression established a new baseline")
	}
}

func TestNativeHistoryUsesOnlyMatchingReports(t *testing.T) {
	a := nativeAccount(instant-6*hourMS, 40)
	series := RecordNative(nil, a, a.ObservedAt)
	b := nativeAccount(instant, 47.5)
	series = RecordNative(series, b, instant)
	p := MatchNative(b, b.Windows[0], series, instant)
	if p == nil || p.Lookbacks[1].Status != "reported" || p.Lookbacks[1].Observation.UsedPoints != 7.5 ||
		p.Lookbacks[1].Observation.PaceDeltaPercent != 110 || p.Lookbacks[0].Status != "insufficient_history" {
		t.Fatal("bad native interval")
	}
	b.Windows[0].Scope = "model Fable"
	series = RecordNative(series, b, instant)
	if len(series) != 1 || series[0].Scope != "model Fable" || len(series[0].Points) != 1 {
		t.Fatal("missing allowance was carried over")
	}
}
