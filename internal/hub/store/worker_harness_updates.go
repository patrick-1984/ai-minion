package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// SetWorkerHarnessUpdates records the Hub's switch of the scheduled harness
// updates of one Worker and who set it. ErrWorkerNotFound for an unknown
// Worker.
func (s *Store) SetWorkerHarnessUpdates(ctx context.Context, workerID string, enabled bool, by string) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var one int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM workers WHERE id = ?`, workerID).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrWorkerNotFound
		}
		if err != nil {
			return fmt.Errorf("store: read worker: %w", err)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO worker_harness_updates (worker_id, enabled, updated_by, updated_at) VALUES (?1, ?2, ?3, ?4)
 ON CONFLICT (worker_id) DO UPDATE SET enabled = ?2, updated_by = ?3, updated_at = ?4`, workerID, enabled, by, time.Now().UnixMilli())
		if err != nil {
			return fmt.Errorf("store: set worker harness updates: %w", err)
		}
		return nil
	})
}

// WorkerHarnessUpdatesEnabled reads the Hub's switch of one Worker; a
// Worker without a row is on.
func (s *Store) WorkerHarnessUpdatesEnabled(ctx context.Context, workerID string) (bool, error) {
	var enabled bool
	err := s.db.QueryRowContext(ctx, `SELECT enabled FROM worker_harness_updates WHERE worker_id = ?`, workerID).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: read worker harness updates: %w", err)
	}
	return enabled, nil
}

// RecordWorkerHarnessUpdates keeps the record a Worker reported. Only a
// valid record of a known Worker is kept.
func (s *Store) RecordWorkerHarnessUpdates(ctx context.Context, workerID string, report ops.HarnessUpdatesResult, at time.Time) error {
	if err := report.Validate(); err != nil {
		return fmt.Errorf("store: invalid harness update record: %w", err)
	}
	body, err := json.Marshal(report)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO worker_harness_updates (worker_id, report, reported_at)
 SELECT ?1, ?2, ?3 FROM workers WHERE id = ?1
 ON CONFLICT (worker_id) DO UPDATE SET report = ?2, reported_at = ?3`, workerID, string(body), at.UnixMilli())
	if err != nil {
		return fmt.Errorf("store: record worker harness updates: %w", err)
	}
	return nil
}
