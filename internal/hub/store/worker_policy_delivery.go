package store

// Live delivery of a device's Hub policy (D10), tables worker_policy_delivery
// and worker_platform.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// PolicyDelivery is the delivery state of one Worker's Hub policy.
type PolicyDelivery struct {
	Revision, Applied uint64
}

// Pending reports whether a change waits for the Worker's acknowledgement.
func (d PolicyDelivery) Pending() bool { return d.Revision > d.Applied }

// bumpPolicyRevision records a change of the Worker's Hub policy in tx.
func bumpPolicyRevision(ctx context.Context, tx *sql.Tx, workerID string, now int64) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO worker_policy_delivery (worker_id, revision, applied_revision, updated_at) VALUES (?1, 1, 0, ?2)
		 ON CONFLICT (worker_id) DO UPDATE SET revision = revision + 1, updated_at = ?2`, workerID, now)
	if err != nil {
		return fmt.Errorf("store: record the Hub policy change: %w", err)
	}
	return nil
}

// WorkerPolicyDelivery returns the delivery state of one Worker; ok is false
// when it has none.
func (s *Store) WorkerPolicyDelivery(ctx context.Context, workerID string) (PolicyDelivery, bool, error) {
	var d PolicyDelivery
	err := s.db.QueryRowContext(ctx, `SELECT revision, applied_revision FROM worker_policy_delivery WHERE worker_id = ?`, workerID).
		Scan(&d.Revision, &d.Applied)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return PolicyDelivery{}, false, nil
	case err != nil:
		return PolicyDelivery{}, false, fmt.Errorf("store: read the Hub policy delivery: %w", err)
	}
	return d, true, nil
}

// ListPolicyDeliveries returns the delivery state of every Worker with one.
func (s *Store) ListPolicyDeliveries(ctx context.Context) (map[string]PolicyDelivery, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT worker_id, revision, applied_revision FROM worker_policy_delivery`)
	if err != nil {
		return nil, fmt.Errorf("store: list the Hub policy deliveries: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]PolicyDelivery{}
	for rows.Next() {
		var id string
		var d PolicyDelivery
		if err := rows.Scan(&id, &d.Revision, &d.Applied); err != nil {
			return nil, fmt.Errorf("store: list the Hub policy deliveries: %w", err)
		}
		out[id] = d
	}
	return out, rows.Err()
}

// MarkWorkerPolicyApplied records that the Worker acknowledged revision; an
// acknowledgement of an older revision than the stored one changes nothing.
func (s *Store) MarkWorkerPolicyApplied(ctx context.Context, workerID string, revision uint64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE worker_policy_delivery SET applied_revision = ?2, updated_at = ?3
		 WHERE worker_id = ?1 AND revision = ?2 AND applied_revision < ?2`, workerID, revision, time.Now().UnixMilli())
	if err != nil {
		return fmt.Errorf("store: record the Hub policy acknowledgement: %w", err)
	}
	return nil
}

// SetWorkerPlatform stores the operating system of the Worker's signed hello.
func (s *Store) SetWorkerPlatform(ctx context.Context, workerID, os string) error {
	if os == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO worker_platform (worker_id, os, seen_at) SELECT ?1, ?2, ?3 WHERE EXISTS (SELECT 1 FROM workers WHERE id = ?1)
		 ON CONFLICT (worker_id) DO UPDATE SET os = ?2, seen_at = ?3`, workerID, os, time.Now().UnixMilli())
	if err != nil {
		return fmt.Errorf("store: record the Worker platform: %w", err)
	}
	return nil
}

// WorkerPlatform returns the operating system of the Worker's last signed
// hello, "" when the Hub has not seen one.
func (s *Store) WorkerPlatform(ctx context.Context, workerID string) (string, error) {
	var os string
	err := s.db.QueryRowContext(ctx, `SELECT os FROM worker_platform WHERE worker_id = ?`, workerID).Scan(&os)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("store: read the Worker platform: %w", err)
	}
	return os, nil
}

// BumpAndroidPolicyRevisions records a Hub-wide change of the device policy
// (the Hub's file transfer policy, gate finding 24) for every approved Worker
// last seen as Android, so each is offered the new policy.
func (s *Store) BumpAndroidPolicyRevisions(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO worker_policy_delivery (worker_id, revision, applied_revision, updated_at)
		 SELECT w.id, 1, 0, ?1 FROM workers w JOIN worker_platform p ON p.worker_id = w.id
		 WHERE w.approval != 'pending' AND p.os = 'android'
		 ON CONFLICT (worker_id) DO UPDATE SET revision = revision + 1, updated_at = ?1`, time.Now().UnixMilli())
	if err != nil {
		return fmt.Errorf("store: record the Hub policy change: %w", err)
	}
	return nil
}
