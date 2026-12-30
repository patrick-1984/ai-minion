//go:build linux && !android

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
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
	// harnessRestartLeast is the time a request must leave for the exit when
	// it starts. Once the harness was asked to leave, the Worker takes the
	// time it needs (finishing).
	harnessRestartLeast = 5 * time.Second
	// codexRestartConfirm bounds the wait for the resumed conversation.
	codexRestartConfirm = 10 * time.Second
	// harnessRespawnConfirmMin is the least time a request must leave for
	// the confirmation after tmux ran the pane's start command again.
	harnessRespawnConfirmMin = 25 * time.Second
	// codexComposerPrompt is the prompt of Codex's editor row.
	codexComposerPrompt = "› "
)

type codexRestartHost interface {
	usageMonitorHost
	QuitUsageMonitor(context.Context, term.PaneRef, string, string, ops.Cursor, string) error
	ResumeUsageMonitorShell(context.Context, term.PaneRef, string, string, string) error
	EmptyUsageMonitorShell(context.Context, term.PaneRef, string, string) error
	UsageMonitorStart(context.Context, term.PaneRef) (string, string, bool)
	RespawnUsageMonitor(context.Context, term.PaneRef, string, string, string, string) error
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
	// respawn: tmux starts the pane's own start command again in startDir.
	respawn  bool
	start    string
	startDir string
	// startAs is the start command tmux runs instead, resuming the held
	// conversation in place of the one the pane's own start command names;
	// nil when that is the held one.
	startAs []string
	// fresh: the pane's start script started Codex without a conversation;
	// line is its own invocation with "resume <id>", typed into the shell
	// the script execs afterwards. options are the launch options of the
	// running Codex, with what the user's shell setup added.
	fresh   bool
	options []string
	// proven is the installed standalone executable whose release signature
	// was verified before Codex was asked to leave.
	proven os.FileInfo
}

// codexBeforeFinalCheck runs, in tests only, between the verification and
// the final check under the store write lock.
var codexBeforeFinalCheck func()

// harnessRespawnConfirm bounds the confirmation after tmux ran the pane's
// start command again. Such a command can prepare an environment or wait
// for a service first (a workbench start does), so the harness appears much
// later than after a restart in place. Tests shorten it.
var harnessRespawnConfirm = 60 * time.Second

// respawnConfirmWindow is harnessRespawnConfirm within what the request
// still allows: a Hub that grants less time gets a shorter window, never
// less than the request was checked for before the keys.
func respawnConfirmWindow(ctx context.Context) time.Duration {
	window := harnessRespawnConfirm
	if deadline, ok := ctx.Deadline(); ok {
		window = min(window, time.Until(deadline)-3*time.Second)
	}
	return max(window, min(harnessRespawnConfirm, harnessRespawnConfirmMin))
}

// harnessRestartExit bounds the wait for a harness to leave after its exit
// command. It ends its own work first (the hooks for the end of a session, a
// busy host): giving up early would leave the terminal at a shell that nothing
// starts again. Tests shorten it.
var harnessRestartExit = 30 * time.Second

// harnessShellReady bounds the wait, once the harness left, for what it
// leaves in the terminal: the end of a start script, a login shell that first
// reads its profile. Tests shorten it.
var harnessShellReady = 10 * time.Second

// harnessExitWait follows an exit command: the returned function reports
// whether there is still time to wait, first for the process to leave and then
// for its shell.
func harnessExitWait(p monitorProcess) (more func() bool) {
	left, until := false, time.Now().Add(harnessRestartExit)
	return func() bool {
		if !left && agentdetect.ProcessBirth(p.pid) != p.birth {
			left, until = true, time.Now().Add(harnessShellReady)
		}
		return time.Now().Before(until)
	}
}

// codexRestartQuiet is codexRestartIdle; tests shorten it.
var codexRestartQuiet = codexRestartIdle

var codexConversationID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// codexRestartOptions keeps only the launch options the maintenance policy
// accepts (standaloneOrdinaryLaunchOptions) in a form that can be typed
// as literal words (term.LiteralWord). A prompt,
// another subcommand or any other option refuses.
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
		if _, ok := term.LiteralWord(value); !ok {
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

// Why a restart is not possible: restartLater when the session is not idle
// or not verifiable now; any other value is a code of
// ops.UsageMaintenanceRestartReasons: the launch cannot be repeated and
// the update waits for the owner's next start.
const restartLater = "later"

// planCodexRestart verifies everything that does not need input: how the
// launch can be repeated, the conversation and the idle lifecycle evidence.
// Two shapes qualify. An interactive shell that started Codex as its own
// job types the verified launcher again; a pane whose own start command (a
// system shell -c string) resumes a conversation is started again by tmux,
// for the conversation Codex holds. A non-empty reason types nothing.
func (m *usageMaintenanceRun) planCodexRestart(ctx context.Context, current monitorSession, launcher string) (codexRestartPlan, store.HarnessState, string) {
	refuse := func(reason string) (codexRestartPlan, store.HarnessState, string) {
		return codexRestartPlan{}, store.HarnessState{}, reason
	}
	host, _ := m.host.(codexRestartHost)
	if host == nil {
		return refuse("terminal")
	}
	lineage := maintenanceForegroundLineage(ctx, current)
	if len(lineage) == 1 && lineage[0].PID == current.process.pid && lineage[0].PID == current.pane.PID {
		return refuse("no_shell")
	}
	if len(lineage) < 2 || lineage[0].PID != current.process.pid || lineage[len(lineage)-1].PID != current.pane.PID {
		return refuse("lineage")
	}
	for _, shell := range lineage[1:] {
		if !maintenanceSystemShell(shell.PID) {
			return refuse("lineage")
		}
	}
	paneProc := lineage[len(lineage)-1]
	shellBirth := agentdetect.ProcessBirth(paneProc.PID)
	cwd := procCwd(current.process.pid)
	dir := openOwnedProc(current.process.pid)
	if dir == nil || shellBirth == "" || cwd == "" {
		if dir != nil {
			_ = dir.Close()
		}
		return refuse(restartLater)
	}
	args := procCommandArgs(dir)
	_ = dir.Close()
	if len(args) == 0 {
		return refuse(restartLater)
	}
	if !ordinaryCodexArguments(args) {
		// Another subcommand or a remote connection.
		return refuse(codexOptionsReason(args[1:]))
	}
	plan := codexRestartPlan{shellBirth: shellBirth, cwd: cwd,
		shell: term.PaneRef{ID: current.pane.ID, PID: paneProc.PID, Command: filepath.Base(strings.TrimPrefix(paneProc.Args[0], "-"))}}
	resumed, options, ok := parseCodexResume(args)
	if !ok {
		return refuse(codexResumeReason(args))
	}
	// The conversation the process holds decides, whatever started Codex and
	// whatever its command line resumed: the two differ after /new, /clear or
	// /resume in Codex. The lifecycle evidence is compared with this one
	// (codexIdleEvidence).
	plan.conversation = codexOpenConversation(current.process.pid, current.process.profile)
	if resumed != "" && plan.conversation == "" {
		// None is open (a new conversation before its first message) or more
		// than one: the resumed one may be the one the user left.
		return refuse("wait_conversation")
	}
	switch {
	case len(lineage) == 2 && !paneProc.Foreground() && shellInteractive(paneProc.Args):
		typed, ok := codexRestartOptions(options)
		if reason := interactiveRestartReason(options, ok, launcher, procCwd(paneProc.PID) == cwd,
			func() bool { return shellGivesProfile(paneProc.PID, current.process) }, plan.conversation); reason != "" {
			return refuse(reason)
		}
		if !promptShell(plan.shell.Command) {
			return refuse("wait_start_shape")
		}
		plan.args = append([]string{launcher, "resume", plan.conversation}, typed...)
		// Every word was checked above; the terminal host checks the line
		// with the same function, so it cannot refuse it after /quit.
		if plan.line, ok = term.LiteralLine(plan.args); !ok {
			return refuse("launcher")
		}
	case len(paneProc.Args) == 3 && paneProc.Args[1] == "-c" && resumed == "":
		// Started fresh by the pane's start script: the user's own shell
		// runs the script's invocation again, resuming the conversation.
		start, _, startOK := host.UsageMonitorStart(ctx, current.pane)
		if reason := startCommandReason(start, startOK, paneProc.Args); reason != "" {
			return refuse(reason)
		}
		switch {
		case !lineage[0].Foreground():
			return refuse("lineage")
		case procCwd(paneProc.PID) != cwd:
			return refuse("directory")
		}
		invocation, shell, ok := freshStartInvocation(paneProc.Args[2], "codex")
		if !ok {
			return refuse(startScriptReason(paneProc.Args[2], "codex", "", nil))
		}
		if !promptShell(shell) {
			return refuse("wait_start_shape")
		}
		if _, ok := codexRestartOptions(invocation[1:]); !ok {
			return refuse(codexOptionsReason(invocation[1:]))
		}
		if !codexNoPositional(args) {
			// A prompt added by the user's shell would be submitted again.
			return refuse("prompt")
		}
		if _, ok := term.LiteralLine(invocation); !ok {
			return refuse("start_not_plain")
		}
		if plan.conversation == "" {
			return refuse("conversation")
		}
		plan.fresh, plan.options = true, options
		plan.shell.Command = shell
		// The script's options stay before the subcommand, where the
		// original launch had them.
		plan.args = append(append([]string{invocation[0]}, invocation[1:]...), "resume", plan.conversation)
		plan.line, _ = term.LiteralLine(plan.args)
	case len(paneProc.Args) == 3 && paneProc.Args[1] == "-c" && paneProc.Foreground():
		if resumed == "" {
			return refuse("conversation")
		}
		wrapped, reason := wrappedPane(ctx, current, "codex", resumed, codexResumeOf)
		if reason != "" {
			return refuse(reason)
		}
		// Before Codex is asked to leave: the start command that brings it
		// back on the held conversation, as the terminal host will take it.
		startAs, ok := wrapped.resuming("codex", plan.conversation, codexResumeOf)
		if !ok {
			return refuse("wait_start_command")
		}
		checker, ok := m.host.(paneRespawnChecker)
		if ok && startAs != nil {
			_, ok = m.host.(paneReplaceHost)
		}
		if !ok || checker.CheckRespawnUsageMonitor(ctx, wrapped.pane, current.session.HostID, current.session.Name, wrapped.start, wrapped.dir, startAs) != nil {
			return refuse("wait_terminal")
		}
		plan.respawn, plan.start, plan.startDir, plan.startAs = true, wrapped.start, wrapped.dir, startAs
		plan.args = slices.Clone(args)
		plan.args[slices.Index(args, resumed)] = plan.conversation
	default:
		return refuse("lineage")
	}
	if shellRunsMore(lineage) {
		return refuse("wait_activity")
	}
	plan.native = ops.UsageID("codex-thread", m.grant, plan.conversation)
	evidence, wait := m.codexIdleEvidence(ctx, current, plan.native, plan.conversation)
	return plan, evidence, wait
}

// promptShell: a shell whose line editor shows that it is at its prompt
// (codexShellReady). Below any other one Codex would leave and not come back.
func promptShell(shell string) bool { return shell == "bash" || shell == "zsh" }

// interactiveRestartReason names the first check of the interactive-shell
// shape that refuses: the options (optionsOK from codexRestartOptions),
// the launcher path, the shell's directory, its profile (asked last, it
// reads the shell's environment) and the exact conversation. "" accepts.
func interactiveRestartReason(options []string, optionsOK bool, launcher string, sameDir bool, sameProfile func() bool, conversation string) string {
	switch {
	case !optionsOK:
		return codexOptionsReason(options)
	case !literal(launcher) || !filepath.IsAbs(launcher):
		return "launcher"
	case !sameDir:
		return "directory"
	case !sameProfile():
		return "profile"
	case !codexConversationID.MatchString(conversation):
		// Without the exact conversation a restart would lose it.
		return "conversation"
	}
	return ""
}

// codexResumeReason names why a resume command line cannot be repeated.
func codexResumeReason(args []string) string {
	at := slices.Index(args, "resume")
	if at < 0 {
		return "prompt"
	}
	positional := false
	for i := at + 1; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			return "prompt"
		case strings.HasPrefix(arg, "-"):
			if at > 1 {
				return "options_around"
			}
			if flag, _, inline := strings.Cut(arg, "="); codexValueFlag(flag) && !inline {
				i++
			}
		default:
			positional = true
		}
	}
	if !positional {
		// "codex resume" without an id opens the picker.
		return "conversation"
	}
	return "prompt"
}

// codexOptionsReason names the first launch argument that cannot be typed
// again: a prompt, an option Minion does not retype, or a value it cannot
// type. Only the option's name is reported, never its value.
func codexOptionsReason(options []string) string {
	for i := 0; i < len(options); i++ {
		arg := options[i]
		if arg == "--no-alt-screen" {
			continue
		}
		if arg == "--" || !strings.HasPrefix(arg, "-") {
			return "prompt"
		}
		flag, value, inline := strings.Cut(arg, "=")
		switch flag {
		case "-c", "--config", "-s", "--sandbox", "-m", "--model", "-a", "--ask-for-approval":
		default:
			return "option:" + reasonOptionName(flag)
		}
		if !inline {
			i++
			if i >= len(options) {
				return "prompt"
			}
			value = options[i]
		}
		if !literal(value) ||
			!standaloneOrdinaryLaunchOptions([]string{"codex", flag, value}) {
			return "value:" + flag
		}
	}
	return "prompt"
}

// reasonOptionName keeps an option name that a reason may carry, or a
// neutral one.
func reasonOptionName(flag string) string {
	if ops.ValidRestartReason("option:" + flag) {
		return flag
	}
	return "--option"
}

// shellGivesProfile: a command typed into the shell runs with the same home
// and Codex profile as the running Codex. A command-scoped CODEX_HOME or
// HOME on the original launch would make the resume use another profile.
func shellGivesProfile(shell int, p monitorProcess) bool {
	dir := openOwnedProc(shell)
	if dir == nil {
		return false
	}
	defer func() { _ = dir.Close() }()
	raw, ok := readProcFile(dir, "environ", processEnvLimit)
	return ok && procEnvValue(raw, "HOME") == p.processHome && sessionUsageProfile("codex", filterProcessEnv(raw)) == p.profile
}

// parseCodexResume reads "codex resume [options] <uuid> [options]": exactly
// one positional argument, the conversation id. A launch without resume
// has no id and its arguments are all options.
func parseCodexResume(args []string) (string, []string, bool) {
	if len(args) == 0 {
		// The process ended before its command line was read.
		return "", nil, false
	}
	// Global options may come before the subcommand.
	at := 1
	for at < len(args) && args[at] != "resume" {
		if !strings.HasPrefix(args[at], "-") || args[at] == "--" {
			return "", args[1:], true
		}
		flag, _, inline := strings.Cut(args[at], "=")
		if codexValueFlag(flag) && !inline {
			at++
		}
		at++
	}
	if at >= len(args) {
		return "", args[1:], true
	}
	id := ""
	options := append([]string(nil), args[1:at]...)
	rest := args[at+1:]
	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		switch {
		case arg == "--":
			return "", nil, false
		case strings.HasPrefix(arg, "-"):
			options = append(options, arg)
			flag, _, inline := strings.Cut(arg, "=")
			if codexValueFlag(flag) && !inline {
				i++
				if i >= len(rest) {
					return "", nil, false
				}
				options = append(options, rest[i])
			}
		case id == "" && codexConversationID.MatchString(arg):
			id = arg
		default:
			return "", nil, false
		}
	}
	if at > 1 && len(options) > at-1 {
		// Options both before and after resume cannot be rebuilt in
		// their places; a restart would leave Codex refusing them.
		return "", nil, false
	}
	return id, options, id != ""
}

// codexIdleEvidence requires the lifecycle evidence of the same process and
// conversation to show a finished turn, no wait and a quiet period.
//
// A session left alone has no such evidence: lifecycle events are kept for
// a limited time only. When the pane recorded no event at all for
// store.UsageMonitorStateAge, the conversation the process holds open (its
// rollout file) stands in for it; the screen and editor checks of the
// restart, which never depend on the evidence, show that Codex is at rest.
// The answer is "" or the waiting reason.
func (m *usageMaintenanceRun) codexIdleEvidence(ctx context.Context, current monitorSession, native, conversation string) (store.HarnessState, string) {
	now := time.Now()
	s, found, err := m.state.MonitorHarnessState(ctx, current.session.Name, current.pane.ID, "codex", current.session.Created.Unix(), now)
	if err != nil {
		return store.HarnessState{}, restartLater
	}
	if !found {
		held := native
		if conversation == "" {
			held = ""
		}
		if wait := m.leftAlone(ctx, current, "codex", held, now); wait != "" {
			return store.HarnessState{}, wait
		}
		if conversation == "" || codexOpenConversation(current.process.pid, current.process.profile) != conversation {
			return store.HarnessState{}, "wait_conversation"
		}
		return store.HarnessState{}, ""
	}
	if s.ProcessPID != current.process.pid || s.ProcessBirth != current.process.birth || s.NativeID != native {
		return store.HarnessState{}, "wait_conversation"
	}
	if s.State != ops.PaneStateStable || s.Reason != "" || s.PendingSchedules || s.LastEvent.IsZero() || now.Sub(s.LastEvent) < codexRestartQuiet {
		return store.HarnessState{}, "wait_activity"
	}
	return s, ""
}

// restartAloneAfter is how long a session must have recorded no lifecycle
// event, and its process must have lived, before the conversation the
// process holds stands in for lifecycle evidence. Tests shorten it.
var restartAloneAfter = store.UsageMonitorStateAge

// leftAlone reports "" when the pane of this process recorded no lifecycle
// event for restartAloneAfter, the process is at least that old (a process
// started a moment ago has had no time to report anything), and no older
// event still kept left work open for this process, in the conversation it
// holds where that is known. Otherwise it is the waiting reason.
func (m *usageMaintenanceRun) leftAlone(ctx context.Context, current monitorSession, harness, held string, now time.Time) string {
	state, ok := m.state.(interface {
		MonitorHarnessQuiet(context.Context, string, string, string, int64, time.Time) (bool, error)
		MonitorHarnessStateRetained(context.Context, string, string, string, string, int64, time.Time) (store.HarnessState, bool, error)
	})
	if !ok {
		return "wait_activity"
	}
	if age, ok := processAge(current.process.pid); !ok || age < restartAloneAfter || agentdetect.ProcessBirth(current.process.pid) != current.process.birth {
		return "wait_activity"
	}
	created := current.session.Created.Unix()
	if silent, err := state.MonitorHarnessQuiet(ctx, current.session.Name, current.pane.ID, harness, created, now.Add(-restartAloneAfter)); err != nil || !silent {
		return "wait_activity"
	}
	old, found, err := state.MonitorHarnessStateRetained(ctx, current.session.Name, current.pane.ID, harness, held, created, now)
	if err != nil {
		return "wait_activity"
	}
	if found && old.ProcessPID == current.process.pid && old.ProcessBirth == current.process.birth &&
		(old.State != ops.PaneStateStable || old.Reason != "" || old.PendingSchedules) {
		// A wake-up scheduled hours ahead, a dialog or an unfinished turn.
		return "wait_activity"
	}
	return ""
}

// processAge is how long ago the process started, from its start time in
// clock ticks since boot (100 per second on Linux) and the uptime.
func processAge(pid int) (time.Duration, bool) {
	stat, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, false
	}
	i := strings.LastIndexByte(string(stat), ')')
	if i < 0 {
		return 0, false
	}
	fields := strings.Fields(string(stat)[i+1:])
	if len(fields) <= 19 {
		return 0, false
	}
	ticks, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0, false
	}
	raw, err := os.ReadFile(filepath.Join(procRoot, "uptime"))
	if err != nil {
		return 0, false
	}
	up, err := strconv.ParseFloat(strings.Fields(string(raw) + " x")[0], 64)
	if err != nil {
		return 0, false
	}
	age := time.Duration((up - float64(ticks)/100) * float64(time.Second))
	return age, age >= 0
}

// restartWaits: the restart is possible and waits (restartLater or a
// waiting reason of ops.UsageMaintenanceWaitReasons).
func restartWaits(reason string) bool {
	return reason == restartLater || ops.ValidWaitReason(reason)
}

// waiting reports an installed update whose restart waits, with the
// reason a newer Hub shows.
func (m *usageMaintenanceRun) waiting(result ops.UsageMaintenanceResult, reason string) ops.UsageMaintenanceResult {
	if result.Status == "installed" && result.Detail == "" && ops.ValidWaitReason(reason) {
		result.Reason = reason
	}
	return result
}

// codexMonitorComposer accepts only Codex's empty editor: the cursor right
// after the prompt on its row, with nothing after it but a dimmed
// placeholder. Any draft refuses. The placeholder's words do not count: they
// change between releases and within one ("Ask Codex to do anything" becomes
// "Ask a follow-up question" once the conversation has a turn, in 0.178 and
// 0.180). Codex dims nothing else in the editor; were it a draft after all,
// QuitUsageMonitor submits nothing, because the row does not read exactly
// the exit command.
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
	// placeholder: the editor row shows only dimmed text. Codex draws its
	// placeholder only while the whole editor is empty, so no further row
	// can belong to a draft.
	placeholder := false
	if text := strings.TrimRight(rest, " "); text != "" {
		placeholder = true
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
	// Earlier user messages in the transcript also start with the prompt;
	// only a row identical to the editor row would be ambiguous.
	for i, other := range screen.Lines {
		if i != c.Row && strings.TrimRight(other, " ") == strings.TrimRight(line, " ") {
			return monitorComposer{}, false
		}
	}
	// The editor's further rows (a multiline draft) must be empty up to
	// the rule or footer hint below it; without one, refuse.
	footer, hint, first := false, false, true
	for i := c.Row + 1; i < len(screen.Lines) && i <= c.Row+4; i++ {
		row := strings.TrimSpace(screen.Lines[i])
		if row == "" {
			continue
		}
		if first {
			// Codex draws a rule under the editor. Any other text directly
			// under the editor row is a draft's next row.
			first = false
			footer = strings.Trim(row, "─") == ""
			if i == c.Row+1 && !footer {
				placeholder = false
			}
		}
		hint = hint || strings.Contains(row, "? for shortcuts") || strings.HasSuffix(row, "? shortcuts") ||
			codexStatusRow.MatchString(strings.TrimRight(screen.Lines[i], " "))
	}
	// Without the rule (a layout with the status row and the hint only) the
	// editor qualifies by a placeholder, an empty row under it and Codex's
	// own footer: the status row or the hint, which can be missing or
	// shortened.
	if !footer && (!placeholder || !hint) {
		return monitorComposer{}, false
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

// codexQuitCommand is Codex's exit command as the Worker types it
// (QuitUsageMonitor).
const codexQuitCommand = "/quit"

// codexQuitPopup is the row of Codex's own command list for the exit
// command, which Codex shows while the editor holds it: the command, two or
// more spaces and its description (measured with Codex 0.180: "› /quit  exit
// Codex").
var codexQuitPopup = regexp.MustCompile(`^` + regexp.QuoteMeta(codexComposerPrompt+codexQuitCommand) + ` {2,}\S`)

// codexQuitLeft is the Worker's exit command found in Codex's editor: the
// cursor, the editor row that holds the command, and whether a line break
// follows it.
type codexQuitLeft struct {
	cursor    ops.Cursor
	row       string
	lineBreak bool
}

// codexQuitDraft accepts a Codex editor that holds exactly the Worker's exit
// command and nothing else, in one of two shapes. The command alone: the
// editor row is the prompt and the command with the cursor right after it,
// and Codex's own command row for it stands directly above the editor row or
// one rule row above it. The command and a line break (Worker v0.35.34 and
// v0.35.35 sent the command and Enter in one burst, which Codex reads as a
// paste, so the Enter became a line break; measured with Codex 0.178 and
// 0.180, which then show no command row): the editor row is the prompt and
// the command, the row directly below it holds only blanks and the cursor at
// the start of the editor's text, and nothing around these two rows can
// belong to the editor (codexEditorBounds): Codex's rules directly above and
// below them, or, without rules, an empty row above and only empty rows down
// to the status row; a further row of text, or text after the command,
// refuses. In
// both, no other row of the screen reads the same as the editor row. A rule
// under the editor may follow or not.
func codexQuitDraft(screen ops.Screen) (codexQuitLeft, bool) {
	c := screen.Cursor
	if c == nil || c.Row < 1 || c.Row >= len(screen.Lines) || len(screen.Lines) != screen.Height {
		return codexQuitLeft{}, false
	}
	command, start := codexComposerPrompt+codexQuitCommand, utf8.RuneCountInString(codexComposerPrompt)
	rule := func(i int) bool {
		row := strings.TrimSpace(screen.Lines[i])
		return row != "" && strings.Trim(row, "─") == ""
	}
	left := codexQuitLeft{cursor: *c, row: command}
	editor := c.Row
	switch {
	case strings.TrimRight(screen.Lines[c.Row], " ") == command && c.Col == start+len(codexQuitCommand):
		above := c.Row - 1
		if rule(above) {
			above--
		}
		if above < 0 || !codexQuitPopup.MatchString(screen.Lines[above]) {
			return codexQuitLeft{}, false
		}
	case c.Row >= 2 && c.Row+1 < len(screen.Lines) && strings.TrimRight(screen.Lines[c.Row-1], " ") == command &&
		strings.TrimSpace(screen.Lines[c.Row]) == "" && c.Col == start && codexEditorBounds(screen, c.Row-2, c.Row+1, rule):
		editor, left.lineBreak = c.Row-1, true
	default:
		return codexQuitLeft{}, false
	}
	for i, other := range screen.Lines {
		if i != editor && strings.TrimRight(other, " ") == command {
			return codexQuitLeft{}, false
		}
	}
	return left, true
}

// codexStatusRow is Codex's status row under the editor in its layout
// without rules: the model, optionally its name, and the reasoning effort
// (measured: "  GPT-6.1 Terra low   ~/code/wb-6   watcher-codex", "  GPT-6.3
// Astra medium · ...").
var codexStatusRow = regexp.MustCompile(`^  (?:GPT|gpt|codex|o[0-9])[^ ]* (?:[^ ]+ )?(?:minimal|low|medium|high|xhigh)(?: |$)`)

// codexEditorBounds reports whether nothing next to an editor of two rows
// can belong to it: the row above (above) and the row below (below) are
// Codex's rules, or, in the layout without rules, the row above is empty
// and below it there are only empty rows up to the status row.
func codexEditorBounds(screen ops.Screen, above, below int, rule func(int) bool) bool {
	if rule(above) {
		return rule(below)
	}
	if strings.TrimSpace(screen.Lines[above]) != "" {
		return false
	}
	for i := below; i < len(screen.Lines); i++ {
		switch row := strings.TrimRight(screen.Lines[i], " "); {
		case row == "":
		case codexStatusRow.MatchString(row):
			return i > below
		default:
			return false
		}
	}
	return false
}

// codexQuitLeftover reports whether this Worker's own receipt shows that an
// earlier attempt may have typed the exit command into exactly this Codex
// process and never saw it leave. The receipt is the one a restart wrote
// right before its keys ("restarting", which a refused key sets back to
// "installed"), for this conversation in this pane, never confirmed (no new
// binding): it still says "restarting", or a later attempt found the very
// process of its old binding still running the old release and set it back
// to "installed" with Rearmed. The old binding names the Codex process by
// its pid and birth and the pane process by its pid; nothing else of the
// earlier attempt is kept.
func (m *usageMaintenanceRun) codexQuitLeftover(current monitorSession, plan codexRestartPlan) bool {
	r := m.receipt
	binding := current.process.binding(current.session, current.pane, "codex")
	return binding != "" && r.OldBinding == binding && r.NewBinding == "" && r.Pane == maintenancePane(current) &&
		r.Conversation != "" && r.Conversation == plan.native && r.Executable != "" &&
		(r.Phase == "restarting" || r.Phase == "installed" && r.Rearmed)
}

// codexQuitRemover takes the Worker's own exit command out of Codex's
// editor (tmux.Host.RemoveUsageMonitorQuit).
type codexQuitRemover interface {
	RemoveUsageMonitorQuit(context.Context, term.PaneRef, string, string, ops.Cursor, string, bool) error
}

// removeOwnCodexQuit takes out of the editor an exit command that an earlier
// attempt of this Worker typed and whose Enter Codex never took as such
// (Worker v0.35.34 and v0.35.35 sent both in one burst, which Codex reads as
// a paste: the command stayed, with a line break after it): every later
// restart waited for an editor with text. It runs only
// where the restart waits for nothing but the editor, the editor holds
// exactly that command (codexQuitDraft) and the receipt shows it was this
// Worker's (codexQuitLeftover). The same command typed by a person, or any
// other text, stays. The keys are sent under the store's write lock, for the
// verified process of a session that is unattended and allows ordinary
// input, under the guard of the exit command itself. It reports whether the
// keys were sent.
func (m *usageMaintenanceRun) removeOwnCodexQuit(ctx context.Context, holder interface {
	HoldWrites(context.Context) (func(), error)
}, original monitorSession, plan codexRestartPlan, shared func(context.Context, string) bool) bool {
	remover, ok := m.host.(codexQuitRemover)
	if !ok || !m.codexQuitLeftover(original, plan) {
		return false
	}
	release, err := holder.HoldWrites(ctx)
	if err != nil {
		return false
	}
	defer release()
	current, reason := m.locate(ctx, true)
	if reason != "" || current.process != original.process || !current.pane.Same(original.pane) || current.session.Name != original.session.Name ||
		agentdetect.ProcessBirth(current.process.pid) != current.process.birth || !m.executor.monitorUnattended(ctx, current) ||
		!shared(ctx, current.session.Name) || !m.codexQuitLeftover(current, plan) {
		return false
	}
	screen, err := m.host.UsageMonitorSnapshot(ctx, current.pane)
	if err != nil {
		return false
	}
	left, ok := codexQuitDraft(screen)
	if !ok {
		return false
	}
	if class := m.executor.classify.Classify(ctx, agentdetect.Input{Command: current.pane.Command, PID: current.pane.PID, Screen: screen}); class.Kind != ops.PaneKindAgentPrefix+"codex" {
		return false
	}
	// The terminal host's guard checks the editor row and the cursor in the
	// tmux command queue, not the rows around them: the whole editor is read
	// once more right before the keys, under the same lock.
	if screen, err = m.host.UsageMonitorSnapshot(ctx, current.pane); err != nil {
		return false
	}
	if again, ok := codexQuitDraft(screen); !ok || again != left {
		return false
	}
	return remover.RemoveUsageMonitorQuit(ctx, current.pane, current.session.HostID, current.session.Name, left.cursor, left.row, left.lineBreak) == nil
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
	if !ok || !host.UsageMonitorInputSupported() {
		// This terminal host cannot type into the session.
		return m.manualRestart(result, "terminal")
	}
	if !holds {
		return result
	}
	if !m.executor.monitorUnattended(ctx, original) {
		return m.waiting(result, "wait_typing")
	}
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) < harnessRestartLeast+codexRestartConfirm+5*time.Second {
		return result
	}
	inst := codexHarnessInstallation(c, "")
	// Read before the verification: a file that changes after this is no
	// longer the proven one.
	proven := c.installedFile(result.AvailableVersion)
	if inst.Skip != "" || c.installedVersion(ctx) != result.AvailableVersion ||
		inst.Verify == nil || !inst.Verify(ctx, result.AvailableVersion) {
		// Only a verified installation is worth a restart.
		return result
	}
	// Like a context clear, typing requires a session that allows ordinary
	// input: the access map alone never opens an unshared console.
	shared := func(ctx context.Context, name string) bool {
		return m.check(ctx) == "" && m.executor.checkPolicy(ctx, ops.Target{SessionName: name}, true) == nil
	}
	plan, evidence, reason := m.planCodexRestart(ctx, original, inst.Launcher)
	if reason != "" && !restartWaits(reason) {
		// The update waits for the owner's next start of Codex; the reason
		// says which check refused the restart.
		return m.manualRestart(result, reason)
	}
	if reason != "" {
		return m.waiting(result, reason)
	}
	plan.proven = proven
	if !shared(ctx, original.session.Name) {
		return m.waiting(result, "wait_shared")
	}
	if deadline, _ := ctx.Deadline(); plan.respawn && time.Until(deadline) < harnessRestartLeast+harnessRespawnConfirmMin+5*time.Second {
		return result
	}
	unlock, err := m.executor.locks.Lock(ctx, PaneKey(original.pane.ID), 0)
	if err != nil {
		return result
	}
	// The pane lock is given up before the long wait after a respawn.
	unlock = sync.OnceFunc(unlock)
	defer unlock()
	// screen: the last verification stopped at the editor or screen check.
	screen := false
	verify := func() (monitorSession, monitorComposer, bool) {
		current, reason := m.locate(ctx, true)
		if reason != "" || current.process != original.process || !current.pane.Same(original.pane) || !m.executor.monitorUnattended(ctx, current) ||
			current.session.Name != original.session.Name || !shared(ctx, current.session.Name) {
			return monitorSession{}, monitorComposer{}, false
		}
		again, state, reason := m.planCodexRestart(ctx, current, inst.Launcher)
		if reason != "" || again.conversation != plan.conversation || again.line != plan.line || again.start != plan.start ||
			again.startDir != plan.startDir || !slices.Equal(again.startAs, plan.startAs) ||
			again.shell != plan.shell || !sameEvidence(evidence, state) {
			return monitorSession{}, monitorComposer{}, false
		}
		composer, ok := m.codexComposer(ctx, current)
		if !ok || !host.ConfirmUsageMonitorIdle(ctx, current.pane, current.session.HostID, composer.cursor, composer.row) {
			screen = true
			return monitorSession{}, monitorComposer{}, false
		}
		return current, composer, true
	}
	current, composer, ok := verify()
	if !ok && screen && m.removeOwnCodexQuit(ctx, holder, original, plan, shared) {
		// The Worker's own exit command left by an earlier attempt is out
		// of the editor: the restart goes on once the editor shows it
		// empty, under all its checks.
		wait, stop := context.WithTimeout(ctx, 3*time.Second)
		for !ok && screen && wait.Err() == nil {
			select {
			case <-wait.Done():
			case <-time.After(150 * time.Millisecond):
				screen = false
				current, composer, ok = verify()
			}
		}
		stop()
	}
	if !ok {
		if screen {
			return m.waiting(result, "wait_screen")
		}
		return result
	}
	next := store.UsageMaintenanceReceipt{Revision: m.args.Revision, Attempt: m.args.AttemptID, Phase: "restarting", OldBinding: m.args.Monitor.Binding,
		Running: result.RunningVersion, Available: result.AvailableVersion, Install: c.installID(), Pane: maintenancePane(current),
		Conversation: plan.native, Executable: plan.launch(), StartedAt: time.Now().UnixNano(), Rearmed: m.rearmed(),
		Reopened: m.reopened()}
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
	if codexBeforeFinalCheck != nil {
		codexBeforeFinalCheck()
	}
	// The exact Codex process must still be the one verified: a replaced
	// child would otherwise receive the quit.
	final, reason := m.locate(ctx, true)
	if reason != "" || final.process != checked.process || !final.pane.Same(checked.pane) ||
		agentdetect.ProcessBirth(checked.process.pid) != checked.process.birth {
		release()
		return refused()
	}
	if _, wait := m.codexIdleEvidence(ctx, checked, plan.native, plan.conversation); wait != "" || !shared(ctx, checked.session.Name) ||
		codexOpenConversation(checked.process.pid, checked.process.profile) != plan.conversation {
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
	ctx, stop := m.finishing(ctx)
	defer stop()
	if !m.awaitCodexExit(ctx, checked, plan) {
		// Codex did not leave: nothing more is sent.
		return result
	}
	if !plan.respawn && !emptyShellLine(ctx, host, holder, plan.shell, checked.session, func() bool { return shared(ctx, checked.session.Name) },
		func() bool { return m.codexShellReady(ctx, plan) }) {
		return result
	}
	release, err = holder.HoldWrites(ctx)
	if err != nil {
		return result
	}
	if !shared(ctx, checked.session.Name) || !m.codexShellReady(ctx, plan) {
		release()
		return result
	}
	sent := time.Now()
	confirm := codexRestartConfirm
	if plan.respawn {
		// tmux runs the pane's own start command again in the same pane, or
		// the same one for the held conversation.
		if plan.startAs == nil {
			err = host.RespawnUsageMonitor(ctx, plan.shell, checked.session.HostID, checked.session.Name, plan.start, plan.startDir)
		} else {
			err = m.host.(paneReplaceHost).RespawnUsageMonitorAs(ctx, plan.shell, checked.session.HostID, checked.session.Name, plan.start, plan.startDir, plan.startAs)
		}
		confirm = respawnConfirmWindow(ctx)
	} else {
		err = host.ResumeUsageMonitorShell(ctx, plan.shell, checked.session.HostID, checked.session.Name, plan.line)
	}
	release()
	if err != nil {
		return result
	}
	if plan.respawn {
		// Nothing more is typed: the pane is free during the long wait.
		unlock()
	}
	return m.confirmCodexResume(ctx, checked, plan, sent, confirm)
}

// awaitCodexExit waits until the Codex process is gone and its shell is
// the pane's foreground again.
func (m *usageMaintenanceRun) awaitCodexExit(ctx context.Context, original monitorSession, plan codexRestartPlan) bool {
	more := harnessExitWait(original.process)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for more() {
		if agentdetect.ProcessBirth(original.process.pid) != original.process.birth && m.codexShellReady(ctx, plan) {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
		}
	}
	return false
}

// emptyShellLine empties the command line of a shell that waits at its prompt
// before the start command is typed into it, and waits until the shell is
// there again: a question that took the key for its answer goes on first.
// allowed is asked under the store's write lock, like for every key.
func emptyShellLine(ctx context.Context, host interface {
	EmptyUsageMonitorShell(context.Context, term.PaneRef, string, string) error
}, holder interface {
	HoldWrites(context.Context) (func(), error)
}, shell term.PaneRef, session term.Session, allowed, ready func() bool) bool {
	release, err := holder.HoldWrites(ctx)
	if err != nil {
		return false
	}
	if !allowed() || !ready() {
		release()
		return false
	}
	err = host.EmptyUsageMonitorShell(ctx, shell, session.HostID, session.Name)
	release()
	if err != nil {
		return false
	}
	const settled = 3
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for calm, until := 0, time.Now().Add(harnessShellReady); time.Now().Before(until); {
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
		}
		if !ready() {
			calm = 0
		} else if calm++; calm == settled {
			return true
		}
	}
	return false
}

// codexShellReady: what Codex left in the pane can start it again. The
// start script of a respawn plan has finished; otherwise the shell waits
// (shellWaiting) and its terminal is in the mode of a line editor
// (UsageMonitorShellPrompt): "codex; read answer", or a question in the
// profile of the login shell a start script execs, leaves the same idle
// shell without a child, and its read would take the line. A "read -e" uses
// the line editor itself and cannot be told from a prompt; it gets a resume
// command as its answer, which runs nothing.
func (m *usageMaintenanceRun) codexShellReady(ctx context.Context, plan codexRestartPlan) bool {
	if plan.respawn {
		return paneStartFinished(ctx, plan.paneStart())
	}
	prompts, ok := m.host.(paneShellHost)
	return ok && shellWaiting(ctx, plan) && prompts.UsageMonitorShellPrompt(ctx, plan.shell)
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
	children, ok := shellChildren(plan.shell.PID)
	return ok && len(children) == 0
}

// shellChildren are the process ids of a shell's children.
func shellChildren(shell int) ([]string, bool) {
	pid := strconv.Itoa(shell)
	children, err := os.ReadFile(filepath.Join(procRoot, pid, "task", pid, "children"))
	return strings.Fields(string(children)), err == nil
}

// shellRunsMore: a shell between the harness and its pane, the pane's own
// included, has another child than the one that leads to the harness, a
// background job for example. The job would still run after the harness left,
// when shellWaiting types nothing, or end with a pane that starts again: the
// restart has to wait before the exit, not after it.
func shellRunsMore(lineage []agentdetect.Proc) bool {
	for i := 1; i < len(lineage); i++ {
		children, ok := shellChildren(lineage[i].PID)
		if !ok || len(children) != 1 || children[0] != strconv.Itoa(lineage[i-1].PID) {
			return true
		}
	}
	return len(lineage) < 2
}

// confirmCodexResume accepts only the new process of the same verified
// launcher and options in the same pane, on the installed version, whose
// lifecycle evidence started the same conversation after the keys.
func (m *usageMaintenanceRun) confirmCodexResume(ctx context.Context, original monitorSession, plan codexRestartPlan, sent time.Time, within time.Duration) ops.UsageMaintenanceResult {
	r := m.receipt
	result := ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: r.Running, AvailableVersion: r.Available}
	observe, stop := context.WithTimeout(ctx, within)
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
	if resumed, ok := m.restartedCodexLaunch(args); !ok || resumed != plan.conversation {
		return ""
	}
	if procCwd(current.process.pid) != plan.cwd {
		return ""
	}
	lineage := maintenanceForegroundLineage(ctx, current)
	if plan.fresh {
		if len(lineage) < 2 || len(lineage) > 4 || lineage[len(lineage)-1].PID != plan.shell.PID || agentdetect.ProcessBirth(plan.shell.PID) != plan.shellBirth {
			return ""
		}
		for _, shell := range lineage[1:] {
			if !maintenanceSystemShell(shell.PID) {
				return ""
			}
		}
	} else if plan.respawn {
		// The pane process is new; the pane, its start command and the
		// chain of system shells are the same.
		if len(lineage) < 2 || lineage[len(lineage)-1].PID != current.pane.PID || current.pane.ID != original.pane.ID {
			return ""
		}
		for _, shell := range lineage[1:] {
			if !maintenanceSystemShell(shell.PID) {
				return ""
			}
		}
	} else if len(lineage) != 2 || lineage[1].PID != plan.shell.PID || agentdetect.ProcessBirth(plan.shell.PID) != plan.shellBirth {
		return ""
	}
	if current.process.profile != original.process.profile || current.process.processHome != original.process.processHome ||
		current.process.home != original.process.home {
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
	switch info, err := running.Stat(); {
	case !c.standalone():
		version = c.version(ctx, running)
	case err == nil && sameUntouchedFile(info, plan.proven):
		// The release proof comes from the network, which may be gone by
		// now. This is the very file it was made for before the exit.
		version = m.receipt.Available
	default:
		version, _ = c.standaloneRunningVersion(ctx, running)
	}
	if version != m.receipt.Available || c.confirmAccount(ctx, running, current.process.profile, m.args.Monitor) != "" {
		return ""
	}
	if !m.restartedCodexHolds(ctx, current, plan.conversation, sent) {
		return ""
	}
	return current.process.binding(current.session, current.pane, "codex")
}

// installedFile describes the executable of the selected standalone release,
// nil when another release than version is selected.
func (c codexMaintenanceInstall) installedFile(version string) os.FileInfo {
	if !c.standalone() {
		return nil
	}
	f, selected, ok := c.standaloneInstalledBinary(c.packageDir)
	if !ok {
		return nil
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || selected != version {
		return nil
	}
	return info
}

// sameUntouchedFile: b is the file of a, and nothing wrote to it, replaced
// it or changed its attributes in between.
func sameUntouchedFile(a, b os.FileInfo) bool {
	if a == nil || b == nil || !os.SameFile(a, b) || a.Size() != b.Size() || !a.ModTime().Equal(b.ModTime()) {
		return false
	}
	x, ok := a.Sys().(*syscall.Stat_t)
	y, ok2 := b.Sys().(*syscall.Stat_t)
	return ok && ok2 && x.Ctim == y.Ctim
}

// launch is what the receipt keeps of the command line this plan starts (its
// Executable), for restartedCodexLaunch: the digest of the exact words, or,
// for a line that goes through the user's own shell setup (fresh), of the
// conversation it resumes and the options Codex ran with before.
func (p codexRestartPlan) launch() string {
	if p.fresh {
		return codexShellLaunch(p.conversation, p.options)
	}
	return ops.UsageID("codex-restart-launch", p.args...)
}

func codexShellLaunch(conversation string, options []string) string {
	return ops.UsageID("codex-restart-shell-launch", append([]string{conversation}, options...)...)
}

// restartedCodexLaunch is the one rule by which a confirmation, at once or
// by a later attempt, recognises the command line of the Codex that the
// restart of the receipt started. It is an ordinary Codex that resumes the
// conversation of the receipt, with exactly the words the restart typed or
// ran. Where the line went through the user's own shell setup (a terminal
// started fresh by its start script) a shell function may add options: then
// they are exactly those of the Codex that was stopped, so that no restart
// with another model, sandbox or approval policy counts as this one. It
// returns the conversation.
func (m *usageMaintenanceRun) restartedCodexLaunch(args []string) (string, bool) {
	r := m.receipt
	resumed, options, ok := parseCodexResume(args)
	if !ok || !codexConversationID.MatchString(resumed) || !ordinaryCodexArguments(args) ||
		ops.UsageID("codex-thread", m.grant, resumed) != r.Conversation ||
		r.Executable != ops.UsageID("codex-restart-launch", args...) && r.Executable != codexShellLaunch(resumed, options) {
		return "", false
	}
	return resumed, true
}

// restartedCodexHolds reports that the restarted Codex holds the
// conversation of the receipt. Its lifecycle evidence started that
// conversation in this process after since. A process that reported nothing
// (it does so only when its hooks run) holds the conversation's rollout
// open, and the pane recorded no event at all after since.
func (m *usageMaintenanceRun) restartedCodexHolds(ctx context.Context, current monitorSession, conversation string, since time.Time) bool {
	state, ok := m.state.(interface {
		MonitorHarnessQuiet(context.Context, string, string, string, int64, time.Time) (bool, error)
		MonitorHarnessStateRetained(context.Context, string, string, string, string, int64, time.Time) (store.HarnessState, bool, error)
	})
	if !ok {
		return false
	}
	created := current.session.Created.Unix()
	s, found, err := state.MonitorHarnessStateRetained(ctx, current.session.Name, current.pane.ID, "codex", "", created, time.Now())
	if err != nil {
		return false
	}
	if found {
		return s.NativeID == m.receipt.Conversation && s.ProcessPID == current.process.pid && s.ProcessBirth == current.process.birth &&
			!s.SessionStarted.Before(since)
	}
	// An event that does not project to a state (an end of the session, for
	// example) is not silence.
	silent, err := state.MonitorHarnessQuiet(ctx, current.session.Name, current.pane.ID, "codex", created, since)
	return err == nil && silent && codexOpenConversation(current.process.pid, current.process.profile) == conversation
}

// paneStart is the pane process of a respawn plan.
func (p codexRestartPlan) paneStart() paneRespawn {
	return paneRespawn{pane: p.shell, paneBirth: p.shellBirth, start: p.start, dir: p.startDir, id: p.conversation}
}

// codexValueFlag: a Codex option that takes the next word as its value.
func codexValueFlag(flag string) bool {
	switch flag {
	case "-c", "--config", "-s", "--sandbox", "-m", "--model", "-a", "--ask-for-approval", "-p", "--profile", "-C", "--cd":
		return true
	}
	return false
}

// codexNoPositional: the Codex command line has only options (with their
// values), no prompt, subcommand or other positional argument.
func codexNoPositional(args []string) bool {
	if len(args) == 0 {
		return false
	}
	for i := 1; i < len(args); i++ {
		if args[i] == "--" || !strings.HasPrefix(args[i], "-") {
			return false
		}
		flag, _, inline := strings.Cut(args[i], "=")
		if codexValueFlag(flag) && !inline {
			i++
		}
	}
	return true
}

// manualRestart reports an installed update whose restart is left to the
// owner, with the reason a newer Hub shows.
func (m *usageMaintenanceRun) manualRestart(result ops.UsageMaintenanceResult, reason string) ops.UsageMaintenanceResult {
	if m.args.InstalledDetail {
		result.Detail = ops.UsageMaintenanceRestartManual
		if ops.ValidRestartReason(reason) {
			result.Reason = reason
		}
	}
	return result
}

// literal reports whether a word can be typed (term.LiteralWord).
func literal(word string) bool {
	_, ok := term.LiteralWord(word)
	return ok
}
