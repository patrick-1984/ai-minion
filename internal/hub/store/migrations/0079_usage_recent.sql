-- When a reader last got an answer, and which one. last_success is the time of the measurement
-- in it, which an answer that repeats the limits does not move.
ALTER TABLE usage_collectors ADD COLUMN answered_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE usage_collectors ADD COLUMN answered_by TEXT REFERENCES workers(id) ON DELETE SET NULL;
-- Estimated price of what the sessions of a subscription account did on one
-- Worker, in slots of five minutes. Kept for a few hours.
CREATE TABLE usage_work (
    worker_id TEXT NOT NULL REFERENCES workers(id) ON DELETE CASCADE,
    account_id TEXT NOT NULL,
    slot INTEGER NOT NULL,
    usd REAL NOT NULL,
    PRIMARY KEY(worker_id,account_id,slot)
) WITHOUT ROWID;
CREATE TRIGGER usage_work_reassigned AFTER UPDATE OF owner_id ON workers
WHEN OLD.owner_id<>NEW.owner_id
BEGIN
    DELETE FROM usage_work WHERE worker_id=OLD.id;
    UPDATE usage_collectors SET answered_at=0,answered_by=NULL WHERE answered_by=OLD.id;
END;
CREATE TRIGGER usage_work_orphan AFTER DELETE ON usage_accounts
BEGIN
    DELETE FROM usage_work WHERE worker_id=OLD.worker_id AND account_id=OLD.account_id;
END;
