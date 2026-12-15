package store

import (
	"context"
	"fmt"
)

// DeleteSessionControlOfWorker deletes the control rows of the Worker on ex:
// its People and API keys switch, its v0.8 session-control rows, its hidden
// sessions, its app update policy and its Unattended preset. It runs in the open transaction of a
// reassignment or a removal, next to [Store.DeleteTrustOfWorker], so no
// setting decided for the old owner survives (its grants end with their own
// triggers). It returns the number of rows deleted.
func (s *Store) DeleteSessionControlOfWorker(ctx context.Context, ex Execer, workerID string) (int64, error) {
	if ex == nil {
		ex = s.db
	}
	var total int64
	for _, q := range []string{
		`DELETE FROM worker_control WHERE worker_id = ?1`,
		`DELETE FROM session_control WHERE worker_id = ?1`,
		// The Worker's own hidden-sessions choice was the old owner's (v0.23.0).
		`DELETE FROM worker_hidden_sessions WHERE worker_id = ?1`,
		// So was the Hub's update policy of it (v0.24.0).
		`DELETE FROM worker_app_update WHERE worker_id = ?1`,
		// And the Unattended preset an administrator assigned (C1).
		`DELETE FROM worker_unattended WHERE worker_id = ?1`,
	} {
		res, err := ex.ExecContext(ctx, q, workerID)
		if err != nil {
			return total, fmt.Errorf("store: delete minion control of worker: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return total, fmt.Errorf("store: delete minion control of worker: %w", err)
		}
		total += n
	}
	return total, nil
}
