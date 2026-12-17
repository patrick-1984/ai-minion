-- Maintenance permission belongs to a single selected session. The old
-- monitoring choice never authorizes an installation or a restart.
ALTER TABLE usage_monitors ADD COLUMN auto_update INTEGER NOT NULL DEFAULT 0 CHECK(auto_update IN (0,1));
ALTER TABLE usage_monitors ADD COLUMN update_status TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_monitors ADD COLUMN running_version TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_monitors ADD COLUMN available_version TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_monitors ADD COLUMN last_update_check INTEGER NOT NULL DEFAULT 0;
ALTER TABLE usage_monitors ADD COLUMN next_update INTEGER NOT NULL DEFAULT 0;
ALTER TABLE usage_monitors ADD COLUMN update_attempt TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_monitors ADD COLUMN update_until INTEGER NOT NULL DEFAULT 0;
ALTER TABLE usage_monitors ADD COLUMN update_sent INTEGER NOT NULL DEFAULT 0 CHECK(update_sent IN (0,1));
CREATE INDEX usage_maintenance_due ON usage_monitors(next_update,session_id) WHERE auto_update=1;
-- Stopping the ordinary monitor, including restore or a lost role, always
-- withdraws the second permission. Worker reassignment deletes the row.
CREATE TRIGGER usage_maintenance_retire AFTER UPDATE OF next_check ON usage_monitors
WHEN NEW.next_check=0 AND NEW.auto_update=1
BEGIN
    UPDATE usage_monitors SET auto_update=0,update_status='off',next_update=0,
        update_attempt='',update_until=0,update_sent=0 WHERE session_id=NEW.session_id;
END;
