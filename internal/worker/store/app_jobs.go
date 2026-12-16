package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// appInstallJobsSchema is the durable install queue of the Android Worker
// (AND-06): one row per app install job, in submission order (seq). Like
// kept_sessions ([keptSessionsSchema]) it is a table of its own outside the
// numbered migrations: a release that does not know it ignores it, and a
// rollback keeps it. Every statement is idempotent.
//
// Times are Unix milliseconds, 0 for "not yet". The row never holds file
// contents; staged is the path of the job's immutable copy of the APK.
const appInstallJobsSchema = `
CREATE TABLE IF NOT EXISTS app_install_jobs (
    seq             INTEGER PRIMARY KEY AUTOINCREMENT,
    id              TEXT    NOT NULL UNIQUE CHECK (length(id) > 0),
    submission_id   TEXT    NOT NULL DEFAULT '',
    sha256          TEXT    NOT NULL DEFAULT '',
    size            INTEGER NOT NULL DEFAULT 0,
    rel_path        TEXT    NOT NULL DEFAULT '',
    staged          TEXT    NOT NULL DEFAULT '',
    intent          TEXT    NOT NULL DEFAULT '',
    source          TEXT    NOT NULL DEFAULT '',
    phase           TEXT    NOT NULL,
    reason_code     TEXT    NOT NULL DEFAULT '',
    reason          TEXT    NOT NULL DEFAULT '',
    next_action     TEXT    NOT NULL DEFAULT '',
    generation      INTEGER NOT NULL DEFAULT 0,
    package         TEXT    NOT NULL DEFAULT '',
    version_code    INTEGER NOT NULL DEFAULT 0,
    version_name    TEXT    NOT NULL DEFAULT '',
    label           TEXT    NOT NULL DEFAULT '',
    signer          TEXT    NOT NULL DEFAULT '',
    installed_code  INTEGER NOT NULL DEFAULT 0,
    new_install     INTEGER NOT NULL DEFAULT 0,
    cancel_requested INTEGER NOT NULL DEFAULT 0,
    taken           INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL,
    dispatched_at   INTEGER NOT NULL DEFAULT 0,
    waiting_at      INTEGER NOT NULL DEFAULT 0,
    deadline_at     INTEGER NOT NULL DEFAULT 0,
    finished_at     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS app_install_jobs_submission ON app_install_jobs (submission_id);`

// AppJob is one row of the install queue. Phase holds the ops.AppJob* phase
// names; the store does not interpret them except through Final.
type AppJob struct {
	Seq          int64
	ID           string
	SubmissionID string
	SHA256       string
	Size         int64
	RelPath      string
	// Staged is the path of the job's immutable copy of the APK ("" once
	// removed after a terminal result).
	Staged     string
	Intent     string
	Source     string
	Phase      string
	ReasonCode string
	Reason     string
	NextAction string
	// Generation counts the hand-offs of the job to the app (a recreated
	// Android session gets the next one).
	Generation  int
	Package     string
	VersionCode int64
	VersionName string
	Label       string
	Signer      string
	// InstalledCode is the version code installed before (0 none).
	InstalledCode   int64
	NewInstall      bool
	CancelRequested bool
	// Taken says the app reported the job at least once.
	Taken      bool
	Created    time.Time
	Updated    time.Time
	Dispatched time.Time
	Waiting    time.Time
	Deadline   time.Time
	Finished   time.Time
	// Final says the job finished (Finished is set); read only.
	Final bool
}

// ErrAppJobExists is returned by [Store.AddAppJob] for an id in use.
var ErrAppJobExists = errors.New("store: the app install job exists already")

// ensureAppInstallJobs creates app_install_jobs ([appInstallJobsSchema]) in a
// Worker database (one that has op_results); any other database is left alone.
func ensureAppInstallJobs(ctx context.Context, db *sql.DB) error {
	var n int
	if err := db.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'op_results'`).Scan(&n); err != nil {
		return fmt.Errorf("store: app install jobs: %w", err)
	}
	if n == 0 {
		return nil
	}
	if _, err := db.ExecContext(ctx, appInstallJobsSchema); err != nil {
		return fmt.Errorf("store: app install jobs: %w", err)
	}
	return nil
}

func ms(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func fromMS(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.UnixMilli(v)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

const appJobColumns = `seq, id, submission_id, sha256, size, rel_path, staged, intent, source, phase, reason_code, reason,
 next_action, generation, package, version_code, version_name, label, signer, installed_code, new_install,
 cancel_requested, taken, created_at, updated_at, dispatched_at, waiting_at, deadline_at, finished_at`

func scanAppJob(sc interface{ Scan(...any) error }) (AppJob, error) {
	var j AppJob
	var created, updated, dispatched, waiting, deadline, finished int64
	var newInstall, cancel, taken int
	err := sc.Scan(&j.Seq, &j.ID, &j.SubmissionID, &j.SHA256, &j.Size, &j.RelPath, &j.Staged, &j.Intent, &j.Source,
		&j.Phase, &j.ReasonCode, &j.Reason, &j.NextAction, &j.Generation, &j.Package, &j.VersionCode, &j.VersionName,
		&j.Label, &j.Signer, &j.InstalledCode, &newInstall, &cancel, &taken, &created, &updated, &dispatched, &waiting,
		&deadline, &finished)
	if err != nil {
		return AppJob{}, err
	}
	j.NewInstall, j.CancelRequested, j.Taken = newInstall != 0, cancel != 0, taken != 0
	j.Created, j.Updated, j.Dispatched = fromMS(created), fromMS(updated), fromMS(dispatched)
	j.Waiting, j.Deadline, j.Finished = fromMS(waiting), fromMS(deadline), fromMS(finished)
	j.Final = finished != 0
	return j, nil
}

// AddAppJob inserts j (j.Seq is ignored) and returns it with its Seq. It is
// durable when it returns: the caller acknowledges the job only afterwards.
func (s *Store) AddAppJob(ctx context.Context, j AppJob) (AppJob, error) {
	if j.ID == "" || j.Phase == "" {
		return AppJob{}, errors.New("store: an app install job needs an id and a phase")
	}
	now := s.clock.now()
	if j.Created.IsZero() {
		j.Created = now
	}
	if j.Updated.IsZero() {
		j.Updated = j.Created
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO app_install_jobs (id, submission_id, sha256, size, rel_path, staged,
		intent, source, phase, reason_code, reason, next_action, generation, package, version_code, version_name, label,
		signer, installed_code, new_install, cancel_requested, taken, created_at, updated_at, dispatched_at, waiting_at,
		deadline_at, finished_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO NOTHING`,
		j.ID, j.SubmissionID, j.SHA256, j.Size, j.RelPath, j.Staged, j.Intent, j.Source, j.Phase, j.ReasonCode, j.Reason,
		j.NextAction, j.Generation, j.Package, j.VersionCode, j.VersionName, j.Label, j.Signer, j.InstalledCode,
		b2i(j.NewInstall), b2i(j.CancelRequested), b2i(j.Taken), ms(j.Created), ms(j.Updated), ms(j.Dispatched),
		ms(j.Waiting), ms(j.Deadline), ms(j.Finished))
	if err != nil {
		return AppJob{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return AppJob{}, ErrAppJobExists
	}
	got, ok, err := s.AppJob(ctx, j.ID)
	if err != nil {
		return AppJob{}, err
	}
	if !ok {
		return AppJob{}, errors.New("store: the app install job was not stored")
	}
	return got, nil
}

// SaveAppJob writes every field of j (by its id); a missing row is an error.
func (s *Store) SaveAppJob(ctx context.Context, j AppJob) error {
	res, err := s.db.ExecContext(ctx, `UPDATE app_install_jobs SET submission_id = ?, sha256 = ?, size = ?, rel_path = ?,
		staged = ?, intent = ?, source = ?, phase = ?, reason_code = ?, reason = ?, next_action = ?, generation = ?,
		package = ?, version_code = ?, version_name = ?, label = ?, signer = ?, installed_code = ?, new_install = ?,
		cancel_requested = ?, taken = ?, updated_at = ?, dispatched_at = ?, waiting_at = ?, deadline_at = ?,
		finished_at = ? WHERE id = ?`,
		j.SubmissionID, j.SHA256, j.Size, j.RelPath, j.Staged, j.Intent, j.Source, j.Phase, j.ReasonCode, j.Reason,
		j.NextAction, j.Generation, j.Package, j.VersionCode, j.VersionName, j.Label, j.Signer, j.InstalledCode,
		b2i(j.NewInstall), b2i(j.CancelRequested), b2i(j.Taken), ms(j.Updated), ms(j.Dispatched), ms(j.Waiting),
		ms(j.Deadline), ms(j.Finished), j.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("store: no app install job %q", j.ID)
	}
	return nil
}

// AppJob returns the job id.
func (s *Store) AppJob(ctx context.Context, id string) (AppJob, bool, error) {
	j, err := scanAppJob(s.db.QueryRowContext(ctx, `SELECT `+appJobColumns+` FROM app_install_jobs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return AppJob{}, false, nil
	}
	return j, err == nil, err
}

// AppJobBySubmission returns the newest job of the caller's submission id
// with the same digest (a transport retry of one submission).
func (s *Store) AppJobBySubmission(ctx context.Context, submissionID, sha256 string) (AppJob, bool, error) {
	if submissionID == "" {
		return AppJob{}, false, nil
	}
	j, err := scanAppJob(s.db.QueryRowContext(ctx, `SELECT `+appJobColumns+` FROM app_install_jobs
		WHERE submission_id = ? AND sha256 = ? ORDER BY seq DESC LIMIT 1`, submissionID, sha256))
	if errors.Is(err, sql.ErrNoRows) {
		return AppJob{}, false, nil
	}
	return j, err == nil, err
}

// ActiveAppJobs returns the jobs that are not finished, in queue order.
func (s *Store) ActiveAppJobs(ctx context.Context) ([]AppJob, error) {
	return s.appJobs(ctx, `SELECT `+appJobColumns+` FROM app_install_jobs WHERE finished_at = 0 ORDER BY seq`)
}

// RecentAppJobs returns the newest finished jobs, newest first, at most n.
func (s *Store) RecentAppJobs(ctx context.Context, n int) ([]AppJob, error) {
	return s.appJobs(ctx, `SELECT `+appJobColumns+` FROM app_install_jobs WHERE finished_at != 0 ORDER BY seq DESC LIMIT ?`, n)
}

// StagedAppJobs returns the finished jobs that still name a staged copy.
func (s *Store) StagedAppJobs(ctx context.Context) ([]AppJob, error) {
	return s.appJobs(ctx, `SELECT `+appJobColumns+` FROM app_install_jobs WHERE finished_at != 0 AND staged != '' ORDER BY seq`)
}

func (s *Store) appJobs(ctx context.Context, q string, args ...any) ([]AppJob, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []AppJob
	for rows.Next() {
		j, err := scanAppJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// PruneAppJobs deletes finished jobs beyond the newest keep whose staged copy
// is gone; it returns how many it deleted.
func (s *Store) PruneAppJobs(ctx context.Context, keep int) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM app_install_jobs WHERE finished_at != 0 AND staged = ''
		AND seq NOT IN (SELECT seq FROM app_install_jobs WHERE finished_at != 0 ORDER BY seq DESC LIMIT ?)`, keep)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
