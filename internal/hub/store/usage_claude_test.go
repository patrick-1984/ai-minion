package store

import (
	"errors"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func TestClaudeQuotaLeaseAndFreshness(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	f := seedMonitor(t, s, "claude-observer", 1, now)
	// Start at precisely what a discovery-only subscription looks like.
	if _, err := s.db.ExecContext(ctx, "DELETE FROM usage_accounts WHERE worker_id=?", f.workerID); err != nil {
		t.Fatal(err)
	}
	r := f.newer(now.Add(time.Second))
	a := r.Accounts[0]
	a.Windows = nil
	a.Source = "claude-account"
	a.SourceSessionID = ""
	a.Plan = "max"
	a.NativeLabel = "profile@example.invalid"
	a.Label = a.NativeLabel
	a.ObservedAt = r.ObservedAt
	r.Accounts[0] = a
	save := func(v ops.UsageReport) {
		t.Helper()
		if err := s.SaveUsage(ctx, f.workerID, f.owner, v, time.UnixMilli(v.ObservedAt)); err != nil {
			t.Fatal(err)
		}
	}
	save(r)
	workers := []ops.WorkerInfo{{ID: f.workerID, OwnerID: f.owner, Online: true}}
	read := func(at time.Time) ops.UsageAccountRow {
		t.Helper()
		out, err := s.ReadUsage(ctx, workers, f.owner, ops.UsageListArgs{Section: "accounts"}, at)
		if err != nil || len(out.Accounts) != 1 || out.Accounts[0].Collector == nil {
			t.Fatalf("missing account: %v", err)
		}
		return out.Accounts[0]
	}
	initial := read(now.Add(time.Second))
	if initial.Source != "native-account" || !initial.Collector.CanStart || len(initial.Windows) > 0 {
		t.Fatal("identity became a quota or lost capability")
	}
	if j, err := s.ClaimUsagePollFor(ctx, f.workerID, f.owner, now, false); err != nil || j.ID != "" {
		t.Fatal("sent a Claude request down a legacy link")
	}
	claim := func(at time.Time) UsageLease {
		t.Helper()
		j, err := s.ClaimUsagePollFor(ctx, f.workerID, f.owner, at, true)
		if err != nil || j.ID == "" || j.Provider != "Anthropic" || j.AccountID != a.ID {
			t.Fatalf("expected Claude lease, got %+v, %v", j, err)
		}
		return j
	}
	at := now.Add(2 * time.Second)
	j := claim(at)
	if dup, err := s.ClaimUsagePollFor(ctx, f.workerID, f.owner, at, true); err != nil || dup.ID != "" {
		t.Fatal("duplicate account request")
	}
	wrong := a
	wrong.Provider = "OpenAI"
	if !errors.Is(s.CompleteUsagePoll(ctx, j, &wrong, "ready", 0, at), ErrNotFound) {
		t.Fatal("accepted another provider")
	}
	markMonitor(t, s, f, at)
	q := a
	q.ObservedAt = at.UnixMilli()
	q.Source = "claude-usage"
	week := (7 * 24 * time.Hour).Milliseconds()
	reset := now.Add(3 * 24 * time.Hour).UnixMilli()
	five := (5 * time.Hour).Milliseconds()
	q.Windows = []ops.UsageWindow{
		{Scope: "general", Period: "rolling", DurationMS: &five, UsedPercent: new(0.0)},
		{Scope: "general", Period: "rolling", DurationMS: &week, UsedPercent: new(100.0), ResetsAt: &reset},
	}
	if err := s.CompleteUsagePoll(ctx, j, &q, "ready", 0, at); err != nil {
		t.Fatal(err)
	}
	got := read(at)
	if got.Source != "claude-usage" || len(got.Windows) != 2 || *got.Windows[0].UsedPercent != 0 || *got.Windows[1].UsedPercent != 100 ||
		got.NativeLabel != a.NativeLabel || got.Collector.Status != "ready" || got.Collector.LastProbe == nil || *got.Collector.LastProbe != at.UnixMilli() {
		t.Fatal("actual usage or provenance was lost")
	}
	if m := getMonitor(t, s, f); m.LastEvidence != at.UnixMilli() {
		t.Fatal("native result not visible in same-account monitoring")
	}
	later := at.Add(6 * time.Minute)
	j = claim(later)
	q.ObservedAt = later.UnixMilli()
	if err := s.CompleteUsagePoll(ctx, j, &q, "ready", 0, later); err != nil {
		t.Fatal(err)
	}
	got = read(later)
	if got.ObservedAt != at.UnixMilli() || *got.Collector.LastProbe != later.UnixMilli() || *got.Collector.LastSuccess != at.UnixMilli() {
		t.Fatal("a repeated cached response advanced the quota timestamp")
	}
	// The monitor tells when that answer came apart from what it measured, and
	// neither a query that has no answer yet nor an empty one counts.
	checked := func(state string) {
		t.Helper()
		if m := getMonitor(t, s, f); m.LastEvidence != at.UnixMilli() || m.LimitsMeasured != at.UnixMilli() || m.LimitsChecked != at.Add(6*time.Minute).UnixMilli() {
			t.Fatalf("%s: measured %d, %d, checked %d", state, m.LastEvidence, m.LimitsMeasured, m.LimitsChecked)
		}
	}
	checked("repeated answer")
	later = later.Add(6 * time.Minute)
	j = claim(later)
	checked("querying")
	// Another person's Worker can have given that answer.
	if err := s.InsertWorker(ctx, nil, worker("foreign", 9, "someone", "foreign")); err != nil {
		t.Fatal(err)
	}
	for by, want := range map[string]int64{"foreign": 0, f.workerID: at.Add(6 * time.Minute).UnixMilli()} {
		if _, err := s.db.ExecContext(ctx, `UPDATE usage_collectors SET answered_by=?`, by); err != nil {
			t.Fatal(err)
		}
		if m := getMonitor(t, s, f); m.LimitsChecked != want || (m.LimitsMeasured != 0) != (want != 0) {
			t.Fatalf("answer of %s shown at %d (measured %d), want %d", by, m.LimitsChecked, m.LimitsMeasured, want)
		}
		if by != f.workerID {
			if _, err := s.db.ExecContext(ctx, `UPDATE usage_collectors SET answered_by=?`, f.workerID); err != nil {
				t.Fatal(err)
			}
		}
	}
	q.ObservedAt = later.UnixMilli()
	q.Windows = nil
	if err := s.CompleteUsagePoll(ctx, j, &q, "ready", 0, later); err != nil {
		t.Fatal(err)
	}
	got = read(later)
	if got.Collector.Status != "unavailable" || got.ObservedAt != at.UnixMilli() || len(got.Windows) != 2 {
		t.Fatal("empty result hid last known data")
	}
	// An unrelated login redraw cannot make quota evidence newer.
	r.ObservedAt = later.Add(time.Second).UnixMilli()
	r.Accounts[0].ObservedAt = r.ObservedAt
	r.Sessions[0].ObservedAt = r.ObservedAt
	save(r)
	got = read(later.Add(time.Second))
	if got.Source != "claude-usage" || got.ObservedAt != at.UnixMilli() {
		t.Fatal("login displaced the measurement")
	}
	if _, err := s.SetUsageCollector(ctx, workers, ops.UsageCollectorSetArgs{AccountID: a.ID, WorkerID: f.workerID, SessionID: f.args().SessionID}); err != nil {
		t.Fatal(err)
	}
	if j, err := s.ClaimUsagePollFor(ctx, f.workerID, f.owner, later.Add(time.Hour), true); err != nil || j.ID != "" {
		t.Fatal("overrode a passive selection")
	}
}

func TestClaudeQuotaOlderReadingOutranksDiscoveryOnly(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	workers, r, _ := usageFixture(t, s, 1)
	a := r.Accounts[0]
	a.Source = "native-account"
	a.Provider = "Anthropic"
	a.AuthMode = "subscription"
	a.Windows = nil
	a.ObservedAt = now.UnixMilli()
	r.Accounts = []ops.UsageAccount{a}
	r.ObservedAt = a.ObservedAt
	if err := s.SaveUsage(ctx, workers[0].ID, workers[0].OwnerID, r, now); err != nil {
		t.Fatal(err)
	}
	a.Source = "claude-statusline"
	a.ObservedAt = now.Add(-time.Minute).UnixMilli()
	a.Windows = []ops.UsageWindow{{Scope: "general", Period: "rolling", DurationMS: new((5 * time.Hour).Milliseconds()), UsedPercent: new(80.0)}}
	r.ObservedAt = now.Add(time.Second).UnixMilli()
	r.Accounts[0] = a
	if err := s.SaveUsage(ctx, workers[0].ID, workers[0].OwnerID, r, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	out, err := s.ReadUsage(ctx, workers, workers[0].OwnerID, ops.UsageListArgs{Section: "accounts"}, now.Add(time.Second))
	if err != nil || len(out.Accounts) != 1 || len(out.Accounts[0].Windows) != 1 || out.Accounts[0].ObservedAt != a.ObservedAt {
		t.Fatalf("first valid sample lost behind a login: %v", err)
	}
}

func TestClaudePartialQuotaPreservesIndependentAges(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	workers, _, at := usageFixture(t, s, 0)
	worker := workers[0]
	id := ops.UsageID("partial")
	five := limitWindow(5*time.Hour, 27, at.Add(3*time.Hour))
	weekly := limitWindow(7*24*time.Hour, 35, at.Add(6*24*time.Hour))
	save := func(when time.Time, source string, windows ...ops.UsageWindow) {
		t.Helper()
		a := ops.UsageAccount{Provider: "Anthropic", ID: id, Source: source, AuthMode: "subscription", Plan: "max", ObservedAt: when.UnixMilli(), Windows: windows}
		if err := s.SaveUsage(ctx, worker.ID, worker.OwnerID, ops.UsageReport{Version: 1, ObservedAt: when.UnixMilli(), Accounts: []ops.UsageAccount{a}}, when); err != nil {
			t.Fatal(err)
		}
	}
	save(at, "claude-statusline", five, weekly)
	save(at.Add(6*time.Minute), "claude-usage", weekly)
	save(at.Add(12*time.Minute), "claude-usage", weekly)
	read := func(section string, now time.Time) ops.UsageListResult {
		t.Helper()
		out, err := s.ReadUsage(ctx, workers, worker.OwnerID, ops.UsageListArgs{Section: section}, now)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	later := at.Add(20 * time.Minute)
	if a := read("accounts", later).Accounts[0]; a.ObservedAt != at.UnixMilli() || len(a.Windows) != 2 {
		t.Fatal("cached weekly-only replies refreshed the combined sample")
	}
	weekly.UsedPercent = new(54.0)
	save(later, "claude-usage", weekly)
	a := read("accounts", later).Accounts[0]
	if len(a.Windows) != 2 || a.Windows[0].MeasuredAt != at.UnixMilli() || a.Windows[1].MeasuredAt != later.UnixMilli() {
		t.Fatal("changed weekly sample refreshed an older five-hour window")
	}
	view := read("overview", later).Overview
	for _, g := range view.Groups {
		if *g.DurationMS == (5*time.Hour).Milliseconds() && (g.Known != 0 || g.Stale != 1 || g.MeanUsedPercent != nil) {
			t.Fatalf("incorrect aggregate: %+v", g)
		}
		if *g.DurationMS == (7*24*time.Hour).Milliseconds() && (g.Known != 1 || g.MeanUsedPercent == nil || *g.MeanUsedPercent != 54) {
			t.Fatal("weekly change did not reach aggregate")
		}
	}

	// After the known reset a native 0% with no next reset is data.
	// An expired inferred zero must not mask this genuine observation.
	afterReset := at.Add(3*time.Hour + time.Minute)
	idle := five
	idle.UsedPercent, idle.ResetsAt = new(0.0), nil
	save(afterReset, "claude-usage", idle)
	current := read("accounts", afterReset).Accounts[0]
	if len(current.Windows) != 2 || current.Windows[0].ResetsAt != nil || current.Windows[0].MeasuredAt != afterReset.UnixMilli() ||
		current.Windows[0].UsedPercent == nil || *current.Windows[0].UsedPercent != 0 {
		t.Fatal("a completed window hid a genuine reading after reset")
	}
	idle.UsedPercent = new(100.0)
	save(afterReset.Add(time.Minute), "claude-usage", idle)
	next := afterReset.Add(6 * time.Hour)
	idle.UsedPercent = new(0.0)
	save(next, "claude-usage", idle)
	current = read("accounts", next).Accounts[0]
	if len(current.Windows) != 2 || current.Windows[0].MeasuredAt != next.UnixMilli() || *current.Windows[0].UsedPercent != 0 {
		t.Fatal("an exhausted window without a reset survived its full duration")
	}
}

func TestClaudeUltraRecoveryAfterIdentityRejection(t *testing.T) {
	for _, order := range []string{"hub first", "worker first"} {
		t.Run(order, func(t *testing.T) {
			s := openTest(t)
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Millisecond)
			f := seedMonitor(t, s, "observer", 1, now)
			if order == "worker first" {
				// This installation has only seen login discovery so far.
				if _, err := s.db.ExecContext(ctx, "DELETE FROM usage_accounts WHERE worker_id=?", f.workerID); err != nil {
					t.Fatal(err)
				}
			}
			at := now.Add(2 * time.Second)
			saveClaudeDiscovery(t, s, f, now.Add(time.Second), nil)
			j, err := s.ClaimUsagePollFor(ctx, f.workerID, f.owner, at, true)
			if err != nil || j.ID == "" {
				t.Fatalf("initial lease: %+v, %v", j, err)
			}
			if err := s.CompleteUsagePoll(ctx, j, nil, "account_changed", 0, at); err != nil {
				t.Fatal(err)
			}
			if order == "worker first" {
				// An old Hub already persisted the new Worker's Ultra plan.
				if _, err := s.db.ExecContext(ctx, "UPDATE usage_accounts SET body=json_set(body,'$.plan','ultra'),can_poll=1 WHERE worker_id=?", f.workerID); err != nil {
					t.Fatal(err)
				}
			}
			// A reconnect can report both the new session and its profile in
			// one transaction. Give it a new session ID to exercise admission.
			f.report.Sessions[0].ID = ops.UsageID("new session")
			saveUltra := func(when time.Time) {
				saveClaudeDiscovery(t, s, f, when, func(r *ops.UsageReport) { r.Accounts[0].Plan = "ultra" })
			}
			saveUltra(at.Add(time.Minute))
			workers := []ops.WorkerInfo{{ID: f.workerID, OwnerID: f.owner, Online: true}}
			out, err := s.ReadUsage(ctx, workers, f.owner, ops.UsageListArgs{Section: "accounts"}, at.Add(time.Minute))
			if err != nil || len(out.Accounts) != 1 {
				t.Fatalf("read account: %v", err)
			}
			row := out.Accounts[0]
			if row.Collector == nil || row.Collector.Status != "account_changed" || row.Collector.LastProbe == nil || *row.Collector.LastProbe != at.UnixMilli() {
				t.Fatal("discovery advanced or erased the last probe")
			}
			if order == "hub first" {
				if row.Source != "claude-statusline" || row.ObservedAt != f.report.Accounts[0].ObservedAt || len(row.Windows) != 1 || *row.Windows[0].UsedPercent != 20 {
					t.Fatal("discovery overwrote a real measurement")
				}
			} else if row.Source != "native-account" || row.Plan != "ultra" || len(row.Windows) != 0 || row.Collector.LastSuccess != nil {
				t.Fatal("discovery fabricated a quota measurement")
			}
			due := at.Add(5 * time.Minute)
			try := func(when time.Time, owner string, capable, want bool) UsageLease {
				t.Helper()
				lease, err := s.ClaimUsagePollFor(ctx, f.workerID, owner, when, capable)
				if err != nil || (lease.ID != "") != want || want && (lease.AccountID != f.session.AccountID || lease.Provider != "Anthropic") {
					t.Fatalf("claim at %v, capable=%t: got %+v, %v; want lease=%t", when.Sub(at), capable, lease, err, want)
				}
				return lease
			}
			try(due.Add(-time.Millisecond), f.owner, true, false)
			try(due, "another-owner", true, false)
			try(due, f.owner, false, false)
			j = try(due, f.owner, true, true)
			try(due, f.owner, true, false)
			if err := s.CompleteUsagePoll(ctx, j, nil, "account_changed", 0, due); err != nil {
				t.Fatal(err)
			}
			saveUltra(due.Add(time.Minute))
			try(due.Add(5*time.Minute), f.owner, true, false)
			try(due.Add(21*time.Minute), f.owner, true, true)
		})
	}
}

func saveClaudeDiscovery(t *testing.T, s *Store, f monitorFixture, at time.Time, edit func(*ops.UsageReport)) {
	t.Helper()
	r := f.newer(at)
	r.InventoryAt = &r.ObservedAt
	r.Inventory = []ops.UsageHarness{{Name: "claude", Status: "installed"}}
	a := &r.Accounts[0]
	a.Source, a.SourceSessionID, a.Plan = "claude-account", "", "max"
	a.NativeLabel = "profile@example.invalid"
	a.Label = a.NativeLabel
	a.Windows, a.ObservedAt = nil, r.ObservedAt
	if edit != nil {
		edit(&r)
	}
	if err := s.SaveUsage(t.Context(), f.workerID, f.owner, r, at); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeUltraRecoveryBoundaries(t *testing.T) {
	for _, scenario := range []string{
		"unavailable", "rate_limited", "unsupported", "older Worker", "downgraded Worker", "ambient account",
		"missing native identity", "new account", "different session login", "ended session", "custom session",
		"passive preference", "preferred other Worker", "other Worker", "stale proof", "expired proof", "withdrawn from inventory",
	} {
		t.Run(scenario, func(t *testing.T) {
			s := openTest(t)
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Millisecond)
			f := seedMonitor(t, s, "observer", 1, now)
			var other monitorFixture
			if scenario == "other Worker" || scenario == "preferred other Worker" {
				other = seedMonitor(t, s, "second-owner", 2, now)
				saveClaudeDiscovery(t, s, other, now.Add(time.Second), nil)
			}
			saveClaudeDiscovery(t, s, f, now.Add(time.Second), nil)
			at := now.Add(2 * time.Second)
			j, err := s.ClaimUsagePollFor(ctx, f.workerID, f.owner, at, true)
			if err != nil || j.ID == "" {
				t.Fatalf("initial lease: %+v, %v", j, err)
			}
			status := "account_changed"
			switch scenario {
			case "unavailable", "unsupported", "rate_limited":
				status = scenario
			}
			if err := s.CompleteUsagePoll(ctx, j, nil, status, time.Hour, at); err != nil {
				t.Fatal(err)
			}
			workers := []ops.WorkerInfo{{ID: f.workerID, OwnerID: f.owner, Online: true}}
			switch scenario {
			case "other Worker":
				// A second enrollment seeing exactly the same account has its
				// own profile and must observe the original shared cooldown.
				saveClaudeDiscovery(t, s, f, at.Add(time.Minute), func(r *ops.UsageReport) { r.Accounts[0].Plan = "ultra" })
				f = other
			case "preferred other Worker", "passive preference":
				preference := ops.UsageCollectorSetArgs{AccountID: j.AccountID, WorkerID: f.workerID, SessionID: f.args().SessionID}
				if other.workerID != "" {
					workers = append(workers, ops.WorkerInfo{ID: other.workerID, OwnerID: other.owner, Online: true})
					preference.WorkerID, preference.SessionID = other.workerID, ""
				}
				if _, err := s.SetUsageCollector(ctx, workers, preference); err != nil {
					t.Fatal(err)
				}
			}
			saveClaudeDiscovery(t, s, f, at.Add(time.Minute), func(r *ops.UsageReport) {
				a := &r.Accounts[0]
				a.Plan = "ultra"
				switch scenario {
				case "older Worker":
					a.Plan = "max"
				case "ambient account":
					a.Source = "native-account"
				case "missing native identity":
					a.NativeLabel = ""
				case "new account":
					a.ID = ops.UsageID("new account")
				case "different session login":
					r.Sessions[0].AccountID = ops.UsageID("another login")
				case "ended session":
					r.Sessions = nil
				case "custom session":
					r.Sessions[0].CustomEndpoint = true
				case "stale proof":
					a.ObservedAt = at.Add(-time.Minute).UnixMilli()
				}
			})
			if scenario == "downgraded Worker" {
				saveClaudeDiscovery(t, s, f, at.Add(2*time.Minute), nil)
			}
			if scenario == "withdrawn from inventory" {
				saveClaudeDiscovery(t, s, f, at.Add(2*time.Minute), func(r *ops.UsageReport) { r.Accounts = nil })
			}
			checkAt := at.Add(5 * time.Minute)
			if scenario == "expired proof" {
				checkAt = at.Add(ops.UsageMeterMaxAge + 2*time.Minute)
			}
			got, err := s.ClaimUsagePollFor(ctx, f.workerID, f.owner, checkAt, true)
			if err != nil || got.ID != "" {
				t.Fatalf("accelerated ineligible lease: %+v, %v", got, err)
			}
			if scenario == "passive preference" || scenario == "preferred other Worker" {
				view, err := s.ReadUsage(ctx, workers, f.owner, ops.UsageListArgs{Section: "accounts"}, checkAt)
				if err != nil || len(view.Accounts) != 1 || view.Accounts[0].Collector == nil {
					t.Fatalf("read preferred source: %v", err)
				}
				c := view.Accounts[0].Collector
				if scenario == "passive preference" && (c.PreferredWorker != f.workerID || c.PreferredSession != f.args().SessionID) ||
					scenario == "preferred other Worker" && (c.PreferredWorker != other.workerID || c.PreferredSession != "") {
					t.Fatal("Ultra discovery replaced the selected source")
				}
			}
		})
	}
}

// A successful chat or profile scan is not a quota. Once a temporary failure
// clears, the next native check can recover without a session prompt.
func TestClaudeTemporaryFailureRecovery(t *testing.T) {
	for _, tc := range []struct {
		status           string
		cooldown         time.Duration
		recover, refresh bool
	}{
		{"unavailable", 0, true, false}, {"unavailable", 0, true, true},
		{"rate_limited", time.Hour, false, true}, {"unavailable", time.Hour, false, true},
		{"unsupported", 0, false, true},
	} {
		name := tc.status + tc.cooldown.String()
		if tc.refresh {
			name += "_refreshed"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			s := openTest(t)
			start := time.Now().Add(-30 * time.Minute).Truncate(time.Millisecond)
			f := seedMonitor(t, s, "reader", 1, start)
			workers := []ops.WorkerInfo{{ID: f.workerID, OwnerID: f.owner, Online: true}}
			save := func(at time.Time) {
				saveClaudeDiscovery(t, s, f, at, func(r *ops.UsageReport) { r.Accounts[0].Plan = "ultra" })
			}
			save(start.Add(time.Second))
			claim := func(at time.Time, want bool) UsageLease {
				t.Helper()
				l, err := s.ClaimUsagePollFor(ctx, f.workerID, f.owner, at, true)
				if err != nil || (l.ID != "") != want {
					t.Fatalf("lease after %v: got=%v want=%v err=%v", at.Sub(start), l.ID != "", want, err)
				}
				return l
			}
			at := start.Add(2 * time.Second)
			l := claim(at, true)
			if _, err := s.db.ExecContext(ctx, "UPDATE usage_collectors SET failures=7 WHERE account_id=?", l.AccountID); err != nil {
				t.Fatal(err)
			}
			if err := s.CompleteUsagePoll(ctx, l, nil, tc.status, tc.cooldown, at); err != nil {
				t.Fatal(err)
			}
			// A rediscovered profile also heals the old delay. Exercise the
			// normal scheduler without inventory or a manual request as well.
			if tc.refresh {
				save(at.Add(time.Minute))
				if _, err := s.SetUsageCollector(ctx, workers, ops.UsageCollectorSetArgs{AccountID: l.AccountID, KeepSource: true, Start: true}); err != nil {
					t.Fatal(err)
				}
			}
			claim(at.Add(5*time.Minute-time.Millisecond), false)
			retry := claim(at.Add(6*time.Minute), tc.recover)
			if !tc.recover {
				return
			}
			claim(at.Add(6*time.Minute), false)
			q := f.report.Accounts[0]
			q.Source, q.SourceSessionID, q.Plan = "claude-usage", "", "ultra"
			q.ObservedAt = at.Add(6 * time.Minute).UnixMilli()
			q.Windows = []ops.UsageWindow{{Scope: "general", Period: "rolling", UsedPercent: new(7.0), DurationMS: new((7 * 24 * time.Hour).Milliseconds())}}
			if err := s.CompleteUsagePoll(ctx, retry, &q, "ready", 0, time.UnixMilli(q.ObservedAt)); err != nil {
				t.Fatal(err)
			}
			out, err := s.ReadUsage(ctx, workers, f.owner, ops.UsageListArgs{Section: "accounts"}, time.UnixMilli(q.ObservedAt))
			if err != nil || len(out.Accounts) != 1 || out.Accounts[0].Collector == nil || out.Accounts[0].Collector.Status != "ready" || out.Accounts[0].Source != "claude-usage" {
				t.Fatalf("missing verified retry: %+v %v", out.Accounts, err)
			}
		})
	}
}

func TestClaudeLegacyUnavailableCollectorRecoversOnCurrentInventory(t *testing.T) {
	for _, name := range []string{"same profile", "passive session", "no session", "custom endpoint", "old evidence", "cached label", "provider hold", "different profile"} {
		t.Run(name, func(t *testing.T) {
			s := openTest(t)
			ctx := t.Context()
			start := time.Now().Truncate(time.Millisecond)
			f := seedMonitor(t, s, "observer", 1, start)
			saveClaudeDiscovery(t, s, f, start.Add(time.Second), nil)
			at := start.Add(2 * time.Second)
			j, err := s.ClaimUsagePollFor(ctx, f.workerID, f.owner, at, true)
			if err != nil || j.ID == "" {
				t.Fatal("missing initial poll")
			}
			status := "unavailable"
			if name == "provider hold" {
				status = "rate_limited"
			}
			if _, err := s.db.ExecContext(ctx, "UPDATE usage_collectors SET status=?,lease_id='',lease_until=0,next_due=?,failures=8 WHERE account_id=?", status, at.Add(6*time.Hour).UnixMilli(), j.AccountID); err != nil {
				t.Fatal(err)
			}
			workers := []ops.WorkerInfo{{ID: f.workerID, OwnerID: f.owner, Online: true}}
			if name == "passive session" {
				if _, err := s.SetUsageCollector(ctx, workers, ops.UsageCollectorSetArgs{AccountID: j.AccountID, WorkerID: f.workerID, SessionID: f.args().SessionID}); err != nil {
					t.Fatal(err)
				}
			}
			saveClaudeDiscovery(t, s, f, at.Add(time.Minute), func(r *ops.UsageReport) {
				switch name {
				case "custom endpoint":
					r.Sessions[0].CustomEndpoint = true
				case "cached label":
					r.Accounts[0].NativeLabel = ""
				case "old evidence":
					r.Accounts[0].ObservedAt = at.Add(-time.Millisecond).UnixMilli()
				case "different profile":
					r.Sessions[0].AccountID = ops.UsageID("other")
				case "no session":
					r.Sessions = nil
				}
			})
			if got, err := s.ClaimUsagePollFor(ctx, f.workerID, f.owner, at.Add(5*time.Minute-time.Millisecond), true); err != nil || got.ID != "" {
				t.Fatal("shortened five minute minimum")
			}
			got, err := s.ClaimUsagePollFor(ctx, f.workerID, f.owner, at.Add(6*time.Minute), true)
			if err != nil || (got.ID != "") != (name == "same profile") {
				t.Fatalf("wrong recovery decision: granted=%v err=%v", got.ID != "", err)
			}
		})
	}
}

// The amount a session displayed before the provider corrected it stayed on
// the Hub until the weekly reset: 31% used was shown as 69% available while
// the account itself said 21% used.
func TestClaudeCorrectedBalanceReplacesTheOldOne(t *testing.T) {
	for _, dated := range []bool{false, true} {
		t.Run(map[bool]string{false: "Worker without provider dates", true: "provider dates"}[dated], func(t *testing.T) {
			s := openTest(t)
			ctx := t.Context()
			now, a, session := nativeCheckAccountFixture()
			w := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-corrected", 1), OwnerID: "usage-corrected", Online: true}
			peer := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-corrected-peer", 2), OwnerID: "usage-corrected-peer", Online: true}
			const week = 7 * 24 * time.Hour
			reset := time.UnixMilli(*a.Windows[1].ResetsAt)
			a.Windows = []ops.UsageWindow{limitWindow(week, 31, reset)}
			seedNativeCheckAccount(t, s, w, now, a, session)
			// The same old amount, displayed by an idle session elsewhere.
			seedNativeCheckAccount(t, s, peer, now.Add(24*time.Minute), a, session)
			poll := func(at time.Time, used float64) {
				t.Helper()
				lease := claimNativeCheck(t, s, w, a.ID, at)
				reply := a
				reply.Windows, reply.ObservedAt = []ops.UsageWindow{limitWindow(week, used, reset)}, at.UnixMilli()
				if dated {
					reply.Windows[0].MeasuredAt = at.Add(-2 * time.Second).UnixMilli()
				}
				if err := s.CompleteUsagePoll(t.Context(), lease, &reply, "ready", 0, at); err != nil {
					t.Fatal(err)
				}
			}
			check := func(at time.Time, used float64, measured time.Time) {
				t.Helper()
				if dated {
					measured = measured.Add(-2 * time.Second)
				}
				workers := []ops.WorkerInfo{w, peer}
				got, err := s.ReadUsage(ctx, workers, w.OwnerID, ops.UsageListArgs{Section: "accounts"}, at)
				if err != nil || len(got.Accounts) != 1 || len(got.Accounts[0].Windows) != 1 {
					t.Fatalf("%+v, %v", got.Accounts, err)
				}
				row := got.Accounts[0]
				if v := *row.Windows[0].UsedPercent; v != used || row.WindowInsights[0].MeasuredAt != measured.UnixMilli() {
					t.Fatalf("shown %v%% used of %d, want %v%% of %d", v, row.WindowInsights[0].MeasuredAt, used, measured.UnixMilli())
				}
				view, err := s.ReadUsage(ctx, workers, w.OwnerID, ops.UsageListArgs{Section: "overview"}, at)
				if err != nil || len(view.Overview.Groups) != 1 || view.Overview.Groups[0].MeanUsedPercent == nil || *view.Overview.Groups[0].MeanUsedPercent != used {
					t.Fatalf("overview: %+v, %v", view.Overview, err)
				}
				pairs := []usageSourcePair{{a.ID, w.ID}, {a.ID, peer.ID}}
				back, err := readUsageAccounts(ctx, s.db, pairs)
				if err != nil || len(back) != 1 || *back[0].Windows[0].UsedPercent != used {
					t.Fatalf("readback: %+v, %v", back, err)
				}
			}
			at := now.Add(26 * time.Minute)
			poll(at, 21)
			check(at, 21, at)
			// The idle sessions go on displaying the old amount.
			line := a
			line.Source, line.SourceSessionID, line.TimeSource = "claude-statusline", session.ID, ""
			saveInsightReport(t, s, w, at.Add(time.Minute), []ops.UsageSession{session}, line)
			saveInsightReport(t, s, peer, at.Add(2*time.Minute), []ops.UsageSession{session}, line)
			check(at.Add(2*time.Minute), 21, at)
			// An unchanged amount is a new measurement once the provider dates it.
			again := at.Add(6 * time.Minute)
			poll(again, 21)
			if dated {
				check(again, 21, again)
			} else {
				check(again, 21, at)
			}
			last := again.Add(6 * time.Minute)
			poll(last, 23)
			check(last, 23, last)
		})
	}
}

// A session that was chosen as the only source and has ended reports nothing
// any more. It must not keep the account from its native reader for good.
func TestClaudeEndedSourceSessionReturnsToTheNativeReader(t *testing.T) {
	s := openTest(t)
	now, a, session := nativeCheckAccountFixture()
	w := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-ended-source", 1), OwnerID: "usage-ended-source", Online: true}
	live := session
	live.ID, live.Name = ops.UsageID("another live session"), "another"
	seedNativeCheckAccount(t, s, w, now, a, session)
	saveInsightReport(t, s, w, now.Add(time.Second), []ops.UsageSession{session, live})
	var stored string
	if err := s.db.QueryRowContext(t.Context(), `SELECT id FROM usage_sessions WHERE worker_id=? AND json_extract(body,'$.name')=?`, w.ID, session.Name).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetUsageCollector(t.Context(), []ops.WorkerInfo{w}, ops.UsageCollectorSetArgs{AccountID: a.ID, WorkerID: w.ID, SessionID: stored}); err != nil {
		t.Fatal(err)
	}
	ended := now.Add(time.Hour)
	claim := func(at time.Time) string {
		t.Helper()
		lease, err := s.ClaimUsagePollFor(t.Context(), w.ID, w.OwnerID, at, true)
		if err != nil {
			t.Fatal(err)
		}
		return lease.ID
	}
	if claim(ended) != "" {
		t.Fatal("a live chosen session lost its account")
	}
	if _, err := s.db.ExecContext(t.Context(), `UPDATE usage_sessions SET ended_at=? WHERE id=?`, ended.UnixMilli(), stored); err != nil {
		t.Fatal(err)
	}
	if claim(ended.Add(time.Minute)) != "" {
		t.Fatal("a short gap already gave the choice up")
	}
	if claim(ended.Add(16*time.Minute)) == "" {
		t.Fatal("the account still waits for a session that has ended")
	}
}

// The choice of a session as the only source names its Worker as well. When
// the session has ended, that Worker may have no session or login left to read
// the account with: any other Worker that has the account takes over.
func TestClaudeEndedSourceSessionFreesTheOtherWorkers(t *testing.T) {
	for _, signedOut := range []bool{false, true} {
		s := openTest(t)
		now, a, session := nativeCheckAccountFixture()
		w := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-ended-pin", 1), OwnerID: "usage-ended-pin", Online: true}
		peer := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-ended-peer", 2), OwnerID: "usage-ended-peer", Online: true}
		seedNativeCheckAccount(t, s, w, now, a, session)
		seedNativeCheckAccount(t, s, peer, now, a, session)
		if _, err := s.SetUsageCollector(t.Context(), []ops.WorkerInfo{w, peer}, ops.UsageCollectorSetArgs{AccountID: a.ID, WorkerID: w.ID, SessionID: ops.UsageID("hub-session", w.ID, session.ID)}); err != nil {
			t.Fatal(err)
		}
		ended := now.Add(time.Minute)
		report := ops.UsageReport{Version: ops.UsageVersion, Complete: true, ObservedAt: ended.UnixMilli()}
		if signedOut {
			report.Inventory = []ops.UsageHarness{{Name: "claude", Status: "installed", AccountStatus: "signed_out"}}
		}
		if err := s.SaveUsage(t.Context(), w.ID, w.OwnerID, report, ended); err != nil {
			t.Fatal(err)
		}
		at := ended.Add(16 * time.Minute)
		if lease, err := s.ClaimUsagePollFor(t.Context(), w.ID, w.OwnerID, at, true); err != nil || lease.ID != "" {
			t.Fatalf("a Worker without a session of the account reads it: %+v, %v", lease, err)
		}
		if lease := claimNativeCheck(t, s, peer, a.ID, at); lease.WorkerID != peer.ID {
			t.Fatalf("lease %+v", lease)
		}
	}
}

// The same when the chosen session signs in to another account: it reports the
// first one no more. A passing change, or one the account still has readings
// from, keeps the choice.
func TestClaudeSourceSessionWithAnotherAccountIsGivenUp(t *testing.T) {
	for _, name := range []string{"another account", "only a shell", "stopped"} {
		t.Run(name, func(t *testing.T) { testClaudeSourceGivenUp(t, name) })
	}
}

func testClaudeSourceGivenUp(t *testing.T, name string) {
	s := openTest(t)
	now, a, session := nativeCheckAccountFixture()
	w := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-moved-pin", 1), OwnerID: "usage-moved-pin", Online: true}
	peer := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-moved-peer", 2), OwnerID: "usage-moved-peer", Online: true}
	seedNativeCheckAccount(t, s, w, now, a, session)
	seedNativeCheckAccount(t, s, peer, now, a, session)
	if _, err := s.SetUsageCollector(t.Context(), []ops.WorkerInfo{w, peer}, ops.UsageCollectorSetArgs{AccountID: a.ID, WorkerID: w.ID, SessionID: ops.UsageID("hub-session", w.ID, session.ID)}); err != nil {
		t.Fatal(err)
	}
	unknown, moved, shell := session, session, session
	unknown.AccountID, moved.AccountID = "", ops.UsageID("another-account")
	// The harness was left; its terminal and the shell in it stay.
	shell.AccountID, shell.Harness, shell.Provider, shell.AuthMode, shell.NativeID = "", "", "", "unknown", ""
	last := map[string]ops.UsageSession{"only a shell": shell, "another account": moved}[name]
	started := now.Add(-time.Hour).UnixMilli()
	// A harness that starts again shows neither for some seconds, however old
	// its last measurement is. A report without an account proves no return.
	for _, c := range []struct {
		after time.Duration
		row   ops.UsageSession
		freed bool
	}{{time.Minute, last, false}, {20 * time.Minute, session, false}, {21 * time.Minute, unknown, false}, {22 * time.Minute, last, false},
		{23 * time.Minute, session, false}, {24 * time.Minute, last, false}, {30 * time.Minute, unknown, false}, {38 * time.Minute, last, false}, {40 * time.Minute, unknown, true}} {
		at := now.Add(c.after)
		if c.row.StartedAt = &started; name == "stopped" && c.row.ID == "" {
			c.row = session
			c.row.StartedAt, c.row.StoppedAt = &started, new(at.UnixMilli())
		}
		saveInsightReport(t, s, w, at, []ops.UsageSession{c.row})
		lease, err := s.ClaimUsagePollFor(t.Context(), peer.ID, peer.OwnerID, at, true)
		if err != nil || (lease.ID != "") != c.freed {
			t.Fatalf("after %s: %+v, %v", c.after, lease, err)
		}
	}
}

// The answer of a provider that gives no time is known to be a repetition by
// the answer before it, not by what is shown: a session may have reported in
// between, before or after it on this very check. An earlier Hub stored no
// answer apart: what it showed last is the answer when that came from the
// provider.
func TestClaudeRepeatedAnswerIsRecognisedAfterASessionReading(t *testing.T) {
	const week = 7 * 24 * time.Hour
	read := func(before string, answerFirst bool, used float64) (float64, int64) {
		s := openTest(t)
		now, a, session := nativeCheckAccountFixture()
		w := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-repeated", 1), OwnerID: "usage-repeated", Online: true}
		session.MonitorBinding = ops.UsageID("repeated answer")
		reset := now.Add(23 * time.Hour)
		a.Windows = []ops.UsageWindow{limitWindow(week, 21, reset)}
		seedNativeCheckAccount(t, s, w, now, a, session)
		answer := func(lease UsageLease, used float64, at time.Time) {
			a.ObservedAt, a.Windows = at.UnixMilli(), []ops.UsageWindow{limitWindow(week, used, reset)}
			if err := s.CompleteUsagePoll(t.Context(), lease, &a, "ready", 0, at); err != nil {
				t.Fatal(err)
			}
		}
		answer(claimNativeCheck(t, s, w, a.ID, now), 21, now)
		if before == "covered" {
			// The earlier Hub showed what a session wrote after that answer.
			over := a
			over.Source, over.SourceSessionID, over.TimeSource = "claude-statusline", session.ID, ""
			saveInsightReport(t, s, w, now.Add(time.Minute), []ops.UsageSession{session}, over)
			if _, err := s.db.ExecContext(t.Context(), `UPDATE usage_accounts SET body=json_remove(json_set(body,'$.source','claude-statusline'),'$.native_answer')`); err != nil {
				t.Fatal(err)
			}
		}
		if before == "repeated" || before == "failed" {
			// The earlier Hub gave the receipt of a repeated answer the time
			// of its check, and kept none after a check without an answer.
			later := now.Add(48 * time.Minute)
			answer(claimNativeCheck(t, s, w, a.ID, later), 21, later)
			later = now.Add(54 * time.Minute)
			if before == "repeated" {
				answer(claimNativeCheck(t, s, w, a.ID, later), 21, later)
			} else if err := s.CompleteUsagePoll(t.Context(), claimNativeCheck(t, s, w, a.ID, later), nil, "unavailable", 0, later); err != nil {
				t.Fatal(err)
			}
		}
		if before == "upgraded" || before == "repeated" || before == "failed" {
			if _, err := s.db.ExecContext(t.Context(), `UPDATE usage_accounts SET body=json_remove(body,'$.native_answer','$.windows[0].basis')`); err != nil {
				t.Fatal(err)
			}
		}
		at := now.Add(time.Hour)
		lease := claimNativeCheck(t, s, w, a.ID, at)
		line := a
		line.Source, line.SourceSessionID, line.TimeSource = "claude-statusline", session.ID, ""
		line.Windows = []ops.UsageWindow{limitWindow(week, 31, reset)}
		line.Windows[0].Basis, line.Windows[0].MeasuredAt = ops.UsageBasisSession, at.UnixMilli()
		if answerFirst {
			answer(lease, used, at)
		}
		saveInsightReport(t, s, w, at, []ops.UsageSession{session}, line)
		if !answerFirst {
			answer(lease, used, at)
		}
		_, shown, in := readInsightWindow(t, s, w, at.Add(time.Second), a.ID, week)
		return *shown.UsedPercent, in.MeasuredAt - at.UnixMilli()
	}
	for _, c := range []struct {
		before       string
		answer, want float64
	}{{"kept", 21, 31}, {"kept", 22, 22}, {"upgraded", 21, 31}, {"upgraded", 22, 22}, {"covered", 21, 31}, {"covered", 22, 22},
		{"repeated", 21, 31}, {"repeated", 22, 22}, {"failed", 21, 31}, {"failed", 22, 22}} {
		for _, first := range []bool{true, false} {
			if used, age := read(c.before, first, c.answer); used != c.want || age != 0 {
				t.Errorf("answer before: %s, answer %v%% (before the session: %v): shown %v%% measured %d ms later, want %v%%", c.before, c.answer, first, used, age, c.want)
			}
		}
	}
}

// Every report of a Worker with a fast clock repeats what it still carries. An
// allowance that changes all the time does not make an unchanged one new.
func TestClaudeCarriedReadingOfAFastClockStaysOld(t *testing.T) {
	const week = 7 * 24 * time.Hour
	s := openTest(t)
	now, a, session := nativeCheckAccountFixture()
	w := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-carried", 1), OwnerID: "usage-carried", Online: true}
	session.MonitorBinding = ops.UsageID("carried")
	a.Source, a.SourceSessionID, a.TimeSource = "claude-statusline", session.ID, ""
	for i := range 40 {
		at := now.Add(time.Duration(i) * 5 * time.Second)
		reported := at.Add(time.Minute).UnixMilli()
		a.ObservedAt, session.ObservedAt = reported, reported
		a.Windows = []ops.UsageWindow{limitWindow(week, 50, now.Add(3*24*time.Hour)), limitWindow(5*time.Hour, float64(i), now.Add(3*time.Hour))}
		a.Windows[0].Basis, a.Windows[0].MeasuredAt = ops.UsageBasisSession, now.Add(time.Minute).UnixMilli()
		a.Windows[1].Basis, a.Windows[1].MeasuredAt = ops.UsageBasisSession, reported
		if err := s.SaveUsage(t.Context(), w.ID, w.OwnerID, ops.UsageReport{Version: ops.UsageVersion, Complete: true, ObservedAt: reported,
			Sessions: []ops.UsageSession{session}, Accounts: []ops.UsageAccount{a}}, at); err != nil {
			t.Fatal(err)
		}
		if _, shown, in := readInsightWindow(t, s, w, at, a.ID, week); *shown.UsedPercent != 50 || in.MeasuredAt != now.UnixMilli() {
			t.Fatalf("report %d: %v%% of %d, want 50%% of %d", i, *shown.UsedPercent, in.MeasuredAt, now.UnixMilli())
		}
	}
}

// A Worker clock ahead of the Hub, within what every report may differ, dates
// readings after their arrival. They count from their arrival: they are saved,
// and an older reading of another Worker does not hide them.
func TestClaudeQuotaOfAWorkerWithAFastClock(t *testing.T) {
	const week = 7 * 24 * time.Hour
	s := openTest(t)
	now, a, session := nativeCheckAccountFixture()
	w := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-fast", 1), OwnerID: "usage-fast", Online: true}
	peer := ops.WorkerInfo{ID: monitorWorker(t, s, "usage-fast-peer", 2), OwnerID: "usage-fast-peer", Online: true}
	session.MonitorBinding = ops.UsageID("fast clock")
	reset := now.Add(3 * 24 * time.Hour)
	repeat := func(w ops.WorkerInfo, arrived, reported, measured time.Time, used float64) {
		t.Helper()
		b, p := a, session
		b.Source, b.SourceSessionID, b.TimeSource, b.ObservedAt = "claude-statusline", session.ID, "", measured.UnixMilli()
		b.Windows = []ops.UsageWindow{limitWindow(week, used, reset)}
		b.Windows[0].Basis, b.Windows[0].MeasuredAt = ops.UsageBasisSession, measured.UnixMilli()
		p.ObservedAt = measured.UnixMilli()
		if err := s.SaveUsage(t.Context(), w.ID, w.OwnerID, ops.UsageReport{Version: ops.UsageVersion, Complete: true, ObservedAt: reported.UnixMilli(),
			Sessions: []ops.UsageSession{p}, Accounts: []ops.UsageAccount{b}}, arrived); err != nil {
			t.Fatal(err)
		}
	}
	line := func(w ops.WorkerInfo, arrived, measured time.Time, used float64) {
		t.Helper()
		repeat(w, arrived, measured, measured, used)
	}
	check := func(at time.Time, used float64, measured time.Time) {
		t.Helper()
		page, err := s.ReadUsage(t.Context(), []ops.WorkerInfo{w, peer}, w.OwnerID, ops.UsageListArgs{Section: "accounts"}, at)
		if err != nil || len(page.Accounts) != 1 || len(page.Accounts[0].Windows) != 1 {
			t.Fatalf("%+v, %v", page.Accounts, err)
		}
		row := page.Accounts[0]
		if v, in := *row.Windows[0].UsedPercent, row.WindowInsights[0]; v != used || in.Reading != "current" || in.MeasuredAt != measured.UnixMilli() {
			t.Fatalf("shown %v%% (%s) of %d, want %v%% of %d", v, in.Reading, in.MeasuredAt, used, measured.UnixMilli())
		}
	}
	a.Windows = []ops.UsageWindow{limitWindow(week, 21, reset)}
	seedNativeCheckAccount(t, s, w, now, a, session)
	line(peer, now, now, 21)
	// A busy session: each reading is still ahead of the Hub when the next one arrives.
	for i := range 4 {
		at := now.Add(time.Hour + time.Duration(i)*5*time.Second)
		line(w, at, at.Add(time.Minute), 40+float64(i))
		check(at, 40+float64(i), at)
	}
	// The same reading in every later report arrived only once, also when the
	// Hub has reached its date.
	at := now.Add(time.Hour + 14*time.Minute + 30*time.Second)
	line(w, at, at.Add(time.Minute), 50)
	line(peer, at.Add(10*time.Second), at.Add(10*time.Second), 60)
	for _, later := range []time.Duration{20 * time.Second, 40 * time.Second, 5 * time.Minute, 14 * time.Minute} {
		repeat(w, at.Add(later), at.Add(later+time.Minute), at.Add(time.Minute), 50)
		check(at.Add(later), 60, at.Add(10*time.Second))
	}
	// The provider's own answer, dated or not, on the same clock.
	for i, dated := range []bool{true, false} {
		at := now.Add(time.Duration(2+i) * time.Hour)
		lease := claimNativeCheck(t, s, w, a.ID, at)
		answer, measured := a, at
		answer.ObservedAt = at.Add(10 * time.Second).UnixMilli()
		answer.Windows = []ops.UsageWindow{limitWindow(week, 25+float64(i), reset)}
		if dated {
			measured = at.Add(-time.Minute)
			answer.Windows[0].MeasuredAt = measured.UnixMilli()
		}
		if err := s.CompleteUsagePoll(t.Context(), lease, &answer, "ready", 0, at); err != nil {
			t.Fatal(err)
		}
		check(at, 25+float64(i), measured)
	}
}
