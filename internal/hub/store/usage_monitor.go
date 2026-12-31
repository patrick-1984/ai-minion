package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

var ErrMonitorConflict = errors.New("the subscription monitor or its session changed")

const (
	usageMonitorInterval  = 5 * time.Minute
	usageMonitorLease     = time.Minute
	usageMonitorCooldown  = ops.UsageMeterMaxAge
	usageHandoffGrace     = usageMonitorInterval
	usageHandoffRetry     = time.Minute
	monitorHandoffPending = "handoff_pending"
)

type MonitorJob struct {
	ops.UsageMonitor
	OwnerID, AttemptID string
	// Seat and Conversation are where the selected process ran and which
	// conversation it held when it was last seen (rememberMonitor).
	Seat, Conversation string
	// Followed is set by the claim that moved the selection to the process
	// that took the place of the selected one.
	Followed bool
	// AccountVerified is set by the scheduler after the authenticated Worker
	// confirms the exact selected profile. A new claim never inherits it.
	AccountVerified bool
}

var monitorColumns = `m.worker_id,m.session_id,m.name,m.account_id,m.provider,m.harness,m.auth_mode,m.binding,
	m.revision,coalesce((SELECT CASE
	 WHEN t.ended_at IS NULL THEN m.status
	 WHEN m.next_check>0 AND (m.seat<>'' OR json_extract(t.body,'$.started_at') IS NOT NULL
	 AND json_extract(t.body,'$.stopped_at') IS NULL) THEN 'unavailable'
	 ELSE 'ended' END FROM usage_sessions t WHERE t.id=m.session_id AND t.worker_id=m.worker_id),'ended'),
	m.login_required,m.last_check,m.last_evidence,m.last_prompt,m.next_check,m.owner_id,m.attempt_id,
	m.private_prompt,m.auto_update,m.update_status,CASE WHEN m.update_status IN ('installed_manual','installed') THEN m.update_reason ELSE '' END,m.running_version,m.available_version,m.last_update_check,m.next_update,
	m.keep_small,m.clear_status,m.last_clear,m.last_clear_check,m.next_clear,
	coalesce((SELECT json_extract(a.body,'$.native_label') FROM usage_accounts a
		WHERE a.worker_id=m.worker_id AND a.account_id=m.account_id
		AND json_extract(a.body,'$.provider')=m.provider AND json_extract(a.body,'$.auth_mode')='subscription'),''),
	CASE WHEN EXISTS(SELECT 1 FROM usage_accounts a JOIN workers own ON own.id=a.worker_id
		WHERE a.account_id=m.account_id AND own.owner_id=m.owner_id AND own.approval='approved')
	 THEN ` + usageAccountName("m.account_id", "m.owner_id") + ` ELSE '' END,
	` + monitorAnswer("answered_at") + `,` + monitorAnswer("last_success") + `,
	m.seat,m.conversation`

// monitorAnswer reads a time of the last answer about the account of a monitor,
// when a Worker of the same owner got that answer.
func monitorAnswer(column string) string {
	return `coalesce((SELECT c.` + column + ` FROM usage_collectors c JOIN workers reader ON reader.id=c.answered_by
		WHERE c.account_id=m.account_id AND reader.owner_id=m.owner_id AND reader.approval='approved'),0)`
}

const monitorOwnerEligible = `EXISTS(SELECT 1 FROM users u WHERE u.id=m.owner_id AND u.active=1
	AND u.must_change_password=0 AND EXISTS(SELECT 1 FROM user_roles r WHERE r.user_id=u.id))`

func scanMonitor(row interface{ Scan(...any) error }) (MonitorJob, error) {
	var m MonitorJob
	err := row.Scan(&m.WorkerID, &m.SessionID, &m.Name, &m.AccountID, &m.Provider, &m.Harness,
		&m.AuthMode, &m.Binding, &m.Revision, &m.Status, &m.LoginRequired, &m.LastCheck,
		&m.LastEvidence, &m.LastPrompt, &m.NextCheck, &m.OwnerID, &m.AttemptID,
		&m.PrivatePrompt, &m.AutoUpdate, &m.UpdateStatus, &m.UpdateReason, &m.RunningVersion, &m.AvailableVersion, &m.LastUpdateCheck, &m.NextUpdate,
		&m.KeepSmall, &m.ClearStatus, &m.LastClear, &m.LastClearCheck, &m.NextClear, &m.NativeLabel, &m.AccountAlias, &m.LimitsChecked, &m.LimitsMeasured,
		&m.Seat, &m.Conversation)
	return m, err
}

// SetUsageMonitor records the owner's exact selection. Empty account or binding
// stays passive for that revision even if later reports become more specific.
func (s *Store) SetUsageMonitor(ctx context.Context, owner string, args ops.UsageMonitorSetArgs, now time.Time, audit ...func(Execer) error) error {
	_, err := s.SetUsageMonitorReport(ctx, owner, args, now, audit...)
	return err
}

// SetUsageMonitorReport is [Store.SetUsageMonitor] that also reports whether
// switching clearing off or stopping the selection left a clear that was
// already sent to the Worker without an outcome. Such a clear cannot be
// recalled, so the caller must not present the withdrawal as complete.
func (s *Store) SetUsageMonitorReport(ctx context.Context, owner string, args ops.UsageMonitorSetArgs, now time.Time, audit ...func(Execer) error) (clearUnresolved bool, err error) {
	if err := args.Validate(); err != nil {
		return false, err
	}
	if args.SavedAction != "" {
		return false, ErrMonitorConflict
	}
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		clearUnresolved = false
		var allowed bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM workers w JOIN users u ON u.id=w.owner_id
			WHERE w.id=? AND w.owner_id=? AND w.approval='approved' AND u.active=1 AND u.must_change_password=0
			AND EXISTS(SELECT 1 FROM user_roles r WHERE r.user_id=u.id))`, args.WorkerID, owner).Scan(&allowed)
		if err != nil {
			return err
		}
		if !allowed {
			return ErrNotFound
		}
		old, err := scanMonitor(tx.QueryRowContext(ctx, `SELECT `+monitorColumns+` FROM usage_monitors m
			WHERE m.session_id=? AND m.worker_id=? AND m.owner_id=?`, args.SessionID, args.WorkerID, owner))
		exists := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if args.AutoUpdate != nil {
			if !exists {
				return ErrNotFound
			}
			if err := setMonitorMaintenance(ctx, tx, old, args, now); err != nil {
				return err
			}
			return auditUsageMonitor(tx, audit)
		}
		if args.KeepSmall != nil {
			if !exists {
				return ErrNotFound
			}
			if err := setMonitorKeepSmall(ctx, tx, old, args, now); err != nil {
				return err
			}
			if !*args.KeepSmall {
				if clearUnresolved, err = contextClearDispatched(ctx, tx, old.SessionID, now); err != nil {
					return err
				}
			}
			return auditUsageMonitor(tx, audit)
		}
		if !args.Enabled {
			if !exists {
				return ErrNotFound
			}
			if old.Revision != args.Revision {
				return ErrMonitorConflict
			}
			if clearUnresolved, err = contextClearDispatched(ctx, tx, old.SessionID, now); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM usage_monitors WHERE session_id=?`, old.SessionID); err != nil {
				return err
			}
			return auditUsageMonitor(tx, audit)
		}

		row, err := currentUsageMonitorSession(ctx, tx, args.WorkerID, args.SessionID)
		if err != nil {
			return err
		}
		if row.Harness != "claude" && row.Harness != "codex" {
			return ErrMonitorConflict
		}
		if row.AccountID != args.AccountID || row.MonitorBinding != args.Binding {
			return ErrMonitorConflict
		}
		if args.PrivatePrompt && (row.Harness != "claude" || row.Provider != "Anthropic" || row.AuthMode != "subscription" ||
			row.CustomEndpoint || row.Endpoint != "" || row.MonitorBinding == "" || row.AccountID == "") {
			return ErrMonitorConflict
		}
		if args.PrivatePrompt || exists && args.Revision != "" && old.AccountID == "" {
			if err := verifyNativeMonitorAccount(ctx, tx, args.WorkerID, row, now); err != nil {
				return err
			}
		}
		if args.Revision != "" {
			if !exists || old.Revision != args.Revision {
				return ErrMonitorConflict
			}
			if err := resumeUsageMonitor(ctx, tx, old, row, args.PrivatePrompt, now); err != nil {
				return err
			}
			return auditUsageMonitor(tx, audit)
		}
		if exists {
			if old.AccountID == args.AccountID && old.Binding == args.Binding &&
				old.Harness == row.Harness && old.Name == row.Name && old.AuthMode == row.AuthMode &&
				old.Provider == row.Provider && old.NextCheck != 0 && (!args.PrivatePrompt || old.PrivatePrompt) {
				return nil
			}
			return ErrMonitorConflict
		}
		status := "pending"
		switch {
		case row.AuthMode == "api" || row.CustomEndpoint:
			status = "unsupported"
		case row.MonitorBinding == "":
			status = "worker_update"
		case row.AccountID == "" || row.AuthMode != "subscription":
			status = "reselect"
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO usage_monitors
			(session_id,owner_id,worker_id,name,account_id,provider,harness,auth_mode,binding,revision,status,next_check,private_prompt,next_clear,seat,conversation)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, args.SessionID, owner, args.WorkerID, row.Name,
			row.AccountID, row.Provider, row.Harness, row.AuthMode, row.MonitorBinding, NewID(), status, now.UnixMilli(), args.PrivatePrompt,
			contextClearFirstDue(row.Harness, row.Provider, now), row.MonitorSeat, row.MonitorConversation)
		if err != nil {
			return err
		}
		// The owner can deliberately remove and reselect that monitor. Another
		// visible session or owner cannot clear its hold while it remains marked.
		// Keep the cooldown even when lifting an uncertainty hold.
		_, err = tx.ExecContext(ctx, `UPDATE usage_monitor_prompts SET held=0 WHERE account_id=? AND owner_id=? AND session_id=?`,
			row.AccountID, owner, args.SessionID)
		if err != nil {
			return err
		}
		return auditUsageMonitor(tx, audit)
	})
	return clearUnresolved && err == nil, err
}

// A revisioned owner action confirms the exact account and binding from the
// live row. A previously identified subscription cannot change. A passive
// anonymous designation can acquire its first explicitly selected account
// only after native verification. Keep every cooldown and uncertain prompt.
func resumeUsageMonitor(ctx context.Context, tx *sql.Tx, old MonitorJob, row ops.UsageSession, privatePrompt bool, now time.Time) error {
	if old.NextCheck > 0 {
		// The selection is still active. The owner can extend only the fixed
		// prompt through the private route, without replacing the process or
		// touching a separate maintenance choice, receipt or cooldown.
		if !privatePrompt || old.PrivatePrompt || old.LoginRequired || old.Status != "not_shared" ||
			old.Name != row.Name || old.Harness != row.Harness || old.Provider != row.Provider ||
			old.AuthMode != row.AuthMode || old.AccountID != row.AccountID || old.Binding != row.MonitorBinding {
			return ErrMonitorConflict
		}
		return confirmMonitorUpdate(tx.ExecContext(ctx, `UPDATE usage_monitors SET
			private_prompt=1,revision=?,status='pending',next_check=?
			WHERE owner_id=? AND worker_id=? AND session_id=? AND revision=?
			AND status='not_shared' AND private_prompt=0 AND login_required=0 AND next_check>0
			AND attempt_id='' AND update_attempt='' AND update_sent=0`,
			NewID(), now.UnixMilli(), old.OwnerID, old.WorkerID, old.SessionID, old.Revision))
	}
	validProvider := row.Harness == "claude" && row.Provider == "Anthropic" ||
		row.Harness == "codex" && row.Provider == "OpenAI"
	// Older Hubs persisted "ended" after a single absence. An exact process
	// binding on the reopened incarnation distinguishes a surviving selection
	// from a new process with the same account and session name.
	survived := old.Status == "ended" && row.StartedAt != nil && old.AccountID != "" && old.Binding != "" && row.MonitorBinding == old.Binding
	if !validProvider || old.Status != "changed" && old.Status != "reselect" && !survived ||
		old.LoginRequired || old.AutoUpdate || row.Name != old.Name || row.Harness != old.Harness ||
		row.AuthMode != "subscription" || row.CustomEndpoint || row.Endpoint != "" || row.AccountID == "" || row.MonitorBinding == "" {
		return ErrMonitorConflict
	}
	if old.AccountID == "" {
		if old.Provider != "" && row.Provider != old.Provider || old.Binding != "" && row.MonitorBinding != old.Binding ||
			old.AuthMode != "unknown" && old.AuthMode != "" && old.AuthMode != "subscription" {
			return ErrMonitorConflict
		}
	} else if old.NativeLabel == "" || row.AccountID != old.AccountID || row.Provider != old.Provider || row.AuthMode != old.AuthMode {
		return ErrMonitorConflict
	}
	return confirmMonitorUpdate(tx.ExecContext(ctx, `UPDATE usage_monitors SET
		binding=?,account_id=?,provider=?,auth_mode=?,private_prompt=?,revision=?,status='pending',next_check=?,last_check=0,
		update_status='off',update_reason='',last_update_check=0,running_version='',available_version='',next_update=0,update_hold_until=0,
		next_clear=CASE WHEN keep_small=1 THEN ? ELSE 0 END,seat=?,conversation=?,conversation_binding='',conversation_foreign=0
		WHERE owner_id=? AND worker_id=? AND session_id=? AND revision=?
		AND attempt_id='' AND update_attempt='' AND clear_attempt='' AND auto_update=0 AND next_check=0`,
		row.MonitorBinding, row.AccountID, row.Provider, row.AuthMode, privatePrompt, NewID(), now.UnixMilli(),
		contextClearFirstDue(row.Harness, row.Provider, now), row.MonitorSeat, row.MonitorConversation,
		old.OwnerID, old.WorkerID, old.SessionID, old.Revision))
}

func confirmMonitorUpdate(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrMonitorConflict
	}
	return nil
}

// A previous anonymous selection has no native identity of its own. Both its
// first explicit account choice and new private prompt authority need native
// account evidence on this Worker and a recent complete inventory of sessions.
func verifyNativeMonitorAccount(ctx context.Context, tx *sql.Tx, worker string, row ops.UsageSession, now time.Time) error {
	var verified bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_accounts a JOIN usage_workers w ON w.worker_id=a.worker_id
		WHERE a.worker_id=? AND a.account_id=? AND json_extract(a.body,'$.provider')=?
		AND json_extract(a.body,'$.auth_mode')='subscription' AND coalesce(json_extract(a.body,'$.native_label'),'')<>''
		AND w.complete_at>=?)`, worker, row.AccountID, row.Provider, now.Add(-2*usageMonitorInterval).UnixMilli()).Scan(&verified)
	if err != nil {
		return err
	}
	if !verified {
		return ErrMonitorConflict
	}
	return nil
}

func auditUsageMonitor(tx *sql.Tx, audit []func(Execer) error) error {
	for _, record := range audit {
		if err := record(tx); err != nil {
			return err
		}
	}
	return nil
}

func currentUsageMonitorSession(ctx context.Context, tx *sql.Tx, worker, session string) (ops.UsageSession, error) {
	row, ended, err := usageMonitorSession(ctx, tx, worker, session)
	if err == nil && ended.Valid {
		return ops.UsageSession{}, ErrNotFound
	}
	return row, err
}

func usageMonitorSession(ctx context.Context, tx *sql.Tx, worker, session string) (ops.UsageSession, sql.NullInt64, error) {
	var body string
	var ended sql.NullInt64
	var row ops.UsageSession
	var seat, conversation string
	err := tx.QueryRowContext(ctx, `SELECT body,ended_at,monitor_seat,monitor_conversation FROM usage_sessions WHERE id=? AND worker_id=?`,
		session, worker).Scan(&body, &ended, &seat, &conversation)
	if errors.Is(err, sql.ErrNoRows) {
		return row, ended, ErrNotFound
	}
	if err != nil {
		return row, ended, err
	}
	err = json.Unmarshal([]byte(body), &row)
	row.MonitorSeat, row.MonitorConversation = seat, conversation
	return row, ended, err
}

// UsageMonitors returns only the named owner's settings. The caller must pass
// an owner only after authenticating the owner's own principal. visible are the
// Workers that person may see: an account reported only by somebody else's
// Worker shows its name there as in every other list.
func (s *Store) UsageMonitors(ctx context.Context, owner, workerID string, visible ...ops.WorkerInfo) ([]ops.UsageMonitor, error) {
	if owner == "" {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+monitorColumns+` FROM usage_monitors m
		JOIN workers w ON w.id=m.worker_id AND w.owner_id=m.owner_id
		WHERE m.owner_id=? AND (?='' OR m.worker_id=?) AND `+monitorOwnerEligible+
		` ORDER BY m.worker_id,m.name,m.session_id`, owner, workerID, workerID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var result []ops.UsageMonitor
	for rows.Next() {
		job, err := scanMonitor(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, job.UsageMonitor)
	}
	if err := rows.Err(); err != nil || len(visible) == 0 {
		return result, err
	}
	_ = rows.Close()
	seen, err := usageVisibleJSON(visible)
	if err != nil {
		return nil, err
	}
	for i := range result {
		m := &result[i]
		if m.AccountAlias != "" || m.AccountID == "" {
			continue
		}
		if err := s.db.QueryRowContext(ctx, usageVisible+`SELECT coalesce(max(`+usageAccountName("a.account_id", "?")+`),'')
			FROM authorized known JOIN usage_accounts a ON a.worker_id=known.id WHERE a.account_id=?
			AND json_extract(a.body,'$.provider')=? AND json_extract(a.body,'$.auth_mode')='subscription'`,
			seen, "", "", owner, m.AccountID, m.Provider).Scan(&m.AccountAlias); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// usageMonitorState checks identity, not freshness. A temporarily blank account
// on the same attested pane still permits a positive sign-out check, but can
// never authorize a prompt or silently fill in a formerly blank designation.
// It refreshes what the job knows of the process: a report may have recorded
// it since the claim.
func usageMonitorState(ctx context.Context, tx *sql.Tx, job *MonitorJob, now time.Time) (ops.UsageSession, string, error) {
	var previousBinding string
	var handoffUntil int64
	err := tx.QueryRowContext(ctx, `SELECT m.handoff_previous_binding,m.handoff_until,m.seat,m.conversation
		FROM usage_monitors m JOIN workers w ON w.id=m.worker_id
		WHERE m.session_id=? AND m.worker_id=? AND m.owner_id=? AND m.revision=?
		AND w.owner_id=m.owner_id AND w.approval='approved' AND `+monitorOwnerEligible,
		job.SessionID, job.WorkerID, job.OwnerID, job.Revision).Scan(&previousBinding, &handoffUntil, &job.Seat, &job.Conversation)
	if errors.Is(err, sql.ErrNoRows) {
		return ops.UsageSession{}, "forbidden", nil
	}
	if err != nil {
		return ops.UsageSession{}, "forbidden", err
	}
	row, ended, err := usageMonitorSession(ctx, tx, job.WorkerID, job.SessionID)
	if errors.Is(err, ErrNotFound) {
		return row, "ended", nil
	}
	if err != nil {
		return row, "", err
	}
	waits := awaitsReturn(*job, ended, now)
	if previousBinding != "" {
		if row.StoppedAt != nil || ended.Valid && row.StartedAt == nil {
			if waits {
				// The restart itself ended the harness's session.
				return row, "unavailable", nil
			}
			return row, "ended", nil
		}
		late := now.UnixMilli() >= handoffUntil
		if late && !ended.Valid && job.Seat != "" && row.MonitorSeat == job.Seat && row.MonitorBinding == job.Binding {
			// The verified successor itself, only reported late. One that is
			// gone again waits like any other session that ended: the
			// hand-over has no time left to wait for it.
			late = false
		}
		if late || !sameMaintenanceSession(*job, row) {
			if ended.Valid && !waits {
				return row, "reselect", nil
			}
			return row, replacedMonitor(*job, row), nil
		}
		if row.MonitorBinding == previousBinding || ended.Valid && row.MonitorBinding == job.Binding {
			return row, monitorHandoffPending, nil
		}
		if row.MonitorBinding != job.Binding {
			return row, replacedMonitor(*job, row), nil
		}
		// Once the exact successor is observed, a later report of the old
		// binding is an ordinary identity contradiction.
		err = confirmMonitorUpdate(tx.ExecContext(ctx, `UPDATE usage_monitors
			SET handoff_previous_binding='',handoff_until=0
			WHERE session_id=? AND revision=? AND handoff_previous_binding=? AND next_check>0`,
			job.SessionID, job.Revision, previousBinding))
		return row, "", err
	}
	if ended.Valid {
		if waits {
			return row, "unavailable", nil
		}
		if row.StartedAt == nil || row.StoppedAt != nil {
			return row, "ended", nil
		}
		// A complete scan can briefly omit a live session. Authorize nothing
		// until the same incarnation returns. After two check intervals, revoke
		// the selection, leaving explicit same-account re-selection possible.
		if now.Before(time.UnixMilli(ended.Int64).Add(2 * usageMonitorInterval)) {
			return row, "unavailable", nil
		}
		return row, "reselect", nil
	}
	if row.Name != job.Name || row.Harness != "" && row.Harness != job.Harness ||
		row.Provider != "" && job.Provider != "" && row.Provider != job.Provider ||
		row.AccountID != "" && row.AccountID != job.AccountID {
		return row, "reselect", nil
	}
	if row.MonitorBinding != "" && row.MonitorBinding != job.Binding {
		// Another process. While a restart sent for this selection is not
		// confirmed, that is most likely its result: keep the selection,
		// authorize nothing from this snapshot and let the follow-up of
		// the restart decide (restartHeld). Otherwise it is followed in
		// the same seat (followMonitor) or retired.
		held, err := restartHeld(ctx, tx, *job, row, now)
		if err != nil {
			return row, "", err
		}
		if held {
			return row, "unavailable", nil
		}
		return row, replacedMonitor(*job, row), nil
	}
	// A foreground process lookup can miss a still-running harness.
	// Keep the binding and both selections, but authorize no work from
	// that snapshot. Any positive contradiction above still retires it.
	if row.Harness == "" || job.Binding != "" && row.MonitorBinding == "" {
		return row, "unavailable", nil
	}
	return row, "", nil
}

// ClaimUsageMonitor serializes competing schedulers without holding a write
// transaction over a Worker round trip.
func (s *Store) ClaimUsageMonitor(ctx context.Context, now time.Time) (job MonitorJob, err error) {
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		var e error
		job, e = scanMonitor(tx.QueryRowContext(ctx, `SELECT `+monitorColumns+` FROM usage_monitors m
			WHERE m.next_check>0 AND m.next_check<=? AND m.attempt_until<=? AND m.update_attempt='' AND m.clear_attempt=''
			ORDER BY m.next_check,m.session_id LIMIT 1`, now.UnixMilli(), now.UnixMilli()))
		if errors.Is(e, sql.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		_, status, e := usageMonitorState(ctx, tx, &job, now)
		if e != nil {
			return e
		}
		if status == "unavailable" {
			var followed bool
			if job, followed, e = followMonitor(ctx, tx, job, now); e != nil {
				return e
			}
			if followed {
				status = ""
			}
		}
		if status != "" {
			e = setMonitorDisposition(ctx, tx, job, status, now, 0)
			if e == nil {
				job.AttemptID = ""
				job.Status = status
			}
			return e
		}
		job.AttemptID = NewID()
		job.LastCheck, job.NextCheck = now.UnixMilli(), now.Add(usageMonitorInterval).UnixMilli()
		job.Status = "checking"
		_, e = tx.ExecContext(ctx, `UPDATE usage_monitors
			SET attempt_id=?,attempt_until=?,last_check=?,next_check=?,status='checking'
			WHERE session_id=?`, job.AttemptID, now.Add(usageMonitorLease).UnixMilli(), job.LastCheck, job.NextCheck, job.SessionID)
		return e
	})
	return job, err
}

func currentMonitorAttempt(ctx context.Context, tx *sql.Tx, job MonitorJob, now time.Time) (bool, error) {
	var current bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_monitors WHERE session_id=? AND
		worker_id=? AND owner_id=? AND revision=? AND attempt_id=? AND attempt_id<>'' AND attempt_until>?)`,
		job.SessionID, job.WorkerID, job.OwnerID, job.Revision, job.AttemptID, now.UnixMilli()).Scan(&current)
	return current, err
}

func setMonitorDisposition(ctx context.Context, tx *sql.Tx, job MonitorJob, status string, now time.Time, ownEvidence int64) error {
	if status == "changed" && job.Seat != "" {
		// The Worker saw another process than the one the Hub knows. The
		// next report shows which: it is followed in the same seat, or the
		// selection ends (usageMonitorState).
		status = "unavailable"
	}
	// Only a positive check for the same selected account may clear sign-out.
	login := -1
	switch status {
	case "signed_out":
		login = 1
	case "changed", "reselect", "ended", "forbidden", monitorHandoffPending:
	default:
		if job.AccountVerified && job.AccountID != "" {
			login = 0
		}
	}
	next := now.Add(usageMonitorInterval).UnixMilli()
	switch status {
	case "ended", "reselect", "forbidden", "changed":
		next = 0
	case monitorHandoffPending:
		next = now.Add(usageHandoffRetry).UnixMilli()
	}
	_, err := tx.ExecContext(ctx, `UPDATE usage_monitors SET status=?,
		login_required=CASE WHEN ?>=0 THEN ? ELSE login_required END,
		last_evidence=max(last_evidence,?),
		next_check=CASE WHEN ?='handoff_pending' THEN min(?,handoff_until) ELSE ? END,
		attempt_id='',attempt_until=0
		WHERE session_id=? AND revision=?`, status, login, login, ownEvidence, status, next, next, job.SessionID, job.Revision)
	return err
}

// suspendRestoredUsageMonitors runs against the staged restore database. A
// backup cannot prove that a later authorization or send still applies. Keep
// the owner's rows for inspection and explicit removal, but schedule nothing.
// The table may be absent in an archive pending legacy access conversion.
func suspendRestoredUsageMonitors(ctx context.Context, db *sql.DB) error {
	var exists bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='usage_monitors')`).Scan(&exists); err != nil || !exists {
		return err
	}
	if _, err := db.ExecContext(ctx, `UPDATE usage_monitors SET
		status=CASE WHEN next_check>0 THEN 'paused' ELSE status END,
		next_check=0,attempt_id='',attempt_until=0`); err != nil {
		return err
	}
	// Nor can it bring a retired selection back by itself: what a
	// retirement left of a pending update is removed, and the hold of an
	// unconfirmed restart is used up (recoverRetiredRestarts). An archive
	// of an earlier release may lack these columns.
	for _, set := range []struct{ column, statement string }{
		{"last_update_check", `UPDATE usage_monitors SET last_update_check=0,running_version='',available_version='',next_update=0`},
		{"update_hold_until", `UPDATE usage_monitors SET update_hold_until=1`},
	} {
		var present bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('usage_monitors') WHERE name=?)`, set.column).Scan(&present); err != nil {
			return err
		}
		if !present {
			continue
		}
		if _, err := db.ExecContext(ctx, set.statement); err != nil {
			return err
		}
	}
	return nil
}
