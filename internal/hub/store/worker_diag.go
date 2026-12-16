package store

// Diagnostics of a Worker's connection and device (Android hands-off plan,
// AND-08, contract C2), table worker_diag (migration 0055).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// WorkerDiagRow is the stored diagnostics of one Worker. A row recorded
// under another owner than the current one is returned empty.
type WorkerDiagRow struct {
	// DeviceStatus is the last device status document; DeviceStatusAt when
	// the Hub received it (zero without one).
	DeviceStatus   []byte
	DeviceStatusAt time.Time
	// LastDisconnect is the JSON of the last end of a connection; nil
	// without one.
	LastDisconnect []byte
	// EarlierDisconnects is the JSON array of the ends before the last one
	// (newest last); nil without any.
	EarlierDisconnects []byte
}

// SaveWorkerDeviceStatus stores the last device status of a Worker for its
// owner ownerID. An unknown or removed Worker is no error.
func (s *Store) SaveWorkerDeviceStatus(ctx context.Context, workerID, ownerID string, status []byte, at time.Time) error {
	return s.saveWorkerDiag(ctx, workerID, ownerID,
		`device_status = ?3, device_status_at = ?4`, string(status), at.UnixMilli())
}

// SaveWorkerEarlierDisconnects stores the ends before the last one (a JSON
// array) for the owner ownerID. An unknown or removed Worker is no error.
func (s *Store) SaveWorkerEarlierDisconnects(ctx context.Context, workerID, ownerID string, recs []byte) error {
	return s.saveWorkerDiag(ctx, workerID, ownerID, `earlier_disconnects = ?3`, string(recs), nil)
}

// SaveWorkerDisconnect stores the last end of a Worker's connection for its
// owner ownerID. An unknown or removed Worker is no error.
func (s *Store) SaveWorkerDisconnect(ctx context.Context, workerID, ownerID string, rec []byte) error {
	return s.saveWorkerDiag(ctx, workerID, ownerID, `last_disconnect = ?3`, string(rec), nil)
}

func (s *Store) saveWorkerDiag(ctx context.Context, workerID, ownerID, set string, v any, at any) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var owner string
		err := tx.QueryRowContext(ctx, `SELECT owner_id FROM workers WHERE id = ?`, workerID).Scan(&owner)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("store: save worker diagnostics: %w", err)
		}
		if owner != ownerID {
			// Recorded under a former owner: never kept for the new one.
			return nil
		}
		now := time.Now().UnixMilli()
		// A row of a former owner is replaced whole.
		if _, err := tx.ExecContext(ctx, `DELETE FROM worker_diag WHERE worker_id = ?1 AND owner_id <> ?2`, workerID, ownerID); err != nil {
			return fmt.Errorf("store: save worker diagnostics: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO worker_diag (worker_id, owner_id, updated_at) VALUES (?1, ?2, ?5)
			ON CONFLICT (worker_id) DO NOTHING`, workerID, ownerID, v, at, now); err != nil {
			return fmt.Errorf("store: save worker diagnostics: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE worker_diag SET `+set+`, updated_at = ?5 WHERE worker_id = ?1 AND owner_id = ?2`,
			workerID, ownerID, v, at, now); err != nil {
			return fmt.Errorf("store: save worker diagnostics: %w", err)
		}
		return nil
	})
}

// WorkerDiag returns the stored diagnostics of a Worker, empty when there
// are none or they were recorded under another owner than ownerID.
func (s *Store) WorkerDiag(ctx context.Context, workerID, ownerID string) (WorkerDiagRow, error) {
	var (
		row    WorkerDiagRow
		status sql.NullString
		at     sql.NullInt64
		last   sql.NullString
		older  sql.NullString
	)
	err := s.db.QueryRowContext(ctx, `SELECT device_status, device_status_at, last_disconnect, earlier_disconnects FROM worker_diag
		WHERE worker_id = ? AND owner_id = ?`, workerID, ownerID).Scan(&status, &at, &last, &older)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return WorkerDiagRow{}, nil
	case err != nil:
		return WorkerDiagRow{}, fmt.Errorf("store: read worker diagnostics: %w", err)
	}
	if status.Valid && status.String != "" {
		row.DeviceStatus = []byte(status.String)
	}
	if at.Valid {
		row.DeviceStatusAt = time.UnixMilli(at.Int64)
	}
	if last.Valid && last.String != "" {
		row.LastDisconnect = []byte(last.String)
	}
	if older.Valid && older.String != "" {
		row.EarlierDisconnects = []byte(older.String)
	}
	return row, nil
}

// WorkerLastSeen returns when the Worker was last seen connected (unix
// milliseconds; its enrolment time when never seen), shifted over the time
// the Hub did not run, as the automatic removal counts it.
func (s *Store) WorkerLastSeen(ctx context.Context, id string) (int64, error) {
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT `+lastSeen+` FROM workers WHERE id = ?`, id).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrWorkerNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("store: read worker last seen: %w", err)
	}
	return at, nil
}
