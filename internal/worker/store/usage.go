package store

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
)

// UsageRegistration reads explicit acceptance for this enrollment. It does
// not report whether baseline metadata reporting is enabled.
func (s *Store) UsageRegistration(ctx context.Context, workerID string) (bool, error) {
	var granted bool
	err := s.db.QueryRowContext(ctx, `SELECT usage_policy=1 FROM hub_enrollment WHERE id=1 AND worker_id=? AND worker_id<>'' AND owner<>''`, workerID).Scan(&granted)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return granted, err
}

// AcceptUsageRegistration updates only the enrollment the local person saw.
// A concurrent reset, re-pair or reassignment invalidates the selection.
func (s *Store) AcceptUsageRegistration(ctx context.Context, key ed25519.PublicKey, workerID, owner string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE hub_enrollment SET usage_policy=1 WHERE id=1 AND hub_pub=? AND worker_id=? AND owner=? AND owner<>'' AND worker_id<>''`, []byte(key), workerID, owner)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return ErrNotEnrolled
	}
	return err
}

// UsageEnabled reports whether the approved Hub welcome enables monitoring.
func (s *Store) UsageEnabled(ctx context.Context, workerID string) (bool, error) {
	var enabled bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM effective_usage_enrollment WHERE id=1 AND worker_id=?)`, workerID).Scan(&enabled)
	return enabled, err
}

// UsageSource reports why monitoring is enabled. Empty means it is off.
func (s *Store) UsageSource(ctx context.Context, workerID string) (string, error) {
	var source string
	err := s.db.QueryRowContext(ctx, `SELECT CASE WHEN usage_policy=1 THEN 'accepted' ELSE 'default_on' END
 FROM effective_usage_enrollment WHERE id=1 AND worker_id=?`, workerID).Scan(&source)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return source, err
}

// UsageGrantID binds caches and an in-flight scan to the approved Hub, owner
// and Worker identity. The token is local and never leaves this database API.
func (s *Store) UsageGrantID(ctx context.Context, workerID string) (string, error) {
	var token string
	err := s.db.QueryRowContext(ctx, `SELECT grant_id FROM effective_usage_enrollment WHERE id=1 AND worker_id=?`, workerID).Scan(&token)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return token, err
}

func (s *Store) UsageConsent(ctx context.Context, workerID string) string {
	source, _ := s.UsageSource(ctx, workerID)
	return source
}

// LegacyUsageGrantID is the grant token of releases before the owner id
// joined it (v0.20.3 to v0.35.7), for the same effective enrollment. It only
// recognises a profile integration this Worker wrote with that token, so the
// integration can be rewritten with the current one. It authorizes nothing.
func (s *Store) LegacyUsageGrantID(ctx context.Context, workerID string) (string, error) {
	var token string
	err := s.db.QueryRowContext(ctx, `SELECT hex(hub_pub)||':'||worker_id||':'||owner FROM effective_usage_enrollment WHERE id=1 AND worker_id=?`, workerID).Scan(&token)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return token, err
}

// UsageMonitorGrantID verifies the owner and grant in the same enrollment row.
func (s *Store) UsageMonitorGrantID(ctx context.Context, workerID, ownerID string) (string, error) {
	var token string
	err := s.db.QueryRowContext(ctx, `SELECT grant_id FROM effective_usage_enrollment WHERE id=1 AND worker_id=? AND owner_id=? AND owner_id<>''`, workerID, ownerID).Scan(&token)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return token, err
}
