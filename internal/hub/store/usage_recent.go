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
// runs before that report is replaced. A session seen for the first time
// brings the price of an unknown past, so it only sets the starting point.
func saveUsageWork(ctx context.Context, tx *sql.Tx, workerID string, row ops.UsageSession, snapshot int64) error {
	if row.AuthMode != "subscription" || row.CustomEndpoint || row.AccountID == "" || row.EstimatedCostUSD == nil ||
		row.ObservedAt > snapshot || row.ObservedAt <= snapshot-quota.RecentSpan {
		return nil
	}
	var before sql.NullFloat64
	err := tx.QueryRowContext(ctx, `SELECT json_extract(body,'$.estimated_cost_usd') FROM usage_sessions
		WHERE id=? AND worker_id=? AND ended_at IS NULL AND observed_at<? AND json_extract(body,'$.started_at') IS ?`,
		row.ID, workerID, row.ObservedAt, row.StartedAt).Scan(&before)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !before.Valid {
		return nil
	}
	work := *row.EstimatedCostUSD - before.Float64
	if work < 0 {
		work = *row.EstimatedCostUSD // a new conversation counts from zero
	}
	if work <= 0 {
		return nil
	}
	slot := row.ObservedAt / quota.RecentSlot
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_work WHERE worker_id=? AND slot<?`, workerID, slot-2*quota.RecentSpan/quota.RecentSlot); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_work(worker_id,account_id,slot,usd) VALUES(?,?,?,?)
		ON CONFLICT DO UPDATE SET usd=usd+excluded.usd`, workerID, row.AccountID, slot, work)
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
		workers := [][]quota.RecentWindow{page[i].original.Recent}
		if a.ClaudeQuotaSource() {
			rows, err := q.QueryContext(ctx, workerScope+usageWorkerLimitRows("?"), append(slices.Clone(bind), a.ID)...)
			if err != nil {
				return err
			}
			for rows.Next() {
				var body string
				if err := rows.Scan(&body); err != nil {
					_ = rows.Close()
					return err
				}
				var other storedUsageAccount
				if json.Unmarshal([]byte(body), &other) == nil && ops.MergeableUsageAccounts(page[i].original.UsageAccount, other.UsageAccount) {
					workers = append(workers, other.Recent)
				}
			}
			err = rows.Err()
			_ = rows.Close()
			if err != nil {
				return err
			}
		}
		a.Recent = quota.Recent(a.Windows, workers, now.UnixMilli())
		if err := addUsageWork(ctx, q, workerScope, bind, a); err != nil {
			return err
		}
	}
	return nil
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
