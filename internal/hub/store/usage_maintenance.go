package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// A preference edit changes the selection revision. It never gives a
// previously anonymous or replaced session maintenance authority.
func setMonitorMaintenance(ctx context.Context, tx *sql.Tx, job MonitorJob, a ops.UsageMonitorSetArgs, now time.Time) error {
	if a.Revision != job.Revision {
		return ErrMonitorConflict
	}
	enabled := *a.AutoUpdate
	status, next := "off", int64(0)
	if enabled {
		if job.NextCheck == 0 || job.Binding != a.Binding || job.AccountID != a.AccountID {
			return ErrMonitorConflict
		}
		ok, err := maintenanceSelection(ctx, tx, job, now, false)
		if err != nil {
			return err
		}
		if !ok {
			return ErrMonitorConflict
		}
		status, next = "pending", now.UnixMilli()
	}
	if job.AutoUpdate == enabled {
		if !enabled {
			// Updates are off already, perhaps since a moment ago: the
			// selection was retired while this request was on its way. The
			// owner's "off" still stands against everything that could
			// switch them on again by itself (recoverRetiredRestarts): the
			// hold is used up and what the retirement left is removed.
			_, err := tx.ExecContext(ctx, `UPDATE usage_monitors SET update_hold_until=1,update_reason='',
				running_version='',available_version='',last_update_check=0,next_update=0
				WHERE session_id=? AND revision=? AND auto_update=0`, job.SessionID, job.Revision)
			return err
		}
		return nil
	}
	// The hold column is the one record of whether an unconfirmed restart
	// may still keep or bring back this selection: zero when the owner
	// switches updates on, used up (one) when the owner switches them off.
	hold := 1
	if enabled {
		hold = 0
	}
	_, err := tx.ExecContext(ctx, `UPDATE usage_monitors SET revision=?,auto_update=?,update_status=?,update_reason='',
		running_version='',available_version='',last_update_check=0,next_update=?,
		update_attempt='',update_until=0,update_sent=0,update_hold_until=`+strconv.Itoa(hold)+`,
		status=CASE WHEN status='checking' THEN 'pending' ELSE status END,
		attempt_id='',attempt_until=0
		WHERE session_id=? AND revision=?`, NewID(), enabled, status, next, job.SessionID, job.Revision)
	return err
}

// followUp is true only for the claim and the dispatch of harness
// maintenance: there the follow-up of an unconfirmed restart may go out for
// a held selection whose session reports another process. Every other user
// (a context clear, the owner switching updates on) needs the exact live
// process binding.
func maintenanceSelection(ctx context.Context, tx *sql.Tx, job MonitorJob, now time.Time, followUp bool) (bool, error) {
	row, status, err := usageMonitorState(ctx, tx, &job, now)
	if err != nil {
		return false, err
	}
	provider := job.Harness == "claude" && job.Provider == "Anthropic" || job.Harness == "codex" && job.Provider == "OpenAI"
	if status == "unavailable" && followUp {
		// The follow-up of an unconfirmed restart goes out for the old
		// selection although another process is reported by now: only so
		// can the Worker find its receipt of that restart. It types
		// nothing for it (see maintenanceRetry).
		held, err := restartHeld(ctx, tx, job, row, now)
		return held && provider, err
	}
	if status != "" {
		return false, nil
	}
	return provider && sameMaintenanceSession(job, row) && row.MonitorBinding != "" && row.MonitorBinding == job.Binding, nil
}

const (
	// usageRestartHold is how long an unconfirmed restart keeps its
	// selection although the session reports another process.
	usageRestartHold = 2 * time.Hour
	// usageRestartRecover is how long after its last maintenance check a
	// selection that was retired over a replaced process is taken up again
	// once for that follow-up.
	usageRestartRecover = 24 * time.Hour
)

// restartHeld reports that the session shows another process than the
// selected one, and nothing else differs, while a restart sent for the
// selection is not confirmed yet and its hold has not run out. The process
// is then most likely the restarted one. The selection stays and authorizes
// nothing but the follow-up of that restart; the Worker's verified
// "resumed" moves it to the new process.
func restartHeld(ctx context.Context, tx *sql.Tx, job MonitorJob, row ops.UsageSession, now time.Time) (bool, error) {
	if row.MonitorBinding == "" || job.Binding == "" || row.MonitorBinding == job.Binding || !sameMaintenanceSession(job, row) {
		return false, nil
	}
	var held bool
	// The hold alone decides: it is set by an unconfirmed restart and ends
	// on a definitive answer of the Worker, an owner change or its expiry.
	// An attempt that never reached the Worker (offline) leaves it.
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_monitors WHERE session_id=? AND revision=? AND auto_update=1
		AND update_hold_until>?)`, job.SessionID, job.Revision, now.UnixMilli()).Scan(&held)
	return held, err
}

// recoverRetiredRestarts takes up, once, selections that were retired over a
// replaced process while harness updates were on and an update was pending:
// what a Hub without the hold did to an unconfirmed restart. Only the
// trigger that retires a selection leaves this state (updates off with the
// last check and both versions still recorded; the owner's own switch
// clears them). The session, harness and verified account must still be the
// selected ones. The selection gets the hold and one follow-up for its old
// process binding: a Worker that holds the receipt of that restart answers
// "resumed" with the new process, any other answer retires it again as
// before, and the used-up hold keeps it from being taken up a second time.
func recoverRetiredRestarts(ctx context.Context, tx *sql.Tx, now time.Time) error {
	rows, err := tx.QueryContext(ctx, `SELECT `+monitorColumns+` FROM usage_monitors m
		JOIN workers w ON w.id=m.worker_id AND w.owner_id=m.owner_id AND w.approval='approved'
		WHERE m.status='reselect' AND m.next_check=0 AND m.auto_update=0 AND m.update_status='off' AND m.update_hold_until=0
		AND m.last_update_check>? AND m.running_version<>'' AND m.available_version<>'' AND m.running_version<>m.available_version
		AND m.binding<>'' AND m.account_id<>'' AND m.login_required=0
		AND m.attempt_id='' AND m.update_attempt='' AND m.clear_attempt='' AND m.handoff_previous_binding=''
		AND `+monitorOwnerEligible, now.Add(-usageRestartRecover).UnixMilli())
	if err != nil {
		return err
	}
	var jobs []MonitorJob
	for rows.Next() {
		job, err := scanMonitor(rows)
		if err != nil {
			_ = rows.Close()
			return err
		}
		jobs = append(jobs, job)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	at := now.UnixMilli()
	for _, job := range jobs {
		row, ended, err := usageMonitorSession(ctx, tx, job.WorkerID, job.SessionID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		provider := job.Harness == "claude" && job.Provider == "Anthropic" || job.Harness == "codex" && job.Provider == "OpenAI"
		if ended.Valid || !provider || !sameMaintenanceSession(job, row) || row.MonitorBinding == "" || row.MonitorBinding == job.Binding {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE usage_monitors SET status='unavailable',next_check=?,auto_update=1,
			update_status='uncertain',update_reason='',next_update=?,update_hold_until=?
			WHERE session_id=? AND revision=? AND next_check=0 AND auto_update=0 AND update_hold_until=0`,
			at, at, now.Add(usageRestartHold).UnixMilli(), job.SessionID, job.Revision); err != nil {
			return err
		}
	}
	return nil
}

func sameMaintenanceSession(job MonitorJob, row ops.UsageSession) bool {
	return row.Name == job.Name && row.Harness == job.Harness && row.Provider == job.Provider &&
		row.AuthMode == "subscription" && row.AuthMode == job.AuthMode &&
		!row.CustomEndpoint && row.Endpoint == "" && row.AccountID != "" && row.AccountID == job.AccountID
}

// ClaimUsageMaintenance serializes this Worker and excludes its selected
// pane from quota actions until the attempt finishes. No transaction spans
// an RPC. An expired dispatch is never silently repeated after a restart:
// it becomes "uncertain" and is checked again later like every unconfirmed
// restart (see maintenanceRetry: the Worker's receipt keeps that check from
// typing a second time).
func (s *Store) ClaimUsageMaintenance(ctx context.Context, now time.Time) (job MonitorJob, err error) {
	at := now.UnixMilli()
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		_, e := tx.ExecContext(ctx, `UPDATE usage_monitors
			SET update_status=CASE update_sent WHEN 1 THEN 'uncertain' ELSE 'pending' END,update_reason='',
			next_update=CASE update_sent WHEN 1 THEN ? ELSE ? END,
			update_hold_until=CASE WHEN update_sent=1 AND update_hold_until<=1 THEN ? ELSE update_hold_until END,
			update_attempt='',update_until=0,update_sent=0
			WHERE auto_update=1 AND update_attempt<>'' AND update_until<=?`,
			now.Add(maintenanceRetry("uncertain")).UnixMilli(), at, now.Add(usageRestartHold).UnixMilli(), at)
		if e != nil {
			return e
		}
		if e = recoverRetiredRestarts(ctx, tx, now); e != nil {
			return e
		}
		// An unconfirmed restart recorded by an earlier release has no next
		// check: plan one, so that it is looked at again like the others.
		if _, e = tx.ExecContext(ctx, `UPDATE usage_monitors SET next_update=?
			WHERE auto_update=1 AND update_status='uncertain' AND next_update=0 AND update_attempt=''`, at); e != nil {
			return e
		}
		job, e = scanMonitor(tx.QueryRowContext(ctx, `SELECT `+monitorColumns+` FROM usage_monitors m
			WHERE m.auto_update=1 AND m.next_update>0 AND m.next_update<=? AND m.next_check>0
			AND m.attempt_until<=? AND m.update_attempt='' AND m.clear_attempt='' AND m.handoff_previous_binding=''
			AND NOT EXISTS(SELECT 1 FROM usage_monitors other WHERE other.worker_id=m.worker_id AND (other.update_attempt<>'' OR other.clear_attempt<>''))
			ORDER BY m.next_update,m.session_id LIMIT 1`, at, at))
		if errors.Is(e, sql.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		job.AttemptID = ""
		ok, e := maintenanceSelection(ctx, tx, job, now, true)
		if e != nil {
			return e
		}
		if !ok {
			// A temporary gap in profile observation can heal. A different
			// process is retired by the ordinary monitor's identity check.
			_, e = tx.ExecContext(ctx, `UPDATE usage_monitors SET update_status='unavailable',update_reason='',
				last_update_check=?,next_update=? WHERE session_id=?`, at, now.Add(usageMonitorInterval).UnixMilli(), job.SessionID)
			return e
		}
		job.AttemptID = NewID()
		_, e = tx.ExecContext(ctx, `UPDATE usage_monitors SET update_attempt=?,update_until=?,
			update_sent=0,update_status='checking',update_reason='',last_update_check=? WHERE session_id=?`,
			job.AttemptID, now.Add(90*time.Second).UnixMilli(), at, job.SessionID)
		return e
	})
	return job, err
}

const maintenanceActive = `m.session_id=? AND m.worker_id=? AND m.owner_id=? AND m.revision=?
	AND m.update_attempt=? AND m.update_attempt<>'' AND m.update_until>? AND m.binding=? AND m.account_id=?
	AND m.name=? AND m.harness=? AND m.provider=? AND m.auth_mode=? AND m.next_check>0 AND m.auto_update=1
	AND m.handoff_previous_binding=''
	AND EXISTS(SELECT 1 FROM workers w WHERE w.id=m.worker_id AND w.owner_id=m.owner_id AND w.approval='approved')
	AND ` + monitorOwnerEligible

func maintenanceIDs(j MonitorJob, now time.Time) []any {
	return []any{j.SessionID, j.WorkerID, j.OwnerID, j.Revision, j.AttemptID, now.UnixMilli(), j.Binding, j.AccountID, j.Name, j.Harness, j.Provider, j.AuthMode}
}

// MaintenanceCurrent intentionally permits a new PID during an authorized
// handoff. The Worker proves the exact conversation and login, and the Hub
// rechecks the old or freshly observed binding when committing the result.
func (s *Store) MaintenanceCurrent(ctx context.Context, j MonitorJob, now time.Time) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_monitors m WHERE `+maintenanceActive+`)`, maintenanceIDs(j, now)...).Scan(&ok)
	return ok, err
}

// DispatchMaintenance is the last action before sending the typed RPC. A
// committed intent without a reply is distinguished from a failed lookup.
func (s *Store) DispatchMaintenance(ctx context.Context, j MonitorJob, now time.Time) (bool, error) {
	var ok bool
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		active, err := maintenanceSelection(ctx, tx, j, now, true)
		if err != nil || !active {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE usage_monitors AS m SET update_sent=1 WHERE `+maintenanceActive+` AND m.update_sent=0`, maintenanceIDs(j, now)...)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		ok = n == 1
		return err
	})
	return ok, err
}

// maintenanceRetry is when a result is looked at again.
//
// "uncertain" is checked again: a restart may have been typed and was not
// confirmed in time, or its answer was lost. The next request is not a
// second restart. The Worker keeps a receipt of the restart per selection
// and never types on the strength of an unconfirmed one: a later attempt
// only looks at the pane and answers "resumed" (the restarted process is
// verified), goes on as "installed" (the process of the receipt verifiably
// still runs the old release, so nothing happened), or stays "uncertain". A
// Worker without that rule answers "uncertain" each time and types nothing.
func maintenanceRetry(status string) time.Duration {
	switch status {
	case "current", "resumed", "unsupported":
		return 6 * time.Hour
	case "offline", "busy", "not_shared", "signed_out", "installed", "uncertain":
		return 15 * time.Minute
	default:
		// Also "changed": the next request verifies the session from the
		// start, and a selection of another process ends by itself.
		return time.Hour
	}
}

// FinishUsageMaintenance never lets a late acknowledgement change a newly
// selected monitor. In particular a successful installation on disk alone
// cannot change the foreground process binding.
func (s *Store) FinishUsageMaintenance(ctx context.Context, j MonitorJob, r ops.UsageMaintenanceResult, now time.Time) error {
	// A restart reason only explains: one this Hub does not know (a newer
	// Worker) is dropped, never a reason to refuse the result.
	r = r.WithKnownReason()
	if r.Status != "offline" && r.Status != "worker_update" {
		if err := r.Validate(); err != nil {
			return err
		}
	} else {
		r = ops.UsageMaintenanceResult{Status: r.Status}
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var sent bool
		err := tx.QueryRowContext(ctx, `SELECT m.update_sent FROM usage_monitors m WHERE `+maintenanceActive, maintenanceIDs(j, now)...).Scan(&sent)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if !sent && (r.Status == "resumed" || r.Status == "installed" || r.Status == "current") {
			return ErrMonitorConflict
		}
		binding, revision := j.Binding, j.Revision
		var previousBinding string
		var handoffUntil int64
		if r.Status == "resumed" {
			row, ended, err := usageMonitorSession(ctx, tx, j.WorkerID, j.SessionID)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
			// The restart ends the harness's session for a moment; a report
			// from just then does not contradict the verified result.
			if err != nil || ended.Valid && !awaitsReturn(j, ended, now) || !sameMaintenanceSession(j, row) ||
				row.MonitorBinding != j.Binding && row.MonitorBinding != r.Binding {
				r = ops.UsageMaintenanceResult{Status: "changed"}
			} else {
				binding, revision = r.Binding, NewID()
				if row.MonitorBinding == j.Binding && binding != j.Binding {
					previousBinding = j.Binding
					handoffUntil = now.Add(usageHandoffGrace).UnixMilli()
				}
			}
		}
		next := int64(0)
		if after := maintenanceRetry(r.Status); after > 0 {
			next = now.Add(after).UnixMilli()
		}
		status := r.Status
		if r.Status == "unsupported" && r.Detail != "" {
			status = r.Detail
		}
		if r.Status == "installed" && r.Detail == ops.UsageMaintenanceRestartManual {
			// Installed; the session updates at the owner's next start. An
			// older Worker names no reason.
			status = "installed_manual"
		}
		_, err = tx.ExecContext(ctx, `UPDATE usage_monitors SET update_status=?,update_reason=?,last_update_check=?,next_update=?,
			running_version=?,available_version=?,update_attempt='',update_until=0,update_sent=0,
			update_hold_until=CASE WHEN ?='uncertain' THEN CASE WHEN update_hold_until>1 THEN update_hold_until ELSE ? END
				WHEN ?=0 THEN update_hold_until WHEN ?='resumed' THEN 0 ELSE min(update_hold_until,1) END,
			handoff_previous_binding=?,handoff_until=?,
			status=CASE WHEN ?<>'' THEN 'handoff_pending' ELSE status END,
			conversation=CASE WHEN binding=? OR conversation_binding IN ('',?) THEN conversation ELSE '' END,
			conversation_binding=CASE WHEN binding=? THEN conversation_binding ELSE '' END,
			conversation_foreign=CASE WHEN binding=? THEN conversation_foreign ELSE 0 END,
			binding=?,revision=?,next_check=CASE WHEN ?='resumed' THEN ? ELSE next_check END,
			login_required=CASE WHEN ?='signed_out' THEN 1 ELSE login_required END,
			next_clear=CASE WHEN ?='wait_unused' AND keep_small=1 AND next_clear>? AND max(last_clear,clear_sent_at)<=? THEN ? ELSE next_clear END
			WHERE session_id=? AND revision=? AND update_attempt=?`,
			status, r.Reason, now.UnixMilli(), next, r.RunningVersion, r.AvailableVersion,
			r.Status, now.Add(usageRestartHold).UnixMilli(), sent, r.Status,
			previousBinding, handoffUntil, previousBinding,
			// The verified restart holds the conversation of the process
			// before it: the one remembered for either of them is its own.
			binding, binding, binding, binding, binding, revision,
			r.Status, now.Add(usageHandoffRetry).UnixMilli(), r.Status,
			// A conversation that was never used cannot be resumed after a
			// restart. The clear of a selection that keeps its context
			// small makes it one that can: it is due now, though never
			// sooner than an interval after the last one, confirmed or not.
			r.Reason, now.UnixMilli(), now.Add(-ops.UsageContextClearInterval).UnixMilli(), now.UnixMilli(), j.SessionID, j.Revision, j.AttemptID)
		return err
	})
}

// RecheckUsageMaintenance shortens an old installation refusal after a
// capable Worker reconnects and reports its sessions. It cannot grant an
// update, replay an uncertain effect or bypass the ordinary claim checks.
func (s *Store) RecheckUsageMaintenance(ctx context.Context, workerID, owner string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE usage_monitors AS m
 SET next_update=min(next_update,max(?3,last_update_check+300000))
 WHERE m.worker_id=?1 AND m.owner_id=?2 AND m.auto_update=1 AND m.next_check>0
 AND m.update_attempt='' AND m.handoff_previous_binding='' AND m.next_update>?3
 AND m.update_status IN ('unsupported','installer_layout','protected','launch_config','worker_update','offline')
 AND EXISTS(SELECT 1 FROM workers w WHERE w.id=?1 AND w.owner_id=?2 AND w.approval='approved')
 AND `+monitorOwnerEligible, workerID, owner, now.UnixMilli())
	return err
}
