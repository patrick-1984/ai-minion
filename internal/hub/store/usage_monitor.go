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
	usageMonitorInterval = 5 * time.Minute
	usageMonitorLease    = time.Minute
	usageMonitorCooldown = ops.UsageMeterMaxAge
)

type MonitorJob struct {
	ops.UsageMonitor
	OwnerID, AttemptID string
	// AccountVerified is set by the scheduler after the authenticated Worker
	// confirms the exact selected profile. A new claim never inherits it.
	AccountVerified bool
}

const monitorColumns = `m.worker_id,m.session_id,m.name,m.account_id,m.provider,m.harness,m.auth_mode,m.binding,
	m.revision,CASE WHEN NOT EXISTS(SELECT 1 FROM usage_sessions t
	 WHERE t.id=m.session_id AND t.worker_id=m.worker_id AND t.ended_at IS NULL)
	 THEN 'ended' ELSE m.status END,
	m.login_required,m.last_check,m.last_evidence,m.last_prompt,m.next_check,m.owner_id,m.attempt_id,
	m.auto_update,m.update_status,m.running_version,m.available_version,m.last_update_check,
	coalesce((SELECT json_extract(a.body,'$.native_label') FROM usage_accounts a
		WHERE a.worker_id=m.worker_id AND a.account_id=m.account_id
		AND json_extract(a.body,'$.provider')=m.provider AND json_extract(a.body,'$.auth_mode')='subscription'),'')`

const monitorOwnerEligible = `EXISTS(SELECT 1 FROM users u WHERE u.id=m.owner_id AND u.active=1
	AND u.must_change_password=0 AND EXISTS(SELECT 1 FROM user_roles r WHERE r.user_id=u.id))`

func scanMonitor(row interface{ Scan(...any) error }) (MonitorJob, error) {
	var m MonitorJob
	err := row.Scan(&m.WorkerID, &m.SessionID, &m.Name, &m.AccountID, &m.Provider, &m.Harness,
		&m.AuthMode, &m.Binding, &m.Revision, &m.Status, &m.LoginRequired, &m.LastCheck,
		&m.LastEvidence, &m.LastPrompt, &m.NextCheck, &m.OwnerID, &m.AttemptID,
		&m.AutoUpdate, &m.UpdateStatus, &m.RunningVersion, &m.AvailableVersion, &m.LastUpdateCheck, &m.NativeLabel)
	return m, err
}

// SetUsageMonitor records the owner's exact selection. Empty account or binding
// stays passive for that revision even if later reports become more specific.
func (s *Store) SetUsageMonitor(ctx context.Context, owner string, args ops.UsageMonitorSetArgs, now time.Time, audit ...func(Execer) error) error {
	if err := args.Validate(); err != nil {
		return err
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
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
		if !args.Enabled {
			if !exists {
				return ErrNotFound
			}
			if old.Revision != args.Revision {
				return ErrMonitorConflict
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
		if args.Revision != "" {
			if !exists || old.Revision != args.Revision {
				return ErrMonitorConflict
			}
			if err := resumeUsageMonitor(ctx, tx, old, row, now); err != nil {
				return err
			}
			return auditUsageMonitor(tx, audit)
		}
		if exists {
			if old.AccountID == args.AccountID && old.Binding == args.Binding &&
				old.Harness == row.Harness && old.Name == row.Name && old.AuthMode == row.AuthMode &&
				old.Provider == row.Provider && old.NextCheck != 0 {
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
			(session_id,owner_id,worker_id,name,account_id,provider,harness,auth_mode,binding,revision,status,next_check)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, args.SessionID, owner, args.WorkerID, row.Name,
			row.AccountID, row.Provider, row.Harness, row.AuthMode, row.MonitorBinding, NewID(), status, now.UnixMilli())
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
}

// Only the signed-in owner can select the displayed process again. The
// previous and current identities must match even if the process binding
// changed. Neither the old update permission nor a new prompt is implied.
// Keep usage_monitor_prompts intact, including holds for uncertain writes.
func resumeUsageMonitor(ctx context.Context, tx *sql.Tx, old MonitorJob, row ops.UsageSession, now time.Time) error {
	validProvider := row.Harness == "claude" && row.Provider == "Anthropic" ||
		row.Harness == "codex" && row.Provider == "OpenAI"
	if !validProvider || old.NextCheck != 0 || old.Status != "changed" && old.Status != "reselect" ||
		old.LoginRequired || old.AutoUpdate || old.Binding == "" || old.NativeLabel == "" ||
		row.Name != old.Name || row.Harness != old.Harness || row.Provider != old.Provider ||
		row.AuthMode != "subscription" || row.AuthMode != old.AuthMode || row.CustomEndpoint || row.Endpoint != "" ||
		row.AccountID == "" || row.AccountID != old.AccountID || row.MonitorBinding == "" {
		return ErrMonitorConflict
	}
	result, err := tx.ExecContext(ctx, `UPDATE usage_monitors SET
		binding=?,revision=?,status='pending',next_check=?,last_check=0,
		update_status='off',last_update_check=0,running_version='',available_version='',next_update=0
		WHERE owner_id=? AND worker_id=? AND session_id=? AND revision=?
		AND attempt_id='' AND update_attempt='' AND auto_update=0 AND next_check=0`,
		row.MonitorBinding, NewID(), now.UnixMilli(), old.OwnerID, old.WorkerID, old.SessionID, old.Revision)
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

func auditUsageMonitor(tx *sql.Tx, audit []func(Execer) error) error {
	for _, record := range audit {
		if err := record(tx); err != nil {
			return err
		}
	}
	return nil
}

func currentUsageMonitorSession(ctx context.Context, tx *sql.Tx, worker, session string) (ops.UsageSession, error) {
	var body string
	err := tx.QueryRowContext(ctx, `SELECT body FROM usage_sessions WHERE id=? AND worker_id=? AND ended_at IS NULL`,
		session, worker).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return ops.UsageSession{}, ErrNotFound
	}
	var row ops.UsageSession
	if err != nil {
		return row, err
	}
	err = json.Unmarshal([]byte(body), &row)
	return row, err
}

// UsageMonitors returns only the named owner's settings. The caller must pass
// an owner only after authenticating the owner's own principal.
func (s *Store) UsageMonitors(ctx context.Context, owner, workerID string) ([]ops.UsageMonitor, error) {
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
	return result, rows.Err()
}

// usageMonitorState checks identity, not freshness. A temporarily blank account
// on the same attested pane still permits a positive sign-out check, but can
// never authorize a prompt or silently fill in a formerly blank designation.
func usageMonitorState(ctx context.Context, tx *sql.Tx, job MonitorJob) (ops.UsageSession, string, error) {
	var eligible bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_monitors m JOIN workers w ON w.id=m.worker_id
		WHERE m.session_id=? AND w.owner_id=m.owner_id AND w.approval='approved' AND `+monitorOwnerEligible+`)`,
		job.SessionID).Scan(&eligible)
	if err != nil || !eligible {
		return ops.UsageSession{}, "forbidden", err
	}
	row, err := currentUsageMonitorSession(ctx, tx, job.WorkerID, job.SessionID)
	if errors.Is(err, ErrNotFound) {
		return row, "ended", nil
	}
	if err != nil {
		return row, "", err
	}
	if row.Name != job.Name || row.Harness != "" && row.Harness != job.Harness ||
		row.Provider != "" && job.Provider != "" && row.Provider != job.Provider ||
		row.AccountID != "" && row.AccountID != job.AccountID ||
		row.MonitorBinding != "" && row.MonitorBinding != job.Binding {
		return row, "reselect", nil
	}
	// A foreground process lookup can miss a still-running harness.
	// Keep the binding and both selections, but authorize no work from
	// that snapshot. Any positive contradiction above still retires it.
	if row.Harness == "" {
		return row, "unavailable", nil
	}
	if job.Binding != "" && row.MonitorBinding == "" {
		return row, "worker_update", nil
	}
	return row, "", nil
}

// ClaimUsageMonitor serializes competing schedulers without holding a write
// transaction over a Worker round trip.
func (s *Store) ClaimUsageMonitor(ctx context.Context, now time.Time) (job MonitorJob, err error) {
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		var e error
		job, e = scanMonitor(tx.QueryRowContext(ctx, `SELECT `+monitorColumns+` FROM usage_monitors m
			WHERE m.next_check>0 AND m.next_check<=? AND m.attempt_until<=? AND m.update_attempt=''
			ORDER BY m.next_check,m.session_id LIMIT 1`, now.UnixMilli(), now.UnixMilli()))
		if errors.Is(e, sql.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		_, status, e := usageMonitorState(ctx, tx, job)
		if e != nil {
			return e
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
	// Only a positive check for the same selected account may clear sign-out.
	login := -1
	switch status {
	case "signed_out":
		login = 1
	case "changed", "reselect", "ended", "forbidden":
	default:
		if job.AccountVerified && job.AccountID != "" {
			login = 0
		}
	}
	next := now.Add(usageMonitorInterval).UnixMilli()
	switch status {
	case "ended", "reselect", "forbidden", "changed":
		next = 0
	}
	_, err := tx.ExecContext(ctx, `UPDATE usage_monitors SET status=?,
		login_required=CASE WHEN ?>=0 THEN ? ELSE login_required END,
		last_evidence=max(last_evidence,?),next_check=?,attempt_id='',attempt_until=0
		WHERE session_id=? AND revision=?`, status, login, login, ownEvidence, next, job.SessionID, job.Revision)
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
	_, err := db.ExecContext(ctx, `UPDATE usage_monitors SET
		status=CASE WHEN next_check>0 THEN 'paused' ELSE status END,
		next_check=0,attempt_id='',attempt_until=0`)
	return err
}
