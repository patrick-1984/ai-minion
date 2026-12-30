-- A selection names one process. The Worker also reports where that process
-- runs (its terminal, pane, harness and profile) and which conversation it
-- holds. With both, a selection survives the process: a harness that was
-- left and started again in its pane, or a conversation that was resumed
-- after its terminal ended with the host. Empty until the Worker reports
-- them for the selected process itself; a selection without them ends with
-- its process as before.
ALTER TABLE usage_sessions ADD COLUMN monitor_seat TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_sessions ADD COLUMN monitor_conversation TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_monitors ADD COLUMN seat TEXT NOT NULL DEFAULT '';
ALTER TABLE usage_monitors ADD COLUMN conversation TEXT NOT NULL DEFAULT '';
-- Outcomes that used to stop a selection for good are checked again: every
-- later attempt verifies the session from the start.
UPDATE usage_monitors SET next_update=1
WHERE auto_update=1 AND next_check>0 AND next_update=0 AND update_status='changed' AND update_attempt='';
UPDATE usage_monitors SET next_clear=max(last_clear_check,next_check)+43200000
WHERE keep_small=1 AND next_check>0 AND next_clear=0 AND clear_status='uncertain' AND clear_attempt=''
AND harness='claude' AND provider='Anthropic';
-- When the last clear was sent that may have run. Cleared only by an outcome
-- that proves nothing was typed: an unconfirmed clear is not repeated before
-- its interval, whatever else brings the next one forward.
ALTER TABLE usage_monitors ADD COLUMN clear_sent_at INTEGER NOT NULL DEFAULT 0;
UPDATE usage_monitors SET clear_sent_at=last_clear_check WHERE clear_status='uncertain' OR clear_sent=1;
