-- Reserve the controller submission before dispatch. A reconnect or a Hub
-- restart must never submit a second job for the same failed self-update.
ALTER TABLE android_update_attempt ADD COLUMN recovery_id TEXT NOT NULL DEFAULT '';
ALTER TABLE android_update_attempt ADD COLUMN recovery_tries INTEGER NOT NULL DEFAULT 0;
