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
	if got, err := s.ClaimUsageMaintenance(ctx, later.Add(72*time.Hour)); err != nil || got.SessionID != "" {
		t.Fatal("uncertainty expired into an automatic retry")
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
