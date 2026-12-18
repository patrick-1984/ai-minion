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
	if m.ClearStatus != "uncertain" || m.NextClear != 0 {
		t.Fatalf("an unanswered dispatch was not held: %+v", m)
	}
	noContextClear(t, s, later.Add(48*time.Hour), "held selection")

	// A lease that expires before dispatch is only retried later.
	g := seedMonitor(t, s, "context-undispatched", 2, now)
	markMonitor(t, s, g, now)
	undispatched := claimContextClear(t, s, due)
	if undispatched.SessionID == job.SessionID {
		t.Fatal("claimed the held selection")
	}
	noContextClear(t, s, later, "retry delay after an undispatched lease")
	if m := getMonitor(t, s, g); m.ClearStatus != "unavailable" || m.NextClear != later.Add(30*time.Minute).UnixMilli() {
		t.Fatalf("undispatched lease: %+v", m)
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
	active, stopped := NewID(), NewID()
	workerID := monitorWorker(t, source, "context-legacy", 1)
	next := time.Now().UnixMilli()
	for _, row := range []struct {
		id   string
		next int64
	}{{active, next}, {stopped, 0}} {
		if _, err := source.db.ExecContext(ctx, `INSERT INTO usage_monitors
			(session_id,owner_id,worker_id,name,account_id,provider,harness,auth_mode,binding,revision,status,next_check)
			VALUES (?,?,?,?,?,'Anthropic','claude','subscription',?,?,'pending',?)`,
			row.id, "context-legacy", workerID, "legacy", ops.UsageID("account"), ops.UsageID("binding", row.id), NewID(), row.next); err != nil {
			t.Fatal(err)
		}
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = upgraded.Close() }()
	rows, err := upgraded.UsageMonitors(ctx, "context-legacy", workerID)
	if err != nil || len(rows) != 2 {
		t.Fatalf("upgraded selections: %d %v", len(rows), err)
	}
	for _, m := range rows {
		want := int64(0)
		if m.SessionID == active {
			want = next + ops.UsageContextClearInterval.Milliseconds()
		}
		if !m.KeepSmall || m.NextClear != want || m.ClearStatus != "" {
			t.Fatalf("upgraded selection %+v, want next clear %d", m, want)
		}
	}
}
