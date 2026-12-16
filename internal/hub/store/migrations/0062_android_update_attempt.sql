-- Android app updates sent by the Hub (AND-04): the current attempt of each
-- Worker, so that a Hub restart neither repeats an update nor forgets its
-- retries. One row per Worker: a new Android build (or digest) or an explicit
-- Update replaces it. build is the Android build ("vX.Y.Z") the attempt
-- installs, tag the exact release sent and sha256 the signed APK digest.
--
-- state:
--   reserved   a send is about to happen: written (with tries already counted
--              and request_id) before the Hub calls the Worker, so a crash in
--              between is reconciled, never sent again blindly
--   sent       the Worker accepted it and works on it
--   unknown    the send may have reached the Worker; the Hub reconciles it
--              with the Worker's job before anything else
--   retry      a typed, passing failure before delivery; next_at is when the
--              Hub tries again (1 h, 6 h, 24 h after the first, second and
--              third failure)
--   exhausted  the retries are used up
--   attention  the outcome is not a known passing failure: shown, and only an
--              explicit Update tries again
--   blocked    refused, declined, rolled back, a bad signature or a policy
--              block: never repeated by itself
--   succeeded  the Worker reconnected running build
-- outcome_at is the time of the last Worker result the Hub acted on, so the
-- same result is never acted on twice (a retry is due once per result).
-- tries counts the sends of this attempt. generation increases with every
-- write; a write names the generation it read, so a late write of the
-- scheduler cannot replace a newer attempt. request_id names the current
-- send; job_id is the Worker's job ID once Workers report one. actor is the
-- administrator whose rights the Hub used. Times are unix milliseconds.
--
-- The row goes with the Worker (removal) and is deleted when the Worker is
-- reassigned, like the update policy it was sent under.
CREATE TABLE android_update_attempt (
    worker_id  TEXT    PRIMARY KEY REFERENCES workers(id) ON DELETE CASCADE,
    build      TEXT    NOT NULL,
    tag        TEXT    NOT NULL,
    sha256     TEXT    NOT NULL,
    state      TEXT    NOT NULL CHECK (state IN ('reserved', 'sent', 'unknown', 'retry', 'exhausted', 'attention', 'blocked', 'succeeded')),
    tries      INTEGER NOT NULL,
    generation INTEGER NOT NULL,
    request_id TEXT    NOT NULL DEFAULT '',
    job_id     TEXT    NOT NULL DEFAULT '',
    started_at INTEGER NOT NULL,
    sent_at    INTEGER NOT NULL,
    next_at    INTEGER,
    outcome_at INTEGER,
    reason     TEXT    NOT NULL DEFAULT '',
    actor      TEXT    NOT NULL,
    updated_at INTEGER NOT NULL
) WITHOUT ROWID;
