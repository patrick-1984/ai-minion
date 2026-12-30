package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/patrick-1984/ai-minion/internal/hub/quota"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

func nativeWindowsFromPoll(ctx context.Context, tx *sql.Tx, lease UsageLease, a *ops.UsageAccount, status string, probeAt, leaseUntil, now int64) ([]quota.NativeWindow, error) {
	if lease.ID == "" || lease.Provider != "Anthropic" || status != "ready" || a == nil ||
		a.TimeSource != "worker_measured" || probeAt <= 0 || a.ObservedAt < probeAt ||
		a.ObservedAt > now || now >= leaseUntil {
		return nil, nil
	}
	var previous []quota.NativeWindow
	var body string
	err := tx.QueryRowContext(ctx, `SELECT windows FROM usage_native_checks
		WHERE worker_id=? AND account_id=? AND plan=? AND probe_at<?`,
		lease.WorkerID, lease.AccountID, a.Plan, probeAt).Scan(&body)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err == nil {
		if err := json.Unmarshal([]byte(body), &previous); err != nil {
			return nil, err
		}
	}
	return quota.RecordNative(previous, *a, a.ObservedAt), nil
}

// earlierNativeAnswer is what the provider said last to an earlier Hub, which
// kept it only as the receipts of its checks. The account it showed (old) can
// hold the values of a session written later: it counts for an allowance
// without a receipt, and only when the provider's answer came last. Every
// receipt of a repeated answer has the time of its check, so an answer counts
// from its first receipt.
func earlierNativeAnswer(ctx context.Context, tx *sql.Tx, workerID string, old ops.UsageAccount) (*nativeAnswer, error) {
	var plan, body string
	err := tx.QueryRowContext(ctx, `SELECT plan,windows FROM usage_native_checks WHERE worker_id=? AND account_id=?`, workerID, old.ID).Scan(&plan, &body)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	answer := nativeAnswer{Plan: plan}
	if err == nil {
		var receipts []quota.NativeWindow
		if err := json.Unmarshal([]byte(body), &receipts); err != nil {
			return nil, err
		}
		for _, r := range receipts {
			if len(r.Points) == 0 {
				continue
			}
			w := ops.UsageWindow{Scope: r.Scope, Unit: r.Unit, Period: r.Period, UsedPercent: &r.Points[len(r.Points)-1].Used,
				DurationMS: &r.Duration, ResetsAt: &r.Reset, MeasuredAt: r.FirstAnswered(), Basis: ops.UsageBasisAccount}
			for _, shown := range old.DatedWindows() {
				if ops.SameUsageValue(shown, w) {
					w.MeasuredAt = min(w.MeasuredAt, shown.MeasuredAt)
				}
			}
			answer.Windows = append(answer.Windows, w)
		}
	}
	if old.Source == "claude-usage" && (len(answer.Windows) == 0 || plan == old.Plan) {
		answer.Plan = old.Plan
		for _, w := range old.DatedWindows() {
			if !slices.ContainsFunc(answer.Windows, func(r ops.UsageWindow) bool { return ops.SameUsageCycle(r, w) }) {
				answer.Windows = append(answer.Windows, w)
			}
		}
	}
	if len(answer.Windows) == 0 {
		return nil, nil
	}
	return &answer, nil
}

func writeUsageNativeCheck(ctx context.Context, tx *sql.Tx, lease UsageLease, a *ops.UsageAccount, probeAt int64, windows []quota.NativeWindow) error {
	if len(windows) == 0 {
		_, err := tx.ExecContext(ctx, `DELETE FROM usage_native_checks WHERE worker_id=? AND account_id=?`, lease.WorkerID, lease.AccountID)
		return err
	}
	body, err := json.Marshal(windows)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_native_checks(worker_id,account_id,plan,probe_at,windows) VALUES(?,?,?,?,?)
		ON CONFLICT(worker_id,account_id) DO UPDATE SET plan=excluded.plan,probe_at=excluded.probe_at,windows=excluded.windows`,
		lease.WorkerID, lease.AccountID, a.Plan, probeAt, string(body))
	return err
}

// A lower response can be dropped by the account merge. It must not seed
// a later reported increase, even when it was the first native check.
func acceptedUsageNativeWindows(body string, native []quota.NativeWindow) ([]quota.NativeWindow, error) {
	var a ops.UsageAccount
	if err := json.Unmarshal([]byte(body), &a); err != nil {
		return nil, err
	}
	return slices.DeleteFunc(native, func(n quota.NativeWindow) bool {
		if n.Plan != a.Plan || n.AccountID != a.ID || !a.ClaudeQuotaSource() ||
			a.Provider != "Anthropic" || a.AuthMode != "subscription" || len(n.Points) == 0 {
			return true
		}
		last := n.Points[len(n.Points)-1]
		for _, w := range a.Windows {
			measured := w.MeasurementTime(a.ObservedAt)
			if w.Scope == n.Scope && w.Unit == n.Unit && w.Period == n.Period &&
				w.DurationMS != nil && *w.DurationMS == n.Duration && w.ResetsAt != nil && *w.ResetsAt == n.Reset &&
				w.UsedPercent != nil && *w.UsedPercent == last.Used &&
				w.MeasuredAt >= 0 && w.MeasuredAt <= a.ObservedAt && measured <= last.At {
				// The merge retained an older measurement of this amount.
				// This reply may be cached, even when it is the first receipt.
				if measured < last.At {
					n.Points[len(n.Points)-1].NativeRepeat = new(true)
				}
				return false
			}
		}
		return true
	}), nil
}

type usageNativeCheckSource struct {
	workerID string
	windows  []quota.NativeWindow
}

func (s usageNativeCheckSource) match(a ops.UsageAccount, w ops.UsageWindow, now int64) *ops.UsageNativeCheck {
	check := quota.MatchNative(a, w, s.windows, now)
	if check != nil {
		check.WorkerID = s.workerID
	}
	return check
}

func readUsageNativeChecks(ctx context.Context, db usageQuerier, workerScope string, bind []any, accounts []ops.UsageAccountRow, asOf int64) (map[string]usageNativeCheckSource, error) {
	var ids []string
	for _, a := range accounts {
		if a.Provider == "Anthropic" && a.AuthMode == "subscription" && len(a.Windows) > 0 {
			ids = append(ids, a.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	// Refresh can queue a future query without changing the last probe.
	// During a new same-reader lease, keep the previous receipt only until
	// that lease ends. The source and lease triggers remove a receipt on
	// a handoff or replacement. MatchNative still checks its original age.
	rows, err := db.QueryContext(ctx, workerScope+`SELECT n.account_id,n.worker_id,n.windows FROM json_each(?) selected
		JOIN usage_collectors c ON c.account_id=selected.value
		JOIN visible v ON v.id=c.active_worker
		JOIN usage_native_checks n ON n.account_id=c.account_id AND n.worker_id=v.id
		JOIN usage_accounts a ON a.worker_id=n.worker_id AND a.account_id=n.account_id AND a.can_poll=1
		WHERE n.probe_at>0 AND c.preferred_session=''
		AND ((c.lease_id='' AND n.probe_at=c.last_probe
		      AND (c.status IN ('ready','passive') OR (c.status='waiting' AND c.requested=1)))
		  OR (c.status='querying' AND c.lease_id<>'' AND n.probe_at<c.last_probe
		      AND c.last_probe<=? AND c.lease_until>?))
		AND (c.preferred_worker IS NULL OR c.preferred_worker=v.id)
		AND json_extract(a.body,'$.provider')='Anthropic' AND json_extract(a.body,'$.auth_mode')='subscription'
		AND coalesce(json_extract(a.body,'$.plan'),'')=n.plan`, append(slices.Clone(bind), string(encoded), asOf, asOf)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	checks := make(map[string]usageNativeCheckSource)
	for rows.Next() {
		var id, body string
		var source usageNativeCheckSource
		if err := rows.Scan(&id, &source.workerID, &body); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(body), &source.windows); err != nil {
			return nil, err
		}
		checks[id] = source
	}
	return checks, rows.Err()
}
