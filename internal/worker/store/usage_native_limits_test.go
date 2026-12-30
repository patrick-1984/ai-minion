package store

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func limitsStore(t *testing.T) (*Store, Enrollment) {
	t.Helper()
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	en := Enrollment{HubPub: pubKey(7), WorkerID: "worker", Owner: "test"}
	if err := s.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	storeApprovedUsageWelcome(t, s, en)
	return s, en
}

// An idle Claude session re-runs its status line every few seconds with the
// rate limits of its last API response. Those re-sends must neither look
// newer than an active session's limits nor replace them.
func TestNativeUsageIdleResendDoesNotFlipAccountLimits(t *testing.T) {
	ctx := context.Background()
	s, en := limitsStore(t)
	account := ops.UsageID("acct", "formula")
	five, week := (5 * time.Hour).Milliseconds(), (7 * 24 * time.Hour).Milliseconds()
	start := time.Now().Add(-10 * time.Minute)
	weekReset := start.Add(5 * 24 * time.Hour).UnixMilli()
	fiveReset := start.Add(3 * time.Hour).UnixMilli()
	pct := func(v float64) *float64 { return &v }
	save := func(name, native string, at time.Time, api int64, windows ...ops.UsageWindow) {
		t.Helper()
		id := ops.UsageID("native", native)
		row := ops.UsageSession{ID: id, NativeID: id, Name: name, Provider: "Anthropic", AccountID: account, AuthMode: "subscription", Source: "claude-statusline",
			ObservedAt: at.UnixMilli(), UsageCounters: ops.UsageCounters{APIDurationMS: &api}}
		a := ops.UsageAccount{ID: account, Provider: "Anthropic", AuthMode: "subscription", Source: "claude-statusline", ObservedAt: at.UnixMilli(), Windows: windows}
		if err := s.SaveNativeUsage(ctx, en, ops.UsageReport{Version: 1, ObservedAt: at.UnixMilli(), Sessions: []ops.UsageSession{row}, Accounts: []ops.UsageAccount{a}}, at); err != nil {
			t.Fatal(err)
		}
	}
	weekly := func(v float64) ops.UsageWindow {
		return ops.UsageWindow{Scope: "general", Period: "rolling", DurationMS: &week, UsedPercent: pct(v), ResetsAt: &weekReset}
	}
	short := ops.UsageWindow{Scope: "general", Period: "rolling", DurationMS: &five, UsedPercent: pct(3), ResetsAt: &fiveReset}
	// A (idle) was last active at start with 4% and no five-hour window.
	save("wb-5", "idle", start, 100, weekly(4))
	// B (active) reports 20% and a five-hour window a minute later.
	activeAt := start.Add(time.Minute)
	save("wb-1", "active", activeAt, 500, short, weekly(20))
	// A re-sends its unchanged limits every 5 s, long after B's report.
	var last time.Time
	for i := range 6 {
		last = activeAt.Add(time.Duration(i+1) * 5 * time.Second)
		save("wb-5", "idle", last, 100, weekly(4))
	}
	started := start.Add(-time.Hour).UnixMilli()
	report := ops.UsageReport{Version: 1, ObservedAt: last.UnixMilli(), Sessions: []ops.UsageSession{
		{ID: ops.UsageID("host", "wb-1"), Name: "wb-1", StartedAt: &started},
		{ID: ops.UsageID("host", "wb-5"), Name: "wb-5", StartedAt: &started},
	}}
	if err := s.NativeUsage(ctx, &report, 0); err != nil {
		t.Fatal(err)
	}
	if len(report.Accounts) != 2 {
		t.Fatalf("want one account row per session: %+v", report.Accounts)
	}
	for _, a := range report.Accounts {
		if a.ObservedAt != activeAt.UnixMilli() {
			t.Fatalf("limits time %d, want the active report %d (idle re-sends must not advance it)", a.ObservedAt, activeAt.UnixMilli())
		}
		if len(a.Windows) != 2 || *a.Windows[0].DurationMS != five || *a.Windows[0].UsedPercent != 3 || *a.Windows[1].UsedPercent != 20 {
			t.Fatalf("session %s: account must stay at weekly 20%% with a 5-hour window: %+v", a.SourceSessionID, a.Windows)
		}
	}
	// The stored idle row keeps the time its limits were first seen.
	var observed int64
	if err := s.db.QueryRowContext(ctx, `SELECT json_extract(account,'$.observed_at') FROM usage_native WHERE session_name='wb-5'`).Scan(&observed); err != nil || observed != start.UnixMilli() {
		t.Fatalf("idle limits time %d (%v), want first seen %d", observed, err, start.UnixMilli())
	}
	// New API activity in the idle session dates its limits anew.
	resumed := last.Add(5 * time.Second)
	save("wb-5", "idle", resumed, 900, weekly(21))
	if err := s.db.QueryRowContext(ctx, `SELECT json_extract(account,'$.observed_at') FROM usage_native WHERE session_name='wb-5'`).Scan(&observed); err != nil || observed != resumed.UnixMilli() {
		t.Fatalf("active limits time %d (%v), want %d", observed, err, resumed.UnixMilli())
	}
}

func TestNativeUsageClaudeRedrawWithoutWindowsKeepsObservationTime(t *testing.T) {
	ctx := t.Context()
	st, enrollment := limitsStore(t)
	id := ops.UsageID("fake account")
	first := time.Now().Add(-20 * time.Minute)
	pct := 28.0
	limit := ops.UsageWindow{Scope: "general", Period: "rolling", UsedPercent: &pct}
	save := func(session string, at time.Time, windows ...ops.UsageWindow) {
		t.Helper()
		native := ops.UsageID("native", session)
		row := ops.UsageSession{ID: native, NativeID: native, Name: session, Provider: "Anthropic", AuthMode: "subscription",
			AccountID: id, Source: "claude-statusline", ObservedAt: at.UnixMilli()}
		a := ops.UsageAccount{ID: id, Provider: "Anthropic", AuthMode: "subscription", Source: "claude-statusline", ObservedAt: at.UnixMilli(), Windows: windows}
		r := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: at.UnixMilli(), Sessions: []ops.UsageSession{row}, Accounts: []ops.UsageAccount{a}}
		if err := st.SaveNativeUsage(ctx, enrollment, r, at); err != nil {
			t.Fatal(err)
		}
	}
	save("first", first, limit)
	redraw := first.Add(19 * time.Minute)
	save("first", redraw)
	save("second", redraw.Add(time.Second))
	read := func(at time.Time, want int64) {
		t.Helper()
		started := first.Add(-time.Hour).UnixMilli()
		r := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: at.UnixMilli(), Sessions: []ops.UsageSession{
			{ID: ops.UsageID("host", "first"), Name: "first", StartedAt: &started},
			{ID: ops.UsageID("host", "second"), Name: "second", StartedAt: &started},
		}}
		if err := st.NativeUsage(ctx, &r, 0); err != nil {
			t.Fatal(err)
		}
		if len(r.Accounts) != 2 {
			t.Fatalf("expected one account observation per session, got %d", len(r.Accounts))
		}
		for _, a := range r.Accounts {
			if a.ObservedAt != want || len(a.Windows) != 1 || a.Windows[0].UsedPercent == nil || *a.Windows[0].UsedPercent != pct {
				t.Fatalf("account redraw had different limits or time: %+v, want time %d", a, want)
			}
		}
	}
	read(redraw.Add(time.Second), first.UnixMilli())
	newAt := redraw.Add(2 * time.Second)
	// A repeated cached percentage without any API counters cannot make
	// a paid attempt eligible again after a redraw.
	save("second", newAt, limit)
	read(newAt, first.UnixMilli())
	pct = 32
	changed := newAt.Add(time.Second)
	save("second", changed, limit)
	read(changed, changed.UnixMilli())
}

// Without API counters only a window that says something new dates itself.
// Claude Code reports the reset of one cycle a second apart from reply to
// reply, and one window can move while another stays.
func TestNativeUsageWithoutCountersDatesOnlyWhatChanged(t *testing.T) {
	s, en := limitsStore(t)
	now := time.Now().UTC().Truncate(10 * time.Minute)
	first := now.Add(-time.Hour)
	five, week := (5 * time.Hour).Milliseconds(), (7 * 24 * time.Hour).Milliseconds()
	weekReset, fiveReset := now.Add(24*time.Hour).UnixMilli(), now.Add(time.Hour).UnixMilli()
	id, native := ops.UsageID("acct"), ops.UsageID("native", "convo")
	window := func(duration int64, used float64, reset int64) ops.UsageWindow {
		return ops.UsageWindow{Scope: "general", Period: "rolling", DurationMS: &duration, UsedPercent: &used, ResetsAt: &reset}
	}
	save := func(at time.Time, windows ...ops.UsageWindow) ops.UsageAccount {
		t.Helper()
		row := ops.UsageSession{ID: native, NativeID: native, Name: "test", Provider: "Anthropic", AccountID: id, AuthMode: "subscription",
			Source: "claude-statusline", ObservedAt: at.UnixMilli()}
		a := ops.UsageAccount{ID: id, Provider: "Anthropic", AuthMode: "subscription", Source: "claude-statusline", ObservedAt: at.UnixMilli(), Windows: windows}
		r := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: at.UnixMilli(), Sessions: []ops.UsageSession{row}, Accounts: []ops.UsageAccount{a}}
		if err := s.SaveNativeUsageWithClaudeScope(t.Context(), en, r, at, "same"); err != nil {
			t.Fatal(err)
		}
		var raw string
		var stored ops.UsageAccount
		if err := s.db.QueryRowContext(t.Context(), "SELECT account FROM usage_native WHERE session_name='test'").Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(raw), &stored); err != nil {
			t.Fatal(err)
		}
		return stored
	}
	save(first, window(week, 31, weekReset), window(five, 3, fiveReset))
	repeat := save(now.Add(-2*time.Minute), window(week, 31, weekReset+1000), window(five, 3, fiveReset-1000))
	if repeat.ObservedAt != first.UnixMilli() || repeat.Windows[0].Basis != "" || repeat.Windows[1].Basis != "" {
		t.Fatalf("a reset one second later dated a repeated reading %d ms later: %+v", repeat.ObservedAt-first.UnixMilli(), repeat.Windows)
	}
	changed := save(now, window(week, 31, weekReset), window(five, 4, fiveReset))
	short, weekly := changed.Windows[0], changed.Windows[1]
	if *short.UsedPercent != 4 || short.MeasuredAt != now.UnixMilli() || short.Basis != ops.UsageBasisSession {
		t.Fatalf("the window that moved was not measured now: %+v", short)
	}
	if weekly.MeasuredAt != first.UnixMilli() || weekly.Basis != "" {
		t.Fatalf("the window that did not move lost its age: %+v, want %d", weekly, first.UnixMilli())
	}
	// The provider said 21% in between. The old 31% must not come back.
	corrected := window(week, 21, weekReset)
	corrected.Basis, corrected.MeasuredAt = ops.UsageBasisAccount, now.Add(-40*time.Minute).UnixMilli()
	for _, w := range ops.MergeUsageWindows(now, []ops.UsageWindow{corrected}, changed.DatedWindows()) {
		if *w.DurationMS == week && *w.UsedPercent != 21 {
			t.Fatalf("a repeated session reading replaced the provider's correction: %v%% used", *w.UsedPercent)
		}
	}
	// Once dated, an unchanged window keeps that date and its basis.
	again := save(now.Add(time.Minute), window(week, 31, weekReset+1000), window(five, 4, fiveReset+1000))
	if w := again.Windows[0]; w.MeasuredAt != now.UnixMilli() || w.Basis != ops.UsageBasisSession {
		t.Fatalf("a repeat changed the date of a measured window: %+v", w)
	}
}

// Two resets of one cycle a second apart can lie on both sides of any
// rounding, and Claude Code leaves out the last response at times. Neither
// makes a repeated reading a new one: an idle session's old 31% must not come
// back over the provider's 21%.
func TestNativeUsageRedrawIsNoMeasurement(t *testing.T) {
	now := time.Now().UTC().Truncate(10 * time.Minute)
	week := (7 * 24 * time.Hour).Milliseconds()
	boundary := now.Add(24*time.Hour + 5*time.Minute).UnixMilli()
	api, tokens := new(int64(9938)), &ops.UsageResponseTokens{InputTokens: new(int64(12)), OutputTokens: new(int64(23))}
	for name, tc := range map[string]struct {
		first, again ops.UsageCounters
		last         *ops.UsageResponseTokens
		lastAgain    *ops.UsageResponseTokens
		reset        int64
		used         float64
		measured     bool
	}{
		"reset across a boundary":                    {reset: boundary + 1000, used: 31},
		"lower value across a boundary":              {reset: boundary + 1000, used: 30},
		"higher value across a boundary":             {reset: boundary + 1000, used: 32, measured: true},
		"next cycle":                                 {reset: boundary + week, used: 1, measured: true},
		"last response left out":                     {first: ops.UsageCounters{APIDurationMS: api}, again: ops.UsageCounters{APIDurationMS: api}, last: tokens, reset: boundary, used: 31},
		"last response back":                         {first: ops.UsageCounters{APIDurationMS: api}, again: ops.UsageCounters{APIDurationMS: api}, lastAgain: tokens, reset: boundary, used: 31},
		"cost left out":                              {first: ops.UsageCounters{APIDurationMS: api, CostUSD: new(1.5)}, again: ops.UsageCounters{APIDurationMS: api}, reset: boundary, used: 31},
		"no counter in common":                       {first: ops.UsageCounters{CostUSD: new(1.5)}, again: ops.UsageCounters{APIDurationMS: api}, reset: boundary, used: 31},
		"API time moved, last response left out":     {first: ops.UsageCounters{APIDurationMS: api}, again: ops.UsageCounters{APIDurationMS: new(int64(9939))}, last: tokens, reset: boundary, used: 31, measured: true},
		"another response, the only counter of both": {first: ops.UsageCounters{CostUSD: new(1.5)}, last: tokens, lastAgain: &ops.UsageResponseTokens{InputTokens: new(int64(13))}, reset: boundary, used: 31, measured: true},
	} {
		t.Run(name, func(t *testing.T) {
			s, en := limitsStore(t)
			id, native := ops.UsageID("acct"), ops.UsageID("native", "convo")
			save := func(at time.Time, counters ops.UsageCounters, last *ops.UsageResponseTokens, used float64, reset int64) ops.UsageAccount {
				t.Helper()
				row := ops.UsageSession{ID: native, NativeID: native, Name: "test", Provider: "Anthropic", AccountID: id, AuthMode: "subscription",
					Source: "claude-statusline", ObservedAt: at.UnixMilli(), LastResponseUsage: last, UsageCounters: counters}
				a := ops.UsageAccount{ID: id, Provider: "Anthropic", AuthMode: "subscription", Source: "claude-statusline", ObservedAt: at.UnixMilli(),
					Windows: []ops.UsageWindow{{Scope: "general", Period: "rolling", DurationMS: &week, UsedPercent: &used, ResetsAt: &reset}}}
				r := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: at.UnixMilli(), Sessions: []ops.UsageSession{row}, Accounts: []ops.UsageAccount{a}}
				if err := s.SaveNativeUsageWithClaudeScope(t.Context(), en, r, at, "same"); err != nil {
					t.Fatal(err)
				}
				var raw string
				var stored ops.UsageAccount
				if err := s.db.QueryRowContext(t.Context(), "SELECT account FROM usage_native WHERE session_name='test'").Scan(&raw); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal([]byte(raw), &stored); err != nil {
					t.Fatal(err)
				}
				return stored
			}
			first := now.Add(-time.Hour)
			save(first, tc.first, tc.last, 31, boundary-1000)
			again := save(now, tc.again, tc.lastAgain, tc.used, tc.reset)
			want, basis := first.UnixMilli(), ""
			if tc.measured {
				want, basis = now.UnixMilli(), ops.UsageBasisSession
			}
			if w := again.DatedWindows(); len(w) != 1 || w[0].MeasuredAt != want || w[0].Basis != basis {
				t.Fatalf("the second line dated its reading %d ms after the first, basis %q; want %d ms", w[0].MeasuredAt-first.UnixMilli(), w[0].Basis, want-first.UnixMilli())
			}
		})
	}
}

// A Claude run that ends inside a live pane (SessionEnd) is reported as
// stopped; a resume of the same run (a later SessionStart) is running again.
func TestNativeUsageMarksAClaudeRunStoppedBySessionEnd(t *testing.T) {
	ctx := context.Background()
	s, en := limitsStore(t)
	native := ops.UsageID("native", "run")
	at := time.Now().Add(-time.Minute)
	api := int64(10)
	row := ops.UsageSession{ID: native, NativeID: native, Name: "wb-2", Harness: "claude", AuthMode: "unknown", Source: "claude-statusline", ObservedAt: at.UnixMilli(), UsageCounters: ops.UsageCounters{APIDurationMS: &api}}
	if err := s.SaveNativeUsage(ctx, en, ops.UsageReport{Version: 1, ObservedAt: at.UnixMilli(), Sessions: []ops.UsageSession{row}}, at); err != nil {
		t.Fatal(err)
	}
	event := func(kind string, when time.Time) {
		t.Helper()
		hook := ops.UsageSession{ID: native, NativeID: native, Name: "wb-2", Harness: "claude", AuthMode: "unknown", Source: "claude-hook", ObservedAt: when.UnixMilli()}
		e := ops.UsageEvent{ID: ops.UsageID("event", kind, when.String()), NativeID: native, Kind: kind, Source: "claude-hook", ObservedAt: when.UnixMilli()}
		if err := s.SaveNativeUsage(ctx, en, ops.UsageReport{Version: 1, ObservedAt: when.UnixMilli(), Sessions: []ops.UsageSession{hook}, Events: []ops.UsageEvent{e}}, when); err != nil {
			t.Fatal(err)
		}
	}
	live := func(*ops.UsageSession) {}
	read := func(now time.Time) ops.UsageSession {
		t.Helper()
		started := at.Add(-time.Hour).UnixMilli()
		report := ops.UsageReport{Version: 1, ObservedAt: now.UnixMilli(), Complete: true, Sessions: []ops.UsageSession{{ID: ops.UsageID("host", "wb-2"), Name: "wb-2", AuthMode: "unknown", Source: "session-host", StartedAt: &started, ObservedAt: now.UnixMilli()}}}
		live(&report.Sessions[0])
		if err := s.NativeUsage(ctx, &report, 0); err != nil {
			t.Fatal(err)
		}
		if err := report.Check(now); err != nil {
			t.Fatalf("report with a stopped run is invalid: %v", err)
		}
		return report.Sessions[0]
	}
	if got := read(at.Add(time.Second)); got.StoppedAt != nil {
		t.Fatal("a running Claude run must not be stopped")
	}
	end := at.Add(2 * time.Second)
	event("session_stopped", end)
	got := read(end.Add(time.Second))
	if got.StoppedAt == nil || *got.StoppedAt != end.UnixMilli() || got.ObservedAt < end.UnixMilli() {
		t.Fatalf("SessionEnd must stop the run: %+v", got)
	}
	// Claude Code was started again in the same pane. Until its first status
	// line the ended run is still the newest document of this session.
	live = func(row *ops.UsageSession) {
		row.Harness, row.Provider, row.AuthMode, row.AccountID = "claude", "Anthropic", "subscription", ops.UsageID("acct")
		row.MonitorBinding, row.MonitorSeat = ops.UsageID("new process"), ops.UsageID("same seat")
		row.MonitorConversation = ops.UsageID("usage-monitor-conversation", "claude", "next")
	}
	// The replacement is not that run: with its identity and time the Hub
	// would take the row for one from before what it already knows.
	replaced := end.Add(2 * time.Second)
	if got := read(replaced); got.StoppedAt != nil || got.MonitorBinding != ops.UsageID("new process") || got.MonitorSeat != ops.UsageID("same seat") ||
		got.NativeID != "" || got.APIDurationMS != nil || got.ObservedAt != replaced.UnixMilli() {
		t.Fatalf("the previous run was taken for the live replacement: %+v", got)
	}
	live = func(*ops.UsageSession) {}
	event("session_started", end.Add(10*time.Second))
	if got := read(end.Add(11 * time.Second)); got.StoppedAt != nil {
		t.Fatal("a resumed run is running again")
	}
}
