package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

// applyFixture is the grant fixture with what the invitation and code tests
// need: the active creator "owner" and the recorded Hub root.
func applyFixture(t *testing.T) grantFixture {
	t.Helper()
	f := newGrantFixture(t)
	seedActiveUser(t, f.s, "owner")
	if err := f.s.PutHubIdentity(t.Context(), HubIdentityRow{Pub: pub(200), Fingerprint: codeRoot, CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	return f
}

// dbCopy copies the database of s as a backup does (VACUUM INTO).
func dbCopy(t *testing.T, s *Store) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "copy.db")
	if _, err := s.DB().ExecContext(context.Background(), `VACUUM INTO ?`, p); err != nil {
		t.Fatal(err)
	}
	return p
}

// restoreCopy closes s and puts the copy in place of its database, as a
// restore does: every other file of the data directory, the withdrawal list
// among them, stays. It opens the data directory again.
func restoreCopy(t *testing.T, s *Store, copyPath string) *Store {
	t.Helper()
	dir := s.Dir()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(filepath.Join(dir, DBFile+suffix)); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(copyPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, DBFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func applyWithdrawals(t *testing.T, s *Store) WithdrawalsApplied {
	t.Helper()
	got, err := s.ApplyWithdrawals(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// Every kind withdrawn after the copy of the database is withdrawn again in
// the restored copy: a Worker removed while it had a row in the copy, a
// Worker that was enrolled and removed after the copy (no row: its tombstone
// is inserted and its key cannot enroll again), an API key, a grant, an
// invitation key and a code revoked, a one-time key and a code used. The list
// itself is not changed, and a second run changes nothing.
func TestWithdrawalsApplyEachKind(t *testing.T) {
	f := applyFixture(t)
	s := f.s
	ctx := t.Context()
	removed := worker(NewID(), 10, "alice", "removed")
	if err := s.InsertWorker(ctx, nil, removed); err != nil {
		t.Fatal(err)
	}
	bound, key := sampleKey("root", 60, 1), sampleKey("root", 61, 2)
	bound.BoundWorkerID = removed.ID
	for _, k := range []APIKeyRow{bound, key} {
		if err := s.CreateAPIKey(ctx, k, nil); err != nil {
			t.Fatal(err)
		}
	}
	g := f.put(t, f.ownerGrant("boss"))
	inv, once := inviteRow("owner", InvitationReusable, 0, 7), inviteRow("owner", InvitationOneTime, 0, 8)
	for _, r := range []InvitationRow{inv, once} {
		if err := s.InsertInvitation(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	revokedCode, _ := newCode(t, s, nil)
	two, _ := newLongCode(t, s, func(r *InvitationCodeRow) { r.MaxUses = 2 })
	copyPath := dbCopy(t, s)

	late := worker(NewID(), 11, "alice", "late")
	if err := s.InsertWorker(ctx, nil, late); err != nil {
		t.Fatal(err)
	}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := s.RevokeAPIKeysBoundToWorker(ctx, tx, removed.ID, 500); err != nil {
			return err
		}
		return s.TombstoneWorkerTx(ctx, tx, removed.ID, "alice", 500)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.TombstoneWorker(ctx, late.ID, "alice", 510); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RevokeAPIKey(ctx, key.ID, 520, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RevokeSessionGrant(ctx, g.ID, g.Revision, GrantWrite{}); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeInvitation(ctx, inv.ID, 530); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnrollWithInvitation(ctx, enrollParams(once, 20, "pi", 1500)); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeInvitationCode(ctx, revokedCode.ID, 540); err != nil {
		t.Fatal(err)
	}
	for i, k := range []byte{21, 22} {
		if _, err := s.EnrollWithCode(ctx, codeEnroll(two, k, 1500+int64(i))); err != nil {
			t.Fatal(err)
		}
	}
	lines := withdrawalsOf(t, s)

	r := restoreCopy(t, s, copyPath)
	if _, err := r.WorkerByID(ctx, removed.ID); err != nil {
		t.Fatalf("the copy has no row of the removed Worker: %v", err)
	}
	got := applyWithdrawals(t, r)
	want := map[string]int{
		WithdrawalWorkerRemoved: 2, WithdrawalAPIKeyRevoked: 2, WithdrawalGrantRevoked: 1, WithdrawalInvitationKeyRevoked: 1,
		WithdrawalInvitationKeyUsed: 1, WithdrawalInvitationCodeRevoked: 1, WithdrawalInvitationCodeUsed: 2,
	}
	if !reflect.DeepEqual(got.Applied, want) || got.Added != 0 {
		t.Fatalf("applied = %+v, want %v and nothing added", got, want)
	}

	if _, err := r.WorkerByID(ctx, removed.ID); !errors.Is(err, ErrWorkerNotFound) {
		t.Errorf("the removed Worker has a row: %v", err)
	}
	if ts, err := r.TombstoneByPub(ctx, removed.Pub); err != nil || ts.WorkerID != removed.ID || ts.Name != "removed" || ts.OwnerID != "alice" {
		t.Errorf("tombstone of the removed Worker = %+v, %v", ts, err)
	}
	if ts, err := r.TombstoneByPub(ctx, late.Pub); err != nil || ts.WorkerID != late.ID || ts.RemovedAt != 510 {
		t.Errorf("tombstone of the Worker enrolled after the copy = %+v, %v", ts, err)
	}
	again := inviteRow("owner", InvitationReusable, 0, 9)
	if err := r.InsertInvitation(ctx, again); err != nil {
		t.Fatal(err)
	}
	if _, err := r.EnrollWithInvitation(ctx, enrollParams(again, 11, "late", 2000)); !errors.Is(err, ErrWorkerTombstoned) {
		t.Errorf("the key of the Worker removed after the copy enrolled again: %v", err)
	}
	for id, at := range map[string]int64{bound.ID: 500, key.ID: 520} {
		if k, err := r.APIKeyByID(ctx, id); err != nil || k.RevokedAt != at {
			t.Errorf("API key %s = revoked at %d, %v; want %d", id, k.RevokedAt, err, at)
		}
	}
	if _, err := r.SessionGrant(ctx, g.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("the revoked grant is back: %v", err)
	}
	if k, err := r.InvitationByID(ctx, inv.ID); err != nil || !k.Revoked {
		t.Errorf("invitation key = %+v, %v", k, err)
	}
	if k, err := r.InvitationByID(ctx, once.ID); err != nil || k.Uses != 1 {
		t.Errorf("one-time key = %+v, %v", k, err)
	}
	if c := invCodeRow(t, r, revokedCode.ID); c.RevokedAt != 540 || c.Sealed {
		t.Errorf("revoked code = %+v", c)
	}
	if c := invCodeRow(t, r, two.ID); c.Uses != 2 || c.Sealed {
		t.Errorf("used code = %+v", c)
	}
	if _, err := r.EnrollWithCode(ctx, codeEnroll(two, 23, 1600)); err == nil {
		t.Error("a used-up code enrolled a third Worker")
	}

	if after := withdrawalsOf(t, r); !reflect.DeepEqual(after, lines) {
		t.Errorf("the list changed:\n%+v\nwant\n%+v", after, lines)
	}
	if got := applyWithdrawals(t, r); got.Total() != 0 || got.Added != 0 {
		t.Errorf("second run = %+v, want nothing", got)
	}
	if after := withdrawalsOf(t, r); !reflect.DeepEqual(after, lines) {
		t.Errorf("the second run changed the list: %+v", after)
	}
}

// A line whose Worker row is still in the database removes it as the removal
// does: its bound API keys are revoked and its trust rows deleted. The
// revocation of a bound key that the list lacked is added to it.
func TestWithdrawalsApplyRemovesAWorkerRowLikeTheRemoval(t *testing.T) {
	s, owner := keyFixture(t)
	ctx := context.Background()
	w := worker(NewID(), 1, owner, "pi")
	if err := s.InsertWorker(ctx, nil, w); err != nil {
		t.Fatal(err)
	}
	k := sampleKey(owner, 70, 1)
	k.BoundWorkerID = w.ID
	if err := s.CreateAPIKey(ctx, k, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.PutTrust(ctx, TrustRow{ReceiverID: owner, WorkerID: w.ID, CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.appendWithdrawals(Withdrawal{Kind: WithdrawalWorkerRemoved, ID: w.ID, WorkerPub: w.Pub, At: withdrawalAt(900)}); err != nil {
		t.Fatal(err)
	}
	got := applyWithdrawals(t, s)
	if got.Applied[WithdrawalWorkerRemoved] != 1 || got.Total() != 1 || got.Added != 1 {
		t.Fatalf("applied = %+v", got)
	}
	if _, err := s.WorkerByID(ctx, w.ID); !errors.Is(err, ErrWorkerNotFound) {
		t.Errorf("the Worker has a row: %v", err)
	}
	if ts, err := s.TombstoneByPub(ctx, w.Pub); err != nil || ts.WorkerID != w.ID || ts.RemovedAt != 900 {
		t.Errorf("tombstone = %+v, %v", ts, err)
	}
	if got, _ := s.APIKeyByID(ctx, k.ID); got.RevokedAt != 900 {
		t.Errorf("bound key revoked at %d, want 900", got.RevokedAt)
	}
	if ok, err := s.HasTrust(ctx, owner, w.ID, ""); err != nil || ok {
		t.Errorf("trust row = %v, %v", ok, err)
	}
	wantWithdrawal(t, lastWithdrawal(t, s, 2), WithdrawalAPIKeyRevoked, k.ID, 0, 900)
}

// Lines of objects the database does not know change nothing, nor do a line
// of an unknown kind and a removal without a valid key; they stay in the list.
func TestWithdrawalsApplySkipsUnknownObjects(t *testing.T) {
	s := openTest(t)
	ws := []Withdrawal{
		{Kind: WithdrawalAPIKeyRevoked, ID: NewID(), At: withdrawalAt(1)},
		{Kind: WithdrawalGrantRevoked, ID: NewID(), At: withdrawalAt(1)},
		{Kind: WithdrawalInvitationKeyRevoked, ID: NewID(), At: withdrawalAt(1)},
		{Kind: WithdrawalInvitationKeyUsed, ID: NewID(), Uses: 1, At: withdrawalAt(1)},
		{Kind: WithdrawalInvitationCodeRevoked, ID: NewID(), At: withdrawalAt(1)},
		{Kind: WithdrawalInvitationCodeUsed, ID: NewID(), Uses: 3, At: withdrawalAt(1)},
		{Kind: WithdrawalWorkerRemoved, ID: NewID(), WorkerPub: []byte{1, 2}, At: withdrawalAt(1)},
		{Kind: "something_new", ID: NewID(), At: withdrawalAt(1)},
	}
	if err := s.appendWithdrawals(ws...); err != nil {
		t.Fatal(err)
	}
	lines := withdrawalsOf(t, s)
	if got := applyWithdrawals(t, s); got.Total() != 0 || got.Added != 0 {
		t.Fatalf("applied = %+v, want nothing", got)
	}
	if after := withdrawalsOf(t, s); !reflect.DeepEqual(after, lines) {
		t.Errorf("the list changed: %+v", after)
	}
}

// A list that is missing is built from the database: its tombstones, revoked
// API keys, invitation keys and codes, the uses of one-time keys and codes,
// and the grants its audit log records as revoked (a refused revocation is
// not one). A second run adds nothing.
func TestWithdrawalsApplyBuildsAMissingList(t *testing.T) {
	f := applyFixture(t)
	s := f.s
	ctx := t.Context()
	w := worker(NewID(), 10, "alice", "gone")
	if err := s.InsertWorker(ctx, nil, w); err != nil {
		t.Fatal(err)
	}
	key := sampleKey("root", 61, 2)
	if err := s.CreateAPIKey(ctx, key, nil); err != nil {
		t.Fatal(err)
	}
	g, kept := f.put(t, f.ownerGrant("boss")), f.put(t, f.ownerGrant("other"))
	inv, once := inviteRow("owner", InvitationReusable, 0, 7), inviteRow("owner", InvitationOneTime, 0, 8)
	for _, r := range []InvitationRow{inv, once} {
		if err := s.InsertInvitation(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	revokedCode, _ := newCode(t, s, nil)
	usedCode, _ := newCode(t, s, nil)

	if err := s.TombstoneWorker(ctx, w.ID, "alice", 500); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RevokeAPIKey(ctx, key.ID, 520, nil); err != nil {
		t.Fatal(err)
	}
	revokeAudit := GrantWrite{ActorID: "alice", Audit: func(_ *SessionGrantRow, g SessionGrantRow) (AuditRow, error) {
		return AuditRow{TS: 525, Actor: "alice", Action: AuditActionGrantRevoke, Target: g.TargetWorkerID + ":*", Outcome: "success", GrantID: g.ID}, nil
	}}
	if _, err := s.RevokeSessionGrant(ctx, g.ID, g.Revision, revokeAudit); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertAudit(ctx, nil, AuditRow{ID: NewID(), TS: 526, Actor: "bob", Action: AuditActionGrantRevoke, Outcome: "denied", GrantID: kept.ID}); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeInvitation(ctx, inv.ID, 530); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnrollWithInvitation(ctx, enrollParams(once, 20, "pi", 1500)); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeInvitationCode(ctx, revokedCode.ID, 540); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnrollWithCode(ctx, codeEnroll(usedCode, 21, 1550)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(s.Dir(), WithdrawalsFile)); err != nil {
		t.Fatal(err)
	}

	got := applyWithdrawals(t, s)
	if got.Total() != 0 || got.Added != 7 {
		t.Fatalf("applied = %+v, want 7 added", got)
	}
	byKind := map[string]Withdrawal{}
	for _, l := range withdrawalsOf(t, s) {
		if _, dup := byKind[l.Kind]; dup {
			t.Errorf("two lines of kind %s", l.Kind)
		}
		byKind[l.Kind] = l
	}
	wantWithdrawal(t, byKind[WithdrawalWorkerRemoved], WithdrawalWorkerRemoved, w.ID, 0, 500)
	wantWithdrawal(t, byKind[WithdrawalAPIKeyRevoked], WithdrawalAPIKeyRevoked, key.ID, 0, 520)
	wantWithdrawal(t, byKind[WithdrawalGrantRevoked], WithdrawalGrantRevoked, g.ID, 0, 525)
	wantWithdrawal(t, byKind[WithdrawalInvitationKeyRevoked], WithdrawalInvitationKeyRevoked, inv.ID, 0, 530)
	if l := byKind[WithdrawalInvitationKeyUsed]; l.ID != once.ID || l.Uses != 1 {
		t.Errorf("use of the one-time key = %+v", l)
	}
	wantWithdrawal(t, byKind[WithdrawalInvitationCodeRevoked], WithdrawalInvitationCodeRevoked, revokedCode.ID, 0, 540)
	wantWithdrawal(t, byKind[WithdrawalInvitationCodeUsed], WithdrawalInvitationCodeUsed, usedCode.ID, 1, 1550)
	if string(byKind[WithdrawalWorkerRemoved].WorkerPub) != string(w.Pub) {
		t.Errorf("the removal line lacks the key: %+v", byKind[WithdrawalWorkerRemoved])
	}
	if got := applyWithdrawals(t, s); got.Total() != 0 || got.Added != 0 {
		t.Errorf("second run = %+v, want nothing", got)
	}
}

// On an older schema (v0.26.0, before migration 0046) the kinds whose table
// it has are applied and the lines of invitation codes are skipped.
func TestWithdrawalsApplyOlderSchema(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, WithMigrations(subsetMigrations(t, "0046"), migrationsDir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ctx := context.Background()
	p := seedParams("admin")
	if _, err := s.SeedAdmin(ctx, p); err != nil {
		t.Fatal(err)
	}
	// The key is written and read with the columns of that schema: the store
	// code of this build also writes the columns of later migrations (0048).
	key := sampleKey(p.User.ID, 80, 1)
	if _, err := s.db.ExecContext(ctx, `INSERT INTO api_keys (id, owner_id, name, hash, hint, actions, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		key.ID, key.OwnerID, key.Name, key.Hash, key.Hint, strings.Join(key.Actions, ","), key.CreatedAt); err != nil {
		t.Fatal(err)
	}
	if err := s.appendWithdrawals(
		Withdrawal{Kind: WithdrawalAPIKeyRevoked, ID: key.ID, At: withdrawalAt(600)},
		Withdrawal{Kind: WithdrawalInvitationCodeRevoked, ID: NewID(), At: withdrawalAt(600)},
		Withdrawal{Kind: WithdrawalInvitationCodeUsed, ID: NewID(), Uses: 1, At: withdrawalAt(600)},
	); err != nil {
		t.Fatal(err)
	}
	got := applyWithdrawals(t, s)
	if got.Total() != 1 || got.Applied[WithdrawalAPIKeyRevoked] != 1 || got.Added != 0 {
		t.Fatalf("applied = %+v", got)
	}
	var revoked int64
	if err := s.db.QueryRowContext(ctx, `SELECT revoked_at FROM api_keys WHERE id = ?`, key.ID).Scan(&revoked); err != nil || revoked != 600 {
		t.Errorf("key revoked at %d (%v), want 600", revoked, err)
	}
}

// A withdrawal whose line was written and whose transaction did not commit
// is completed by the next run, which the next Hub start makes.
func TestWithdrawalsApplyCompletesAWithdrawalThatDidNotCommit(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	w := worker(NewID(), 1, "u1", "pi")
	if err := s.InsertWorker(ctx, nil, w); err != nil {
		t.Fatal(err)
	}
	stopped := errors.New("the commit did not happen")
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if err := s.TombstoneWorkerTx(ctx, tx, w.ID, "u1", 5000); err != nil {
			return err
		}
		return stopped
	})
	if !errors.Is(err, stopped) {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.WorkerByID(ctx, w.ID); err != nil {
		t.Fatalf("the Worker is gone before the run: %v", err)
	}
	lastWithdrawal(t, s, 1)
	if got := applyWithdrawals(t, s); got.Applied[WithdrawalWorkerRemoved] != 1 || got.Added != 0 {
		t.Fatalf("applied = %+v", got)
	}
	if _, err := s.WorkerByID(ctx, w.ID); !errors.Is(err, ErrWorkerNotFound) {
		t.Errorf("the Worker has a row: %v", err)
	}
	if ts, err := s.TombstoneByPub(ctx, w.Pub); err != nil || ts.RemovedAt != 5000 {
		t.Errorf("tombstone = %+v, %v", ts, err)
	}
}

// A revoked infrastructure key file stays revoked after a restore of a copy
// from before the first load of the file: the restored database knows no row
// of it, the next load creates one under a new id, and the list, which names
// the secret of the key, revokes it at once. A rotation that revokes the key
// names it the same way, and so does a list rebuilt from the database.
func TestWithdrawalsInfraKeyRevokedBeforeTheCopyLoadedIt(t *testing.T) {
	ctx := context.Background()
	s := openInviteTest(t)
	hash := bytes.Repeat([]byte{7}, 32)
	before := dbCopy(t, s)
	row, err := s.EnsureInfraKey(ctx, hash, 0, 1_000)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeInvitation(ctx, row.ID, 2_000); err != nil {
		t.Fatal(err)
	}
	list, err := ReadWithdrawals(s.Dir())
	if err != nil || len(list) != 1 || list[0].InfraKey != InfraKeyRef(hash) || list[0].ID != row.ID {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	if strings.Contains(string(mustRead(t, filepath.Join(s.Dir(), WithdrawalsFile))), hex.EncodeToString(hash)) {
		t.Error("the list holds the secret hash")
	}

	r := restoreCopy(t, s, before)
	applyWithdrawals(t, r)
	again, err := r.EnsureInfraKey(ctx, hash, 0, 3_000)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID == row.ID || !again.Revoked {
		t.Fatalf("reloaded key = %+v, want a new id, revoked", again)
	}
	p := EnrollParams{SecretHash: hash, Infra: true, OwnerID: "owner", Pub: pub(1), Name: "edge", WorkerID: NewID(), Now: 4_000}
	if _, err := r.EnrollWithInvitation(ctx, p); !errors.Is(err, ErrInvitationRevoked) {
		t.Errorf("enroll with the revoked key: %v", err)
	}
	// The row under its new id is on the list too; a second apply changes
	// nothing.
	if got := applyWithdrawals(t, r); got.Total() != 0 || got.Added != 0 {
		t.Errorf("second apply = %+v", got)
	}

	// A row loaded before the list reached the database (the list of a later
	// revocation) is revoked by the apply.
	other := bytes.Repeat([]byte{8}, 32)
	if _, err := r.EnsureInfraKey(ctx, other, 0, 5_000); err != nil {
		t.Fatal(err)
	}
	if err := r.appendWithdrawals(Withdrawal{Kind: WithdrawalInvitationKeyRevoked, ID: NewID(), InfraKey: InfraKeyRef(other), At: withdrawalAt(5_500)}); err != nil {
		t.Fatal(err)
	}
	if got := applyWithdrawals(t, r); got.Applied[WithdrawalInvitationKeyRevoked] != 1 {
		t.Errorf("apply by secret = %+v", got)
	}
	if k, _ := r.EnsureInfraKey(ctx, other, 0, 6_000); !k.Revoked {
		t.Errorf("key revoked by its secret = %+v", k)
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A code that a rotation retired stays withdrawn after a restore of a copy
// from before the rotation into the same data directory, also when the list
// is missing: the withdrawals of the database being replaced are kept, and a
// retired code is one of them.
func TestWithdrawalsKeepARetiredCode(t *testing.T) {
	ctx := context.Background()
	s := openCodeTest(t)
	r, _ := newCode(t, s, func(r *InvitationCodeRow) { r.ExpiresAt = 0 })
	before := dbCopy(t, s)
	if err := s.Tx(ctx, func(tx *sql.Tx) error { return retireInvitationCodes(ctx, tx, 2_000) }); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(s.Dir(), WithdrawalsFile))
	if n, err := KeepWithdrawals(ctx, s.Dir()); err != nil || n != 1 {
		t.Fatalf("kept %d, %v", n, err)
	}
	restored := restoreCopy(t, s, before)
	if got := applyWithdrawals(t, restored); got.Applied[WithdrawalInvitationCodeRevoked] != 1 {
		t.Errorf("apply = %+v", got)
	}
	if got := invCodeRow(t, restored, r.ID); got.RevokedAt == 0 && got.RetiredAt == 0 {
		t.Errorf("the retired code is live again: %+v", got)
	}
}

// replayedRemoval leaves a removal of a new Worker by "u1" in the withdrawal
// list of s whose transaction did not commit: the replay owes its success
// audit record "audit-rm".
func replayedRemoval(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	w := worker(NewID(), 1, "u1", "pi")
	if err := s.InsertWorker(ctx, nil, w); err != nil {
		t.Fatal(err)
	}
	stopped := errors.New("the commit did not happen")
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if err := s.TombstoneWorkerByTx(ctx, tx, w.ID, 5000, WorkerRemoval{By: "u1", AuditID: "audit-rm"}); err != nil {
			return err
		}
		return stopped
	})
	if !errors.Is(err, stopped) {
		t.Fatalf("err = %v", err)
	}
}

// removalExports counts what an audit observer set on s receives of the
// replayed removal record.
func removalExports(s *Store) *atomic.Int32 {
	var n atomic.Int32
	s.SetAuditObserver(func(_ context.Context, row AuditRow) {
		if row.ID == "audit-rm" {
			n.Add(1)
		}
	})
	return &n
}

// v030 gate #7, e9 followups-2 #12: the audit record of a removal that a
// replay restores reaches the audit observer exactly once: at once when the
// observer is set, and from a later process when it is not (the replay of
// "minion hub restore", whose store closes before the Hub starts).
func TestWithdrawalsReplayedRemovalAuditIsExportedOnce(t *testing.T) {
	t.Run("observer set", func(t *testing.T) {
		s := openTest(t)
		replayedRemoval(t, s)
		n := removalExports(s)
		applyWithdrawals(t, s)
		applyWithdrawals(t, s)
		removalExports(s) // a second observer finds nothing left
		if got := n.Load(); got != 1 {
			t.Fatalf("the replayed removal reached the observer %d times, want 1", got)
		}
	})
	t.Run("no observer, then a reopen", func(t *testing.T) {
		s := openTest(t)
		dir := s.Dir()
		replayedRemoval(t, s)
		applyWithdrawals(t, s)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		for i, want := range []int32{1, 0} {
			r, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			n := removalExports(r)
			applyWithdrawals(t, r)
			if got := n.Load(); got != want {
				t.Fatalf("open %d: the replayed removal reached the observer %d times, want %d", i+1, got, want)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// e9 followups-2 #11: two attempts to remove one Worker, the first of which
// did not commit; a database restored from before both gets the removal of
// the second attempt, with its actor and audit record, not the first one's.
func TestWithdrawalsReplayAttributesTheRemovalToTheLastAttempt(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	w := worker(NewID(), 1, "u1", "pi")
	if err := s.InsertWorker(ctx, nil, w); err != nil {
		t.Fatal(err)
	}
	copyPath := dbCopy(t, s)
	stopped := errors.New("the commit did not happen")
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if err := s.TombstoneWorkerByTx(ctx, tx, w.ID, 5000, WorkerRemoval{By: "first", AuditID: "audit-first"}); err != nil {
			return err
		}
		return stopped
	})
	if !errors.Is(err, stopped) {
		t.Fatalf("err = %v", err)
	}
	if err := s.Tx(ctx, func(tx *sql.Tx) error {
		if err := s.TombstoneWorkerByTx(ctx, tx, w.ID, 6000, WorkerRemoval{By: "second", AuditID: "audit-second"}); err != nil {
			return err
		}
		return s.InsertAudit(ctx, tx, AuditRow{ID: "audit-second", TS: 6000, Actor: "second", Action: AuditActionWorkerRemove, Target: w.ID, Outcome: "ok"})
	}); err != nil {
		t.Fatal(err)
	}
	r := restoreCopy(t, s, copyPath)
	applyWithdrawals(t, r)
	var by string
	var at int64
	if err := r.DB().QueryRowContext(ctx, `SELECT removed_by, removed_at FROM worker_tombstones WHERE worker_pub = ?`, w.Pub).Scan(&by, &at); err != nil || by != "second" || at != 6000 {
		t.Fatalf("tombstone removed_by %q at %d, %v; want second at 6000", by, at, err)
	}
	var ids []string
	rows, err := r.DB().QueryContext(ctx, `SELECT id FROM audit_events WHERE action = ? ORDER BY id`, AuditActionWorkerRemove)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if !reflect.DeepEqual(ids, []string{"audit-second"}) {
		t.Fatalf("removal audit records = %v, want [audit-second]", ids)
	}
}
