package agent

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

type usageMonitorHost interface {
	usageProfileHost
	UsageMonitorSupported() bool
	UsageMonitorSnapshot(context.Context, term.PaneRef) (ops.Screen, error)
	UsageMonitorInputSupported() bool
	ConfirmUsageMonitorIdle(context.Context, term.PaneRef, string, ops.Cursor, string) bool
}

type monitorGrantReader interface {
	UsageMonitorGrantID(context.Context, string, string) (string, error)
}

type monitorStateReader interface {
	MonitorHarnessState(context.Context, string, string, string, int64, time.Time) (store.HarnessState, bool, error)
	MonitorAuthEvidence(context.Context, string, string, int64, int, string, time.Time) (string, error)
}

// Set only by the authenticated operation server. A direct Executor
// request, a console grant or a copied JSON body cannot supply this proof.
type usageMonitorLinkKey struct{}
type usageMonitorLink struct {
	ctx           context.Context
	owner, worker string
	paused        func() bool
}

type monitorSession struct {
	session term.Session
	pane    term.PaneRef
	process monitorProcess
	// starts reads the pane's start command where the host can (tmux).
	starts paneStartHost
}

func (e *Executor) monitorHost() (usageMonitorHost, bool) {
	h, ok := e.host.(usageMonitorHost)
	return h, ok && h.UsageMonitorSupported()
}

func usageHostSessionID(s term.Session) string {
	return ops.UsageID("host-session", s.Name, s.HostID, s.Created.UTC().Format(time.RFC3339Nano))
}

func locateMonitor(ctx context.Context, host usageMonitorHost, workerID string, target ops.UsageMonitorTarget) (monitorSession, string) {
	return locateMonitorProcess(ctx, host, workerID, target, true)
}

func locateMonitorProcess(ctx context.Context, host usageMonitorHost, workerID string, target ops.UsageMonitorTarget, requireBinding bool) (monitorSession, string) {
	if !target.Live(time.Now()) {
		return monitorSession{}, "unavailable"
	}
	if target.AccountID == "" || target.AuthMode != "subscription" || usageHarnessProvider[target.Harness] != target.Provider {
		return monitorSession{}, "unsupported"
	}
	sessions, err := host.ListUsageSessions(ctx)
	if err != nil {
		return monitorSession{}, "unavailable"
	}
	for _, session := range sessions {
		if session.Name != target.Name {
			continue
		}
		if session.Instance == "" || session.HostID == "" || session.Created.IsZero() {
			return monitorSession{}, "unavailable"
		}
		if ops.UsageID("hub-session", workerID, usageHostSessionID(session)) != target.SessionID {
			return monitorSession{}, "changed"
		}
		pane, ok := session.ActivePane()
		if !ok {
			return monitorSession{}, "unavailable"
		}
		detector := usageDetector.Snapshot(usageProcTimeout)
		pid := detector.ForegroundPID(ctx, pane.Ref.PID, target.Harness)
		if pid <= 0 {
			return monitorSession{}, "unavailable"
		}
		process, reason := readMonitorProcess(target.Harness, pid)
		if reason != "" {
			if reason == "changed" {
				// An unreadable or exited process cannot prove a replacement.
				reason = "unavailable"
			}
			return monitorSession{}, reason
		}
		binding := process.binding(session, pane.Ref, target.Harness)
		if binding == "" {
			return monitorSession{}, "unavailable"
		}
		if requireBinding && binding != target.Binding {
			return monitorSession{}, "changed"
		}
		starts, _ := host.(paneStartHost)
		return monitorSession{session: session, pane: pane.Ref, process: process, starts: starts}, ""
	}
	return monitorSession{}, "unavailable"
}

func (e *Executor) inspectMonitor(ctx context.Context, workerID string, target ops.UsageMonitorTarget) (string, bool) {
	if status, verified, handled := e.inspectCodexMonitor(ctx, workerID, target); handled {
		return status, verified
	}
	host, ok := e.monitorHost()
	if !ok {
		return "unsupported", false
	}
	current, reason := locateMonitor(ctx, host, workerID, target)
	if reason != "" {
		return reason, false
	}
	status := nativeMonitorStatus(ctx, target, current.process)
	current, reason = locateMonitor(ctx, host, workerID, target)
	if reason != "" {
		return reason, false
	}
	if status == "signed_out" || status == "changed" {
		return status, false
	}
	if target.Harness == "claude" && e.monitorAuthReason(ctx, current) == "signed_out" {
		return "signed_out", false
	}
	if status != "ready" {
		return status, status == "native"
	}
	return e.monitorAllowed(ctx, current, target.PrivatePrompt), true
}

func (e *Executor) monitorAuthReason(ctx context.Context, current monitorSession) string {
	reader, ok := e.state.(monitorStateReader)
	if !ok {
		return "unavailable"
	}
	evidence, err := reader.MonitorAuthEvidence(ctx, current.session.Name, current.pane.ID, current.session.Created.Unix(), current.process.pid, current.process.birth, time.Now())
	if err != nil {
		return "unavailable"
	}
	switch evidence {
	case "failed":
		return "signed_out"
	case "pending":
		return "needs_turn"
	default:
		return ""
	}
}

// monitorAllowed is the local authority for the refresh message: "ready", or
// "not_shared" for a session that takes no ordinary input and that the owner
// did not select privately. The message is sent by a process of its own
// (runClaudeMonitor) and never enters the console, so what the console shows,
// who is attached to it and when it last worked say nothing about it.
func (e *Executor) monitorAllowed(ctx context.Context, current monitorSession, private bool) string {
	if e.checkPolicy(ctx, ops.Target{SessionName: current.session.Name}, !private) != nil {
		return "not_shared"
	}
	return "ready"
}

// monitorIdleHost checks what a write into the console needs of its host and
// process. It does not grant access to the console.
func (e *Executor) monitorIdleHost(ctx context.Context, current monitorSession) string {
	if !e.monitorUnattended(ctx, current) {
		return "busy"
	}
	if host, ok := e.monitorHost(); !ok || !host.UsageMonitorInputSupported() {
		return "terminal_upgrade"
	}
	if _, ok := e.state.(monitorStateReader); !ok || !monitorExporterEnabled(current.process) {
		return "no_exporter"
	}
	return ""
}

type monitorUnattendedHost interface {
	UsageMonitorUnattended(context.Context, term.PaneRef, string) bool
}

// monitorUnattended reports whether nobody is typing in the session: no
// client is attached, or the host confirms that the attached clients sent
// no key input for term.MonitorUnattendedAfter. Every guarded send repeats
// the same rule in the terminal host's own command queue.
func (e *Executor) monitorUnattended(ctx context.Context, current monitorSession) bool {
	if !current.session.Attached {
		return true
	}
	h, ok := e.host.(monitorUnattendedHost)
	return ok && h.UsageMonitorUnattended(ctx, current.pane, current.session.HostID)
}

func monitorIdleEvidence(current monitorSession, s store.HarnessState, found bool, now time.Time) string {
	if !found || s.ProcessPID != current.process.pid {
		return "needs_turn"
	}
	if s.State == ops.PaneStateBusy || s.State == ops.PaneStateDialog || s.Reason != "" || s.PendingSchedules {
		return "busy"
	}
	if s.State != ops.PaneStateStable || !s.RuntimeKnown || !s.SchedulesKnown || s.LastHeartbeat.IsZero() || now.Sub(s.LastHeartbeat) > store.UsageMonitorStateAge {
		return "needs_turn"
	}
	return ""
}

// A local composer digest compares the editor before and after the CLI
// preflight. The digest never leaves a monitor request.
type monitorComposer struct {
	cursor ops.Cursor
	digest string
	row    string
}

func (e *Executor) monitorComposer(ctx context.Context, current monitorSession, text string) (monitorComposer, string) {
	host, ok := e.monitorHost()
	if !ok {
		return monitorComposer{}, "unavailable"
	}
	screen, err := host.UsageMonitorSnapshot(ctx, current.pane)
	if err != nil {
		if errors.Is(err, term.ErrIncomplete) {
			return monitorComposer{}, "editor_unavailable"
		}
		return monitorComposer{}, "unavailable"
	}
	composer, scrubbed, reason := claudeMonitorComposer(screen, text)
	if reason != "" {
		class := e.classify.Classify(ctx, agentdetect.Input{Command: current.pane.Command, PID: current.pane.PID, Screen: screen})
		if class.State == ops.PaneStateBusy || class.State == ops.PaneStateDialog || class.Background {
			return monitorComposer{}, "busy"
		}
		return monitorComposer{}, reason
	}
	class := e.classify.Classify(ctx, agentdetect.Input{Command: current.pane.Command, PID: current.pane.PID, Screen: scrubbed})
	if class.State == ops.PaneStateBusy || class.State == ops.PaneStateDialog || class.Background {
		return monitorComposer{}, "busy"
	}
	if class.Kind != ops.PaneKindAgentPrefix+"claude" || class.State != ops.PaneStateStable {
		return monitorComposer{}, "editor_unavailable"
	}
	return composer, ""
}

const paintedClaudePrompt = "❯\u00a0"

// Modern Claude Code turns off the hardware caret and paints a single inverse
// space at the end of the editor. Accept only this form, never a guess at a
// hidden cursor. The tmux server also checks its live X/Y before either effect.
func paintedMonitorCursor(screen ops.Screen) *ops.Cursor {
	var found *ops.Cursor
	for _, span := range screen.Spans {
		if !span.Inverse || span.End != span.Start+1 || span.Line < 0 || span.Line >= len(screen.Lines) {
			continue
		}
		line := screen.Lines[span.Line]
		if !strings.HasPrefix(line, paintedClaudePrompt) || !strings.HasSuffix(line, " ") || utf8.RuneCountInString(line) != span.End {
			continue
		}
		if found != nil {
			return nil
		}
		found = &ops.Cursor{Row: span.Line, Col: span.Start}
	}
	return found
}

func claudeMonitorComposer(screen ops.Screen, text string) (monitorComposer, ops.Screen, string) {
	c := screen.Cursor
	if c == nil {
		c = paintedMonitorCursor(screen)
	}
	if c == nil || c.Row < 1 || c.Row+2 >= len(screen.Lines) || len(screen.Lines) != screen.Height {
		return monitorComposer{}, ops.Screen{}, "editor_unavailable"
	}
	line := strings.TrimRight(screen.Lines[c.Row], " ")
	before, after := strings.TrimSpace(screen.Lines[c.Row-1]), strings.TrimSpace(screen.Lines[c.Row+1])
	footer := strings.TrimSpace(screen.Lines[c.Row+2])
	var start, end string
	switch {
	case monitorRule(after, '─') && (before == after || labelledMonitorRule(before, after)):
		start = "❯ "
		if screen.Cursor == nil {
			start = paintedClaudePrompt
		} else if strings.HasPrefix(line, paintedClaudePrompt) {
			// 2.1.35x draws the no-break-space prompt with the hardware
			// caret visible and no painted caret. Both at once disagree.
			if paintedMonitorCursor(screen) != nil {
				return monitorComposer{}, ops.Screen{}, "editor_unavailable"
			}
			start = paintedClaudePrompt
		}
	case monitorBox(before, after):
		end = "│"
		box := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line, "│"), end))
		if strings.HasPrefix(box, ">") {
			start = "│ > "
		} else {
			start = "│ ❯ "
		}
	default:
		return monitorComposer{}, ops.Screen{}, "editor_unavailable"
	}
	// A status line may precede the mode row. Only the literal navigation
	// hint is expected to go away when the Worker stages its fixed text.
	modeRow := len(screen.Lines) - 1
	for modeRow > c.Row+2 && strings.TrimSpace(screen.Lines[modeRow]) == "" {
		modeRow--
	}
	mode := strings.TrimSpace(screen.Lines[modeRow])
	knownMode := (screen.Cursor == nil || start == paintedClaudePrompt) && (modeRow == c.Row+2 || modeRow == c.Row+3) &&
		(strings.HasPrefix(mode, "⏸ manual mode on") || strings.HasPrefix(mode, "⏵⏵ auto mode on") ||
			strings.HasPrefix(mode, "⏵⏵ accept edits on"))
	if !knownMode && !strings.Contains(footer, "? for shortcuts") && !strings.Contains(footer, "context ") {
		return monitorComposer{}, ops.Screen{}, "editor_unavailable"
	}
	content, closed := strings.CutSuffix(line, end)
	content = strings.TrimRight(content, " ")
	if !closed {
		return monitorComposer{}, ops.Screen{}, "editor_unavailable"
	}
	if text == "" && start == paintedClaudePrompt && claudePromptSuggestion(screen, start) {
		content = strings.TrimRight(start, " ")
	}
	if content != strings.TrimRight(start+text, " ") {
		if strings.HasPrefix(content, start) {
			return monitorComposer{}, ops.Screen{}, "busy"
		}
		return monitorComposer{}, ops.Screen{}, "editor_unavailable"
	}
	if screen.Cursor == nil && screen.Lines[c.Row] != start+text+" " {
		return monitorComposer{}, ops.Screen{}, "busy"
	}
	if c.Col != utf8.RuneCountInString(start+text) {
		return monitorComposer{}, ops.Screen{}, "editor_unavailable"
	}
	for i, other := range screen.Lines {
		other = strings.TrimRight(other, " ")
		if i != c.Row && (other == line || text == "" && other == start+ops.UsageMonitorPrompt+end) {
			return monitorComposer{}, ops.Screen{}, "editor_unavailable"
		}
	}
	scrubbed := screen
	scrubbed.Lines = append([]string(nil), screen.Lines...)
	scrubbed.Lines[c.Row] = strings.TrimRight(start, " \u00a0") + end
	if knownMode {
		// With -N tmux 3.3 preserves the cells vacated by this hint.
		// Only normalize padding on the recognized mode line.
		scrubbed.Lines[modeRow] = strings.TrimSuffix(strings.TrimRight(scrubbed.Lines[modeRow], " "), " · ← for agents")
	}
	return monitorComposer{cursor: *c, digest: ops.UsageID("usage-monitor-composer", scrubbed.Lines...), row: line}, scrubbed, ""
}

// claudePromptSuggestion reports that the editor is empty and shows only
// Claude Code's own suggestion for the next prompt: the hardware caret stands
// right after the prompt and every character behind it is dimmed. Claude Code
// draws one in most sessions left at rest, and the first typed character
// replaces it. Text a person typed is never dimmed, wherever the caret is.
func claudePromptSuggestion(screen ops.Screen, start string) bool {
	c, col := screen.Cursor, utf8.RuneCountInString(start)
	if c == nil || c.Col != col {
		return false
	}
	end := utf8.RuneCountInString(strings.TrimRight(screen.Lines[c.Row], " "))
	covered := col
	for _, span := range screen.Spans {
		if span.Line == c.Row && span.Dim && !span.Inverse && span.Start <= covered && span.End > covered {
			covered = span.End
		}
	}
	return end > col && covered >= end
}

// labelledMonitorRule: newer releases write the session name into the
// upper rule ("──── name ─"); it must otherwise match the lower rule.
func labelledMonitorRule(upper, lower string) bool {
	if utf8.RuneCountInString(upper) != utf8.RuneCountInString(lower) || !strings.HasPrefix(upper, "────") || !strings.HasSuffix(upper, "─") {
		return false
	}
	label := strings.TrimSpace(strings.Trim(upper, "─"))
	return label != "" && !strings.ContainsAny(label, "─│╭╮╰╯")
}

func monitorRule(s string, ch rune) bool {
	return utf8.RuneCountInString(s) >= 20 && strings.Trim(s, string(ch)) == ""
}

func monitorBox(top, bottom string) bool {
	top, left := strings.CutPrefix(top, "╭")
	top, right := strings.CutSuffix(top, "╮")
	bottom, lowerLeft := strings.CutPrefix(bottom, "╰")
	bottom, lowerRight := strings.CutSuffix(bottom, "╯")
	return left && right && lowerLeft && lowerRight && top == bottom && monitorRule(top, '─')
}

func (e *Executor) sendUsageMonitor(ctx context.Context, rq Request, op ops.Op, args ops.SendTextArgs) (ops.WriteResult, error) {
	target := *args.Monitor
	workerID := e.policy.WorkerID()
	var initialGrant string
	check := func(ctx context.Context) error {
		owner := e.policy.OwnerID()
		origin := rq.Origin
		reader, ok := e.state.(monitorGrantReader)
		// The Hub omits its redundant frame stamp when target.worker_id
		// already names the authorized Worker. If present both must match.
		if !ok || workerID == "" || e.policy.WorkerID() != workerID || args.Target.WorkerID != workerID ||
			rq.TargetWorkerID != "" && rq.TargetWorkerID != workerID ||
			owner == "" || origin == nil || origin.Kind != proto.OriginUser || origin.UserID != owner || origin.ActorID != "" ||
			origin.Validate() != nil || e.usageRestricted.Load() != nil {
			return apiErr(proto.CodeForbidden, "", "only the current Worker owner can authorize a monitor write")
		}
		link, linked := ctx.Value(usageMonitorLinkKey{}).(usageMonitorLink)
		if !linked && (target.PrivatePrompt || rq.FrameRequestID != "") || target.PrivatePrompt && rq.Map == nil {
			return apiErr(proto.CodeForbidden, "", "monitor refresh requires the current owner's live monitor")
		}
		if linked && (link.ctx == nil || link.ctx.Err() != nil || link.owner != owner || link.worker != workerID ||
			link.paused != nil && link.paused() || rq.FrameRequestID != args.RequestID || !target.Live(time.Now())) {
			return apiErr(proto.CodeForbidden, "", "monitor refresh requires the current owner's live monitor")
		}
		if err := e.checkPolicy(ctx, args.Target, !target.PrivatePrompt); err != nil {
			return err
		}
		grant, err := reader.UsageMonitorGrantID(ctx, workerID, owner)
		if err != nil {
			return internalErr("read usage monitor grant", err)
		}
		if grant == "" || initialGrant != "" && grant != initialGrant {
			return apiErr(proto.CodeForbidden, "", "the usage enrollment changed")
		}
		initialGrant = grant
		return decideWriteAgain(ctx)
	}
	return e.writeChecked(ctx, op, args.WriteArgs, args.Target, check, func(ctx context.Context) (ops.WriteResult, error) {
		return e.runUsageMonitor(ctx, rq, op, args.Target, target, check)
	})
}

func monitorOutcome(outcome ops.Outcome, reason string) (ops.WriteResult, error) {
	if reason != "" {
		reason = "monitor_" + reason
	}
	return ops.WriteResult{Outcome: outcome, Reason: reason}, nil
}

func (e *Executor) runUsageMonitor(ctx context.Context, rq Request, op ops.Op, dest ops.Target, target ops.UsageMonitorTarget, check func(context.Context) error) (ops.WriteResult, error) {
	ctx, cancel := context.WithDeadline(ctx, time.UnixMilli(target.ExpiresAt))
	defer cancel()
	host, ok := e.monitorHost()
	if !ok || target.Harness != "claude" {
		return monitorOutcome(ops.OutcomeFailedNotSent, "unsupported")
	}
	current, reason := locateMonitor(ctx, host, dest.WorkerID, target)
	if reason != "" {
		return monitorOutcome(ops.OutcomeFailedNotSent, reason)
	}
	unlock, err := e.locks.Lock(ctx, PaneKey(current.pane.ID), e.lockWait)
	if err != nil {
		return monitorOutcome(ops.OutcomeFailedNotSent, "busy")
	}
	defer unlock()
	if err := authorizeWrite(op.Actions, rq.Actions, ops.PaneKindAgentPrefix+"claude"); err != nil {
		return ops.WriteResult{}, err
	}
	checkReady := func() string {
		if ctx.Err() != nil || !target.Live(time.Now()) {
			return "unavailable"
		}
		if err := check(ctx); err != nil {
			if ae, ok := AsAPIError(err); ok && ae.Code == proto.CodeForbidden {
				return "not_shared"
			}
			return "unavailable"
		}
		return ""
	}
	verify := func() (monitorSession, string) {
		if reason := checkReady(); reason != "" {
			return monitorSession{}, reason
		}
		found, reason := locateMonitor(ctx, host, dest.WorkerID, target)
		if reason != "" {
			return monitorSession{}, reason
		}
		if !found.pane.Same(current.pane) || found.process != current.process {
			// The binding still matched. Require a later check if a local
			// pane field fluctuated without establishing a replacement.
			return monitorSession{}, "busy"
		}
		// An older failed turn of the console that no later turn resolved
		// ("needs_turn") does not count: the message's own process proves
		// the login with the provider before it sends anything.
		if e.monitorAuthReason(ctx, found) == "signed_out" {
			return monitorSession{}, "signed_out"
		}
		if reason := e.monitorAllowed(ctx, found, target.PrivatePrompt); reason != "ready" {
			return monitorSession{}, reason
		}
		return found, ""
	}
	if _, reason := verify(); reason != "" {
		return monitorOutcome(ops.OutcomeFailedNotSent, reason)
	}
	if status := nativeMonitorStatus(ctx, target, current.process); status != "ready" {
		return monitorOutcome(ops.OutcomeFailedNotSent, status)
	}
	current, reason = verify()
	if reason != "" {
		return monitorOutcome(ops.OutcomeFailedNotSent, reason)
	}
	recheck := func() string {
		_, reason := verify()
		return reason
	}
	outcome, reason := runClaudeMonitor(ctx, current.process, target, recheck)
	return monitorOutcome(outcome, reason)
}

// paneStartHost reads a pane's start command and start directory.
type paneStartHost interface {
	UsageMonitorStart(context.Context, term.PaneRef) (string, string, bool)
}
