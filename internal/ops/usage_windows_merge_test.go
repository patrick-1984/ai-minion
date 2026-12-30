package ops

import (
	"math/rand/v2"
	"reflect"
	"testing"
	"time"
)

func TestMergeUsageWindowsPicksTheMostInformativeReadingPerWindow(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	five, week := (5 * time.Hour).Milliseconds(), (7 * 24 * time.Hour).Milliseconds()
	weekReset := now.Add(5 * 24 * time.Hour).UnixMilli()
	fiveReset := now.Add(2 * time.Hour).UnixMilli()
	oldFiveReset := now.Add(-time.Hour).UnixMilli()
	pct := func(v float64) *float64 { return &v }
	w := func(d int64, used float64, reset int64) UsageWindow {
		return UsageWindow{Scope: "general", Period: "rolling", DurationMS: &d, UsedPercent: pct(used), ResetsAt: &reset}
	}
	idle := []UsageWindow{w(week, 4, weekReset)}                           // an idle session's old reading
	active := []UsageWindow{w(five, 3, fiveReset), w(week, 20, weekReset)} // the active session
	for _, order := range [][][]UsageWindow{{idle, active}, {active, idle}} {
		got := MergeUsageWindows(now, order...)
		if len(got) != 2 || *got[0].DurationMS != five || *got[0].UsedPercent != 3 || *got[1].DurationMS != week || *got[1].UsedPercent != 20 {
			t.Fatalf("same reset must keep the higher reading and the five-hour window: %+v", got)
		}
	}
	// A later reset is a newer window, even with a lower percentage.
	got := MergeUsageWindows(now, []UsageWindow{w(five, 90, oldFiveReset)}, []UsageWindow{w(five, 1, fiveReset)})
	if len(got) != 1 || *got[0].UsedPercent != 1 || *got[0].ResetsAt != fiveReset {
		t.Fatalf("later reset must win: %+v", got)
	}
	// An expired window reads as reset; one over for longer than its duration is dropped.
	got = MergeUsageWindows(now, []UsageWindow{w(five, 90, oldFiveReset), w(week, 10, now.Add(-8*24*time.Hour).UnixMilli())})
	if len(got) != 1 || *got[0].UsedPercent != 0 || *got[0].ResetsAt != oldFiveReset {
		t.Fatalf("expired windows: %+v", got)
	}
}

func TestMergeableUsageAccountsNeedsTheSamePlanAndStatusLine(t *testing.T) {
	a := UsageAccount{ID: "x", AuthMode: "subscription", Source: "claude-statusline", Plan: "max"}
	if !MergeableUsageAccounts(a, a) {
		t.Fatal("same account")
	}
	b := a
	b.Plan = "pro"
	c := a
	c.Source = "native-account"
	if MergeableUsageAccounts(a, b) || MergeableUsageAccounts(a, c) {
		t.Fatal("another plan or a discovery row must not merge")
	}
}

// The winner among readings of one window is the same in every order and in
// however many steps they are merged.
func TestMergeUsageWindowsDoesNotDependOnTheOrder(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 7, 0, 0, time.UTC)
	week := (7 * 24 * time.Hour).Milliseconds()
	reset := now.Add(3 * 24 * time.Hour)
	w := func(basis string, ago time.Duration, used float64, reset time.Time) UsageWindow {
		out := UsageWindow{Scope: "general", Period: "rolling", DurationMS: &week, UsedPercent: &used, Basis: basis, MeasuredAt: now.Add(-ago).UnixMilli()}
		if !reset.IsZero() {
			out.ResetsAt = new(reset.UnixMilli())
		}
		return out
	}
	var kinds []UsageWindow
	for _, basis := range []string{UsageBasisAccount, UsageBasisSession, ""} {
		for _, ago := range []time.Duration{-time.Minute, 0, 8 * time.Minute, 16 * time.Minute, 40 * time.Minute, 30 * time.Hour} {
			for _, used := range []float64{1, 31, 60} {
				for _, end := range []time.Time{reset, reset.Add(time.Second), reset.Add(-time.Hour), now.Add(-time.Minute), {}} {
					kinds = append(kinds, w(basis, ago, used, end))
				}
			}
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	for range 20000 {
		set := make([]UsageWindow, 3+r.IntN(3))
		for i := range set {
			set[i] = kinds[r.IntN(len(kinds))]
		}
		var want []UsageWindow
		for try := range 6 {
			r.Shuffle(len(set), func(i, j int) { set[i], set[j] = set[j], set[i] })
			var got []UsageWindow
			for _, w := range set {
				got = LatestUsageWindows(now, got, []UsageWindow{w})
			}
			if try == 0 {
				want = got
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("order changed the result for %+v: %+v, then %+v", set, want, got)
			}
		}
	}
}

func TestMergeUsageWindowsPrefersTheLaterMeasurement(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 7, 0, 0, time.UTC)
	week := (7 * 24 * time.Hour).Milliseconds()
	reset := now.Add(3 * 24 * time.Hour).UnixMilli()
	w := func(basis string, ago time.Duration, used float64) UsageWindow {
		return UsageWindow{Scope: "general", Period: "rolling", DurationMS: &week, UsedPercent: &used, ResetsAt: &reset, Basis: basis, MeasuredAt: now.Add(-ago).UnixMilli()}
	}
	early := w(UsageBasisAccount, time.Minute, 21)
	early.ResetsAt = new(reset - time.Hour.Milliseconds())
	ended := w(UsageBasisAccount, time.Hour, 90)
	ended.ResetsAt = new(now.Add(-time.Minute).UnixMilli())
	none := w(UsageBasisAccount, time.Minute, 0)
	none.ResetsAt = nil
	for name, c := range map[string]struct {
		a, b UsageWindow
		want float64
	}{
		"the provider corrected the balance":          {w(UsageBasisAccount, time.Hour, 31), w(UsageBasisAccount, 0, 21), 21},
		"an old session display after a correction":   {w(UsageBasisSession, 26*time.Hour, 31), w(UsageBasisAccount, 5*time.Minute, 21), 21},
		"an old display that a Worker cannot date":    {w("", 0, 31), w(UsageBasisAccount, 5*time.Minute, 21), 21},
		"a corrected balance with an earlier reset":   {w(UsageBasisSession, time.Hour, 31), early, 21},
		"the provider names no running cycle":         {w(UsageBasisSession, time.Hour, 31), none, 0},
		"a session a moment later":                    {w(UsageBasisAccount, 5*time.Minute, 21), w(UsageBasisSession, 0, 20), 21},
		"a session long after the last direct answer": {w(UsageBasisAccount, 2*time.Hour, 21), w(UsageBasisSession, 0, 34), 34},
		"two sessions within minutes":                 {w(UsageBasisSession, 2*time.Minute, 34), w(UsageBasisSession, 0, 33), 34},
		"a session much later with a lower value":     {w(UsageBasisSession, 5*time.Hour, 34), w(UsageBasisSession, 0, 12), 12},
		"any running cycle over one that has ended":   {ended, w("", 0, 2), 2},
		"a date still to come says nothing yet":       {w(UsageBasisAccount, -time.Minute, 31), w(UsageBasisSession, time.Hour, 21), 21},
		"a date still to come and no date":            {w(UsageBasisSession, -time.Minute, 31), w("", 0, 21), 31},
	} {
		t.Run(name, func(t *testing.T) {
			for _, order := range [][2]UsageWindow{{c.a, c.b}, {c.b, c.a}} {
				got := MergeUsageWindows(now, order[:1], order[1:])
				if len(got) != 1 || *got[0].UsedPercent != c.want {
					t.Fatalf("got %+v, want %v%% used", got, c.want)
				}
			}
		})
	}
}

func TestUsageAccountArrivedByLimitsAFastClock(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	ms := now.UnixMilli()
	a := UsageAccount{ObservedAt: ms + 5000, Windows: []UsageWindow{{MeasuredAt: ms - 1}, {MeasuredAt: ms + 4000}, {MeasuredAt: ms + 6000}, {}}}
	got := a.ArrivedBy(now)
	want := []UsageWindow{{MeasuredAt: ms - 1}, {MeasuredAt: ms}, {MeasuredAt: ms + 6000}, {}}
	if got.ObservedAt != ms || !reflect.DeepEqual(got.Windows, want) || a.Windows[1].MeasuredAt != ms+4000 {
		t.Fatalf("%+v, input %+v", got, a)
	}
	if later := now.Add(5 * time.Second); !reflect.DeepEqual(a.ArrivedBy(later), a) {
		t.Fatal("a reading of the past was changed")
	}
}
