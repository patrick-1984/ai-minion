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

	"github.com/patrick-1984/ai-minion/internal/proto"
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
	// update_only, reinstall; migration 0061), "" for a job routed before.
	Intent     string
	CreatedAt  time.Time
	OutcomeRev int
	Outcome    string
	Phase      string
	// Controller is the job's controller proof state (migration 0063): ""
	// for an ordinary job, else one of the AppInstallController* values.
	Controller string
	// The authorization a managed Worker update must prove in its result.
	ControllerOp          string
	ControllerGeneration  int
	ControllerVersionCode int64
}

// Controller proof states of a managed app install job (gate B finding 6).
const (
	AppInstallControllerAuthorized = "authorized"
	AppInstallControllerVerified   = "verified"
	AppInstallControllerUnverified = "unverified"
	// AppInstallControllerExpected: routed to a Worker whose controller the
	// Hub enrolled; installed is reported only once the delivered result
	// says whether the controller ran it (then its proof is needed) or not
	// (ordinary). AppInstallControllerRequired: an explicitly unattended job,
	// installed only with the controller's proof (recheck residual 06).
	AppInstallControllerExpected = "expected"
	AppInstallControllerRequired = "required"
	// AppInstallControllerOrdinary: an expected job whose result came without
	// a controller (the ordinary installer ran it).
	AppInstallControllerOrdinary = "ordinary"
)

// AppInstallManaged reports whether a job with controller state c is a
// managed job: its digest is bound at submission only, never taken from
// the Worker's first report (recheck residual 03).
func AppInstallManaged(c string) bool {
	switch c {
	case AppInstallControllerExpected, AppInstallControllerRequired, AppInstallControllerAuthorized:
		return true
	}
	return false
}

// MarkAppInstallManaged records that the Hub signed a managed authorization
// for the job: from now on its completion needs the controller's proof.
func (s *Store) MarkAppInstallManaged(ctx context.Context, workerID, jobID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE app_install_jobs SET controller = ? WHERE worker_id = ? AND job_id = ?
		AND controller IN ('', ?, ?)`, AppInstallControllerAuthorized, workerID, jobID, AppInstallControllerExpected, AppInstallControllerRequired)
	if err != nil {
		return fmt.Errorf("store: mark a managed app install job: %w", err)
	}
	return nil
}

// MarkManagedWorkerUpdate records the signed authorization before it leaves
// the Hub. A finalized, superseded or re-enrolled job cannot be authorized.
func (s *Store) MarkManagedWorkerUpdate(ctx context.Context, workerID, jobID string, ctl AndroidControllerRow, generation int, versionCode int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE app_install_jobs SET controller = ?, controller_op = ?,
		controller_generation = ?, controller_version_code = ? WHERE worker_id = ? AND job_id = ?
		AND outcome_rev = 0 AND controller_generation <= ? AND controller_version_code IN (0, ?)
		AND (controller = ? OR (controller = ? AND controller_op = ?))
		AND EXISTS (SELECT 1 FROM workers w JOIN android_controllers c ON c.worker_id = w.id
			JOIN android_update_attempt a ON a.worker_id = w.id
			WHERE w.id = app_install_jobs.worker_id AND w.owner_id = app_install_jobs.owner_id AND w.approval = 'approved'
				AND c.key_id = ? AND c.binding_id = ? AND a.state = ? AND a.recovery_id != ''
				AND a.recovery_id = app_install_jobs.submission_id AND a.actor = app_install_jobs.user_id
				AND a.sha256 = app_install_jobs.sha256)`,
		AppInstallControllerAuthorized, proto.ControllerOpWorkerUpdate, generation, versionCode, workerID, jobID, generation, versionCode,
		AppInstallControllerRequired, AppInstallControllerAuthorized, proto.ControllerOpWorkerUpdate, ctl.KeyID, ctl.BindingID, AndroidAttemptAttention)
	if err != nil {
		return false, fmt.Errorf("store: mark a managed Worker update: %w", err)
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// SetAppInstallProof records the controller proof (verified or unverified)
// of a managed job's delivered result; an ordinary job is left alone.
func (s *Store) SetAppInstallProof(ctx context.Context, workerID, jobID, proof string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE app_install_jobs SET controller = ? WHERE worker_id = ? AND job_id = ? AND controller != ''`,
		proof, workerID, jobID)
	if err != nil {
		return fmt.Errorf("store: record a controller proof: %w", err)
	}
	return nil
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
		actor_id, key_id, grant_ids, sha256, submission_id, intent, created_at, outcome_rev, outcome, phase, controller,
		controller_op, controller_generation, controller_version_code
		FROM app_install_jobs WHERE worker_id = ? AND job_id = ?`, workerID, jobID).Scan(&r.WorkerID, &r.JobID, &r.OwnerID,
		&r.Actor, &r.ActingAs, &r.Source, &r.PrincipalKind, &r.UserID, &r.ActorID, &r.KeyID, &grants, &r.SHA256,
		&r.SubmissionID, &r.Intent, &created, &r.OutcomeRev, &r.Outcome, &r.Phase, &r.Controller,
		&r.ControllerOp, &r.ControllerGeneration, &r.ControllerVersionCode)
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

// RecordAppInstallOutcome records outcome revision rev of a job together with
// its audit row in one transaction (gate A finding 17): record writes the row
// into tx; when it or the revision update fails, neither commits. A revision
// that is not above the stored one writes nothing. It returns the revision
// stored afterwards; a job without a row is an error.
func (s *Store) RecordAppInstallOutcome(ctx context.Context, workerID, jobID string, rev int, outcome, phase string,
	record func(tx Execer) error) (int, error) {
	stored := 0
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT outcome_rev FROM app_install_jobs WHERE worker_id = ? AND job_id = ?`,
			workerID, jobID).Scan(&stored); err != nil {
			return fmt.Errorf("store: read an app install job: %w", err)
		}
		if rev <= stored {
			return nil
		}
		if err := record(tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE app_install_jobs SET outcome_rev = ?, outcome = ?, phase = ?, updated_at = ?
			WHERE worker_id = ? AND job_id = ?`, rev, outcome, phase, time.Now().UnixMilli(), workerID, jobID); err != nil {
			return fmt.Errorf("store: record an app install outcome: %w", err)
		}
		stored = rev
		return nil
	})
	return stored, err
}

// AppInstallPendingPrefix starts the job id of a submission the Hub recorded
// before it forwarded the app_install (gate A finding 4): the row is bound to
// the Worker's job id when the answer, or the Worker's first report of the
// job, names it.
const AppInstallPendingPrefix = "pending:"

// BindAppInstallJob binds the submission recorded before the forward to the
// job the Worker created for it: the pending row of the submission takes the
// job id and, when it has none, the digest. A job that has its row already
// keeps it (its digest is filled in when it had none). It reports whether a
// row for the job exists afterwards.
func (s *Store) BindAppInstallJob(ctx context.Context, workerID, submissionID, jobID, sha256 string) (bool, error) {
	if jobID == "" {
		return false, nil
	}
	found := false
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM app_install_jobs WHERE worker_id = ? AND job_id = ?`,
			workerID, jobID).Scan(&n); err != nil {
			return err
		}
		if n == 0 && submissionID != "" {
			res, err := tx.ExecContext(ctx, `UPDATE app_install_jobs SET job_id = ?, updated_at = ?
				WHERE worker_id = ? AND job_id = ?`, jobID, time.Now().UnixMilli(), workerID, AppInstallPendingPrefix+submissionID)
			if err != nil {
				return err
			}
			if k, _ := res.RowsAffected(); k > 0 {
				n = 1
			}
		}
		if n == 0 {
			return nil
		}
		found = true
		if sha256 != "" {
			// A managed job keeps the digest bound at submission (none:
			// never authorized); only an ordinary job takes the first
			// reported one (recheck residual 03).
			_, err := tx.ExecContext(ctx, `UPDATE app_install_jobs SET sha256 = ? WHERE worker_id = ? AND job_id = ? AND sha256 = ''
				AND controller NOT IN (?, ?, ?)`,
				strings.ToLower(sha256), workerID, jobID, AppInstallControllerExpected, AppInstallControllerRequired, AppInstallControllerAuthorized)
			return err
		}
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("store: bind an app install job: %w", err)
	}
	return found, nil
}

// PutPendingAppInstallJob records the authority of a submission the Hub is
// about to forward, with the digest of the APK the caller chose when it sent
// one (gate B finding 3: Bind keeps it, and the job is authorized only for it) (job id AppInstallPendingPrefix+submission): a pending row
// of the same submission is replaced, so a retry stands on its own current
// authority, never on that of an attempt that was not forwarded. A row that
// was bound to a job already is kept.
func (s *Store) PutPendingAppInstallJob(ctx context.Context, r AppInstallJobRow) error {
	if r.WorkerID == "" || r.SubmissionID == "" || r.Actor == "" || r.PrincipalKind == "" {
		return errors.New("store: a pending app install job needs a Worker, a submission, an actor and a principal kind")
	}
	now := time.Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO app_install_jobs (worker_id, job_id, owner_id, actor, acting_as, source,
		principal_kind, user_id, actor_id, key_id, grant_ids, sha256, submission_id, intent, created_at, updated_at, controller)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (worker_id, job_id) DO UPDATE SET owner_id = excluded.owner_id, actor = excluded.actor,
		acting_as = excluded.acting_as, source = excluded.source, principal_kind = excluded.principal_kind,
		user_id = excluded.user_id, actor_id = excluded.actor_id, key_id = excluded.key_id, grant_ids = excluded.grant_ids,
		sha256 = excluded.sha256, intent = excluded.intent, updated_at = excluded.updated_at, controller = excluded.controller`,
		r.WorkerID, AppInstallPendingPrefix+r.SubmissionID, r.OwnerID, r.Actor, r.ActingAs, r.Source, r.PrincipalKind, r.UserID,
		r.ActorID, r.KeyID, strings.Join(r.GrantIDs, ","), strings.ToLower(r.SHA256), r.SubmissionID, r.Intent, now.UnixMilli(), now.UnixMilli(),
		r.Controller)
	if err != nil {
		return fmt.Errorf("store: record a pending app install job: %w", err)
	}
	return nil
}

// RetireAppInstallPending removes the pending row of a submission that was
// definitively not forwarded. A bound row is not touched.
func (s *Store) RetireAppInstallPending(ctx context.Context, workerID, submissionID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM app_install_jobs WHERE worker_id = ? AND job_id = ?`,
		workerID, AppInstallPendingPrefix+submissionID)
	if err != nil {
		return fmt.Errorf("store: retire a pending app install job: %w", err)
	}
	return nil
}
