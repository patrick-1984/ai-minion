-- Explicit Manual and the legacy Ask migration of the Hub's update policy
-- (AND-37, AND-38). worker_app_update is rebuilt so that an administrator's
-- explicit Manual is stored as a row (before, Manual deleted the row, so it
-- could not be told apart from "never assigned"). A Worker without a row
-- stays legacy Manual until an administrator assigns a policy or the
-- Unattended preset. migrated_ask records that the Hub mapped the device's
-- legacy Ask setting once, during such an assignment: the Hub keeps Manual (or
-- the administrator's explicit choice) and tells the app to switch its own
-- setting to Automatic; the app acknowledges it in its device status.
--
-- Every row is copied unchanged (auto or off, its administrator and time).
CREATE TABLE worker_app_update_v2 (
    worker_id    TEXT    PRIMARY KEY REFERENCES workers(id) ON DELETE CASCADE,
    policy       TEXT    NOT NULL CHECK (policy IN ('auto', 'manual', 'off')),
    updated_by   TEXT    NOT NULL,
    updated_at   INTEGER NOT NULL,
    migrated_ask INTEGER NOT NULL DEFAULT 0 CHECK (migrated_ask IN (0, 1))
) WITHOUT ROWID;

INSERT INTO worker_app_update_v2 (worker_id, policy, updated_by, updated_at)
    SELECT worker_id, policy, updated_by, updated_at FROM worker_app_update;

DROP TABLE worker_app_update;
ALTER TABLE worker_app_update_v2 RENAME TO worker_app_update;
