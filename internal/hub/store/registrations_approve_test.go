package store

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
)

// openApprovalTest opens a store with the recorded Hub root codeRoot, the
// active users of openCodeTest (among them the admin "admin" and the users
// "u1" and "u2", who hold the role "user"), and the OIDC identity "alice"
// linked to "u1".
func openApprovalTest(t *testing.T) *Store {
	t.Helper()
	s := openCodeTest(t)
	if _, err := s.db.Exec(`INSERT INTO external_identities (id, user_id, issuer, subject, provider_id, created_at, last_login_at)
		VALUES (?, 'u1', 'https://idp.example', 'alice', 'acme', 1, 1)`, NewID()); err != nil {
		t.Fatal(err)
	}
	// u1 and u2 have Hub access: a user without any role has none.
	if _, err := s.db.Exec(`INSERT INTO user_roles (user_id, role, source) VALUES ('u1', 'user', 'idp'), ('u2', 'user', 'local')`); err != nil {
		t.Fatal(err)
	}
	return s
}

// approval is the approval of r at 1500 by approver.
func approval(r RegistrationRequestRow, approver string, admin, codeOK bool) ApproveRegistrationParams {
	return ApproveRegistrationParams{
		ID: r.ID, WorkerPub: r.WorkerPub, ApproverID: approver, Admin: admin, CodeOK: codeOK, WorkerID: NewID(), NowMS: 1500,
		Audit: func(w WorkerRow) *AuditRow {
			return &AuditRow{ID: NewID(), TS: 1500, Actor: approver, Action: "registration.approve", Target: r.ID, Outcome: "approved"}
		},
	}
}

// TestRegistrationApprovalStoreAdmin: an admin approves without a code; the
// owner is the linked user, otherwise the admin or the user the admin
// chose, who must be active.
func TestRegistrationApprovalStoreAdmin(t *testing.T) {
	s := openApprovalTest(t)
	ctx := context.Background()

	// No linked user: the approving admin owns the Worker.
	r := regRow(1, "bob")
	insertReg(t, s, r, 5)
	res, err := s.ApproveRegistrationRequest(ctx, approval(r, "admin", true, false))
	if err != nil {
		t.Fatal(err)
	}
	w := res.Worker
	if w.OwnerID != "admin" || w.Pending || w.ApprovedBy != "admin" || w.ApprovedAt != 1500 || w.Kind != WorkerKindPrivate ||
		w.Name != "admin-build-box" || w.EnrollAddr != "192.0.2.10" {
		t.Fatalf("worker = %+v", w)
	}
	if got, err := s.WorkerByPub(ctx, pub(1)); err != nil || got.ID != w.ID {
		t.Fatalf("stored worker = %+v, %v", got, err)
	}
	if got := regByID(t, s, r.ID); got.State != RegistrationApproved || got.DecidedBy != "admin" || got.DecidedAt != 1500 {
		t.Fatalf("request = %+v", got)
	}
	if !slices.Equal(auditActions(t, s), []string{"registration.approve"}) {
		t.Errorf("audit = %v", auditActions(t, s))
	}

	// The owner the admin chose.
	chosen := regRow(2, "carol")
	insertReg(t, s, chosen, 5)
	p := approval(chosen, "admin", true, false)
	p.OwnerID = "nobody"
	if _, err := s.ApproveRegistrationRequest(ctx, p); !errors.Is(err, ErrRegistrationOwnerInvalid) {
		t.Errorf("unknown owner: %v", err)
	}
	if _, err := s.db.Exec(`UPDATE users SET active = 0 WHERE id = 'owner-b'`); err != nil {
		t.Fatal(err)
	}
	p.OwnerID = "owner-b"
	if _, err := s.ApproveRegistrationRequest(ctx, p); !errors.Is(err, ErrRegistrationOwnerInvalid) {
		t.Errorf("inactive owner: %v", err)
	}
	p.OwnerID, p.WorkerID = "u2", NewID()
	if res, err := s.ApproveRegistrationRequest(ctx, p); err != nil || res.Worker.OwnerID != "u2" || res.Worker.ApprovedBy != "admin" {
		t.Fatalf("chosen owner = %+v, %v", res.Worker, err)
	}

	// A linked user owns the Worker; the admin may not name another owner.
	linked := regRow(3, "alice")
	insertReg(t, s, linked, 5)
	p = approval(linked, "admin", true, false)
	p.OwnerID = "u2"
	if _, err := s.ApproveRegistrationRequest(ctx, p); !errors.Is(err, ErrRegistrationOwnerLinked) {
		t.Errorf("another owner for a linked identity: %v", err)
	}
	p.OwnerID = "u1"
	if res, err := s.ApproveRegistrationRequest(ctx, p); err != nil || res.Worker.OwnerID != "u1" {
		t.Fatalf("linked owner = %+v, %v", res.Worker, err)
	}

	// A local Hub account is linked to itself.
	local := regRow(4, "")
	local.ProviderID, local.Issuer, local.Subject, local.Email, local.LocalUserID = "", "", "", "", "u2"
	insertReg(t, s, local, 5)
	if res, err := s.ApproveRegistrationRequest(ctx, approval(local, "admin", true, false)); err != nil || res.Worker.OwnerID != "u2" {
		t.Fatalf("local account = %+v, %v", res.Worker, err)
	}
}

// TestRegistrationApprovalStoreTypedCode: a Hub user approves only their own
// request, with the right code; every wrong code is counted and committed,
// and after five typed approval is closed while an admin can still approve.
func TestRegistrationApprovalStoreTypedCode(t *testing.T) {
	s := openApprovalTest(t)
	ctx := context.Background()
	r := regRow(1, "alice")
	insertReg(t, s, r, 5)

	// Another user, and a request without a linked user, are not theirs.
	if _, err := s.ApproveRegistrationRequest(ctx, approval(r, "u2", false, true)); !errors.Is(err, ErrRegistrationNotApprover) {
		t.Errorf("another user: %v", err)
	}
	unlinked := regRow(2, "bob")
	insertReg(t, s, unlinked, 5)
	if _, err := s.ApproveRegistrationRequest(ctx, approval(unlinked, "u1", false, true)); !errors.Is(err, ErrRegistrationNotApprover) {
		t.Errorf("no linked user: %v", err)
	}
	for i := 1; i <= MaxRegistrationWrongCodes; i++ {
		res, err := s.ApproveRegistrationRequest(ctx, approval(r, "u1", false, false))
		if !errors.Is(err, ErrRegistrationCodeWrong) || res.WrongCodes != i {
			t.Fatalf("wrong code %d: %d, %v", i, res.WrongCodes, err)
		}
		if got := regByID(t, s, r.ID); got.WrongCodes != i || got.State != RegistrationAwaitingApproval {
			t.Fatalf("after wrong code %d: %+v", i, got)
		}
	}
	if _, err := s.ApproveRegistrationRequest(ctx, approval(r, "u1", false, true)); !errors.Is(err, ErrRegistrationCodeClosed) {
		t.Errorf("the right code after five wrong ones: %v", err)
	}
	if got := regByID(t, s, r.ID); got.WrongCodes != MaxRegistrationWrongCodes {
		t.Errorf("the counter moved past the limit: %+v", got)
	}
	if _, err := s.WorkerByPub(ctx, pub(1)); !errors.Is(err, ErrWorkerNotFound) {
		t.Errorf("a Worker was inserted: %v", err)
	}
	if len(auditActions(t, s)) != 0 {
		t.Errorf("audit = %v", auditActions(t, s))
	}
	if res, err := s.ApproveRegistrationRequest(ctx, approval(r, "admin", true, false)); err != nil || res.Worker.OwnerID != "u1" {
		t.Fatalf("admin after the limit = %+v, %v", res.Worker, err)
	}

	// The right code approves; the user owns the Worker, whose name gets a
	// suffix in the owner's space.
	own := regRow(3, "alice")
	insertReg(t, s, own, 5)
	if _, err := s.ApproveRegistrationRequest(ctx, approval(own, "u1", false, false)); !errors.Is(err, ErrRegistrationCodeWrong) {
		t.Fatal(err)
	}
	res, err := s.ApproveRegistrationRequest(ctx, approval(own, "u1", false, true))
	if err != nil || res.Worker.OwnerID != "u1" || res.Worker.ApprovedBy != "u1" || res.Worker.Name != "u1-build-box-2" {
		t.Fatalf("typed approval = %+v, %v", res.Worker, err)
	}
	if got := regByID(t, s, own.ID); got.State != RegistrationApproved || got.DecidedBy != "u1" || got.WrongCodes != 1 {
		t.Fatalf("request = %+v", got)
	}
}

// TestRegistrationApprovalStoreConditions: the approval takes effect only for
// the request named by its id and Worker key, while it waits for approval
// under the recorded root, for an approver who holds the right now, and for
// a key that was neither removed nor is a Worker.
func TestRegistrationApprovalStoreConditions(t *testing.T) {
	ctx := context.Background()
	refused := func(t *testing.T, s *Store, p ApproveRegistrationParams, want error) {
		t.Helper()
		if _, err := s.ApproveRegistrationRequest(ctx, p); !errors.Is(err, want) {
			t.Errorf("approval = %v, want %v", err, want)
		}
		if _, err := s.WorkerByID(ctx, p.WorkerID); !errors.Is(err, ErrWorkerNotFound) {
			t.Errorf("a Worker was inserted: %v", err)
		}
	}

	t.Run("id and key", func(t *testing.T) {
		s := openApprovalTest(t)
		r := regRow(1, "bob")
		insertReg(t, s, r, 5)
		p := approval(r, "admin", true, false)
		p.ID = NewID()
		refused(t, s, p, ErrRegistrationNotFound)
		p = approval(r, "admin", true, false)
		p.WorkerPub = pub(2)
		refused(t, s, p, ErrRegistrationNotFound)
	})

	t.Run("approver", func(t *testing.T) {
		s := openApprovalTest(t)
		r := regRow(1, "alice")
		insertReg(t, s, r, 5)
		refused(t, s, approval(r, "u2", true, false), ErrRegistrationNotApprover) // not an admin
		refused(t, s, approval(r, "nobody", true, false), ErrRegistrationNotApprover)
		if _, err := s.db.Exec(`UPDATE users SET active = 0 WHERE id IN ('admin', 'u1')`); err != nil {
			t.Fatal(err)
		}
		refused(t, s, approval(r, "admin", true, false), ErrRegistrationNotApprover)
		refused(t, s, approval(r, "u1", false, true), ErrRegistrationNotApprover)
	})

	t.Run("open", func(t *testing.T) {
		s := openApprovalTest(t)
		r := regRow(1, "bob")
		insertReg(t, s, r, 5)
		p := approval(r, "admin", true, false)
		p.NowMS = r.ExpiresAt
		refused(t, s, p, ErrRegistrationNotOpen)
		if err := s.RejectRegistrationRequest(ctx, RejectRegistrationParams{ID: r.ID, DecidedBy: "admin", Admin: true, NowMS: 1400}); err != nil {
			t.Fatal(err)
		}
		refused(t, s, approval(r, "admin", true, false), ErrRegistrationNotOpen)
	})

	t.Run("root", func(t *testing.T) {
		s := openApprovalTest(t)
		r := regRow(1, "bob")
		insertReg(t, s, r, 5)
		if _, err := s.db.Exec(`UPDATE hub_identity SET fingerprint = 'another-root'`); err != nil {
			t.Fatal(err)
		}
		refused(t, s, approval(r, "admin", true, false), ErrRootChanged)
	})

	t.Run("removed or enrolled key", func(t *testing.T) {
		s := openApprovalTest(t)
		removed, enrolled := regRow(1, "bob"), regRow(2, "carol")
		insertReg(t, s, removed, 5)
		insertReg(t, s, enrolled, 5)
		w := worker(NewID(), 1, "owner", "old")
		if err := s.InsertWorker(ctx, nil, w); err != nil {
			t.Fatal(err)
		}
		if err := s.TombstoneWorker(ctx, w.ID, "admin", 1100); err != nil {
			t.Fatal(err)
		}
		refused(t, s, approval(removed, "admin", true, false), ErrWorkerTombstoned)
		if err := s.InsertWorker(ctx, nil, worker(NewID(), 2, "owner", "other")); err != nil {
			t.Fatal(err)
		}
		refused(t, s, approval(enrolled, "admin", true, false), ErrWorkerExists)
		for _, r := range []RegistrationRequestRow{removed, enrolled} {
			if got := regByID(t, s, r.ID); got.State != RegistrationAwaitingApproval {
				t.Errorf("request = %+v", got)
			}
		}
	})
}

// TestRegistrationApprovalStoreRaces: of two decisions that race, exactly one
// takes effect: two approvals, and an approval and a rejection.
func TestRegistrationApprovalStoreRaces(t *testing.T) {
	s := openApprovalTest(t)
	ctx := context.Background()
	for i := range 20 {
		r := regRow(byte(10+i), "alice")
		insertReg(t, s, r, 50)
		var (
			wg         sync.WaitGroup
			errA, errB error
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, errA = s.ApproveRegistrationRequest(ctx, approval(r, "admin", true, false))
		}()
		go func() {
			defer wg.Done()
			if i%2 == 0 {
				_, errB = s.ApproveRegistrationRequest(ctx, approval(r, "u1", false, true))
				return
			}
			errB = s.RejectRegistrationRequest(ctx, RejectRegistrationParams{ID: r.ID, DecidedBy: "u1", NowMS: 1500})
		}()
		wg.Wait()
		if (errA == nil) == (errB == nil) {
			t.Fatalf("race %d: %v, %v", i, errA, errB)
		}
		for _, err := range []error{errA, errB} {
			if err != nil && !errors.Is(err, ErrRegistrationNotOpen) {
				t.Fatalf("race %d: %v", i, err)
			}
		}
		n := 0
		if _, err := s.WorkerByPub(ctx, r.WorkerPub); err == nil {
			n = 1
		}
		got := regByID(t, s, r.ID)
		if want := map[string]int{RegistrationApproved: 1, RegistrationRejected: 0}[got.State]; n != want ||
			(got.State != RegistrationApproved && got.State != RegistrationRejected) {
			t.Fatalf("race %d: state %s, %d Workers", i, got.State, n)
		}
	}
}

// TestRegistrationDecisionUnderTheLock: the decision time is read once the
// transaction holds the write lock, so a decision that waited past the
// deadline is refused; the rejecting caller's right is checked in the same
// transaction (an admin demoted or a link removed meanwhile is refused).
func TestRegistrationDecisionUnderTheLock(t *testing.T) {
	s := openApprovalTest(t)
	ctx := context.Background()
	late := func() int64 { return 1000 + hourMS }

	r := regRow(1, "bob")
	insertReg(t, s, r, 5)
	p := approval(r, "admin", true, false)
	p.Now = late
	if _, err := s.ApproveRegistrationRequest(ctx, p); !errors.Is(err, ErrRegistrationNotOpen) {
		t.Errorf("approval after the deadline: %v", err)
	}
	if err := s.RejectRegistrationRequest(ctx, RejectRegistrationParams{ID: r.ID, DecidedBy: "admin", Admin: true, NowMS: 1500, Now: late}); !errors.Is(err, ErrRegistrationNotOpen) {
		t.Errorf("rejection after the deadline: %v", err)
	}
	p.Now = func() int64 { return 1600 }
	if res, err := s.ApproveRegistrationRequest(ctx, p); err != nil || res.Worker.ApprovedAt != 1600 {
		t.Fatalf("approval = %+v, %v", res.Worker, err)
	}

	// Alice's request, linked to u1.
	a := regRow(2, "alice")
	insertReg(t, s, a, 5)
	for _, c := range []struct {
		name, by string
		admin    bool
	}{{"not linked", "u2", false}, {"not an admin", "u1", true}, {"unknown", "nobody", true}} {
		if err := s.RejectRegistrationRequest(ctx, RejectRegistrationParams{ID: a.ID, DecidedBy: c.by, Admin: c.admin, NowMS: 1500}); !errors.Is(err, ErrRegistrationNotApprover) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if _, err := s.db.Exec(`DELETE FROM user_roles WHERE user_id = 'admin'`); err != nil {
		t.Fatal(err)
	}
	if err := s.RejectRegistrationRequest(ctx, RejectRegistrationParams{ID: a.ID, DecidedBy: "admin", Admin: true, NowMS: 1500}); !errors.Is(err, ErrRegistrationNotApprover) {
		t.Errorf("demoted admin: %v", err)
	}
	if err := s.RejectRegistrationRequest(ctx, RejectRegistrationParams{ID: a.ID, DecidedBy: "u1", NowMS: 1500, Now: func() int64 { return 1700 },
		Audit: &AuditRow{ID: NewID(), TS: 1, Actor: "u1", Action: "registration.reject", Target: a.ID, Outcome: "rejected"}}); err != nil {
		t.Fatal(err)
	}
	if got := regByID(t, s, a.ID); got.State != RegistrationRejected || got.DecidedAt != 1700 {
		t.Errorf("request = %+v", got)
	}
	rows, err := s.ListAudit(ctx, AuditQuery{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Action == "registration.reject" && row.TS != 1700 {
			t.Errorf("audit time = %d", row.TS)
		}
	}
}
