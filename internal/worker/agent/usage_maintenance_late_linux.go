//go:build linux && !android

package agent

import (
	"context"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// lateCodexResume settles a "restarting" receipt of an earlier attempt for
// an ordinary Codex session without typing anything. The plan of that
// restart is gone; what the receipt kept is enough to recognise its result:
// the pane, the installation, the release, the conversation (as its digest)
// and the digest of the exact command line that was to start. When the
// process in the pane is that verified start, the receipt becomes "resumed"
// for this attempt. When instead the process of the receipt is still there
// on the old release, Codex never left: the receipt goes back to
// "installed" and settled is false, so that the caller's ordinary flow
// decides anew under all its checks. When the receipt was set back that
// way already (Rearmed), the process is only observed, except once per
// process when its editor still holds the Worker's own exit command
// (codexQuitStillTyped): that try never reached Codex, the receipt goes back
// to "installed" once more and the ordinary flow removes the command and
// restarts. Anything else stays uncertain.
func (m *usageMaintenanceRun) lateCodexResume(ctx context.Context) (ops.UsageMaintenanceResult, bool) {
	r := m.receipt
	uncertain := ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: r.Running, AvailableVersion: r.Available}
	if m.check(ctx) != "" || r.Running == "" || r.Available == "" || r.Conversation == "" || r.Executable == "" {
		return uncertain, true
	}
	if binding := m.lateCodexBinding(ctx); binding != "" {
		next := r
		next.Phase, next.NewBinding, next.Attempt = "resumed", binding, m.args.AttemptID
		if m.check(ctx) != "" || !m.save(ctx, next) {
			return uncertain, true
		}
		return ops.UsageMaintenanceResult{Status: "resumed", Binding: binding, RunningVersion: r.Available, AvailableVersion: r.Available}, true
	}
	// The binding names the birth of the process: found by it, the process
	// that was to quit is still the pane's Codex. That sets the receipt back
	// once per selection; a second quit that did not happen is only observed,
	// unless its own exit command is still in the editor (once per process).
	if r.Rearmed && r.Reopened != "" {
		return uncertain, true
	}
	current, status := m.locate(ctx, true)
	if status != "" || maintenancePane(current) != r.Pane {
		return uncertain, true
	}
	c, detail := readCodexMaintenance(ctx, current, r)
	if detail != "" || c.installID() != r.Install || m.codexRunningVersion(ctx, c, current) != r.Running {
		return uncertain, true
	}
	next := r
	if r.Rearmed {
		if !m.codexQuitStillTyped(ctx, current) {
			return uncertain, true
		}
		next.Reopened = r.OldBinding
	}
	next.Phase, next.Attempt, next.Rearmed = "installed", m.args.AttemptID, true
	if m.check(ctx) != "" || !m.save(ctx, next) {
		return uncertain, true
	}
	return ops.UsageMaintenanceResult{}, false
}

// codexQuitStillTyped reports that the exit command of the receipt's
// restart demonstrably never reached Codex, so that this try did not
// happen: the process of the receipt's old binding (pid and birth) is the
// pane's Codex, never confirmed restarted, idle in the receipt's
// conversation, in a session that is unattended and allows ordinary input,
// and its editor holds exactly the Worker's own exit command
// (codexQuitDraft). The caller has verified the pane, the installation and
// the old release.
func (m *usageMaintenanceRun) codexQuitStillTyped(ctx context.Context, current monitorSession) bool {
	r := m.receipt
	if r.NewBinding != "" || r.OldBinding == "" || r.Conversation == "" || r.Executable == "" ||
		current.process.binding(current.session, current.pane, "codex") != r.OldBinding ||
		agentdetect.ProcessBirth(current.process.pid) != current.process.birth || m.check(ctx) != "" ||
		!m.executor.monitorUnattended(ctx, current) || m.executor.checkPolicy(ctx, ops.Target{SessionName: current.session.Name}, true) != nil {
		return false
	}
	conversation := codexOpenConversation(current.process.pid, current.process.profile)
	if ops.UsageID("codex-thread", m.grant, conversation) != r.Conversation {
		conversation = ""
	}
	if _, wait := m.codexIdleEvidence(ctx, current, r.Conversation, conversation); wait != "" {
		return false
	}
	screen, err := m.host.UsageMonitorSnapshot(ctx, current.pane)
	if err != nil {
		return false
	}
	if _, ok := codexQuitDraft(screen); !ok {
		return false
	}
	class := m.executor.classify.Classify(ctx, agentdetect.Input{Command: current.pane.Command, PID: current.pane.PID, Screen: screen})
	return class.Kind == ops.PaneKindAgentPrefix+"codex"
}

func (m *usageMaintenanceRun) codexRunningVersion(ctx context.Context, c codexMaintenanceInstall, current monitorSession) string {
	running, ok := c.runningBinary(current, m.receipt)
	if !ok {
		return ""
	}
	defer func() { _ = running.Close() }()
	if c.standalone() {
		version, _ := c.standaloneRunningVersion(ctx, running)
		return version
	}
	return c.version(ctx, running)
}

// lateCodexBinding is the binding of the Codex process that an earlier
// restart started, or "". It is another process than the one of the receipt,
// in the same pane, below system shells only, started with exactly the
// command line the restart was to type or run (so the same launcher and
// options, resuming the same conversation), from the same installation on
// the release of the receipt, on the selected account. Its lifecycle
// evidence starts that conversation in this process after the receipt; a
// process that reported nothing holds the conversation's rollout open. The
// shell and the directory of the earlier plan are not kept and are not
// compared: a start whose shell added options of its own stays uncertain.
func (m *usageMaintenanceRun) lateCodexBinding(ctx context.Context) string {
	r := m.receipt
	current, reason := m.locate(ctx, false)
	if reason != "" || maintenancePane(current) != r.Pane {
		return ""
	}
	binding := current.process.binding(current.session, current.pane, "codex")
	if binding == "" || binding == r.OldBinding {
		return ""
	}
	dir := openOwnedProc(current.process.pid)
	if dir == nil {
		return ""
	}
	args := procCommandArgs(dir)
	_ = dir.Close()
	resumed, _, ok := parseCodexResume(args)
	if !ok || !codexConversationID.MatchString(resumed) || !ordinaryCodexArguments(args) ||
		ops.UsageID("codex-thread", m.grant, resumed) != r.Conversation || ops.UsageID("codex-restart-launch", args...) != r.Executable {
		return ""
	}
	lineage := maintenanceForegroundLineage(ctx, current)
	if len(lineage) < 2 || len(lineage) > 4 || lineage[0].PID != current.process.pid || lineage[len(lineage)-1].PID != current.pane.PID {
		return ""
	}
	for _, shell := range lineage[1:] {
		if !maintenanceSystemShell(shell.PID) {
			return ""
		}
	}
	c, detail := readCodexMaintenance(ctx, current, r)
	if detail != "" || c.installID() != r.Install {
		return ""
	}
	running, ok := c.runningBinary(current, r)
	if !ok {
		return ""
	}
	defer func() { _ = running.Close() }()
	version := ""
	if c.standalone() {
		version, _ = c.standaloneRunningVersion(ctx, running)
	} else {
		version = c.version(ctx, running)
	}
	if version != r.Available || c.confirmAccount(ctx, running, current.process.profile, m.args.Monitor) != "" {
		return ""
	}
	state, ok := m.state.(interface {
		MonitorHarnessQuiet(context.Context, string, string, string, int64, time.Time) (bool, error)
		MonitorHarnessStateRetained(context.Context, string, string, string, int64, time.Time) (store.HarnessState, bool, error)
	})
	if !ok {
		return ""
	}
	created, began := current.session.Created.Unix(), time.Unix(0, r.StartedAt)
	s, found, err := state.MonitorHarnessStateRetained(ctx, current.session.Name, current.pane.ID, "codex", created, time.Now())
	if err != nil {
		return ""
	}
	if !found {
		// Nothing that projects to a state: only complete silence since
		// the receipt lets the open rollout stand in.
		if silent, err := state.MonitorHarnessQuiet(ctx, current.session.Name, current.pane.ID, "codex", created, began); err != nil || !silent {
			return ""
		}
		if codexOpenConversation(current.process.pid, current.process.profile) != resumed {
			return ""
		}
	} else if s.NativeID != r.Conversation || s.ProcessPID != current.process.pid || s.ProcessBirth != current.process.birth ||
		s.SessionStarted.Before(began) {
		return ""
	}
	if again, reason := m.locate(ctx, false); reason != "" || again.process != current.process || !again.pane.Same(current.pane) {
		return ""
	}
	return binding
}

// storedCodexResume answers a later attempt for a selection whose restart
// this Worker already confirmed: the receipt says "resumed" with the binding
// of the new process. Nothing is typed. The process in the pane must be
// exactly that one (the binding names pid and birth), in the same pane and
// installation, on the release of the receipt. The receipt is then saved for
// this attempt. Otherwise ok is false and the caller goes on as without it.
func (m *usageMaintenanceRun) storedCodexResume(ctx context.Context) (ops.UsageMaintenanceResult, bool) {
	r := m.receipt
	current, status := m.locate(ctx, false)
	if status != "" || m.check(ctx) != "" || maintenancePane(current) != r.Pane || r.Available == "" ||
		current.process.binding(current.session, current.pane, "codex") != r.NewBinding {
		return ops.UsageMaintenanceResult{}, false
	}
	c, detail := readCodexMaintenance(ctx, current, r)
	if detail != "" || c.installID() != r.Install || m.codexRunningVersion(ctx, c, current) != r.Available {
		return ops.UsageMaintenanceResult{}, false
	}
	next := r
	next.Attempt = m.args.AttemptID
	if m.check(ctx) != "" || !m.save(ctx, next) {
		return ops.UsageMaintenanceResult{}, false
	}
	return ops.UsageMaintenanceResult{Status: "resumed", Binding: r.NewBinding, RunningVersion: r.Available, AvailableVersion: r.Available}, true
}
