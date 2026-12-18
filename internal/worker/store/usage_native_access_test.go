package store

import (
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// A Worker on a platform without process access (Windows) can never verify
// the account of a session. An explicitly attributed subscription
// observation keeps its account there, as in v0.35.15; observed API access
// and a different verified account still win on every platform. With process
// access (Linux) an unverified harness session still drops the attribution.
func TestNativeUsageAttributionFollowsTheProcessAccessCapability(t *testing.T) {
	ctx := t.Context()
	s := openStore(t, t.TempDir())
	now := time.Now()
	en := Enrollment{HubPub: pubKey(11), WorkerID: "worker", Owner: "test"}
	if err := s.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	storeApprovedUsageWelcome(t, s, en)
	attributed := ops.UsageID("operator-subscription-profile", "synthetic-hub", "Anthropic", "work")
	native := ops.UsageID("native", "attributed-run")
	then := now.Add(-time.Minute).UnixMilli()
	row := ops.UsageSession{ID: native, NativeID: native, Name: "tty", Harness: "claude", Provider: "Anthropic",
		AccountID: attributed, AuthMode: "subscription", Source: "claude-statusline", ObservedAt: then}
	sample := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: then, Sessions: []ops.UsageSession{row},
		Accounts: []ops.UsageAccount{{ID: attributed, Provider: "Anthropic", Label: "work", AuthMode: "subscription",
			Source: "local-attribution", ObservedAt: then}},
		Events: []ops.UsageEvent{{ID: ops.UsageID("event", "attributed"), NativeID: native, AccountID: attributed,
			Kind: "turn_finished", Source: "claude-statusline", ObservedAt: then}}}
	if err := s.SaveNativeUsageWith(ctx, en, sample, now, NativeUsageSave{Explicit: true}); err != nil {
		t.Fatal(err)
	}
	apiID := ops.UsageID("session-access", "Anthropic", "api_key")
	otherID := ops.UsageID("subscription", "verified-other")
	for _, tc := range []struct {
		name              string
		mode, account     string
		noProcessAccess   bool
		wantAccount       string
		wantAttributedRow bool // the attributed account row is reported
	}{
		// Linux: unverified harness session, byte-for-byte the current rule.
		{"process access, unknown access", "unknown", "", false, "", false},
		{"process access, unverified subscription", "subscription", "", false, "", false},
		// Windows: no process access; the explicit attribution stays.
		{"no process access, unknown access", "unknown", "", true, attributed, true},
		// Only unknown access is excused: a subscription without its verified
		// account is still not the observation's.
		{"no process access, unverified subscription", "subscription", "", true, "", false},
		// API access and a different verified account win on both.
		{"process access, API session", "api", apiID, false, apiID, false},
		{"no process access, API session", "api", apiID, true, apiID, false},
		{"process access, other verified account", "subscription", otherID, false, otherID, false},
		{"no process access, other verified account", "subscription", otherID, true, otherID, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started := now.Add(-time.Hour).UnixMilli()
			host := ops.UsageSession{ID: ops.UsageID("host", "tty"), Name: "tty", StartedAt: &started, Harness: "claude",
				Provider: "Anthropic", AuthMode: tc.mode, AccountID: tc.account, Source: "session-host", ObservedAt: now.UnixMilli()}
			report := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: now.UnixMilli(), Sessions: []ops.UsageSession{host}}
			if err := s.NativeUsageWith(ctx, &report, 0, NativeUsageRead{NoProcessAccess: tc.noProcessAccess}); err != nil {
				t.Fatal(err)
			}
			got := report.Sessions[0]
			if got.AccountID != tc.wantAccount {
				t.Fatalf("session account = %q, want %q (%+v)", got.AccountID, tc.wantAccount, got)
			}
			reported := false
			for _, a := range report.Accounts {
				reported = reported || a.ID == attributed
			}
			if reported != tc.wantAttributedRow {
				t.Fatalf("attributed account reported = %t, want %t: %+v", reported, tc.wantAttributedRow, report.Accounts)
			}
			for _, e := range report.Events {
				if e.AccountID == attributed && tc.wantAccount != attributed {
					t.Fatalf("an event kept the dropped attribution: %+v", e)
				}
			}
			if tc.wantAccount == attributed && (got.AuthMode != "subscription" || len(report.Events) != 1 || report.Events[0].AccountID != attributed) {
				t.Fatalf("kept attribution is incomplete: %+v events %+v", got, report.Events)
			}
		})
	}
	// The read without a platform capability is the Linux rule.
	started := now.Add(-time.Hour).UnixMilli()
	report := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: now.UnixMilli(), Sessions: []ops.UsageSession{{
		ID: ops.UsageID("host", "tty"), Name: "tty", StartedAt: &started, Harness: "claude", Provider: "Anthropic",
		AuthMode: "unknown", Source: "session-host", ObservedAt: now.UnixMilli()}}}
	if err := s.NativeUsage(ctx, &report, 0); err != nil {
		t.Fatal(err)
	}
	if report.Sessions[0].AccountID != "" || len(report.Accounts) != 0 {
		t.Fatalf("the default read kept an unverified attribution: %+v %+v", report.Sessions[0], report.Accounts)
	}
}
