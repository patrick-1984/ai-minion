package ops

import (
	"reflect"
	"time"
)

// OpUsageContextClear is sent only by the Hub's scheduler, for the owner who
// manages the session, to the same authenticated Worker. It carries no text:
// the Worker types only the harness's fixed clear command after it has
// verified the nominated pane, the idle foreground harness and an empty
// editor. Neither the destination nor the command can be supplied by a caller.
const OpUsageContextClear = "usage_context_clear"

const (
	// UsageContextClearInterval is the shortest time between two scheduled
	// clears of one managed conversation.
	UsageContextClearInterval = 12 * time.Hour
	// UsageContextClearIdle is how long the conversation must have had no
	// lifecycle activity (turn, task, subagent, dialog) before a clear.
	UsageContextClearIdle = 10 * time.Minute
)

type UsageContextClearArgs struct {
	Target    Target             `json:"target"`
	Monitor   UsageMonitorTarget `json:"monitor"`
	Revision  string             `json:"revision"`
	AttemptID string             `json:"attempt_id"`
}

func (a UsageContextClearArgs) Validate() error {
	t, m := a.Target, a.Monitor
	if t.Validate() != nil || t.WorkerID == "" || t.Pane != "" || t.SessionName != m.Name ||
		m.PrivatePrompt || m.Validate() != nil || m.AccountID == "" || m.AuthMode != "subscription" ||
		m.Harness == "claude" && m.Provider != "Anthropic" || m.Harness == "codex" && m.Provider != "OpenAI" ||
		!ValidUUIDv7(a.Revision) || !ValidUUIDv7(a.AttemptID) {
		return invalid("monitor", "a current, verified subscription monitor is required")
	}
	return nil
}

// UsageContextClearResult reports a closed outcome. It never carries terminal
// text, conversation identifiers or diagnostics.
type UsageContextClearResult struct {
	Status string `json:"status"`
}

// ValidUsageContextClearStatus accepts only the outcomes a Worker can report.
//
//   - cleared: the clear command was typed and a new conversation of the same
//     process was observed afterwards
//   - fresh: a clear began the current conversation and it had no turn since
//   - recent: lifecycle activity is younger than [UsageContextClearIdle]
//   - busy: a turn, dialog, draft, attached client, background or scheduled
//     work, or another local operation prevents input
//   - needs_turn, no_exporter: no recent lifecycle evidence can prove idleness
//   - not_shared: the session does not allow ordinary input under the current
//     owner, enrollment, pause and access map
//   - uncertain: the keys may have been delivered but the reset was not seen
func ValidUsageContextClearStatus(status string) bool {
	switch status {
	case "cleared", "fresh", "recent", "busy", "needs_turn", "no_exporter", "not_shared",
		"signed_out", "changed", "unsupported", "unavailable", "uncertain":
		return true
	}
	return false
}

func (r UsageContextClearResult) Validate() error {
	if !ValidUsageContextClearStatus(r.Status) {
		return invalid("status", "unknown context clear outcome")
	}
	return nil
}

func init() {
	Register(Op{Name: OpUsageContextClear, Summary: "Clear the idle conversation of a managed subscription monitor with the harness's own command.",
		Scope: ScopeWorker, Actions: MustActionSet(ActionOperate), Mutates: true, SchedulerOnly: true,
		Args: reflect.TypeFor[UsageContextClearArgs](), Result: reflect.TypeFor[UsageContextClearResult]()})
}
