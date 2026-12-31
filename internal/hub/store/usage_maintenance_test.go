package store

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func maintenanceFixture(t *testing.T, s *Store, now time.Time) (monitorFixture, ops.UsageMonitorSetArgs) {
	t.Helper()
	f := seedMonitor(t, s, "monitor-update", 1, now)
	markMonitor(t, s, f, now)
	m := getMonitor(t, s, f)
	if m.AutoUpdate || m.UpdateStatus != "" {
		t.Fatal("ordinary monitoring enabled updates")
	}
	b := true
	a := f.args()
	a.AutoUpdate = &b
	a.Revision = m.Revision
	return f, a
}

func enableMaintenance(t *testing.T, s *Store, now time.Time) monitorFixture {
	t.Helper()
	f, a := maintenanceFixture(t, s, now)
	if err := s.SetUsageMonitor(t.Context(), f.owner, a, now); err != nil {
		t.Fatal(err)
	}
	return f
}

func claimMaintenance(t *testing.T, s *Store, now time.Time) MonitorJob {
	t.Helper()
	j, err := s.ClaimUsageMaintenance(t.Context(), now)
	if err != nil || j.AttemptID == "" || !j.AutoUpdate {
		t.Fatalf("missing update claim: %v", err)
	}
	return j
}

func TestUsageMaintenanceOwnerChoiceAndIndependentWithdrawal(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now()
	f, a := maintenanceFixture(t, s, now)
	if job, err := s.ClaimUsageMaintenance(ctx, now); err != nil || job.SessionID != "" {
		t.Fatal("scheduled without separate choice")
	}
	if err := s.SetUsageMonitor(ctx, "other", a, now); !errors.Is(err, ErrNotFound) {
		t.Fatal("non-owner could change choice")
	}
	for _, field := range []string{"account", "revision", "binding"} {
		bad := a
		switch field {
		case "account":
			bad.AccountID = ops.UsageID("other")
		case "revision":
			bad.Revision = NewID()
		case "binding":
			bad.Binding = ops.UsageID("other-process")
		}
		if err := s.SetUsageMonitor(ctx, f.owner, bad, now); !errors.Is(err, ErrMonitorConflict) {
			t.Errorf("accepted stale %s: %v", field, err)
		}
	}
	fail := errors.New("audit unavailable")
	if err := s.SetUsageMonitor(ctx, f.owner, a, now, func(Execer) error { return fail }); !errors.Is(err, fail) || getMonitor(t, s, f).AutoUpdate {
		t.Fatal("preference committed despite audit failure")
	}
	if err := s.SetUsageMonitor(ctx, f.owner, a, now); err != nil {
		t.Fatal(err)
	}
	m := getMonitor(t, s, f)
	if m.Revision == a.Revision || !m.AutoUpdate || m.UpdateStatus != "pending" {
		t.Fatal("no independently readable opt-in")
	}
	if err := s.SetUsageMonitor(ctx, f.owner, a, now); !errors.Is(err, ErrMonitorConflict) {
		t.Fatal("old tab affected current preference")
	}
	job := claimMaintenance(t, s, now)
	if got, err := s.ClaimUsageMonitor(ctx, now); err != nil || got.SessionID != "" {
		t.Fatal("prompt overlapped installation")
	}
	if ok, err := s.DispatchMaintenance(ctx, job, now); err != nil || !ok {
		t.Fatalf("missing dispatch: %t %v", ok, err)
	}
	*a.AutoUpdate = false
	a.Revision = m.Revision
	if err := s.SetUsageMonitor(ctx, f.owner, a, now); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.MaintenanceCurrent(ctx, job, now); err != nil || ok {
		t.Fatal("withdrawal left an active lease")
	}
	res := ops.UsageMaintenanceResult{Status: "resumed", RunningVersion: "2.1.321", AvailableVersion: "2.1.321", Binding: ops.UsageID("replacement")}
	if err := s.FinishUsageMaintenance(ctx, job, res, now); err != nil {
		t.Fatal(err)
	}
	m = getMonitor(t, s, f)
	if m.AutoUpdate || m.Binding != a.Binding || m.Revision == a.Revision || m.NextCheck == 0 || m.UpdateStatus != "off" {
		t.Fatal("late result changed selection or stopped quota checks")
	}
	if got := claimMonitor(t, s, now); got.AccountID != a.AccountID {
		t.Fatal("quota monitor moved to another account")
	}
}

func TestUsageMaintenanceSingleDispatchAndInterruptedRecovery(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	now := time.Now()
	f := enableMaintenance(t, s, now)
	old := claimMaintenance(t, s, now)
	if got, err := s.ClaimUsageMaintenance(ctx, now); err != nil || got.SessionID != "" {
		t.Fatal("duplicate claim")
	}
	later := now.Add(2 * time.Minute)
	j := claimMaintenance(t, s, later)
	if j.AttemptID == old.AttemptID {
		t.Fatal("expired reservation retained")
	}
	if ok, err := s.DispatchMaintenance(ctx, old, later); err != nil || ok {
		t.Fatal("authorized old reservation")
	}
	var wg sync.WaitGroup
	count := make(chan bool, 3)
	for range 3 {
		wg.Go(func() {
			ok, err := s.DispatchMaintenance(ctx, j, later)
			if err != nil {
				t.Error(err)
			}
			count <- ok
		})
	}
	wg.Wait()
	close(count)
	dispatched := 0
	for ok := range count {
		if ok {
			dispatched++
		}
	}
	if dispatched != 1 {
		t.Fatalf("reserved %d dispatches", dispatched)
	}
	// Simulate Hub loss before a result. The next check reconciles without
	// installing or restarting a second time.
	if got, err := s.ClaimUsageMaintenance(ctx, later.Add(time.Hour)); err != nil || got.SessionID != "" {
		t.Fatal("lost response was replayed")
	}
	m := getMonitor(t, s, f)
	if m.UpdateStatus != "uncertain" || !m.AutoUpdate || m.Binding != j.Binding {
		t.Fatal("missing uncertain hold")
	}
	// The unconfirmed restart is checked again by itself, not at once: the
	// Worker's receipt of that restart answers the later request without
	// typing (resumed, installed again, or still uncertain).
	if want := later.Add(time.Hour + 15*time.Minute).UnixMilli(); m.NextUpdate != want {
		t.Fatalf("next check of an unconfirmed restart = %d, want %d", m.NextUpdate, want)
	}
	if got, err := s.ClaimUsageMaintenance(ctx, later.Add(time.Hour+14*time.Minute)); err != nil || got.SessionID != "" {
		t.Fatal("an unconfirmed restart was checked again too early")
	}
	again, err := s.ClaimUsageMaintenance(ctx, later.Add(time.Hour+16*time.Minute))
	if err != nil || again.SessionID != j.SessionID || again.Revision != j.Revision || again.Binding != j.Binding || again.AttemptID == "" || again.AttemptID == j.AttemptID {
		t.Fatalf("an unconfirmed restart was not checked again as a new attempt of the same selection: %+v, %v", again, err)
	}
	// The Worker still cannot verify the session: the next look is planned.
	at := later.Add(time.Hour + 17*time.Minute)
	if err := s.FinishUsageMaintenance(ctx, again, ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: "2.1.347", AvailableVersion: "2.1.353"}, at); err != nil {
		t.Fatal(err)
	}
	if m := getMonitor(t, s, f); m.UpdateStatus != "uncertain" || m.NextUpdate != at.Add(15*time.Minute).UnixMilli() || m.Binding != j.Binding || m.Revision != j.Revision {
		t.Fatalf("an uncertain answer did not keep the selection with a next check: %+v", m)
	}
	// A hold written by an earlier release (no next check) is taken up.
	if _, err := s.db.ExecContext(ctx, "UPDATE usage_monitors SET next_update=0 WHERE session_id=?", j.SessionID); err != nil {
		t.Fatal(err)
	}
	if held, err := s.ClaimUsageMaintenance(ctx, at.Add(time.Minute)); err != nil || held.SessionID != j.SessionID || held.Binding != j.Binding {
		t.Fatalf("an unconfirmed restart of an earlier release was not checked again: %+v, %v", held, err)
	}
	// No answer switches the updates of a live selection off for good: the
	// ordinary check ends the selection of a changed session or account.
	for _, status := range []string{"changed", "busy", "unavailable", "protected", "worker_update"} {
		if maintenanceRetry(status) <= 0 {
			t.Fatalf("%s is never checked again", status)
		}
	}
}

func TestUsageMaintenanceVerifiedHandoffOrInstalledOnly(t *testing.T) {
	for _, tc := range []string{"exec", "new-process", "installed", "conflict", "lost-account"} {
		t.Run(tc, func(t *testing.T) {
			ctx := t.Context()
			s := openTest(t)
			now := time.Now()
			f := enableMaintenance(t, s, now)
			j := claimMaintenance(t, s, now)
			if ok, err := s.DispatchMaintenance(ctx, j, now); err != nil || !ok {
				t.Fatal("dispatch failed")
			}
			expected := ops.UsageID("new-process")
			report := f.newer(now.Add(time.Second))
			result := ops.UsageMaintenanceResult{Status: "resumed", RunningVersion: "2.1.321", AvailableVersion: "2.1.321", Binding: expected}
			switch tc {
			case "exec":
				result.Binding = j.Binding
			case "new-process":
				report.Sessions[0].MonitorBinding = expected
			case "installed":
				result.Status = "installed"
				result.RunningVersion = "2.1.320"
				result.Binding = ""
			case "conflict":
				report.Sessions[0].MonitorBinding = ops.UsageID("unrelated")
			case "lost-account":
				report.Sessions[0].AccountID = ops.UsageID("different")
			}
			if err := s.SaveUsage(ctx, f.workerID, f.owner, report, now.Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			if err := s.FinishUsageMaintenance(ctx, j, result, now.Add(2*time.Second)); err != nil {
				t.Fatal(err)
			}
			got := getMonitor(t, s, f)
			switch tc {
			case "installed":
				if got.UpdateStatus != "installed" || got.Binding != j.Binding || got.RunningVersion == got.AvailableVersion {
					t.Fatal("on-disk update claimed a restart")
				}
			case "conflict", "lost-account":
				if got.UpdateStatus != "changed" || got.Binding != j.Binding {
					t.Fatal("replacement account or process adopted")
				}
			default:
				if got.UpdateStatus != "resumed" || got.Binding != result.Binding || got.Revision == j.Revision || got.AccountID != j.AccountID {
					t.Fatal("verified handoff did not survive readback")
				}
				after := claimMonitor(t, s, now.Add(2*time.Minute))
				if after.Binding != result.Binding || after.SessionID != j.SessionID || !after.AutoUpdate {
					t.Fatal("ordinary check lost verified handoff")
				}
			}
			if todo, err := s.ClaimUsageMaintenance(ctx, now.Add(3*time.Minute)); err != nil || todo.SessionID != "" {
				t.Fatal("repeated install without backoff")
			}
		})
	}
}

func TestUsageMaintenanceWaitsForVerifiedHandoffInventory(t *testing.T) {
	for _, scenario := range []string{"confirmed", "third-binding", "changed-account", "expired", "withdraw", "stop", "restore"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			s := openTest(t)
			now := time.Now().Truncate(time.Millisecond)
			f := privatePromptFixture(t, s, now, "")
			mark := f.args()
			mark.PrivatePrompt = true
			if err := s.SetUsageMonitor(ctx, f.owner, mark, now); err != nil {
				t.Fatal(err)
			}
			maintenance := f.args()
			maintenance.Revision = getMonitor(t, s, f).Revision
			maintenance.AutoUpdate = new(true)
			if err := s.SetUsageMonitor(ctx, f.owner, maintenance, now); err != nil {
				t.Fatal(err)
			}
			j := claimMaintenance(t, s, now)
			if ok, err := s.DispatchMaintenance(ctx, j, now); err != nil || !ok {
				t.Fatalf("dispatch failed: %t %v", ok, err)
			}
			nextBinding := ops.UsageID("verified-successor", scenario)
			result := ops.UsageMaintenanceResult{Status: "resumed", RunningVersion: "2.1.321",
				AvailableVersion: "2.1.321", Binding: nextBinding}
			finished := now.Add(time.Second)
			if err := s.FinishUsageMaintenance(ctx, j, result, finished); err != nil {
				t.Fatal(err)
			}
			checkProof := func(binding string, until int64) {
				t.Helper()
				var gotBinding string
				var gotUntil int64
				err := s.db.QueryRowContext(ctx, `SELECT handoff_previous_binding,handoff_until FROM usage_monitors WHERE session_id=?`,
					j.SessionID).Scan(&gotBinding, &gotUntil)
				if err != nil || gotBinding != binding || gotUntil != until {
					t.Fatalf("handoff proof mismatch: previous binding present %t, deadline %d, %v", gotBinding != "", gotUntil, err)
				}
			}
			deadline := finished.Add(usageHandoffGrace)
			at := finished.Add(time.Minute)
			pending, err := s.ClaimUsageMonitor(ctx, at)
			if err != nil || pending.AttemptID != "" || pending.Status != "handoff_pending" {
				t.Fatalf("old inventory scheduled or lost the verified replacement: %q, attempt %t, %v",
					pending.Status, pending.AttemptID != "", err)
			}
			m := getMonitor(t, s, f)
			if m.Binding != nextBinding || m.AccountID != j.AccountID || m.Revision == j.Revision ||
				m.NextCheck <= at.UnixMilli() || !m.AutoUpdate || !m.PrivatePrompt || m.UpdateStatus != "resumed" {
				t.Fatalf("waiting lost identity, proof or preferences: %+v", m)
			}
			if ok, err := s.MaintenanceCurrent(ctx, j, at); err != nil || ok {
				t.Fatalf("old maintenance lease remained current: %t %v", ok, err)
			}
			checkProof(j.Binding, deadline.UnixMilli())
			// A maintenance nudge must also leave the existing proof intact
			// when there is still no qualifying successor in inventory.
			if _, err := s.db.ExecContext(ctx, `UPDATE usage_monitors SET next_update=? WHERE session_id=?`, at.UnixMilli(), j.SessionID); err != nil {
				t.Fatal(err)
			}
			if update, err := s.ClaimUsageMaintenance(ctx, at); err != nil || update.AttemptID != "" {
				t.Fatalf("maintenance claimed before replacement inventory: %t %v", update.AttemptID != "", err)
			}
			if got := getMonitor(t, s, f); got.UpdateStatus != "resumed" || got.Revision != m.Revision {
				t.Fatalf("maintenance nudge disturbed the handoff: %+v", got)
			}
			save := func(at time.Time, binding, account string) {
				t.Helper()
				report := f.newer(at)
				report.Sessions[0].MonitorBinding, report.Sessions[0].AccountID = binding, account
				if err := s.SaveUsage(ctx, f.workerID, f.owner, report, at); err != nil {
					t.Fatal(err)
				}
			}
			at = time.UnixMilli(m.NextCheck)
			switch scenario {
			case "confirmed":
				save(at, nextBinding, j.AccountID)
				got := claimMonitor(t, s, at)
				if got.Binding != nextBinding || got.AccountID != j.AccountID || !got.AutoUpdate || !got.PrivatePrompt {
					t.Fatalf("new inventory lost verified handoff or preferences: %+v", got)
				}
				checkProof("", 0)
				// Seeing the successor consumes the proof. A later old row
				// must be treated as a replacement, even within the grace.
				save(at.Add(time.Second), j.Binding, j.AccountID)
				if current, err := s.MonitorCurrent(ctx, got, at.Add(time.Second)); err != nil || current {
					t.Fatalf("later old binding authorized dispatch: %t %v", current, err)
				}
			case "third-binding":
				save(at, ops.UsageID("unrelated-binding"), j.AccountID)
			case "changed-account":
				save(at, nextBinding, ops.UsageID("unrelated-account"))
			case "expired":
				at = deadline
			case "withdraw":
				maintenance.Revision = m.Revision
				maintenance.AutoUpdate = new(false)
				if err := s.SetUsageMonitor(ctx, f.owner, maintenance, at); err != nil {
					t.Fatal(err)
				}
				save(at, nextBinding, j.AccountID)
				got := claimMonitor(t, s, at)
				if got.AutoUpdate || !got.PrivatePrompt || got.Binding != nextBinding || got.UpdateStatus != "off" {
					t.Fatalf("withdrawing maintenance changed the independent selection: %+v", got)
				}
				checkProof("", 0)
				return
			case "stop":
				stop := f.args()
				stop.Enabled, stop.Revision = false, m.Revision
				if err := s.SetUsageMonitor(ctx, f.owner, stop, at); err != nil {
					t.Fatal(err)
				}
				save(at, nextBinding, j.AccountID)
				if got, err := s.ClaimUsageMonitor(ctx, at); err != nil || got.SessionID != "" {
					t.Fatalf("late inventory rearmed a stopped monitor: %+v, %v", got, err)
				}
				return
			case "restore":
				if err := suspendRestoredUsageMonitors(ctx, s.db); err != nil {
					t.Fatal(err)
				}
				save(at, nextBinding, j.AccountID)
				if restored := getMonitor(t, s, f); restored.Status != "paused" || restored.NextCheck != 0 ||
					restored.AutoUpdate || restored.PrivatePrompt {
					t.Fatalf("restore rearmed the handoff: %+v", restored)
				}
				checkProof("", 0)
				return
			}
			if scenario != "confirmed" {
				got, err := s.ClaimUsageMonitor(ctx, at)
				if err != nil || got.AttemptID != "" || got.Status != "reselect" {
					t.Fatalf("mismatch or expiry retained authority: %q, attempt %t, %v", got.Status, got.AttemptID != "", err)
				}
			}
			if retired := getMonitor(t, s, f); retired.Status != "reselect" || retired.NextCheck != 0 || retired.AutoUpdate || retired.PrivatePrompt {
				t.Fatalf("retirement left a grant active: %+v", retired)
			}
			checkProof("", 0)
		})
	}
}

func TestUsageMaintenanceBackupNeverRearmsInstallation(t *testing.T) {
	h := newIDHub(t, IdentityStateNone)
	now := time.Now()
	f := enableMaintenance(t, h.s, now)
	job := claimMaintenance(t, h.s, now)
	if ok, err := h.s.DispatchMaintenance(t.Context(), job, now); !ok || err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "monitor.tar.gz")
	if _, err := Backup(t.Context(), h.s.Dir(), archive, "dev"); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "restore")
	if _, err := Restore(t.Context(), archive, target, false); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(target)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = restored.Close() }()
	m := getMonitor(t, restored, f)
	if m.AutoUpdate || m.NextCheck != 0 || m.UpdateStatus != "off" {
		t.Fatal("restored a live maintenance authorization")
	}
	if todo, err := restored.ClaimUsageMaintenance(t.Context(), now.Add(time.Hour)); err != nil || todo.SessionID != "" {
		t.Fatal("restored an update")
	}
}

func TestUsageMaintenanceRechecksBlockedInstallAfterReconnect(t *testing.T) {
	ctx := t.Context()
	s := openTest(t)
	now := time.Now().Truncate(time.Millisecond)
	f := enableMaintenance(t, s, now)
	job := claimMaintenance(t, s, now)
	ok, err := s.DispatchMaintenance(ctx, job, now)
	if err != nil || !ok {
		t.Fatal("missing initial maintenance", err)
	}
	if err := s.FinishUsageMaintenance(ctx, job, ops.UsageMaintenanceResult{Status: "unsupported", Detail: "protected"}, now); err != nil {
		t.Fatal(err)
	}
	blocked := getMonitor(t, s, f)
	if blocked.UpdateStatus != "protected" || blocked.NextUpdate != now.Add(6*time.Hour).UnixMilli() {
		t.Fatal("missing old installation refusal")
	}
	recheck := func(owner string, at time.Time) {
		t.Helper()
		if err := s.RecheckUsageMaintenance(ctx, f.workerID, owner, at); err != nil {
			t.Fatal(err)
		}
	}
	recheck("other", now.Add(time.Minute))
	if getMonitor(t, s, f).NextUpdate != blocked.NextUpdate {
		t.Fatal("another owner changed the schedule")
	}
	recheck(f.owner, now.Add(time.Minute))
	pending := getMonitor(t, s, f)
	if pending.NextUpdate != now.Add(5*time.Minute).UnixMilli() || pending.Revision != blocked.Revision || pending.NextCheck != blocked.NextCheck || !pending.AutoUpdate || pending.UpdateStatus != "protected" {
		t.Fatal("reconnect changed intent or lost retry limit", pending)
	}
	if j, err := s.ClaimUsageMaintenance(ctx, now.Add(4*time.Minute)); err != nil || j.SessionID != "" {
		t.Fatal("reconnect skipped retry floor", err)
	}
	for _, status := range []string{"current", "installed", "resumed", "uncertain", "managed", "checking", "changed", "busy"} {
		if _, err := s.db.ExecContext(ctx, "UPDATE usage_monitors SET update_status=?,next_update=? WHERE session_id=?", status, blocked.NextUpdate, job.SessionID); err != nil {
			t.Fatal(err)
		}
		recheck(f.owner, now.Add(10*time.Minute))
		if getMonitor(t, s, f).NextUpdate != blocked.NextUpdate {
			t.Fatal("replayed existing state", status)
		}
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE usage_monitors SET update_status='installer_layout' WHERE session_id=?", job.SessionID); err != nil {
		t.Fatal(err)
	}
	recheck(f.owner, now.Add(10*time.Minute))
	if getMonitor(t, s, f).NextUpdate != now.Add(10*time.Minute).UnixMilli() {
		t.Fatal("old layout failure kept six-hour delay")
	}
}

// An installed update whose restart the Worker left to the owner keeps the
// Worker's reason code for the label; an older Worker sends none, and a
// code this Hub does not know is dropped without refusing the result.
func TestUsageMaintenanceKeepsTheManualRestartReason(t *testing.T) {
	ctx := t.Context()
	s := openTest(t)
	now := time.Now().Truncate(time.Millisecond)
	f := enableMaintenance(t, s, now)
	for i, tc := range []struct{ reason, status, want string }{
		// A waiting reason belongs to a plain installed result only.
		{"wait_typing", "installed", "wait_typing"},
		{"wait_typing", "installed_manual", ""},
		{"lineage", "installed", ""},
		{"value:-c", "installed_manual", "value:-c"},
		{"", "installed_manual", ""},           // an older Worker
		{"newer_code", "installed_manual", ""}, // a newer Worker
		{"start_invocations", "installed_manual", "start_invocations"},
	} {
		at := now.Add(time.Duration(i) * 2 * time.Hour)
		job := claimMaintenance(t, s, at)
		if ok, err := s.DispatchMaintenance(ctx, job, at); err != nil || !ok {
			t.Fatalf("missing dispatch: %t %v", ok, err)
		}
		res := ops.UsageMaintenanceResult{Status: "installed", Detail: ops.UsageMaintenanceRestartManual, Reason: tc.reason,
			RunningVersion: "2.1.320", AvailableVersion: "2.1.321"}
		if tc.status == "installed" {
			res.Detail = ""
		}
		if err := s.FinishUsageMaintenance(ctx, job, res, at); err != nil {
			t.Fatalf("%q: %v", tc.reason, err)
		}
		if m := getMonitor(t, s, f); m.UpdateStatus != tc.status || m.UpdateReason != tc.want {
			t.Fatalf("%q stored %q/%q, want %q/%q", tc.reason, m.UpdateStatus, m.UpdateReason, tc.status, tc.want)
		}
	}
	// The reason is read only with an installed state and cleared with the
	// maintenance state when updates are switched off.
	stored := func() string {
		var reason string
		if err := s.db.QueryRowContext(ctx, `SELECT update_reason FROM usage_monitors WHERE session_id=?`, getMonitor(t, s, f).SessionID).Scan(&reason); err != nil {
			t.Fatal(err)
		}
		return reason
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE usage_monitors SET update_status='current'`); err != nil {
		t.Fatal(err)
	}
	if m := getMonitor(t, s, f); m.UpdateReason != "" || stored() != "start_invocations" {
		t.Fatalf("reason read with status %q: %q", m.UpdateStatus, m.UpdateReason)
	}
	a := f.args()
	a.Revision, a.AutoUpdate = getMonitor(t, s, f).Revision, new(false)
	if err := s.SetUsageMonitor(ctx, f.owner, a, now.Add(10*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if m := getMonitor(t, s, f); m.AutoUpdate || stored() != "" {
		t.Fatalf("switching updates off kept the reason %q", stored())
	}
}

// A restart was sent and not confirmed in time. Before the follow-up the
// ordinary inventory reports the new process: the selection is not retired
// and updates stay on. The follow-up goes out for the old process binding
// (only so can the Worker find its receipt), and its verified "resumed"
// moves the selection to the new process. Nothing else is authorized from
// the snapshot meanwhile, and after the hold the earlier rule applies.
func TestUsageMaintenanceUnconfirmedRestartKeepsSelectionOverReplacedProcess(t *testing.T) {
	replaced := ops.UsageID("replacement-process")
	setup := func(t *testing.T) (*Store, monitorFixture, MonitorJob, time.Time) {
		t.Helper()
		s := openTest(t)
		now := time.Now().UTC().Truncate(time.Millisecond)
		f := enableMaintenance(t, s, now)
		j := claimMaintenance(t, s, now)
		if ok, err := s.DispatchMaintenance(t.Context(), j, now); err != nil || !ok {
			t.Fatalf("dispatch: %t %v", ok, err)
		}
		uncertain := ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: "2.1.333", AvailableVersion: "2.1.353"}
		if err := s.FinishUsageMaintenance(t.Context(), j, uncertain, now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		// The inventory reports the process tmux started after the exit.
		saveMonitorIdentityObservation(t, s, f, now.Add(2*time.Minute), func(row *ops.UsageSession) { row.MonitorBinding = replaced })
		return s, f, j, now
	}

	t.Run("held and handed over", func(t *testing.T) {
		s, f, j, now := setup(t)
		ctx := t.Context()
		// The ordinary check authorizes nothing and retires nothing.
		if got, err := s.ClaimUsageMonitor(ctx, now.Add(10*time.Minute)); err != nil || got.AttemptID != "" {
			t.Fatalf("a quota check was authorized for a replaced process: %+v, %v", got, err)
		}
		m := getMonitor(t, s, f)
		if m.NextCheck == 0 || !m.AutoUpdate || m.UpdateStatus != "uncertain" || m.Binding != j.Binding || m.Revision != j.Revision || m.Status != "unavailable" {
			t.Fatalf("an unconfirmed restart did not keep its selection: %+v", m)
		}
		// The follow-up is claimed and dispatched for the old binding.
		again, err := s.ClaimUsageMaintenance(ctx, now.Add(17*time.Minute))
		if err != nil || again.SessionID != j.SessionID || again.Binding != j.Binding || again.Revision != j.Revision || again.AttemptID == "" {
			t.Fatalf("no follow-up for the old selection: %+v, %v", again, err)
		}
		if ok, err := s.DispatchMaintenance(ctx, again, now.Add(17*time.Minute)); err != nil || !ok {
			t.Fatalf("the follow-up was not dispatched: %t %v", ok, err)
		}
		// The Worker verified the restarted process from its receipt.
		resumed := ops.UsageMaintenanceResult{Status: "resumed", Binding: replaced, RunningVersion: "2.1.353", AvailableVersion: "2.1.353"}
		if err := s.FinishUsageMaintenance(ctx, again, resumed, now.Add(18*time.Minute)); err != nil {
			t.Fatal(err)
		}
		m = getMonitor(t, s, f)
		if m.Binding != replaced || m.Revision == j.Revision || !m.AutoUpdate || m.UpdateStatus != "resumed" || m.NextCheck == 0 {
			t.Fatalf("the verified restart did not move the selection: %+v", m)
		}
		if got := claimMonitor(t, s, now.Add(40*time.Minute)); got.Binding != replaced {
			t.Fatalf("the ordinary check does not use the new process: %+v", got)
		}
	})

	t.Run("another account is retired at once", func(t *testing.T) {
		s, f, _, now := setup(t)
		saveMonitorIdentityObservation(t, s, f, now.Add(3*time.Minute), func(row *ops.UsageSession) {
			row.MonitorBinding, row.AccountID = replaced, ops.UsageID("subscription", "Anthropic", "another-account")
		})
		if got, err := s.ClaimUsageMonitor(t.Context(), now.Add(10*time.Minute)); err != nil || got.AttemptID != "" {
			t.Fatalf("claimed: %+v, %v", got, err)
		}
		if m := getMonitor(t, s, f); m.NextCheck != 0 || m.AutoUpdate || m.Status != "reselect" {
			t.Fatalf("another account kept the selection: %+v", m)
		}
	})

	t.Run("the hold runs out", func(t *testing.T) {
		s, f, _, now := setup(t)
		late := now.Add(usageRestartHold + 2*time.Minute)
		saveMonitorIdentityObservation(t, s, f, late, func(row *ops.UsageSession) { row.MonitorBinding = replaced })
		if got, err := s.ClaimUsageMaintenance(t.Context(), late); err != nil || got.AttemptID != "" {
			t.Fatalf("a follow-up after the hold: %+v, %v", got, err)
		}
		if got, err := s.ClaimUsageMonitor(t.Context(), late); err != nil || got.AttemptID != "" {
			t.Fatalf("claimed: %+v, %v", got, err)
		}
		if m := getMonitor(t, s, f); m.NextCheck != 0 || m.AutoUpdate || m.Status != "reselect" {
			t.Fatalf("an unconfirmed restart kept its selection for ever: %+v", m)
		}
		// Used up: it is not taken up again by itself.
		if got, err := s.ClaimUsageMaintenance(t.Context(), late.Add(time.Minute)); err != nil || got.SessionID != "" {
			t.Fatalf("a used-up hold was granted again: %+v, %v", got, err)
		}
		if m := getMonitor(t, s, f); m.NextCheck != 0 || m.AutoUpdate {
			t.Fatalf("retired selection came back: %+v", m)
		}
	})

	t.Run("another answer ends the hold", func(t *testing.T) {
		s, f, j, now := setup(t)
		ctx := t.Context()
		again, err := s.ClaimUsageMaintenance(ctx, now.Add(17*time.Minute))
		if err != nil || again.AttemptID == "" {
			t.Fatalf("no follow-up: %+v, %v", again, err)
		}
		if ok, err := s.DispatchMaintenance(ctx, again, now.Add(17*time.Minute)); err != nil || !ok {
			t.Fatalf("dispatch: %t %v", ok, err)
		}
		// A Worker without the receipt does not know the old process.
		if err := s.FinishUsageMaintenance(ctx, again, ops.UsageMaintenanceResult{Status: "changed"}, now.Add(18*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if got, err := s.ClaimUsageMonitor(ctx, now.Add(40*time.Minute)); err != nil || got.AttemptID != "" {
			t.Fatalf("claimed: %+v, %v", got, err)
		}
		if m := getMonitor(t, s, f); m.NextCheck != 0 || m.AutoUpdate || m.Binding != j.Binding || m.Status != "reselect" {
			t.Fatalf("a replaced process without a verified restart kept the selection: %+v", m)
		}
	})
}

// A selection that an earlier Hub retired over the replaced process of an
// unconfirmed restart (updates switched off by the retirement, the last
// check and both versions still recorded) is taken up once: the follow-up
// goes out for the old binding and the Worker's verified "resumed" brings
// monitoring and updates back for the new process. The owner's own choices
// and a selection without a pending update are left alone.
func TestUsageMaintenanceRecoversSelectionRetiredOverUnconfirmedRestart(t *testing.T) {
	replaced := ops.UsageID("replacement-process")
	retired := func(t *testing.T) (*Store, monitorFixture, MonitorJob, time.Time) {
		t.Helper()
		s := openTest(t)
		now := time.Now().UTC().Truncate(time.Millisecond)
		f := enableMaintenance(t, s, now)
		j := claimMaintenance(t, s, now)
		if ok, err := s.DispatchMaintenance(t.Context(), j, now); err != nil || !ok {
			t.Fatalf("dispatch: %t %v", ok, err)
		}
		uncertain := ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: "2.1.333", AvailableVersion: "2.1.353"}
		if err := s.FinishUsageMaintenance(t.Context(), j, uncertain, now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		// What the earlier Hub did: no hold, the selection retired, and
		// with it the permission for updates.
		if _, err := s.db.ExecContext(t.Context(), `UPDATE usage_monitors SET update_hold_until=0 WHERE session_id=?`, j.SessionID); err != nil {
			t.Fatal(err)
		}
		saveMonitorIdentityObservation(t, s, f, now.Add(2*time.Minute), func(row *ops.UsageSession) { row.MonitorBinding = replaced })
		if got, err := s.ClaimUsageMonitor(t.Context(), now.Add(10*time.Minute)); err != nil || got.AttemptID != "" {
			t.Fatalf("claimed: %+v, %v", got, err)
		}
		if m := getMonitor(t, s, f); m.NextCheck != 0 || m.AutoUpdate || m.UpdateStatus != "off" || m.Status != "reselect" {
			t.Fatalf("fixture: the selection is not retired: %+v", m)
		}
		return s, f, j, now
	}

	t.Run("recovered", func(t *testing.T) {
		s, f, j, now := retired(t)
		ctx := t.Context()
		at := now.Add(30 * time.Minute)
		again, err := s.ClaimUsageMaintenance(ctx, at)
		if err != nil || again.SessionID != j.SessionID || again.Binding != j.Binding || again.Revision != j.Revision || again.AttemptID == "" {
			t.Fatalf("the retired selection got no follow-up: %+v, %v", again, err)
		}
		if ok, err := s.DispatchMaintenance(ctx, again, at); err != nil || !ok {
			t.Fatalf("dispatch: %t %v", ok, err)
		}
		resumed := ops.UsageMaintenanceResult{Status: "resumed", Binding: replaced, RunningVersion: "2.1.353", AvailableVersion: "2.1.353"}
		if err := s.FinishUsageMaintenance(ctx, again, resumed, at.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		m := getMonitor(t, s, f)
		if m.Binding != replaced || !m.AutoUpdate || m.UpdateStatus != "resumed" || m.NextCheck == 0 {
			t.Fatalf("the verified restart did not bring the selection back: %+v", m)
		}
		if got := claimMonitor(t, s, at.Add(30*time.Minute)); got.Binding != replaced {
			t.Fatalf("the ordinary check does not use the new process: %+v", got)
		}
		// Clearing its context goes on too: retiring had removed the due time.
		if m.NextClear != 0 || !m.KeepSmall {
			t.Fatalf("fixture: the due time of the clear is not lost: %+v", m)
		}
		saveMonitorIdentityObservation(t, s, f, at.Add(time.Hour), func(row *ops.UsageSession) { row.MonitorBinding = replaced })
		if j, err := s.ClaimUsageContextClear(ctx, at.Add(time.Hour)); err != nil || j.SessionID != m.SessionID || j.Binding != replaced || j.AttemptID == "" {
			t.Fatalf("the selection that came back is never cleared: %+v, %v", j, err)
		}
	})

	t.Run("not confirmed, retired again and only once", func(t *testing.T) {
		s, f, j, now := retired(t)
		ctx := t.Context()
		at := now.Add(30 * time.Minute)
		again, err := s.ClaimUsageMaintenance(ctx, at)
		if err != nil || again.AttemptID == "" {
			t.Fatalf("no follow-up: %+v, %v", again, err)
		}
		if ok, err := s.DispatchMaintenance(ctx, again, at); err != nil || !ok {
			t.Fatalf("dispatch: %t %v", ok, err)
		}
		if err := s.FinishUsageMaintenance(ctx, again, ops.UsageMaintenanceResult{Status: "changed"}, at.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		if got, err := s.ClaimUsageMonitor(ctx, at.Add(30*time.Minute)); err != nil || got.AttemptID != "" {
			t.Fatalf("claimed: %+v, %v", got, err)
		}
		if got, err := s.ClaimUsageMaintenance(ctx, at.Add(31*time.Minute)); err != nil || got.SessionID != "" {
			t.Fatalf("taken up a second time: %+v, %v", got, err)
		}
		if m := getMonitor(t, s, f); m.NextCheck != 0 || m.AutoUpdate || m.Binding != j.Binding {
			t.Fatalf("an unverified process kept the selection: %+v", m)
		}
	})

	for name, change := range map[string]string{
		"the owner switched updates off": `UPDATE usage_monitors SET last_update_check=0,running_version='',available_version='' WHERE session_id=?`,
		"no update was pending":          `UPDATE usage_monitors SET running_version=available_version WHERE session_id=?`,
		"long ago":                       `UPDATE usage_monitors SET last_update_check=1 WHERE session_id=?`,
		"sign-in required":               `UPDATE usage_monitors SET login_required=1 WHERE session_id=?`,
	} {
		t.Run(name, func(t *testing.T) {
			s, f, j, now := retired(t)
			if _, err := s.db.ExecContext(t.Context(), change, j.SessionID); err != nil {
				t.Fatal(err)
			}
			if got, err := s.ClaimUsageMaintenance(t.Context(), now.Add(30*time.Minute)); err != nil || got.SessionID != "" {
				t.Fatalf("taken up: %+v, %v", got, err)
			}
			if m := getMonitor(t, s, f); m.NextCheck != 0 || m.AutoUpdate {
				t.Fatalf("selection came back: %+v", m)
			}
		})
	}
}

// The hold of an unconfirmed restart serves the follow-up of that restart
// and nothing else, it is not spent by an attempt that never reached the
// Worker, and an owner's "updates off" or a restore ends every way back.
func TestUsageMaintenanceRestartHoldIsNarrowAndYieldsToTheOwner(t *testing.T) {
	replaced := ops.UsageID("replacement-process")
	uncertain := ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: "2.1.333", AvailableVersion: "2.1.353"}
	held := func(t *testing.T) (*Store, monitorFixture, MonitorJob, time.Time) {
		t.Helper()
		s := openTest(t)
		now := time.Now().UTC().Truncate(time.Millisecond)
		f := enableMaintenance(t, s, now)
		j := claimMaintenance(t, s, now)
		if ok, err := s.DispatchMaintenance(t.Context(), j, now); err != nil || !ok {
			t.Fatalf("dispatch: %t %v", ok, err)
		}
		if err := s.FinishUsageMaintenance(t.Context(), j, uncertain, now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		saveMonitorIdentityObservation(t, s, f, now.Add(2*time.Minute), func(row *ops.UsageSession) { row.MonitorBinding = replaced })
		return s, f, j, now
	}
	hold := func(t *testing.T, s *Store, j MonitorJob) int64 {
		t.Helper()
		var until int64
		if err := s.db.QueryRowContext(t.Context(), `SELECT update_hold_until FROM usage_monitors WHERE session_id=?`, j.SessionID).Scan(&until); err != nil {
			t.Fatal(err)
		}
		return until
	}

	t.Run("no context clear for the held selection", func(t *testing.T) {
		s, f, j, now := held(t)
		ctx := t.Context()
		at := now.Add(5 * time.Minute)
		if _, err := s.db.ExecContext(ctx, `UPDATE usage_monitors SET next_clear=? WHERE session_id=?`, at.UnixMilli(), j.SessionID); err != nil {
			t.Fatal(err)
		}
		if got, err := s.ClaimUsageContextClear(ctx, at); err != nil || got.AttemptID != "" {
			t.Fatalf("a context clear was claimed for another process than the selected one: %+v, %v", got, err)
		}
		// Even an attempt that existed could not be dispatched.
		forged := j
		forged.AttemptID = NewID()
		if _, err := s.db.ExecContext(ctx, `UPDATE usage_monitors SET clear_attempt=?,clear_until=?,clear_sent=0 WHERE session_id=?`,
			forged.AttemptID, at.Add(time.Minute).UnixMilli(), j.SessionID); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.DispatchContextClear(ctx, forged, at); err != nil || ok {
			t.Fatalf("a context clear was dispatched for a held selection: %t, %v", ok, err)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE usage_monitors SET clear_attempt='',clear_until=0 WHERE session_id=?`, j.SessionID); err != nil {
			t.Fatal(err)
		}
		// The owner cannot switch updates on again for a process the
		// selection does not name; the follow-up itself still goes out.
		on := true
		a := f.args()
		a.AutoUpdate, a.Revision = &on, j.Revision
		if _, err := s.db.ExecContext(ctx, `UPDATE usage_monitors SET auto_update=0 WHERE session_id=?`, j.SessionID); err != nil {
			t.Fatal(err)
		}
		if err := s.SetUsageMonitor(ctx, f.owner, a, at); !errors.Is(err, ErrMonitorConflict) {
			t.Fatalf("updates were switched on for an unverified process: %v", err)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE usage_monitors SET auto_update=1 WHERE session_id=?`, j.SessionID); err != nil {
			t.Fatal(err)
		}
		if again, err := s.ClaimUsageMaintenance(ctx, now.Add(17*time.Minute)); err != nil || again.AttemptID == "" || again.Binding != j.Binding {
			t.Fatalf("the restart follow-up was not claimed: %+v, %v", again, err)
		}
	})

	t.Run("an attempt that did not reach the Worker keeps the hold", func(t *testing.T) {
		s, f, j, now := held(t)
		ctx := t.Context()
		granted := hold(t, s, j)
		if granted != now.Add(time.Minute).Add(usageRestartHold).UnixMilli() {
			t.Fatalf("hold = %d", granted)
		}
		for i, status := range []string{"offline", "unavailable", "worker_update", "failed"} {
			at := now.Add(time.Duration(17+16*i) * time.Minute)
			again, err := s.ClaimUsageMaintenance(ctx, at)
			if err != nil || again.AttemptID == "" || again.Binding != j.Binding {
				t.Fatalf("%s: no follow-up: %+v, %v", status, again, err)
			}
			// Not dispatched: the Worker never saw it.
			if err := s.FinishUsageMaintenance(ctx, again, ops.UsageMaintenanceResult{Status: status}, at.Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			if got := hold(t, s, j); got != granted {
				t.Fatalf("%s spent or moved the hold: %d, want %d", status, got, granted)
			}
			if got, err := s.ClaimUsageMonitor(ctx, at.Add(2*time.Second)); err != nil || got.AttemptID != "" {
				t.Fatalf("%s: claimed: %+v, %v", status, got, err)
			}
			if m := getMonitor(t, s, f); m.NextCheck == 0 || !m.AutoUpdate || m.Binding != j.Binding {
				t.Fatalf("%s retired the held selection: %+v", status, m)
			}
			// Bring the next follow-up forward for the loop.
			if _, err := s.db.ExecContext(ctx, `UPDATE usage_monitors SET next_update=? WHERE session_id=?`, at.Add(15*time.Minute).UnixMilli(), j.SessionID); err != nil {
				t.Fatal(err)
			}
		}
		// A definitive answer of the Worker ends it.
		at := now.Add(100 * time.Minute)
		again, err := s.ClaimUsageMaintenance(ctx, at)
		if err != nil || again.AttemptID == "" {
			t.Fatalf("no follow-up: %+v, %v", again, err)
		}
		if ok, err := s.DispatchMaintenance(ctx, again, at); err != nil || !ok {
			t.Fatalf("dispatch: %t %v", ok, err)
		}
		if err := s.FinishUsageMaintenance(ctx, again, ops.UsageMaintenanceResult{Status: "changed"}, at.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if got := hold(t, s, j); got != 1 {
			t.Fatalf("a definitive answer left the hold at %d", got)
		}
	})

	t.Run("updates off after the retirement stays off", func(t *testing.T) {
		s, f, j, now := held(t)
		ctx := t.Context()
		// What an earlier Hub did, a moment before the owner's request
		// arrives: the selection retired, updates off, the rest kept.
		if _, err := s.db.ExecContext(ctx, `UPDATE usage_monitors SET update_hold_until=0 WHERE session_id=?`, j.SessionID); err != nil {
			t.Fatal(err)
		}
		if got, err := s.ClaimUsageMonitor(ctx, now.Add(10*time.Minute)); err != nil || got.AttemptID != "" {
			t.Fatalf("claimed: %+v, %v", got, err)
		}
		if m := getMonitor(t, s, f); m.AutoUpdate || m.NextCheck != 0 || m.LastUpdateCheck == 0 {
			t.Fatalf("fixture: not retired with its evidence: %+v", m)
		}
		// The owner's "updates off", for the revision the page still shows.
		off := false
		a := f.args()
		a.AutoUpdate, a.Revision = &off, j.Revision
		if err := s.SetUsageMonitor(ctx, f.owner, a, now.Add(11*time.Minute)); err != nil {
			t.Fatalf("updates off on a row that is off already: %v", err)
		}
		if got, err := s.ClaimUsageMaintenance(ctx, now.Add(30*time.Minute)); err != nil || got.SessionID != "" {
			t.Fatalf("updates came back against the owner's choice: %+v, %v", got, err)
		}
		if m := getMonitor(t, s, f); m.AutoUpdate || m.NextCheck != 0 || m.LastUpdateCheck != 0 || hold(t, s, j) != 1 {
			t.Fatalf("the owner's choice left a way back: %+v, hold %d", m, hold(t, s, j))
		}
	})

	t.Run("updates off before the retirement stays off", func(t *testing.T) {
		s, f, j, now := held(t)
		ctx := t.Context()
		off := false
		a := f.args()
		a.AutoUpdate, a.Revision = &off, j.Revision
		if err := s.SetUsageMonitor(ctx, f.owner, a, now.Add(3*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if got, err := s.ClaimUsageMonitor(ctx, now.Add(10*time.Minute)); err != nil || got.AttemptID != "" {
			t.Fatalf("claimed: %+v, %v", got, err)
		}
		if got, err := s.ClaimUsageMaintenance(ctx, now.Add(30*time.Minute)); err != nil || got.SessionID != "" {
			t.Fatalf("updates came back against the owner's choice: %+v, %v", got, err)
		}
		if m := getMonitor(t, s, f); m.AutoUpdate || m.NextCheck != 0 {
			t.Fatalf("selection came back: %+v", m)
		}
	})

	t.Run("a restored selection is not taken up", func(t *testing.T) {
		for _, retiredBefore := range []bool{true, false} {
			s, f, j, now := held(t)
			ctx := t.Context()
			if retiredBefore {
				// Retired by an earlier Hub before the backup was taken.
				if _, err := s.db.ExecContext(ctx, `UPDATE usage_monitors SET update_hold_until=0 WHERE session_id=?`, j.SessionID); err != nil {
					t.Fatal(err)
				}
				if got, err := s.ClaimUsageMonitor(ctx, now.Add(10*time.Minute)); err != nil || got.AttemptID != "" {
					t.Fatalf("claimed: %+v, %v", got, err)
				}
			}
			if err := suspendRestoredUsageMonitors(ctx, s.db); err != nil {
				t.Fatal(err)
			}
			if got, err := s.ClaimUsageMaintenance(ctx, now.Add(30*time.Minute)); err != nil || got.SessionID != "" {
				t.Fatalf("retired before the backup %t: a restored selection was taken up: %+v, %v", retiredBefore, got, err)
			}
			if m := getMonitor(t, s, f); m.AutoUpdate || m.NextCheck != 0 || m.LastUpdateCheck != 0 || hold(t, s, j) != 1 {
				t.Fatalf("retired before the backup %t: a restore left a way back: %+v, hold %d", retiredBefore, m, hold(t, s, j))
			}
		}
	})
}
