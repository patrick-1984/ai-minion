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
// it off ends any clear in flight: its late outcome cannot be recorded.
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
		status, next = "", now.Add(ops.UsageContextClearInterval).UnixMilli()
	}
	return confirmMonitorUpdate(tx.ExecContext(ctx, `UPDATE usage_monitors SET keep_small=?,clear_status=?,next_clear=?,
		clear_attempt='',clear_until=0,clear_sent=0 WHERE session_id=? AND revision=?`,
		enabled, status, next, job.SessionID, job.Revision))
}

// contextClearSelection requires the same identity checks as maintenance:
// the current owner and approved Worker, the live session row with the
// selected subscription and the exact process binding. Only Claude Code
// has a clear command the Worker can verify.
func contextClearSelection(ctx context.Context, tx *sql.Tx, job MonitorJob, now time.Time) (bool, error) {
	if job.Harness != "claude" || job.Provider != "Anthropic" {
		return false, nil
	}
	return maintenanceSelection(ctx, tx, job, now)
}

// ClaimUsageContextClear reserves at most one clear per Worker. It excludes a
// quota attempt, a harness update and a restart handoff of the same session.
// A dispatched attempt whose lease expired without an outcome is held as
// uncertain and never repeated automatically.
func (s *Store) ClaimUsageContextClear(ctx context.Context, now time.Time) (job MonitorJob, err error) {
	at := now.UnixMilli()
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, `UPDATE usage_monitors
			SET clear_status=CASE clear_sent WHEN 1 THEN 'uncertain' ELSE 'unavailable' END,
			next_clear=CASE clear_sent WHEN 1 THEN 0 ELSE ? END,
			last_clear_check=?,clear_attempt='',clear_until=0,clear_sent=0
			WHERE clear_attempt<>'' AND clear_until<=?`, now.Add(contextClearRetry("unavailable")).UnixMilli(), at, at)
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

const contextClearActive = `m.session_id=? AND m.worker_id=? AND m.owner_id=? AND m.revision=?
	AND m.clear_attempt=? AND m.clear_attempt<>'' AND m.clear_until>? AND m.binding=? AND m.account_id=?
	AND m.name=? AND m.harness=? AND m.provider=? AND m.auth_mode=? AND m.next_check>0 AND m.keep_small=1
	AND m.handoff_previous_binding='' AND m.update_attempt=''
	AND EXISTS(SELECT 1 FROM workers w WHERE w.id=m.worker_id AND w.owner_id=m.owner_id AND w.approval='approved')
	AND ` + monitorOwnerEligible

func contextClearIDs(j MonitorJob, now time.Time) []any {
	return []any{j.SessionID, j.WorkerID, j.OwnerID, j.Revision, j.AttemptID, now.UnixMilli(), j.Binding, j.AccountID, j.Name, j.Harness, j.Provider, j.AuthMode}
}

// ContextClearCurrent reports whether the claimed attempt still belongs to
// the current owner's unchanged selection with the preference on.
func (s *Store) ContextClearCurrent(ctx context.Context, j MonitorJob, now time.Time) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_monitors m WHERE `+contextClearActive+`)`, contextClearIDs(j, now)...).Scan(&ok)
	return ok, err
}

// DispatchContextClear is the last Hub action before the typed request is
// written. From then on a missing reply is an uncertain clear.
func (s *Store) DispatchContextClear(ctx context.Context, j MonitorJob, now time.Time) (bool, error) {
	var ok bool
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		active, err := contextClearSelection(ctx, tx, j, now)
		if err != nil || !active {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE usage_monitors AS m SET clear_sent=1 WHERE `+contextClearActive+` AND m.clear_sent=0`, contextClearIDs(j, now)...)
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
// Zero holds the selection: an uncertain clear is never retried blindly.
func contextClearRetry(status string) time.Duration {
	switch status {
	case "cleared":
		return ops.UsageContextClearInterval
	case "fresh":
		return time.Hour
	case "recent", "busy":
		return ops.UsageContextClearIdle
	case "uncertain":
		return 0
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

// FinishUsageContextClear records the outcome of the current attempt only.
// A late reply after withdrawal, a newer revision or a new attempt is ignored.
func (s *Store) FinishUsageContextClear(ctx context.Context, j MonitorJob, status string, now time.Time) error {
	if !validContextClearOutcome(status) {
		status = "unavailable"
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var sent bool
		err := tx.QueryRowContext(ctx, `SELECT m.clear_sent FROM usage_monitors m WHERE `+contextClearActive, contextClearIDs(j, now)...).Scan(&sent)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if !sent && (status == "cleared" || status == "uncertain") {
			return ErrMonitorConflict
		}
		next := int64(0)
		if after := contextClearRetry(status); after > 0 {
			next = now.Add(after).UnixMilli()
		}
		_, err = tx.ExecContext(ctx, `UPDATE usage_monitors SET clear_status=?,last_clear_check=?,next_clear=?,
			last_clear=CASE WHEN ?='cleared' THEN ? ELSE last_clear END,
			clear_attempt='',clear_until=0,clear_sent=0
			WHERE session_id=? AND revision=? AND clear_attempt=?`,
			status, now.UnixMilli(), next, status, now.UnixMilli(), j.SessionID, j.Revision, j.AttemptID)
		return err
	})
}
