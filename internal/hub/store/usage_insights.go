package store

import (
	"encoding/json"

	"github.com/patrick-1984/ai-minion/internal/hub/quota"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

type usageAccountEvidence struct {
	cursor   string
	original storedUsageAccount
}

// Account results are already scoped, merged and sorted here. Enriching them
// before the final byte check keeps the cursor on the last row actually sent.
func enrichUsagePage(out *ops.UsageListResult, page []usageAccountEvidence, workers []ops.WorkerInfo, native map[string]usageNativeCheckSource) error {
	short := quota.WorkerIDs(workers)
	size := 0
	for i := range out.Accounts {
		a := &out.Accounts[i]
		a.WorkerShortID = short[a.WorkerID]
		a.PlanLabel, a.PlanDetail = quota.PlanDisplay(a.UsageAccount)
		source := page[i].original
		if a.AuthMode == "subscription" {
			for _, w := range a.Windows {
				var tr quota.Trend
				for j, before := range source.Windows {
					if j < len(source.Trends) && quota.SameReading(w, before, a.ObservedAt, source.ObservedAt) {
						tr = source.Trends[j]
						break
					}
				}
				in := quota.Insight(w, a.ObservedAt, out.AsOf, tr)
				in.NativeCheck = native[a.ID].match(a.UsageAccount, w, out.AsOf)
				a.WindowInsights = append(a.WindowInsights, in)
			}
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
