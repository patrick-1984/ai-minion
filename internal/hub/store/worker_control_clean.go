package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// DeleteSessionControlOfWorker deletes the control rows of the Worker on ex:
// its People and API keys switch, its v0.8 session-control rows, its hidden
// sessions, its app update policy, its Unattended preset and its Android update
// attempt. It runs in the open transaction of a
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
	// And the diagnostics recorded under the old owner (AND-08). A restore
	// can apply its withdrawal list to a database of a release before the
	// table (migration 0055): there is nothing to delete then.
	if _, err := ex.ExecContext(ctx, `DELETE FROM worker_diag WHERE worker_id = ?1`, workerID); err != nil &&
		!strings.Contains(err.Error(), "no such table: worker_diag") {
		return total, fmt.Errorf("store: delete minion control of worker: %w", err)
	}
	// And the Unattended preset an administrator assigned (C1) with its
	// delivery state (D10), and the Android update attempt sent with an
	// administrator's rights (AND-04), and the Hub's switch of the scheduled
	// harness updates with the Worker's last record of them. The tables are newer than archives a
	// restore applies withdrawals to, so each delete runs only where its
	// table exists.
	q, canQuery := ex.(interface {
		QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	})
	for _, table := range []string{"worker_unattended", "worker_policy_delivery", "android_update_attempt", "worker_harness_updates"} {
		if canQuery {
			var n int
			if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&n); err != nil {
				return total, fmt.Errorf("store: delete minion control of worker: %w", err)
			}
			if n == 0 {
				continue
			}
		}
		res, err := ex.ExecContext(ctx, `DELETE FROM `+table+` WHERE worker_id = ?1`, workerID)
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
