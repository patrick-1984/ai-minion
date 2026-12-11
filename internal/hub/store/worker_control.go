package store

// The switch "People and API keys" of a Worker (worker_control.user_managed,
// v0.9.0): persons and API keys may use the Worker's sessions. It is never
// about sessions of other Workers, which reach a Worker only through grants.
// The other settings of Minion control were dropped by 0054_access_removal.sql.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// WorkerControlRow is the setting of one Worker; a Worker without a row has
// the default (user-managed on).
type WorkerControlRow struct {
	WorkerID    string
	UserManaged bool
}

// WorkerControl returns the setting of a Worker (the default when none).
func (s *Store) WorkerControl(ctx context.Context, workerID string) (WorkerControlRow, error) {
	r := WorkerControlRow{WorkerID: workerID, UserManaged: true}
	var um int
	err := s.db.QueryRowContext(ctx, `SELECT user_managed FROM worker_control WHERE worker_id = ?`, workerID).Scan(&um)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return r, nil
	case err != nil:
		return r, fmt.Errorf("store: read worker control: %w", err)
	}
	r.UserManaged = um == 1
	return r, nil
}

// ListWorkerControl returns the Workers that have a stored setting.
func (s *Store) ListWorkerControl(ctx context.Context) (map[string]WorkerControlRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT worker_id, user_managed FROM worker_control`)
	if err != nil {
		return nil, fmt.Errorf("store: list worker control: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]WorkerControlRow{}
	for rows.Next() {
		var r WorkerControlRow
		var um int
		if err := rows.Scan(&r.WorkerID, &um); err != nil {
			return nil, err
		}
		r.UserManaged = um == 1
		out[r.WorkerID] = r
	}
	return out, rows.Err()
}

// SetWorkerControl changes the user-managed switch of a Worker; nil leaves it
// as it is.
func (s *Store) SetWorkerControl(ctx context.Context, workerID string, userManaged *bool) error {
	return setWorkerControl(ctx, s.db, workerID, userManaged)
}

func optInt(b *bool) any {
	if b == nil {
		return nil
	}
	return boolInt(*b)
}

func setWorkerControl(ctx context.Context, ex Execer, workerID string, userManaged *bool) error {
	_, err := ex.ExecContext(ctx,
		`INSERT INTO worker_control (worker_id, user_managed) VALUES (?1, COALESCE(?2, 1))
		 ON CONFLICT (worker_id) DO UPDATE SET user_managed = COALESCE(?2, user_managed)`,
		workerID, optInt(userManaged))
	if err != nil {
		return fmt.Errorf("store: set worker control: %w", err)
	}
	return nil
}

// checkOwners verifies, inside tx, that each Worker still has the owner the
// change was decided for: a removal or reassignment in between (which deletes
// the Worker's rows) must not be undone by a change in flight.
func checkOwners(ctx context.Context, tx *sql.Tx, owners map[string]string) error {
	for id, want := range owners {
		var owner string
		if err := rowErr("read worker owner", tx.QueryRowContext(ctx, `SELECT owner_id FROM workers WHERE id = ?`, id).Scan(&owner)); err != nil {
			return err
		}
		if owner != want {
			return ErrWorkerOwnerChanged
		}
	}
	return nil
}

// ErrControlChanged is returned by a change that states what its caller saw
// when the stored state is no longer that: someone else changed it meanwhile.
var ErrControlChanged = errors.New("changed by someone else")

// SetWorkerControlIfOwner is [Store.SetWorkerControl] while the Worker still
// has owner.
func (s *Store) SetWorkerControlIfOwner(ctx context.Context, workerID, owner string, userManaged *bool) error {
	return s.SetWorkerControlIfSeen(ctx, workerID, owner, userManaged, nil)
}

// SetWorkerControlIfSeen is [Store.SetWorkerControlIfOwner] with what the
// caller saw: a non-nil ifUserManaged must be the stored value (the default
// for a Worker without a row), checked in the same transaction; otherwise it
// answers [ErrControlChanged] and stores nothing.
func (s *Store) SetWorkerControlIfSeen(ctx context.Context, workerID, owner string, userManaged, ifUserManaged *bool) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if err := checkOwners(ctx, tx, map[string]string{workerID: owner}); err != nil {
			return err
		}
		if ifUserManaged != nil {
			um := 1
			err := tx.QueryRowContext(ctx, `SELECT user_managed FROM worker_control WHERE worker_id = ?`, workerID).Scan(&um)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("store: read worker control: %w", err)
			}
			if *ifUserManaged != (um == 1) {
				return ErrControlChanged
			}
		}
		if err := setWorkerControl(ctx, tx, workerID, userManaged); err != nil {
			return err
		}
		// The switch is part of what the access map of the Worker says.
		return s.MarkPolicyTx(ctx, tx, false, workerID)
	})
}

// WorkerContentManaged reports whether the sessions of a Worker are user-managed,
// in one query: false for a Worker that does not exist (it is being removed), and
// the default (true) only for an existing Worker without a control row.
func (s *Store) WorkerContentManaged(ctx context.Context, workerID string) (bool, error) {
	var um int
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(c.user_managed, 1) FROM workers w
		LEFT JOIN worker_control c ON c.worker_id = w.id WHERE w.id = ?`, workerID).Scan(&um)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("store: read worker control: %w", err)
	}
	return um == 1, nil
}
