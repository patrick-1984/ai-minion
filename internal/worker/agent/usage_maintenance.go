package agent

import "context"

// Only the authenticated Worker operation server can supply a live link to
// the maintenance handler. The local API and direct executor calls cannot.
type usageMaintenanceLinkKey struct{}

type usageMaintenanceLink struct {
	ctx    context.Context
	paused func() bool
}
