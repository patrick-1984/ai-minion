package store

// The current Android app update attempt of each Worker (AND-04), table
// android_update_attempt: the Hub's automatic updates persist what they sent
// and when they retry, so a restart neither repeats nor forgets an attempt.

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// States of an Android update attempt.
const (
	AndroidAttemptSent      = "sent"
	AndroidAttemptRetry     = "retry"
	AndroidAttemptExhausted = "exhausted"
	AndroidAttemptBlocked   = "blocked"
	AndroidAttemptSucceeded = "succeeded"
)

// AndroidUpdateAttempt is the current attempt of one Worker.
type AndroidUpdateAttempt struct {
	WorkerID string
	// Build is the Android build the attempt installs, Tag the exact release
	// sent and SHA256 the signed APK digest.
	Build, Tag, SHA256 string
	State              string
	// Tries counts the sends of this attempt.
	Tries int
	// StartedAt is the first send, SentAt the last one; NextAt is when a
	// retry is due (zero when none is).
	StartedAt, SentAt, NextAt time.Time
	// Reason is the last failure or refusal.
	Reason string
	// Actor is the administrator whose rights the Hub used.
	Actor     string
	UpdatedAt time.Time
}

// ListAndroidUpdateAttempts returns the attempt of every Worker that has one.
func (s *Store) ListAndroidUpdateAttempts(ctx context.Context) (map[string]AndroidUpdateAttempt, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT worker_id, build, tag, sha256, state, tries, started_at, sent_at, next_at, reason, actor, updated_at
		FROM android_update_attempt`)
	if err != nil {
		return nil, fmt.Errorf("store: list android update attempts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]AndroidUpdateAttempt{}
	for rows.Next() {
		var a AndroidUpdateAttempt
		var started, sent, updated int64
		var next sql.NullInt64
		if err := rows.Scan(&a.WorkerID, &a.Build, &a.Tag, &a.SHA256, &a.State, &a.Tries, &started, &sent, &next, &a.Reason, &a.Actor, &updated); err != nil {
			return nil, fmt.Errorf("store: list android update attempts: %w", err)
		}
		a.StartedAt, a.SentAt, a.UpdatedAt = time.UnixMilli(started), time.UnixMilli(sent), time.UnixMilli(updated)
		if next.Valid {
			a.NextAt = time.UnixMilli(next.Int64)
		}
		out[a.WorkerID] = a
	}
	return out, rows.Err()
}

// PutAndroidUpdateAttempt stores the attempt of a Worker, replacing the
// previous one. It returns [ErrWorkerNotFound] for an unknown Worker.
func (s *Store) PutAndroidUpdateAttempt(ctx context.Context, a AndroidUpdateAttempt) error {
	switch a.State {
	case AndroidAttemptSent, AndroidAttemptRetry, AndroidAttemptExhausted, AndroidAttemptBlocked, AndroidAttemptSucceeded:
	default:
		return fmt.Errorf("store: unknown android update attempt state %q", a.State)
	}
	var next any
	if !a.NextAt.IsZero() {
		next = a.NextAt.UnixMilli()
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var one int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM workers WHERE id = ?`, a.WorkerID).Scan(&one)
		if err := rowErr("read worker", err); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO android_update_attempt (worker_id, build, tag, sha256, state, tries, started_at, sent_at, next_at, reason, actor, updated_at)
			 VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12)
			 ON CONFLICT (worker_id) DO UPDATE SET build = ?2, tag = ?3, sha256 = ?4, state = ?5, tries = ?6, started_at = ?7,
			   sent_at = ?8, next_at = ?9, reason = ?10, actor = ?11, updated_at = ?12`,
			a.WorkerID, a.Build, a.Tag, a.SHA256, a.State, a.Tries, a.StartedAt.UnixMilli(), a.SentAt.UnixMilli(), next,
			a.Reason, a.Actor, time.Now().UnixMilli()); err != nil {
			return fmt.Errorf("store: put android update attempt: %w", err)
		}
		return nil
	})
}

// DeleteAndroidUpdateAttempt removes the attempt of a Worker (explicit Retry
// starts afresh).
func (s *Store) DeleteAndroidUpdateAttempt(ctx context.Context, workerID string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM android_update_attempt WHERE worker_id = ?`, workerID); err != nil {
		return fmt.Errorf("store: delete android update attempt: %w", err)
	}
	return nil
}
