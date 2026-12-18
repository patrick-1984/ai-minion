-- Scheduled harness updates of a Linux Worker (harness.updates.v1): the
-- Hub's per-Worker switch and the Worker's last record of its checks. A
-- Worker without a row has the default, on. The record holds versions,
-- outcomes and times only, never a path, a command or output.
--
-- The row goes with the Worker (removal) and is deleted when the Worker is
-- reassigned to another owner, like the other per-Worker control settings.
CREATE TABLE worker_harness_updates (
    worker_id   TEXT    PRIMARY KEY REFERENCES workers(id) ON DELETE CASCADE,
    enabled     INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    updated_by  TEXT    NOT NULL DEFAULT '',
    updated_at  INTEGER NOT NULL DEFAULT 0,
    report      TEXT,
    reported_at INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;
