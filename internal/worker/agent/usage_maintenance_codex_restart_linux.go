//go:build linux && !android

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
	"golang.org/x/sys/unix"
)

// A verified restart of an ordinary interactive Codex of a managed monitor:
// Codex leaves with its own exit command and the interactive shell that
// started it runs the same verified launcher again, resuming the same
// conversation. Nothing is typed unless every check holds; a restart that
// cannot be confirmed is reported uncertain and never retried blindly.
const (
	// codexRestartIdle is the shortest time without lifecycle activity
	// (a turn start or end, a session start) before a restart.
	codexRestartIdle = 2 * time.Minute
	// codexRestartExit bounds the wait for Codex to leave after /quit.
	codexRestartExit = 5 * time.Second
	// codexRestartConfirm bounds the wait for the resumed conversation.
	codexRestartConfirm = 10 * time.Second
	// codexComposerPrompt is the prompt of Codex's editor row.
	codexComposerPrompt = "› "
)

type codexRestartHost interface {
	usageMonitorHost
	QuitUsageMonitor(context.Context, term.PaneRef, string, string, ops.Cursor, string) error
	ResumeUsageMonitorShell(context.Context, term.PaneRef, string, string, string) error
}

// codexRestartPlan is everything a restart needs, read from the verified
// process, its shell and the Worker's lifecycle evidence.
type codexRestartPlan struct {
	conversation string // the native conversation id (UUID)
	native       string // its grant-scoped digest in the lifecycle evidence
	line         string // the command line typed into the shell
	args         []string
	shell        term.PaneRef
	shellBirth   string
	cwd          string
}

// codexRestartQuiet is codexRestartIdle; tests shorten it.
var codexRestartQuiet = codexRestartIdle

var codexConversationID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// codexTypedValue is the only text allowed in a typed launch: no space,
// quote, shell expansion or control character.
var codexTypedValue = regexp.MustCompile(`^[A-Za-z0-9._/:=@+,-]+$`)

// codexRestartOptions keeps only the launch options the maintenance policy
// accepts (standaloneOrdinaryLaunchOptions) in a form that can be typed
// without quoting. A prompt, another subcommand or any other option refuses.
func codexRestartOptions(options []string) ([]string, bool) {
	if !standaloneOrdinaryLaunchOptions(append([]string{"codex"}, options...)) {
		return nil, false
	}
	out := []string{}
	for i := 0; i < len(options); i++ {
		arg := options[i]
		if arg == "--no-alt-screen" {
			out = append(out, arg)
			continue
		}
		flag, value, inline := strings.Cut(arg, "=")
		switch flag {
		case "-c", "--config", "-s", "--sandbox", "-m", "--model", "-a", "--ask-for-approval":
		default:
			return nil, false
		}
		if !inline {
			i++
			if i >= len(options) {
				return nil, false
			}
			value = options[i]
		}
		if !codexTypedValue.MatchString(value) {
			return nil, false
		}
		out = append(out, flag, value)
	}
	return out, true
}

// shellInteractive accepts a system shell started without a command.
func shellInteractive(args []string) bool {
	if len(args) == 0 {
		return false
	}
	for _, arg := range args[1:] {
		switch arg {
		case "-l", "-i", "--login", "-il", "-li":
		default:
			return false
		}
	}
	return true
}

func procCwd(pid int) string {
	dir := openOwnedProc(pid)
	if dir == nil {
		return ""
	}
	defer func() { _ = dir.Close() }()
	var buf [4096]byte
	n, err := unix.Readlinkat(int(dir.Fd()), "cwd", buf[:])
	if err != nil || n >= len(buf) {
		return ""
	}
	cwd := string(buf[:n])
	if !filepath.IsAbs(cwd) || filepath.Clean(cwd) != cwd || strings.HasSuffix(cwd, " (deleted)") {
		return ""
	}
	return cwd
}

// codexOpenConversation finds the conversation the process records: the one
// rollout file of its profile that it holds open.
func codexOpenConversation(pid int, profile string) string {
	dir := openOwnedProc(pid)
	if dir == nil {
		return ""
	}
	defer func() { _ = dir.Close() }()
	fds, err := os.ReadDir(filepath.Join(dir.Name(), "fd"))
	if err != nil || len(fds) > 4096 {
		return ""
	}
	found := ""
	for _, fd := range fds {
		target, err := os.Readlink(filepath.Join(dir.Name(), "fd", fd.Name()))
		if err != nil || !pathBelow(target, filepath.Join(profile, "sessions")) {
			continue
		}
		name, ok := strings.CutSuffix(filepath.Base(target), ".jsonl")
		if !ok || !strings.HasPrefix(name, "rollout-") || len(name) < 36 {
			continue
		}
		id := name[len(name)-36:]
		if !codexConversationID.MatchString(id) || found != "" && found != id {
			return ""
		}
		found = id
	}
	return found
}

// planCodexRestart verifies everything that does not need input: the shell
// that will remain, the conversation, the launch options and the idle
// lifecycle evidence. A false result types nothing.
func (m *usageMaintenanceRun) planCodexRestart(ctx context.Context, current monitorSession, launcher string) (codexRestartPlan, store.HarnessState, bool) {
	lineage := maintenanceForegroundLineage(ctx, current)
	if len(lineage) != 2 || lineage[1].PID != current.pane.PID || !maintenanceSystemShell(lineage[1].PID) ||
		lineage[1].Foreground() || !shellInteractive(lineage[1].Args) || lineage[0].PID != current.process.pid {
		return codexRestartPlan{}, store.HarnessState{}, false
	}
	shellBirth := agentdetect.ProcessBirth(lineage[1].PID)
	cwd := procCwd(current.process.pid)
	if shellBirth == "" || cwd == "" || procCwd(lineage[1].PID) != cwd {
		return codexRestartPlan{}, store.HarnessState{}, false
	}
	dir := openOwnedProc(current.process.pid)
	if dir == nil {
		return codexRestartPlan{}, store.HarnessState{}, false
	}
	args := procCommandArgs(dir)
	_ = dir.Close()
	if !ordinaryCodexArguments(args) {
		return codexRestartPlan{}, store.HarnessState{}, false
	}
	plan := codexRestartPlan{shellBirth: shellBirth, cwd: cwd,
		shell: term.PaneRef{ID: current.pane.ID, PID: lineage[1].PID, Command: filepath.Base(strings.TrimPrefix(lineage[1].Args[0], "-"))}}
	options := args[1:]
	if len(options) >= 2 && options[0] == "resume" {
		plan.conversation, options = options[1], options[2:]
	} else {
		plan.conversation = codexOpenConversation(current.process.pid, current.process.profile)
	}
	if !codexConversationID.MatchString(plan.conversation) {
		// Without the exact conversation a restart would lose it.
		return codexRestartPlan{}, store.HarnessState{}, false
	}
	typed, ok := codexRestartOptions(options)
	if !ok || !codexTypedValue.MatchString(launcher) || !filepath.IsAbs(launcher) {
		return codexRestartPlan{}, store.HarnessState{}, false
	}
	plan.args = append([]string{launcher, "resume", plan.conversation}, typed...)
	plan.line = strings.Join(plan.args, " ")
	plan.native = ops.UsageID("codex-thread", m.grant, plan.conversation)
	evidence, ok := m.codexIdleEvidence(ctx, current, plan.native)
	return plan, evidence, ok
}

// codexIdleEvidence requires the lifecycle evidence of the same process and
// conversation to show a finished turn, no wait and a quiet period.
func (m *usageMaintenanceRun) codexIdleEvidence(ctx context.Context, current monitorSession, native string) (store.HarnessState, bool) {
	now := time.Now()
	s, found, err := m.state.MonitorHarnessState(ctx, current.session.Name, current.pane.ID, "codex", current.session.Created.Unix(), now)
	if err != nil || !found || s.ProcessPID != current.process.pid || s.ProcessBirth != current.process.birth || s.NativeID != native ||
		s.State != ops.PaneStateStable || s.Reason != "" || s.PendingSchedules || s.LastEvent.IsZero() || now.Sub(s.LastEvent) < codexRestartQuiet {
		return store.HarnessState{}, false
	}
	return s, true
}

// codexMonitorComposer accepts only Codex's empty editor: the cursor right
// after the prompt on its row, with nothing after it but a dimmed
// placeholder. Any draft refuses.
func codexMonitorComposer(screen ops.Screen) (monitorComposer, bool) {
	c := screen.Cursor
	if c == nil || c.Row < 0 || c.Row >= len(screen.Lines) || len(screen.Lines) != screen.Height {
		return monitorComposer{}, false
	}
	line := screen.Lines[c.Row]
	rest, ok := strings.CutPrefix(line, codexComposerPrompt)
	start := utf8.RuneCountInString(codexComposerPrompt)
	if !ok || c.Col != start {
		return monitorComposer{}, false
	}
	if text := strings.TrimRight(rest, " "); text != "" {
		end := start + utf8.RuneCountInString(text)
		covered := start
		for _, span := range screen.Spans {
			if span.Line == c.Row && span.Dim && span.Start <= covered && span.End > covered {
				covered = span.End
			}
		}
		if covered < end {
			return monitorComposer{}, false
		}
	}
	for i, other := range screen.Lines {
		if i != c.Row && strings.HasPrefix(other, codexComposerPrompt) {
			return monitorComposer{}, false
		}
	}
	return monitorComposer{cursor: *c, digest: ops.UsageID("codex-monitor-composer", screen.Lines...), row: strings.TrimRight(line, " ")}, true
}

func (m *usageMaintenanceRun) codexComposer(ctx context.Context, current monitorSession) (monitorComposer, bool) {
	screen, err := m.host.UsageMonitorSnapshot(ctx, current.pane)
	if err != nil {
		return monitorComposer{}, false
	}
	composer, ok := codexMonitorComposer(screen)
	if !ok {
		return monitorComposer{}, false
	}
	class := m.executor.classify.Classify(ctx, agentdetect.Input{Command: current.pane.Command, PID: current.pane.PID, Screen: screen})
	return composer, class.Kind == ops.PaneKindAgentPrefix+"codex" && class.State == ops.PaneStateStable && !class.Background
}

// restartCodex is called after the installation holds a newer version than
// the running process. It returns the installed result unchanged when no
// verified restart is possible, and resumed only after the new process of
// the same conversation was confirmed.
func (m *usageMaintenanceRun) restartCodex(ctx context.Context, original monitorSession, c codexMaintenanceInstall, result ops.UsageMaintenanceResult) ops.UsageMaintenanceResult {
	host, ok := m.host.(codexRestartHost)
	holder, holds := m.state.(interface {
		HoldWrites(context.Context) (func(), error)
	})
	if !ok || !holds || !m.executor.monitorUnattended(ctx, original) || !host.UsageMonitorInputSupported() {
		return result
	}
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) < codexRestartExit+codexRestartConfirm+5*time.Second {
		return result
	}
	inst := codexHarnessInstallation(c, "")
	if inst.Skip != "" || c.installedVersion(ctx) != result.AvailableVersion {
		return result
	}
	// Like a context clear, typing requires a session that allows ordinary
	// input: the access map alone never opens an unshared console.
	shared := func(ctx context.Context, name string) bool {
		return m.check(ctx) == "" && m.executor.checkPolicy(ctx, ops.Target{SessionName: name}, true) == nil
	}
	plan, evidence, ok := m.planCodexRestart(ctx, original, inst.Launcher)
	if !ok || !shared(ctx, original.session.Name) {
		return result
	}
	unlock, err := m.executor.locks.Lock(ctx, PaneKey(original.pane.ID), 0)
	if err != nil {
		return result
	}
	defer unlock()
	verify := func() (monitorSession, monitorComposer, bool) {
		current, reason := m.locate(ctx, true)
		if reason != "" || current.process != original.process || !current.pane.Same(original.pane) || !m.executor.monitorUnattended(ctx, current) ||
			current.session.Name != original.session.Name || !shared(ctx, current.session.Name) {
			return monitorSession{}, monitorComposer{}, false
		}
		again, state, ok := m.planCodexRestart(ctx, current, inst.Launcher)
		if !ok || again.line != plan.line || again.shell != plan.shell || !sameEvidence(evidence, state) {
			return monitorSession{}, monitorComposer{}, false
		}
		composer, ok := m.codexComposer(ctx, current)
		if !ok || !host.ConfirmUsageMonitorIdle(ctx, current.pane, current.session.HostID, composer.cursor, composer.row) {
			return monitorSession{}, monitorComposer{}, false
		}
		return current, composer, true
	}
	current, composer, ok := verify()
	if !ok {
		return result
	}
	next := store.UsageMaintenanceReceipt{Revision: m.args.Revision, Attempt: m.args.AttemptID, Phase: "restarting", OldBinding: m.args.Monitor.Binding,
		Running: result.RunningVersion, Available: result.AvailableVersion, Install: c.installID(), Pane: maintenancePane(current),
		Conversation: plan.native, Executable: ops.UsageID("codex-restart-launch", plan.args...), StartedAt: time.Now().UnixNano()}
	if !m.save(ctx, next) {
		return result
	}
	refused := func() ops.UsageMaintenanceResult {
		next.Phase = "installed"
		if !m.save(ctx, next) {
			result.Status = "uncertain"
		}
		return result
	}
	checked, again, ok := verify()
	if !ok || again != composer || checked.process != current.process {
		return refused()
	}
	// Hold the store's write lock from the last evidence read through the
	// keys: a lifecycle event or a share change lands before (and refuses)
	// or after the keys.
	release, err := holder.HoldWrites(ctx)
	if err != nil {
		return refused()
	}
	if _, ok := m.codexIdleEvidence(ctx, checked, plan.native); !ok || !shared(ctx, checked.session.Name) {
		release()
		return refused()
	}
	err = host.QuitUsageMonitor(ctx, checked.pane, checked.session.HostID, checked.session.Name, again.cursor, again.row)
	release()
	if err != nil {
		if errors.Is(err, term.ErrPaneChanged) || errors.Is(err, term.ErrNotFound) {
			return refused()
		}
		result.Status = "uncertain"
		return result
	}
	// From here Codex may have left: anything unexpected is uncertain.
	result.Status = "uncertain"
	if !m.awaitCodexExit(ctx, checked, plan) {
		return result
	}
	release, err = holder.HoldWrites(ctx)
	if err != nil {
		return result
	}
	if !shared(ctx, checked.session.Name) || !shellWaiting(ctx, plan) {
		release()
		return result
	}
	sent := time.Now()
	err = host.ResumeUsageMonitorShell(ctx, plan.shell, checked.session.HostID, checked.session.Name, plan.line)
	release()
	if err != nil {
		return result
	}
	return m.confirmCodexResume(ctx, checked, plan, sent)
}

// awaitCodexExit waits until the Codex process is gone and its shell is
// the pane's foreground again.
func (m *usageMaintenanceRun) awaitCodexExit(ctx context.Context, original monitorSession, plan codexRestartPlan) bool {
	wait, stop := context.WithTimeout(ctx, codexRestartExit)
	defer stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		if agentdetect.ProcessBirth(original.process.pid) != original.process.birth && shellWaiting(wait, plan) {
			return true
		}
		select {
		case <-wait.Done():
			return false
		case <-tick.C:
		}
	}
}

// shellWaiting: the same interactive shell is the pane's foreground, in the
// same directory, with no child process left.
func shellWaiting(ctx context.Context, plan codexRestartPlan) bool {
	if agentdetect.ProcessBirth(plan.shell.PID) != plan.shellBirth || procCwd(plan.shell.PID) != plan.cwd {
		return false
	}
	lineage, err := (agentdetect.ProcSource{Root: procRoot}).Ancestors(ctx, plan.shell.PID, plan.shell.PID)
	if err != nil || len(lineage) != 1 || !lineage[0].Foreground() || !lineage[0].Running() || !shellInteractive(lineage[0].Args) {
		return false
	}
	pid := strconv.Itoa(plan.shell.PID)
	children, err := os.ReadFile(filepath.Join(procRoot, pid, "task", pid, "children"))
	return err == nil && strings.TrimSpace(string(children)) == ""
}

// confirmCodexResume accepts only the new process of the same verified
// launcher and options in the same pane, on the installed version, whose
// lifecycle evidence started the same conversation after the keys.
func (m *usageMaintenanceRun) confirmCodexResume(ctx context.Context, original monitorSession, plan codexRestartPlan, sent time.Time) ops.UsageMaintenanceResult {
	r := m.receipt
	result := ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: r.Running, AvailableVersion: r.Available}
	observe, stop := context.WithTimeout(ctx, codexRestartConfirm)
	defer stop()
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for observe.Err() == nil && m.check(observe) == "" {
		if binding := m.resumedCodexBinding(observe, original, plan, sent); binding != "" {
			r.Phase, r.NewBinding = "resumed", binding
			if m.save(observe, r) {
				return ops.UsageMaintenanceResult{Status: "resumed", Binding: binding, RunningVersion: r.Available, AvailableVersion: r.Available}
			}
			return result
		}
		select {
		case <-observe.Done():
			return result
		case <-tick.C:
		}
	}
	return result
}

func (m *usageMaintenanceRun) resumedCodexBinding(ctx context.Context, original monitorSession, plan codexRestartPlan, sent time.Time) string {
	current, reason := m.locate(ctx, false)
	if reason != "" || current.process.pid == original.process.pid || maintenancePane(current) != m.receipt.Pane {
		return ""
	}
	dir := openOwnedProc(current.process.pid)
	if dir == nil {
		return ""
	}
	args := procCommandArgs(dir)
	_ = dir.Close()
	if strings.Join(args, "\x00") != strings.Join(plan.args, "\x00") || procCwd(current.process.pid) != plan.cwd {
		return ""
	}
	lineage := maintenanceForegroundLineage(ctx, current)
	if len(lineage) != 2 || lineage[1].PID != plan.shell.PID || agentdetect.ProcessBirth(plan.shell.PID) != plan.shellBirth {
		return ""
	}
	c, detail := readCodexMaintenance(ctx, current, m.receipt)
	if detail != "" || c.installID() != m.receipt.Install {
		return ""
	}
	running, ok := c.runningBinary(current, m.receipt)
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
	if version != m.receipt.Available {
		return ""
	}
	s, found, err := m.state.MonitorHarnessState(ctx, current.session.Name, current.pane.ID, "codex", current.session.Created.Unix(), time.Now())
	if err != nil || !found || s.NativeID != plan.native || s.ProcessPID != current.process.pid || s.ProcessBirth != current.process.birth ||
		s.SessionStarted.Before(sent) {
		return ""
	}
	return current.process.binding(current.session, current.pane, "codex")
}
