package store

// The Unattended preset of an Android Worker (contract C1), table
// worker_unattended. A Worker with a row is unattended; the row records the
// administrator who assigned it and when.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrWorkerPending: the Worker waits for approval, so the Unattended preset
// cannot be assigned to it yet.
var ErrWorkerPending = errors.New("store: the worker waits for approval")

// WorkerUnattended is the stored Unattended preset of one Worker.
type WorkerUnattended struct {
	// By is the user id of the administrator who assigned it.
	By string
	// At is when it was assigned (unix milliseconds).
	At int64
}

// UnattendedHidden is what assigning the preset did to the Worker's own
// hidden-sessions choice (AND-24).
type UnattendedHidden int

const (
	// UnattendedHiddenUnchanged: the preset was removed, or the Hub setting
	// hidden_sessions is not user-controlled, so nothing was written.
	UnattendedHiddenUnchanged UnattendedHidden = iota
	// UnattendedHiddenAllowed: the Worker had no choice of its own and now
	// allows hidden sessions.
	UnattendedHiddenAllowed
	// UnattendedHiddenKeptAllow: the Worker already allowed them.
	UnattendedHiddenKeptAllow
	// UnattendedHiddenKeptRefuse: the Worker's explicit choice refuses them;
	// it was kept.
	UnattendedHiddenKeptRefuse
)

// WorkerUnattendedOf returns the Unattended preset of one Worker; ok is false
// when it is not unattended. It does not check that the Worker exists.
func (s *Store) WorkerUnattendedOf(ctx context.Context, workerID string) (WorkerUnattended, bool, error) {
	var u WorkerUnattended
	err := s.db.QueryRowContext(ctx, `SELECT updated_by, updated_at FROM worker_unattended WHERE worker_id = ?`, workerID).Scan(&u.By, &u.At)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return WorkerUnattended{}, false, nil
	case err != nil:
		return WorkerUnattended{}, false, fmt.Errorf("store: read worker unattended: %w", err)
	}
	return u, true, nil
}

// IsWorkerUnattended reports whether the Worker is unattended (the Hub helper
// of contract C1).
func (s *Store) IsWorkerUnattended(ctx context.Context, workerID string) (bool, error) {
	_, ok, err := s.WorkerUnattendedOf(ctx, workerID)
	return ok, err
}

// ListWorkerUnattended returns every unattended Worker by id.
func (s *Store) ListWorkerUnattended(ctx context.Context) (map[string]WorkerUnattended, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT worker_id, updated_by, updated_at FROM worker_unattended`)
	if err != nil {
		return nil, fmt.Errorf("store: list worker unattended: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]WorkerUnattended{}
	for rows.Next() {
		var id string
		var u WorkerUnattended
		if err := rows.Scan(&id, &u.By, &u.At); err != nil {
			return nil, fmt.Errorf("store: list worker unattended: %w", err)
		}
		out[id] = u
	}
	return out, rows.Err()
}

// SetWorkerUnattended assigns (on) or removes the Unattended preset of an
// approved Worker in one transaction. by is the user id of the authorizing
// administrator. With on and hiddenUserControlled (the Hub setting
// hidden_sessions is user-controlled), a Worker without its own
// hidden-sessions choice is set to allow (AND-24); an explicit choice is kept
// and reported. It returns changed=false when the Worker already had the
// requested state, [ErrWorkerNotFound] for an unknown Worker and
// [ErrWorkerPending] for one that waits for approval.
func (s *Store) SetWorkerUnattended(ctx context.Context, workerID string, on, hiddenUserControlled bool, by string) (changed bool, hidden UnattendedHidden, err error) {
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		changed, hidden, err = s.setWorkerUnattendedTx(ctx, tx, workerID, on, hiddenUserControlled, by)
		return err
	})
	return changed, hidden, err
}

// setWorkerUnattendedTx is SetWorkerUnattended inside tx.
func (s *Store) setWorkerUnattendedTx(ctx context.Context, tx *sql.Tx, workerID string, on, hiddenUserControlled bool, by string) (changed bool, hidden UnattendedHidden, err error) {
	err = func() error {
		changed, hidden = false, UnattendedHiddenUnchanged
		pending, err := s.WorkerPendingTx(ctx, tx, workerID)
		if err != nil {
			return err
		}
		if pending {
			return ErrWorkerPending
		}
		var had int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM worker_unattended WHERE worker_id = ?`, workerID).Scan(&had); err != nil {
			return fmt.Errorf("store: read worker unattended: %w", err)
		}
		now := time.Now().UnixMilli()
		if !on {
			if had == 0 {
				return nil
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM worker_unattended WHERE worker_id = ?`, workerID); err != nil {
				return fmt.Errorf("store: clear worker unattended: %w", err)
			}
			changed = true
			return bumpPolicyRevision(ctx, tx, workerID, now)
		}
		if had == 0 {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO worker_unattended (worker_id, updated_by, updated_at) VALUES (?1, ?2, ?3)`,
				workerID, by, now); err != nil {
				return fmt.Errorf("store: set worker unattended: %w", err)
			}
			changed = true
			if err := bumpPolicyRevision(ctx, tx, workerID, now); err != nil {
				return err
			}
		}
		// AND-38: the assignment maps the device's legacy Ask once (Hub
		// Manual, app Automatic); the precedence keeps Manual over the preset.
		if _, err := s.migrateAskTx(ctx, tx, workerID, by, now, true); err != nil {
			return err
		}
		if !hiddenUserControlled {
			return nil
		}
		var allow int
		err = tx.QueryRowContext(ctx, `SELECT allow FROM worker_hidden_sessions WHERE worker_id = ?`, workerID).Scan(&allow)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO worker_hidden_sessions (worker_id, allow, updated_by, updated_at) VALUES (?1, 1, ?2, ?3)`,
				workerID, by, now); err != nil {
				return fmt.Errorf("store: allow hidden sessions for unattended: %w", err)
			}
			hidden = UnattendedHiddenAllowed
		case err != nil:
			return fmt.Errorf("store: read worker hidden sessions: %w", err)
		case allow != 0:
			hidden = UnattendedHiddenKeptAllow
		default:
			hidden = UnattendedHiddenKeptRefuse
		}
		return nil
	}()
	return changed, hidden, err
}

// UnattendedWorkers returns the ids of every unattended Worker as a set.
func (s *Store) UnattendedWorkers(ctx context.Context) (map[string]bool, error) {
	all, err := s.ListWorkerUnattended(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(all))
	for id := range all {
		out[id] = true
	}
	return out, nil
}
