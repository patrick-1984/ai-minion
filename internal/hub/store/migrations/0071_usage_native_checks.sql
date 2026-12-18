-- Keep only the latest returned windows from each eligible collector source.
CREATE TABLE usage_native_checks (
    worker_id TEXT NOT NULL,
    account_id TEXT NOT NULL,
    plan TEXT NOT NULL,
    probe_at INTEGER NOT NULL,
    windows TEXT NOT NULL,
    PRIMARY KEY (worker_id, account_id),
    FOREIGN KEY (worker_id, account_id) REFERENCES usage_accounts(worker_id, account_id) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE INDEX usage_native_checks_account ON usage_native_checks(account_id);

CREATE TRIGGER usage_native_check_source_changed
AFTER UPDATE OF preferred_worker, preferred_session ON usage_collectors
WHEN OLD.preferred_worker IS NOT NEW.preferred_worker OR OLD.preferred_session IS NOT NEW.preferred_session
BEGIN
    DELETE FROM usage_native_checks WHERE account_id=NEW.account_id;
END;

-- A passive report can temporarily change active_worker without making a
-- native check. A new lease on another Worker or a replacement for an expired
-- lease ends continuity.
CREATE TRIGGER usage_native_check_lease_changed
AFTER UPDATE OF lease_id ON usage_collectors
WHEN NEW.lease_id<>'' AND OLD.lease_id<>NEW.lease_id
BEGIN
    DELETE FROM usage_native_checks WHERE account_id=NEW.account_id
        AND (worker_id<>NEW.active_worker OR OLD.lease_id<>'');
END;

CREATE TRIGGER usage_native_check_profile_changed
AFTER UPDATE OF body, can_poll ON usage_accounts
WHEN NEW.can_poll=0 AND OLD.can_poll=1
  OR json_extract(OLD.body,'$.provider') IS NOT json_extract(NEW.body,'$.provider')
  OR json_extract(OLD.body,'$.auth_mode') IS NOT json_extract(NEW.body,'$.auth_mode')
  OR coalesce(json_extract(OLD.body,'$.plan'),'') IS NOT coalesce(json_extract(NEW.body,'$.plan'),'')
BEGIN
    DELETE FROM usage_native_checks WHERE worker_id=NEW.worker_id AND account_id=NEW.account_id;
END;
