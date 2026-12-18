//go:build linux && !android

package tmux

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

// UsageMonitorSupported reports whether the host has the tmux safeguards
// required by the Linux subscription monitor.
func (h *Host) UsageMonitorSupported() bool {
	return h.ReportsInstances() && !h.psmux
}

// UsageMonitorInputSupported is separate from authentication checks. tmux
// 3.0a omits some control clients from session_attached, so only passive
// monitoring is available there. Also check the server in the command queue.
func (h *Host) UsageMonitorInputSupported() bool {
	return h.UsageMonitorSupported() && h.version.AtLeast(3, 1)
}

// UsageMonitorSnapshot preserves the inverse-space caret that tmux 3.3
// otherwise trims at end of line. Leave ordinary console captures unchanged.
func (h *Host) UsageMonitorSnapshot(ctx context.Context, pane term.PaneRef) (ops.Screen, error) {
	preserve := h.version.Major == 3 && h.version.Minor == 3
	screen, err := h.snapshot(ctx, pane, preserve)
	if preserve && err == nil && screen.Cursor == nil {
		trimMonitorPadding(&screen)
	}
	return screen, err
}

// With -N an erased line can still contain the blank, unstyled cells of
// the previous turn. Keep the final styled caret and remove only the
// unstyled padding after it. Never discard draft text or styling.
func trimMonitorPadding(s *ops.Screen) {
	for i, span := range s.Spans {
		if !span.Inverse || span.End != span.Start+1 || span.Line < 0 || span.Line >= len(s.Lines) ||
			i+1 < len(s.Spans) && s.Spans[i+1].Line == span.Line {
			continue
		}
		line := s.Lines[span.Line]
		if !strings.HasPrefix(line, "❯\u00a0") || !strings.HasSuffix(line, "  ") {
			continue
		}
		prefix := strings.TrimRight(line, " ")
		if utf8.RuneCountInString(prefix) == span.Start {
			s.Lines[span.Line] = prefix + " "
		}
	}
}

// monitorPredicate checks the composer at the tmux server. An attached
// client, linked window, alternate pane or terminal mode defeats eligibility.
func monitorPredicate(pane term.PaneRef, sid string, cursor ops.Cursor, row string) string {
	// The modern single-row editor has its own inverse-space caret. Its
	// physical position is still maintained by tmux, with cursor_flag off.
	cursorFlag := "1"
	if strings.HasPrefix(row, "❯\u00a0") {
		cursorFlag = "0"
	}
	conditions := []string{
		keepPredicate(pane),
		"#{m/r:^(3[.][1-9][0-9]*|[4-9][0-9]*[.][0-9]+)[a-z]?$,#{version}}",
		"#{==:#{session_id}," + formatEscape(sid) + "}",
		"#{==:#{session_attached},0}", "#{==:#{window_linked},0}",
		"#{==:#{window_active},1}", "#{==:#{pane_active},1}",
		"#{==:#{pane_in_mode},0}", "#{==:#{pane_synchronized},0}",
		"#{==:#{cursor_flag}," + cursorFlag + "}",
		fmt.Sprintf("#{==:#{cursor_x},%d}", cursor.Col),
		fmt.Sprintf("#{==:#{cursor_y},%d}", cursor.Row),
		// C/r searches visible rows and yields the first match as a 1-based
		// index, or zero. Check the exact editor row in the tmux command queue.
		fmt.Sprintf("#{==:#{C/r:^%s$},%d}", formatEscape(regexp.QuoteMeta(row)), cursor.Row+1),
	}
	// Older tmux versions bound nested format expansion at ten levels.
	// Each comparison yields one boolean. A false or absent value fails.
	return "#{==:" + strings.Join(conditions, "") + "," + strings.Repeat("1", len(conditions)) + "}"
}

// ConfirmUsageMonitorIdle checks the same terminal restrictions as the
// maintenance handoff. It performs no terminal input.
func (h *Host) ConfirmUsageMonitorIdle(ctx context.Context, pane term.PaneRef, sid string, cursor ops.Cursor, row string) bool {
	if !h.UsageMonitorInputSupported() || sid == "" || row == "" || hasControl(row) ||
		checkPaneID(pane.ID) != nil || hasControl(pane.Command) || pane.PID <= 0 {
		return false
	}
	tgt, err := h.paneTarget(pane)
	if err != nil {
		return false
	}
	out, err := h.runKeepOutput(ctx, nil, "display-message", "-p", "-t", tgt, monitorPredicate(pane, sid, cursor, row))
	return err == nil && strings.TrimSpace(string(out)) == "1"
}

// RestartUsageMonitor accepts only Claude's fixed local command. The check of
// its empty composer and the built-in update offer runs in the same tmux
// command queue as the keys, with no intervening Worker write or pane lookup.
func (h *Host) RestartUsageMonitor(ctx context.Context, pane term.PaneRef, sid string, cursor ops.Cursor, row string, offerRow int, offer string) error {
	if !h.UsageMonitorInputSupported() || sid == "" || row == "" || hasControl(row) ||
		offer == "" || hasControl(offer) || offerRow <= cursor.Row || checkPaneID(pane.ID) != nil || hasControl(pane.Command) || pane.PID <= 0 {
		return term.ErrPaneChanged
	}
	tgt, err := h.paneTarget(pane)
	if err != nil {
		return err
	}
	quoted, err := quoteCommandArg(tgt)
	if err != nil {
		return err
	}
	okToken, err := newToken("ok")
	if err != nil {
		return err
	}
	refusedToken, err := newToken("refused")
	if err != nil {
		return err
	}
	composer := monitorPredicate(pane, sid, cursor, row)
	offerMatch := fmt.Sprintf("#{==:#{C/r:^%s$},%d}", formatEscape(regexp.QuoteMeta(offer)), offerRow+1)
	predicate := "#{==:" + composer + offerMatch + "#{==:#{window_panes},1}#{==:#{session_windows},1},1111}"
	out, _ := h.runKeepOutput(ctx, nil, "if-shell", "-F", "-t", tgt, predicate,
		"send-keys -t "+quoted+" -l /restart ; send-keys -t "+quoted+" Enter ; display-message -p "+okToken,
		"display-message -p "+refusedToken)
	if lines := strings.Fields(string(out)); len(lines) > 0 {
		switch lines[len(lines)-1] {
		case okToken:
			return nil
		case refusedToken:
			return term.ErrPaneChanged
		}
	}
	return errors.New("tmux did not confirm the harness restart command")
}

// ClearUsageMonitor accepts only Claude's fixed local clear command. Like
// [Host.RestartUsageMonitor], the check of its empty composer on a detached,
// single-pane window runs in the same tmux command queue as the keys, with no
// intervening Worker write or pane lookup. The session must still have the
// name whose sharing the Worker checked: a rename can change that decision.
// A refusal sends nothing.
func (h *Host) ClearUsageMonitor(ctx context.Context, pane term.PaneRef, sid, name string, cursor ops.Cursor, row string) error {
	if !h.UsageMonitorInputSupported() || sid == "" || name == "" || hasControl(name) || row == "" || hasControl(row) ||
		checkPaneID(pane.ID) != nil || hasControl(pane.Command) || pane.PID <= 0 {
		return term.ErrPaneChanged
	}
	tgt, err := h.paneTarget(pane)
	if err != nil {
		return err
	}
	quoted, err := quoteCommandArg(tgt)
	if err != nil {
		return err
	}
	okToken, err := newToken("ok")
	if err != nil {
		return err
	}
	refusedToken, err := newToken("refused")
	if err != nil {
		return err
	}
	composer := monitorPredicate(pane, sid, cursor, row)
	named := "#{==:#{session_name}," + formatEscape(name) + "}"
	predicate := "#{==:" + composer + named + "#{==:#{window_panes},1}#{==:#{session_windows},1},1111}"
	out, _ := h.runKeepOutput(ctx, nil, "if-shell", "-F", "-t", tgt, predicate,
		"send-keys -t "+quoted+" -l /clear ; send-keys -t "+quoted+" Enter ; display-message -p "+okToken,
		"display-message -p "+refusedToken)
	if lines := strings.Fields(string(out)); len(lines) > 0 {
		switch lines[len(lines)-1] {
		case okToken:
			return nil
		case refusedToken:
			return term.ErrPaneChanged
		}
	}
	return errors.New("tmux did not confirm the harness clear command")
}

// UsageMonitorDetached checks the detached, single-pane boundary for a
// dedicated account reader. It never writes terminal input.
func (h *Host) UsageMonitorDetached(ctx context.Context, pane term.PaneRef, sid string) bool {
	if !h.UsageMonitorInputSupported() || sid == "" || checkPaneID(pane.ID) != nil || hasControl(pane.Command) || pane.PID <= 0 {
		return false
	}
	tgt, err := h.paneTarget(pane)
	if err != nil {
		return false
	}
	conditions := []string{
		keepPredicate(pane), "#{==:#{session_id}," + formatEscape(sid) + "}",
		"#{==:#{session_attached},0}", "#{==:#{window_linked},0}", "#{==:#{window_panes},1}", "#{==:#{session_windows},1}",
		"#{==:#{window_active},1}", "#{==:#{pane_active},1}", "#{==:#{pane_in_mode},0}", "#{==:#{pane_synchronized},0}",
	}
	predicate := "#{==:" + strings.Join(conditions, "") + "," + strings.Repeat("1", len(conditions)) + "}"
	out, err := h.runKeepOutput(ctx, nil, "display-message", "-p", "-t", tgt, predicate)
	return err == nil && strings.TrimSpace(string(out)) == "1"
}

// QuitUsageMonitor accepts only Codex's fixed exit command. Like
// [Host.ClearUsageMonitor], the check of its empty composer on a detached,
// single-pane window of the same session name runs in the same tmux command
// queue as the keys. A refusal sends nothing.
func (h *Host) QuitUsageMonitor(ctx context.Context, pane term.PaneRef, sid, name string, cursor ops.Cursor, row string) error {
	if !h.UsageMonitorInputSupported() || sid == "" || name == "" || hasControl(name) || row == "" || hasControl(row) ||
		checkPaneID(pane.ID) != nil || hasControl(pane.Command) || pane.PID <= 0 {
		return term.ErrPaneChanged
	}
	composer := monitorPredicate(pane, sid, cursor, row)
	named := "#{==:#{session_name}," + formatEscape(name) + "}"
	predicate := "#{==:" + composer + named + "#{==:#{window_panes},1}#{==:#{session_windows},1},1111}"
	return h.sendGuardedLine(ctx, pane, predicate, "/quit", "harness exit command")
}

// ResumeUsageMonitorShell types one command line into the interactive shell
// that a monitored harness left: the pane's own process, in the foreground,
// on a detached single-pane window of the same session name. The line must
// be plain printable text without quotes; the caller builds it from a
// verified launcher and options. A refusal sends nothing.
func (h *Host) ResumeUsageMonitorShell(ctx context.Context, shell term.PaneRef, sid, name, line string) error {
	if !h.UsageMonitorInputSupported() || sid == "" || name == "" || hasControl(name) || line == "" || hasControl(line) ||
		strings.ContainsAny(line, `'"`+"`$\\;&|<>(){}*?[]~#!\n") ||
		checkPaneID(shell.ID) != nil || shell.Command == "" || hasControl(shell.Command) || shell.PID <= 0 {
		return term.ErrPaneChanged
	}
	conditions := []string{
		keepPredicate(shell), "#{==:#{session_id}," + formatEscape(sid) + "}",
		"#{==:#{session_name}," + formatEscape(name) + "}",
		"#{==:#{session_attached},0}", "#{==:#{window_linked},0}", "#{==:#{window_panes},1}", "#{==:#{session_windows},1}",
		"#{==:#{window_active},1}", "#{==:#{pane_active},1}", "#{==:#{pane_in_mode},0}", "#{==:#{pane_synchronized},0}",
	}
	predicate := "#{==:" + strings.Join(conditions, "") + "," + strings.Repeat("1", len(conditions)) + "}"
	return h.sendGuardedLine(ctx, shell, predicate, line, "harness start command")
}

// sendGuardedLine sends a literal line and Enter only when predicate holds
// in the same tmux command queue.
func (h *Host) sendGuardedLine(ctx context.Context, pane term.PaneRef, predicate, line, what string) error {
	tgt, err := h.paneTarget(pane)
	if err != nil {
		return err
	}
	quoted, err := quoteCommandArg(tgt)
	if err != nil {
		return err
	}
	text, err := quoteCommandArg(line)
	if err != nil {
		return term.ErrPaneChanged
	}
	okToken, err := newToken("ok")
	if err != nil {
		return err
	}
	refusedToken, err := newToken("refused")
	if err != nil {
		return err
	}
	out, _ := h.runKeepOutput(ctx, nil, "if-shell", "-F", "-t", tgt, predicate,
		"send-keys -t "+quoted+" -l "+text+" ; send-keys -t "+quoted+" Enter ; display-message -p "+okToken,
		"display-message -p "+refusedToken)
	if lines := strings.Fields(string(out)); len(lines) > 0 {
		switch lines[len(lines)-1] {
		case okToken:
			return nil
		case refusedToken:
			return term.ErrPaneChanged
		}
	}
	return errors.New("tmux did not confirm the " + what)
}
