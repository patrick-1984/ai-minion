-- A verified restart may precede the inventory that reports its new
-- binding. Retain the exact old binding only while awaiting confirmation.
ALTER TABLE usage_monitors ADD COLUMN handoff_previous_binding TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_monitors ADD COLUMN handoff_until INTEGER NOT NULL DEFAULT 0;

CREATE TRIGGER usage_monitor_handoff_retire AFTER UPDATE OF next_check ON usage_monitors
WHEN NEW.next_check=0 AND NEW.handoff_previous_binding<>''
BEGIN
    UPDATE usage_monitors SET handoff_previous_binding='',handoff_until=0
    WHERE session_id=NEW.session_id;
END;
