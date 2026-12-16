package store

// The current Android app update attempt of each Worker (AND-04), table
// android_update_attempt: the Hub's automatic updates persist what they send
// before they send it, so a restart neither repeats nor forgets an attempt.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// States of an Android update attempt (see migration 0062).
const (
	AndroidAttemptReserved  = "reserved"
	AndroidAttemptSent      = "sent"
	AndroidAttemptUnknown   = "unknown"
	AndroidAttemptRetry     = "retry"
	AndroidAttemptExhausted = "exhausted"
	AndroidAttemptAttention = "attention"
	AndroidAttemptBlocked   = "blocked"
	AndroidAttemptSucceeded = "succeeded"
)

// ErrAttemptChanged means the attempt was written (or removed) by someone
// else since it was read: the caller's write is dropped.
var ErrAttemptChanged = errors.New("store: the android update attempt changed meanwhile")

// AndroidUpdateAttempt is the current attempt of one Worker.
type AndroidUpdateAttempt struct {
	WorkerID string
	// Build is the Android build the attempt installs, Tag the exact release
	// sent and SHA256 the signed APK digest.
	Build, Tag, SHA256 string
	State              string
	// Tries counts the sends of this attempt.
	Tries int
	// Generation is the row's write counter (0: no row yet).
	Generation int64
	// RequestID names the current send; JobID the Worker's job ID once
	// Workers report one (C4).
	RequestID, JobID string
	// RecoveryID is the reserved managed-install submission, if any.
	RecoveryID    string
	RecoveryTries int
	// StartedAt is the first send, SentAt the last one; NextAt is when a
	// retry is due (zero when none is).
	StartedAt, SentAt, NextAt time.Time
	// OutcomeAt is the time of the last Worker result acted on (zero: none).
	OutcomeAt time.Time
	// Reason is the last failure or refusal.
	Reason string
	// Actor is the administrator whose rights the Hub used.
	Actor     string
	UpdatedAt time.Time
}

// ListAndroidUpdateAttempts returns the attempt of every Worker that has one.
func (s *Store) ListAndroidUpdateAttempts(ctx context.Context) (map[string]AndroidUpdateAttempt, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT worker_id, build, tag, sha256, state, tries, generation, request_id, job_id,
		started_at, sent_at, next_at, outcome_at, reason, actor, updated_at, recovery_id, recovery_tries FROM android_update_attempt`)
	if err != nil {
		return nil, fmt.Errorf("store: list android update attempts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]AndroidUpdateAttempt{}
	for rows.Next() {
		var a AndroidUpdateAttempt
		var started, sent, updated int64
		var next, outcome sql.NullInt64
		if err := rows.Scan(&a.WorkerID, &a.Build, &a.Tag, &a.SHA256, &a.State, &a.Tries, &a.Generation, &a.RequestID, &a.JobID,
			&started, &sent, &next, &outcome, &a.Reason, &a.Actor, &updated, &a.RecoveryID, &a.RecoveryTries); err != nil {
			return nil, fmt.Errorf("store: list android update attempts: %w", err)
		}
		a.StartedAt, a.SentAt, a.UpdatedAt = time.UnixMilli(started), time.UnixMilli(sent), time.UnixMilli(updated)
		if next.Valid {
			a.NextAt = time.UnixMilli(next.Int64)
		}
		if outcome.Valid {
			a.OutcomeAt = time.UnixMilli(outcome.Int64)
		}
		out[a.WorkerID] = a
	}
	return out, rows.Err()
}

// PutAndroidUpdateAttempt stores the attempt of a Worker if the row is still
// at a.Generation (0: no row), and returns the attempt with its new
// generation. A row that changed or appeared meanwhile gives
// [ErrAttemptChanged]; an unknown Worker [ErrWorkerNotFound].
func (s *Store) PutAndroidUpdateAttempt(ctx context.Context, a AndroidUpdateAttempt) (AndroidUpdateAttempt, error) {
	switch a.State {
	case AndroidAttemptReserved, AndroidAttemptSent, AndroidAttemptUnknown, AndroidAttemptRetry, AndroidAttemptExhausted,
		AndroidAttemptAttention, AndroidAttemptBlocked, AndroidAttemptSucceeded:
	default:
		return a, fmt.Errorf("store: unknown android update attempt state %q", a.State)
	}
	var next, outcome any
	if !a.NextAt.IsZero() {
		next = a.NextAt.UnixMilli()
	}
	if !a.OutcomeAt.IsZero() {
		outcome = a.OutcomeAt.UnixMilli()
	}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var one int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM workers WHERE id = ?`, a.WorkerID).Scan(&one)
		if err := rowErr("read worker", err); err != nil {
			return err
		}
		var gen int64
		err = tx.QueryRowContext(ctx, `SELECT generation FROM android_update_attempt WHERE worker_id = ?`, a.WorkerID).Scan(&gen)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			gen = 0
		case err != nil:
			return fmt.Errorf("store: read android update attempt: %w", err)
		}
		if gen != a.Generation {
			return ErrAttemptChanged
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO android_update_attempt (worker_id, build, tag, sha256, state, tries, generation, request_id, job_id,
			   started_at, sent_at, next_at, reason, actor, updated_at, outcome_at, recovery_id, recovery_tries)
			 VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17, ?18)
			 ON CONFLICT (worker_id) DO UPDATE SET build = ?2, tag = ?3, sha256 = ?4, state = ?5, tries = ?6, generation = ?7,
			   request_id = ?8, job_id = ?9, started_at = ?10, sent_at = ?11, next_at = ?12, reason = ?13, actor = ?14, updated_at = ?15, outcome_at = ?16, recovery_id = ?17, recovery_tries = ?18`,
			a.WorkerID, a.Build, a.Tag, a.SHA256, a.State, a.Tries, gen+1, a.RequestID, a.JobID, a.StartedAt.UnixMilli(),
			a.SentAt.UnixMilli(), next, a.Reason, a.Actor, time.Now().UnixMilli(), outcome, a.RecoveryID, a.RecoveryTries); err != nil {
			return fmt.Errorf("store: put android update attempt: %w", err)
		}
		a.Generation = gen + 1
		return nil
	})
	return a, err
}

// DeleteAndroidUpdateAttempt removes the attempt of a Worker (an explicit
// Update starts afresh; a pending write of the scheduler then fails with
// [ErrAttemptChanged]).
func (s *Store) DeleteAndroidUpdateAttempt(ctx context.Context, workerID string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM android_update_attempt WHERE worker_id = ?`, workerID); err != nil {
		return fmt.Errorf("store: delete android update attempt: %w", err)
	}
	return nil
}

// VerifiedAndroidRecovery requires the controller's proof for this exact submission.
// A reported version alone does not establish that the authorized APK was installed.
func (s *Store) VerifiedAndroidRecovery(ctx context.Context, a AndroidUpdateAttempt) (bool, error) {
	if a.RecoveryID == "" {
		return false, nil
	}
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM app_install_jobs
 WHERE worker_id=? AND submission_id=? AND sha256=? AND user_id=? AND controller_op='worker_update'
 AND controller=? AND phase='installed' AND outcome='installed')`, a.WorkerID, a.RecoveryID, a.SHA256, a.Actor, AppInstallControllerVerified).Scan(&ok)
	return ok, err
}

// AndroidRecoverySubmitted includes the pending record written before
// forwarding. A lost response must not cause another installation.
func (s *Store) AndroidRecoverySubmitted(ctx context.Context, a AndroidUpdateAttempt) (bool, error) {
	var found bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM app_install_jobs WHERE worker_id=? AND submission_id=?)`, a.WorkerID, a.RecoveryID).Scan(&found)
	return found, err
}
