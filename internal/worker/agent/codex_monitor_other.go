//go:build !linux || android

package agent

import (
	"context"
	"encoding/json"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/localapi"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

type codexMonitorRegistry struct{}

func (*codexMonitorRegistry) open(context.Context, *Executor, localapi.Request, func(json.RawMessage)) (json.RawMessage, error) {
	return nil, apiErr(proto.CodeUnsupportedOp, "", "dedicated Codex monitors require a supported Linux Worker")
}

func (*Executor) codexMonitorSummary(context.Context, term.Session, term.PaneRef) (ops.UsageAccount, string, bool) {
	return ops.UsageAccount{}, "", false
}

func (*Executor) inspectCodexMonitor(context.Context, string, ops.UsageMonitorTarget) (string, bool, bool) {
	return "", false, false
}

func (*Executor) codexMonitorLimits(context.Context, string) (ops.UsageAccount, error, bool) {
	return ops.UsageAccount{}, nil, false
}
