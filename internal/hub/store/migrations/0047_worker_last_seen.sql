-- Epic E9 (P13): automatic removal of Workers that stay offline. Time columns
-- are unix milliseconds.
--
-- workers.last_seen_at is the last time the Hub saw the Worker connected: it
-- is written when a connection is registered and when it ends, and by the
-- hourly job for every connected Worker. NULL in a new row means not seen
-- since its enrolment, and created_at counts instead; the rows that exist now
-- start with the time of this migration.
ALTER TABLE workers ADD COLUMN last_seen_at INTEGER;
UPDATE workers SET last_seen_at = CAST(strftime('%s', 'now') AS INTEGER) * 1000;

-- last_alive_at is a Hub value, not a panel setting: the last time the Hub
-- showed that it runs (the hourly job). At every start the Hub moves the
-- last_seen_at of every Worker forward by the time since it, so that the time
-- during which the Hub did not run is not offline time of a Worker. It starts
-- with the time of this migration.
INSERT INTO settings (key, value, updated_at, updated_by)
VALUES ('last_alive_at', CAST(CAST(strftime('%s', 'now') AS INTEGER) * 1000 AS TEXT),
        CAST(strftime('%s', 'now') AS INTEGER) * 1000, 'system')
ON CONFLICT (key) DO NOTHING;
