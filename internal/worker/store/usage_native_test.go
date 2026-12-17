package store

import (
	"context"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func TestNativeUsageRetriesAndGenerationFence(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	now := time.Now()
	en := Enrollment{HubPub: pubKey(4), WorkerID: "worker", Owner: "test"}
	if err := s.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	id := ops.UsageID("native", "example")
	n := int64(20)
	row := ops.UsageSession{ID: id, NativeID: id, Name: "tty", AuthMode: "api", Source: "deepseek-response", ObservedAt: now.UnixMilli(), UsageCounters: ops.UsageCounters{InputTokens: &n, OutputTokens: &n}}
	r := ops.UsageReport{Version: 1, ObservedAt: now.UnixMilli(), Sessions: []ops.UsageSession{row}, Events: []ops.UsageEvent{{ID: ops.UsageID("event", "one"), NativeID: id, Kind: "turn_finished", Source: "deepseek-response", ObservedAt: now.UnixMilli()}}}
	if err := s.SaveNativeUsage(ctx, en, r, now); err == nil {
		t.Fatal("accepted unregistered telemetry")
	}
	storeApprovedUsageWelcome(t, s, en)
	for range 2 {
		if err := s.SaveNativeUsage(ctx, en, r, now); err != nil {
			t.Fatal(err)
		}
	}
	r.Events[0].ID = ops.UsageID("event", "two")
	if err := s.SaveNativeUsage(ctx, en, r, now); err != nil {
		t.Fatal(err)
	}
	hostID := ops.UsageID("host", "synthetic")
	started := now.Add(-time.Hour).UnixMilli()
	report := ops.UsageReport{Version: 1, ObservedAt: now.UnixMilli(), Sessions: []ops.UsageSession{{ID: hostID, Name: "tty", StartedAt: &started}}}
	if err := s.NativeUsage(ctx, &report, 0); err != nil {
		t.Fatal(err)
	}
	if got := *report.Sessions[0].InputTokens; got != 40 {
		t.Fatalf("cumulative %d, want 40", got)
	}
	if len(report.Events) != 2 || report.Events[1].SessionID != hostID {
		t.Fatalf("events %+v", report.Events)
	}
	report.Events = nil
	if err := s.NativeUsage(ctx, &report, report.ObservedAt); err != nil || len(report.Events) != 0 {
		t.Fatal("replayed acknowledged event")
	}
	changed := en
	changed.Owner = "next"
	if err := s.SaveEnrollment(ctx, changed); err != nil {
		t.Fatal(err)
	}
	storeApprovedUsageWelcome(t, s, changed)
	if err := s.SaveNativeUsage(ctx, en, r, now); err == nil {
		t.Fatal("accepted old owner after new registration")
	}
}

func TestNativeUsageObservedAPIAccessBeatsTheProfileSubscription(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	now := time.Now()
	en := Enrollment{HubPub: pubKey(5), WorkerID: "worker", Owner: "test"}
	if err := s.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	storeApprovedUsageWelcome(t, s, en)
	subID := ops.UsageID("subscription", "profile")
	id := ops.UsageID("native", "api-session")
	row := ops.UsageSession{ID: id, NativeID: id, Name: "tty", Provider: "Anthropic", AccountID: subID, AuthMode: "subscription", Source: "claude-statusline", ObservedAt: now.UnixMilli()}
	r := ops.UsageReport{Version: 1, ObservedAt: now.UnixMilli(), Sessions: []ops.UsageSession{row},
		Accounts: []ops.UsageAccount{{ID: subID, Provider: "Anthropic", Label: "me@example.org", AuthMode: "subscription", Source: "claude-statusline", ObservedAt: now.UnixMilli(), TimeSource: "worker_measured"}}}
	if err := s.SaveNativeUsage(ctx, en, r, now); err != nil {
		t.Fatal(err)
	}
	apiID := ops.UsageID("session-access", "Anthropic", "custom_endpoint")
	started := now.Add(-time.Hour).UnixMilli()
	report := ops.UsageReport{Version: 1, ObservedAt: now.UnixMilli(),
		Sessions: []ops.UsageSession{{ID: ops.UsageID("host", "x"), Name: "tty", StartedAt: &started, Provider: "Anthropic", AuthMode: "api", AccountID: apiID}},
		Accounts: []ops.UsageAccount{{ID: apiID, Provider: "Anthropic", AuthMode: "api", Label: "Custom endpoint (not told apart)"}}}
	if err := s.NativeUsage(ctx, &report, 0); err != nil {
		t.Fatal(err)
	}
	got := report.Sessions[0]
	if got.AuthMode != "api" || got.AccountID != apiID {
		t.Fatalf("session relabelled as the subscription: %+v", got)
	}
	if len(report.Accounts) != 1 || report.Accounts[0].ID != apiID {
		t.Fatalf("subscription account attributed to the API session: %+v", report.Accounts)
	}
}

func TestNativeUsageEventsNeverCarryAnAccountOfACorrectedSession(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	now := time.Now()
	en := Enrollment{HubPub: pubKey(6), WorkerID: "worker", Owner: "test"}
	if err := s.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	storeApprovedUsageWelcome(t, s, en)
	subID := ops.UsageID("subscription", "profile")
	id := ops.UsageID("native", "api-session")
	row := ops.UsageSession{ID: id, NativeID: id, Name: "tty", Provider: "Anthropic", AccountID: subID, AuthMode: "subscription", Source: "claude-statusline", ObservedAt: now.UnixMilli()}
	acct := ops.UsageAccount{ID: subID, Provider: "Anthropic", Label: "me@example.org", AuthMode: "subscription", Source: "claude-statusline", ObservedAt: now.UnixMilli(), TimeSource: "worker_measured"}
	if err := s.SaveNativeUsage(ctx, en, ops.UsageReport{Version: 1, ObservedAt: now.UnixMilli(), Sessions: []ops.UsageSession{row}, Accounts: []ops.UsageAccount{acct}}, now); err != nil {
		t.Fatal(err)
	}
	hook := row
	hook.Source = "claude-hook"
	ev := ops.UsageEvent{ID: ops.UsageID("event", "e1"), NativeID: id, AccountID: subID, Kind: "task_finished", Source: "claude-hook", ObservedAt: now.UnixMilli()}
	if err := s.SaveNativeUsage(ctx, en, ops.UsageReport{Version: 1, ObservedAt: now.UnixMilli(), Sessions: []ops.UsageSession{hook}, Accounts: []ops.UsageAccount{acct}, Events: []ops.UsageEvent{ev}}, now); err != nil {
		t.Fatal(err)
	}
	apiID := ops.UsageID("session-access", "Anthropic", "api_key")
	started := now.Add(-time.Hour).UnixMilli()
	report := ops.UsageReport{Version: 1, ObservedAt: now.UnixMilli(),
		Sessions: []ops.UsageSession{{ID: ops.UsageID("host", "x"), Name: "tty", StartedAt: &started, Provider: "Anthropic", AuthMode: "api", AccountID: apiID}}}
	if err := s.NativeUsage(ctx, &report, 0); err != nil {
		t.Fatal(err)
	}
	if len(report.Events) != 1 || report.Events[0].AccountID != apiID {
		t.Fatalf("events %+v", report.Events)
	}
}

func TestNativeUsageKeepsAnExpiredClaudeWindowAsReset(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	now := time.Now()
	en := Enrollment{HubPub: pubKey(5), WorkerID: "worker", Owner: "test"}
	if err := s.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	storeApprovedUsageWelcome(t, s, en)
	native := ops.UsageID("native", "claude-window")
	account := ops.UsageID("acct", "sub")
	five, week := int64(5*3600*1000), int64(7*24*3600*1000)
	pct := func(v float64) *float64 { return &v }
	save := func(at time.Time, windows ...ops.UsageWindow) {
		t.Helper()
		row := ops.UsageSession{ID: native, NativeID: native, Name: "tty", Provider: "Anthropic", AccountID: account, AuthMode: "subscription", Source: "claude-statusline", ObservedAt: at.UnixMilli()}
		a := ops.UsageAccount{ID: account, Provider: "Anthropic", AuthMode: "subscription", Source: "claude-statusline", ObservedAt: at.UnixMilli(), Windows: windows}
		if err := s.SaveNativeUsage(ctx, en, ops.UsageReport{Version: 1, ObservedAt: at.UnixMilli(), Sessions: []ops.UsageSession{row}, Accounts: []ops.UsageAccount{a}}, at); err != nil {
			t.Fatal(err)
		}
	}
	reset := now.Add(-time.Minute).UnixMilli()
	weekReset := now.Add(24 * time.Hour).UnixMilli()
	earlier := now.Add(-time.Hour)
	save(earlier,
		ops.UsageWindow{Scope: "general", Period: "rolling", DurationMS: &five, UsedPercent: pct(100), ResetsAt: &reset},
		ops.UsageWindow{Scope: "general", Period: "rolling", DurationMS: &week, UsedPercent: pct(40), ResetsAt: &weekReset})
	// The next payload carries only the weekly window.
	save(now, ops.UsageWindow{Scope: "general", Period: "rolling", DurationMS: &week, UsedPercent: pct(41), ResetsAt: &weekReset})
	started := now.Add(-2 * time.Hour).UnixMilli()
	report := ops.UsageReport{Version: 1, ObservedAt: now.UnixMilli(), Sessions: []ops.UsageSession{{ID: ops.UsageID("host", "x"), Name: "tty", StartedAt: &started}}}
	if err := s.NativeUsage(ctx, &report, 0); err != nil || len(report.Accounts) != 1 {
		t.Fatalf("err %v accounts %+v", err, report.Accounts)
	}
	var gotFive, gotWeek *ops.UsageWindow
	for i, w := range report.Accounts[0].Windows {
		switch *w.DurationMS {
		case five:
			gotFive = &report.Accounts[0].Windows[i]
		case week:
			gotWeek = &report.Accounts[0].Windows[i]
		}
	}
	if gotFive == nil || gotFive.UsedPercent == nil || *gotFive.UsedPercent != 0 || gotFive.ResetsAt == nil || *gotFive.ResetsAt != reset {
		t.Fatalf("the five-hour window must stay, marked reset: %+v", report.Accounts[0].Windows)
	}
	if gotWeek == nil || *gotWeek.UsedPercent != 41 {
		t.Fatalf("weekly window: %+v", gotWeek)
	}
	// A weekly-only report of a second pane on the same account keeps it too,
	// still with the original reset time.
	other := ops.UsageID("native", "claude-window-2")
	row := ops.UsageSession{ID: other, NativeID: other, Name: "tty2", Provider: "Anthropic", AccountID: account, AuthMode: "subscription", Source: "claude-statusline", ObservedAt: now.UnixMilli()}
	a := ops.UsageAccount{ID: account, Provider: "Anthropic", AuthMode: "subscription", Source: "claude-statusline", ObservedAt: now.UnixMilli(),
		Windows: []ops.UsageWindow{{Scope: "general", Period: "rolling", DurationMS: &week, UsedPercent: pct(42), ResetsAt: &weekReset}}}
	if err := s.SaveNativeUsage(ctx, en, ops.UsageReport{Version: 1, ObservedAt: now.UnixMilli(), Sessions: []ops.UsageSession{row}, Accounts: []ops.UsageAccount{a}}, now); err != nil {
		t.Fatal(err)
	}
	report = ops.UsageReport{Version: 1, ObservedAt: now.UnixMilli(), Sessions: []ops.UsageSession{{ID: ops.UsageID("host", "y"), Name: "tty2", StartedAt: &started}}}
	if err := s.NativeUsage(ctx, &report, 0); err != nil || len(report.Accounts) != 1 || len(report.Accounts[0].Windows) != 2 {
		t.Fatalf("second pane lost the five-hour window: %v %+v", err, report.Accounts)
	}
}

func TestNativeUsageRepairsLegacyAPIRowsAndKeepsTheSessionAccount(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	now := time.Now()
	en := Enrollment{HubPub: pubKey(6), WorkerID: "worker", Owner: "test"}
	if err := s.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	storeApprovedUsageWelcome(t, s, en)
	native := ops.UsageID("native", "legacy")
	cost := 1.5
	// A v0.20.0 row: verified API access, no account.
	row := ops.UsageSession{ID: native, NativeID: native, Name: "tty", Provider: "Anthropic", AuthMode: "api", Source: "claude-statusline", ObservedAt: now.UnixMilli(), EstimatedCostUSD: &cost}
	if err := s.SaveNativeUsage(ctx, en, ops.UsageReport{Version: 1, ObservedAt: now.UnixMilli(), Sessions: []ops.UsageSession{row}}, now); err != nil {
		t.Fatal(err)
	}
	started := now.Add(-time.Hour).UnixMilli()
	report := ops.UsageReport{Version: 1, ObservedAt: now.Add(time.Minute).UnixMilli(), Sessions: []ops.UsageSession{{ID: ops.UsageID("host", "x"), Name: "tty", StartedAt: &started}}}
	if err := s.NativeUsage(ctx, &report, 0); err != nil {
		t.Fatal(err)
	}
	want := AggregateAPIAccount("Anthropic", false, 0).ID
	if got := report.Sessions[0]; got.AccountID != want || len(report.Accounts) != 1 || report.Accounts[0].ID != want {
		t.Fatalf("legacy row: %+v accounts %+v", got, report.Accounts)
	}
}

func TestNativeUsageCannotReplaceTheActiveSubscription(t *testing.T) {
	ctx := t.Context()
	s := openStore(t, t.TempDir())
	now := time.Now()
	en := Enrollment{HubPub: pubKey(8), WorkerID: "worker", Owner: "test"}
	if err := s.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	storeApprovedUsageWelcome(t, s, en)
	oldID := ops.UsageID("subscription", "previous")
	newID := ops.UsageID("subscription", "active")
	run := ops.UsageID("native", "former-harness")
	then := now.Add(-time.Minute).UnixMilli()
	prior := ops.UsageSession{ID: run, NativeID: run, Name: "tty", Harness: "claude",
		Provider: "Anthropic", AccountID: oldID, AuthMode: "subscription",
		Source: "claude-statusline", ObservedAt: then}
	sample := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: then, Sessions: []ops.UsageSession{prior},
		Accounts: []ops.UsageAccount{{ID: oldID, Provider: "Anthropic", Label: "previous@example.invalid",
			AuthMode: "subscription", Source: "claude-statusline", ObservedAt: then}},
		Events: []ops.UsageEvent{{ID: ops.UsageID("event", "previous-profile"),
			NativeID: run, AccountID: oldID, Kind: "turn_finished", Source: "claude-statusline", ObservedAt: then}}}
	if err := s.SaveNativeUsage(ctx, en, sample, now); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		harness, account, mode string
	}{{"claude", newID, "subscription"}, {"claude", "", "subscription"}, {"", "", "unknown"}} {
		started := now.Add(-time.Hour).UnixMilli()
		active := ops.UsageSession{ID: ops.UsageID("host", "same-tmux-session"), Name: "tty",
			StartedAt: &started, Harness: tc.harness, Provider: "Anthropic", AccountID: tc.account,
			AuthMode: tc.mode, Source: "session-host", ObservedAt: now.UnixMilli()}
		report := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: now.UnixMilli(), Sessions: []ops.UsageSession{active}}
		if err := s.NativeUsage(ctx, &report, 0); err != nil {
			t.Fatal(err)
		}
		if report.Sessions[0].AccountID != tc.account || report.Sessions[0].Harness != tc.harness || len(report.Accounts) > 0 {
			t.Fatal("an earlier exporter observation supplied the active account")
		}
		if len(report.Events) != 1 || report.Events[0].AccountID != "" {
			t.Fatal("earlier exporter events were attributed to a previous account")
		}
	}
}
