package store

import (
	"bytes"
	"encoding/json"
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

// v0.35.41 compares the exact receipt body when it advances a receipt, and it
// knows no evidence of a clear. After a rollback it must still be able to go
// on from every receipt this version wrote.
func TestUsageMaintenanceClearEvidenceLeavesTheReceiptReadable(t *testing.T) {
	ctx := t.Context()
	s := openStore(t, t.TempDir())
	en := Enrollment{HubPub: pubKey(1), WorkerID: ops.NewUUIDv7(), Owner: "fixture", OwnerID: ops.NewUUIDv7()}
	if err := s.SaveEnrollment(ctx, en); err != nil {
		t.Fatal(err)
	}
	storeApprovedUsageWelcome(t, s, en)
	grant, err := s.UsageMonitorGrantID(ctx, en.WorkerID, en.OwnerID)
	if err != nil || grant == "" {
		t.Fatalf("no approved usage grant: %v", err)
	}
	key := ops.UsageID("usage-context-clear", "fixture")
	read := func() UsageMaintenanceReceipt {
		t.Helper()
		got, err := s.UsageMaintenanceReceipt(ctx, grant, key)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	advance := func(before, after UsageMaintenanceReceipt) {
		t.Helper()
		if ok, err := s.AdvanceUsageMaintenance(ctx, grant, key, before, after); err != nil || !ok {
			t.Fatalf("advance to %q: %t %v", after.Phase, ok, err)
		}
	}
	clearing := UsageMaintenanceReceipt{Revision: ops.NewUUIDv7(), Attempt: ops.NewUUIDv7(), Phase: "clearing", Conversation: ops.UsageID("ended")}
	cleared := clearing
	cleared.Phase, cleared.Cleared = "cleared", ops.UsageID("began")
	advance(UsageMaintenanceReceipt{}, clearing)
	advance(clearing, cleared)
	if got := read(); got != cleared {
		t.Fatalf("receipt = %+v, want %+v", got, cleared)
	}
	var body string
	if err := s.db.QueryRowContext(ctx, "SELECT body FROM usage_maintenance_receipts WHERE session_id=?", key).Scan(&body); err != nil {
		t.Fatal(err)
	}
	// The fields v0.35.41 has, in its order.
	var old struct {
		Revision, Attempt, Phase, OldBinding, NewBinding string
		Running, Available, Install, Pane, Conversation  string
		Policy, PermissionMode, Executable               string
		StartedAt                                        int64
		Unobserved                                       bool   `json:",omitempty"`
		Rearmed                                          bool   `json:",omitempty"`
		Model                                            string `json:",omitempty"`
		Effort                                           string `json:",omitempty"`
		Reopened                                         string `json:",omitempty"`
	}
	if err := json.Unmarshal([]byte(body), &old); err != nil {
		t.Fatal(err)
	}
	if same, _ := json.Marshal(old); string(same) != body {
		t.Fatalf("the previous Worker would compare %s with %s", same, body)
	}
	// The previous Worker makes a clear of its own: the evidence of ours says
	// nothing about it.
	old.Attempt = ops.NewUUIDv7()
	next, _ := json.Marshal(old)
	if _, err := s.db.ExecContext(ctx, "UPDATE usage_maintenance_receipts SET body=? WHERE session_id=?", string(next), key); err != nil {
		t.Fatal(err)
	}
	if got := read(); got.Attempt != old.Attempt || got.Cleared != "" {
		t.Fatalf("evidence of an earlier clear was read with a later receipt: %+v", got)
	}
	// Going on from there works, and withdrawing the grant removes both.
	last := read()
	cleared.Attempt = last.Attempt
	advance(last, cleared)
	if got := read(); got != cleared {
		t.Fatalf("receipt = %+v, want %+v", got, cleared)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE hub_enrollment SET usage_baseline_policy=0 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM usage_maintenance_receipts").Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("withdrawal left %d rows: %v", rows, err)
	}
}
