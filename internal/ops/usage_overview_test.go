package ops

import (
	"math"
	"testing"
	"time"
)

func TestUsageSummaryDeduplicationAndCoverage(t *testing.T) {
	now := time.Now()
	v := float64(50)
	d := int64(time.Hour / time.Millisecond)
	reset := now.Add(30 * time.Minute).UnixMilli()
	w := UsageWindow{Scope: "general", Period: "fixed", DurationMS: &d, ResetsAt: &reset, UsedPercent: &v}
	row := func(id, auth string, age time.Duration, ws ...UsageWindow) UsageAccountRow {
		return UsageAccountRow{UsageAccount: UsageAccount{ID: UsageID("account", id), Provider: "test", AuthMode: auth, ObservedAt: now.Add(-age).UnixMilli(), Windows: ws}}
	}
	cases := []UsageAccountRow{row("one", "subscription", time.Minute, w), row("one", "subscription", 0, w), row("two", "subscription", 20*time.Minute, w), row("three", "subscription", 0), row("four", "api", 0), row("five", "unknown", 0)}
	got := SummarizeUsage(cases, now)
	if got.Accounts != 3 || got.WithoutWindows != 1 || len(got.Groups) != 1 {
		t.Fatalf("summary: %+v", got)
	}
	g := got.Groups[0]
	if g.Known != 1 || g.Stale != 1 || g.Unknown != 0 || g.MeanUsedPercent == nil || *g.MeanUsedPercent != 50 {
		t.Fatalf("coverage: %+v", g)
	}
	if p := w.Pace(now); p != "on_pace" {
		t.Fatalf("pace %s", p)
	}
	v = 0
	if w.Pace(now) != "below" {
		t.Fatal("zero mistaken for unknown")
	}
	v = 95
	if w.Pace(now) != "ahead" {
		t.Fatal("fast consumption not recognized")
	}
	for _, val := range []float64{-1, 101, math.NaN()} {
		v = val
		if w.Pace(now) != "unknown" {
			t.Fatal("invalid percentage")
		}
	}
	w.UsedPercent = nil
	if w.Pace(now) != "unknown" {
		t.Fatal("missing percentage")
	}
}

func TestUsageSummaryComparableProviderPeriodsAndUnits(t *testing.T) {
	now := time.Now()
	d := int64(5 * time.Hour / time.Millisecond)
	a, b := 20., 60.
	makeRow := func(provider, scope string, v *float64) UsageAccountRow {
		return UsageAccountRow{UsageAccount: UsageAccount{ID: UsageID("account", provider), Provider: provider, AuthMode: "subscription", ObservedAt: now.UnixMilli(), Windows: []UsageWindow{{Scope: scope, Period: "rolling", DurationMS: &d, UsedPercent: v}}}}
	}
	claude, codex := makeRow("Anthropic", "general", &a), makeRow("OpenAI", "codex.primary", &b)
	out := SummarizeUsage([]UsageAccountRow{claude, codex, codex}, now)
	any := false
	for _, g := range out.Groups {
		if g.Provider == "All subscriptions" {
			any = true
			if g.Known != 2 || g.Unknown != 0 || g.MeanUsedPercent == nil || *g.MeanUsedPercent != 40 {
				t.Fatalf("pooled comparable: %+v", g)
			}
		}
	}
	if !any {
		t.Fatal("missing comparable group")
	}
	daily := makeRow("Google", "gemini", &b)
	w := daily.Windows[0]
	w.Unit = "requests"
	other := w
	other.Unit = "tokens"
	daily.Windows = []UsageWindow{w, other}
	g := SummarizeUsage([]UsageAccountRow{daily}, now)
	if len(g.Groups) != 2 || g.Groups[0].Unknown < 0 || g.Groups[1].Unknown < 0 {
		t.Fatalf("mixed units: %+v", g)
	}
}

func TestUsageSummaryLastKnownWithinMeasuredCycle(t *testing.T) {
	now := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	nowMS := now.UnixMilli()
	week, short := (7 * 24 * time.Hour).Milliseconds(), (5 * time.Hour).Milliseconds()
	at := now.Add(-time.Hour).UnixMilli()
	weeklyReset, shortReset := now.Add(3*24*time.Hour).UnixMilli(), now.Add(time.Hour).UnixMilli()
	for _, tt := range []struct {
		name        string
		window      UsageWindow
		accountTime int64
		want        *UsageLastKnownMean
	}{
		{
			name: "measured zero", accountTime: nowMS,
			window: UsageWindow{Period: "rolling", DurationMS: &week, ResetsAt: &weeklyReset, MeasuredAt: at, UsedPercent: new(0.0)},
			want:   &UsageLastKnownMean{Accounts: 1, OldestAt: at, NewestAt: at},
		},
		{
			name: "legacy fixed short cycle", accountTime: at,
			window: UsageWindow{Period: "fixed", DurationMS: &short, ResetsAt: &shortReset, UsedPercent: new(19.0)},
			want:   &UsageLastKnownMean{MeanUsedPercent: 19, Accounts: 1, OldestAt: at, NewestAt: at},
		},
		{
			name: "expired exactly at reset", accountTime: at,
			window: UsageWindow{Period: "rolling", DurationMS: &week, ResetsAt: &nowMS, UsedPercent: new(54.0)},
		},
		{
			name: "recorded before the current cycle", accountTime: nowMS,
			window: UsageWindow{Period: "rolling", DurationMS: &week, ResetsAt: &weeklyReset, MeasuredAt: now.Add(-5 * 24 * time.Hour).UnixMilli(), UsedPercent: new(54.0)},
		},
		{
			name: "unstarted cycle", accountTime: at,
			window: UsageWindow{Period: "rolling", DurationMS: &week, ResetsAt: new(now.Add(8 * 24 * time.Hour).UnixMilli()), UsedPercent: new(54.0)},
		},
		{
			name: "measurement after report", accountTime: at,
			window: UsageWindow{Period: "rolling", DurationMS: &week, ResetsAt: &weeklyReset, MeasuredAt: nowMS, UsedPercent: new(54.0)},
		},
		{
			name: "no reset", accountTime: at,
			window: UsageWindow{Period: "rolling", DurationMS: &week, UsedPercent: new(54.0)},
		},
		{
			name: "no duration", accountTime: at,
			window: UsageWindow{Period: "rolling", ResetsAt: &weeklyReset, UsedPercent: new(54.0)},
		},
		{
			name: "total despite reset", accountTime: at,
			window: UsageWindow{Period: "total", DurationMS: &week, ResetsAt: &weeklyReset, UsedPercent: new(54.0)},
		},
		{
			name: "unknown utilization", accountTime: at,
			window: UsageWindow{Period: "rolling", DurationMS: &week, ResetsAt: &weeklyReset},
		},
		{
			name: "malformed utilization", accountTime: at,
			window: UsageWindow{Period: "rolling", DurationMS: &week, ResetsAt: &weeklyReset, UsedPercent: new(math.NaN())},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.window.Scope = "general"
			account := UsageAccount{ID: UsageID("last-known"), Provider: "Anthropic", AuthMode: "subscription",
				ObservedAt: tt.accountTime, Windows: []UsageWindow{tt.window}}
			out := SummarizeUsage([]UsageAccountRow{{UsageAccount: account}}, now)
			if len(out.Groups) != 1 {
				t.Fatalf("unexpected groups: %+v", out.Groups)
			}
			g := out.Groups[0]
			stale := 1
			if tt.window.UsedPercent == nil {
				stale = 0
			}
			if g.Known != 0 || g.MeanUsedPercent != nil || g.Stale != stale || g.Unknown != 1-stale {
				t.Fatalf("fresh mean or coverage changed: %+v", g)
			}
			if (g.LatestKnown == nil) != (tt.want == nil) || g.LatestKnown != nil && *g.LatestKnown != *tt.want {
				t.Fatalf("last-known mean = %+v, want %+v", g.LatestKnown, tt.want)
			}
		})
	}
}

func TestUsageProviderAliasesShareQuotaCohort(t *testing.T) {
	now := time.Now()
	pct := 40.
	d := int64(time.Hour / time.Millisecond)
	rows := []UsageAccountRow{}
	for _, name := range []string{"OpenAI", "open ai"} {
		rows = append(rows, UsageAccountRow{UsageAccount: UsageAccount{ID: UsageID("test", name), Provider: name, AuthMode: "subscription", ObservedAt: now.UnixMilli(), Windows: []UsageWindow{{Scope: "codex.primary", Period: "rolling", DurationMS: &d, UsedPercent: &pct}}}})
	}
	o := SummarizeUsage(rows, now)
	if len(o.Groups) != 1 || o.Groups[0].Provider != "OpenAI" || o.Groups[0].Known != 2 {
		t.Fatalf("alias cohorts: %+v", o.Groups)
	}
}

func TestUsageIngressRejectsEndpointPathsAndCredentialPayloads(t *testing.T) {
	now := time.Now()
	id := UsageID("fixture", "key")
	a := UsageAccount{ID: id, Provider: "OpenRouter", AuthMode: "api", Source: "native-api-identity", ObservedAt: now.UnixMilli(), KeyHint: "Credential / " + id[:10]}
	for _, origin := range []string{"https://user:password@example.invalid", "https://example.invalid/private", "https://example.invalid?token=private", "https://example.invalid#private"} {
		a.EndpointOrigin = origin
		r := UsageReport{Version: 1, ObservedAt: now.UnixMilli(), Accounts: []UsageAccount{a}}
		if r.Check(now) == nil {
			t.Fatal("accepted unsafe endpoint")
		}
	}
	a.EndpointOrigin = "https://example.invalid:8443"
	a.KeyHint = "full-credential-value"
	r := UsageReport{Version: 1, ObservedAt: now.UnixMilli(), Accounts: []UsageAccount{a}}
	if r.Check(now) == nil {
		t.Fatal("accepted a free-form key hint")
	}
}
