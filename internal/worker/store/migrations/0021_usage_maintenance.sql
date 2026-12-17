-- Record the last handoff per selection before an installer or terminal
-- command can take effect. Payloads contain only local proof digests, release
-- versions, operation identifiers and stage timestamps.
CREATE TABLE usage_maintenance_receipts (
    grant_id TEXT NOT NULL,
    session_id TEXT NOT NULL,
    body TEXT NOT NULL,
    PRIMARY KEY (grant_id, session_id)
);
CREATE TRIGGER usage_maintenance_reset AFTER DELETE ON hub_enrollment
BEGIN DELETE FROM usage_maintenance_receipts; END;
CREATE TRIGGER usage_maintenance_revoke AFTER UPDATE OF hub_pub,worker_id,owner,owner_id,usage_baseline_policy,usage_hub_policy ON hub_enrollment
WHEN OLD.hub_pub<>NEW.hub_pub OR OLD.worker_id<>NEW.worker_id OR OLD.owner<>NEW.owner OR OLD.owner_id<>NEW.owner_id
OR NEW.usage_baseline_policy<>1 OR NEW.usage_hub_policy<>1
BEGIN DELETE FROM usage_maintenance_receipts; END;
