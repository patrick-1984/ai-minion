package api

// The old operations of master sessions and session control on a Hub that
// runs on the one access model (v0.34.0, owner decision D8): every one of
// them is refused with conflict and a pointer to what replaces it; none
// keeps its name with another meaning. On a Hub that is not converted they
// work as in v0.33. They are removed in the release after v0.34.0.

import (
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// AccessPage is the page of the one access model.
const AccessPage = "/access"

// accessState is the part of a store that knows the state of the access
// model; *store.Store implements it. A store without it is not converted.
type accessState interface {
	AccessConverted() bool
}

// accessConverted reports whether st runs on the one access model.
func accessConverted(st any) bool {
	s, ok := st.(accessState)
	return ok && s.AccessConverted()
}

// errReplacedByGrants is the refusal of the old operation op on a converted
// Hub: what to use instead (use, an operation) and where (the Access page).
func errReplacedByGrants(op, use, why string) error {
	return NewError(proto.CodeConflict, op+" is replaced on this Hub: "+why+" Use "+use+" or the Access page ("+AccessPage+").").
		WithDetails(map[string]any{"replaced_by": use, "page": AccessPage})
}

// The refusals of each old operation on a converted Hub.
var (
	errMastersAreGrants = func(op string) error {
		return errReplacedByGrants(op, ops.OpGrantSet, "master sessions and acceptances became grants (v0.34.0).")
	}
	errCheckIsExplain = func() error {
		return errReplacedByGrants(ops.OpControlCheck, ops.OpAccessExplain, "who reaches a session is explained from the grants (v0.34.0).")
	}
	errSessionControlIsGrants = func(op string) error {
		return errReplacedByGrants(op, ops.OpGrantList+" and "+ops.OpGrantSet, "session control became grants (v0.34.0).")
	}
)
