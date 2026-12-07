package store

import (
	"context"
	"database/sql"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// holdWriter runs a competing write transaction that holds the write lock
// and runs change in it. The returned function commits it; the decisions
// started meanwhile wait for that commit.
func holdWriter(t *testing.T, s *Store, change func(tx *sql.Tx) error) (commit func()) {
	t.Helper()
	held, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- s.Tx(context.Background(), func(tx *sql.Tx) error {
			if change != nil {
				if err := change(tx); err != nil {
					return err
				}
			}
			close(held)
			<-release
			return nil
		})
	}()
	select {
	case <-held:
	case err := <-done:
		t.Fatalf("competing writer: %v", err)
	}
	return func() {
		close(release)
		if err := <-done; err != nil {
			t.Fatalf("competing writer: %v", err)
		}
	}
}

// whileHeld starts op while a competing writer holds the write lock, lets
// op queue behind it, runs between (still under the competing writer's
// lock, before op could have taken it) and then releases the writer. It
// returns op's result.
func whileHeld(t *testing.T, s *Store, change func(tx *sql.Tx) error, between func(), op func() error) error {
	t.Helper()
	commit := holdWriter(t, s, change)
	res := make(chan error, 1)
	go func() { res <- op() }()
	// op queues for the write lock; a check made before the lock would run
	// now and see the state before the change.
	time.Sleep(150 * time.Millisecond)
	select {
	case err := <-res:
		commit()
		t.Fatalf("the decision did not wait for the competing writer: %v", err)
	default:
	}
	if between != nil {
		between()
	}
	commit()
	return <-res
}

// TestRegistrationDecisionWaitsForTheWriter: the time and the decider's
// right are read inside the decision transaction, after it waited for a
// competing writer, not before (follow-ups A3/A9/A10): a clock that passes
// the deadline, an admin demoted or a linked user who loses the last Hub
// role while the decision waits refuse it, and nothing is written.
func TestRegistrationDecisionWaitsForTheWriter(t *testing.T) {
	ctx := context.Background()
	deleteRoles := func(user string) func(tx *sql.Tx) error {
		return func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `DELETE FROM user_roles WHERE user_id = ?`, user)
			return err
		}
	}
	unchanged := func(t *testing.T, s *Store, r RegistrationRequestRow) {
		t.Helper()
		if got := regByID(t, s, r.ID); got.State != RegistrationAwaitingApproval {
			t.Errorf("request = %+v", got)
		}
		if _, err := s.WorkerByPub(ctx, r.WorkerPub); err == nil {
			t.Error("a Worker was stored")
		}
		if got := auditActions(t, s); len(got) != 0 {
			t.Errorf("audit = %v", got)
		}
	}

	t.Run("clock passes the deadline", func(t *testing.T) {
		s := openApprovalTest(t)
		r := regRow(1, "bob")
		insertReg(t, s, r, 5)
		var now atomic.Int64
		now.Store(1500)
		clock := func() int64 { return now.Load() }
		late := func() { now.Store(1000 + hourMS) }
		p := approval(r, "admin", true, false)
		p.Now = clock
		if err := whileHeld(t, s, nil, late, func() error { _, err := s.ApproveRegistrationRequest(ctx, p); return err }); !errors.Is(err, ErrRegistrationNotOpen) {
			t.Errorf("approval: %v", err)
		}
		now.Store(1500)
		if err := whileHeld(t, s, nil, late, func() error {
			return s.RejectRegistrationRequest(ctx, RejectRegistrationParams{ID: r.ID, DecidedBy: "admin", Admin: true, NowMS: 1500, Now: clock,
				Audit: &AuditRow{ID: NewID(), TS: 1, Actor: "admin", Action: "registration.reject", Target: r.ID, Outcome: "rejected"}})
		}); !errors.Is(err, ErrRegistrationNotOpen) {
			t.Errorf("rejection: %v", err)
		}
		unchanged(t, s, r)
	})

	t.Run("admin demoted", func(t *testing.T) {
		s := openApprovalTest(t)
		r := regRow(1, "bob")
		insertReg(t, s, r, 5)
		if err := whileHeld(t, s, deleteRoles("admin"), nil, func() error {
			_, err := s.ApproveRegistrationRequest(ctx, approval(r, "admin", true, false))
			return err
		}); !errors.Is(err, ErrRegistrationNotApprover) {
			t.Errorf("approval: %v", err)
		}
		unchanged(t, s, r)
	})

	// A9: a linked user who loses the last Hub role (the identity
	// provider's grant) keeps an active, linked account but has no Hub
	// access; the decision checks that access in its transaction.
	t.Run("linked user loses Hub access", func(t *testing.T) {
		s := openApprovalTest(t)
		r := regRow(2, "alice")
		insertReg(t, s, r, 5)
		if err := whileHeld(t, s, deleteRoles("u1"), nil, func() error {
			return s.RejectRegistrationRequest(ctx, RejectRegistrationParams{ID: r.ID, DecidedBy: "u1", NowMS: 1500,
				Audit: &AuditRow{ID: NewID(), TS: 1, Actor: "u1", Action: "registration.reject", Target: r.ID, Outcome: "rejected"}})
		}); !errors.Is(err, ErrRegistrationNotApprover) {
			t.Errorf("rejection: %v", err)
		}
		if _, err := s.ApproveRegistrationRequest(ctx, approval(r, "u1", false, true)); !errors.Is(err, ErrRegistrationNotApprover) {
			t.Errorf("approval: %v", err)
		}
		unchanged(t, s, r)
	})
}
