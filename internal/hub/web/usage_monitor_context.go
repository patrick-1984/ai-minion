package web

import (
	"fmt"
	"slices"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// contextClearHint explains why the Hub cannot clear the conversation of a
// managed session automatically. Empty means the Worker can be asked.
func contextClearHint(saved usageMonitorView, worker ops.WorkerInfo) string {
	switch {
	case saved.Harness != "claude" || saved.Provider != "Anthropic":
		return "Only Claude Code conversations can be cleared automatically"
	case !worker.Online:
		return ""
	case !proto.HasFeature(worker.Features, proto.FeatureUsageContextClearV1) || !slices.Contains(worker.Ops, ops.OpUsageContextClear):
		return "Needs a newer Linux Worker to clear the context automatically"
	}
	return ""
}

// clearUnresolvedNotice tells the owner that withdrawing could not recall a
// clear that was already sent.
const clearUnresolvedNotice = "A context clear was already sent to the Worker and cannot be recalled. Its outcome is recorded when the Worker answers."

// ContextClearLine is the one passive line beside the setting.
func (p usagePage) ContextClearLine() string {
	return fmt.Sprintf("Minion types /clear about every %d hours, only when the session has been idle for %d minutes with an empty editor and nobody has typed in it for 10 minutes. Switch it off here.",
		int(ops.UsageContextClearInterval.Hours()), int(ops.UsageContextClearIdle.Minutes()))
}

func (m usageMonitorView) ContextLabel() string {
	if !m.KeepSmall {
		if m.ClearStatus == "checking" {
			return "Off. A clear sent before you switched it off is still being confirmed."
		}
		return "Off. The conversation keeps its context until you clear it."
	}
	if !m.Selected() {
		return "Applies while the session is managed"
	}
	if m.ClearHint != "" {
		return m.ClearHint
	}
	switch m.ClearStatus {
	case "", "pending":
		return "Waiting for the first scheduled clear"
	case "checking":
		return "Checking whether the session is idle"
	case "cleared":
		return "Context cleared"
	case "fresh":
		return "Already a new conversation. Nothing to clear."
	case "recent":
		return fmt.Sprintf("Waiting until the session has been idle for %d minutes", int(ops.UsageContextClearIdle.Minutes()))
	case "busy":
		return "Waiting for an idle session with an empty editor and no typing for 10 minutes"
	case "needs_turn", "no_exporter":
		return "Waiting for recent activity from the session's status line and hooks"
	case "not_shared":
		return "Context cannot be cleared automatically: the session does not allow input"
	case "signed_out":
		return "Sign in to this subscription to resume clearing"
	case "changed":
		return "Waiting until the session can be verified"
	case "unsupported":
		return "This session cannot be cleared automatically"
	case "worker_update":
		return "Needs a newer Linux Worker to clear the context automatically"
	case "offline":
		return "Worker is offline"
	case "uncertain":
		return "The last clear could not be confirmed; tried again at the next one"
	default:
		return "Context check unavailable"
	}
}

func (m usageMonitorView) ContextHelp() string {
	if !m.KeepSmall {
		return ""
	}
	switch m.ClearStatus {
	case "uncertain":
		return "The command was sent and the session did not report a new conversation in time."
	case "not_shared":
		return "Minion types only into a session that allows ordinary input. A private or preview-only session stays untouched."
	case "needs_turn", "no_exporter":
		return "The Worker needs the Claude Code status line and hooks to prove the session is idle. A session silent for over an hour is cleared when Claude Code's own record says it is idle."
	}
	return ""
}
