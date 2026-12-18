package store

import (
	"context"
	"testing"
)

// The Hub's switch of a previous enrollment never follows the Worker to a
// new one; the record of the checks stays.
func TestHarnessUpdateRecordsAndHubSwitchReset(t *testing.T) {
	ctx := context.Background()
	s, err := OpenContext(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if _, found, err := s.HarnessUpdateRecord(ctx, "hub"); err != nil || found {
		t.Fatalf("fresh store has a hub switch: %v %v", found, err)
	}
	if err := s.SetHarnessUpdateRecord(ctx, "hub", `{"enabled":false}`); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHarnessUpdateRecord(ctx, "codex", `{"outcome":"current"}`); err != nil {
		t.Fatal(err)
	}
	if body, found, err := s.HarnessUpdateRecord(ctx, "hub"); err != nil || !found || body != `{"enabled":false}` {
		t.Fatalf("hub switch = %q %v %v", body, found, err)
	}
	if err := s.SetHarnessUpdateRecord(ctx, "", "x"); err == nil {
		t.Fatal("an empty name was accepted")
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO hub_enrollment (id, hub_pub, pin_seq, worker_id, enrolled_at, updated_at) VALUES (1, zeroblob(32), 0, 'w', 1, 1)`); err != nil {
		t.Fatalf("enrollment fixture: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM hub_enrollment`); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := s.HarnessUpdateRecord(ctx, "hub"); found {
		t.Fatal("the Hub switch survived the removal of the enrollment")
	}
	if _, found, _ := s.HarnessUpdateRecord(ctx, "codex"); !found {
		t.Fatal("the record of the checks was lost")
	}
}
