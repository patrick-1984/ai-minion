//go:build linux && !android

package agent

import (
	"context"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// restartCodex is called after the installation holds a newer version than
// the running process. It returns the installed result unchanged when no
// verified restart is possible.
func (m *usageMaintenanceRun) restartCodex(ctx context.Context, current monitorSession, c codexMaintenanceInstall, result ops.UsageMaintenanceResult) ops.UsageMaintenanceResult {
	return result
}
