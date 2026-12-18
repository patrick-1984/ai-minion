package store

import (
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// review-helpers:begin

// fallbackSave records an observation; explicit marks an operator-selected
// subscription (a manual record or a bound exporter), not an auto-discovered one.
func fallbackSave(t *testing.T, s *Store, en Enrollment, r ops.UsageReport, now time.Time, explicit bool) {
	t.Helper()
	if err := s.SaveNativeUsageWith(t.Context(), en, r, now, NativeUsageSave{Explicit: explicit}); err != nil {
		t.Fatal(err)
	}
}

// fallbackRead merges the observations as a Worker without process access.
func fallbackRead(t *testing.T, s *Store, report *ops.UsageReport) {
	t.Helper()
	if err := s.NativeUsageWith(t.Context(), report, 0, NativeUsageRead{NoProcessAccess: true}); err != nil {
		t.Fatal(err)
	}
}

// review-helpers:end

func fallbackStore(t *testing.T) (*Store, Enrollment) {
	t.Helper()
	s := openStore(t, t.TempDir())
	en := Enrollment{HubPub: pubKey(31), WorkerID: "worker", Owner: "test"}
	if err := s.SaveEnrollment(t.Context(), en); err != nil {
		t.Fatal(err)
	}
	storeApprovedUsageWelcome(t, s, en)
	return s, en
}

// The live Windows session: harness found, access unknown, no account.
func fallbackLive(now time.Time) ops.UsageReport {
	started := now.Add(-time.Hour).UnixMilli()
	return ops.UsageReport{Version: ops.UsageVersion, ObservedAt: now.UnixMilli(), Sessions: []ops.UsageSession{{
		ID: ops.UsageID("host", "tty"), Name: "tty", StartedAt: &started, Harness: "claude", Provider: "Anthropic",
		AuthMode: "unknown", Source: "session-host", ObservedAt: now.UnixMilli()}}}
}

func fallbackSubscription(native, account string, at int64, used float64) ops.UsageReport {
	reset := at + time.Hour.Milliseconds()
	return ops.UsageReport{Version: ops.UsageVersion, ObservedAt: at,
		Sessions: []ops.UsageSession{{ID: native, NativeID: native, Name: "tty", Harness: "claude", Provider: "Anthropic",
			AccountID: account, AuthMode: "subscription", Source: "claude-statusline", ObservedAt: at}},
		Accounts: []ops.UsageAccount{{ID: account, Provider: "Anthropic", Label: "subscription", AuthMode: "subscription",
			Source: "local-attribution", ObservedAt: at, Windows: []ops.UsageWindow{{Scope: "five_hour", Period: "rolling",
				ResetsAt: &reset, UsedPercent: &used}}}}}
}

// Review finding 1: the profile switched from A to B before the exporter's
// auto-discovered account was refreshed, so B's reading arrives stamped with
// A's id. Only an operator-selected attribution may use the fallback.
func TestNativeUsageFallbackIgnoresAnAutoDiscoveredAccount(t *testing.T) {
	s, en := fallbackStore(t)
	now := time.Now()
	stale := ops.UsageID("subscription", "auto-discovered-a")
	fallbackSave(t, s, en, fallbackSubscription(ops.UsageID("native", "run"), stale, now.Add(-time.Minute).UnixMilli(), 73), now, false)
	report := fallbackLive(now)
	fallbackRead(t, s, &report)
	got := report.Sessions[0]
	t.Logf("outcome: session account %q, accounts %d", got.AccountID, len(report.Accounts))
	if got.AccountID == stale || len(report.Accounts) != 0 {
		t.Fatalf("an auto-discovered account carried the reading: %+v %+v", got, report.Accounts)
	}
}

// Review finding 2: two Claude panes in one host session. The active pane
// reported custom-endpoint access, an inactive pane a subscription; whichever
// redraws last, the subscription must not become the live session's account.
func TestNativeUsageFallbackRefusesAnAmbiguousHostSession(t *testing.T) {
	for _, subscriptionLast := range []bool{true, false} {
		t.Run(map[bool]string{true: "subscription pane last", false: "API pane last"}[subscriptionLast], func(t *testing.T) {
			s, en := fallbackStore(t)
			now := time.Now()
			sub := ops.UsageID("operator-subscription-profile", "synthetic-hub", "Anthropic", "work")
			apiID := ops.UsageID("session-access", "Anthropic", "custom_endpoint")
			apiAt, subAt := now.Add(-2*time.Minute).UnixMilli(), now.Add(-time.Minute).UnixMilli()
			if !subscriptionLast {
				apiAt, subAt = subAt, apiAt
			}
			apiRun := ops.UsageID("native", "active-pane")
			api := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: apiAt,
				Sessions: []ops.UsageSession{{ID: apiRun, NativeID: apiRun, Name: "tty", Harness: "claude", Provider: "Anthropic",
					AccountID: apiID, AuthMode: "api", CustomEndpoint: true, Source: "claude-statusline", ObservedAt: apiAt}},
				Accounts: []ops.UsageAccount{{ID: apiID, Provider: "Anthropic", Label: "Custom endpoint", AuthMode: "api",
					CustomEndpoint: true, Source: "session-access", ObservedAt: apiAt}}}
			fallbackSave(t, s, en, api, now, false)
			fallbackSave(t, s, en, fallbackSubscription(ops.UsageID("native", "inactive-pane"), sub, subAt, 40), now, true)
			report := fallbackLive(now)
			fallbackRead(t, s, &report)
			got := report.Sessions[0]
			t.Logf("outcome: session account %q mode %q, accounts %d", got.AccountID, got.AuthMode, len(report.Accounts))
			for _, a := range report.Accounts {
				if a.ID == sub {
					t.Fatalf("the inactive pane's subscription was reported: %+v", report.Accounts)
				}
			}
			if got.AccountID == sub {
				t.Fatalf("the inactive pane's subscription became the live account: %+v", got)
			}
		})
	}
}

// Review finding 3: a task finished under A; the same conversation resumed
// under B before the Hub drained the events. The event keeps A or loses its
// account; it never moves to B.
func TestNativeUsageFallbackNeverMovesAQueuedEvent(t *testing.T) {
	s, en := fallbackStore(t)
	now := time.Now()
	a := ops.UsageID("operator-subscription-profile", "synthetic-hub", "Anthropic", "first")
	b := ops.UsageID("operator-subscription-profile", "synthetic-hub", "Anthropic", "second")
	run := ops.UsageID("native", "conversation")
	first := now.Add(-3 * time.Minute).UnixMilli()
	fallbackSave(t, s, en, fallbackSubscription(run, a, first, 10), now, true)
	hook := fallbackSubscription(run, a, first+1, 10)
	hook.Sessions[0].Source = "claude-hook"
	hook.Accounts = nil
	hook.Events = []ops.UsageEvent{{ID: ops.UsageID("event", "finished-under-a"), NativeID: run, AccountID: a,
		Kind: "task_finished", Source: "claude-hook", ObservedAt: first + 1}}
	fallbackSave(t, s, en, hook, now, true)
	fallbackSave(t, s, en, fallbackSubscription(run, b, now.Add(-time.Minute).UnixMilli(), 20), now, true)
	report := fallbackLive(now)
	fallbackRead(t, s, &report)
	if len(report.Events) != 1 {
		t.Fatalf("events %+v", report.Events)
	}
	t.Logf("outcome: session account %q, event account %q", report.Sessions[0].AccountID, report.Events[0].AccountID)
	if got := report.Events[0].AccountID; got != a && got != "" {
		t.Fatalf("the event moved to another account: %q", got)
	}
}
