package accessconv

import (
	"context"
	"errors"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
)

// Why a database runs on the old rules (store.AccessOldRulesReason).
const (
	ReasonDeferred    = "the conversion to grants was deferred by the operator (MINION_ACCESS_CONVERSION=defer)"
	ReasonCheckFailed = "the conversion to grants did not pass its check and was not committed"
)

// StartResult is what [Start] did.
type StartResult struct {
	// Converted is true when this call converted the database.
	Converted bool
	Summary   store.ConvertSummary
	// OldRules is why the database stays on the old rules ("" when it is
	// converted); Err the refusal of a failed conversion.
	OldRules string
	Err      error
}

// Start converts a database that is not converted to the one access model
// (store.ConvertAccess, checked by [Check]), unless deferred: the Hub calls
// it at every start and "minion hub restore" at its end, in both cases
// before the withdrawal list is applied (a revoked converted grant is not
// written again: the conversion reads the list too). A conversion that fails
// its check leaves the database on the old rules, which then decide exactly
// as in v0.33 and skip the withdrawn pairs; the reason is kept in the store.
// Only a failure to read the withdrawal list is an error.
func Start(ctx context.Context, st *store.Store, deferred bool) (StartResult, error) {
	if st.AccessConverted() {
		return StartResult{}, nil
	}
	list, err := store.ReadWithdrawals(st.Dir())
	if err != nil {
		return StartResult{}, err
	}
	withdrawn := store.ConvertWithdrawnFrom(list)
	if deferred {
		st.SetAccessOldRules(ReasonDeferred, withdrawn)
		return StartResult{OldRules: ReasonDeferred}, nil
	}
	sum, err := st.ConvertAccess(ctx, store.ConvertOptions{Withdrawn: withdrawn, Check: Check})
	switch {
	case err == nil:
		return StartResult{Converted: true, Summary: sum}, nil
	case errors.Is(err, store.ErrAccessConverted):
		return StartResult{}, nil
	}
	reason := ReasonCheckFailed + ": " + err.Error()
	st.SetAccessOldRules(reason, withdrawn)
	return StartResult{OldRules: reason, Err: err}, nil
}

// DroppedTotal is the number of settings a conversion did not carry over.
func DroppedTotal(s store.ConvertSummary) int {
	n := 0
	for _, c := range s.Dropped {
		n += c
	}
	return n
}
