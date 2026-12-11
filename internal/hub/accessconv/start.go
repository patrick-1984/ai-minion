package accessconv

import (
	"context"
	"errors"
	"fmt"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
)

// ErrDeferred refuses to start a Hub whose database is not converted while
// the operator asks to defer the conversion: since v0.34.1 there are no old
// rules to run on.
var ErrDeferred = errors.New("the database is not converted to grants and MINION_ACCESS_CONVERSION=defer asks to keep it so: " +
	"v0.34.1 has no old rules of Minion control to run on; run v0.34.0 to keep them, or remove the setting to convert now")

// StartResult is what [Start] did.
type StartResult struct {
	// Converted is true when this call converted the database.
	Converted bool
	Summary   store.ConvertSummary
	// Removed is true when this call applied the removal of the tables of
	// Minion control (migration 0054).
	Removed bool
}

// Start converts a database that is not converted to the one access model
// (store.ConvertAccess, checked by [Check]) and then applies the removal of
// the tables of Minion control (store.ApplyAccessRemoval). The Hub calls it
// at every start, before the withdrawal list is applied (a revoked converted
// grant is not written again: the conversion reads the list too).
//
// A conversion that fails its check commits nothing and is an error: the Hub
// does not start, the database stays at schema 53 with its old settings, and
// v0.34.0 can still run it. deferred (MINION_ACCESS_CONVERSION=defer) is
// [ErrDeferred] for a database that is not converted, and nothing for one
// that is.
func Start(ctx context.Context, st *store.Store, deferred bool) (StartResult, error) {
	var res StartResult
	if !st.AccessConverted() {
		if deferred {
			return res, ErrDeferred
		}
		list, err := store.ReadWithdrawals(st.Dir())
		if err != nil {
			return res, err
		}
		sum, err := st.ConvertAccess(ctx, store.ConvertOptions{Withdrawn: store.ConvertWithdrawnFrom(list), Check: Check})
		switch {
		case err == nil:
			res.Converted, res.Summary = true, sum
		case errors.Is(err, store.ErrAccessConverted):
		default:
			return res, fmt.Errorf("the master sessions could not be converted into grants, so the tables of Minion control are kept and the Hub does not start "+
				"(v0.34.0 can still run this database): %w", err)
		}
	}
	pending, err := st.AccessRemovalPending(ctx)
	if err != nil || !pending {
		return res, err
	}
	if err := st.ApplyAccessRemoval(ctx); err != nil {
		return res, err
	}
	res.Removed = true
	return res, nil
}

// DroppedTotal is the number of settings a conversion did not carry over.
func DroppedTotal(s store.ConvertSummary) int {
	n := 0
	for _, c := range s.Dropped {
		n += c
	}
	return n
}
