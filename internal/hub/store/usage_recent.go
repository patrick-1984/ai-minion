package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/quota"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// saveUsageWork adds what a session did since its report before this one. It
// runs before that report is replaced. The first report of a session or of
// another conversation in it, which can have been resumed, brings the price of
// an unknown past, so it only sets the starting point.
func saveUsageWork(ctx context.Context, tx *sql.Tx, workerID string, row ops.UsageSession, snapshot int64) error {
	if row.AuthMode != "subscription" || row.CustomEndpoint || row.AccountID == "" || row.EstimatedCostUSD == nil ||
		row.ObservedAt > snapshot || row.ObservedAt <= snapshot-quota.RecentSpan {
		return nil
	}
	var before sql.NullFloat64
	err := tx.QueryRowContext(ctx, `SELECT json_extract(body,'$.estimated_cost_usd') FROM usage_sessions
		WHERE id=? AND worker_id=? AND ended_at IS NULL AND observed_at<? AND json_extract(body,'$.started_at') IS ?
		 AND json_extract(body,'$.account_id')=? AND coalesce(json_extract(body,'$.native_id'),'')=?`,
		row.ID, workerID, row.ObservedAt, row.StartedAt, row.AccountID, row.NativeID).Scan(&before)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !before.Valid || *row.EstimatedCostUSD <= before.Float64 {
		return nil
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_work(worker_id,account_id,slot,usd) VALUES(?,?,?,?)
		ON CONFLICT DO UPDATE SET usd=usd+excluded.usd`, workerID, row.AccountID, row.ObservedAt/quota.RecentSlot, *row.EstimatedCostUSD-before.Float64)
	return err
}

// addUsageRecent draws the last hours of each account from the Workers whose
// limits the account shows. workerScope and bind are those of mergeWorkerLimits.
func addUsageRecent(ctx context.Context, q usageQuerier, workerScope string, bind []any, accounts []ops.UsageAccountRow, page []usageAccountEvidence, now time.Time) error {
	for i := range accounts {
		a := &accounts[i]
		if a.AuthMode != "subscription" {
			continue
		}
		workers, err := usageRecentWorkers(ctx, q, workerScope, bind, page[i].original)
		if err != nil {
			return err
		}
		a.Recent = quota.Recent(a.Windows, workers, now.UnixMilli())
		if err := addUsageWork(ctx, q, workerScope, bind, a); err != nil {
			return err
		}
	}
	return nil
}

// usageRecentWorkers returns what each Worker the account may take its limits
// from kept of them. The account can be read by one Worker now and by another
// one an hour ago.
func usageRecentWorkers(ctx context.Context, q usageQuerier, workerScope string, bind []any, shown storedUsageAccount) ([][]quota.RecentWindow, error) {
	rows, err := q.QueryContext(ctx, workerScope+`SELECT a.body FROM visible v JOIN usage_accounts a ON a.worker_id=v.id
		LEFT JOIN usage_collectors c ON c.account_id=a.account_id
		WHERE a.account_id=? AND json_extract(a.body,'$.source')<>'native-account'
		 AND (coalesce(c.preferred_worker,'')='' OR a.worker_id=c.preferred_worker
		  AND (coalesce(c.preferred_session,'')='' OR json_extract(a.body,'$.source_session_id')=c.preferred_session))
		ORDER BY a.worker_id LIMIT 64`, append(slices.Clone(bind), shown.ID)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := [][]quota.RecentWindow{shown.Recent}
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		var other storedUsageAccount
		if json.Unmarshal([]byte(body), &other) == nil && other.AuthMode == "subscription" && other.Provider == shown.Provider && other.Plan == shown.Plan {
			out = append(out, other.Recent)
		}
	}
	return out, rows.Err()
}

func addUsageWork(ctx context.Context, q usageQuerier, workerScope string, bind []any, a *ops.UsageAccountRow) error {
	first := a.Recent.From / a.Recent.SlotMS
	slots := (a.Recent.Until - a.Recent.From) / a.Recent.SlotMS
	rows, err := q.QueryContext(ctx, workerScope+`SELECT work.slot,sum(work.usd) FROM visible v JOIN usage_work work ON work.worker_id=v.id
		WHERE work.account_id=? AND work.slot>=? AND work.slot<? GROUP BY work.slot`, append(slices.Clone(bind), a.ID, first, first+slots)...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var slot int64
		var usd float64
		if err := rows.Scan(&slot, &usd); err != nil {
			return err
		}
		if a.Recent.WorkUSD == nil {
			a.Recent.WorkUSD = make([]float64, slots)
		}
		a.Recent.WorkUSD[slot-first] = usd
	}
	return rows.Err()
}
