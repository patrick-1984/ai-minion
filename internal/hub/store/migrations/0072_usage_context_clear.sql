-- Keeping the conversation of a managed monitor small is a preference that
-- is on by default for every managed selection, including existing ones.
-- It never grants console input: the Worker clears only a session that
-- already allows ordinary input, after its own idle and editor checks.
ALTER TABLE usage_monitors ADD COLUMN keep_small INTEGER NOT NULL DEFAULT 1 CHECK(keep_small IN (0,1));
ALTER TABLE usage_monitors ADD COLUMN clear_status TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_monitors ADD COLUMN last_clear INTEGER NOT NULL DEFAULT 0;
ALTER TABLE usage_monitors ADD COLUMN last_clear_check INTEGER NOT NULL DEFAULT 0;
ALTER TABLE usage_monitors ADD COLUMN next_clear INTEGER NOT NULL DEFAULT 0;
ALTER TABLE usage_monitors ADD COLUMN clear_attempt TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_monitors ADD COLUMN clear_until INTEGER NOT NULL DEFAULT 0;
ALTER TABLE usage_monitors ADD COLUMN clear_sent INTEGER NOT NULL DEFAULT 0 CHECK(clear_sent IN (0,1));
-- The first clear of an existing active Claude selection is due one
-- interval (12 hours) after the later of the upgrade and its next scheduled
-- quota check, never immediately, even when that check is overdue. A
-- selection the Worker cannot clear (Codex) gets no due time.
UPDATE usage_monitors
SET next_clear=max(next_check,CAST((julianday('now')-2440587.5)*86400000 AS INTEGER))+43200000
WHERE next_check>0 AND harness='claude' AND provider='Anthropic';
CREATE INDEX usage_context_clear_due ON usage_monitors(next_clear,session_id) WHERE keep_small=1;
-- A stopped, restored or retired selection schedules no clear and a late
-- outcome of an attempt in flight can no longer be recorded.
CREATE TRIGGER usage_context_clear_retire AFTER UPDATE OF next_check ON usage_monitors
WHEN NEW.next_check=0 AND (NEW.next_clear<>0 OR NEW.clear_attempt<>'')
BEGIN
    UPDATE usage_monitors SET next_clear=0,clear_attempt='',clear_until=0,clear_sent=0
        WHERE session_id=NEW.session_id;
END;
