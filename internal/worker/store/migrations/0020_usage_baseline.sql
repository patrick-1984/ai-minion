-- A supported, approved welcome activates baseline metadata reporting. The
-- old usage_policy field records an explicit choice and is never backfilled.
ALTER TABLE hub_enrollment ADD COLUMN usage_baseline_policy INTEGER NOT NULL DEFAULT 0;

CREATE VIEW effective_usage_enrollment AS
SELECT id, hub_pub, worker_id, owner, owner_id, usage_policy,
       hex(hub_pub)||':'||worker_id||':'||owner_id||':'||owner AS grant_id
  FROM hub_enrollment
 WHERE usage_baseline_policy=1 AND usage_hub_policy=1 AND worker_id<>'' AND owner<>'';

DROP TRIGGER usage_registration_changed;
DROP TRIGGER usage_native_new_owner;
DROP TRIGGER harness_revoke;
DROP TRIGGER harness_titles_revoke;

CREATE TRIGGER usage_binding_changed AFTER UPDATE OF hub_pub,worker_id,owner,owner_id ON hub_enrollment
WHEN OLD.hub_pub<>NEW.hub_pub OR OLD.worker_id<>NEW.worker_id OR OLD.owner<>NEW.owner OR OLD.owner_id<>NEW.owner_id
BEGIN
    UPDATE hub_enrollment SET usage_policy=0,usage_required=1,usage_baseline_policy=0,usage_hub_policy=0 WHERE id=NEW.id;
    DELETE FROM usage_native;
    DELETE FROM usage_native_events;
    DELETE FROM harness_events;
    DELETE FROM harness_titles;
END;

CREATE TRIGGER usage_baseline_revoked AFTER UPDATE OF usage_baseline_policy,usage_hub_policy ON hub_enrollment
WHEN OLD.usage_baseline_policy=1 AND OLD.usage_hub_policy=1 AND (NEW.usage_baseline_policy<>1 OR NEW.usage_hub_policy<>1)
BEGIN
    DELETE FROM usage_native;
    DELETE FROM usage_native_events;
    DELETE FROM harness_events;
    DELETE FROM harness_titles;
END;
