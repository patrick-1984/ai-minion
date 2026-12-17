package store

import (
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// A successful login or a quota API without measurements cannot stand in
// for a subscription window. The Worker omits reset windows. Recheck at the
// Hub because a reply can arrive at or after the reset.
func validClaudeQuota(a ops.UsageAccount, now time.Time) bool {
	if a.Provider != "Anthropic" || a.AuthMode != "subscription" || a.Source != "claude-usage" ||
		a.CustomEndpoint || a.EndpointOrigin != "" || a.SourceSessionID != "" || len(a.Windows) == 0 ||
		a.ObservedAt > now.Add(2*time.Minute).UnixMilli() {
		return false
	}
	for _, w := range a.Windows {
		if w.UsedPercent == nil || w.ResetsAt != nil && *w.ResetsAt <= now.UnixMilli() || w.Period != "rolling" {
			return false
		}
	}
	return true
}
