//go:build !linux || android

package agent

import (
	"context"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

// Unsupported platforms cannot bind a subscription to a live profile.
type monitorProcess struct {
	pid   int
	birth string
}

func (monitorProcess) binding(term.Session, term.PaneRef, string) string { return "" }
func (monitorProcess) seat(term.Session, term.PaneRef, string) string    { return "" }
func (monitorProcess) conversation(string) string                        { return "" }

func readMonitorProcess(string, int) (monitorProcess, string) { return monitorProcess{}, "unsupported" }
func monitorExporterEnabled(monitorProcess) bool              { return false }

func nativeMonitorStatus(context.Context, ops.UsageMonitorTarget, monitorProcess) string {
	return "unsupported"
}

func runClaudeMonitor(context.Context, monitorProcess, ops.UsageMonitorTarget, func() string) (ops.Outcome, string) {
	return ops.OutcomeFailedNotSent, "unsupported"
}
