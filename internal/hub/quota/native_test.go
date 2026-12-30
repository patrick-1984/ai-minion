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

func TestResetForecastSelectsQualifiedEvidence(t *testing.T) {
	baseline := Point{At: instant - 6*hourMS, Used: 20}
	measuredFirst := Point{At: baseline.At, Used: 28}
	repeatedFirst := Point{At: instant - 7*hourMS, Used: 20}
	sameSlotStart := Point{At: baseline.At + 5*hourMS/60, Used: 20}
	for _, tc := range []struct {
		name, evidence string
		previous       []Point
		endpoint       Point
		measuredOffset int64
		measuredStart  Point
		wantFrom       int64
		wantDemand     float64
		wantPartial    bool
		wantStatus     string
		legacyHistory  bool
		resetIn        int64
	}{
		{name: "full measured beats full native", evidence: "measured", previous: []Point{baseline}, endpoint: Point{At: instant, Used: 32},
			measuredStart: measuredFirst, wantFrom: measuredFirst.At, wantDemand: 33},
		{name: "full native beats partial measured", evidence: "native_reported", previous: []Point{baseline}, endpoint: Point{At: instant, Used: 32},
			measuredStart: Point{At: instant - hourMS, Used: 30}, wantFrom: baseline.At, wantDemand: 35},
		{name: "equal check with changed balance fills missing history", evidence: "native_reported", previous: []Point{baseline},
			endpoint: Point{At: instant, Used: 32}, wantFrom: baseline.At, wantDemand: 35},
		{name: "earlier repeat qualifies the estimate", evidence: "if_unchanged", previous: []Point{repeatedFirst, baseline},
			endpoint: Point{At: instant, Used: 32}, wantFrom: baseline.At, wantDemand: 35},
		{name: "earlier repeat survives checkpoint coalescing", evidence: "if_unchanged", previous: []Point{baseline, sameSlotStart},
			endpoint: Point{At: instant, Used: 32}, wantFrom: sameSlotStart.At, wantDemand: 35.04},
		{name: "legacy native start has no repeat provenance", evidence: "if_unchanged", previous: []Point{baseline},
			endpoint: Point{At: instant, Used: 32}, wantFrom: baseline.At, wantDemand: 35, legacyHistory: true},
		{name: "latest repeat qualifies an apparent native increase", evidence: "if_unchanged",
			previous: []Point{baseline, {At: instant - 2*spacing, Used: 32}}, endpoint: Point{At: instant, Used: 32},
			wantFrom: baseline.At, wantDemand: 35},
		{name: "flat replies at equal check are conditional", evidence: "if_unchanged", previous: []Point{baseline},
			endpoint: Point{At: instant, Used: 20}, wantFrom: baseline.At, wantDemand: 20},
		{name: "fresh exact repeat on older measurement", evidence: "if_unchanged", previous: []Point{baseline},
			endpoint: Point{At: instant, Used: 32}, measuredOffset: -hourMS, wantFrom: baseline.At, wantDemand: 35},
		{name: "old exhausted covered by fresh matching check", evidence: "if_unchanged", endpoint: Point{At: instant, Used: 100},
			measuredOffset: -hourMS},
		{name: "conditional exhaustion with history beats a measured cap alone", evidence: "if_unchanged", previous: []Point{baseline},
			endpoint: Point{At: instant, Used: 100}, measuredOffset: -spacing, wantFrom: baseline.At, wantDemand: 120},
		{name: "matching measurement at the cap retains native reported demand", evidence: "native_reported", previous: []Point{{At: baseline.At, Used: 80}},
			endpoint: Point{At: instant, Used: 100}, wantFrom: baseline.At, wantDemand: 120, resetIn: 6 * hourMS},
		{name: "measured partial demand beats a native cap alone", evidence: "measured", endpoint: Point{At: instant, Used: 100},
			measuredStart: Point{At: instant - hourMS, Used: 80}, wantFrom: instant - hourMS, wantDemand: 130, wantPartial: true},
		{name: "fresh single check falls back to the conditional cycle average", evidence: "if_unchanged", endpoint: Point{At: instant, Used: 32},
			measuredOffset: -hourMS, wantFrom: instant + 3*hourMS/2 - weekMS, wantDemand: 32.29, wantPartial: true},
		{name: "old native check cannot replace a newer measurement", evidence: "measured", previous: []Point{baseline},
			endpoint: Point{At: instant - spacing, Used: 32}, wantFrom: instant + 3*hourMS/2 - weekMS, wantDemand: 32.29, wantPartial: true},
		{name: "native interval beats a measured cycle average", evidence: "native_reported", previous: []Point{{At: instant - 2*hourMS, Used: 24}},
			endpoint: Point{At: instant, Used: 32}, wantFrom: instant - 2*hourMS, wantDemand: 38, wantPartial: true},
		{name: "longer partial native interval", evidence: "native_reported", previous: []Point{{At: instant - 2*hourMS, Used: 24}},
			endpoint: Point{At: instant, Used: 32}, measuredStart: Point{At: instant - hourMS, Used: 30}, wantFrom: instant - 2*hourMS, wantDemand: 38, wantPartial: true},
		{name: "measured first when partial coverage matches", evidence: "measured", previous: []Point{{At: instant - hourMS, Used: 24}},
			endpoint: Point{At: instant, Used: 32}, measuredStart: Point{At: instant - hourMS, Used: 30}, wantFrom: instant - hourMS, wantDemand: 35, wantPartial: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetIn := tc.resetIn
			if resetIn == 0 {
				resetIn = 3 * hourMS / 2
			}
			account := func(p Point) ops.UsageAccount {
				a := nativeAccount(p.At, p.Used)
				a.Windows[0].ResetsAt = new(instant + resetIn)
				return a
			}
			var points []NativeWindow
			for _, p := range tc.previous {
				points = RecordNative(points, account(p), p.At)
			}
			if tc.legacyHistory {
				for i := range points[0].Points {
					points[0].Points[i].NativeRepeat = nil
				}
			}
			points = RecordNative(points, account(tc.endpoint), tc.endpoint.At)
			measured := Point{At: instant + tc.measuredOffset, Used: tc.endpoint.Used}
			a := account(measured)
			w := a.Windows[0]
			var trend Trend
			if tc.measuredStart.At != 0 {
				trend.Points = []Point{tc.measuredStart, measured}
			}
			checked := MatchNativeWithReset(a, w, points, instant)
			got := ResolveResetForecast(w, measured.At, instant, trend, checked)
			if tc.evidence == "" {
				if got.Status != tc.wantStatus || got.UsedPercent != nil || got.DemandPercent != nil || got.Evidence != "" {
					t.Fatalf("unsuitable evidence supplied an estimate or lost the reason: %+v", got)
				}
				return
			}
			used := min(100, tc.wantDemand)
			status := "estimated"
			if tc.endpoint.Used == 100 {
				status, used = "exhausted", 100
			}
			if got.Status != status || got.Evidence != tc.evidence || got.Partial != tc.wantPartial || got.From != tc.wantFrom ||
				got.UsedPercent == nil || *got.UsedPercent != used {
				t.Fatalf("reset forecast = %+v, want %s, from %d, demand %g", got, tc.evidence, tc.wantFrom, tc.wantDemand)
			}
			if tc.wantFrom == 0 {
				if got.Risk != "red" || got.To != 0 || got.CoveredMS != 0 || got.UsedPoints != nil || got.DemandPercent != nil {
					t.Fatalf("exhaustion invented evidence: %+v", got)
				}
			} else if got.To != instant || got.CoveredMS != instant-got.From || got.DemandPercent == nil || *got.DemandPercent != tc.wantDemand {
				t.Fatalf("selected evidence has the wrong timing or demand: %+v, want %g%%", got, tc.wantDemand)
			}
			if tc.wantFrom != 0 && tc.wantDemand == tc.endpoint.Used && (got.UsedPoints == nil || *got.UsedPoints != 0 || got.Evidence != "if_unchanged") {
				t.Fatalf("identical returns were not qualified as a conditional zero change: %+v", got)
			}
		})
	}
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
	if n := RecordNative(series, b, b.ObservedAt); len(n) != 1 || len(n[0].Points) != 1 || n[0].Points[0].Used != 10 {
		t.Fatalf("a corrected balance must begin a history of its own: %+v", n)
	}
	// The same answer again, from the reader's cache, adds no point. A later
	// one with the same amount is a measurement and no guess.
	dated := nativeAccount(instant+hourMS, 25)
	dated.Windows[0].MeasuredAt = instant + hourMS - 1000
	first := RecordNative(series, dated, dated.ObservedAt)
	dated.ObservedAt += 30_000
	again := RecordNative(first, dated, dated.ObservedAt)
	if len(first) != 1 || len(again) != 1 || !slices.Equal(first[0].Points, again[0].Points) {
		t.Fatalf("a cached answer changed the history: %+v / %+v", first, again)
	}
	if last := first[0].Points[len(first[0].Points)-1]; last.At != instant+hourMS-1000 || last.NativeRepeat == nil || *last.NativeRepeat {
		t.Fatalf("a dated answer was recorded as a possible repeat: %+v", last)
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
