package store

import (
	"context"
	"testing"
)

// The access snapshot carries the state of the access model, for the Access
// page.
func TestAccessSnapshotCarriesTheModelState(t *testing.T) {
	ctx := context.Background()
	s, dir := accessFleet(t)
	s.SetAccessOldRules("deferred", ConvertWithdrawn{})
	snap, err := s.AccessSnapshot(ctx)
	if err != nil || snap.Converted || snap.OldRules != "deferred" {
		t.Fatalf("old rules: %+v, %v", snap.OldRules, err)
	}
	s = markConverted(t, s, dir)
	snap, err = s.AccessSnapshot(ctx)
	if err != nil || !snap.Converted || snap.OldRules != "" {
		t.Fatalf("converted: %t %q, %v", snap.Converted, snap.OldRules, err)
	}
}
