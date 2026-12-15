-- Android app updates sent by the Hub (AND-04): the current attempt of each
-- Worker, so that a Hub restart neither repeats an update nor forgets its
-- retries. One row per Worker: a new Android build (or digest) or an explicit
-- Retry replaces it. build is the Android build ("vX.Y.Z") the attempt
-- installs, tag the exact release sent and sha256 the signed APK digest.
--
-- state: sent (the Worker accepted it and works on it), retry (a verified
-- transient failure; next_at is when the Hub tries again: 1 h, 6 h, 24 h after
-- the first, second and third failure), exhausted (the retries are used up),
-- blocked (refused, declined, rolled back, a bad signature or a policy block:
-- never repeated by itself), succeeded (the Worker reconnected running
-- build). tries counts the sends of this attempt. actor is the administrator
-- whose rights the Hub used. Times are unix milliseconds.
--
-- The row goes with the Worker (removal) and is deleted when the Worker is
-- reassigned, like the update policy it was sent under.
CREATE TABLE android_update_attempt (
    worker_id  TEXT    PRIMARY KEY REFERENCES workers(id) ON DELETE CASCADE,
    build      TEXT    NOT NULL,
    tag        TEXT    NOT NULL,
    sha256     TEXT    NOT NULL,
    state      TEXT    NOT NULL CHECK (state IN ('sent', 'retry', 'exhausted', 'blocked', 'succeeded')),
    tries      INTEGER NOT NULL,
    started_at INTEGER NOT NULL,
    sent_at    INTEGER NOT NULL,
    next_at    INTEGER,
    reason     TEXT    NOT NULL DEFAULT '',
    actor      TEXT    NOT NULL,
    updated_at INTEGER NOT NULL
) WITHOUT ROWID;
