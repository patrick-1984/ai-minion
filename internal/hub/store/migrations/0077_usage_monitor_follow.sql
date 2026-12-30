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
-- The process that took the seat of the selected one and to which the
-- conversation belongs. Empty while it belongs to the selected process.
ALTER TABLE usage_monitors ADD COLUMN conversation_binding TEXT NOT NULL DEFAULT '';
-- 1 while that process last named another account: what it holds counts for
-- the selection only after it has named the selected one.
ALTER TABLE usage_monitors ADD COLUMN conversation_foreign INTEGER NOT NULL DEFAULT 0;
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
-- A used-up allowance counts until its own reset or a later reading of the
-- same allowance, so a reading keeps the last use per allowance instead of one
-- time for all. dated_at is the last measurement whose time is proven: only
-- that allows another message after one that may have been sent.
ALTER TABLE usage_monitor_readings ADD COLUMN windows TEXT NOT NULL DEFAULT '[]';
ALTER TABLE usage_monitor_readings ADD COLUMN dated_at INTEGER NOT NULL DEFAULT 0;
UPDATE usage_monitor_readings SET windows=coalesce((SELECT json_extract(a.body,'$.windows') FROM usage_accounts a
WHERE a.worker_id=usage_monitor_readings.worker_id AND a.account_id=usage_monitor_readings.account_id),'[]');
-- An account view with another chosen source does not show the used-up
-- allowance: only its reset is known. It ends there by itself. The largest
-- number stood for no known reset: that one ends with the next reading.
UPDATE usage_monitor_readings SET windows=json_insert(windows,'$[#]',json_object('scope','before-upgrade','period','',
'used_percent',100,'duration_ms',CASE WHEN exhausted_until<9223372036854775807 THEN 1 END,
'resets_at',nullif(exhausted_until,9223372036854775807),'measured_at',observed_at,'basis','account'))
WHERE exhausted_until>observed_at AND NOT EXISTS(SELECT 1 FROM json_each(windows) w
WHERE json_extract(w.value,'$.used_percent')>=100
AND coalesce(json_extract(w.value,'$.resets_at'),9223372036854775807)>=exhausted_until);
ALTER TABLE usage_monitor_readings DROP COLUMN exhausted_until;
-- Since when the session chosen as the only source of an account does not
-- show that account any more. A harness that starts again is back in seconds.
ALTER TABLE usage_collectors ADD COLUMN source_lost_at INTEGER NOT NULL DEFAULT 0;
