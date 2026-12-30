//go:build linux && !android

package agent

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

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
	// row is the editor row, or term.MonitorSuggestedRow.
	row string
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
	row := line
	if text == "" && start == paintedClaudePrompt && claudePromptSuggestion(screen, start) {
		content, row = strings.TrimRight(start, " "), term.MonitorSuggestedRow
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
	return monitorComposer{cursor: *c, digest: ops.UsageID("usage-monitor-composer", scrubbed.Lines...), row: row}, scrubbed, ""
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
