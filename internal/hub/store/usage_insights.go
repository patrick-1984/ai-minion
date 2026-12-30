package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/quota"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

type usageAccountEvidence struct {
	cursor   string
	original storedUsageAccount
}

const usageTelemetryAccountsLimit = 128

// The Hub's administrator-configured exporter can read enrolled, approved
// Workers across owners. The transaction uses current approval and the store
// clears former owners' usage on reassignment.
const usageTelemetryWorkers = `WITH visible AS (SELECT id FROM workers WHERE approval='approved') `

// Only candidates with a balance in a potentially current window compete for
// the account budget. A same-plan Claude peer can supply that balance when
// the ranked account carries an expired window. Use the same Worker selection
// and limit as the real merge. Individual insights still judge the reading's
// age and cycle after merging.
const usageTelemetryOpenWindow = `json_extract(w.value,'$.used_percent') BETWEEN 0 AND 100
		AND (json_extract(w.value,'$.period')='total' OR json_extract(w.value,'$.resets_at') IS NULL
			OR json_extract(w.value,'$.resets_at')>?1)`

// ReadUsageTelemetry projects subscription windows and their existing Hub
// insights from one deferred read snapshot. Offline Workers' stored readings
// stay eligible. The export path has no dependencies on session lists,
// browser preferences, or the provider's availability.
func (s *Store) ReadUsageTelemetry(ctx context.Context, now time.Time) ([]ops.UsageAccountRow, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	asOf := now.UnixMilli()
	rows, err := tx.QueryContext(ctx, usageTelemetryWorkers+usageRankedAccounts+`SELECT winner.body FROM ranked winner
		WHERE rn=1 AND json_extract(winner.body,'$.auth_mode')='subscription'
		  AND coalesce(json_extract(winner.body,'$.custom_endpoint'),0)=0
		  AND coalesce(json_extract(winner.body,'$.endpoint_origin'),'')=''
		  AND json_array_length(winner.body,'$.windows')>0
		  AND (EXISTS (SELECT 1 FROM json_each(winner.body,'$.windows') w WHERE `+usageTelemetryOpenWindow+`)
		       OR ((json_extract(winner.body,'$.source')='claude-statusline'
		            OR (json_extract(winner.body,'$.source')='claude-usage' AND json_extract(winner.body,'$.provider')='Anthropic'))
		           AND EXISTS (
		              SELECT 1 FROM (`+usageWorkerLimitRows("winner.account_id")+`) peer
		              JOIN json_each(peer.body,'$.windows') w
		              WHERE json_extract(peer.body,'$.auth_mode')='subscription'
		                AND (json_extract(peer.body,'$.source')='claude-statusline' OR json_extract(peer.body,'$.provider')='Anthropic')
		                AND coalesce(json_extract(peer.body,'$.plan'),'')=coalesce(json_extract(winner.body,'$.plan'),'')
		                AND `+usageTelemetryOpenWindow+`)))
		ORDER BY winner.observed_at DESC,winner.account_id LIMIT ?`, asOf, usageTelemetryAccountsLimit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var accounts []ops.UsageAccountRow
	var originals []storedUsageAccount
	for rows.Next() {
		var body string
		var original storedUsageAccount
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(body), &original); err != nil {
			return nil, err
		}
		accounts = append(accounts, ops.UsageAccountRow{UsageAccount: original.UsageAccount})
		originals = append(originals, original)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_ = rows.Close()
	// Retain the original value across a reset. The insight classifies it
	// as expired and the exporter omits it without creating a zero reading.
	if err := mergeWorkerLimits(ctx, tx, usageTelemetryWorkers, nil, accounts, now, ops.LatestUsageWindows); err != nil {
		return nil, err
	}
	native, err := readUsageNativeChecks(ctx, tx, usageTelemetryWorkers, nil, accounts, asOf)
	if err != nil {
		return nil, err
	}
	for i := range accounts {
		a := &accounts[i]
		addUsageWindowInsights(a, originals[i], native[a.ID], asOf)
	}
	return accounts, nil
}

// Account results are already scoped, merged and sorted here. Enriching them
// before the final byte check keeps the cursor on the last row actually sent.
func enrichUsagePage(out *ops.UsageListResult, page []usageAccountEvidence, workers []ops.WorkerInfo, native map[string]usageNativeCheckSource, addMetricKeys func(*ops.UsageAccountRow)) error {
	short := quota.WorkerIDs(workers)
	size := 0
	for i := range out.Accounts {
		a := &out.Accounts[i]
		a.WorkerShortID = short[a.WorkerID]
		a.PlanLabel, a.PlanDetail = quota.PlanDisplay(a.UsageAccount)
		addUsageWindowInsights(a, page[i].original, native[a.ID], out.AsOf)
		if addMetricKeys != nil && a.AuthMode == "subscription" && !a.CustomEndpoint && a.EndpointOrigin == "" {
			addMetricKeys(a)
		}
		raw, err := json.Marshal(a)
		if err != nil {
			return err
		}
		if i > 0 && size+len(raw) > 700<<10 {
			out.Accounts = out.Accounts[:i]
			out.Next = page[i-1].cursor
			break
		}
		size += len(raw) + 1
	}
	return nil
}

func addUsageWindowInsights(a *ops.UsageAccountRow, source storedUsageAccount, native usageNativeCheckSource, asOf int64) {
	if a.AuthMode != "subscription" {
		return
	}
	for _, w := range a.Windows {
		var tr quota.Trend
		own := false
		for j, before := range source.Windows {
			if quota.SameReading(w, before, a.ObservedAt, source.ObservedAt) {
				own = true
				if j < len(source.Trends) {
					tr = source.Trends[j]
					break
				}
			}
		}
		in := quota.Insight(w, a.ObservedAt, asOf, tr)
		matched := quota.MatchNativeWithReset(a.UsageAccount, w, native.windows, asOf)
		in.NativeCheck = matched.Check
		if in.NativeCheck != nil {
			in.NativeCheck.WorkerID = native.workerID
		}
		in.ResetForecast = quota.ResolveResetForecast(w, a.ObservedAt, asOf, tr, matched)
		// A balance merged in from another source is dated by the merge and its
		// own history stays with that source. Its measured cycle average would
		// present a possibly older balance as current, so it stays withheld.
		if f := in.ResetForecast; !own && f.Basis == quota.ResetBasisCycleAverage && f.Evidence == "measured" {
			in.ResetForecast = &ops.UsageResetForecast{Status: "insufficient_history", LookbackHours: f.LookbackHours}
		}
		a.WindowInsights = append(a.WindowInsights, in)
	}
}

// The overview uses the authorized checks for its budget counts. Its means
// and coverage still use the stored measurements.
func attachUsageOverviewNativeChecks(accounts []ops.UsageAccountRow, native map[string]usageNativeCheckSource, now int64) {
	for i := range accounts {
		a := &accounts[i]
		source, ok := native[a.ID]
		if !ok {
			continue
		}
		for j, w := range a.Windows {
			check := source.match(a.UsageAccount, w, now)
			if check == nil {
				continue
			}
			if a.WindowInsights == nil {
				a.WindowInsights = make([]ops.UsageWindowInsight, len(a.Windows))
			}
			a.WindowInsights[j].NativeCheck = check
		}
	}
}
