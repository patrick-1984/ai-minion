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
	// A lower native balance in the same interval is a correction by the
	// provider. It replaces the stored one and begins a new history.
	at = at.Add(6 * time.Minute)
	lease = claimNativeCheck(t, s, w, account.ID, at)
	reply.Windows[0].UsedPercent, reply.ObservedAt = new(25.0), at.UnixMilli()
	if err := s.CompleteUsagePoll(t.Context(), lease, &reply, "ready", 0, at); err != nil {
		t.Fatal(err)
	}
	_, stored, lower := readInsightWindow(t, s, w, at, account.ID, week)
	if stored.UsedPercent == nil || *stored.UsedPercent != 25 || lower.MeasuredAt != at.UnixMilli() || lower.Reading != "current" {
		t.Fatalf("the corrected balance is not shown: %+v / %+v", stored, lower)
	}
	var points int
	if err := s.db.QueryRowContext(t.Context(), `SELECT json_array_length(windows,'$[0].points') FROM usage_native_checks WHERE account_id=?`, account.ID).Scan(&points); err != nil || points != 1 {
		t.Fatalf("the corrected balance kept points of the old one: %d / %v", points, err)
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
	for _, name := range []string{"before lease", "future account", "expired lease", "window of an ended cycle", "future window", "unverified clock", "superseded lease"} {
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
				a.ObservedAt = at.Add(2*time.Minute + time.Millisecond).UnixMilli()
			case "expired lease":
				at = probe.Add(time.Minute)
			case "window of an ended cycle":
				a.Windows[1].MeasuredAt = *a.Windows[1].ResetsAt - *a.Windows[1].DurationMS - 1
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
			case "superseded lease", "expired lease":
				if !errors.Is(err, ErrNotFound) {
					t.Fatalf("the %s was accepted: %v", name, err)
				}
			case "future account":
				if err == nil {
					t.Fatal("an account dated beyond any accepted clock difference was accepted")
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

func TestUsageQueuedCheckPreservesRecentEvidence(t *testing.T) {
	s := openTest(t)
	now, account, session := nativeCheckAccountFixture()
	owner := "usage-queued-observer"
	worker := ops.WorkerInfo{ID: monitorWorker(t, s, owner, 1), OwnerID: owner, Online: true}
	workers := []ops.WorkerInfo{worker}
	seedNativeCheckAccount(t, s, worker, now, account, session)
	weekly := account.Windows[1]
	const week = 7 * 24 * time.Hour
	firstAt, measuredAt, checkedAt := now.Add(time.Minute), now.Add(26*time.Minute), now.Add(61*time.Minute)
	for _, sample := range []struct {
		at   time.Time
		used float64
	}{{firstAt, 45}, {measuredAt, 50}, {checkedAt, 50}} {
		lease := claimNativeCheck(t, s, worker, account.ID, sample.at)
		reply := account
		weekly.UsedPercent = new(sample.used)
		reply.Windows, reply.ObservedAt = []ops.UsageWindow{weekly}, sample.at.UnixMilli()
		if err := s.CompleteUsagePoll(t.Context(), lease, &reply, "ready", 0, sample.at); err != nil {
			t.Fatal(err)
		}
	}
	_, _, ready := readInsightWindow(t, s, worker, checkedAt, account.ID, week)
	if ready.NativeCheck == nil || ready.NativeCheck.CheckedAt != checkedAt.UnixMilli() ||
		ready.MeasuredAt != measuredAt.UnixMilli() || len(ready.NativeCheck.Lookbacks) == 0 {
		t.Fatalf("fixture missing a repeated result for an older measurement: %+v", ready)
	}
	prior := ready.NativeCheck.Lookbacks[0]
	if prior.Status != "reported" || prior.Observation == nil || prior.Observation.From != firstAt.UnixMilli() ||
		prior.Observation.To != checkedAt.UnixMilli() || prior.Observation.UsedPoints != 5 {
		t.Fatalf("fixture missing a reported comparison: %+v", prior)
	}
	queued, err := s.SetUsageCollector(t.Context(), workers, ops.UsageCollectorSetArgs{AccountID: account.ID, Start: true, KeepSource: true})
	if err != nil || queued.Status != "waiting" || queued.ActiveWorker != worker.ID || queued.PreferredWorker != "" || queued.NextDue == nil {
		t.Fatalf("same-source Refresh did not queue the automatic collector: %+v, %v", queued, err)
	}
	verify := func(at time.Time, status string, probe int64) {
		t.Helper()
		row, _, in := readInsightWindow(t, s, worker, at, account.ID, week)
		if row.Collector == nil || row.Collector.Status != status ||
			row.Collector.LastProbe == nil || *row.Collector.LastProbe != probe ||
			row.Collector.LastSuccess == nil || *row.Collector.LastSuccess != measuredAt.UnixMilli() {
			t.Fatalf("collector timing changed after %s: %+v", status, row.Collector)
		}
		if in.NativeCheck == nil || in.NativeCheck.WorkerID != worker.ID || in.NativeCheck.CheckedAt != checkedAt.UnixMilli() {
			t.Errorf("%s hid or advanced the still-eligible native check: %+v", status, in.NativeCheck)
			return
		}
		if in.MeasuredAt != measuredAt.UnixMilli() || row.ObservedAt != measuredAt.UnixMilli() || in.Reading != "older" || in.Pace != "stale" ||
			len(in.NativeCheck.Lookbacks) == 0 || in.NativeCheck.Lookbacks[0].Status != prior.Status ||
			in.NativeCheck.Lookbacks[0].Observation == nil || *in.NativeCheck.Lookbacks[0].Observation != *prior.Observation {
			t.Fatalf("%s changed the measurement or previous comparison: %+v", status, in)
		}
		overview, err := s.ReadUsage(t.Context(), workers, owner, ops.UsageListArgs{Section: "overview"}, at)
		if err != nil || overview.Overview == nil || overview.Overview.Budget == nil || overview.Overview.Budget.Rechecked != 1 {
			t.Fatalf("%s omitted the retained check from the overview: %+v, %v", status, overview.Overview, err)
		}
	}
	verify(checkedAt.Add(time.Minute), "waiting", checkedAt.UnixMilli())
	verify(checkedAt.Add(ops.UsageMeterMaxAge), "waiting", checkedAt.UnixMilli())
	_, _, expired := readInsightWindow(t, s, worker, checkedAt.Add(ops.UsageMeterMaxAge+time.Millisecond), account.ID, week)
	if expired.NativeCheck != nil || expired.MeasuredAt != measuredAt.UnixMilli() {
		t.Fatalf("queued Refresh extended the original check validity: %+v", expired)
	}
	probeAt := time.UnixMilli(*queued.NextDue)
	claimNativeCheck(t, s, worker, account.ID, probeAt)
	verify(probeAt.Add(time.Second), "querying", probeAt.UnixMilli())
}

func TestUsageQueuedCheckInvalidation(t *testing.T) {
	for _, invalidation := range []string{
		"failed", "successful omission", "expired lease", "lost lease", "replaced lease", "changed source", "preferred Worker",
		"preferred session", "ownership", "Worker filter", "Worker scope",
	} {
		t.Run(invalidation, func(t *testing.T) {
			s := openTest(t)
			ctx := t.Context()
			now, account, session := nativeCheckAccountFixture()
			aOwner, bOwner := "usage-queued-a", "usage-queued-b"
			a := ops.WorkerInfo{ID: monitorWorker(t, s, aOwner, 1), OwnerID: aOwner, Online: true}
			b := ops.WorkerInfo{ID: monitorWorker(t, s, bOwner, 2), OwnerID: bOwner, Online: true}
			workers := []ops.WorkerInfo{a, b}
			seedNativeCheckAccount(t, s, a, now, account, session)
			seedNativeCheckAccount(t, s, b, now.Add(time.Minute), account, session)
			checkedAt := now.Add(26 * time.Minute)
			initial := claimNativeCheck(t, s, a, account.ID, checkedAt)
			account.ObservedAt = checkedAt.UnixMilli()
			if err := s.CompleteUsagePoll(ctx, initial, &account, "ready", 0, checkedAt); err != nil {
				t.Fatal(err)
			}
			read := func(workers []ops.WorkerInfo, filter string, at time.Time, present bool) {
				t.Helper()
				out, err := s.ReadUsage(ctx, workers, bOwner, ops.UsageListArgs{Section: "accounts", WorkerID: filter}, at)
				if err != nil || len(out.Accounts) != 1 || len(out.Accounts[0].WindowInsights) != len(account.Windows) {
					t.Fatalf("read fixture allowances: %+v, %v", out.Accounts, err)
				}
				for _, in := range out.Accounts[0].WindowInsights {
					if (in.NativeCheck != nil) != present || present && in.NativeCheck.CheckedAt != checkedAt.UnixMilli() {
						t.Fatalf("expected check present=%t at %s: %+v", present, at.Sub(checkedAt), in.NativeCheck)
					}
				}
			}
			read(workers, "", checkedAt, true)
			queued, err := s.SetUsageCollector(ctx, workers, ops.UsageCollectorSetArgs{AccountID: account.ID, Start: true, KeepSource: true})
			if err != nil || queued.Status != "waiting" || queued.NextDue == nil {
				t.Fatalf("queue same-source check: %+v, %v", queued, err)
			}
			probe := time.UnixMilli(*queued.NextDue)
			readAt, filter := checkedAt.Add(time.Minute), ""
			switch invalidation {
			case "failed":
				lease := claimNativeCheck(t, s, a, account.ID, probe)
				readAt = probe.Add(time.Second)
				if err := s.CompleteUsagePoll(ctx, lease, nil, "unavailable", 0, readAt); err != nil {
					t.Fatal(err)
				}
			case "successful omission":
				lease := claimNativeCheck(t, s, a, account.ID, probe)
				readAt = probe.Add(time.Second)
				reply := account
				reply.Windows, reply.ObservedAt = account.Windows[:1], readAt.UnixMilli()
				if err := s.CompleteUsagePoll(ctx, lease, &reply, "ready", 0, readAt); err != nil {
					t.Fatal(err)
				}
				waiting, err := s.SetUsageCollector(ctx, workers, ops.UsageCollectorSetArgs{AccountID: account.ID, Start: true, KeepSource: true})
				if err != nil || waiting.Status != "waiting" {
					t.Fatalf("requeue after partial success: %+v, %v", waiting, err)
				}
				_, _, omitted := readInsightWindow(t, s, a, readAt, account.ID, 7*24*time.Hour)
				_, _, returned := readInsightWindow(t, s, a, readAt, account.ID, 5*time.Hour)
				if omitted.NativeCheck != nil || omitted.MeasuredAt != now.UnixMilli() ||
					returned.NativeCheck == nil || returned.NativeCheck.CheckedAt != readAt.UnixMilli() {
					t.Fatalf("requeue did not distinguish returned and omitted allowances: %+v / %+v", returned, omitted)
				}
				return
			case "expired lease":
				claimNativeCheck(t, s, a, account.ID, probe)
				readAt = probe.Add(time.Minute)
			case "lost lease":
				claimNativeCheck(t, s, a, account.ID, probe)
				if _, err := s.db.ExecContext(ctx, `UPDATE usage_collectors SET lease_id='' WHERE account_id=?`, account.ID); err != nil {
					t.Fatal(err)
				}
				readAt = probe.Add(time.Second)
			case "replaced lease":
				old := claimNativeCheck(t, s, a, account.ID, probe)
				replacementAt := probe.Add(5 * time.Minute)
				claimNativeCheck(t, s, a, account.ID, replacementAt)
				readAt = replacementAt.Add(time.Second)
				account.ObservedAt = readAt.UnixMilli()
				if err := s.CompleteUsagePoll(ctx, old, &account, "ready", 0, readAt); !errors.Is(err, ErrNotFound) {
					t.Fatalf("superseded lease was accepted: %v", err)
				}
			case "changed source":
				claimNativeCheck(t, s, b, account.ID, probe)
				readAt = probe.Add(time.Second)
			case "preferred Worker", "preferred session":
				preference := ops.UsageCollectorSetArgs{AccountID: account.ID, WorkerID: b.ID}
				if invalidation == "preferred session" {
					preference.WorkerID, preference.SessionID = a.ID, ops.UsageID("hub-session", a.ID, session.ID)
				}
				if _, err := s.SetUsageCollector(ctx, workers, preference); err != nil {
					t.Fatal(err)
				}
				read(workers, "", readAt, false)
				if _, err := s.SetUsageCollector(ctx, workers, ops.UsageCollectorSetArgs{AccountID: account.ID, Start: true}); err != nil {
					t.Fatal(err)
				}
			case "ownership":
				if _, err := s.db.ExecContext(ctx, `UPDATE workers SET owner_id=? WHERE id=?`, bOwner, a.ID); err != nil {
					t.Fatal(err)
				}
			case "Worker filter":
				filter = b.ID
			case "Worker scope":
				workers = workers[1:]
			}
			if readAt.Sub(checkedAt) > ops.UsageMeterMaxAge {
				t.Fatal("invalidation test accidentally relied on time expiry")
			}
			read(workers, filter, readAt, false)
		})
	}
}
