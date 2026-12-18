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
func enrichUsagePage(out *ops.UsageListResult, page []usageAccountEvidence, workers []ops.WorkerInfo) error {
	short := quota.WorkerIDs(workers)
	size := 0
	for i := range out.Accounts {
		a := &out.Accounts[i]
		a.WorkerShortID = short[a.WorkerID]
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
				a.WindowInsights = append(a.WindowInsights, quota.Insight(w, a.ObservedAt, out.AsOf, tr))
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
