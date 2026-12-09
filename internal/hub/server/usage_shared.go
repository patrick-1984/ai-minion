package server

import (
	"context"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// sharedBuckets builds the buckets shared with everyone on the Hub for the
// viewer: the same aggregate slots a nomination publishes to Workers, from
// the sources each bucket owner may publish now. The owners' Worker
// visibility is resolved outside the transaction and checked again after it,
// as the read-back does.
func (u *usageReadback) sharedBuckets(ctx context.Context, viewer string) (ops.UsageSharedListResult, error) {
	res := ops.UsageSharedListResult{Buckets: []ops.UsageSharedBucket{}}
	for range 3 {
		specs, _, err := u.st.UsageSharedSpecs(ctx, viewer)
		if err != nil {
			return res, err
		}
		visible, err := u.visibleFor(ctx, specs)
		if err != nil {
			return res, err
		}
		slots, truncated, err := u.st.UsageSharedSnapshot(ctx, viewer, visible, true)
		if err != nil {
			return res, err
		}
		again, err := u.visibleFor(ctx, specs)
		if err != nil {
			return res, err
		}
		if sameVisible(visible, again) && sameSpecs(specs, slots) {
			now := u.now()
			res.GeneratedAt, res.Truncated = now.UnixMilli(), truncated
			for _, sl := range slots {
				res.Buckets = append(res.Buckets, ops.UsageSharedBucket{Yours: sl.Publisher == viewer, Slot: usageSlotDoc(sl, now)})
			}
			return res, nil
		}
	}
	return res, errReadbackChanging
}

// sameSpecs reports whether the snapshot holds the buckets whose publishers'
// visibility was resolved (a bucket shared meanwhile is read again).
func sameSpecs(specs []store.UsageSlotSpec, slots []store.SharedSlot) bool {
	seen := map[string]bool{}
	for _, sp := range specs {
		seen[sp.Publisher] = true
	}
	for _, sl := range slots {
		if !seen[sl.Publisher] {
			return false
		}
	}
	return true
}

// usageSlotDoc aggregates one slot's authorized raw data into meters.
func usageSlotDoc(sl store.ReadbackSlot, now time.Time) ops.UsageSlotDoc {
	var meters []ops.UsageMeter
	var omitted int
	if sl.Kind == "provider" {
		meters, omitted = ops.ProviderMeters(sl.Data.Accounts, now)
	} else {
		meters, omitted = ops.SessionMeters(sl.Data.Sessions, sl.Data.Linked, now)
	}
	return ops.NewUsageSlot(sl.Scope, sl.Kind, sl.Label, meters, omitted, now)
}
