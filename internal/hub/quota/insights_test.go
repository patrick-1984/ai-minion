package quota

import (
	"encoding/json"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

var instant = time.Date(2026, 10, 25, 3, 0, 0, 0, time.UTC).UnixMilli()

func TestUsagePlanDisplay(t *testing.T) {
	for _, tc := range []struct {
		provider, plan, label, detail string
	}{
		{"OpenAI", "pro", "Pro 200", "Codex subscription tier."},
		{"OpenAI", "prolite", "Pro 100", "Codex subscription tier."},
		{"OpenAI", "promax", "Pro 500", "Codex subscription tier."},
		{"Open AI", " PRO_5X ", "Pro 5×", "Provider-reported plan tier."},
		{"OpenAI", "pro_10x", "Pro 10×", "Provider-reported plan tier."},
		{"OpenAI", "pro_20x", "Pro 20×", "Provider-reported plan tier."},
		{"Anthropic", "pro_20x", "Pro 20×", "Provider-reported plan tier."},
		{"Anthropic", "Claude Pro", "Pro", ""},
		{"Anthropic", "max", "Max", "Published Max includes 5× the weekly Pro usage. Confirm the tier for legacy Max reports."},
		{"Anthropic", "max_5x", "Max 5×", "5× the Pro weekly usage."},
		{"Anthropic", "ultra", "Ultra 10×", "10× the Pro weekly usage. Formerly Max 20×."},
		{"Anthropic", "max_20x", "Ultra 10×", "10× the Pro weekly usage. Formerly Max 20×."},
		{"OpenAI", "ultra", "", ""},
		{"Anthropic", "promax", "", ""},
		{"Anthropic", "pro_15x", "", ""},
		{"Anthropic", "<unknown>", "", ""},
		{"Unknown", "pro_20x", "", ""},
		{"OpenAI", "", "", ""},
	} {
		t.Run(tc.provider+"/"+tc.plan, func(t *testing.T) {
			a := ops.UsageAccount{AuthMode: "subscription", Provider: tc.provider, Plan: tc.plan}
			label, detail := PlanDisplay(a)
			if label != tc.label || detail != tc.detail {
				t.Errorf("display = (%q, %q), want (%q, %q)", label, detail, tc.label, tc.detail)
			}
		})
	}
	for _, tc := range []struct {
		name    string
		account ops.UsageAccount
	}{
		{"API key", ops.UsageAccount{AuthMode: "api", Provider: "OpenAI", Plan: "pro"}},
		{"unknown access", ops.UsageAccount{AuthMode: "unknown", Provider: "Anthropic", Plan: "max_5x"}},
		{"custom endpoint", ops.UsageAccount{AuthMode: "subscription", Provider: "OpenAI", Plan: "pro", CustomEndpoint: true}},
		{"legacy endpoint", ops.UsageAccount{AuthMode: "subscription", Provider: "OpenAI", Plan: "pro", EndpointOrigin: "https://example.invalid"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if label, detail := PlanDisplay(tc.account); label != "" || detail != "" {
				t.Errorf("display = (%q, %q), want both empty", label, detail)
			}
		})
	}
}

func weekly(used float64, left int64) ops.UsageWindow {
	return ops.UsageWindow{Scope: "general", Period: "rolling", DurationMS: new(weekMS), ResetsAt: new(instant + left*hourMS), UsedPercent: &used}
}

func TestResetForecastMeasured(t *testing.T) {
	for _, tc := range []struct {
		name                                  string
		span, resetIn                         int64
		previous, used, demand, capped, spent float64
		risk                                  string
	}{
		{"six hours ending at measurement", 6 * hourMS, 3 * hourMS / 2, 20, 32, 35, 35, 12, "green"},
		{"actual endpoint inside tolerance", 6*hourMS - 7*hourMS/60, 3 * hourMS / 2, 20, 32, 35.06, 35.06, 12, "green"},
		{"uncapped demand from raw balances", 6 * hourMS, 60 * hourMS, 19.996, 32, 152.04, 100, 12, "red"},
		{"exact cap", 6 * hourMS, 34 * hourMS, 20, 32, 100, 100, 12, "red"},
		{"measured idle interval", 6 * hourMS, 60 * hourMS, 32, 32, 32, 32, 0, "green"},
		{"exhausted with measured demand", 6 * hourMS, 6 * hourMS, 80, 100, 120, 100, 20, "red"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := weekly(tc.used, 0)
			w.ResetsAt = new(instant + tc.resetIn)
			points := []Point{{At: instant - tc.span, Used: tc.previous}, {At: instant, Used: tc.used}}
			status := "estimated"
			if tc.used == 100 {
				status = "exhausted"
			}
			for _, now := range []int64{instant, instant + spacing} {
				got := ResolveResetForecast(w, instant, now, Trend{Points: points}, NativeMatch{})
				if got.Status != status || got.Evidence != "measured" || got.LookbackHours != 6 || got.Partial || got.Basis != ResetBasisSixHours ||
					got.From != points[0].At || got.To != instant || got.CoveredMS != tc.span || got.Risk != tc.risk ||
					got.UsedPoints == nil || *got.UsedPoints != tc.spent || got.UsedPercent == nil || *got.UsedPercent != tc.capped ||
					got.DemandPercent == nil || *got.DemandPercent != tc.demand {
					t.Fatalf("reset forecast = %+v, want %g%% used, %g%% demand, %g points", got, tc.capped, tc.demand, tc.spent)
				}
			}
		})
	}
}

func TestResetForecastBoundaries(t *testing.T) {
	reset := instant + hourMS
	const fifteenMinutes = hourMS / 4
	for _, tc := range []struct {
		name, status, basis string
		duration, from, now int64
		used                float64
		change              func(*ops.UsageWindow)
	}{
		{name: "first balance uses the cycle average", status: "estimated", basis: ResetBasisCycleAverage, duration: weekMS, now: instant, used: 30},
		{name: "first balance early in the cycle", status: "insufficient_history", duration: weekMS, now: instant, used: 30,
			change: func(w *ops.UsageWindow) { w.ResetsAt = new(instant + weekMS - hourMS + 1) }},
		{name: "longer interval outside tolerance", status: "estimated", basis: ResetBasisNearest, duration: weekMS, from: instant - 6*hourMS - spacing - 1, now: instant, used: 30},
		{name: "weekly interval too short", status: "estimated", basis: ResetBasisCycleAverage, duration: weekMS, from: instant - hourMS + 1, now: instant, used: 30},
		{name: "five-hour minimum", status: "estimated", basis: ResetBasisNearest, duration: 5 * hourMS, from: instant - fifteenMinutes, now: instant, used: 30},
		{name: "five-hour interval too short", status: "estimated", basis: ResetBasisCycleAverage, duration: 5 * hourMS, from: instant - fifteenMinutes + 1, now: instant, used: 30},
		{name: "oldest eligible within five-hour cycle", status: "estimated", basis: ResetBasisNearest, duration: 5 * hourMS, from: instant - 4*hourMS, now: instant, used: 30},
		{name: "cross-cycle point", status: "estimated", basis: ResetBasisCycleAverage, duration: 5 * hourMS, from: instant - 4*hourMS - 1, now: instant, used: 30},
		{name: "earlier amount regressed", status: "estimated", basis: ResetBasisCycleAverage, duration: weekMS, from: instant - 6*hourMS, now: instant, used: 10},
		{name: "expired", status: "reset", duration: weekMS, from: instant - 6*hourMS, now: reset, used: 30},
		{name: "stale", status: "stale", duration: weekMS, from: instant - 6*hourMS, now: instant + ops.UsageMeterMaxAge.Milliseconds() + 1, used: 30},
		{name: "future measurement", status: "unknown", duration: weekMS, from: instant - 6*hourMS, now: instant - 1, used: 30},
		{name: "unbounded period", status: "unknown", duration: weekMS, now: instant, used: 30, change: func(w *ops.UsageWindow) { w.Period = "total" }},
		{name: "unknown reset", status: "unknown", duration: weekMS, now: instant, used: 30, change: func(w *ops.UsageWindow) { w.ResetsAt = nil }},
		{name: "unknown usage", status: "unknown", duration: weekMS, now: instant, used: 30, change: func(w *ops.UsageWindow) { w.UsedPercent = nil }},
		{name: "invalid duration", status: "unknown", duration: 0, now: instant, used: 30},
		{name: "invalid amount", status: "unknown", duration: weekMS, now: instant, used: math.NaN()},
		{name: "invalid measurement clock", status: "unknown", duration: weekMS, now: instant, used: 30, change: func(w *ops.UsageWindow) { w.MeasuredAt = -1 }},
		{name: "exhausted without interval", status: "exhausted", duration: weekMS, now: instant, used: 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := weekly(tc.used, 1)
			w.DurationMS = new(tc.duration)
			if tc.change != nil {
				tc.change(&w)
			}
			var points []Point
			if tc.from != 0 {
				points = append(points, Point{At: tc.from, Used: 20})
				if tc.basis == ResetBasisNearest && tc.from < instant-hourMS {
					points = append(points, Point{At: instant - hourMS, Used: 28})
				}
			}
			points = append(points, Point{At: instant, Used: tc.used})
			got := ResolveResetForecast(w, instant, tc.now, Trend{Points: points}, NativeMatch{})
			if got.Status != tc.status || got.LookbackHours != 6 {
				t.Fatalf("reset forecast = %+v, want status %q", got, tc.status)
			}
			switch tc.status {
			case "estimated":
				if start := *w.ResetsAt - *w.DurationMS; tc.basis == ResetBasisCycleAverage {
					// The whole balance over the time since the cycle started, never a rejected point.
					demand := round(tc.used + tc.used*float64(*w.ResetsAt-instant)/float64(instant-start))
					if got.Basis != tc.basis || !got.Partial || got.Evidence != "measured" || got.From != start || got.To != instant ||
						got.CoveredMS != instant-start || got.UsedPoints == nil || *got.UsedPoints != tc.used ||
						got.DemandPercent == nil || *got.DemandPercent != demand || got.UsedPercent == nil || *got.UsedPercent != demand {
						t.Fatalf("cycle average = %+v, want %g%% from the cycle start", got, demand)
					}
					break
				}
				if got.Basis != tc.basis || !got.Partial || got.From != tc.from || got.To != instant || got.CoveredMS != instant-tc.from ||
					got.UsedPoints == nil || *got.UsedPoints != 10 {
					t.Fatalf("another interval did not retain the observation nearest to six hours: %+v", got)
				}
			case "exhausted":
				if got.Evidence != "measured" || got.Risk != "red" || got.UsedPercent == nil || *got.UsedPercent != 100 ||
					got.DemandPercent != nil || got.From != 0 || got.To != 0 || got.CoveredMS != 0 || got.UsedPoints != nil {
					t.Fatalf("exhaustion invented history or omitted the cap: %+v", got)
				}
			default:
				if got.Evidence != "" || got.Risk != "" || got.UsedPercent != nil || got.DemandPercent != nil || got.From != 0 ||
					got.To != 0 || got.CoveredMS != 0 || got.UsedPoints != nil || got.Partial {
					t.Fatalf("unavailable evidence produced a forecast or interval: %+v", got)
				}
			}
		})
	}
}

// A gap in reporting must not hide a usable longer interval, and the interval
// nearest to six hours wins over both a very short and a very long one.
func TestResetForecastNearestInterval(t *testing.T) {
	for _, tc := range []struct {
		name   string
		offset []int64 // hours before the endpoint, oldest first
		want   int64
	}{
		{"only an older reading after a gap", []int64{9}, 9},
		{"longer beats a much shorter one", []int64{7, 1}, 7},
		{"shorter beats a much longer one", []int64{20, 5}, 5},
		{"equal ratio prefers the longer", []int64{12, 3}, 12},
		{"six hours beats every other interval", []int64{12, 6, 3}, 6},
		{"equal ratio is exact for uneven spans", []int64{18, 2}, 18},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := weekly(40, 48)
			var points []Point
			for _, h := range tc.offset {
				points = append(points, Point{At: instant - h*hourMS, Used: 40 - float64(h)})
			}
			points = append(points, Point{At: instant, Used: 40})
			got := ResolveResetForecast(w, instant, instant, Trend{Points: points}, NativeMatch{})
			basis := ResetBasisNearest
			if tc.want == 6 {
				basis = ResetBasisSixHours
			}
			// One point an hour over any interval gives 40 + 48 at reset.
			if got.Status != "estimated" || got.Basis != basis || got.Partial != (tc.want != 6) || got.From != instant-tc.want*hourMS ||
				got.CoveredMS != tc.want*hourMS || got.UsedPercent == nil || *got.UsedPercent != 88 {
				t.Fatalf("reset forecast = %+v, want the %d-hour interval", got, tc.want)
			}
		})
	}
}

// A reading just outside the tolerance is nearer to six hours as a ratio than
// one at its inner edge. The reading inside the tolerance still gives full coverage.
func TestResetForecastToleranceBeatsRatio(t *testing.T) {
	w := weekly(40, 48)
	inside := Point{At: instant - 6*hourMS + spacing, Used: 30}
	outside := Point{At: instant - 6*hourMS - spacing - 1, Used: 20}
	got := ResolveResetForecast(w, instant, instant, Trend{Points: []Point{outside, inside, {At: instant, Used: 40}}}, NativeMatch{})
	if got.Basis != ResetBasisSixHours || got.Partial || got.From != inside.At {
		t.Fatalf("reset forecast = %+v, want the reading inside the six-hour tolerance", got)
	}
}

func TestInsightBoundaries(t *testing.T) {
	for _, tc := range []struct {
		used  float64
		pace  string
		delta float64
		risk  string
	}{
		{57.5, "too_fast", 15, "amber"}, {46.5, "too_slow", -7, "green"},
		{50, "on_target", 0, "green"}, {52.5, "on_target", 5, "green"},
		{47.5, "on_target", -5, "green"}, {0, "too_slow", -100, "green"}, {100, "exhausted", 100, "red"},
	} {
		w := weekly(tc.used, 84)
		v := Insight(w, instant, instant, Trend{})
		if v.Pace != tc.pace || *v.PaceDeltaPercent != tc.delta || *v.ExpectedUsedPercent != 50 ||
			*v.BudgetDeltaPoints != tc.used-50 || *v.ElapsedPercent != 50 || *v.WeekPositionPercent != 50 ||
			*v.ResetInMS != 84*hourMS || len(v.Forecasts) != 3 {
			t.Errorf("at %.1f%% used: %+v", tc.used, v)
		}
		for i, h := range []int{6, 12, 24} {
			f := v.Forecasts[i]
			want := math.Round(100*min(100, tc.used*float64(84+h)/84)) / 100
			if f.Hours != h || f.Status != "estimated" || f.UsedPercent == nil || *f.UsedPercent != want || f.Risk != tc.risk {
				t.Errorf("used %.1f%% +%dh: %+v, want %g%% %s", tc.used, h, f, want, tc.risk)
			}
		}
	}

	for _, tc := range []struct {
		name, reason string
		edit         func(*ops.UsageWindow)
		marked       bool
	}{
		{"zero time", "early", func(w *ops.UsageWindow) { w.ResetsAt = new(instant + weekMS) }, true},
		{"old reading", "stale", func(w *ops.UsageWindow) { w.MeasuredAt = instant - ops.UsageMeterMaxAge.Milliseconds() - 1 }, true},
		{"reset", "stale", func(w *ops.UsageWindow) { w.ResetsAt = &instant }, false},
		{"starts later", "unknown", func(w *ops.UsageWindow) { w.ResetsAt = new(instant + weekMS + 1) }, false},
		{"missing reset", "unknown", func(w *ops.UsageWindow) { w.ResetsAt = nil }, false},
		{"total", "unknown", func(w *ops.UsageWindow) { w.Period = "total" }, false},
		{"no percent", "unknown", func(w *ops.UsageWindow) { w.UsedPercent = nil }, true},
		{"future reading", "unknown", func(w *ops.UsageWindow) { w.MeasuredAt = instant + 1 }, true},
		{"huge duration", "unknown", func(w *ops.UsageWindow) { w.DurationMS = new(int64(math.MaxInt64)) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := weekly(12, 84)
			tc.edit(&w)
			v := Insight(w, instant, instant, Trend{})
			if (v.WeekPositionPercent != nil) != tc.marked || v.Basis != "" || len(v.Forecasts) != 3 {
				t.Fatalf("invalid projection: %+v", v)
			}
			for _, f := range v.Forecasts {
				if f.UsedPercent != nil || f.Status != tc.reason || f.Risk != "" {
					t.Fatalf("unexpected prediction %+v", f)
				}
			}
		})
	}
	for i, h := range []int64{6, 12, 24} {
		v := Insight(weekly(75, h), instant, instant, Trend{})
		for j, f := range v.Forecasts {
			if (j >= i) != (f.Status == "reset" && f.UsedPercent == nil && f.Risk == "") {
				t.Errorf("+%dh: %+v", h, f)
			}
		}
	}
	old := weekly(46.5, 84)
	old.MeasuredAt = instant - 15*60*1000
	v := Insight(old, instant, instant, Trend{})
	if *v.BudgetDeltaPoints != -3.35 || v.Forecasts[0].Status != "estimated" || *v.WeekPositionPercent != 50 {
		t.Error("reading age or current position was silently changed")
	}
}

func account(at int64, used float64) ops.UsageAccount {
	return ops.UsageAccount{ID: "first", AuthMode: "subscription", Provider: "OpenAI", Source: "codex-app-server", Plan: "pro",
		SourceSessionID: "bound", ObservedAt: at, Windows: []ops.UsageWindow{weekly(used, 84)}}
}

func progress(prior ops.UsageAccount, trends []Trend, next ops.UsageAccount, at int64) []Trend {
	if trends == nil {
		trends = Record(ops.UsageAccount{}, nil, prior, prior, at)
	}
	return Record(prior, trends, next, next, at)
}

func TestRecentTrendDampensBursts(t *testing.T) {
	w := weekly(50, 84)
	prior := account(instant-hourMS/60, 40)
	next := account(instant, 50)
	tr := progress(prior, nil, next, instant)
	if len(tr) != 1 || tr[0].Weight <= 0 {
		t.Fatal("missing acceleration")
	}
	burst := Insight(w, instant, instant, tr[0])
	flat := Insight(w, instant, instant, Trend{})
	if burst.Basis != "recent_trend" || flat.Basis != "cycle_average" {
		t.Fatal("wrong basis")
	}
	prev, extra := 50.0, math.Inf(1)
	for i, f := range burst.Forecasts {
		added := (*f.UsedPercent - *flat.Forecasts[i].UsedPercent) / float64(f.Hours)
		if *f.UsedPercent < prev || *f.UsedPercent >= 100 || added <= 0 || added >= extra {
			t.Fatalf("unbounded burst or nonmonotone response: %v, added %g points/h", *f.UsedPercent, added)
		}
		prev, extra = *f.UsedPercent, added
	}
	idle := progress(account(instant-12*hourMS, 50), nil, next, instant)
	if idle[0].Weight <= 0 || *Insight(w, instant, instant, idle[0]).Forecasts[0].UsedPercent >= *flat.Forecasts[0].UsedPercent {
		t.Fatal("idle interval did not reduce burn")
	}
	v := Insight(weekly(95, 40), instant, instant, Trend{})
	if v.Forecasts[0].Risk != "amber" || v.Forecasts[1].Risk != "red" || *v.Forecasts[1].UsedPercent != 100 {
		t.Fatal("expected 12 hour exhaustion")
	}
	// Solving the same average-rate interval in two steps cannot change the trend.
	a, b, c := account(instant-8*hourMS, 20), account(instant-4*hourMS, 35), account(instant, 50)
	split := progress(b, progress(a, nil, b, instant), c, instant)
	combined := progress(a, nil, c, instant)
	if math.Abs(split[0].WeightedRate-combined[0].WeightedRate) > 1e-10 {
		t.Fatal("report frequency changed the forecast")
	}
}

func TestTrendIsolation(t *testing.T) {
	prior := account(instant-hourMS, 49)
	for name, edit := range map[string]func(*ops.UsageAccount){
		"different login": func(a *ops.UsageAccount) { a.ID = "other" },
		"provider":        func(a *ops.UsageAccount) { a.Provider = "other" },
		"plan":            func(a *ops.UsageAccount) { a.Plan = "other" },
		"source":          func(a *ops.UsageAccount) { a.Source = "other" },
		"source session":  func(a *ops.UsageAccount) { a.SourceSessionID = "other" },
		"scope":           func(a *ops.UsageAccount) { a.Windows[0].Scope = "other" },
		"period":          func(a *ops.UsageAccount) { a.Windows[0].Period = "fixed" },
		"unit":            func(a *ops.UsageAccount) { a.Windows[0].Unit = "other" },
		"reset":           func(a *ops.UsageAccount) { a.Windows[0].ResetsAt = new(instant + 85*hourMS) },
		"correction":      func(a *ops.UsageAccount) { a.Windows[0].UsedPercent = new(25.0) },
		"out of order":    func(a *ops.UsageAccount) { a.ObservedAt = instant - 2*hourMS },
	} {
		t.Run(name, func(t *testing.T) {
			next := account(instant, 50)
			edit(&next)
			if got := progress(prior, nil, next, instant); len(got) != 0 && (got[0].Weight != 0 || len(got[0].Points) > 1) {
				t.Errorf("inherited %+v", got)
			}
		})
	}
	current := account(instant, 50)
	state := progress(prior, nil, current, instant)
	equal := progress(current, state, current, instant)
	if equal[0].Weight != state[0].Weight || !slices.Equal(equal[0].Points, state[0].Points) {
		t.Fatal("duplicate observation changed history")
	}
}

func TestLookbacksUseMeasuredIntervals(t *testing.T) {
	// At 12 hours the start sample is five minutes late. The budget must
	// use actual covered milliseconds, including across clock changes.
	points := []Point{{At: instant - 24*hourMS, Used: 30}, {At: instant - 12*hourMS + spacing/2, Used: 44}, {At: instant - 6*hourMS, Used: 50}, {At: instant - hourMS, Used: 50}}
	in := Insight(weekly(50, 84), instant, instant, Trend{Points: points})
	if len(in.Lookbacks) != 4 {
		t.Fatal("missing horizons")
	}
	for i, want := range []struct {
		hours                                 int
		spent, expected, difference, relative float64
		pace                                  string
	}{
		{1, 0, .60, -.60, -100, "too_slow"},
		{6, 0, 3.57, -3.57, -100, "too_slow"},
		{12, 6, 7.09, -1.09, -15.41, "too_slow"},
		{24, 20, 14.29, 5.71, 40, "too_fast"},
	} {
		h := in.Lookbacks[i]
		p := h.Observation
		if h.Hours != want.hours || h.Status != "measured" || p == nil || p.UsedPoints != want.spent || p.ExpectedPoints != want.expected ||
			p.BudgetDeltaPoints != want.difference || p.PaceDeltaPercent != want.relative || p.Pace != want.pace || p.CoveredMS != p.To-p.From || p.To != instant {
			t.Errorf("comparison +%dh is %+v", want.hours, p)
		}
	}
	v := Insight(weekly(4, 160), instant, instant, Trend{Points: []Point{{At: instant - hourMS - spacing - 1, Used: 2}}})
	if v.Lookbacks[0].Status != "insufficient_history" || v.Lookbacks[2].Status != "reset_boundary" || v.Lookbacks[2].Observation != nil {
		t.Error("invented history")
	}
	var samples []Point
	for i := int64(0); i < 3600; i++ {
		at := instant - (3600-i)*60000
		samples = checkpoints(samples, Point{At: at, Used: 40}, Point{At: at + 60000, Used: 41})
	}
	if len(samples) > 146 || samples[0].At < instant-24*hourMS-spacing || samples[len(samples)-1].At != instant {
		t.Errorf("unbounded or lost samples: %d", len(samples))
	}
	if _, err := json.Marshal(in); err != nil {
		t.Fatal(err)
	}
}

func TestBudgetSummaryCountsOnlyOnce(t *testing.T) {
	a := account(instant, 45)
	a.Windows = append(a.Windows, weekly(82, 84), weekly(100, 84))
	b := account(instant, 50)
	c := account(instant, 32)
	d := account(instant, 64)
	e := account(instant-hourMS, 20)
	f := account(instant, 99)
	f.Windows = nil
	api := account(instant, 87)
	api.AuthMode = "api"
	var all []ops.UsageAccountRow
	for i, r := range []ops.UsageAccount{a, b, c, d, e, f, api} {
		r.ID = string(rune('a' + i))
		all = append(all, ops.UsageAccountRow{UsageAccount: r})
	}
	if got := Summary(all, instant); *got != (ops.UsageBudgetSummary{Exhausted: 1, Ahead: 1, OnTarget: 1, Behind: 1, Older: 1, Waiting: 1}) {
		t.Fatal(got)
	}
	workers := []ops.WorkerInfo{{ID: "worker-A00112233"}, {ID: "worker-B00112233"}, {ID: "worker-C88882222"}, {ID: "xyz"}, {ID: "hidden-88882222", Pending: true}}
	ids := WorkerIDs(workers)
	if len(ids) != 4 || ids[workers[0].ID] != workers[0].ID || ids[workers[1].ID] != workers[1].ID || ids["xyz"] != "xyz" || ids[workers[2].ID] != "88882222" {
		t.Fatalf("worker IDs: %v", ids)
	}
}

func TestFutureReadingHasNoBudgetOrMean(t *testing.T) {
	a := account(instant+60000, 54)
	rows := []ops.UsageAccountRow{{UsageAccount: a}}
	v := Insight(a.Windows[0], a.ObservedAt, instant, Trend{})
	g := ops.SummarizeUsage(rows, time.UnixMilli(instant)).Groups[0]
	if v.Reading != "unknown" || v.Pace != "unknown" || v.BudgetDeltaPoints != nil || v.PaceDeltaPercent != nil || g.Known != 0 || g.MeanUsedPercent != nil || g.Unknown != 1 {
		t.Fatal("clock skew was presented as fresh measured usage")
	}
	if Summary(rows, instant).Waiting != 1 {
		t.Fatal("future reading received a pace classification")
	}
}
