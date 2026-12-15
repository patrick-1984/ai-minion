package store

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
)

// codeRoot is the fingerprint of the Hub root that the invitation code tests
// record; a code is redeemed only while its root is the recorded one.
const codeRoot = "root-fingerprint"

const hourMS = int64(time.Hour / time.Millisecond)

// openCodeTest opens a store with a recorded Hub root, the active users of
// openInviteTest and the active admin "admin".
func openCodeTest(t *testing.T) *Store {
	t.Helper()
	s := openInviteTest(t)
	if err := s.PutHubIdentity(context.Background(), HubIdentityRow{Pub: pub(200), Fingerprint: codeRoot, CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	seedActiveUser(t, s, "admin")
	if _, err := s.db.Exec(`INSERT INTO user_roles (user_id, role, source) VALUES ('admin', 'admin', 'local')`); err != nil {
		t.Fatal(err)
	}
	return s
}

// newCode stores a code of "owner", valid for one hour from 1000, changed by
// edit, and returns its row and the code.
func newCode(t *testing.T, s *Store, edit func(*InvitationCodeRow)) (InvitationCodeRow, identity.PairingCode) {
	t.Helper()
	for {
		code := identity.NewPairingCode()
		r := InvitationCodeRow{
			ID: NewID(), PairingID: code.PairingID(), CreatorID: "owner", RootID: codeRoot, CreatedAt: 1000, ExpiresAt: 1000 + hourMS,
		}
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

func codeEnroll(r InvitationCodeRow, key byte, now int64) EnrollCodeParams {
	return EnrollCodeParams{PairingID: r.PairingID, Pub: pub(key), Name: "pi", WorkerID: NewID(), Now: now, Addr: "192.0.2.10"}
}

func invCodeRow(t *testing.T, s *Store, id string) InvitationCodeRow {
	t.Helper()
	r, err := s.InvitationCodeByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// noWorker fails when the key has a Worker row.
func noWorker(t *testing.T, s *Store, key byte) {
	t.Helper()
	if _, err := s.WorkerByPub(context.Background(), pub(key)); !errors.Is(err, ErrWorkerNotFound) {
		t.Errorf("key %d has a Worker row: %v", key, err)
	}
}

func TestInvitationCodeSealAndErase(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	r, code := newCode(t, s, func(r *InvitationCodeRow) { r.Label, r.WorkerName, r.ApproveAtOnce = "lab", "pi", true })
	got := invCodeRow(t, s, r.ID)
	if got.PairingID != code.PairingID() || got.CreatorID != "owner" || got.Label != "lab" || got.WorkerName != "pi" || !got.ApproveAtOnce ||
		got.RootID != codeRoot || got.CreatedAt != 1000 || got.ExpiresAt != 1000+hourMS || got.UsedAt != 0 || got.UsedByWorkerPub != nil ||
		got.RetiredAt != 0 || got.RevokedAt != 0 || got.BoundWorkerPub != nil || !got.Sealed || got.UsedByWorkerID != "" {
		t.Errorf("row = %+v", got)
	}
	if byPID, err := s.InvitationCodeByPairingID(ctx, r.PairingID); err != nil || byPID.ID != r.ID {
		t.Errorf("by pairing id = %+v, %v", byPID, err)
	}
	// The code is in no column in clear, in neither of its forms.
	for _, form := range []string{code.Canonical(), code.String()} {
		var n int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM invitation_codes
			WHERE instr(code_sealed, CAST(?1 AS BLOB)) > 0 OR instr(id || pairing_id || label || worker_name || root_id, ?1) > 0`, form).Scan(&n); err != nil || n != 0 {
			t.Errorf("the code appears in clear (%d, %v)", n, err)
		}
	}
	open, err := s.InvitationCodeSecret(ctx, r.ID)
	if err != nil || open.Canonical() != code.Canonical() {
		t.Fatalf("secret = %v, %v", open, err)
	}
	// The sealed value is bound to its row: copied to another row it does not
	// open.
	other, _ := newCode(t, s, nil)
	if _, err := s.db.Exec(`UPDATE invitation_codes SET code_sealed = (SELECT code_sealed FROM invitation_codes WHERE id = ?) WHERE id = ?`, r.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InvitationCodeSecret(ctx, other.ID); !errors.Is(err, ErrDecrypt) {
		t.Errorf("a copied sealed value: %v", err)
	}

	// Revocation erases the sealed value and keeps the first time.
	if err := s.RevokeInvitationCode(ctx, r.ID, 111); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeInvitationCode(ctx, r.ID, 222); err != nil {
		t.Fatal(err)
	}
	if got := invCodeRow(t, s, r.ID); got.RevokedAt != 111 || got.Sealed {
		t.Errorf("revoked row = %+v", got)
	}
	if _, err := s.InvitationCodeSecret(ctx, r.ID); !errors.Is(err, ErrInvitationCodeErased) {
		t.Errorf("secret of a revoked code: %v", err)
	}
	// So does retirement.
	ret, _ := newCode(t, s, nil)
	if err := s.RetireInvitationCode(ctx, ret.ID, 333); err != nil {
		t.Fatal(err)
	}
	if err := s.RetireInvitationCode(ctx, ret.ID, 444); err != nil {
		t.Fatal(err)
	}
	if got := invCodeRow(t, s, ret.ID); got.RetiredAt != 333 || got.Sealed {
		t.Errorf("retired row = %+v", got)
	}
	if _, err := s.InvitationCodeSecret(ctx, ret.ID); !errors.Is(err, ErrInvitationCodeErased) {
		t.Errorf("secret of a retired code: %v", err)
	}
	for name, err := range map[string]error{
		"revoke": s.RevokeInvitationCode(ctx, "nope", 1),
		"retire": s.RetireInvitationCode(ctx, "nope", 1),
	} {
		if !errors.Is(err, ErrInvitationNotFound) {
			t.Errorf("%s of an unknown id: %v", name, err)
		}
	}
	if _, err := s.InvitationCodeSecret(ctx, "nope"); !errors.Is(err, ErrInvitationNotFound) {
		t.Errorf("secret of an unknown id: %v", err)
	}
}

func TestInvitationCodeInsertChecks(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	code := identity.NewPairingCode()
	base := InvitationCodeRow{ID: NewID(), PairingID: code.PairingID(), CreatorID: "owner", RootID: codeRoot, CreatedAt: 1}

	// A code bound to a root that is not the recorded one is not stored.
	stale := base
	stale.RootID = "another-root"
	if err := s.InsertInvitationCode(ctx, stale, code); !errors.Is(err, ErrRootChanged) {
		t.Fatalf("stale root: %v", err)
	}
	if _, err := s.InvitationCodeByID(ctx, stale.ID); !errors.Is(err, ErrInvitationNotFound) {
		t.Errorf("a code of a stale root was stored: %v", err)
	}
	// Nor is one on a database without a recorded root.
	if err := openInviteTest(t).InsertInvitationCode(ctx, base, code); !errors.Is(err, ErrRootChanged) {
		t.Errorf("no recorded root: %v", err)
	}
	// The pairing id must be the code's.
	bad := base
	bad.PairingID = "0000"
	if bad.PairingID == code.PairingID() {
		bad.PairingID = "1111"
	}
	if err := s.InsertInvitationCode(ctx, bad, code); err == nil {
		t.Error("a pairing id that is not the code's was accepted")
	}

	// An unlimited code has no expiry.
	if err := s.InsertInvitationCode(ctx, base, code); err != nil {
		t.Fatal(err)
	}
	var expires any
	if err := s.db.QueryRow(`SELECT expires_at FROM invitation_codes WHERE id = ?`, base.ID).Scan(&expires); err != nil || expires != nil {
		t.Errorf("expires_at = %v, %v; want NULL", expires, err)
	}
	// A pairing id is unique: the second code with it is refused.
	again := base
	again.ID = NewID()
	if err := s.InsertInvitationCode(ctx, again, code); !errors.Is(err, ErrInvitationPairingIDTaken) {
		t.Errorf("a taken pairing id: %v", err)
	}
}

func TestInvitationCodeEnrollWithCodeThreeCases(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	r, _ := newCode(t, s, func(r *InvitationCodeRow) { r.WorkerName = "build-box" })

	// c. A new key uses the code and is inserted pending, owned by the
	// creator, under the name of the invitation.
	p := codeEnroll(r, 1, 1500)
	p.Audit = &AuditRow{ID: NewID(), TS: 1500, Actor: "worker:x", Action: "worker.enroll", Outcome: "pending"}
	res, err := s.EnrollWithCode(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	w := res.Worker
	if res.Existing || res.InvitationID != r.ID || !w.Pending || w.OwnerID != "owner" || w.Kind != WorkerKindPrivate ||
		!strings.HasSuffix(w.Name, "build-box") || w.EnrollAddr != "192.0.2.10" || w.ID != p.WorkerID {
		t.Fatalf("result = %+v", res)
	}
	used := invCodeRow(t, s, r.ID)
	if used.UsedAt != 1500 || !bytes.Equal(used.UsedByWorkerPub, pub(1)) || used.UsedByWorkerID != w.ID || !used.Sealed {
		t.Errorf("used row = %+v", used)
	}
	var detail string
	if err := s.db.QueryRow(`SELECT detail FROM audit_events WHERE action = 'worker.enroll' AND target = ?`, w.ID).Scan(&detail); err != nil ||
		detail != "invitation="+r.ID {
		t.Errorf("audit detail = %q, %v", detail, err)
	}
	// The Worker names the code it enrolled with when it is read again (the
	// page that shows the code lists the devices that used it).
	if got, err := s.WorkerByID(ctx, w.ID); err != nil || got.InvitationCodeID != r.ID {
		t.Errorf("WorkerByID: invitation %q, %v; want %q", got.InvitationCodeID, err, r.ID)
	}
	if all, err := s.ListWorkers(ctx); err != nil || len(all) != 1 || all[0].InvitationCodeID != r.ID {
		t.Errorf("ListWorkers = %+v, %v", all, err)
	}

	// b. The same key again (the reply was lost) gets its row back; nothing
	// is consumed again and nothing is audited again.
	p = codeEnroll(r, 1, 1600)
	p.Audit = &AuditRow{ID: NewID(), TS: 1600, Actor: "worker:x", Action: "worker.enroll", Outcome: "pending"}
	res, err = s.EnrollWithCode(ctx, p)
	if err != nil || !res.Existing || res.Worker.ID != w.ID {
		t.Fatalf("retry = %+v, %v", res, err)
	}
	if again := invCodeRow(t, s, r.ID); again.UsedAt != 1500 {
		t.Errorf("the retry changed the use: %+v", again)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM audit_events WHERE action = 'worker.enroll'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("audit rows = %d, %v", n, err)
	}
	// An ordinary code that an enrolled key presents is not consumed.
	fresh, _ := newCode(t, s, nil)
	if res, err := s.EnrollWithCode(ctx, codeEnroll(fresh, 1, 1700)); err != nil || !res.Existing || res.Worker.ID != w.ID {
		t.Fatalf("enrolled key, fresh code = %+v, %v", res, err)
	}
	if got := invCodeRow(t, s, fresh.ID); got.UsedAt != 0 {
		t.Errorf("an enrolled key consumed a code: %+v", got)
	}
	// Another key on the used code is refused.
	if _, err := s.EnrollWithCode(ctx, codeEnroll(r, 2, 1700)); !errors.Is(err, ErrInvitationExhausted) {
		t.Errorf("another key on a used code: %v", err)
	}
	noWorker(t, s, 2)

	// a. A removed key is refused and consumes nothing.
	if err := s.InsertWorker(ctx, nil, worker(NewID(), 3, "owner", "gone")); err != nil {
		t.Fatal(err)
	}
	gone, _ := s.WorkerByPub(ctx, pub(3))
	if err := s.TombstoneWorker(ctx, gone.ID, "admin", 1650); err != nil {
		t.Fatal(err)
	}
	if res, err := s.EnrollWithCode(ctx, codeEnroll(fresh, 3, 1700)); !errors.Is(err, ErrWorkerTombstoned) || res.InvitationID != fresh.ID {
		t.Errorf("removed key = %+v, %v", res, err)
	}
	// Also on an expired code.
	if _, err := s.EnrollWithCode(ctx, codeEnroll(fresh, 3, 1000+2*hourMS)); !errors.Is(err, ErrWorkerTombstoned) {
		t.Errorf("removed key, expired code: %v", err)
	}
	if got := invCodeRow(t, s, fresh.ID); got.UsedAt != 0 {
		t.Errorf("a removed key consumed a code: %+v", got)
	}
}

func TestInvitationCodeEnrollWithCodeRefusals(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	type refusal struct {
		name string
		code InvitationCodeRow
		now  int64
		want error
	}
	var cases []refusal
	add := func(name string, edit func(*InvitationCodeRow), after func(InvitationCodeRow), now int64, want error) {
		r, _ := newCode(t, s, edit)
		if after != nil {
			after(r)
		}
		cases = append(cases, refusal{name, r, now, want})
	}
	add("revoked", nil, func(r InvitationCodeRow) { _ = s.RevokeInvitationCode(ctx, r.ID, 1100) }, 1200, ErrInvitationRevoked)
	add("retired", nil, func(r InvitationCodeRow) { _ = s.RetireInvitationCode(ctx, r.ID, 1100) }, 1200, ErrInvitationCodeRetired)
	add("expired", nil, nil, 1000+hourMS, ErrInvitationExpired)
	add("creator unknown", func(r *InvitationCodeRow) { r.CreatorID = "nobody" }, nil, 1200, ErrInvitationRevoked)
	add("pre-registration code without creator", func(r *InvitationCodeRow) { r.CreatorID = "" }, nil, 1200, ErrInvitationRevoked)
	add("creator inactive", func(r *InvitationCodeRow) { r.CreatorID = "u2" }, func(InvitationCodeRow) {
		if _, err := s.db.Exec(`UPDATE users SET active = 0 WHERE id = 'u2'`); err != nil {
			t.Fatal(err)
		}
	}, 1200, ErrInvitationRevoked)
	for i, c := range cases {
		key := byte(10 + i)
		if _, err := s.EnrollWithCode(ctx, codeEnroll(c.code, key, c.now)); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		if got := invCodeRow(t, s, c.code.ID); got.UsedAt != 0 {
			t.Errorf("%s: the code was consumed", c.name)
		}
		noWorker(t, s, key)
	}
	if _, err := s.EnrollWithCode(ctx, EnrollCodeParams{PairingID: "ZZZZ", Pub: pub(30), WorkerID: NewID(), Now: 1200}); !errors.Is(err, ErrInvitationNotFound) {
		t.Errorf("unknown pairing id: %v", err)
	}

	// A code made under a root that is no longer the Hub's current root
	// enrolls nothing and is not consumed.
	r, _ := newCode(t, s, nil)
	if _, err := s.db.Exec(`UPDATE hub_identity SET fingerprint = 'rotated' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnrollWithCode(ctx, codeEnroll(r, 31, 1200)); !errors.Is(err, ErrRootChanged) {
		t.Errorf("code of an earlier root: %v", err)
	}
	if got := invCodeRow(t, s, r.ID); got.UsedAt != 0 {
		t.Error("a code of an earlier root was consumed")
	}
	noWorker(t, s, 31)
}

// An unlimited code is still redeemable after a year; once used it stays the
// commit record of its Worker key for 24 hours, then its sealed value is
// erased and the retry is refused.
func TestInvitationCodeUsedCodeLives24HoursAfterUse(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	r, _ := newCode(t, s, func(r *InvitationCodeRow) { r.ExpiresAt = 0 })
	live, _ := newCode(t, s, func(r *InvitationCodeRow) { r.ExpiresAt = 0 })
	year := int64(365 * 24 * hourMS)
	usedAt := 1000 + year
	res, err := s.EnrollWithCode(ctx, codeEnroll(r, 1, usedAt))
	if err != nil || res.Existing {
		t.Fatalf("after a year = %+v, %v", res, err)
	}
	end := usedAt + CodeCommitLife.Milliseconds()
	if res, err := s.EnrollWithCode(ctx, codeEnroll(r, 1, end-1)); err != nil || !res.Existing {
		t.Fatalf("retry inside the 24 hours = %+v, %v", res, err)
	}
	if n, err := s.EraseSpentInvitationCodes(ctx, end-1, 0); err != nil || n != 0 {
		t.Errorf("erased %d, %v before the end of the commit record", n, err)
	}
	if _, err := s.EnrollWithCode(ctx, codeEnroll(r, 1, end)); !errors.Is(err, ErrInvitationExpired) {
		t.Errorf("retry after 24 hours: %v", err)
	}
	if n, err := s.EraseSpentInvitationCodes(ctx, end, 0); err != nil || n != 1 {
		t.Errorf("erased %d, %v at the end of the commit record", n, err)
	}
	if got := invCodeRow(t, s, r.ID); got.Sealed || got.UsedAt != usedAt {
		t.Errorf("row after the erase = %+v", got)
	}
	if _, err := s.InvitationCodeSecret(ctx, r.ID); !errors.Is(err, ErrInvitationCodeErased) {
		t.Errorf("secret after the erase: %v", err)
	}
	// The unused unlimited code is kept sealed.
	if got := invCodeRow(t, s, live.ID); !got.Sealed {
		t.Error("an unused unlimited code was erased")
	}
}

// A caller that erases every interval erases a used-up code that interval
// early, so that no sealed value outlives the 24 hours.
func TestInvitationCodeEraseEarly(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	r, _ := newCode(t, s, func(r *InvitationCodeRow) { r.ExpiresAt = 0 })
	usedAt := int64(1000)
	if _, err := s.EnrollWithCode(ctx, codeEnroll(r, 1, usedAt)); err != nil {
		t.Fatal(err)
	}
	every := 5 * time.Minute
	at := usedAt + (CodeCommitLife - every).Milliseconds()
	if n, err := s.EraseSpentInvitationCodes(ctx, at-1, every); err != nil || n != 0 {
		t.Errorf("erased %d, %v before the early end", n, err)
	}
	if n, err := s.EraseSpentInvitationCodes(ctx, at, every); err != nil || n != 1 {
		t.Errorf("erased %d, %v at the early end", n, err)
	}
}

// A used code with a short validity is the commit record only until it
// expires.
func TestInvitationCodeCommitRecordEndsWithTheValidity(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	r, _ := newCode(t, s, nil)
	unused, _ := newCode(t, s, nil)
	expiry := r.ExpiresAt
	if _, err := s.EnrollWithCode(ctx, codeEnroll(r, 1, expiry-60_000)); err != nil {
		t.Fatal(err)
	}
	if res, err := s.EnrollWithCode(ctx, codeEnroll(r, 1, expiry-1)); err != nil || !res.Existing {
		t.Fatalf("retry before the expiry = %+v, %v", res, err)
	}
	if _, err := s.EnrollWithCode(ctx, codeEnroll(r, 1, expiry)); !errors.Is(err, ErrInvitationExpired) {
		t.Errorf("retry at the expiry: %v", err)
	}
	if n, err := s.EraseSpentInvitationCodes(ctx, expiry, 0); err != nil || n != 2 {
		t.Errorf("erased %d, %v at the expiry, want the used and the unused code", n, err)
	}
	if invCodeRow(t, s, r.ID).Sealed || invCodeRow(t, s, unused.ID).Sealed {
		t.Error("an expired code is still sealed")
	}
}

func TestInvitationCodeApproveAtOnce(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	audits := func(p *EnrollCodeParams) {
		p.Audit = &AuditRow{ID: NewID(), TS: p.Now, Actor: "worker:x", Action: "worker.enroll", Outcome: "pending"}
		p.ApprovedAudit = &AuditRow{ID: NewID(), TS: p.Now, Actor: "worker:x", Action: "worker.enroll", Outcome: "success"}
	}
	enroll := func(r InvitationCodeRow, key byte) WorkerRow {
		t.Helper()
		p := codeEnroll(r, key, 1500)
		audits(&p)
		res, err := s.EnrollWithCode(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		return res.Worker
	}
	outcome := func(w WorkerRow) (out, detail string) {
		t.Helper()
		if err := s.db.QueryRow(`SELECT outcome, detail FROM audit_events WHERE action = 'worker.enroll' AND target = ?`, w.ID).Scan(&out, &detail); err != nil {
			t.Fatal(err)
		}
		return out, detail
	}

	// An admin's invitation with the option enrolls an approved Worker, and
	// the audit names the invitation.
	at, _ := newCode(t, s, func(r *InvitationCodeRow) { r.CreatorID, r.ApproveAtOnce = "admin", true })
	w := enroll(at, 1)
	if w.Pending || w.ApprovedAt != 1500 || w.ApprovedBy != "invitation:"+at.ID || w.OwnerID != "admin" {
		t.Errorf("approved at once = %+v", w)
	}
	if stored, _ := s.WorkerByID(ctx, w.ID); stored.Pending {
		t.Error("the stored Worker is pending")
	}
	if out, detail := outcome(w); out != "success" || detail != "invitation="+at.ID {
		t.Errorf("audit = %q %q", out, detail)
	}
	// Without the option the Worker of an admin is pending.
	plain, _ := newCode(t, s, func(r *InvitationCodeRow) { r.CreatorID = "admin" })
	if w := enroll(plain, 2); !w.Pending {
		t.Error("an admin's invitation without the option approved the Worker")
	}
	// The option of a creator who is not an admin approves nothing.
	user, _ := newCode(t, s, func(r *InvitationCodeRow) { r.ApproveAtOnce = true })
	if w := enroll(user, 3); !w.Pending {
		t.Error("a non-admin's option approved the Worker")
	}
	// A creator who is no longer an admin at the redemption gets a pending
	// Worker.
	demoted, _ := newCode(t, s, func(r *InvitationCodeRow) { r.CreatorID, r.ApproveAtOnce = "admin", true })
	if _, err := s.db.Exec(`UPDATE user_roles SET role = 'user' WHERE user_id = 'admin'`); err != nil {
		t.Fatal(err)
	}
	w = enroll(demoted, 4)
	if !w.Pending || w.ApprovedBy != "" {
		t.Errorf("creator no longer admin = %+v", w)
	}
	if out, _ := outcome(w); out != "pending" {
		t.Errorf("audit outcome = %q", out)
	}
}

func TestInvitationCodeRepairCode(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	// The Worker whose reply was lost: a row that never connected.
	if err := s.InsertWorker(ctx, nil, WorkerRow{ID: NewID(), Pub: pub(5), Name: "pi", OwnerID: "owner", Kind: WorkerKindPrivate, CreatedAt: 900, Pending: true}); err != nil {
		t.Fatal(err)
	}
	row, _ := s.WorkerByPub(ctx, pub(5))
	r, _ := newCode(t, s, func(r *InvitationCodeRow) { r.BoundWorkerPub = pub(5) })
	if got := invCodeRow(t, s, r.ID); !bytes.Equal(got.BoundWorkerPub, pub(5)) {
		t.Fatalf("bound key = %x", got.BoundWorkerPub)
	}

	// Another key is refused and consumes nothing.
	if _, err := s.EnrollWithCode(ctx, codeEnroll(r, 6, 1200)); !errors.Is(err, ErrInvitationCodeBound) {
		t.Fatalf("another key: %v", err)
	}
	noWorker(t, s, 6)
	if got := invCodeRow(t, s, r.ID); got.UsedAt != 0 {
		t.Fatal("another key consumed the repair code")
	}
	// The key of the row gets its row back, and the code is used by it.
	res, err := s.EnrollWithCode(ctx, codeEnroll(r, 5, 1300))
	if err != nil || !res.Existing || res.Worker.ID != row.ID {
		t.Fatalf("the bound key = %+v, %v", res, err)
	}
	if got := invCodeRow(t, s, r.ID); got.UsedAt != 1300 || !bytes.Equal(got.UsedByWorkerPub, pub(5)) || got.UsedByWorkerID != row.ID {
		t.Errorf("used repair code = %+v", got)
	}
	// Its retry changes nothing; another key is still refused.
	if res, err := s.EnrollWithCode(ctx, codeEnroll(r, 5, 1400)); err != nil || !res.Existing || res.Worker.ID != row.ID {
		t.Errorf("retry of the bound key = %+v, %v", res, err)
	}
	if got := invCodeRow(t, s, r.ID); got.UsedAt != 1300 {
		t.Errorf("the retry changed the use: %+v", got)
	}
	if _, err := s.EnrollWithCode(ctx, codeEnroll(r, 6, 1400)); !errors.Is(err, ErrInvitationCodeBound) {
		t.Errorf("another key after the use: %v", err)
	}
	noWorker(t, s, 6)

	// A repair code enrolls no new Worker, also for the key it names.
	orphan, _ := newCode(t, s, func(r *InvitationCodeRow) { r.BoundWorkerPub = pub(7) })
	if _, err := s.EnrollWithCode(ctx, codeEnroll(orphan, 7, 1200)); !errors.Is(err, ErrInvitationCodeBound) {
		t.Errorf("bound key without a row: %v", err)
	}
	noWorker(t, s, 7)
	if got := invCodeRow(t, s, orphan.ID); got.UsedAt != 0 {
		t.Error("a repair code without its row was consumed")
	}
}

func TestInvitationCodeRacingEnrollmentsAdmitExactlyOne(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	r, _ := newCode(t, s, nil)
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
	if ok != 1 {
		t.Fatalf("%d enrollments succeeded, want 1 (%v)", ok, errs)
	}
	for _, err := range errs {
		if !errors.Is(err, ErrInvitationExhausted) {
			t.Errorf("loser: %v", err)
		}
	}
}

func TestInvitationCodeList(t *testing.T) {
	s := openCodeTest(t)
	ctx := context.Background()
	a, _ := newCode(t, s, func(r *InvitationCodeRow) { r.CreatedAt = 1000 })
	b, _ := newCode(t, s, func(r *InvitationCodeRow) { r.CreatedAt = 2000 })
	c, _ := newCode(t, s, func(r *InvitationCodeRow) { r.CreatorID, r.CreatedAt = "u1", 3000 })
	mine, err := s.ListInvitationCodes(ctx, "owner")
	if err != nil || len(mine) != 2 || mine[0].ID != b.ID || mine[1].ID != a.ID {
		t.Fatalf("owner list = %+v, %v", mine, err)
	}
	all, err := s.ListInvitationCodes(ctx, "")
	if err != nil || len(all) != 3 || all[0].ID != c.ID {
		t.Fatalf("all = %+v, %v", all, err)
	}
	// The Worker that used a code is named, also after its removal.
	res, err := s.EnrollWithCode(ctx, codeEnroll(a, 1, 1500))
	if err != nil {
		t.Fatal(err)
	}
	if got := invCodeRow(t, s, a.ID); got.UsedByWorkerID != res.Worker.ID {
		t.Errorf("used by = %q, want %q", got.UsedByWorkerID, res.Worker.ID)
	}
	if err := s.TombstoneWorker(ctx, res.Worker.ID, "admin", 1600); err != nil {
		t.Fatal(err)
	}
	if got := invCodeRow(t, s, a.ID); got.UsedByWorkerID != res.Worker.ID {
		t.Errorf("used by after the removal = %q", got.UsedByWorkerID)
	}
}
