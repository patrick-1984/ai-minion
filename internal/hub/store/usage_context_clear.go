package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// usageContextClearLease bounds one scheduled clear, including the Worker's
// verification of the new conversation after the command.
const usageContextClearLease = 90 * time.Second

// setMonitorKeepSmall changes only the context clearing preference of the
// displayed selection. It keeps the revision, so a quota check, a harness
// update or a held prompt of the same selection is not disturbed. Turning
// it off ends an attempt that was not yet sent. An attempt already sent to
// the Worker cannot be recalled: it stays recorded until its outcome is
// known, and the caller reports it as unresolved.
func setMonitorKeepSmall(ctx context.Context, tx *sql.Tx, job MonitorJob, a ops.UsageMonitorSetArgs, now time.Time) error {
	if a.Revision != job.Revision {
		return ErrMonitorConflict
	}
	enabled := *a.KeepSmall
	if enabled && job.NextCheck == 0 {
		return ErrMonitorConflict
	}
	if job.KeepSmall == enabled {
		return nil
	}
	status, next := "off", int64(0)
	if enabled {
		status, next = "", contextClearFirstDue(job.Harness, job.Provider, now)
	}
	return confirmMonitorUpdate(tx.ExecContext(ctx, `UPDATE usage_monitors SET keep_small=?,next_clear=?,
		clear_status=CASE WHEN clear_sent=1 AND clear_attempt<>'' THEN clear_status ELSE ? END,
		clear_attempt=CASE WHEN clear_sent=1 THEN clear_attempt ELSE '' END,
		clear_until=CASE WHEN clear_sent=1 THEN clear_until ELSE 0 END
		WHERE session_id=? AND revision=?`,
		enabled, next, status, job.SessionID, job.Revision))
}

// contextClearFirstDue is the first due time of a new or re-enabled
// preference. A selection the Worker cannot clear has no due time.
func contextClearFirstDue(harness, provider string, now time.Time) int64 {
	if harness != "claude" || provider != "Anthropic" {
		return 0
	}
	return now.Add(ops.UsageContextClearInterval).UnixMilli()
}

// contextClearDispatched reports whether a clear of the session was sent to
// the Worker and has no outcome yet. Withdrawing the preference or the
// selection cannot recall it.
func contextClearDispatched(ctx context.Context, tx *sql.Tx, session string, now time.Time) (bool, error) {
	var sent bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_monitors WHERE session_id=?
		AND clear_attempt<>'' AND clear_sent=1 AND clear_until>?)`, session, now.UnixMilli()).Scan(&sent)
	return sent, err
}

// contextClearSelection requires the same identity checks as maintenance:
// the current owner and approved Worker, the live session row with the
// selected subscription and the exact process binding. Only Claude Code
// has a clear command the Worker can verify.
func contextClearSelection(ctx context.Context, tx *sql.Tx, job MonitorJob, now time.Time) (bool, error) {
	if job.Harness != "claude" || job.Provider != "Anthropic" {
		return false, nil
	}
	return maintenanceSelection(ctx, tx, job, now, false)
}

// ClaimUsageContextClear reserves at most one clear per Worker. It excludes a
// quota attempt, a harness update and a restart handoff of the same session.
// A dispatched attempt whose lease expired without an outcome is uncertain:
// the next one is due a whole interval later.
func (s *Store) ClaimUsageContextClear(ctx context.Context, now time.Time) (job MonitorJob, err error) {
	at := now.UnixMilli()
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, `UPDATE usage_monitors
			SET clear_status=CASE clear_sent WHEN 1 THEN 'uncertain' ELSE 'unavailable' END,
			next_clear=CASE clear_sent WHEN 1 THEN ? ELSE ? END,
			last_clear_check=?,clear_attempt='',clear_until=0,clear_sent=0
			WHERE clear_attempt<>'' AND clear_until<=?`, now.Add(contextClearRetry("uncertain")).UnixMilli(), now.Add(contextClearRetry("unavailable")).UnixMilli(), at, at)
		if e != nil {
			return e
		}
		// Retiring a selection removes its due time. One that was taken up
		// again (recoverRetiredRestarts) is due now, though never sooner than
		// an interval after the last clear, confirmed or not.
		_, e = tx.ExecContext(ctx, `UPDATE usage_monitors SET next_clear=max(?,max(last_clear,clear_sent_at)+?)
			WHERE keep_small=1 AND next_check>0 AND next_clear=0 AND clear_attempt=''
			AND harness='claude' AND provider='Anthropic'`, at, ops.UsageContextClearInterval.Milliseconds())
		if e != nil {
			return e
		}
		job, e = scanMonitor(tx.QueryRowContext(ctx, `SELECT `+monitorColumns+` FROM usage_monitors m
			WHERE m.keep_small=1 AND m.next_clear>0 AND m.next_clear<=? AND m.next_check>0
			AND m.harness='claude' AND m.provider='Anthropic'
			AND m.attempt_until<=? AND m.update_attempt='' AND m.clear_attempt='' AND m.handoff_previous_binding=''
			AND NOT EXISTS(SELECT 1 FROM usage_monitors other WHERE other.worker_id=m.worker_id
				AND (other.clear_attempt<>'' OR other.update_attempt<>''))
			ORDER BY m.next_clear,m.session_id LIMIT 1`, at, at))
		if errors.Is(e, sql.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		job.AttemptID = ""
		ok, e := contextClearSelection(ctx, tx, job, now)
		if e != nil {
			return e
		}
		if !ok {
			// The ordinary monitor check retires a positively different
			// process. A temporary gap is checked again later.
			_, e = tx.ExecContext(ctx, `UPDATE usage_monitors SET clear_status='unavailable',
				last_clear_check=?,next_clear=? WHERE session_id=? AND revision=?`,
				at, now.Add(contextClearRetry("unavailable")).UnixMilli(), job.SessionID, job.Revision)
			return e
		}
		job.AttemptID = NewID()
		_, e = tx.ExecContext(ctx, `UPDATE usage_monitors SET clear_attempt=?,clear_until=?,
			clear_sent=0,clear_status='checking',last_clear_check=? WHERE session_id=? AND revision=?`,
			job.AttemptID, now.Add(usageContextClearLease).UnixMilli(), at, job.SessionID, job.Revision)
		return e
	})
	return job, err
}

// A clear is fenced by its own attempt and by the identity of the selection.
// It does not use the revision: an edit of another preference rotates it
// without changing what may be cleared. Resuming, retiring or restoring the
// selection ends the attempt itself.
const contextClearActive = `m.session_id=? AND m.worker_id=? AND m.owner_id=?
	AND m.clear_attempt=? AND m.clear_attempt<>'' AND m.clear_until>? AND m.binding=? AND m.account_id=?
	AND m.name=? AND m.harness=? AND m.provider=? AND m.auth_mode=? AND m.next_check>0 AND m.keep_small=1
	AND m.handoff_previous_binding='' AND m.update_attempt=''
	AND EXISTS(SELECT 1 FROM workers w WHERE w.id=m.worker_id AND w.owner_id=m.owner_id AND w.approval='approved')
	AND ` + monitorOwnerEligible

func contextClearIDs(j MonitorJob, now time.Time) []any {
	return []any{j.SessionID, j.WorkerID, j.OwnerID, j.AttemptID, now.UnixMilli(), j.Binding, j.AccountID, j.Name, j.Harness, j.Provider, j.AuthMode}
}

// ContextClearCurrent reports whether the claimed attempt still belongs to
// the current owner's unchanged selection with the preference on.
func (s *Store) ContextClearCurrent(ctx context.Context, j MonitorJob, now time.Time) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_monitors m WHERE `+contextClearActive+`)`, contextClearIDs(j, now)...).Scan(&ok)
	return ok, err
}

// DispatchContextClear is the last Hub action before the typed request is
// written. From then on a missing reply is an uncertain clear. The time stays
// recorded until an outcome proves that nothing was typed: no reason brings
// the next clear forward to less than an interval after it.
func (s *Store) DispatchContextClear(ctx context.Context, j MonitorJob, now time.Time) (bool, error) {
	var ok bool
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		active, err := contextClearSelection(ctx, tx, j, now)
		if err != nil || !active {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE usage_monitors AS m SET clear_sent=1,clear_sent_at=? WHERE `+contextClearActive+` AND m.clear_sent=0`,
			append([]any{now.UnixMilli()}, contextClearIDs(j, now)...)...)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		ok = n == 1
		return err
	})
	return ok, err
}

// contextClearRetry is the delay before the next attempt after an outcome.
// An uncertain clear is not repeated: the next one is due a whole interval
// later, like after a clear, and verifies the session from the start.
func contextClearRetry(status string) time.Duration {
	switch status {
	case "cleared", "uncertain":
		return ops.UsageContextClearInterval
	case "fresh":
		return time.Hour
	case "recent", "busy":
		return ops.UsageContextClearIdle
	case "not_shared", "unsupported", "signed_out", "worker_update":
		return time.Hour
	default:
		return 30 * time.Minute
	}
}

// ValidContextClearOutcome accepts a Worker outcome or one of the Hub's own
// dispositions of an attempt.
func validContextClearOutcome(status string) bool {
	switch status {
	case "offline", "worker_update", "failed":
		return true
	}
	return ops.ValidUsageContextClearStatus(status)
}

// FinishUsageContextClear records the outcome of its own attempt. An attempt
// that was never sent is recorded only while it is still current. A sent
// attempt is recorded even after the preference was switched off, so the
// owner sees what happened; it schedules nothing further in that case.
// Retiring, resuming or restoring the selection ends the attempt, and its
// late reply is ignored.
func (s *Store) FinishUsageContextClear(ctx context.Context, j MonitorJob, status string, now time.Time) error {
	if !validContextClearOutcome(status) {
		status = "unavailable"
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var sent bool
		err := tx.QueryRowContext(ctx, `SELECT clear_sent FROM usage_monitors WHERE session_id=? AND worker_id=? AND owner_id=?
			AND clear_attempt=? AND clear_attempt<>''`, j.SessionID, j.WorkerID, j.OwnerID, j.AttemptID).Scan(&sent)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if !sent {
			if status == "cleared" || status == "uncertain" {
				return ErrMonitorConflict
			}
			var current bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_monitors m WHERE `+contextClearActive+`)`,
				contextClearIDs(j, now)...).Scan(&current); err != nil || !current {
				return err
			}
		}
		next := int64(0)
		if after := contextClearRetry(status); after > 0 {
			next = now.Add(after).UnixMilli()
		}
		_, err = tx.ExecContext(ctx, `UPDATE usage_monitors SET clear_status=?,last_clear_check=?,
			next_clear=CASE WHEN keep_small=1 AND next_check>0 THEN ? ELSE 0 END,
			last_clear=CASE WHEN ?='cleared' THEN ? ELSE last_clear END,
			clear_sent_at=CASE WHEN clear_sent=0 OR ? IN ('cleared','uncertain') THEN clear_sent_at ELSE 0 END,
			clear_attempt='',clear_until=0,clear_sent=0
			WHERE session_id=? AND clear_attempt=?`,
			status, now.UnixMilli(), next, status, now.UnixMilli(), status, j.SessionID, j.AttemptID)
		return err
	})
}
