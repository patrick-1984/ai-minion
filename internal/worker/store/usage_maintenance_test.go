package store

import (
	"bytes"
	"sync"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func TestUsageMaintenanceReceiptSurvivesRestartAndFencesConcurrentChanges(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s := openStore(t, dir)
	worker, owner := ops.NewUUIDv7(), ops.NewUUIDv7()
	if err := s.SaveEnrollment(ctx, Enrollment{HubPub: bytes.Repeat([]byte{1}, 32), WorkerID: worker, Owner: "fixture", OwnerID: owner}); err != nil {
		t.Fatal(err)
	}
	welcome := WelcomeInfo{WorkerID: worker, Owner: "fixture", OwnerID: owner, UsagePolicy: ops.UsageVersion}
	if err := s.UpdateWelcome(ctx, welcome); err != nil {
		t.Fatal(err)
	}
	grant, err := s.UsageMonitorGrantID(ctx, worker, owner)
	if err != nil || grant == "" {
		t.Fatalf("no approved usage grant: %v", err)
	}
	selection := ops.UsageID("fixture-session")
	before := UsageMaintenanceReceipt{Revision: ops.NewUUIDv7(), Attempt: ops.NewUUIDv7(), Phase: "restarting", OldBinding: ops.UsageID("old-process"),
		Running: "2.1.321", Available: "2.1.322", Conversation: ops.UsageID("fixture-conversation")}
	if ok, err := s.AdvanceUsageMaintenance(ctx, grant, selection, UsageMaintenanceReceipt{}, before); err != nil || !ok {
		t.Fatalf("reserve before restart: %t %v", ok, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openStore(t, dir)
	if got, err := s.UsageMaintenanceReceipt(ctx, grant, selection); err != nil || got != before {
		t.Fatalf("receipt lost across Worker restart: phase=%q error=%v", got.Phase, err)
	}
	outcomes := make(chan bool, 2)
	var concurrent sync.WaitGroup
	for _, phase := range []string{"resumed", "installed"} {
		concurrent.Go(func() {
			next := before
			next.Phase = phase
			ok, err := s.AdvanceUsageMaintenance(ctx, grant, selection, before, next)
			if err != nil {
				t.Error(err)
			}
			outcomes <- ok
		})
	}
	concurrent.Wait()
	if first, second := <-outcomes, <-outcomes; first == second {
		t.Fatal("exactly one transition from the same restart receipt must take effect")
	}
	welcome.OwnerID = ops.NewUUIDv7()
	if err := s.UpdateWelcome(ctx, welcome); err != nil {
		t.Fatal(err)
	}
	if got, err := s.UsageMaintenanceReceipt(ctx, grant, selection); err != nil || got != (UsageMaintenanceReceipt{}) {
		t.Fatalf("old owner's receipt survived transfer: phase=%q error=%v", got.Phase, err)
	}
	if ok, err := s.AdvanceUsageMaintenance(ctx, grant, selection, UsageMaintenanceReceipt{}, before); err != nil || ok {
		t.Fatalf("withdrawn grant re-created a receipt: %t %v", ok, err)
	}
}
