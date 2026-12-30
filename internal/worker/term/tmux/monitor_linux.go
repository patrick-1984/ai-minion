//go:build linux && !android

package tmux

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"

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

// monitorUnattendedAfter is term.MonitorUnattendedAfter; tests shorten it.
var monitorUnattendedAfter = term.MonitorUnattendedAfter

// detachedCondition is the rule of a tmux that cannot compare formats.
const detachedCondition = "#{==:#{session_attached},0}"

// unattendedCondition is true in the tmux command queue for a session with
// no attached client, or whose clients have sent no key input for
// term.MonitorUnattendedAfter (session_activity follows client input, not
// pane output). Both epoch values have ten digits, so the string comparison
// of #{<:} orders them. Without comparison support only a detached session
// qualifies.
func (h *Host) unattendedCondition(ctx context.Context, tgt string) string {
	if !h.compareFormats(ctx, tgt) || h.controlClientAttached(ctx, tgt) {
		return detachedCondition
	}
	threshold := strconv.FormatInt(time.Now().Add(-monitorUnattendedAfter).Unix(), 10)
	return "#{||:" + detachedCondition + ",#{<:#{session_activity}," + threshold + "}}"
}

// controlClientAttached reports whether a control-mode client is attached to
// the session of tgt (or the clients cannot be listed). A control client
// forwards keys without moving session_activity, so while one is attached
// only a detached session qualifies. A control client that attaches later
// moves session_activity by attaching, which the time rule refuses.
func (h *Host) controlClientAttached(ctx context.Context, tgt string) bool {
	out, err := h.runKeepOutput(ctx, nil, "list-clients", "-t", tgt, "-F", "#{client_control_mode}")
	if err != nil {
		return true
	}
	for _, line := range strings.Fields(string(out)) {
		if line != "0" {
			return true
		}
	}
	return false
}

// compareFormats reports, once per host, whether this tmux evaluates the
// #{<:} and #{||:} format operators.
func (h *Host) compareFormats(ctx context.Context, tgt string) bool {
	if known, ok := compareSupport.Load(h); ok {
		return known.(bool)
	}
	out, err := h.runKeepOutput(ctx, nil, "display-message", "-p", "-t", tgt, "#{<:1,2}#{<:2,1}#{||:0,1}")
	if err != nil {
		return false
	}
	supported := strings.TrimSpace(string(out)) == "101"
	compareSupport.Store(h, supported)
	return supported
}

// compareSupport caches compareFormats per host.
var compareSupport sync.Map

// UsageMonitorUnattended reports whether the session is unattended now (see
// unattendedCondition). It performs no terminal input; the guarded send
// repeats the same condition in its own command queue.
func (h *Host) UsageMonitorUnattended(ctx context.Context, pane term.PaneRef, sid string) bool {
	if !h.UsageMonitorInputSupported() || sid == "" || checkPaneID(pane.ID) != nil {
		return false
	}
	tgt, err := h.paneTarget(pane)
	if err != nil {
		return false
	}
	predicate := "#{==:#{==:#{session_id}," + formatEscape(sid) + "}" + h.unattendedCondition(ctx, tgt) + ",11}"
	out, err := h.runKeepOutput(ctx, nil, "display-message", "-p", "-t", tgt, predicate)
	return err == nil && strings.TrimSpace(string(out)) == "1"
}

// monitorPredicate checks the composer at the tmux server. An attended
// session (see unattendedCondition), linked window, alternate pane or
// terminal mode defeats eligibility.
func monitorPredicate(pane term.PaneRef, sid string, cursor ops.Cursor, row, unattended string) string {
	return monitorPredicateAt(pane, sid, cursor, row, cursor.Row, unattended)
}

// monitorPredicateAt is monitorPredicate for an editor row that is not the
// cursor's row: row is the text of screen row at (zero-based), the cursor
// stands where cursor says.
func monitorPredicateAt(pane term.PaneRef, sid string, cursor ops.Cursor, row string, at int, unattended string) string {
	return monitorPredicateText(pane, sid, cursor, row, at, unattended, false)
}

// monitorPredicateText is monitorPredicateAt; with start the editor row only
// has to begin with row.
func monitorPredicateText(pane term.PaneRef, sid string, cursor ops.Cursor, row string, at int, unattended string, start bool) string {
	// The modern single-row editor draws its own caret; its physical
	// position is still maintained by tmux, with the hardware caret hidden
	// or (newer releases) shown. Older editors always show it.
	cursorFlag := "#{==:#{cursor_flag},1}"
	if strings.HasPrefix(row, monitorPrompt) {
		cursorFlag = "#{||:#{==:#{cursor_flag},0},#{==:#{cursor_flag},1}}"
	}
	// C/r searches visible rows and yields the first match as a 1-based
	// index, or zero. Check the exact editor row in the tmux command queue.
	end := "$"
	if start {
		end = ""
	}
	editor := fmt.Sprintf("#{==:#{C/r:^%s%s},%d}", formatEscape(regexp.QuoteMeta(row)), end, at+1)
	if row == term.MonitorSuggestedRow {
		// The suggestion itself is not named here: a process list shows this
		// text. harnessCommand finds out what replaced it since. No other row
		// may look like an editor with a command, which its checks look for.
		command := "#{C/r:^" + monitorPrompt + "/}"
		editor = fmt.Sprintf("#{||:#{==:%s,0},#{==:%s,%d}}", command, command, at+1)
	}
	conditions := []string{
		keepPredicate(pane),
		"#{m/r:^(3[.][1-9][0-9]*|[4-9][0-9]*[.][0-9]+)[a-z]?$,#{version}}",
		"#{==:#{session_id}," + formatEscape(sid) + "}",
		unattended, "#{==:#{window_linked},0}",
		"#{==:#{window_active},1}", "#{==:#{pane_active},1}",
		"#{==:#{pane_in_mode},0}", "#{==:#{pane_synchronized},0}",
		cursorFlag,
		fmt.Sprintf("#{==:#{cursor_x},%d}", cursor.Col),
		fmt.Sprintf("#{==:#{cursor_y},%d}", cursor.Row),
		editor,
	}
	// Older tmux versions bound nested format expansion at ten levels.
	// Each comparison yields one boolean. A false or absent value fails.
	return "#{==:" + strings.Join(conditions, "") + "," + strings.Repeat("1", len(conditions)) + "}"
}

// ConfirmUsageMonitorIdle checks the same terminal restrictions as the
// maintenance handoff. It performs no terminal input.
func (h *Host) ConfirmUsageMonitorIdle(ctx context.Context, pane term.PaneRef, sid string, cursor ops.Cursor, row string) bool {
	if !h.UsageMonitorInputSupported() || sid == "" || !monitorRow(row) ||
		checkPaneID(pane.ID) != nil || hasControl(pane.Command) || pane.PID <= 0 {
		return false
	}
	tgt, err := h.paneTarget(pane)
	if err != nil {
		return false
	}
	out, err := h.runKeepOutput(ctx, nil, "display-message", "-p", "-t", tgt, monitorPredicate(pane, sid, cursor, row, h.unattendedCondition(ctx, tgt)))
	return err == nil && strings.TrimSpace(string(out)) == "1"
}

// RestartUsageMonitor accepts only Claude's fixed local command. The check of
// its empty composer and the built-in update offer runs in the same tmux
// command queue as the keys, with no intervening Worker write or pane lookup.
func (h *Host) RestartUsageMonitor(ctx context.Context, pane term.PaneRef, sid string, cursor ops.Cursor, row string, offerRow int, offer string) error {
	if offer == "" || hasControl(offer) || offerRow == cursor.Row || offerRow < 0 {
		return term.ErrPaneChanged
	}
	return h.harnessCommand(ctx, pane, sid, "", cursor, row, fmt.Sprintf("#{==:#{C/r:^%s$},%d}", formatEscape(regexp.QuoteMeta(offer)), offerRow+1), "/restart")
}

// RestartUsageMonitorNamed is RestartUsageMonitor for keys that rest on a
// decision about the session of this name (its sharing): the name is
// checked in the same tmux command queue as the keys, so a rename between
// the decision and the keys refuses them.
func (h *Host) RestartUsageMonitorNamed(ctx context.Context, pane term.PaneRef, sid, name string, cursor ops.Cursor, row string, offerRow int, offer string) error {
	if name == "" || hasControl(name) || offer == "" || hasControl(offer) || offerRow == cursor.Row || offerRow < 0 {
		return term.ErrPaneChanged
	}
	return h.harnessCommand(ctx, pane, sid, name, cursor, row, fmt.Sprintf("#{==:#{C/r:^%s$},%d}", formatEscape(regexp.QuoteMeta(offer)), offerRow+1), "/restart")
}

// ExitUsageMonitor types Claude Code's fixed local exit command. It has the
// guards of [Host.RestartUsageMonitor] without the restart offer, which is
// not on the screen: the same pane process, the exact empty editor row and
// cursor, an unattended single-pane session, all checked in the tmux command
// queue that sends the keys. A refusal sends nothing.
//
// A name that is not empty binds the keys to the session of that name, as
// RestartUsageMonitorNamed does.
func (h *Host) ExitUsageMonitor(ctx context.Context, pane term.PaneRef, sid, name string, cursor ops.Cursor, row string) error {
	if hasControl(name) {
		return term.ErrPaneChanged
	}
	return h.harnessCommand(ctx, pane, sid, name, cursor, row, "", "/exit")
}

// monitorPrompt is the prompt of Claude Code's current editor. Messages
// already sent are shown with an ordinary space instead.
const monitorPrompt = "❯\u00a0"

// monitorRow reports whether row can be checked as an editor row.
func monitorRow(row string) bool {
	return row == term.MonitorSuggestedRow || row != "" && !hasControl(row)
}

// harnessCommand sends one of Claude Code's fixed local commands and Enter
// under the composer predicate and an optional further condition. A name that
// is not empty binds the keys to the session of that name.
func (h *Host) harnessCommand(ctx context.Context, pane term.PaneRef, sid, name string, cursor ops.Cursor, row, also, command string) error {
	if !h.UsageMonitorInputSupported() || sid == "" || !monitorRow(row) || hasControl(name) ||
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
	if name != "" {
		name = "#{==:#{session_name}," + formatEscape(name) + "}"
	}
	guard := func(composer, also string) string {
		want := 3
		for _, condition := range []string{also, name} {
			if condition != "" {
				want++
			}
		}
		return "#{==:" + composer + also + name + "#{==:#{window_panes},1}#{==:#{session_windows},1}," + strings.Repeat("1", want) + "}"
	}
	unattended := h.unattendedCondition(ctx, tgt)
	open := guard(monitorPredicate(pane, sid, cursor, row, unattended), also)
	const what = "harness command"
	if row != term.MonitorSuggestedRow {
		return h.sendGuarded(ctx, tgt, open, "send-keys -t "+quoted+" -l "+command+" ; send-keys -t "+quoted+" Enter", what)
	}

	// Behind a suggestion the screen cannot prove in one step that the editor
	// is empty: a draft of the same characters looks the same to tmux. The
	// command is typed alone. A suggestion gives way to it; a draft stays
	// behind it, and then Enter is not sent.
	if err := h.sendGuarded(ctx, tgt, open, "send-keys -t "+quoted+" -l "+command, what); err != nil {
		return err
	}
	typed, typedRow := ops.Cursor{Row: cursor.Row, Col: cursor.Col + len(command)}, monitorPrompt+command
	submit := guard(monitorPredicate(pane, sid, typed, typedRow, unattended), "")
	for until := time.Now().Add(usageMonitorCommandShown); ctx.Err() == nil && time.Now().Before(until); {
		select {
		case <-time.After(usageMonitorCommandPause):
		case <-ctx.Done():
			continue
		}
		// Only an explicit refusal proves that Enter was not queued.
		if err := h.sendGuarded(ctx, tgt, submit, "send-keys -t "+quoted+" Enter", what); !errors.Is(err, term.ErrPaneChanged) {
			return err
		}
	}
	return h.withdrawCommand(ctx, tgt, quoted, command, func(at ops.Cursor, editor string) string {
		// Someone may be typing by now: only the place of the command counts.
		return guard(monitorPredicateText(pane, sid, at, editor, at.Row, "1", true), "")
	}, cursor)
}

// withdrawCommand takes a command that was typed and not submitted out of the
// editor again: as many characters as were typed, in one batch, while the
// command stands at the start of the editor with the cursor right behind it.
// Whatever follows it, a person's draft, stays. ErrPaneChanged: nothing of
// the command is left. Any other error leaves the outcome unknown.
func (h *Host) withdrawCommand(ctx context.Context, tgt, quoted, command string, guard func(ops.Cursor, string) string, cursor ops.Cursor) error {
	clean, stop := context.WithTimeout(context.WithoutCancel(ctx), usageMonitorDraftRemoval)
	defer stop()
	typed := ops.Cursor{Row: cursor.Row, Col: cursor.Col + len(command)}
	for erased := false; ; {
		if !erased {
			switch err := h.sendGuarded(clean, tgt, guard(typed, monitorPrompt+command),
				"send-keys -t "+quoted+strings.Repeat(" BSpace", len(command)), "removal of the harness command"); {
			case err == nil:
				erased = true
			case !errors.Is(err, term.ErrPaneChanged):
				return err
			}
		} else if out, err := h.runKeepOutput(clean, nil, "display-message", "-p", "-t", tgt, guard(cursor, term.MonitorSuggestedRow)); err == nil && strings.TrimSpace(string(out)) == "1" {
			return term.ErrPaneChanged
		}
		select {
		case <-clean.Done():
			return errors.New("the harness command may still be in the editor")
		case <-time.After(usageMonitorCommandPause):
		}
	}
}

const (
	// usageMonitorCommandPause is the time between looks at the editor after
	// a command was typed into it.
	usageMonitorCommandPause = 150 * time.Millisecond
	// usageMonitorCommandShown bounds the wait for the editor to show it.
	usageMonitorCommandShown = 2 * time.Second
)

// ClearUsageMonitor accepts only Claude's fixed local clear command. Like
// [Host.RestartUsageMonitor], the check of its empty composer on a detached,
// single-pane window runs in the same tmux command queue as the keys, with no
// intervening Worker write or pane lookup. The session must still have the
// name whose sharing the Worker checked: a rename can change that decision.
// A refusal sends nothing.
func (h *Host) ClearUsageMonitor(ctx context.Context, pane term.PaneRef, sid, name string, cursor ops.Cursor, row string) error {
	if name == "" {
		return term.ErrPaneChanged
	}
	return h.harnessCommand(ctx, pane, sid, name, cursor, row, "", "/clear")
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
		h.unattendedCondition(ctx, tgt), "#{==:#{window_linked},0}", "#{==:#{window_panes},1}", "#{==:#{session_windows},1}",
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
	tgt, err := h.paneTarget(pane)
	if err != nil {
		return err
	}
	guard := h.quitGuard(ctx, pane, sid, name, tgt)
	// Codex reads keys that arrive in one burst as pasted text, in which
	// Enter is a line break and submits nothing (measured with Codex 0.178
	// and 0.179: the command stayed in the editor). The command and Enter
	// are therefore sent apart, each under the guard, the second one for
	// the editor row that holds exactly the command.
	const command = usageMonitorQuitCommand
	quoted, err := quoteCommandArg(tgt)
	if err != nil {
		return err
	}
	if err := h.sendGuarded(ctx, tgt, guard(cursor, row), "send-keys -t "+quoted+" -l "+command, "harness exit command"); err != nil {
		return err
	}
	prompt, _, _ := strings.Cut(row, " ")
	typed, typedRow := ops.Cursor{Row: cursor.Row, Col: cursor.Col + len(command)}, prompt+" "+command
	select {
	case <-time.After(usageMonitorKeyPause):
		err = h.sendGuarded(ctx, tgt, guard(typed, typedRow), "send-keys -t "+quoted+" Enter", "harness exit command")
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err == nil {
		return nil
	}
	if !errors.Is(err, term.ErrPaneChanged) && ctx.Err() == nil {
		// tmux did not say whether Enter was sent: the outcome is unknown.
		return err
	}
	// Enter was not sent and the command is a draft in the editor now. It
	// is taken out again, exactly as many characters as were typed and only
	// while the row still holds exactly the command. Then nothing was
	// started (ErrPaneChanged). A draft that cannot be removed, or whose
	// removal the editor does not show, leaves the outcome unknown.
	clean, stop := context.WithTimeout(context.WithoutCancel(ctx), usageMonitorDraftRemoval)
	defer stop()
	erase := quitErase(quoted, false)
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	erased := false
	for {
		if !erased {
			// Only an explicit refusal proves that no key was queued and
			// allows another try. Without a clear answer the keys may be
			// on their way: never a second batch, the outcome is unknown.
			switch err := h.sendGuarded(clean, tgt, guard(typed, typedRow), erase, "removal of the harness exit command"); {
			case err == nil:
				erased = true
			case !errors.Is(err, term.ErrPaneChanged):
				return err
			}
		} else if out, err := h.runKeepOutput(clean, nil, "display-message", "-p", "-t", tgt, guard(cursor, row)); err == nil && strings.TrimSpace(string(out)) == "1" {
			return term.ErrPaneChanged
		}
		select {
		case <-clean.Done():
			return errors.New("the harness exit command may still be in the editor")
		case <-tick.C:
		}
	}
}

// usageMonitorQuitCommand is Codex's exit command as QuitUsageMonitor
// types it.
const usageMonitorQuitCommand = "/quit"

// quitGuard is the guard of every key of QuitUsageMonitor for an editor row
// and cursor: the composer predicate (the same pane process, the exact row
// and cursor, an unattended session) on a single-pane window of a session of
// that name.
func (h *Host) quitGuard(ctx context.Context, pane term.PaneRef, sid, name, tgt string) func(ops.Cursor, string) string {
	at := h.quitGuardAt(ctx, pane, sid, name, tgt)
	return func(cursor ops.Cursor, row string) string { return at(cursor, row, cursor.Row) }
}

// quitGuardAt is quitGuard for an editor row on screen row at, which need
// not be the cursor's row.
func (h *Host) quitGuardAt(ctx context.Context, pane term.PaneRef, sid, name, tgt string) func(ops.Cursor, string, int) string {
	named := "#{==:#{session_name}," + formatEscape(name) + "}"
	return func(cursor ops.Cursor, row string, at int) string {
		composer := monitorPredicateAt(pane, sid, cursor, row, at, h.unattendedCondition(ctx, tgt))
		return "#{==:" + composer + named + "#{==:#{window_panes},1}#{==:#{session_windows},1},1111}"
	}
}

// quitErase takes the exit command out of the editor: exactly as many BSpace
// as it has characters, and one more for a line break after it, in one
// batch.
func quitErase(quoted string, lineBreak bool) string {
	keys := len(usageMonitorQuitCommand)
	if lineBreak {
		keys++
	}
	return "send-keys -t " + quoted + strings.Repeat(" BSpace", keys)
}

// RemoveUsageMonitorQuit takes Codex's exit command out of its editor the
// way QuitUsageMonitor does when its Enter cannot be sent, for a command
// that an earlier QuitUsageMonitor left there: only while the editor row
// holds exactly the prompt and the command, with the cursor right after it
// (row and cursor as the caller read them), under the guard of the command
// itself, checked in the tmux command queue that sends the keys. With
// lineBreak the editor holds the command and a line break (an Enter that
// Codex took as part of a paste): the cursor stands at the start of the
// editor's second row, directly below the command's row, and one more BSpace
// removes the line break. It sends one batch and types nothing else; nil
// means the keys were sent, and whether the editor shows the removal is for
// the caller to read. A refusal (term.ErrPaneChanged) sends nothing.
func (h *Host) RemoveUsageMonitorQuit(ctx context.Context, pane term.PaneRef, sid, name string, cursor ops.Cursor, row string, lineBreak bool) error {
	prompt, typed, split := strings.Cut(row, " ")
	col, at := utf8.RuneCountInString(prompt)+1+len(usageMonitorQuitCommand), cursor.Row
	if lineBreak {
		col, at = utf8.RuneCountInString(prompt)+1, cursor.Row-1
	}
	if !h.UsageMonitorInputSupported() || sid == "" || name == "" || hasControl(name) || row == "" || hasControl(row) ||
		!split || prompt == "" || typed != usageMonitorQuitCommand || cursor.Col != col || at < 0 ||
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
	return h.sendGuarded(ctx, tgt, h.quitGuardAt(ctx, pane, sid, name, tgt)(cursor, row, at), quitErase(quoted, lineBreak), "removal of the harness exit command")
}

// usageMonitorDraftRemoval bounds the removal of a command that was typed
// and not submitted, including the wait for the editor to show it gone.
const usageMonitorDraftRemoval = 3 * time.Second

// usageMonitorKeyPause separates a typed command from its Enter for a
// harness that reads a burst of keys as a paste.
const usageMonitorKeyPause = 500 * time.Millisecond

// sendGuarded runs one tmux command only when predicate holds in the same
// tmux command queue.
func (h *Host) sendGuarded(ctx context.Context, tgt, predicate, command, what string) error {
	okToken, err := newToken("ok")
	if err != nil {
		return err
	}
	refusedToken, err := newToken("refused")
	if err != nil {
		return err
	}
	out, _ := h.runKeepOutput(ctx, nil, "if-shell", "-F", "-t", tgt, predicate,
		command+" ; display-message -p "+okToken, "display-message -p "+refusedToken)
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

// ResumeUsageMonitorShell types one command line into the interactive shell
// that a monitored harness left: the pane's own process, in the foreground,
// on a detached single-pane window of the same session name. The line must
// be literal words (term.LiteralLineValid); the caller builds it from a
// verified launcher and options. A refusal sends nothing.
func (h *Host) ResumeUsageMonitorShell(ctx context.Context, shell term.PaneRef, sid, name, line string) error {
	if line == "" || hasControl(line) || !term.LiteralLineValid(line) {
		return term.ErrPaneChanged
	}
	_, predicate, err := h.monitorShellGuard(ctx, shell, sid, name)
	if err != nil {
		return err
	}
	return h.sendGuardedLine(ctx, shell, predicate, line, "harness start command")
}

// EmptyUsageMonitorShell presses Ctrl-U in the shell that
// [Host.ResumeUsageMonitorShell] types into, under the same guards. At a
// prompt it takes out what the editor already holds and nobody typed for this
// (bash's Ctrl-O puts the next line of the history there); a question that
// reads one key takes it instead of the first character of the line.
func (h *Host) EmptyUsageMonitorShell(ctx context.Context, shell term.PaneRef, sid, name string) error {
	tgt, predicate, err := h.monitorShellGuard(ctx, shell, sid, name)
	if err != nil {
		return err
	}
	quoted, err := quoteCommandArg(tgt)
	if err != nil {
		return err
	}
	return h.sendGuarded(ctx, tgt, predicate, "send-keys -t "+quoted+" C-u", "empty command line")
}

// monitorShellGuard is the target and the predicate for keys into the shell
// that a monitored harness left.
func (h *Host) monitorShellGuard(ctx context.Context, shell term.PaneRef, sid, name string) (string, string, error) {
	if !h.UsageMonitorInputSupported() || sid == "" || name == "" || hasControl(name) ||
		checkPaneID(shell.ID) != nil || shell.Command == "" || hasControl(shell.Command) || shell.PID <= 0 {
		return "", "", term.ErrPaneChanged
	}
	tgt, err := h.paneTarget(shell)
	if err != nil {
		return "", "", err
	}
	conditions := []string{
		keepPredicate(shell), "#{==:#{session_id}," + formatEscape(sid) + "}",
		"#{==:#{session_name}," + formatEscape(name) + "}",
		h.unattendedCondition(ctx, tgt), "#{==:#{window_linked},0}", "#{==:#{window_panes},1}", "#{==:#{session_windows},1}",
		"#{==:#{window_active},1}", "#{==:#{pane_active},1}", "#{==:#{pane_in_mode},0}", "#{==:#{pane_synchronized},0}",
	}
	return tgt, "#{==:" + strings.Join(conditions, "") + "," + strings.Repeat("1", len(conditions)) + "}", nil
}

// quoteLiteralArg quotes a value for a tmux command string like
// quoteCommandArg, also accepting single quotes: each one is written as
// "'" between single-quoted parts of the same word. A control character
// is refused.
func quoteLiteralArg(v string) (string, error) {
	parts := strings.Split(v, "'")
	for i, part := range parts {
		if strings.ContainsAny(part, "\x00\n\r") || hasControl(part) {
			return "", fmt.Errorf("value cannot be quoted for a command: %w", ops.ErrInvalidArgument)
		}
		parts[i] = "'" + part + "'"
	}
	return strings.Join(parts, `"'"`), nil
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
	text, err := quoteLiteralArg(line)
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

// UsageMonitorShellPrompt reports whether the pane's terminal is in the
// mode of a line editor reading a command: canonical mode and echo off, as
// bash's readline and zsh's line editor set them at a prompt. A program that
// reads in canonical mode (a read builtin, cat, a shell without line
// editing) does not qualify. The pane must still have the given pane
// process. The terminal is opened read-only, never as a controlling
// terminal and without waiting, only to read its mode. It performs no
// terminal input.
func (h *Host) UsageMonitorShellPrompt(ctx context.Context, pane term.PaneRef) bool {
	if !h.UsageMonitorInputSupported() || checkPaneID(pane.ID) != nil || pane.PID <= 0 {
		return false
	}
	tgt, err := h.paneTarget(pane)
	if err != nil {
		return false
	}
	out, err := h.runKeepOutput(ctx, nil, "display-message", "-p", "-t", tgt, "#{pane_pid} #{pane_tty}")
	if err != nil {
		return false
	}
	pid, tty, ok := strings.Cut(strings.TrimSuffix(string(out), "\n"), " ")
	if !ok || pid != strconv.Itoa(pane.PID) || !strings.HasPrefix(tty, "/dev/") || filepath.Clean(tty) != tty || hasControl(tty) {
		return false
	}
	fd, err := unix.Open(tty, unix.O_RDONLY|unix.O_NOCTTY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer func() { _ = unix.Close(fd) }()
	mode, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	return err == nil && mode.Lflag&(unix.ICANON|unix.ECHO) == 0
}

// UsageMonitorStart returns the pane's start command, the one that tmux runs
// again on respawn-pane without a command, and its start directory when
// this tmux reports one. A pane that runs tmux's default shell has none: its
// start command is "" and ok. It performs no terminal input.
func (h *Host) UsageMonitorStart(ctx context.Context, pane term.PaneRef) (string, string, bool) {
	if !h.UsageMonitorInputSupported() || checkPaneID(pane.ID) != nil {
		return "", "", false
	}
	tgt, err := h.paneTarget(pane)
	if err != nil {
		return "", "", false
	}
	read := func(format string) (string, bool) {
		out, err := h.runKeepOutput(ctx, nil, "display-message", "-p", "-t", tgt, format)
		if err != nil {
			return "", false
		}
		return strings.TrimSuffix(string(out), "\n"), true
	}
	command, ok := read("#{pane_start_command}")
	if !ok {
		return "", "", false
	}
	dir, _ := read("#{pane_start_path}")
	if dir != "" && (!strings.HasPrefix(dir, "/") || hasControl(dir)) {
		dir = ""
	}
	return command, dir, true
}

// RespawnUsageMonitor runs the pane's own start command again (respawn-pane
// -k without a command) in dir, only when the same pane process, the same
// start command and an unattended single-pane session of the same name are
// checked in the same tmux command queue. It types nothing. A refusal
// changes nothing.
func (h *Host) RespawnUsageMonitor(ctx context.Context, pane term.PaneRef, sid, name, command, dir string) error {
	return h.respawnUsageMonitor(ctx, pane, sid, name, command, dir, nil)
}

// RespawnUsageMonitorAs is RespawnUsageMonitor with a start command given
// by the caller: the pane must still have the start command it was planned
// for, and under the same guards tmux runs replacement instead, which
// becomes the pane's start command. One word is a command line for tmux's
// default shell; several words are run as they are. Every word is passed
// literally (single quotes); a word that cannot be is refused before
// anything changes.
func (h *Host) RespawnUsageMonitorAs(ctx context.Context, pane term.PaneRef, sid, name, command, dir string, replacement []string) error {
	if len(replacement) == 0 {
		return term.ErrPaneChanged
	}
	return h.respawnUsageMonitor(ctx, pane, sid, name, command, dir, replacement)
}

// CheckRespawnUsageMonitor reports whether RespawnUsageMonitor (replacement
// nil) or RespawnUsageMonitorAs would refuse these values as such: a start
// directory, a name or a start command it cannot hand to tmux literally. It
// changes nothing. A caller that is about to make the harness leave asks
// first, so that the respawn cannot be refused afterwards for its input.
func (h *Host) CheckRespawnUsageMonitor(ctx context.Context, pane term.PaneRef, sid, name, command, dir string, replacement []string) error {
	_, _, _, err := h.respawnCommand(ctx, pane, sid, name, command, dir, replacement)
	return err
}

// respawnCommand validates the values of a respawn and returns the pane
// target, its quoted form and the respawn-pane command.
func (h *Host) respawnCommand(ctx context.Context, pane term.PaneRef, sid, name, command, dir string, replacement []string) (string, string, string, error) {
	fail := func(err error) (string, string, string, error) { return "", "", "", err }
	if !h.UsageMonitorInputSupported() || sid == "" || name == "" || hasControl(name) || command == "" ||
		dir == "" || !strings.HasPrefix(dir, "/") || checkPaneID(pane.ID) != nil || pane.PID <= 0 || pane.Command == "" || hasControl(pane.Command) {
		return fail(term.ErrPaneChanged)
	}
	tgt, err := h.paneTarget(pane)
	if err != nil {
		return fail(err)
	}
	quoted, err := quoteCommandArg(tgt)
	if err != nil {
		return fail(err)
	}
	quotedDir, err := quoteCommandArg(dir)
	if err != nil {
		return fail(term.ErrPaneChanged)
	}
	run := ""
	if len(replacement) > 0 {
		run = " --"
		for _, word := range replacement {
			// Never the bare pane-id form: every word is quoted.
			if word == "" || strings.ContainsAny(word, "'\x00\n\r") || hasControl(word) {
				return fail(term.ErrPaneChanged)
			}
			run += " '" + word + "'"
		}
	}
	return tgt, quoted, "respawn-pane -k -t " + quoted + " -c " + quotedDir + run, nil
}

func (h *Host) respawnUsageMonitor(ctx context.Context, pane term.PaneRef, sid, name, command, dir string, replacement []string) error {
	tgt, _, respawn, err := h.respawnCommand(ctx, pane, sid, name, command, dir, replacement)
	if err != nil {
		return err
	}
	return h.respawnChecked(ctx, pane, sid, name, command, tgt, respawn)
}

func (h *Host) respawnChecked(ctx context.Context, pane term.PaneRef, sid, name, command, tgt, respawn string) error {
	conditions := []string{
		fmt.Sprintf("#{==:#{pane_pid},%d}", pane.PID),
		// The terminal's foreground is the pane's own shell, not a program
		// it started.
		"#{==:#{pane_current_command}," + formatEscape(pane.Command) + "}",
		"#{==:#{pane_start_command}," + formatEscape(command) + "}",
		"#{==:#{session_id}," + formatEscape(sid) + "}", "#{==:#{session_name}," + formatEscape(name) + "}",
		h.unattendedCondition(ctx, tgt), "#{==:#{window_linked},0}", "#{==:#{window_panes},1}", "#{==:#{session_windows},1}",
		"#{==:#{window_active},1}", "#{==:#{pane_active},1}", "#{==:#{pane_in_mode},0}", "#{==:#{pane_synchronized},0}",
	}
	predicate := "#{==:" + strings.Join(conditions, "") + "," + strings.Repeat("1", len(conditions)) + "}"
	okToken, err := newToken("ok")
	if err != nil {
		return err
	}
	refusedToken, err := newToken("refused")
	if err != nil {
		return err
	}
	out, _ := h.runKeepOutput(ctx, nil, "if-shell", "-F", "-t", tgt, predicate,
		respawn+" ; display-message -p "+okToken,
		"display-message -p "+refusedToken)
	if lines := strings.Fields(string(out)); len(lines) > 0 {
		switch lines[len(lines)-1] {
		case okToken:
			return nil
		case refusedToken:
			return term.ErrPaneChanged
		}
	}
	return errors.New("tmux did not confirm the pane restart")
}
