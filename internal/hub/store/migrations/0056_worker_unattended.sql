-- The Unattended preset of an Android Worker (remote management, contract
-- C1). A row means an administrator assigned the preset to this approved
-- Worker from its Worker page: one policy action for the whole device. The
-- Hub tells the Worker in its welcome; the Worker keeps the last value for the
-- app. Without a row the Worker is not unattended, so nothing changes on
-- upgrade. updated_by is the authorizing administrator, updated_at when they
-- assigned it.
--
-- The row goes with the Worker (removal) and is deleted when the Worker is
-- reassigned to another owner, like the other per-Worker control settings.
CREATE TABLE worker_unattended (
    worker_id  TEXT    PRIMARY KEY REFERENCES workers(id) ON DELETE CASCADE,
    updated_by TEXT    NOT NULL,
    updated_at INTEGER NOT NULL
) WITHOUT ROWID;
