-- Live delivery of a device's Hub policy (D10). worker_policy_delivery orders
-- the changes of one Worker's Hub policy (the Unattended preset): revision
-- grows with every change, applied_revision is the last revision the Worker
-- acknowledged after it stored it. Without a row nothing waits for delivery.
-- worker_platform is the operating system the Worker reported in the signed
-- hello of its last connection (an authenticated fact bound to the Worker's
-- enrolled key), so the Hub knows an Android Worker while it is offline.
--
-- Both rows go with the Worker (removal, a new enrollment is a new Worker);
-- the delivery row also goes when the Worker is reassigned.
CREATE TABLE worker_policy_delivery (
    worker_id        TEXT    PRIMARY KEY REFERENCES workers(id) ON DELETE CASCADE,
    revision         INTEGER NOT NULL,
    applied_revision INTEGER NOT NULL DEFAULT 0,
    updated_at       INTEGER NOT NULL
) WITHOUT ROWID;

CREATE TABLE worker_platform (
    worker_id TEXT    PRIMARY KEY REFERENCES workers(id) ON DELETE CASCADE,
    os        TEXT    NOT NULL,
    seen_at   INTEGER NOT NULL
) WITHOUT ROWID;
