package store

// The app install jobs the Hub routed to an Android Worker (AND-06), table
// app_install_jobs (migration 0057): the original authority of a job, which
// the Worker has re-decided before it dispatches or recreates the job, and
// the outcome revision the Hub audited.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// AppInstallJobRow is one routed app install job.
type AppInstallJobRow struct {
	WorkerID      string
	JobID         string
	OwnerID       string
	Actor         string
	ActingAs      string
	Source        string
	PrincipalKind string
	UserID        string
	ActorID       string
	KeyID         string
	GrantIDs      []string
	SHA256        string
	SubmissionID  string
	// Intent is the effective install intent the caller asked for (install,
	// update_only, reinstall; migration 0060), "" for a job routed before.
	Intent    string
	CreatedAt time.Time
	OutcomeRev    int
	Outcome       string
	Phase         string
}

// appInstallJobsKeepDays is how long a job row is kept.
const appInstallJobsKeepDays = 90

// PutAppInstallJob records a job the Hub routed. A row for the same Worker
// and job id is kept as it is (the first submission is the original one).
// Rows older than 90 days are removed with it.
func (s *Store) PutAppInstallJob(ctx context.Context, r AppInstallJobRow) error {
	if r.WorkerID == "" || r.JobID == "" || r.Actor == "" || r.PrincipalKind == "" {
		return errors.New("store: an app install job needs a Worker, a job, an actor and a principal kind")
	}
	now := time.Now()
	if r.CreatedAt.IsZero() {
		r.CreatedAt = now
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO app_install_jobs (worker_id, job_id, owner_id, actor, acting_as, source,
			principal_kind, user_id, actor_id, key_id, grant_ids, sha256, submission_id, intent, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (worker_id, job_id) DO NOTHING`,
			r.WorkerID, r.JobID, r.OwnerID, r.Actor, r.ActingAs, r.Source, r.PrincipalKind, r.UserID, r.ActorID, r.KeyID,
			strings.Join(r.GrantIDs, ","), strings.ToLower(r.SHA256), r.SubmissionID, r.Intent, r.CreatedAt.UnixMilli(), now.UnixMilli()); err != nil {
			return fmt.Errorf("store: record an app install job: %w", err)
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM app_install_jobs WHERE created_at < ?`,
			now.Add(-appInstallJobsKeepDays*24*time.Hour).UnixMilli())
		return err
	})
}

// AppInstallJob returns the job jobID of workerID; ok is false without one.
func (s *Store) AppInstallJob(ctx context.Context, workerID, jobID string) (AppInstallJobRow, bool, error) {
	var r AppInstallJobRow
	var grants string
	var created int64
	err := s.db.QueryRowContext(ctx, `SELECT worker_id, job_id, owner_id, actor, acting_as, source, principal_kind, user_id,
		actor_id, key_id, grant_ids, sha256, submission_id, intent, created_at, outcome_rev, outcome, phase
		FROM app_install_jobs WHERE worker_id = ? AND job_id = ?`, workerID, jobID).Scan(&r.WorkerID, &r.JobID, &r.OwnerID,
		&r.Actor, &r.ActingAs, &r.Source, &r.PrincipalKind, &r.UserID, &r.ActorID, &r.KeyID, &grants, &r.SHA256,
		&r.SubmissionID, &r.Intent, &created, &r.OutcomeRev, &r.Outcome, &r.Phase)
	if errors.Is(err, sql.ErrNoRows) {
		return AppInstallJobRow{}, false, nil
	}
	if err != nil {
		return AppInstallJobRow{}, false, fmt.Errorf("store: read an app install job: %w", err)
	}
	if grants != "" {
		r.GrantIDs = strings.Split(grants, ",")
	}
	r.CreatedAt = time.UnixMilli(created)
	return r, true, nil
}

// SetAppInstallJobOutcome records that outcome revision rev of the job was
// audited; it never lowers the revision. A missing row is no error.
func (s *Store) SetAppInstallJobOutcome(ctx context.Context, workerID, jobID string, rev int, outcome, phase string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE app_install_jobs SET outcome_rev = ?, outcome = ?, phase = ?, updated_at = ?
		WHERE worker_id = ? AND job_id = ? AND outcome_rev < ?`, rev, outcome, phase, time.Now().UnixMilli(), workerID, jobID, rev)
	if err != nil {
		return fmt.Errorf("store: record an app install outcome: %w", err)
	}
	return nil
}
