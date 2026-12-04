package store

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/identity"
)

// newLongCode stores a code of "owner" in the long form, without a limit of
// time, changed by edit, and returns its row and the code.
func newLongCode(t *testing.T, s *Store, edit func(*InvitationCodeRow)) (InvitationCodeRow, identity.PairingCode) {
	t.Helper()
	for {
		code := identity.NewLongPairingCode()
		r := InvitationCodeRow{ID: NewID(), PairingID: code.PairingID(), CreatorID: "owner", RootID: codeRoot, CreatedAt: 1000}
		if edit != nil {
			edit(&r)
		}
		err := s.InsertInvitationCode(context.Background(), r, code)
		if errors.Is(err, ErrInvitationPairingIDTaken) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		return r, code
	}
}

// A code enrolls Workers of its kind; a code without a kind is private.
func TestInvitationCodeKind(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()

	infra, _ := newCode(t, s, func(r *InvitationCodeRow) { r.CreatorID, r.Kind = "admin", WorkerKindInfrastructure })
	if got := invCodeRow(t, s, infra.ID); got.Kind != WorkerKindInfrastructure {
		t.Fatalf("stored kind = %q", got.Kind)
	}
	res, err := s.EnrollWithCode(ctx, codeEnroll(infra, 1, 1500))
	if err != nil || res.Worker.Kind != WorkerKindInfrastructure || res.Worker.OwnerID != "admin" || !res.Worker.Pending {
		t.Fatalf("infrastructure code = %+v, %v", res, err)
	}
	if stored, err := s.WorkerByID(ctx, res.Worker.ID); err != nil || stored.Kind != WorkerKindInfrastructure {
		t.Errorf("stored Worker = %+v, %v", stored, err)
	}

	plain, _ := newCode(t, s, nil)
	if got := invCodeRow(t, s, plain.ID); got.Kind != WorkerKindPrivate {
		t.Errorf("default kind = %q", got.Kind)
	}
	if res, err := s.EnrollWithCode(ctx, codeEnroll(plain, 2, 1500)); err != nil || res.Worker.Kind != WorkerKindPrivate {
		t.Errorf("private code = %+v, %v", res, err)
	}

	// A kind the table does not know is not stored.
	code := identity.NewPairingCode()
	bad := InvitationCodeRow{ID: NewID(), PairingID: code.PairingID(), CreatorID: "owner", RootID: codeRoot, CreatedAt: 1, Kind: "shared"}
	if err := s.InsertInvitationCode(ctx, bad, code); err == nil {
		t.Error("an unknown kind was accepted")
	}
	if _, err := s.InvitationCodeByID(ctx, bad.ID); !errors.Is(err, ErrInvitationNotFound) {
		t.Errorf("a code of an unknown kind was stored: %v", err)
	}
}

// A code with several uses enrolls one new Worker per use, binds no key, and
// once used up answers only a key that is already a Worker, for 24 hours
// after its last use.
func TestInvitationCodeUses(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	r, code := newLongCode(t, s, func(r *InvitationCodeRow) { r.MaxUses, r.WorkerName = 3, "build-box" })
	if got := invCodeRow(t, s, r.ID); got.MaxUses != 3 || got.Uses != 0 || got.WrongGuesses != 0 || !got.Sealed {
		t.Fatalf("new row = %+v", got)
	}
	if open, err := s.InvitationCodeSecret(ctx, r.ID); err != nil || open.Canonical() != code.Canonical() || len(open.Canonical()) != 12 {
		t.Fatalf("secret of a long code = %v, %v", open, err)
	}

	var workers []WorkerRow
	for i, key := range []byte{1, 2, 3} {
		now := int64(1500 + 100*i)
		res, err := s.EnrollWithCode(ctx, codeEnroll(r, key, now))
		if err != nil || res.Existing {
			t.Fatalf("use %d = %+v, %v", i+1, res, err)
		}
		got := invCodeRow(t, s, r.ID)
		if got.Uses != i+1 || got.UsedAt != now || got.UsedByWorkerPub != nil || got.UsedByWorkerID != "" || !got.Sealed {
			t.Errorf("after use %d: %+v", i+1, got)
		}
		workers = append(workers, res.Worker)
		if i == 0 {
			// A key that is a Worker gets its row back and consumes nothing.
			again, err := s.EnrollWithCode(ctx, codeEnroll(r, key, now+1))
			if err != nil || !again.Existing || again.Worker.ID != res.Worker.ID {
				t.Fatalf("retry with uses left = %+v, %v", again, err)
			}
			if got := invCodeRow(t, s, r.ID); got.Uses != 1 || got.UsedAt != now {
				t.Errorf("the retry consumed a use: %+v", got)
			}
		}
	}
	if !strings.HasSuffix(workers[0].Name, "build-box") || !strings.HasSuffix(workers[1].Name, "build-box-2") ||
		!strings.HasSuffix(workers[2].Name, "build-box-3") {
		t.Errorf("names = %q %q %q", workers[0].Name, workers[1].Name, workers[2].Name)
	}

	// Used up: a new key is refused and consumes nothing, before the exchange
	// and at the enrollment.
	const last = 1700
	if _, err := s.CheckInvitationCode(ctx, r.PairingID, pub(4), codeRoot, last+1); !errors.Is(err, ErrInvitationExhausted) {
		t.Errorf("check, new key on a used-up code: %v", err)
	}
	if _, err := s.EnrollWithCode(ctx, codeEnroll(r, 4, last+1)); !errors.Is(err, ErrInvitationExhausted) {
		t.Errorf("new key on a used-up code: %v", err)
	}
	noWorker(t, s, 4)

	// A key that is already a Worker is answered for 24 hours after the last
	// use, then refused; the sealed value is erased then.
	end := last + CodeCommitLife.Milliseconds()
	if _, err := s.CheckInvitationCode(ctx, r.PairingID, pub(2), codeRoot, end-1); err != nil {
		t.Errorf("check, Worker key within the 24 hours: %v", err)
	}
	if res, err := s.EnrollWithCode(ctx, codeEnroll(r, 2, end-1)); err != nil || !res.Existing || res.Worker.ID != workers[1].ID {
		t.Errorf("Worker key within the 24 hours = %+v, %v", res, err)
	}
	if n, err := s.EraseSpentInvitationCodes(ctx, end-1, 0); err != nil || n != 0 {
		t.Errorf("erased %d, %v before the end of the commit record", n, err)
	}
	if _, err := s.CheckInvitationCode(ctx, r.PairingID, pub(2), codeRoot, end); !errors.Is(err, ErrInvitationExpired) {
		t.Errorf("check, Worker key after the 24 hours: %v", err)
	}
	if _, err := s.EnrollWithCode(ctx, codeEnroll(r, 2, end)); !errors.Is(err, ErrInvitationExpired) {
		t.Errorf("Worker key after the 24 hours: %v", err)
	}
	if n, err := s.EraseSpentInvitationCodes(ctx, end, 0); err != nil || n != 1 {
		t.Errorf("erased %d, %v at the end of the commit record", n, err)
	}
	if got := invCodeRow(t, s, r.ID); got.Sealed || got.Uses != 3 || got.UsedAt != last {
		t.Errorf("row after the erase = %+v", got)
	}

	// A code with uses left keeps its sealed value, also long after a use.
	left, _ := newLongCode(t, s, func(r *InvitationCodeRow) { r.MaxUses = 2 })
	if _, err := s.EnrollWithCode(ctx, codeEnroll(left, 5, 1500)); err != nil {
		t.Fatal(err)
	}
	far := 1500 + 2*CodeCommitLife.Milliseconds()
	if n, err := s.EraseSpentInvitationCodes(ctx, far, 0); err != nil || n != 0 {
		t.Errorf("erased %d, %v with uses left", n, err)
	}
	if res, err := s.EnrollWithCode(ctx, codeEnroll(left, 6, far)); err != nil || res.Existing {
		t.Errorf("second use long after the first = %+v, %v", res, err)
	}
	if got := invCodeRow(t, s, left.ID); got.Uses != 2 || got.UsedAt != far || !got.Sealed {
		t.Errorf("row after the second use = %+v", got)
	}
}

func TestInvitationCodeUsesInsertAndSchemaChecks(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	code := identity.NewLongPairingCode()
	neg := InvitationCodeRow{ID: NewID(), PairingID: code.PairingID(), CreatorID: "owner", RootID: codeRoot, CreatedAt: 1, MaxUses: -1}
	if err := s.InsertInvitationCode(ctx, neg, code); err == nil {
		t.Error("a negative number of uses was accepted")
	}
	// A repair code has one use.
	repair := InvitationCodeRow{ID: NewID(), PairingID: code.PairingID(), CreatorID: "owner", RootID: codeRoot, CreatedAt: 1, MaxUses: 2}
	if err := s.InsertRepairInvitationCode(ctx, repair, code, "w-any"); err == nil || errors.Is(err, ErrWorkerNotFound) {
		t.Errorf("a repair code with several uses: %v", err)
	}
	// A code with one use stores 1 when none is given.
	one, _ := newCode(t, s, nil)
	if got := invCodeRow(t, s, one.ID); got.MaxUses != 1 || got.Uses != 0 {
		t.Errorf("default uses = %+v", got)
	}

	// The table binds a key only to a used code with one use.
	many, _ := newLongCode(t, s, func(r *InvitationCodeRow) { r.MaxUses = 2 })
	if _, err := s.db.Exec(`UPDATE invitation_codes SET uses = 1, used_at = 1, used_by_worker_pub = ? WHERE id = ?`, pub(1), many.ID); err == nil {
		t.Error("a code with several uses was bound to a key")
	}
	if _, err := s.db.Exec(`UPDATE invitation_codes SET uses = 1, used_at = 1 WHERE id = ?`, one.ID); err == nil {
		t.Error("a used code with one use has no key")
	}
	if _, err := s.db.Exec(`UPDATE invitation_codes SET uses = 1, used_at = 1 WHERE id = ?`, many.ID); err != nil {
		t.Errorf("a used code with several uses: %v", err)
	}
}

// Workers racing on a code with three uses: exactly three are enrolled.
func TestInvitationCodeUsesRacingEnrollments(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	r, _ := newLongCode(t, s, func(r *InvitationCodeRow) { r.MaxUses = 3 })
	const n = 8
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		ok   int
		errs []error
	)
	for i := range n {
		wg.Add(1)
		go func(key byte) {
			defer wg.Done()
			_, err := s.EnrollWithCode(ctx, codeEnroll(r, key, 1200))
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ok++
			} else {
				errs = append(errs, err)
			}
		}(byte(40 + i))
	}
	wg.Wait()
	if ok != 3 {
		t.Fatalf("%d enrollments succeeded, want 3 (%v)", ok, errs)
	}
	for _, err := range errs {
		if !errors.Is(err, ErrInvitationExhausted) {
			t.Errorf("loser: %v", err)
		}
	}
	if got := invCodeRow(t, s, r.ID); got.Uses != 3 {
		t.Errorf("uses = %d", got.Uses)
	}
}

// Wrong guesses are counted; the guess that makes 1000 retires the code and
// erases its sealed value.
func TestInvitationCodeUsesWrongGuesses(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	r, _ := newLongCode(t, s, func(r *InvitationCodeRow) { r.MaxUses = 10 })
	if retired, err := s.CountWrongGuess(ctx, r.ID, 1100); err != nil || retired {
		t.Fatalf("first guess: retired %v, %v", retired, err)
	}
	if got := invCodeRow(t, s, r.ID); got.WrongGuesses != 1 || got.RetiredAt != 0 || !got.Sealed {
		t.Errorf("after one guess = %+v", got)
	}
	if _, err := s.CheckInvitationCode(ctx, r.PairingID, pub(1), codeRoot, 1150); err != nil {
		t.Errorf("a counted code is still live: %v", err)
	}
	if _, err := s.db.Exec(`UPDATE invitation_codes SET wrong_guesses = ? WHERE id = ?`, MaxCodeWrongGuesses-2, r.ID); err != nil {
		t.Fatal(err)
	}
	if retired, err := s.CountWrongGuess(ctx, r.ID, 1200); err != nil || retired {
		t.Fatalf("guess %d: retired %v, %v", MaxCodeWrongGuesses-1, retired, err)
	}
	if retired, err := s.CountWrongGuess(ctx, r.ID, 1300); err != nil || !retired {
		t.Fatalf("guess %d: retired %v, %v", MaxCodeWrongGuesses, retired, err)
	}
	if got := invCodeRow(t, s, r.ID); got.WrongGuesses != MaxCodeWrongGuesses || got.RetiredAt != 1300 || got.Sealed {
		t.Errorf("after the last guess = %+v", got)
	}
	if _, err := s.EnrollWithCode(ctx, codeEnroll(r, 1, 1400)); !errors.Is(err, ErrInvitationCodeRetired) {
		t.Errorf("a retired code: %v", err)
	}
	noWorker(t, s, 1)
	if _, err := s.CountWrongGuess(ctx, "nope", 1); !errors.Is(err, ErrInvitationNotFound) {
		t.Errorf("unknown id: %v", err)
	}
}
