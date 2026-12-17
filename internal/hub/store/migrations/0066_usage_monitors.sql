-- Passive usage preferences do not authorize a scheduled terminal action.
CREATE TABLE usage_monitors (
    session_id TEXT PRIMARY KEY,
    owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    worker_id TEXT NOT NULL REFERENCES workers(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    account_id TEXT NOT NULL,
    provider TEXT NOT NULL,
    harness TEXT NOT NULL,
    auth_mode TEXT NOT NULL,
    binding TEXT NOT NULL,
    revision TEXT NOT NULL,
    status TEXT NOT NULL,
    login_required INTEGER NOT NULL DEFAULT 0,
    last_check INTEGER NOT NULL DEFAULT 0,
    last_evidence INTEGER NOT NULL DEFAULT 0,
    last_prompt INTEGER NOT NULL DEFAULT 0,
    next_check INTEGER NOT NULL DEFAULT 0,
    attempt_id TEXT NOT NULL DEFAULT '',
    attempt_until INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX usage_monitors_owner ON usage_monitors(owner_id, worker_id, session_id);
CREATE INDEX usage_monitors_due ON usage_monitors(next_check, session_id) WHERE next_check > 0;

-- Shared account pacing survives removal of a designation, Worker, or owner.
-- This row intentionally carries no credentials or provider message content.
CREATE TABLE usage_monitor_prompts (
    account_id TEXT PRIMARY KEY,
    owner_id TEXT NOT NULL,
    session_id TEXT NOT NULL,
    attempt_id TEXT NOT NULL,
    reserved_at INTEGER NOT NULL,
    held INTEGER NOT NULL CHECK(held IN (0, 1))
) WITHOUT ROWID;

CREATE TRIGGER usage_monitor_worker_reassigned AFTER UPDATE OF owner_id ON workers
WHEN OLD.owner_id <> NEW.owner_id
BEGIN
    DELETE FROM usage_monitors WHERE worker_id = OLD.id;
END;

CREATE TRIGGER usage_monitor_owner_deactivated AFTER UPDATE OF active ON users
WHEN NEW.active = 0
BEGIN
    UPDATE usage_monitors SET status = 'forbidden', next_check = 0, attempt_id = '', attempt_until = 0
    WHERE owner_id = NEW.id;
END;

CREATE TRIGGER usage_monitor_owner_lost_role AFTER DELETE ON user_roles
WHEN NOT EXISTS (SELECT 1 FROM user_roles WHERE user_id = OLD.user_id)
BEGIN
    UPDATE usage_monitors SET status = 'forbidden', next_check = 0, attempt_id = '', attempt_until = 0
    WHERE owner_id = OLD.user_id;
END;

-- Record the age and availability of actual quota observations before
-- display preferences or window merging can alter their provenance.
CREATE TABLE usage_monitor_readings (
    worker_id TEXT NOT NULL,
    account_id TEXT NOT NULL,
    provider TEXT NOT NULL,
    observed_at INTEGER NOT NULL,
    valid_until INTEGER NOT NULL,
    exhausted_until INTEGER NOT NULL,
    measured_at INTEGER NOT NULL,
    PRIMARY KEY (account_id, worker_id),
    FOREIGN KEY (worker_id, account_id) REFERENCES usage_accounts(worker_id, account_id) ON DELETE CASCADE
) WITHOUT ROWID;
