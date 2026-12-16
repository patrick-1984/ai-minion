-- Diagnostics of a Worker's connection and device (Android hands-off plan,
-- AND-08 and contract C2), kept so the Worker page shows them offline.
--
-- device_status is the last device status document the Worker sent (JSON,
-- at most 16 KiB, contract C2) and device_status_at when the Hub received it
-- (unix milliseconds). last_disconnect is the last end of a connection as
-- JSON: the connection generation, the observed transport reason, the
-- confirmed cause or "unknown", and the journal records the Worker replayed
-- for it. owner_id is the owner the row was recorded under: a row of a
-- former owner is never shown, and a reassignment deletes it. The row goes
-- with the Worker.
CREATE TABLE worker_diag (
    worker_id        TEXT    PRIMARY KEY REFERENCES workers(id) ON DELETE CASCADE,
    owner_id         TEXT    NOT NULL,
    device_status    TEXT,
    device_status_at INTEGER,
    last_disconnect  TEXT,
    updated_at       INTEGER NOT NULL
) WITHOUT ROWID;
