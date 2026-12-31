package store

import (
	"errors"
	"testing"
	"testing/fstest"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func keepSmallArgs(f monitorFixture, revision string, on bool) ops.UsageMonitorSetArgs {
	a := f.args()
	a.Revision, a.KeepSmall = revision, &on
	return a
}

func claimContextClear(t *testing.T, s *Store, now time.Time) MonitorJob {
	t.Helper()
	j, err := s.ClaimUsageContextClear(t.Context(), now)
	if err != nil || j.AttemptID == "" || !j.KeepSmall {
		t.Fatalf("missing context clear claim: %v", err)
	}
	return j
}

func noContextClear(t *testing.T, s *Store, now time.Time, why string) {
	t.Helper()
	if j, err := s.ClaimUsageContextClear(t.Context(), now); err != nil || j.SessionID != "" {
		t.Fatalf("%s: claimed %q, %v", why, j.SessionID, err)
	}
}

func TestUsageContextClearPreferenceDefaultAndOwnerChoice(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now()
	f := seedMonitor(t, s, "context-owner", 1, now)
	markMonitor(t, s, f, now)
	m := getMonitor(t, s, f)
	if !m.KeepSmall || m.ClearStatus != "" || m.NextClear != now.Add(ops.UsageContextClearInterval).UnixMilli() || m.LastClear != 0 {
		t.Fatalf("a managed session does not keep its context small by default: %+v", m)
	}
	noContextClear(t, s, now.Add(ops.UsageContextClearInterval-time.Millisecond), "before the interval")

	off := keepSmallArgs(f, m.Revision, false)
	if err := s.SetUsageMonitor(ctx, "another-owner", off, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another owner changed the preference: %v", err)
	}
	if err := s.SetUsageMonitor(ctx, f.owner, keepSmallArgs(f, NewID(), false), now); !errors.Is(err, ErrMonitorConflict) {
		t.Fatalf("a stale tab changed the preference: %v", err)
	}
	fail := errors.New("audit unavailable")
	if err := s.SetUsageMonitor(ctx, f.owner, off, now, func(Execer) error { return fail }); !errors.Is(err, fail) || !getMonitor(t, s, f).KeepSmall {
		t.Fatal("preference committed despite audit failure")
	}
	if err := s.SetUsageMonitor(ctx, f.owner, off, now); err != nil {
		t.Fatal(err)
	}
	m = getMonitor(t, s, f)
	if m.KeepSmall || m.ClearStatus != "off" || m.NextClear != 0 || m.Revision != off.Revision {
		t.Fatalf("turning the preference off: %+v", m)
	}
	noContextClear(t, s, now.Add(48*time.Hour), "preference off")
	if err := s.SetUsageMonitor(ctx, f.owner, keepSmallArgs(f, m.Revision, true), now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if m = getMonitor(t, s, f); !m.KeepSmall || m.ClearStatus != "" || m.NextClear != now.Add(time.Hour+ops.UsageContextClearInterval).UnixMilli() {
		t.Fatalf("turning the preference on: %+v", m)
	}
	// The preference never changes another permission of the selection.
	if m.AutoUpdate || m.PrivatePrompt || m.Revision != off.Revision {
		t.Fatal("the context preference changed another permission")
	}
}

func TestUsageContextClearExclusionAndRetirement(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now()
	f := enableMaintenance(t, s, now)
	due := now.Add(ops.UsageContextClearInterval + time.Second)

	// A harness update in flight on the Worker excludes a clear.
	update := claimMaintenance(t, s, now)
	noContextClear(t, s, due, "during a harness update")
	if err := s.FinishUsageMaintenance(ctx, update, ops.UsageMaintenanceResult{Status: "busy"}, now); err != nil {
		t.Fatal(err)
	}
	// A quota attempt in flight excludes a clear.
	quota, err := s.ClaimUsageMonitor(ctx, due)
	if err != nil || quota.AttemptID == "" {
		t.Fatalf("quota claim: %v", err)
	}
	noContextClear(t, s, due, "during a quota check")
	if err := s.FinishUsageMonitor(ctx, quota, "busy", due); err != nil {
		t.Fatal(err)
	}

	job := claimContextClear(t, s, due)
	if j, err := s.ClaimUsageMaintenance(ctx, due.Add(24*time.Hour)); err != nil || j.AttemptID != "" {
		t.Fatal("a harness update overlapped a clear")
	}
	if j, err := s.ClaimUsageMonitor(ctx, due.Add(time.Hour)); err != nil || j.SessionID == job.SessionID {
		t.Fatal("a quota check overlapped a clear")
	}
	if ok, err := s.DispatchContextClear(ctx, job, due); err != nil || !ok {
		t.Fatalf("dispatch: %t %v", ok, err)
	}
	// A restore or retirement stops the selection. A late outcome of the
	// clear in flight is ignored and nothing is scheduled.
	if err := suspendRestoredUsageMonitors(ctx, s.db); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.ContextClearCurrent(ctx, job, due); err != nil || ok {
		t.Fatal("a retired selection kept its clear attempt")
	}
	if err := s.FinishUsageContextClear(ctx, job, "cleared", due); err != nil {
		t.Fatal(err)
	}
	m := getMonitor(t, s, f)
	if m.NextClear != 0 || m.LastClear != 0 || m.ClearStatus == "cleared" {
		t.Fatalf("a late outcome changed a retired selection: %+v", m)
	}
	noContextClear(t, s, due.Add(48*time.Hour), "retired selection")
	if err := s.SetUsageMonitor(ctx, f.owner, keepSmallArgs(f, m.Revision, true), due); !errors.Is(err, ErrMonitorConflict) {
		t.Fatal(err)
	}
	noContextClear(t, s, due.Add(48*time.Hour), "paused selection")
}

func TestUsageContextClearHoldsAnUnansweredDispatch(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now()
	f := seedMonitor(t, s, "context-hold", 1, now)
	markMonitor(t, s, f, now)
	due := now.Add(ops.UsageContextClearInterval + time.Second)
	job := claimContextClear(t, s, due)
	if ok, err := s.DispatchContextClear(ctx, job, due); err != nil || !ok {
		t.Fatalf("dispatch: %t %v", ok, err)
	}
	// The Hub restarts after the lease: the clear may have been typed.
	later := due.Add(usageContextClearLease + time.Second)
	noContextClear(t, s, later, "expired dispatch")
	m := getMonitor(t, s, f)
	if m.ClearStatus != "uncertain" || m.NextClear != later.Add(ops.UsageContextClearInterval).UnixMilli() {
		t.Fatalf("an unanswered dispatch is not looked at again a whole interval later: %+v", m)
	}
	noContextClear(t, s, later.Add(ops.UsageContextClearInterval-time.Minute), "an unanswered clear")

	// A lease that expires before dispatch is only retried later.
	g := seedMonitor(t, s, "context-undispatched", 2, now)
	markMonitor(t, s, g, now)
	undispatched := claimContextClear(t, s, due)
	if undispatched.SessionID == job.SessionID {
		t.Fatal("claimed the unanswered selection")
	}
	noContextClear(t, s, later, "retry delay after an undispatched lease")
	if m := getMonitor(t, s, g); m.ClearStatus != "unavailable" || m.NextClear != later.Add(30*time.Minute).UnixMilli() {
		t.Fatalf("undispatched lease: %+v", m)
	}
}

// An update that waits for a used conversation brings the clear forward, but
// never to less than an interval after one that may have run.
func TestUsageContextClearIsNotBroughtForwardAfterAnUnconfirmedOne(t *testing.T) {
	for name, tc := range map[string]struct {
		outcome string
		toggle  bool
		early   bool
	}{
		"uncertain":                    {outcome: "uncertain"},
		"no answer":                    {},
		"uncertain and switched again": {outcome: "uncertain", toggle: true},
		"cleared":                      {outcome: "cleared"},
		"nothing typed":                {outcome: "busy", early: true},
	} {
		t.Run(name, func(t *testing.T) {
			s := openTest(t)
			ctx := t.Context()
			f, m := seatedMonitor(t, s, time.Now().UTC().Truncate(time.Millisecond))
			at := time.UnixMilli(m.NextClear)
			job := claimContextClear(t, s, at)
			if ok, err := s.DispatchContextClear(ctx, job, at); err != nil || !ok {
				t.Fatalf("dispatch: %t, %v", ok, err)
			}
			if tc.outcome != "" {
				if err := s.FinishUsageContextClear(ctx, job, tc.outcome, at); err != nil {
					t.Fatal(err)
				}
			} else {
				noContextClear(t, s, at.Add(usageContextClearLease), "expired dispatch")
			}
			for _, on := range []bool{false, true} {
				if tc.toggle {
					if err := s.SetUsageMonitor(ctx, f.owner, keepSmallArgs(f, getMonitor(t, s, f).Revision, on), at); err != nil {
						t.Fatal(err)
					}
				}
			}
			wait := func(at time.Time) {
				t.Helper()
				update := claimMaintenance(t, s, at)
				if ok, err := s.DispatchMaintenance(ctx, update, at); err != nil || !ok {
					t.Fatalf("maintenance dispatch: %t, %v", ok, err)
				}
				if err := s.FinishUsageMaintenance(ctx, update, ops.UsageMaintenanceResult{Status: "installed", Reason: "wait_unused",
					RunningVersion: "2.1.353", AvailableVersion: "2.1.354"}, at); err != nil {
					t.Fatal(err)
				}
			}
			later := at.Add(5 * time.Minute)
			wait(later)
			if tc.early {
				claimContextClear(t, s, later)
				return
			}
			noContextClear(t, s, later, "a clear that may have run")
			later = at.Add(ops.UsageContextClearInterval - time.Minute)
			wait(later)
			noContextClear(t, s, later, "a clear that may have run less than an interval ago")
			claimContextClear(t, s, at.Add(ops.UsageContextClearInterval+usageContextClearLease))
		})
	}
}

func TestUsageContextClearOnlyClaude(t *testing.T) {
	s := openTest(t)
	now := time.Now()
	f := seedMonitor(t, s, "context-codex", 1, now)
	markMonitor(t, s, f, now)
	if _, err := s.db.ExecContext(t.Context(), `UPDATE usage_monitors SET harness='codex',provider='OpenAI'`); err != nil {
		t.Fatal(err)
	}
	noContextClear(t, s, now.Add(48*time.Hour), "Codex selection")
}

func TestUsageContextClearMigrationSchedulesExistingSelections(t *testing.T) {
	ctx := t.Context()
	old := fstest.MapFS{}
	entries, err := hubMigrations.ReadDir(migrationsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || entry.Name() >= "0072" {
			continue
		}
		path := migrationsDir + "/" + entry.Name()
		data, err := hubMigrations.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		old[path] = &fstest.MapFile{Data: data}
	}
	dir := t.TempDir()
	source, err := Open(dir, WithMigrations(old, migrationsDir))
	if err != nil {
		t.Fatal(err)
	}
	workerID := monitorWorker(t, source, "context-legacy", 1)
	now := time.Now()
	future := now.Add(3 * time.Hour).UnixMilli()
	rows := []struct {
		id, harness, provider string
		next                  int64
	}{
		{"overdue", "claude", "Anthropic", now.Add(-24 * time.Hour).UnixMilli()},
		{"future", "claude", "Anthropic", future},
		{"stopped", "claude", "Anthropic", 0},
		{"stopped-overdue-codex", "codex", "OpenAI", 0},
		{"codex", "codex", "OpenAI", now.Add(-24 * time.Hour).UnixMilli()},
	}
	for _, row := range rows {
		if _, err := source.db.ExecContext(ctx, `INSERT INTO usage_monitors
			(session_id,owner_id,worker_id,name,account_id,provider,harness,auth_mode,binding,revision,status,next_check)
			VALUES (?,?,?,?,?,?,?,'subscription',?,?,'pending',?)`,
			ops.UsageID(row.id), "context-legacy", workerID, row.id, ops.UsageID("account"), row.provider, row.harness,
			ops.UsageID("binding", row.id), NewID(), row.next); err != nil {
			t.Fatal(err)
		}
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	upgraded, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	after := time.Now()
	defer func() { _ = upgraded.Close() }()
	got, err := upgraded.UsageMonitors(ctx, "context-legacy", workerID)
	if err != nil || len(got) != len(rows) {
		t.Fatalf("upgraded selections: %d %v", len(got), err)
	}
	interval := ops.UsageContextClearInterval.Milliseconds()
	for _, m := range got {
		if !m.KeepSmall || m.ClearStatus != "" {
			t.Fatalf("upgraded selection %+v", m)
		}
		switch m.Name {
		case "overdue":
			// Overdue quota checks never make the first clear overdue.
			if m.NextClear < before.UnixMilli()+interval || m.NextClear > after.UnixMilli()+interval {
				t.Fatalf("overdue selection: first clear %d, want one interval after the upgrade", m.NextClear)
			}
		case "future":
			if m.NextClear != future+interval {
				t.Fatalf("future selection: first clear %d", m.NextClear)
			}
		default:
			if m.NextClear != 0 {
				t.Fatalf("%s selection was scheduled: %d", m.Name, m.NextClear)
			}
		}
	}
	noContextClear(t, upgraded, after.Add(ops.UsageContextClearInterval-time.Minute), "right after the upgrade")
}

// A Codex selection shows the preference, but the Worker cannot clear it,
// so it never has a due time.
func TestUsageContextClearCodexHasNoDueTime(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now()
	owner := "context-codex-owner"
	workerID := monitorWorker(t, s, owner, 3)
	session := ops.UsageSession{ID: ops.UsageID("codex-session"), Name: "codex", Provider: "OpenAI", Harness: "codex",
		AuthMode: "subscription", AccountID: ops.UsageID("subscription", "OpenAI", "codex"), MonitorBinding: ops.UsageID("codex-binding"),
		ObservedAt: now.UnixMilli(), Source: "session-host"}
	if err := s.SaveUsage(ctx, workerID, owner, ops.UsageReport{Version: ops.UsageVersion, Complete: true, ObservedAt: now.UnixMilli(),
		Sessions: []ops.UsageSession{session}}, now); err != nil {
		t.Fatal(err)
	}
	f := monitorFixture{workerID: workerID, owner: owner, session: session}
	markMonitor(t, s, f, now)
	m := getMonitor(t, s, f)
	if !m.KeepSmall || m.NextClear != 0 {
		t.Fatalf("a Codex selection advertises a clear: %+v", m)
	}
	for _, on := range []bool{false, true} {
		if err := s.SetUsageMonitor(ctx, owner, keepSmallArgs(f, m.Revision, on), now); err != nil {
			t.Fatal(err)
		}
		if m = getMonitor(t, s, f); m.NextClear != 0 {
			t.Fatalf("a Codex preference change scheduled a clear: %+v", m)
		}
	}
	noContextClear(t, s, now.Add(48*time.Hour), "Codex selection")
}

func TestUsageContextClearWithdrawalKeepsASentAttemptUnresolved(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now()
	due := now.Add(ops.UsageContextClearInterval + time.Second)
	for _, mode := range []string{"off", "stop", "off-before-send"} {
		t.Run(mode, func(t *testing.T) {
			f := seedMonitor(t, s, "context-withdraw-"+mode, byte(10+len(mode)), now)
			markMonitor(t, s, f, now)
			job := claimContextClear(t, s, due)
			if mode != "off-before-send" {
				if ok, err := s.DispatchContextClear(ctx, job, due); err != nil || !ok {
					t.Fatalf("dispatch: %t %v", ok, err)
				}
			}
			m := getMonitor(t, s, f)
			args := keepSmallArgs(f, m.Revision, false)
			if mode == "stop" {
				args = ops.UsageMonitorSetArgs{WorkerID: f.workerID, SessionID: m.SessionID, Revision: m.Revision}
			}
			unresolved, err := s.SetUsageMonitorReport(ctx, f.owner, args, due)
			if err != nil {
				t.Fatal(err)
			}
			// A sent clear cannot be recalled: the withdrawal is not complete.
			if unresolved != (mode != "off-before-send") {
				t.Fatalf("unresolved = %t", unresolved)
			}
			if ok, err := s.ContextClearCurrent(ctx, job, due); err != nil || ok {
				t.Fatal("the withdrawn attempt is still current")
			}
			if mode == "stop" {
				return
			}
			if err := s.FinishUsageContextClear(ctx, job, "cleared", due); err != nil && mode != "off-before-send" {
				t.Fatal(err)
			}
			m = getMonitor(t, s, f)
			if mode == "off-before-send" {
				if m.ClearStatus != "off" || m.LastClear != 0 {
					t.Fatalf("an unsent attempt recorded an outcome after withdrawal: %+v", m)
				}
				return
			}
			// The outcome of the sent clear is recorded, nothing more is scheduled.
			if m.KeepSmall || m.ClearStatus != "cleared" || m.LastClear == 0 || m.NextClear != 0 {
				t.Fatalf("the sent clear's outcome was lost: %+v", m)
			}
			noContextClear(t, s, due.Add(48*time.Hour), "preference off")
		})
	}
}

func TestUsageContextClearSurvivesAnotherPreferenceEdit(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now()
	f, updates := maintenanceFixture(t, s, now)
	due := now.Add(ops.UsageContextClearInterval + time.Second)
	job := claimContextClear(t, s, due)
	if ok, err := s.DispatchContextClear(ctx, job, due); err != nil || !ok {
		t.Fatalf("dispatch: %t %v", ok, err)
	}
	// Switching harness updates on rotates the revision of the selection.
	if err := s.SetUsageMonitor(ctx, f.owner, updates, due); err != nil {
		t.Fatal(err)
	}
	if m := getMonitor(t, s, f); m.Revision == job.Revision || !m.AutoUpdate {
		t.Fatal("the update preference did not change")
	}
	if ok, err := s.ContextClearCurrent(ctx, job, due); err != nil || !ok {
		t.Fatal("an unrelated preference edit cancelled the clear")
	}
	if err := s.FinishUsageContextClear(ctx, job, "cleared", due); err != nil {
		t.Fatal(err)
	}
	if m := getMonitor(t, s, f); m.ClearStatus != "cleared" || m.LastClear == 0 || m.NextClear == 0 {
		t.Fatalf("a verified clear was dropped after another preference edit: %+v", m)
	}
}

// An active selection without a due time gets one, but never to less than an
// interval after a clear that ran or may have run.
func TestUsageContextClearRestoresALostDueTime(t *testing.T) {
	now := time.Now()
	for name, tc := range map[string]struct {
		change string
		at     int64
		want   time.Duration
	}{
		"never cleared": {change: `last_clear=?`, want: 0},
		"cleared":       {change: `last_clear=?`, at: now.Add(-time.Hour).UnixMilli(), want: ops.UsageContextClearInterval - time.Hour},
		"unconfirmed":   {change: `clear_sent_at=?`, at: now.Add(-2 * time.Hour).UnixMilli(), want: ops.UsageContextClearInterval - 2*time.Hour},
		"switched off":  {change: `last_clear=?,keep_small=0`, want: -1},
		"retired":       {change: `last_clear=?,next_check=0`, want: -1},
	} {
		t.Run(name, func(t *testing.T) {
			s := openTest(t)
			f := seedMonitor(t, s, "context-lost", 1, now)
			markMonitor(t, s, f, now)
			if _, err := s.db.ExecContext(t.Context(), `UPDATE usage_monitors SET next_clear=0,`+tc.change, tc.at); err != nil {
				t.Fatal(err)
			}
			j, err := s.ClaimUsageContextClear(t.Context(), now)
			if err != nil || (j.AttemptID != "") != (tc.want == 0) {
				t.Fatalf("claimed %+v, %v", j, err)
			}
			want := int64(0)
			if tc.want >= 0 {
				want = now.Add(tc.want).UnixMilli()
			}
			if m := getMonitor(t, s, f); m.NextClear != want {
				t.Fatalf("due at %d, want %d", m.NextClear, want)
			}
		})
	}
}
