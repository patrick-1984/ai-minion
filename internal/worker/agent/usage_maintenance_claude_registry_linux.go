//go:build linux && !android

package agent

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/keep"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

// claudeRegistered reads the conversation a Claude Code process holds now
// from Claude Code's own session registry in that process's profile
// (<profile>/sessions/<pid>.json). Claude Code rewrites the entry when its
// clear command starts another conversation, and leaves entries of dead
// processes behind. The entry counts only when it is a regular file of the
// Worker's user in an owned sessions directory, names this pid and this
// process's start time, and carries a canonical conversation id.
func claudeRegistered(p monitorProcess) (keep.ClaudeSession, bool) {
	if p.pid <= 0 || p.birth == "" || !filepath.IsAbs(p.profile) {
		return keep.ClaudeSession{}, false
	}
	dir := filepath.Join(filepath.Clean(p.profile), "sessions")
	if !ownedMaintenanceDir(dir) {
		return keep.ClaudeSession{}, false
	}
	path := filepath.Join(dir, strconv.Itoa(p.pid)+".json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 64<<10 {
		return keep.ClaudeSession{}, false
	}
	if owner, ok := info.Sys().(*syscall.Stat_t); !ok || int(owner.Uid) != os.Geteuid() || info.Mode().Perm()&0o022 != 0 {
		return keep.ClaudeSession{}, false
	}
	raw, ok := readProfileFile(path)
	if !ok {
		return keep.ClaudeSession{}, false
	}
	entry, ok := keep.ParseClaudeSession(raw)
	// The birth ends in the start time the registry records.
	_, started, cut := cutLast(p.birth, ":")
	if !ok || !cut || entry.PID != p.pid || entry.ProcStart != started || agentdetect.ProcessBirth(p.pid) != p.birth {
		return keep.ClaudeSession{}, false
	}
	return entry, true
}

func cutLast(s, sep string) (string, string, bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

// claudeRestartTarget is the conversation a guarded restart is for.
type claudeRestartTarget struct {
	// conversation is its grant-scoped digest, as in the lifecycle evidence.
	conversation string
	// respawn is the plain conversation id tmux has to resume when the
	// pane's start command names another one (after Claude Code's clear
	// command); empty when the start command already resumes it.
	respawn string
	// unobserved: no lifecycle evidence, the id is the registry's.
	unobserved bool
}

// claudeRestartConversation decides which conversation the process holds and
// whether its activity allows a restart. With lifecycle evidence today's
// rules apply, and Claude Code's own registry must name the same
// conversation when it can be read. Without any lifecycle event for
// store.UsageMonitorStateAge (a session left alone) the registry alone names
// the conversation, and it must also call the session idle. A wait code of
// ops.UsageMaintenanceWaitReasons tells why not; ok is false then.
func (m *usageMaintenanceRun) claudeRestartConversation(ctx context.Context, current monitorSession, wrapped paneRespawn, isWrapped bool) (claudeRestartTarget, string, bool) {
	now := time.Now()
	evidence, found, err := m.state.MonitorHarnessState(ctx, current.session.Name, current.pane.ID, "claude", current.session.Created.Unix(), now)
	if err != nil {
		return claudeRestartTarget{}, "", false
	}
	registered, known := claudeRegistered(current.process)
	digest := func(id string) string { return ops.UsageID("claude-state-session", m.grant, id) }
	var target claudeRestartTarget
	if found {
		if monitorIdleEvidence(current, evidence, true, now) != "" || evidence.NativeID == "" || evidence.ProcessBirth != current.process.birth {
			return claudeRestartTarget{}, "wait_activity", false
		}
		if known && digest(registered.SessionID) != evidence.NativeID {
			// The hooks and the registry disagree: one of them is behind.
			return claudeRestartTarget{}, "wait_conversation", false
		}
		target.conversation = evidence.NativeID
	} else {
		quiet, ok := m.state.(interface {
			MonitorHarnessQuiet(context.Context, string, string, string, int64, time.Time) (bool, error)
		})
		if !ok {
			return claudeRestartTarget{}, "wait_activity", false
		}
		if silent, err := quiet.MonitorHarnessQuiet(ctx, current.session.Name, current.pane.ID, "claude", current.session.Created.Unix(),
			now.Add(-store.UsageMonitorStateAge)); err != nil || !silent {
			return claudeRestartTarget{}, "wait_activity", false
		}
		if !known {
			return claudeRestartTarget{}, "wait_conversation", false
		}
		if registered.Status != "idle" {
			return claudeRestartTarget{}, "wait_activity", false
		}
		target.conversation, target.unobserved = digest(registered.SessionID), true
	}
	if isWrapped && target.conversation != digest(wrapped.id) {
		// The process holds another conversation than its start command
		// names. tmux can resume it only by its plain id, with a start
		// command that names it instead.
		host, hostOK := current.starts.(paneReplaceHost)
		if _, ok := wrapped.resuming("claude", registered.SessionID, claudeResumeOf); !known || !hostOK || !ok ||
			!host.UsageMonitorInputSupported() || digest(registered.SessionID) != target.conversation {
			return claudeRestartTarget{}, "wait_conversation", false
		}
		target.respawn = registered.SessionID
	}
	return target, "", true
}

// claudeUnobservedResume confirms a restart that began without lifecycle
// evidence when the restarted process recorded none either (its exporter is
// silent): the registry entry of the new process, written by the release
// the restart was for, names the conversation of the receipt. The caller has
// verified the process, its launch arguments and its screen.
func (m *usageMaintenanceRun) claudeUnobservedResume(current monitorSession) bool {
	r := m.receipt
	registered, known := claudeRegistered(current.process)
	return r.Unobserved && known && registered.Version == r.Available &&
		ops.UsageID("claude-state-session", m.grant, registered.SessionID) == r.Conversation
}

// paneReplaceHost respawns a pane with another start command under the
// guards of RespawnUsageMonitor.
type paneReplaceHost interface {
	paneRespawnHost
	UsageMonitorInputSupported() bool
	RespawnUsageMonitorAs(context.Context, term.PaneRef, string, string, string, string, []string) error
}

// resuming returns the start command, as the words tmux has to run, that
// differs from this pane's own only in the conversation it resumes: every
// occurrence of the old id (the harness invocation and, in workbench panes,
// the restore marker) names id instead. Both ids must be canonical UUIDs,
// the new script must still run the harness exactly once resuming exactly
// id, and it must be passable to tmux literally. With the id the pane
// already resumes it returns nil: tmux runs the start command as it is.
func (p paneRespawn) resuming(command, id string, resumeOf func([]string) (string, bool)) ([]string, bool) {
	if id == p.id {
		return nil, true
	}
	canonical := func(s string) bool {
		entry, ok := keep.ParseClaudeSession([]byte(`{"pid":1,"procStart":"1","sessionId":"` + s + `"}`))
		return ok && entry.SessionID == s
	}
	if !canonical(id) || !canonical(p.id) || p.script == "" || p.argv0 == "" {
		return nil, false
	}
	script := strings.ReplaceAll(p.script, p.id, id)
	if strings.Contains(script, p.id) || !startResumesOnly(script, command, id, resumeOf) {
		return nil, false
	}
	words := []string{script}
	if p.asWords {
		words = []string{p.argv0, "-c", script}
	}
	// tmux takes each word in single quotes: see quoteCommandArg.
	if slices.ContainsFunc(words, func(w string) bool {
		return w == "" || strings.ContainsAny(w, "'\x00\n\r") || strings.ContainsFunc(w, func(r rune) bool { return r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0 })
	}) {
		return nil, false
	}
	return words, true
}
