package store

import (
	"errors"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func nativeCheckAccountFixture() (time.Time, ops.UsageAccount, ops.UsageSession) {
	now := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	a := ops.UsageAccount{ID: ops.UsageID("quota-check-account"), Provider: "Anthropic", AuthMode: "subscription",
		Source: "claude-usage", Plan: "max", TimeSource: "worker_measured", NativeLabel: "profile@example.invalid",
		Windows: []ops.UsageWindow{
			insightReportWindow("general", 5*time.Hour, now.Add(4*time.Hour), 30),
			insightReportWindow("general", 7*24*time.Hour, now.Add(3*24*time.Hour), 45),
		}}
	session := ops.UsageSession{ID: ops.UsageID("quota-check-session"), Name: "local", Source: "session-host", AccountID: a.ID,
		Provider: a.Provider, AuthMode: a.AuthMode, Harness: "claude"}
	return now, a, session
}

func seedNativeCheckAccount(t *testing.T, s *Store, w ops.WorkerInfo, now time.Time, a ops.UsageAccount, session ops.UsageSession) {
	t.Helper()
	line, identity := a, a
	line.Source, line.SourceSessionID, line.TimeSource = "claude-statusline", session.ID, ""
	identity.Source, identity.TimeSource, identity.Windows = "claude-account", "", nil
	saveInsightReport(t, s, w, now, []ops.UsageSession{session}, line, identity)
}

func claimNativeCheck(t *testing.T, s *Store, w ops.WorkerInfo, id string, now time.Time) UsageLease {
	t.Helper()
	lease, err := s.ClaimUsagePollFor(t.Context(), w.ID, w.OwnerID, now, true)
	if err != nil || lease.ID == "" || lease.AccountID != id {
		t.Fatalf("claim native check: account match %t, lease present %t, %v", lease.AccountID == id, lease.ID != "", err)
	}
	return lease
}

func TestUsageNativeChecksTrackOnlyReturnedWindows(t *testing.T) {
	s := openTest(t)
	now, account, session := nativeCheckAccountFixture()
	w := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-native-observer", 1), OwnerID: "usage-native-observer", Online: true}
	seedNativeCheckAccount(t, s, w, now, account, session)
	weekly := account.Windows[1]
	const week = 7 * 24 * time.Hour
	imitatedAt := now.Add(20 * time.Minute)
	saveInsightReport(t, s, w, imitatedAt, []ops.UsageSession{session}, account)
	_, _, imitated := readInsightWindow(t, s, w, imitatedAt, account.ID, week)
	if imitated.NativeCheck != nil || imitated.MeasuredAt != now.UnixMilli() {
		t.Fatalf("ordinary report changed check evidence: %+v", imitated)
	}
	checkedAt := now.Add(26 * time.Minute)
	lease := claimNativeCheck(t, s, w, account.ID, checkedAt)
	reply := account
	reply.Windows, reply.ObservedAt = []ops.UsageWindow{weekly}, checkedAt.UnixMilli()
	if err := s.CompleteUsagePoll(t.Context(), lease, &reply, "ready", 0, checkedAt); err != nil {
		t.Fatal(err)
	}
	_, _, checked := readInsightWindow(t, s, w, checkedAt, account.ID, week)
	if checked.NativeCheck == nil || checked.NativeCheck.WorkerID != w.ID || checked.NativeCheck.CheckedAt != checkedAt.UnixMilli() ||
		checked.MeasuredAt != now.UnixMilli() || checked.Reading != "older" || checked.Pace != "stale" {
		t.Fatalf("matching receipt did not stay distinct from the measurement: %+v", checked)
	}
	_, _, missing := readInsightWindow(t, s, w, checkedAt, account.ID, 5*time.Hour)
	if missing.NativeCheck != nil || missing.MeasuredAt != now.UnixMilli() {
		t.Fatalf("an omitted allowance changed: %+v", missing)
	}
	summary, err := s.ReadUsage(t.Context(), []ops.WorkerInfo{w}, w.OwnerID, ops.UsageListArgs{Section: "overview"}, checkedAt)
	if err != nil || summary.Overview == nil || summary.Overview.Budget == nil || summary.Overview.Budget.Rechecked != 1 {
		t.Fatalf("overview did not count the authorized repeated check: %+v, %v", summary.Overview, err)
	}
	for _, group := range summary.Overview.Groups {
		if group.Known != 0 || group.MeanUsedPercent != nil {
			t.Fatalf("the repeated receipt promoted an older allowance into a current mean: %+v", group)
		}
	}

	lineAt := checkedAt.Add(2 * time.Minute)
	line := account
	line.Source, line.SourceSessionID, line.TimeSource = "claude-statusline", session.ID, ""
	line.Windows = []ops.UsageWindow{insightReportWindow("general", 5*time.Hour, time.UnixMilli(*account.Windows[0].ResetsAt), 31)}
	saveInsightReport(t, s, w, lineAt, []ops.UsageSession{session}, line)
	row, _, afterLine := readInsightWindow(t, s, w, lineAt, account.ID, week)
	if row.Collector == nil || row.Collector.Status != "passive" || row.Source != "claude-statusline" ||
		afterLine.NativeCheck == nil || afterLine.NativeCheck.CheckedAt != checkedAt.UnixMilli() ||
		afterLine.MeasuredAt != now.UnixMilli() {
		t.Fatalf("the new short status-line reading hid or changed weekly native evidence: %+v / %+v", row.Collector, afterLine)
	}
	at := checkedAt.Add(6 * time.Minute)
	lease = claimNativeCheck(t, s, w, account.ID, at)
	if err := s.CompleteUsagePoll(t.Context(), lease, nil, "unavailable", 0, at); err != nil {
		t.Fatal(err)
	}
	_, _, failed := readInsightWindow(t, s, w, at, account.ID, week)
	if failed.NativeCheck != nil || failed.MeasuredAt != now.UnixMilli() {
		t.Fatalf("a failed check retained conditional evidence or erased the reading: %+v", failed)
	}
	// A lower native balance in the same interval loses to the stored
	// balance. It cannot supply any historical point for a later rebound.
	at = at.Add(6 * time.Minute)
	lease = claimNativeCheck(t, s, w, account.ID, at)
	reply.Windows[0].UsedPercent, reply.ObservedAt = new(25.0), at.UnixMilli()
	if err := s.CompleteUsagePoll(t.Context(), lease, &reply, "ready", 0, at); err != nil {
		t.Fatal(err)
	}
	_, stored, lower := readInsightWindow(t, s, w, at, account.ID, week)
	if lower.NativeCheck != nil || stored.UsedPercent == nil || *stored.UsedPercent != 45 {
		t.Fatalf("the lower, rejected reply replaced the stored allowance: %+v", lower)
	}
	var points int
	if err := s.db.QueryRowContext(t.Context(), `SELECT count(*) FROM usage_native_checks WHERE account_id=?`, account.ID).Scan(&points); err != nil || points != 0 {
		t.Fatalf("the rejected lower reply seeded private check history: %d / %v", points, err)
	}
}

func TestUsageNativeChecksFollowAuthorizedActiveSource(t *testing.T) {
	s := openTest(t)
	now, account, session := nativeCheckAccountFixture()
	a := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-native-a", 1), OwnerID: "usage-native-a", Online: true}
	b := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-native-b", 2), OwnerID: "usage-native-b", Online: true}
	seedNativeCheckAccount(t, s, a, now, account, session)
	seedNativeCheckAccount(t, s, b, now.Add(time.Minute), account, session)
	checkedAt := now.Add(25 * time.Minute)
	lease := claimNativeCheck(t, s, a, account.ID, checkedAt)
	account.ObservedAt = checkedAt.UnixMilli()
	if err := s.CompleteUsagePoll(t.Context(), lease, &account, "ready", 0, checkedAt); err != nil {
		t.Fatal(err)
	}
	read := func(workers []ops.WorkerInfo, worker string, at time.Time, checked bool) {
		t.Helper()
		got, err := s.ReadUsage(t.Context(), workers, b.OwnerID, ops.UsageListArgs{Section: "accounts", WorkerID: worker}, at)
		if err != nil || len(got.Accounts) != 1 || got.Accounts[0].WorkerID != b.ID {
			t.Fatalf("expected B's newer status-line account: %+v, %v", got.Accounts, err)
		}
		for _, insight := range got.Accounts[0].WindowInsights {
			if (insight.NativeCheck != nil) != checked || checked && insight.NativeCheck.WorkerID != a.ID {
				t.Fatalf("wrong native receipt visibility: %+v", insight.NativeCheck)
			}
		}
	}
	workers := []ops.WorkerInfo{a, b}
	read(workers, "", checkedAt, true)
	read([]ops.WorkerInfo{b}, "", checkedAt, false)
	read(workers, b.ID, checkedAt, false)
	read(workers, "", checkedAt.Add(16*time.Minute), false)
	for _, worker := range []string{b.ID, ""} {
		if _, err := s.SetUsageCollector(t.Context(), workers, ops.UsageCollectorSetArgs{AccountID: account.ID, WorkerID: worker}); err != nil {
			t.Fatal(err)
		}
		read(workers, "", checkedAt, false)
	}
	checkedAt = checkedAt.Add(6 * time.Minute)
	lease = claimNativeCheck(t, s, a, account.ID, checkedAt)
	account.ObservedAt = checkedAt.UnixMilli()
	if err := s.CompleteUsagePoll(t.Context(), lease, &account, "ready", 0, checkedAt); err != nil {
		t.Fatal(err)
	}
	read(workers, "", checkedAt, true)
	if _, err := s.db.ExecContext(t.Context(), `UPDATE workers SET owner_id=? WHERE id=?`, b.OwnerID, a.ID); err != nil {
		t.Fatal(err)
	}
	read(workers, "", checkedAt, false)
	var retained int
	if err := s.db.QueryRowContext(t.Context(), `SELECT count(*) FROM usage_native_checks WHERE worker_id=?`, a.ID).Scan(&retained); err != nil || retained != 0 {
		t.Fatalf("reassigning a Worker retained private native check history: %d / %v", retained, err)
	}
}

func TestUsageNativeChecksRejectInvalidReceipts(t *testing.T) {
	for _, name := range []string{"before lease", "future account", "expired lease", "old window", "future window", "unverified clock", "superseded lease"} {
		t.Run(name, func(t *testing.T) {
			s := openTest(t)
			now, a, session := nativeCheckAccountFixture()
			w := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-invalid-check", 1), OwnerID: "usage-invalid-check", Online: true}
			seedNativeCheckAccount(t, s, w, now, a, session)
			probe := now.Add(25 * time.Minute)
			lease := claimNativeCheck(t, s, w, a.ID, probe)
			at := probe.Add(time.Second)
			a.ObservedAt = at.UnixMilli()
			switch name {
			case "before lease":
				a.ObservedAt = probe.Add(-time.Millisecond).UnixMilli()
			case "future account":
				a.ObservedAt = at.Add(time.Millisecond).UnixMilli()
			case "expired lease":
				at = probe.Add(time.Minute)
			case "old window":
				a.Windows[1].MeasuredAt = a.ObservedAt - 1
			case "future window":
				a.Windows[1].MeasuredAt = a.ObservedAt + 1
			case "unverified clock":
				a.TimeSource = "worker_received"
			case "superseded lease":
				_ = claimNativeCheck(t, s, w, a.ID, probe.Add(6*time.Minute))
			}
			a.Windows = a.Windows[1:]
			err := s.CompleteUsagePoll(t.Context(), lease, &a, "ready", 0, at)
			switch name {
			case "superseded lease":
				if !errors.Is(err, ErrNotFound) {
					t.Fatalf("a superseded lease was accepted: %v", err)
				}
			case "future account":
				if err == nil {
					t.Fatal("a future-dated account was accepted")
				}
			default:
				if err != nil {
					t.Fatalf("existing collector behavior changed: %v", err)
				}
			}
			_, _, in := readInsightWindow(t, s, w, at, a.ID, 7*24*time.Hour)
			if in.NativeCheck != nil {
				t.Fatalf("invalid receipt exposed a check: %+v", in.NativeCheck)
			}
		})
	}
}

func TestUsageCodexInventoryPreservesClaudeChecks(t *testing.T) {
	s := openTest(t)
	now, claude, session := nativeCheckAccountFixture()
	w := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-inventory-observer", 1), OwnerID: "usage-inventory-observer", Online: true}
	seedNativeCheckAccount(t, s, w, now, claude, session)
	checkedAt := now.Add(25 * time.Minute)
	lease := claimNativeCheck(t, s, w, claude.ID, checkedAt)
	claude.ObservedAt = checkedAt.UnixMilli()
	if err := s.CompleteUsagePoll(t.Context(), lease, &claude, "ready", 0, checkedAt); err != nil {
		t.Fatal(err)
	}
	const week = 7 * 24 * time.Hour
	assertClaudeCheck := func(at time.Time, preserved bool) {
		t.Helper()
		row, _, insight := readInsightWindow(t, s, w, at, claude.ID, week)
		if row.Collector == nil || row.Collector.CanStart != preserved || (insight.NativeCheck != nil) != preserved ||
			preserved && insight.NativeCheck.CheckedAt != checkedAt.UnixMilli() || insight.MeasuredAt != now.UnixMilli() {
			t.Fatalf("Claude evidence at %s, expected preserved=%t: %+v / %+v", at, preserved, row.Collector, insight)
		}
	}
	assertClaudeCheck(checkedAt, true)

	codex := ops.UsageAccount{ID: ops.UsageID("fixture codex current"), Provider: "OpenAI", AuthMode: "subscription", Source: "codex-account"}
	oldCodex := codex
	oldCodex.ID = ops.UsageID("fixture codex missing")
	seededAt := checkedAt.Add(time.Second)
	saveInsightReport(t, s, w, seededAt, []ops.UsageSession{session}, codex, oldCodex)
	identity := claude
	identity.Windows, identity.Source, identity.TimeSource = nil, "claude-account", ""
	codexConfigured := ops.UsageHarness{Name: "codex", Status: "installed", AuthMode: "subscription", AccountStatus: "configured", Providers: []string{"OpenAI"}}
	codexSignedOut := ops.UsageHarness{Name: "codex", Status: "installed", AuthMode: "unknown", AccountStatus: "signed_out", Providers: []string{"OpenAI"}}
	claudeConfigured := ops.UsageHarness{Name: "claude", Status: "installed", AuthMode: "subscription", AccountStatus: "configured", Providers: []string{"Anthropic"}}
	claudeSignedOut := ops.UsageHarness{Name: "claude", Status: "installed", AuthMode: "unknown", AccountStatus: "signed_out", Providers: []string{"Anthropic"}}

	refresh := func(at time.Time, complete bool, inventory []ops.UsageHarness, sessions []ops.UsageSession, accounts ...ops.UsageAccount) {
		t.Helper()
		stamp := at.UnixMilli()
		for i := range sessions {
			sessions[i].ObservedAt = stamp
		}
		for i := range accounts {
			accounts[i].ObservedAt = stamp
		}
		report := ops.UsageReport{Version: ops.UsageVersion, Complete: complete, ObservedAt: stamp,
			Inventory: inventory, InventoryAt: &stamp, Sessions: sessions, Accounts: accounts}
		if err := s.SaveUsage(t.Context(), w.ID, w.OwnerID, report, at); err != nil {
			t.Fatal(err)
		}
	}
	assertCodex := func(at time.Time, currentReady bool) {
		t.Helper()
		result, err := s.ReadUsage(t.Context(), []ops.WorkerInfo{w}, w.OwnerID, ops.UsageListArgs{Section: "accounts"}, at)
		if err != nil {
			t.Fatal(err)
		}
		seen := 0
		for _, row := range result.Accounts {
			if row.ID == codex.ID || row.ID == oldCodex.ID {
				seen++
				if row.Collector == nil || row.Collector.CanStart != (row.ID == codex.ID && currentReady) {
					t.Fatalf("Codex inventory did not reconcile poll eligibility: %+v", row)
				}
			}
		}
		if seen != 2 {
			t.Fatalf("lost Codex account metadata: %d rows", seen)
		}
	}
	configured := checkedAt.Add(time.Minute)
	refresh(configured, true, []ops.UsageHarness{claudeConfigured, codexConfigured}, []ops.UsageSession{session}, identity, codex)
	assertClaudeCheck(configured, true)
	assertCodex(configured, true)
	logout := configured.Add(time.Minute)
	refresh(logout, true, []ops.UsageHarness{codexSignedOut}, []ops.UsageSession{session})
	assertClaudeCheck(logout, true)
	assertCodex(logout, false)
	partial := logout.Add(time.Minute)
	refresh(partial, false, []ops.UsageHarness{claudeSignedOut}, nil)
	assertClaudeCheck(partial, true)
	ambientLogout := partial.Add(time.Minute)
	refresh(ambientLogout, true, []ops.UsageHarness{claudeSignedOut}, []ops.UsageSession{session})
	assertClaudeCheck(ambientLogout, true)
	unrelated := session
	unrelated.ID, unrelated.AccountID, unrelated.Name = ops.UsageID("other Claude pane"), ops.UsageID("other Claude subscription"), "other"
	claudeLogout := ambientLogout.Add(time.Minute)
	refresh(claudeLogout, true, []ops.UsageHarness{claudeSignedOut}, []ops.UsageSession{unrelated})
	assertClaudeCheck(claudeLogout, false)
}
