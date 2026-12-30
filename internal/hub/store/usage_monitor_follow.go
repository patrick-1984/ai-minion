package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// A selection names one process. The owner means the watched session: a
// Claude Code that was left and started again in its pane, or the same
// conversation resumed after the host restarted, is still the one they
// chose. The Hub follows it only on what the Worker reports about the
// process itself, never on a session name alone:
//
//   - the same seat: the same terminal incarnation, pane, harness and
//     profile, with the selected account; or
//   - after that terminal ended: one session of the same name on the same
//     Worker whose own process holds the same conversation, with the same
//     harness and the selected account.
//
// Everything else ends the selection as before. Following changes only
// which process is meant: the next check, prompt, update or clear is
// verified by the Worker against the new process like the first one.

// usageFollowWindow is how long a selection waits after its session ended:
// the person may start the harness again in the same pane, or the host may
// restart and the conversation come back in another terminal. It authorizes
// nothing meanwhile.
const usageFollowWindow = 24 * time.Hour

// replacedMonitor is the state of a selection whose session shows another
// process. In the seat of the selected one, and with nothing that
// contradicts the selection, it is "unavailable": nothing is authorized
// until the next claim follows it or more is known (a new process has no
// verified account for a moment). Otherwise the selection ends.
func replacedMonitor(job MonitorJob, row ops.UsageSession) string {
	switch {
	case job.Seat == "" || job.AccountID == "",
		row.MonitorBinding != "" && row.MonitorSeat != job.Seat,
		row.Name != job.Name, row.CustomEndpoint, row.Endpoint != "",
		row.Harness != "" && row.Harness != job.Harness,
		row.Provider != "" && row.Provider != job.Provider,
		row.AuthMode != "" && row.AuthMode != "unknown" && row.AuthMode != job.AuthMode,
		row.AccountID != "" && row.AccountID != job.AccountID:
		return "reselect"
	}
	return "unavailable"
}

// awaitsReturn reports that the session of a selection ended a short while
// ago (the harness reported its end, or the terminal is gone) and may still
// come back.
func awaitsReturn(job MonitorJob, ended sql.NullInt64, now time.Time) bool {
	return ended.Valid && job.Seat != "" && job.AccountID != "" && now.Before(time.UnixMilli(ended.Int64).Add(usageFollowWindow))
}

// rememberMonitor keeps the seat and the conversation of a selected process
// with every accepted report that shows exactly this process, not only at the
// next check: until then the process can be replaced or its host restart, and
// an older conversation would be taken for the one it held. The binding is of
// a process that runs, so it counts beside metrics of any age. A process that
// names no conversation for a moment keeps the one it proved. Once another
// process has taken the same seat, only what that one holds counts: a later
// report can show no more than the shell it left. After it named another
// account it holds nothing for the selection until it names the selected one:
// a report that leaves the account out takes nothing back. After a verified
// restart a late report can still show the process before it: that one took no
// place, and what it held last is what the restart resumed.
func rememberMonitor(ctx context.Context, tx *sql.Tx, workerID, owner string, row ops.UsageSession) error {
	if row.MonitorBinding == "" || row.MonitorSeat == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE usage_monitors SET seat=?1,conversation_binding='',conversation_foreign=0,
		conversation=CASE WHEN ?2<>'' THEN ?2 WHEN conversation_binding<>'' THEN '' ELSE conversation END
		WHERE session_id=?3 AND worker_id=?4 AND owner_id=?5 AND ?6 IN (binding,handoff_previous_binding) AND ?7 IN ('',account_id) AND next_check>0
		AND (seat<>?1 OR ?2 NOT IN ('',conversation) OR conversation_binding<>'')`,
		row.MonitorSeat, row.MonitorConversation, row.ID, workerID, owner, row.MonitorBinding, row.AccountID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE usage_monitors SET conversation_binding=?6,
		conversation_foreign=CASE WHEN ?7<>'' THEN ?7<>account_id WHEN conversation_binding<>?6 THEN 0 ELSE conversation_foreign END,
		conversation=CASE
		WHEN ?7 NOT IN ('',account_id) THEN ''
		WHEN conversation_binding<>?6 THEN ?2
		WHEN ?2='' OR ?7='' AND conversation_foreign=1 THEN conversation
		ELSE ?2 END
		WHERE session_id=?3 AND worker_id=?4 AND owner_id=?5 AND binding NOT IN ('',?6) AND handoff_previous_binding<>?6 AND seat=?1 AND next_check>0
		AND (conversation_binding<>?6 OR ?7<>'' AND conversation_foreign<>(?7<>account_id) OR ?2 NOT IN ('',conversation))`,
		row.MonitorSeat, row.MonitorConversation, row.ID, workerID, owner, row.MonitorBinding, row.AccountID)
	return err
}

// followMonitor moves a selection to the process that took the place of the
// selected one. The caller holds the claim's transaction, in which no check,
// update or clear of the selection is under way. The preferences stay; the
// revision changes, so nothing decided for the old process applies to the
// new one.
func followMonitor(ctx context.Context, tx *sql.Tx, job MonitorJob, now time.Time) (MonitorJob, bool, error) {
	if job.Binding == "" || job.AccountID == "" {
		return job, false, nil
	}
	row, ended, err := usageMonitorSession(ctx, tx, job.WorkerID, job.SessionID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			err = nil
		}
		return job, false, err
	}
	session := job.SessionID
	if !ended.Valid {
		if job.Seat == "" || row.MonitorSeat != job.Seat {
			return job, false, nil
		}
		// The follow-up of an unconfirmed restart settles its own process.
		if held, err := restartHeld(ctx, tx, job, row, now); err != nil || held {
			return job, false, err
		}
	} else {
		if row.MonitorBinding != "" && row.MonitorBinding != job.Binding {
			// Another process had taken the place before the session ended:
			// what that one held counts (rememberMonitor), not what the
			// selected one had left.
			if replacedMonitor(job, row) != "unavailable" {
				return job, false, nil
			}
		}
		if job.Conversation == "" || !awaitsReturn(job, ended, now) {
			return job, false, nil
		}
		if session, row, err = resumedElsewhere(ctx, tx, job, row); err != nil || session == "" {
			return job, false, err
		}
	}
	if row.MonitorBinding == "" || row.MonitorSeat == "" || row.MonitorBinding == job.Binding || !sameMaintenanceSession(job, row) {
		return job, false, nil
	}
	revision := NewID()
	due := contextClearFirstDue(job.Harness, job.Provider, now)
	if err := confirmMonitorUpdate(tx.ExecContext(ctx, `UPDATE usage_monitors SET
		session_id=?1,binding=?2,seat=?3,
		conversation=CASE WHEN ?4<>'' THEN ?4 WHEN conversation_binding=?2 THEN conversation ELSE '' END,
		conversation_binding='',conversation_foreign=0,revision=?5,status='pending',
		handoff_previous_binding='',handoff_until=0,
		update_status=CASE auto_update WHEN 1 THEN 'pending' ELSE update_status END,
		update_reason=CASE auto_update WHEN 1 THEN '' ELSE update_reason END,
		running_version=CASE auto_update WHEN 1 THEN '' ELSE running_version END,
		available_version=CASE auto_update WHEN 1 THEN '' ELSE available_version END,
		next_update=CASE auto_update WHEN 1 THEN ?6 ELSE next_update END,
		update_hold_until=CASE auto_update WHEN 1 THEN 0 ELSE update_hold_until END,
		next_clear=CASE WHEN keep_small=0 THEN 0 WHEN next_clear>0 THEN next_clear ELSE ?7 END
		WHERE session_id=?8 AND worker_id=?9 AND owner_id=?10 AND revision=?11 AND next_check>0
		AND attempt_until<=?6 AND update_attempt='' AND clear_attempt=''`,
		// The new process keeps the conversation it proved before. Without a
		// proof of its own it has none yet: the one of the process before it
		// is no evidence.
		session, row.MonitorBinding, row.MonitorSeat, row.MonitorConversation, revision, now.UnixMilli(), due,
		job.SessionID, job.WorkerID, job.OwnerID, job.Revision)); err != nil {
		return job, false, err
	}
	if session != job.SessionID {
		// The owner's later choice for this session still releases its prompt.
		if _, err := tx.ExecContext(ctx, `UPDATE usage_monitor_prompts SET session_id=? WHERE session_id=? AND owner_id=? AND account_id=?`,
			session, job.SessionID, job.OwnerID, job.AccountID); err != nil {
			return job, false, err
		}
	}
	next, err := scanMonitor(tx.QueryRowContext(ctx, `SELECT `+monitorColumns+` FROM usage_monitors m WHERE m.session_id=? AND m.revision=?`, session, revision))
	next.Followed = err == nil
	return next, err == nil, err
}

// resumedElsewhere finds the one live session of the Worker that has the
// name of the ended one, started later and whose own process holds the
// selected conversation. A session that is selected itself stays what it
// is. With none, or more than one, there is no answer.
func resumedElsewhere(ctx context.Context, tx *sql.Tx, job MonitorJob, old ops.UsageSession) (string, ops.UsageSession, error) {
	rows, err := tx.QueryContext(ctx, `SELECT s.id,s.body,s.monitor_seat,s.monitor_conversation FROM usage_sessions s
		WHERE s.worker_id=? AND s.ended_at IS NULL AND s.monitor_conversation=? AND s.id<>? AND json_extract(s.body,'$.name')=?
		AND NOT EXISTS(SELECT 1 FROM usage_monitors other WHERE other.session_id=s.id) LIMIT 2`,
		job.WorkerID, job.Conversation, job.SessionID, job.Name)
	if err != nil {
		return "", ops.UsageSession{}, err
	}
	defer func() { _ = rows.Close() }()
	var found string
	var session ops.UsageSession
	for rows.Next() {
		if found != "" {
			return "", ops.UsageSession{}, nil
		}
		var body string
		var row ops.UsageSession
		if err := rows.Scan(&found, &body, &row.MonitorSeat, &row.MonitorConversation); err != nil {
			return "", ops.UsageSession{}, err
		}
		if err := json.Unmarshal([]byte(body), &row); err != nil {
			return "", ops.UsageSession{}, err
		}
		session = row
	}
	if err := rows.Err(); err != nil {
		return "", ops.UsageSession{}, err
	}
	if session.StartedAt == nil || session.StoppedAt != nil || old.StartedAt == nil || *session.StartedAt <= *old.StartedAt {
		return "", ops.UsageSession{}, nil
	}
	return found, session, nil
}
