-- Epic E4 (access map): the policy revision. It is one persisted Hub-wide
-- counter, a Hub value in the settings table and not a panel setting. Every
-- event that marks Workers whose access map changes takes the next value, for
-- a database change in the same transaction; a map carries the revision it
-- was built from as its serial, and a Worker ignores a map older than the one
-- it holds. A serial is at least 1, so the counter starts at 1.
INSERT INTO settings (key, value, updated_at, updated_by)
VALUES ('policy_revision', '1', CAST(strftime('%s', 'now') AS INTEGER) * 1000, 'system')
ON CONFLICT (key) DO NOTHING;
