package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// The Hub's switch is on by default, follows the last choice, refuses an
// unknown Worker, keeps only a valid Worker record and shows both on the
// owner's usage rows.
func TestWorkerHarnessUpdatesSwitchAndRecord(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	workers, _, now := usageFixture(t, s, 0)
	w := workers[0]
	if on, err := s.WorkerHarnessUpdatesEnabled(ctx, w.ID); err != nil || !on {
		t.Fatalf("default = %v, %v", on, err)
	}
	if err := s.SetWorkerHarnessUpdates(ctx, NewID(), false, "someone"); !errors.Is(err, ErrWorkerNotFound) {
		t.Fatalf("unknown Worker: %v", err)
	}
	if err := s.SetWorkerHarnessUpdates(ctx, w.ID, false, w.OwnerID); err != nil {
		t.Fatal(err)
	}
	if on, _ := s.WorkerHarnessUpdatesEnabled(ctx, w.ID); on {
		t.Fatal("the switch did not turn off")
	}
	at := now.UnixMilli()
	bad := ops.HarnessUpdatesResult{Harnesses: []ops.HarnessUpdateState{{Name: "codex", Outcome: "exploded"}}}
	if err := s.RecordWorkerHarnessUpdates(ctx, w.ID, bad, now); err == nil {
		t.Fatal("an invalid record was kept")
	}
	report := ops.HarnessUpdatesResult{LocalEnabled: true, HubEnabled: false, IntervalSecs: 21600, Harnesses: []ops.HarnessUpdateState{
		{Name: "codex", Install: "standalone", Installed: "0.179.0", Previous: "0.178.0", Outcome: ops.HarnessUpdateUpdated, CheckedAt: &at, UpdatedAt: &at}}}
	if err := s.RecordWorkerHarnessUpdates(ctx, w.ID, report, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordWorkerHarnessUpdates(ctx, NewID(), report, now); err != nil {
		t.Fatalf("a record of an unknown Worker must be dropped quietly: %v", err)
	}
	got, err := s.ReadUsage(ctx, workers[:1], w.OwnerID, ops.UsageListArgs{Section: "workers"}, now)
	if err != nil || len(got.Workers) != 1 {
		t.Fatalf("read = %+v, %v", got, err)
	}
	row := got.Workers[0]
	if !row.HarnessUpdatesOff || row.HarnessUpdates == nil || row.HarnessUpdatesAt == nil ||
		row.HarnessUpdates.Harnesses[0].Previous != "0.178.0" || row.HarnessUpdates.Harnesses[0].Installed != "0.179.0" {
		t.Fatalf("usage row = %+v", row)
	}
	if err := s.SetWorkerHarnessUpdates(ctx, w.ID, true, w.OwnerID); err != nil {
		t.Fatal(err)
	}
	if on, _ := s.WorkerHarnessUpdatesEnabled(ctx, w.ID); !on {
		t.Fatal("the switch did not turn on again")
	}
}
