package store

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// CheckInvitationCode is the early refusal of the enroll_code handshake: the
// checks of EnrollWithCode except the tombstone, without a transaction and
// without writing.
func TestInvitationCodeCheckBeforeTheExchange(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	const now = 1200

	ok, _ := newCode(t, s, nil)
	if got, err := s.CheckInvitationCode(ctx, ok.PairingID, pub(1), codeRoot, now); err != nil || got.ID != ok.ID {
		t.Fatalf("a live code = %+v, %v", got, err)
	}

	type refusal struct {
		name string
		code InvitationCodeRow
		key  byte
		root string
		now  int64
		want error
	}
	var cases []refusal
	add := func(name string, edit func(*InvitationCodeRow), after func(InvitationCodeRow), key byte, root string, at int64, want error) {
		r, _ := newCode(t, s, edit)
		if after != nil {
			after(r)
		}
		cases = append(cases, refusal{name, r, key, root, at, want})
	}
	used := func(key byte, at int64) func(InvitationCodeRow) {
		return func(r InvitationCodeRow) {
			if _, err := s.EnrollWithCode(ctx, codeEnroll(r, key, at)); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("revoked", nil, func(r InvitationCodeRow) { _ = s.RevokeInvitationCode(ctx, r.ID, 1100) }, 1, codeRoot, now, ErrInvitationRevoked)
	add("retired", nil, func(r InvitationCodeRow) { _ = s.RetireInvitationCode(ctx, r.ID, 1100) }, 1, codeRoot, now, ErrInvitationCodeRetired)
	add("made under another root", nil, nil, 1, "another-root", now, ErrRootChanged)
	add("expired", nil, nil, 1, codeRoot, 1000+hourMS, ErrInvitationExpired)
	add("used by another key", nil, used(2, 1100), 3, codeRoot, now, ErrInvitationExhausted)
	add("used too long ago", func(r *InvitationCodeRow) { r.ExpiresAt = 0 }, used(4, 1100), 4, codeRoot, 1100+CodeCommitLife.Milliseconds(), ErrInvitationExpired)
	add("repair code of another key", func(r *InvitationCodeRow) { r.BoundWorkerPub = pub(5) }, nil, 6, codeRoot, now, ErrInvitationCodeBound)
	add("creator inactive", func(r *InvitationCodeRow) { r.CreatorID = "u2" }, func(InvitationCodeRow) {
		if _, err := s.db.Exec(`UPDATE users SET active = 0 WHERE id = 'u2'`); err != nil {
			t.Fatal(err)
		}
	}, 1, codeRoot, now, ErrInvitationRevoked)
	add("erased", nil, func(r InvitationCodeRow) {
		if _, err := s.db.Exec(`UPDATE invitation_codes SET code_sealed = NULL WHERE id = ?`, r.ID); err != nil {
			t.Fatal(err)
		}
	}, 1, codeRoot, now, ErrInvitationCodeErased)
	for _, c := range cases {
		before := invCodeRow(t, s, c.code.ID)
		got, err := s.CheckInvitationCode(ctx, c.code.PairingID, pub(c.key), c.root, c.now)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		if got.ID != c.code.ID {
			t.Errorf("%s: the row of the refused code is not returned: %+v", c.name, got)
		}
		if after := invCodeRow(t, s, c.code.ID); after.UsedAt != before.UsedAt || after.RetiredAt != before.RetiredAt || after.Sealed != before.Sealed {
			t.Errorf("%s: the check changed the code: %+v", c.name, after)
		}
	}
	if _, err := s.CheckInvitationCode(ctx, "ZZZZ", pub(1), codeRoot, now); !errors.Is(err, ErrInvitationNotFound) {
		t.Errorf("unknown pairing id: %v", err)
	}

	// The key that used a code passes within the commit record, and the key
	// of a repair code passes.
	mine, _ := newCode(t, s, nil)
	used(7, 1100)(mine)
	if _, err := s.CheckInvitationCode(ctx, mine.PairingID, pub(7), codeRoot, now); err != nil {
		t.Errorf("the key that used the code: %v", err)
	}
	repair, _ := newCode(t, s, func(r *InvitationCodeRow) { r.BoundWorkerPub = pub(8) })
	if _, err := s.CheckInvitationCode(ctx, repair.PairingID, pub(8), codeRoot, now); err != nil {
		t.Errorf("the key of a repair code: %v", err)
	}

	// No tombstone is read: a removed key completes the exchange and is
	// refused by the enrollment, which answers it with the signed revoke.
	if err := s.InsertWorker(ctx, nil, WorkerRow{ID: "w-gone", Pub: pub(9), Name: "gone", OwnerID: "owner", Kind: WorkerKindPrivate, CreatedAt: 900}); err != nil {
		t.Fatal(err)
	}
	if err := s.TombstoneWorker(ctx, "w-gone", "owner", 1000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CheckInvitationCode(ctx, ok.PairingID, pub(9), codeRoot, now); err != nil {
		t.Errorf("a removed key is refused before the exchange: %v", err)
	}
	if _, err := s.EnrollWithCode(ctx, codeEnroll(ok, 9, now)); !errors.Is(err, ErrWorkerTombstoned) {
		t.Errorf("a removed key at the enrollment: %v", err)
	}
}

// openSealedCodeTest is openCodeTest with a sealed Hub identity whose root is
// codeRoot, so that the store can commit a certificate reissue and a rotation.
func openSealedCodeTest(t *testing.T) *Store {
	t.Helper()
	s := openInviteTest(t)
	if err := s.CreateSealedIdentity(context.Background(), HubIdentityRow{Pub: pub(200), Fingerprint: codeRoot, CreatedAt: 1},
		bytes.Repeat([]byte{1}, 32), 1, nil); err != nil {
		t.Fatal(err)
	}
	return s
}

// A rotation retires, in its own transaction, every invitation code that has
// not expired, used or not, also an unlimited one, and erases every sealed
// code; a certificate reissue leaves the codes usable.
func TestInvitationCodeRotationRetiresEveryCode(t *testing.T) {
	s := openSealedCodeTest(t)
	ctx := context.Background()
	cert := bytes.Repeat([]byte{3}, 153)

	unused, _ := newCode(t, s, nil)
	unlimited, _ := newCode(t, s, func(r *InvitationCodeRow) { r.ExpiresAt = 0 })
	used, _ := newCode(t, s, nil)
	if _, err := s.EnrollWithCode(ctx, codeEnroll(used, 1, 1100)); err != nil {
		t.Fatal(err)
	}
	expired, _ := newCode(t, s, func(r *InvitationCodeRow) { r.ExpiresAt = 1100 })
	revoked, _ := newCode(t, s, nil)
	if err := s.RevokeInvitationCode(ctx, revoked.ID, 1100); err != nil {
		t.Fatal(err)
	}

	// A certificate reissue keeps the root: every code stays as it was.
	if err := s.CommitIssuance(ctx, IssuanceParams{ExpectPub: pub(200), Serial: 2, Cert: cert, NowMS: 1150, Op: "reissue"}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []InvitationCodeRow{unused, unlimited, used} {
		if got := invCodeRow(t, s, r.ID); got.RetiredAt != 0 || !got.Sealed {
			t.Errorf("a reissue ended the code %+v", got)
		}
	}
	if _, err := s.CheckInvitationCode(ctx, unused.PairingID, pub(2), codeRoot, 1160); err != nil {
		t.Errorf("an unused code after a reissue: %v", err)
	}

	// The rotation to another root.
	const at = 1200
	if err := s.CommitIssuance(ctx, IssuanceParams{
		ExpectPub: pub(200), ExpectRootSH: bytes.Repeat([]byte{1}, 32), Serial: 3, Cert: cert, NowMS: at, Op: "rotate",
		Rotation: &RotationParams{
			Transition:    TransitionRow{Seq: 1, OldPub: pub(200), NewPub: pub(201), CreatedAt: at, SigByOld: bytes.Repeat([]byte{4}, 64)},
			Identity:      HubIdentityRow{Pub: pub(201), Fingerprint: "new-root", CreatedAt: at},
			NewRootSHA256: bytes.Repeat([]byte{2}, 32),
		},
	}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []InvitationCodeRow{unused, unlimited, used} {
		got := invCodeRow(t, s, r.ID)
		if got.RetiredAt != at || got.Sealed {
			t.Errorf("after the rotation the code is %+v, want retired at %d and erased", got, at)
		}
	}
	// The codes the rotation ended are on the withdrawal list (epic E7).
	ended := map[string]bool{}
	for _, w := range withdrawalsOf(t, s) {
		if w.Kind == WithdrawalInvitationCodeRevoked {
			ended[w.ID] = true
		}
	}
	for _, r := range []InvitationCodeRow{unused, unlimited, used} {
		if !ended[r.ID] {
			t.Errorf("the rotation did not add the code %s to the withdrawal list", r.ID)
		}
	}
	if got := invCodeRow(t, s, used.ID); got.UsedAt != 1100 || !bytes.Equal(got.UsedByWorkerPub, pub(1)) {
		t.Errorf("the rotation changed the use of a code: %+v", got)
	}
	// An expired or a revoked code keeps its state; its sealed value is gone.
	if got := invCodeRow(t, s, expired.ID); got.RetiredAt != 0 || got.Sealed {
		t.Errorf("expired code after the rotation = %+v", got)
	}
	if got := invCodeRow(t, s, revoked.ID); got.RetiredAt != 0 || got.RevokedAt != 1100 || got.Sealed {
		t.Errorf("revoked code after the rotation = %+v", got)
	}
	// Nothing redeems them: neither a new key nor the key that used a code.
	if _, err := s.EnrollWithCode(ctx, codeEnroll(unlimited, 2, at+1)); !errors.Is(err, ErrInvitationCodeRetired) {
		t.Errorf("unlimited code after the rotation: %v", err)
	}
	if _, err := s.EnrollWithCode(ctx, codeEnroll(used, 1, at+1)); !errors.Is(err, ErrInvitationCodeRetired) {
		t.Errorf("the retry of a used code after the rotation: %v", err)
	}
	noWorker(t, s, 2)
	if _, err := s.CheckInvitationCode(ctx, unused.PairingID, pub(3), "new-root", at+1); !errors.Is(err, ErrInvitationCodeRetired) {
		t.Errorf("an unused code after the rotation, checked before the exchange: %v", err)
	}
}
