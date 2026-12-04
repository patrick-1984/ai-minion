package store

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/identity"
)

// repairCode stores a repair code of "owner" for the Worker workerID.
func repairCode(t *testing.T, s *Store, workerID string) (InvitationCodeRow, identity.PairingCode, error) {
	t.Helper()
	for {
		code := identity.NewPairingCode()
		r := InvitationCodeRow{
			ID: NewID(), PairingID: code.PairingID(), CreatorID: "owner", RootID: codeRoot, CreatedAt: 1000, ExpiresAt: 1000 + hourMS,
		}
		err := s.InsertRepairInvitationCode(context.Background(), r, code, workerID)
		if errors.Is(err, ErrInvitationPairingIDTaken) {
			continue
		}
		return r, code, err
	}
}

// TestInvitationOpsRepairCodeIsBoundToTheKeyOfTheRow covers the store side of
// worker_enrollment_reissue (H5): the repair code is bound to the key read
// from the Worker row when it is stored, only for a Worker that enrolled with
// an invitation code and never connected, and only that key redeems it.
func TestInvitationOpsRepairCodeIsBoundToTheKeyOfTheRow(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	// A Worker enrolled with a code whose answer was lost: never connected.
	first, _ := newCode(t, s, nil)
	res, err := s.EnrollWithCode(ctx, codeEnroll(first, 5, 1100))
	if err != nil {
		t.Fatal(err)
	}
	w := res.Worker

	r, _, err := repairCode(t, s, w.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := invCodeRow(t, s, r.ID)
	if !bytes.Equal(got.BoundWorkerPub, pub(5)) || got.CreatorID != "owner" || got.UsedAt != 0 || !got.Sealed {
		t.Fatalf("repair code = %+v", got)
	}
	// Another key is refused and consumes nothing; the key of the row gets
	// its row back and uses the code.
	if _, err := s.EnrollWithCode(ctx, codeEnroll(r, 6, 1200)); !errors.Is(err, ErrInvitationCodeBound) {
		t.Fatalf("another key: %v", err)
	}
	noWorker(t, s, 6)
	again, err := s.EnrollWithCode(ctx, codeEnroll(r, 5, 1300))
	if err != nil || !again.Existing || again.Worker.ID != w.ID {
		t.Fatalf("the key of the row = %+v, %v", again, err)
	}
	if used := invCodeRow(t, s, r.ID); used.UsedAt != 1300 || !bytes.Equal(used.UsedByWorkerPub, pub(5)) {
		t.Errorf("used repair code = %+v", used)
	}
	// A repair code issued after a repair code was used: still a Worker of a
	// code.
	if _, _, err := repairCode(t, s, w.ID); err != nil {
		t.Errorf("second repair code: %v", err)
	}
	// A Worker of a code with several uses, which binds no Worker key, gets
	// one too.
	fleet, _ := newLongCode(t, s, func(r *InvitationCodeRow) { r.MaxUses = 2 })
	many, err := s.EnrollWithCode(ctx, codeEnroll(fleet, 7, 1100))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := repairCode(t, s, many.Worker.ID); err != nil {
		t.Errorf("repair code for a Worker of a code with several uses: %v", err)
	}
}

func TestInvitationOpsRepairCodeRefusals(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	noCode := func(t *testing.T) {
		t.Helper()
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM invitation_codes WHERE bound_worker_pub IS NOT NULL`).Scan(&n); err != nil || n != 0 {
			t.Errorf("repair codes stored = %d, %v", n, err)
		}
	}
	// Unknown Worker.
	if _, _, err := repairCode(t, s, NewID()); !errors.Is(err, ErrWorkerNotFound) {
		t.Errorf("unknown Worker: %v", err)
	}
	// A Worker that did not enroll with a code (a pairing code, a key).
	if err := s.InsertWorker(ctx, nil, worker(NewID(), 7, "owner", "paired")); err != nil {
		t.Fatal(err)
	}
	paired, _ := s.WorkerByPub(ctx, pub(7))
	if _, _, err := repairCode(t, s, paired.ID); !errors.Is(err, ErrRepairNotAllowed) {
		t.Errorf("Worker without a code: %v", err)
	}
	// A Worker that has connected.
	c, _ := newCode(t, s, nil)
	res, err := s.EnrollWithCode(ctx, codeEnroll(c, 8, 1100))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkFirstConnected(ctx, res.Worker.ID, 1200); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repairCode(t, s, res.Worker.ID); !errors.Is(err, ErrRepairNotAllowed) {
		t.Errorf("connected Worker: %v", err)
	}
	// A removed Worker.
	c2, _ := newCode(t, s, nil)
	gone, err := s.EnrollWithCode(ctx, codeEnroll(c2, 9, 1100))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.TombstoneWorker(ctx, gone.Worker.ID, "admin", 1150); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repairCode(t, s, gone.Worker.ID); !errors.Is(err, ErrWorkerNotFound) && !errors.Is(err, ErrRepairNotAllowed) {
		t.Errorf("removed Worker: %v", err)
	}
	noCode(t)

	// A root that is not the recorded one stores nothing.
	c3, _ := newCode(t, s, nil)
	ok, err := s.EnrollWithCode(ctx, codeEnroll(c3, 10, 1100))
	if err != nil {
		t.Fatal(err)
	}
	code := identity.NewPairingCode()
	stale := InvitationCodeRow{ID: NewID(), PairingID: code.PairingID(), CreatorID: "owner", RootID: "another-root", CreatedAt: 1000}
	if err := s.InsertRepairInvitationCode(ctx, stale, code, ok.Worker.ID); !errors.Is(err, ErrRootChanged) {
		t.Errorf("another root: %v", err)
	}
	// The key is read from the row, never taken from the caller.
	bound := InvitationCodeRow{ID: NewID(), PairingID: code.PairingID(), CreatorID: "owner", RootID: codeRoot, CreatedAt: 1000, BoundWorkerPub: pub(11)}
	if err := s.InsertRepairInvitationCode(ctx, bound, code, ok.Worker.ID); err == nil {
		t.Error("a repair code took the key from the caller")
	}
	noCode(t)
}
