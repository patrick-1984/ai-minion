package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

type monitorEvidence struct {
	// measured is the last usable reading of a source that may establish a
	// baseline, dated the last one with a proven time of measurement.
	measured, dated, own, recentActivity int64
	fresh, exhausted, clockSkew          bool
}

// releases reports whether something was measured after a message that may
// have been sent. Nothing else proves that another one is not a repetition.
func (e monitorEvidence) releases(p monitorPrompt) bool { return e.dated > p.reserved }

// A display source preference is not a request for paid input. Preserve
// only the timing and the use of usable readings, before a preferred source
// can hide them or a windowless redraw can inherit old limits. The row shares
// the account's retention and disappears on Worker reassignment.
func saveMonitorReading(ctx context.Context, tx *sql.Tx, workerID string, a ops.UsageAccount, boundSource bool) error {
	native := a.Provider == "Anthropic" && a.ClaudeQuotaSource() ||
		a.Provider == "OpenAI" && a.Source == "codex-app-server"
	if !native || a.AuthMode != "subscription" || a.CustomEndpoint || a.EndpointOrigin != "" {
		return nil
	}
	provider := a.Provider == "OpenAI" || a.Source == "claude-usage"
	var valid, dated int64
	var windows []ops.UsageWindow
	for _, w := range a.Windows {
		if !usableMonitorWindow(w) {
			continue
		}
		until := int64(math.MaxInt64)
		if w.ResetsAt != nil {
			until = *w.ResetsAt
		}
		if until <= a.ObservedAt {
			continue
		}
		valid = max(valid, until)
		use := monitorWindowUse(w)
		// The provider's own answer is dated by its measurement, a limit a
		// session shows only when the Worker saw it arrive. Any other value
		// can be a redraw of an old one: it may suppress a message and
		// never allows another one after a message that may have been sent.
		known := provider || boundSource && w.Basis == ops.UsageBasisSession && w.MeasuredAt > 0 && w.MeasuredAt <= a.ObservedAt
		if known {
			w.MeasuredAt = w.MeasurementTime(a.ObservedAt)
			dated = max(dated, w.MeasuredAt)
		} else {
			w.MeasuredAt = a.ObservedAt
		}
		// By time alone: the account view prefers the provider's answer to
		// a later one of a session for a while, which would hide that the
		// allowance is used up. That counts like a measurement of now also
		// without a date. Any other value without one refills nothing.
		if w.Basis = ""; known || use >= 100 {
			w.Basis = ops.UsageBasisAccount
		}
		w.UsedPercent = &use
		w.Used, w.Limit, w.Remaining = nil, nil, nil
		windows = append(windows, w)
	}
	if valid == 0 {
		return nil
	}
	// An allowance missing from this reading keeps what an earlier one said
	// about it: only its reset or a later reading of the same allowance
	// refills it.
	var seen int64
	var stored string
	err := tx.QueryRowContext(ctx, `SELECT observed_at,windows FROM usage_monitor_readings WHERE account_id=? AND worker_id=?`,
		a.ID, workerID).Scan(&seen, &stored)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		var previous []ops.UsageWindow
		if err := json.Unmarshal([]byte(stored), &previous); err != nil {
			return err
		}
		windows = ops.MergeUsageWindows(time.UnixMilli(max(seen, a.ObservedAt)), windows, previous)
	}
	body, err := json.Marshal(windows)
	if err != nil {
		return err
	}
	// A legacy status line may suppress work. It may never establish a
	// fallback baseline or re-arm a potentially delivered prompt. The
	// provider's own answer can: it is dated by its measurement.
	var measured int64
	if boundSource || provider {
		measured = a.ObservedAt
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_monitor_readings
		(worker_id,account_id,provider,observed_at,valid_until,measured_at,dated_at,windows) VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(account_id,worker_id) DO UPDATE SET provider=excluded.provider,
		observed_at=max(excluded.observed_at,usage_monitor_readings.observed_at),
		valid_until=CASE WHEN excluded.observed_at>=usage_monitor_readings.observed_at THEN excluded.valid_until ELSE usage_monitor_readings.valid_until END,
		measured_at=max(excluded.measured_at,usage_monitor_readings.measured_at),
		dated_at=max(excluded.dated_at,usage_monitor_readings.dated_at),windows=excluded.windows
		WHERE excluded.observed_at>usage_monitor_readings.observed_at OR excluded.measured_at>usage_monitor_readings.measured_at
		OR excluded.dated_at>usage_monitor_readings.dated_at OR excluded.windows<>usage_monitor_readings.windows`,
		workerID, a.ID, a.Provider, a.ObservedAt, valid, measured, dated, string(body))
	return err
}

// monitorWindowUse is the used percentage of a usable window. A window that
// says in any of its values that nothing is left is used up.
func monitorWindowUse(w ops.UsageWindow) float64 {
	limited := w.Limit != nil && *w.Limit > 0
	switch {
	case w.UsedPercent != nil && *w.UsedPercent >= 100, w.Remaining != nil && *w.Remaining <= 0,
		limited && w.Used != nil && *w.Used >= *w.Limit:
		return 100
	case w.UsedPercent != nil:
		return *w.UsedPercent
	case w.Used != nil:
		return *w.Used / *w.Limit * 100
	default:
		return 100 - *w.Remaining / *w.Limit * 100
	}
}

// A reading on another owner's Worker can suppress work for the same
// account. Its timestamps must never be shown in this owner's monitor.
func readUsageMonitorEvidence(ctx context.Context, db usageQuerier, job MonitorJob, now time.Time) (monitorEvidence, error) {
	var out monitorEvidence
	at, cutoff := now.UnixMilli(), now.Add(-ops.UsageMeterMaxAge).UnixMilli()
	latestReport := now.Add(2 * time.Minute).UnixMilli()
	rows, err := db.QueryContext(ctx, `SELECT a.observed_at,a.valid_until,a.measured_at,a.dated_at,a.windows,w.owner_id,w.id
		FROM usage_monitor_readings a JOIN workers w ON w.id=a.worker_id AND w.approval='approved'
		JOIN users u ON u.id=w.owner_id AND u.active=1
		WHERE a.account_id=? AND a.observed_at<=? AND a.provider=?
		AND EXISTS(SELECT 1 FROM user_roles r WHERE r.user_id=u.id)`, job.AccountID, latestReport, job.Provider)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	var latest int64
	var readings [][]ops.UsageWindow
	for rows.Next() {
		var owner, workerID, body string
		var observed, valid, measured, dated int64
		if err := rows.Scan(&observed, &valid, &measured, &dated, &body, &owner, &workerID); err != nil {
			return out, err
		}
		if observed > at {
			// A clock ahead of the Hub can delay a refresh but cannot release a hold.
			out.clockSkew = true
			continue
		}
		out.fresh = out.fresh || valid > at && observed >= cutoff
		var windows []ops.UsageWindow
		if err := json.Unmarshal([]byte(body), &windows); err != nil {
			return out, err
		}
		for _, w := range windows {
			// Each allowance has its own age and reset.
			out.fresh = out.fresh || w.MeasuredAt >= cutoff && (w.ResetsAt == nil || *w.ResetsAt > at)
		}
		readings, latest = append(readings, windows), max(latest, observed)
		out.measured, out.dated = max(out.measured, measured), max(out.dated, dated)
		if owner == job.OwnerID && (job.Provider != "OpenAI" || workerID == job.WorkerID) {
			out.own = max(out.own, measured)
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	_ = rows.Close()
	// Per allowance, like the account view: a reading of another allowance
	// says nothing about the one that is used up.
	for _, w := range ops.MergeUsageWindows(now, readings...) {
		if w.UsedPercent == nil || *w.UsedPercent < 100 {
			continue
		}
		// Without a known reset it ends with the duration of the window or,
		// without that, with the next reading: it must end by itself.
		switch {
		case w.ResetsAt != nil:
			out.exhausted = true
		case w.DurationMS != nil:
			out.exhausted = out.exhausted || w.MeasuredAt+*w.DurationMS > at
		default:
			out.exhausted = out.exhausted || w.MeasuredAt >= latest
		}
	}
	err = db.QueryRowContext(ctx, `SELECT coalesce(max(e.observed_at),0) FROM usage_events e
		JOIN workers w ON w.id=e.worker_id AND w.approval='approved'
		JOIN users u ON u.id=w.owner_id AND u.active=1
		WHERE e.observed_at BETWEEN ? AND ?
		AND json_extract(e.body,'$.account_id')=?
		AND json_extract(e.body,'$.kind') IN
		    ('turn_started','turn_finished','task_started','task_finished','subagent_started','subagent_finished')
		AND json_extract(e.body,'$.source')='claude-hook'
		AND EXISTS(SELECT 1 FROM user_roles r WHERE r.user_id=u.id)
		AND EXISTS(SELECT 1 FROM usage_accounts a WHERE a.worker_id=e.worker_id AND a.account_id=?
			AND json_extract(a.body,'$.provider')=? AND json_extract(a.body,'$.auth_mode')='subscription')`,
		cutoff, latestReport, job.AccountID, job.AccountID, job.Provider).Scan(&out.recentActivity)
	if out.recentActivity > at {
		out.clockSkew = true
		out.recentActivity = 0
	}
	return out, err
}

func usableMonitorWindow(w ops.UsageWindow) bool {
	return w.UsedPercent != nil || w.Limit != nil && *w.Limit > 0 && (w.Used != nil || w.Remaining != nil)
}

func recordNativeMonitorEvidence(ctx context.Context, tx *sql.Tx, lease UsageLease, a ops.UsageAccount, now time.Time) error {
	harness := "codex"
	if a.Provider == "Anthropic" && a.Source == "claude-usage" {
		harness = "claude"
	} else if a.Provider != "OpenAI" || a.Source != "codex-app-server" {
		return nil
	}
	if a.AuthMode != "subscription" || a.ObservedAt > now.UnixMilli() {
		return nil
	}
	for _, w := range a.Windows {
		if usableMonitorWindow(w) && (w.ResetsAt == nil || *w.ResetsAt > now.UnixMilli()) {
			_, err := tx.ExecContext(ctx, `UPDATE usage_monitors SET last_evidence=max(last_evidence,?)
				WHERE worker_id=? AND owner_id=? AND account_id=? AND harness=?
				AND provider=? AND auth_mode='subscription'`, a.ObservedAt, lease.WorkerID, lease.OwnerID, a.ID, harness, a.Provider)
			return err
		}
	}
	return nil
}

func (e monitorEvidence) disposition() string {
	switch {
	case e.exhausted:
		return "exhausted"
	case e.fresh:
		return "fresh"
	case e.recentActivity > 0:
		return "recent"
	case e.clockSkew:
		return "unavailable"
	case e.measured == 0:
		return "no_reading"
	default:
		return ""
	}
}

func monitorPromptCapability(job MonitorJob, row ops.UsageSession) string {
	switch {
	case job.AuthMode == "api" || row.AuthMode == "api" || row.CustomEndpoint:
		return "unsupported"
	case job.Binding == "":
		return "worker_update"
	case job.AccountID == "" || job.AuthMode != "subscription":
		return "reselect"
	case job.Harness != "claude" || job.Provider != "Anthropic":
		return "unsupported"
	case row.AccountID != job.AccountID || row.AuthMode != "subscription" || row.Provider != job.Provider:
		return "no_reading"
	default:
		return ""
	}
}

type monitorPrompt struct {
	attempt  string
	reserved int64
	held     bool
}

func getMonitorPrompt(ctx context.Context, tx *sql.Tx, account string) (p monitorPrompt, err error) {
	err = tx.QueryRowContext(ctx, `SELECT attempt_id,reserved_at,held FROM usage_monitor_prompts WHERE account_id=?`,
		account).Scan(&p.attempt, &p.reserved, &p.held)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return p, err
}

func releaseMonitorPrompt(ctx context.Context, tx *sql.Tx, job MonitorJob) error {
	_, err := tx.ExecContext(ctx, `UPDATE usage_monitor_prompts SET held=0 WHERE account_id=? AND attempt_id=?`,
		job.AccountID, job.AttemptID)
	return err
}

func setQualifiedDisposition(ctx context.Context, tx *sql.Tx, job MonitorJob, prompt monitorPrompt, evidence monitorEvidence, now time.Time) error {
	// Even a successful prompt can cause its own turn_finished event.
	// Only a subsequent usable provider measurement can release this hold.
	if prompt.held && evidence.releases(prompt) {
		if _, err := tx.ExecContext(ctx, `UPDATE usage_monitor_prompts SET held=0 WHERE account_id=? AND attempt_id=?`,
			job.AccountID, prompt.attempt); err != nil {
			return err
		}
	}
	return setMonitorDisposition(ctx, tx, job, evidence.disposition(), now, evidence.own)
}

// ReserveUsagePrompt is called only after an affirmative, exact-account Worker
// check. It commits the account cooldown before I/O, and holds further attempts
// until outcome or newer evidence makes a new prompt safe.
func (s *Store) ReserveUsagePrompt(ctx context.Context, job MonitorJob, now time.Time) (reserved bool, err error) {
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		current, err := currentMonitorAttempt(ctx, tx, job, now)
		if err != nil || !current {
			return err
		}
		prompt, err := getMonitorPrompt(ctx, tx, job.AccountID)
		if err != nil || prompt.attempt == job.AttemptID {
			// A repeated reservation must not finish the original reservation.
			return err
		}
		row, status, err := usageMonitorState(ctx, tx, &job, now)
		if err != nil {
			return err
		}
		if status != "" {
			return setMonitorDisposition(ctx, tx, job, status, now, 0)
		}
		if status = monitorPromptCapability(job, row); status != "" {
			return setMonitorDisposition(ctx, tx, job, status, now, 0)
		}
		if !job.AccountVerified {
			return setMonitorDisposition(ctx, tx, job, "unavailable", now, 0)
		}
		evidence, err := readUsageMonitorEvidence(ctx, tx, job, now)
		if err != nil {
			return err
		}
		// No reading was ever seen for this account: the message is there to
		// get the first one. One is sent; while it is held (nothing was
		// measured after it) no other follows, and the row says so.
		if status := evidence.disposition(); status != "" && status != "no_reading" {
			return setQualifiedDisposition(ctx, tx, job, prompt, evidence, now)
		}
		if prompt.held && !evidence.releases(prompt) {
			return setMonitorDisposition(ctx, tx, job, "uncertain", now, evidence.own)
		}
		if prompt.reserved != 0 && now.UnixMilli() < prompt.reserved+usageMonitorCooldown.Milliseconds() {
			return setMonitorDisposition(ctx, tx, job, "cooldown", now, evidence.own)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO usage_monitor_prompts(account_id,owner_id,session_id,attempt_id,reserved_at,held)
			VALUES (?,?,?,?,?,1) ON CONFLICT(account_id) DO UPDATE SET owner_id=excluded.owner_id,
			session_id=excluded.session_id,attempt_id=excluded.attempt_id,reserved_at=excluded.reserved_at,held=1`,
			job.AccountID, job.OwnerID, job.SessionID, job.AttemptID, now.UnixMilli())
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE usage_monitors SET last_prompt=?,last_evidence=max(last_evidence,?),
			status='checking',login_required=0
			WHERE session_id=?`, now.UnixMilli(), evidence.own, job.SessionID)
		reserved = err == nil
		return err
	})
	return reserved && err == nil, err
}

// MonitorCurrent checks the claim and selected identity just before routing.
// When called after reservation, it also fences late natural activity.
func (s *Store) MonitorCurrent(ctx context.Context, job MonitorJob, now time.Time) (current bool, err error) {
	err = s.Tx(ctx, func(tx *sql.Tx) error {
		active, err := currentMonitorAttempt(ctx, tx, job, now)
		if err != nil || !active {
			return err
		}
		row, status, err := usageMonitorState(ctx, tx, &job, now)
		if err != nil {
			return err
		}
		prompt, err := getMonitorPrompt(ctx, tx, job.AccountID)
		if err != nil {
			return err
		}
		reserved := prompt.attempt == job.AttemptID
		if status == "" && reserved {
			status = monitorPromptCapability(job, row)
		}
		if status != "" {
			if reserved {
				if err := releaseMonitorPrompt(ctx, tx, job); err != nil {
					return err
				}
			}
			return setMonitorDisposition(ctx, tx, job, status, now, 0)
		}
		if reserved {
			evidence, err := readUsageMonitorEvidence(ctx, tx, job, now)
			if err != nil {
				return err
			}
			if status = evidence.disposition(); status != "" && status != "no_reading" {
				if err := releaseMonitorPrompt(ctx, tx, job); err != nil {
					return err
				}
				return setMonitorDisposition(ctx, tx, job, status, now, evidence.own)
			}
		}
		current = true
		return nil
	})
	return current && err == nil, err
}

// MonitorPromptCurrent checks the live reservation and the original permission
// during isolated preflight, and that the message is still needed: a person may
// have started to work with the account, or a reading may have arrived.
// Cancellation alone cannot release a spend hold.
func (s *Store) MonitorPromptCurrent(ctx context.Context, job MonitorJob, now time.Time) (bool, error) {
	var current bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM usage_monitors m
		JOIN workers w ON w.id=m.worker_id AND w.owner_id=m.owner_id AND w.approval='approved'
		JOIN usage_monitor_prompts p ON p.account_id=m.account_id AND p.attempt_id=m.attempt_id
		WHERE m.private_prompt=? AND m.owner_id=? AND m.worker_id=? AND m.session_id=?
		AND m.revision=? AND m.attempt_id=? AND m.attempt_id<>'' AND m.attempt_until>?
		AND m.binding=? AND m.account_id=? AND m.next_check>0 AND p.held=1 AND `+monitorOwnerEligible+`)`,
		job.PrivatePrompt, job.OwnerID, job.WorkerID, job.SessionID, job.Revision, job.AttemptID, now.UnixMilli(), job.Binding, job.AccountID).Scan(&current)
	if err != nil || !current {
		return false, err
	}
	evidence, err := readUsageMonitorEvidence(ctx, s.db, job, now)
	status := evidence.disposition()
	return err == nil && (status == "" || status == "no_reading"), err
}

// monitorPromptNotSent reports that an outcome proves its attempt sent nothing.
func monitorPromptNotSent(status string) bool {
	switch status {
	case "failed", "busy", "changed", "signed_out", "unsupported", "not_shared", "native", "model_unavailable", "organization_settings",
		"no_exporter", "needs_turn", "editor_unavailable", "terminal_upgrade", "offline", "worker_update", "forbidden", "reselect", "paused", "unavailable":
		return true
	}
	return false
}

// FinishUsageMonitor records a current attempt only. The caller must pass
// uncertain or awaiting for any operation that might have reached the pane.
func (s *Store) FinishUsageMonitor(ctx context.Context, job MonitorJob, status string, now time.Time) error {
	if !ops.ValidUsageMonitorStatus(status) {
		return errors.New("invalid subscription monitor status")
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		current, err := currentMonitorAttempt(ctx, tx, job, now)
		if err != nil || !current {
			return err
		}
		_, identity, err := usageMonitorState(ctx, tx, &job, now)
		if err != nil {
			return err
		}
		if identity != "" {
			// The attempted write may still have reached the old target,
			// unless the Worker says that nothing was sent.
			if monitorPromptNotSent(status) {
				if err := releaseMonitorPrompt(ctx, tx, job); err != nil {
					return err
				}
			}
			return setMonitorDisposition(ctx, tx, job, identity, now, 0)
		}
		var ownEvidence int64
		if job.AccountID != "" {
			evidence, err := readUsageMonitorEvidence(ctx, tx, job, now)
			if err != nil {
				return err
			}
			ownEvidence = evidence.own
		}
		// A no-turn native response or a confirmed isolated turn can make a
		// new balance available. Ask the normal collector to read it. Never
		// manufacture a measurement, change its source, interrupt a lease,
		// shorten a failure delay or bypass the five-minute cadence.
		if job.Harness == "claude" && job.AccountVerified && (status == "native" || status == "awaiting") {
			if _, err := tx.ExecContext(ctx, `UPDATE usage_collectors SET requested=1,
                next_due=min(next_due,last_probe+300000)
                WHERE account_id=?1 AND preferred_session='' AND (preferred_worker IS NULL OR preferred_worker=?2)
                AND failures=0 AND lease_id='' AND status NOT IN ('rate_limited','account_changed','unsupported')
                AND EXISTS (SELECT 1 FROM usage_accounts a WHERE a.worker_id=?2 AND a.account_id=?1
                    AND a.can_poll=1 AND json_extract(a.body,'$.provider')='Anthropic')
                AND EXISTS (SELECT 1 FROM usage_monitor_prompts p WHERE p.account_id=?1 AND p.attempt_id=?3 AND p.held=1)`,
				job.AccountID, job.WorkerID, job.AttemptID); err != nil {
				return err
			}
		}
		if monitorPromptNotSent(status) {
			if err := releaseMonitorPrompt(ctx, tx, job); err != nil {
				return err
			}
		}
		return setMonitorDisposition(ctx, tx, job, status, now, ownEvidence)
	})
}
