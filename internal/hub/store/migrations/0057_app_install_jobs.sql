-- The app install jobs the Hub routed to an Android Worker (AND-06, Codex
-- verdict 2 on D3 and D4).
--
-- One row per job the Worker accepted (job_id from its answer): the Worker's
-- owner when the job was submitted (owner_id: an enrollment change refuses the
-- job later), the original actor as the audit trail names it (actor,
-- acting_as, source) and as the authority is re-decided (principal_kind,
-- user_id, actor_id, key_id, grant_ids: comma-separated session grants),
-- the digest of the staged APK and the caller's submission id. outcome_rev is
-- the highest final outcome revision the Hub has audited for the job and
-- outcome/phase that outcome: a repeated delivery of a revision is
-- acknowledged without a second row, a higher revision (a late success) is
-- recorded too. Times are unix milliseconds. The rows go with the Worker.
CREATE TABLE app_install_jobs (
    worker_id      TEXT    NOT NULL REFERENCES workers(id) ON DELETE CASCADE,
    job_id         TEXT    NOT NULL,
    owner_id       TEXT    NOT NULL,
    actor          TEXT    NOT NULL,
    acting_as      TEXT    NOT NULL DEFAULT '',
    source         TEXT    NOT NULL DEFAULT '',
    principal_kind TEXT    NOT NULL,
    user_id        TEXT    NOT NULL DEFAULT '',
    actor_id       TEXT    NOT NULL DEFAULT '',
    key_id         TEXT    NOT NULL DEFAULT '',
    grant_ids      TEXT    NOT NULL DEFAULT '',
    sha256         TEXT    NOT NULL DEFAULT '',
    submission_id  TEXT    NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL,
    outcome_rev    INTEGER NOT NULL DEFAULT 0,
    outcome        TEXT    NOT NULL DEFAULT '',
    phase          TEXT    NOT NULL DEFAULT '',
    updated_at     INTEGER NOT NULL,
    PRIMARY KEY (worker_id, job_id)
) WITHOUT ROWID;
CREATE INDEX app_install_jobs_created ON app_install_jobs (created_at);
