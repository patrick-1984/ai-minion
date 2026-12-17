//go:build !linux || android

package agent

import (
	"context"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func readMonitorProcess(string, int) (monitorProcess, string) { return monitorProcess{}, "unsupported" }
func monitorExporterEnabled(monitorProcess) bool              { return false }

func nativeMonitorStatus(context.Context, ops.UsageMonitorTarget, monitorProcess) string {
	return "unsupported"
}
