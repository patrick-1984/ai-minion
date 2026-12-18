-- The Worker's record of its scheduled harness updates: one row per harness
-- with the last outcome, installed and previous version and times, and the
-- row 'hub' with the Hub's per-Worker switch. No path, command, output or
-- session content is stored.
CREATE TABLE harness_updates (
    name TEXT PRIMARY KEY,
    body TEXT NOT NULL
);
-- A new or different Hub enrollment starts with the default (on): the
-- switch of a previous Hub does not follow the Worker.
CREATE TRIGGER harness_updates_hub_reset AFTER DELETE ON hub_enrollment
BEGIN DELETE FROM harness_updates WHERE name='hub'; END;
CREATE TRIGGER harness_updates_hub_change AFTER UPDATE OF hub_pub,worker_id ON hub_enrollment
WHEN OLD.hub_pub<>NEW.hub_pub OR OLD.worker_id<>NEW.worker_id
BEGIN DELETE FROM harness_updates WHERE name='hub'; END;
