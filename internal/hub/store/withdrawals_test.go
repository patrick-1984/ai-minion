package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// withdrawalsOf reads the withdrawal list of s.
func withdrawalsOf(t *testing.T, s *Store) []Withdrawal {
	t.Helper()
	ws, err := ReadWithdrawals(s.Dir())
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

// lastWithdrawal checks that the list of s has n lines and returns the last.
func lastWithdrawal(t *testing.T, s *Store, n int) Withdrawal {
	t.Helper()
	ws := withdrawalsOf(t, s)
	if len(ws) != n {
		t.Fatalf("the withdrawal list has %d lines, want %d: %+v", len(ws), n, ws)
	}
	return ws[n-1]
}

// blockWithdrawals makes the withdrawal list of s impossible to write: a
// directory takes its name.
func blockWithdrawals(t *testing.T, s *Store) {
	t.Helper()
	if err := os.Mkdir(filepath.Join(s.Dir(), WithdrawalsFile), 0o700); err != nil {
		t.Fatal(err)
	}
}

func wantWithdrawal(t *testing.T, got Withdrawal, kind, id string, uses int, atMS int64) {
	t.Helper()
	if got.Kind != kind || got.ID != id || got.Uses != uses || !got.At.Time().Equal(FromUnixMS(atMS)) {
		t.Errorf("line = %+v, want kind %s, id %s, uses %d, at %d", got, kind, id, uses, atMS)
	}
}

// A removal writes its line inside its transaction, before the commit: the
// line is there while the transaction is still open.
func TestWithdrawalListWorkerRemoved(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	w := worker(NewID(), 1, "u1", "pi")
	if err := s.InsertWorker(ctx, nil, w); err != nil {
		t.Fatal(err)
	}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if err := s.TombstoneWorkerTx(ctx, tx, w.ID, "u1", 5000); err != nil {
			return err
		}
		got := lastWithdrawal(t, s, 1)
		wantWithdrawal(t, got, WithdrawalWorkerRemoved, w.ID, 0, 5000)
		if !bytes.Equal(got.WorkerPub, w.Pub) {
			t.Errorf("worker_pub = %x, want %x", got.WorkerPub, w.Pub)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.TombstoneByPub(ctx, w.Pub); err != nil {
		t.Fatalf("no tombstone: %v", err)
	}
	lastWithdrawal(t, s, 1)
}

// Every way an API key is revoked writes one line per key it revoked; a key
// that is already revoked writes none.
func TestWithdrawalListAPIKeys(t *testing.T) {
	s, owner := keyFixture(t)
	ctx := context.Background()
	bound := NewID()
	a, b, c, d := sampleKey(owner, 40, 1), sampleKey(owner, 41, 2), sampleKey(owner, 42, 3), sampleKey(owner, 43, 4)
	a.BoundWorkerID, b.BoundWorkerID = bound, bound
	for _, k := range []APIKeyRow{a, b, c, d} {
		if err := s.CreateAPIKey(ctx, k, nil); err != nil {
			t.Fatal(err)
		}
	}
	if changed, err := s.RevokeAPIKey(ctx, d.ID, 600, nil); err != nil || !changed {
		t.Fatalf("revoke = %v, %v", changed, err)
	}
	wantWithdrawal(t, lastWithdrawal(t, s, 1), WithdrawalAPIKeyRevoked, d.ID, 0, 600)
	if _, err := s.RevokeAPIKey(ctx, d.ID, 601, nil); err != nil {
		t.Fatal(err)
	}
	lastWithdrawal(t, s, 1)

	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := s.RevokeAPIKeysBoundToWorker(ctx, tx, bound, 700); err != nil {
			return err
		}
		ws := withdrawalsOf(t, s)
		if len(ws) != 3 {
			t.Fatalf("lines before the commit = %+v", ws)
		}
		got := map[string]bool{ws[1].ID: true, ws[2].ID: true}
		if !got[a.ID] || !got[b.ID] || ws[1].Kind != WithdrawalAPIKeyRevoked || ws[2].Kind != WithdrawalAPIKeyRevoked {
			t.Errorf("lines of the bound keys = %+v", ws[1:])
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := s.RevokeAPIKeysOfOwner(ctx, nil, owner, 800); err != nil || n != 1 {
		t.Fatalf("owner revoke = %d, %v", n, err)
	}
	wantWithdrawal(t, lastWithdrawal(t, s, 4), WithdrawalAPIKeyRevoked, c.ID, 0, 800)
}

func TestWithdrawalListGrant(t *testing.T) {
	f := newGrantFixture(t)
	g := f.put(t, f.ownerGrant("boss"))
	if _, err := f.s.RevokeSessionGrant(t.Context(), g.ID, g.Revision, GrantWrite{}); err != nil {
		t.Fatal(err)
	}
	if got := lastWithdrawal(t, f.s, 1); got.Kind != WithdrawalGrantRevoked || got.ID != g.ID || got.At.IsZero() {
		t.Errorf("line = %+v", got)
	}
}

// A one-time key writes its use and its revocation; a reusable key writes
// only its revocation.
func TestWithdrawalListInvitationKeys(t *testing.T) {
	s := openInviteTest(t)
	ctx := context.Background()
	once := inviteRow("owner", InvitationOneTime, 0, 1)
	many := inviteRow("owner", InvitationReusable, 0, 2)
	for _, r := range []InvitationRow{once, many} {
		if err := s.InsertInvitation(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.EnrollWithInvitation(ctx, enrollParams(once, 1, "pi", 1500)); err != nil {
		t.Fatal(err)
	}
	wantWithdrawal(t, lastWithdrawal(t, s, 1), WithdrawalInvitationKeyUsed, once.ID, 1, 1500)
	if _, err := s.EnrollWithInvitation(ctx, enrollParams(many, 2, "pc", 1600)); err != nil {
		t.Fatal(err)
	}
	lastWithdrawal(t, s, 1)
	if err := s.RevokeInvitation(ctx, many.ID, 1700); err != nil {
		t.Fatal(err)
	}
	wantWithdrawal(t, lastWithdrawal(t, s, 2), WithdrawalInvitationKeyRevoked, many.ID, 0, 1700)
	if err := s.RevokeInvitation(ctx, many.ID, 1800); err != nil {
		t.Fatal(err)
	}
	lastWithdrawal(t, s, 2)
}

// Every use of a code writes its line with the count of uses; a revocation
// writes one line, a repeated revocation none.
func TestWithdrawalListInvitationCodes(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	two, _ := newLongCode(t, s, func(r *InvitationCodeRow) { r.MaxUses = 2 })
	for i, key := range []byte{1, 2} {
		if _, err := s.EnrollWithCode(ctx, codeEnroll(two, key, 1500+int64(i))); err != nil {
			t.Fatal(err)
		}
		wantWithdrawal(t, lastWithdrawal(t, s, i+1), WithdrawalInvitationCodeUsed, two.ID, i+1, 1500+int64(i))
	}
	// The retry of a Worker that is already enrolled uses nothing.
	if res, err := s.EnrollWithCode(ctx, codeEnroll(two, 1, 1600)); err != nil || !res.Existing {
		t.Fatalf("retry = %+v, %v", res, err)
	}
	lastWithdrawal(t, s, 2)

	other, _ := newCode(t, s, nil)
	if err := s.RevokeInvitationCode(ctx, other.ID, 1700); err != nil {
		t.Fatal(err)
	}
	wantWithdrawal(t, lastWithdrawal(t, s, 3), WithdrawalInvitationCodeRevoked, other.ID, 0, 1700)
	if err := s.RevokeInvitationCode(ctx, other.ID, 1800); err != nil {
		t.Fatal(err)
	}
	lastWithdrawal(t, s, 3)
	if err := s.RevokeInvitationCode(ctx, NewID(), 1800); !errors.Is(err, ErrInvitationNotFound) {
		t.Errorf("unknown code: %v", err)
	}
}

// A line that cannot be written fails the withdrawal, and its transaction
// changes nothing.
func TestWithdrawalListUnwritableFailsTheWithdrawal(t *testing.T) {
	ctx := context.Background()
	t.Run("worker", func(t *testing.T) {
		s := openTest(t)
		w := worker(NewID(), 1, "u1", "pi")
		if err := s.InsertWorker(ctx, nil, w); err != nil {
			t.Fatal(err)
		}
		blockWithdrawals(t, s)
		if err := s.TombstoneWorker(ctx, w.ID, "u1", 5000); err == nil {
			t.Fatal("the removal succeeded without its line")
		}
		if _, err := s.WorkerByID(ctx, w.ID); err != nil {
			t.Errorf("the Worker is gone: %v", err)
		}
		if _, err := s.TombstoneByPub(ctx, w.Pub); !errors.Is(err, ErrWorkerNotFound) {
			t.Errorf("a tombstone exists: %v", err)
		}
	})
	t.Run("api_key", func(t *testing.T) {
		s, owner := keyFixture(t)
		bound := NewID()
		a, c := sampleKey(owner, 50, 1), sampleKey(owner, 51, 2)
		a.BoundWorkerID = bound
		for _, k := range []APIKeyRow{a, c} {
			if err := s.CreateAPIKey(ctx, k, nil); err != nil {
				t.Fatal(err)
			}
		}
		blockWithdrawals(t, s)
		if _, err := s.RevokeAPIKey(ctx, c.ID, 600, nil); err == nil {
			t.Error("the revocation succeeded without its line")
		}
		err := s.Tx(ctx, func(tx *sql.Tx) error {
			_, err := s.RevokeAPIKeysBoundToWorker(ctx, tx, bound, 700)
			return err
		})
		if err == nil {
			t.Error("the revocation of the bound keys succeeded without their lines")
		}
		if _, err := s.RevokeAPIKeysOfOwner(ctx, nil, owner, 800); err == nil {
			t.Error("the revocation of the owner's keys succeeded without their lines")
		}
		for _, k := range []APIKeyRow{a, c} {
			if got, _ := s.APIKeyByID(ctx, k.ID); got.RevokedAt != 0 {
				t.Errorf("key %s was revoked", k.ID)
			}
		}
	})
	t.Run("grant", func(t *testing.T) {
		f := newGrantFixture(t)
		g := f.put(t, f.ownerGrant("boss"))
		blockWithdrawals(t, f.s)
		if _, err := f.s.RevokeSessionGrant(ctx, g.ID, g.Revision, GrantWrite{}); err == nil {
			t.Error("the revocation succeeded without its line")
		}
		if _, err := f.s.SessionGrant(ctx, g.ID); err != nil {
			t.Errorf("the grant is gone: %v", err)
		}
	})
	t.Run("invitation_key", func(t *testing.T) {
		s := openInviteTest(t)
		once := inviteRow("owner", InvitationOneTime, 0, 1)
		if err := s.InsertInvitation(ctx, once); err != nil {
			t.Fatal(err)
		}
		blockWithdrawals(t, s)
		if _, err := s.EnrollWithInvitation(ctx, enrollParams(once, 1, "pi", 1500)); err == nil {
			t.Error("the use succeeded without its line")
		}
		if err := s.RevokeInvitation(ctx, once.ID, 1700); err == nil {
			t.Error("the revocation succeeded without its line")
		}
		if got, _ := s.InvitationByID(ctx, once.ID); got.Uses != 0 || got.Revoked {
			t.Errorf("key = %+v", got)
		}
		if _, err := s.WorkerByPub(ctx, pub(1)); !errors.Is(err, ErrWorkerNotFound) {
			t.Errorf("a Worker was enrolled: %v", err)
		}
	})
	t.Run("invitation_code", func(t *testing.T) {
		s := openCodeTest(t)
		code, _ := newCode(t, s, nil)
		blockWithdrawals(t, s)
		if _, err := s.EnrollWithCode(ctx, codeEnroll(code, 1, 1500)); err == nil {
			t.Error("the use succeeded without its line")
		}
		if err := s.RevokeInvitationCode(ctx, code.ID, 1700); err == nil {
			t.Error("the revocation succeeded without its line")
		}
		if got := invCodeRow(t, s, code.ID); got.Uses != 0 || got.RevokedAt != 0 || !got.Sealed {
			t.Errorf("code = %+v", got)
		}
		if _, err := s.WorkerByPub(ctx, pub(1)); !errors.Is(err, ErrWorkerNotFound) {
			t.Errorf("a Worker was enrolled: %v", err)
		}
	})
}

// The list is created private to the user that runs the Hub.
func TestWithdrawalListIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes; the Windows ACL is that of createPrivate")
	}
	s := openInviteTest(t)
	r := inviteRow("owner", InvitationReusable, 0, 1)
	if err := s.InsertInvitation(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeInvitation(context.Background(), r.ID, 1); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(s.Dir(), WithdrawalsFile))
	if err != nil {
		t.Fatal(err)
	}
	if mode := st.Mode().Perm(); mode != 0o600 {
		t.Errorf("mode = %v, want 0600", mode)
	}
}

// A missing list has no lines. A line cut short by a failed write is skipped
// and does not swallow the line written after it.
func TestWithdrawalListRead(t *testing.T) {
	s := openTest(t)
	if ws, err := ReadWithdrawals(s.Dir()); err != nil || ws != nil {
		t.Fatalf("missing list = %+v, %v", ws, err)
	}
	p := filepath.Join(s.Dir(), WithdrawalsFile)
	if err := os.WriteFile(p, []byte(`{"kind":"api_key_revoked","id":"a","at":"2026-12-04T10:00:00.000Z"}`+"\n"+`{"kind":"grant_rev`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.appendWithdrawals(Withdrawal{Kind: WithdrawalGrantRevoked, ID: "g", At: withdrawalAt(1)}); err != nil {
		t.Fatal(err)
	}
	ws := withdrawalsOf(t, s)
	if len(ws) != 2 || ws[0].ID != "a" || ws[1].ID != "g" || ws[1].Kind != WithdrawalGrantRevoked {
		t.Fatalf("lines = %+v", ws)
	}
}

// A code that a wrong confirmation retires (at once, or with the guess that
// makes MaxCodeWrongGuesses) writes one revocation line before it commits; a
// code that was already ended writes none, and a line that cannot be written
// fails the retirement.
func TestWithdrawalListRetiredCodes(t *testing.T) {
	ctx := context.Background()
	s := openCodeTest(t)
	short, _ := newCode(t, s, nil)
	if err := s.RetireInvitationCode(ctx, short.ID, 1900); err != nil {
		t.Fatal(err)
	}
	wantWithdrawal(t, lastWithdrawal(t, s, 1), WithdrawalInvitationCodeRevoked, short.ID, 0, 1900)
	if err := s.RetireInvitationCode(ctx, short.ID, 1950); err != nil {
		t.Fatal(err)
	}
	lastWithdrawal(t, s, 1)

	long, _ := newLongCode(t, s, func(r *InvitationCodeRow) { r.MaxUses = 2 })
	if _, err := s.DB().ExecContext(ctx, `UPDATE invitation_codes SET wrong_guesses = ? WHERE id = ?`, MaxCodeWrongGuesses-2, long.ID); err != nil {
		t.Fatal(err)
	}
	if retired, err := s.CountWrongGuess(ctx, long.ID, 2000); err != nil || retired {
		t.Fatalf("guess %d: retired %v, %v", MaxCodeWrongGuesses-1, retired, err)
	}
	lastWithdrawal(t, s, 1)
	if retired, err := s.CountWrongGuess(ctx, long.ID, 2100); err != nil || !retired {
		t.Fatalf("guess %d: retired %v, %v", MaxCodeWrongGuesses, retired, err)
	}
	wantWithdrawal(t, lastWithdrawal(t, s, 2), WithdrawalInvitationCodeRevoked, long.ID, 0, 2100)
	if _, err := s.CountWrongGuess(ctx, long.ID, 2200); err != nil {
		t.Fatal(err)
	}
	lastWithdrawal(t, s, 2)

	revoked, _ := newCode(t, s, nil)
	if err := s.RevokeInvitationCode(ctx, revoked.ID, 2300); err != nil {
		t.Fatal(err)
	}
	if err := s.RetireInvitationCode(ctx, revoked.ID, 2400); err != nil {
		t.Fatal(err)
	}
	lastWithdrawal(t, s, 3)
	if err := s.RetireInvitationCode(ctx, NewID(), 2500); !errors.Is(err, ErrInvitationNotFound) {
		t.Errorf("retire an unknown code: %v", err)
	}
	if _, err := s.CountWrongGuess(ctx, NewID(), 2500); !errors.Is(err, ErrInvitationNotFound) {
		t.Errorf("guess at an unknown code: %v", err)
	}

	blocked := openCodeTest(t)
	code, _ := newCode(t, blocked, nil)
	blockWithdrawals(t, blocked)
	if err := blocked.RetireInvitationCode(ctx, code.ID, 2600); err == nil {
		t.Error("the retirement succeeded without its line")
	}
	if got := invCodeRow(t, blocked, code.ID); got.RetiredAt != 0 || !got.Sealed {
		t.Errorf("code = %+v", got)
	}
}

// A Hub with no withdrawal gets its list at the first application, empty and
// private, so that a later restore over a database that cannot be read finds
// it; an existing list is left as it is.
func TestWithdrawalsApplyCreatesAnEmptyList(t *testing.T) {
	s := openTest(t)
	p := filepath.Join(s.Dir(), WithdrawalsFile)
	_ = os.Remove(p)
	if got := applyWithdrawals(t, s); got.Total() != 0 || got.Added != 0 {
		t.Fatalf("apply = %+v", got)
	}
	st, err := os.Stat(p)
	if err != nil || st.Size() != 0 {
		t.Fatalf("list = %v, %v", st, err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", st.Mode().Perm())
	}
	applyWithdrawals(t, s)
	if st, err := os.Stat(p); err != nil || st.Size() != 0 {
		t.Fatalf("list after a second start = %v, %v", st, err)
	}
}

// A new list gets its name only once its lines are written and synced: a list
// that exists is never one whose first lines were cut short, and no
// temporary file stays behind. A list that exists is appended to.
func TestWithdrawalListNewIsWrittenWhole(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, WithdrawalsFile)
	if err := appendWithdrawalLines(p, []byte("{\"kind\":\"a\",\"id\":\"1\"}\n{\"kind\":\"a\",\"id\":\"2\"}\n")); err != nil {
		t.Fatal(err)
	}
	if err := appendWithdrawalLines(p, []byte("{\"kind\":\"a\",\"id\":\"3\"}\n")); err != nil {
		t.Fatal(err)
	}
	if ws, err := ReadWithdrawals(dir); err != nil || len(ws) != 3 {
		t.Fatalf("list = %+v, %v", ws, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("directory = %v, %v; want the list only", entries, err)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
			t.Errorf("mode = %v", st.Mode().Perm())
		}
	}
	if err := newWithdrawalList(p, nil); !errors.Is(err, os.ErrExist) {
		t.Errorf("a new list over an existing one: %v", err)
	}
}

// On a file system without hard links a new list is renamed into place, still
// whole; an existing list is not replaced.
func TestWithdrawalListNewWithoutHardLinks(t *testing.T) {
	old := linkWithdrawals
	linkWithdrawals = func(string, string) error { return &os.LinkError{Op: "link", Err: errors.ErrUnsupported} }
	t.Cleanup(func() { linkWithdrawals = old })
	dir := t.TempDir()
	p := filepath.Join(dir, WithdrawalsFile)
	if err := appendWithdrawalLines(p, []byte("{\"kind\":\"a\",\"id\":\"1\"}\n")); err != nil {
		t.Fatal(err)
	}
	if err := appendWithdrawalLines(p, []byte("{\"kind\":\"a\",\"id\":\"2\"}\n")); err != nil {
		t.Fatal(err)
	}
	if ws, err := ReadWithdrawals(dir); err != nil || len(ws) != 2 {
		t.Fatalf("list = %+v, %v", ws, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("directory = %v; want the list only", entries)
	}
	if err := newWithdrawalList(p, nil); !errors.Is(err, os.ErrExist) {
		t.Errorf("a new list over an existing one: %v", err)
	}
	if ws, _ := ReadWithdrawals(dir); len(ws) != 2 {
		t.Errorf("the existing list was replaced: %+v", ws)
	}
}
