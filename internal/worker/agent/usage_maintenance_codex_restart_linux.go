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
	// codexRespawnConfirm bounds it when tmux runs the pane's start
	// command again, which can prepare an environment first.
	codexRespawnConfirm = 25 * time.Second
	// codexComposerPrompt is the prompt of Codex's editor row.
	codexComposerPrompt = "› "
)

type codexRestartHost interface {
	usageMonitorHost
	QuitUsageMonitor(context.Context, term.PaneRef, string, string, ops.Cursor, string) error
	ResumeUsageMonitorShell(context.Context, term.PaneRef, string, string, string) error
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
}

// codexBeforeFinalCheck runs, in tests only, between the verification and
// the final check under the store write lock.
var codexBeforeFinalCheck func()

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

// Why a restart is not possible. restartManual: the shape of the launch
// cannot be repeated, the update waits for the owner's next start;
// restartLater: the session is not idle or not verifiable now.
const (
	restartManual = "manual"
	restartLater  = "later"
)

// planCodexRestart verifies everything that does not need input: how the
// launch can be repeated, the conversation and the idle lifecycle evidence.
// Two shapes qualify. An interactive shell that started Codex as its own
// job types the verified launcher again; a pane whose own start command (a
// system shell -c string) resumes the same conversation is started again by
// tmux. A non-empty reason types nothing.
func (m *usageMaintenanceRun) planCodexRestart(ctx context.Context, current monitorSession, launcher string) (codexRestartPlan, store.HarnessState, string) {
	host, _ := m.host.(codexRestartHost)
	lineage := maintenanceForegroundLineage(ctx, current)
	if host == nil || len(lineage) < 2 || lineage[0].PID != current.process.pid || lineage[len(lineage)-1].PID != current.pane.PID {
		return codexRestartPlan{}, store.HarnessState{}, restartManual
	}
	for _, shell := range lineage[1:] {
		if !maintenanceSystemShell(shell.PID) {
			return codexRestartPlan{}, store.HarnessState{}, restartManual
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
		return codexRestartPlan{}, store.HarnessState{}, restartLater
	}
	args := procCommandArgs(dir)
	_ = dir.Close()
	if !ordinaryCodexArguments(args) {
		return codexRestartPlan{}, store.HarnessState{}, restartManual
	}
	plan := codexRestartPlan{shellBirth: shellBirth, cwd: cwd,
		shell: term.PaneRef{ID: current.pane.ID, PID: paneProc.PID, Command: filepath.Base(strings.TrimPrefix(paneProc.Args[0], "-"))}}
	resumed, options, ok := parseCodexResume(args)
	if !ok {
		return codexRestartPlan{}, store.HarnessState{}, restartManual
	}
	plan.conversation = resumed
	switch {
	case len(lineage) == 2 && !paneProc.Foreground() && shellInteractive(paneProc.Args):
		if plan.conversation == "" {
			plan.conversation = codexOpenConversation(current.process.pid, current.process.profile)
		}
		typed, ok := codexRestartOptions(options)
		if !ok || !codexTypedValue.MatchString(launcher) || !filepath.IsAbs(launcher) || procCwd(paneProc.PID) != cwd ||
			!shellGivesProfile(paneProc.PID, current.process) {
			return codexRestartPlan{}, store.HarnessState{}, restartManual
		}
		if !codexConversationID.MatchString(plan.conversation) {
			// Without the exact conversation a restart would lose it.
			return codexRestartPlan{}, store.HarnessState{}, restartManual
		}
		plan.args = append([]string{launcher, "resume", plan.conversation}, typed...)
		plan.line = strings.Join(plan.args, " ")
	case len(paneProc.Args) == 3 && paneProc.Args[1] == "-c" && paneProc.Foreground():
		start, startDir, ok := host.UsageMonitorStart(ctx, current.pane)
		if !ok || !sameStartCommand(start, paneProc.Args) || !codexConversationID.MatchString(plan.conversation) ||
			!startResumesOnly(paneProc.Args[2], plan.conversation) {
			return codexRestartPlan{}, store.HarnessState{}, restartManual
		}
		if startDir == "" {
			startDir = procCwd(paneProc.PID)
		}
		if startDir == "" {
			return codexRestartPlan{}, store.HarnessState{}, restartLater
		}
		plan.respawn, plan.start, plan.startDir = true, start, startDir
		plan.args = args
	default:
		return codexRestartPlan{}, store.HarnessState{}, restartManual
	}
	plan.native = ops.UsageID("codex-thread", m.grant, plan.conversation)
	evidence, ok := m.codexIdleEvidence(ctx, current, plan.native)
	if !ok {
		return plan, evidence, restartLater
	}
	return plan, evidence, ""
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
	if len(args) < 2 || args[1] != "resume" {
		return "", args[1:], true
	}
	id := ""
	var options []string
	rest := args[2:]
	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		switch {
		case arg == "--":
			return "", nil, false
		case strings.HasPrefix(arg, "-"):
			options = append(options, arg)
			flag, _, inline := strings.Cut(arg, "=")
			switch flag {
			case "-c", "--config", "-s", "--sandbox", "-m", "--model", "-a", "--ask-for-approval", "-p", "--profile", "-C", "--cd":
				if !inline {
					i++
					if i >= len(rest) {
						return "", nil, false
					}
					options = append(options, rest[i])
				}
			}
		case id == "" && codexConversationID.MatchString(arg):
			id = arg
		default:
			return "", nil, false
		}
	}
	return id, options, id != ""
}

// sameStartCommand: tmux reruns the pane's start command, so it must be
// what started the running pane process: the shell's -c string itself, or
// the same argv written as one command line.
func sameStartCommand(start string, argv []string) bool {
	if start == argv[2] {
		return true
	}
	words, ok := shellWords(start)
	return ok && slices.Equal(words, argv)
}

// startResumesOnly reports whether a start script runs exactly one Codex,
// as "codex resume ... <id>" of the given conversation, and names no other
// resume. A script with command substitution, a here-document or
// unbalanced quotes is not read.
func startResumesOnly(script, id string) bool {
	commands, ok := shellCommands(script)
	if !ok {
		return false
	}
	codex, resumes := 0, 0
	for _, words := range commands {
		for _, w := range words {
			if w == "resume" || w == "--resume" || strings.HasPrefix(w, "--resume=") {
				resumes++
			}
		}
		i := 0
		for i < len(words) && (words[i] == "exec" || words[i] == "!" || words[i] == "command" || strings.Contains(words[i], "=") && !strings.HasPrefix(words[i], "-")) {
			i++
		}
		if i >= len(words) || filepath.Base(words[i]) != "codex" {
			continue
		}
		codex++
		resumed, _, ok := parseCodexResume(append([]string{"codex"}, words[i+1:]...))
		if !ok || resumed != id {
			return false
		}
	}
	return codex == 1 && resumes == 1
}

// shellWords splits one command line into words (quotes and backslashes,
// no operators). It refuses anything it cannot read literally.
func shellWords(line string) ([]string, bool) {
	commands, ok := shellCommands(line)
	if !ok || len(commands) != 1 {
		return nil, false
	}
	return commands[0], true
}

// shellCommands splits a POSIX shell script into simple commands of literal
// words. Separators: ; & | && || newline, ( ) { } and the keywords that
// open or close a compound command. Comments are skipped. Command
// substitution, backquotes, here-documents and unbalanced quotes refuse.
func shellCommands(script string) ([][]string, bool) {
	var commands [][]string
	var words []string
	var word strings.Builder
	inWord := false
	flushWord := func() {
		if inWord {
			words = append(words, word.String())
			word.Reset()
			inWord = false
		}
	}
	flushCommand := func() {
		flushWord()
		if len(words) > 0 {
			commands = append(commands, words)
			words = nil
		}
	}
	keywords := map[string]bool{"if": true, "then": true, "else": true, "elif": true, "fi": true, "do": true, "done": true,
		"while": true, "until": true, "{": true, "}": true}
	rs := []rune(script)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '\\':
			if i+1 >= len(rs) {
				return nil, false
			}
			i++
			if rs[i] != '\n' {
				word.WriteRune(rs[i])
				inWord = true
			}
		case r == '\'':
			j := i + 1
			for j < len(rs) && rs[j] != '\'' {
				j++
			}
			if j >= len(rs) {
				return nil, false
			}
			word.WriteString(string(rs[i+1 : j]))
			inWord, i = true, j
		case r == '"':
			j := i + 1
			for ; j < len(rs) && rs[j] != '"'; j++ {
				switch rs[j] {
				case '`':
					return nil, false
				case '$':
					if j+1 < len(rs) && rs[j+1] == '(' {
						return nil, false
					}
				case '\\':
					if j+1 < len(rs) && strings.ContainsRune("\"\\$`", rs[j+1]) {
						j++
					}
				}
				word.WriteRune(rs[j])
			}
			if j >= len(rs) {
				return nil, false
			}
			inWord, i = true, j
		case r == '`' || r == '$' && i+1 < len(rs) && rs[i+1] == '(' || r == '<' && i+1 < len(rs) && rs[i+1] == '<':
			return nil, false
		case r == '#' && !inWord:
			for i < len(rs) && rs[i] != '\n' {
				i++
			}
			flushCommand()
		case r == ';' || r == '&' || r == '|' || r == '\n' || r == '(' || r == ')':
			flushCommand()
		case r == ' ' || r == '\t':
			flushWord()
			if n := len(words); n > 0 && keywords[words[n-1]] && n == 1 {
				words = nil
			}
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	flushCommand()
	for i := range commands {
		for len(commands[i]) > 0 && keywords[commands[i][0]] {
			commands[i] = commands[i][1:]
		}
	}
	return commands, true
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
	// The editor's further rows (a multiline draft) must be empty up to
	// the rule or footer hint below it; without one, refuse.
	footer := false
	for i := c.Row + 1; i < len(screen.Lines) && i <= c.Row+4; i++ {
		row := strings.TrimSpace(screen.Lines[i])
		if row == "" {
			continue
		}
		// Codex draws a rule under the editor; older layouts show the
		// hint directly.
		if strings.Trim(row, "─") == "" || strings.Contains(row, "⏎") || strings.Contains(row, "? for shortcuts") {
			footer = true
		}
		break
	}
	if !footer {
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
	if reason == restartManual {
		// The update waits for the owner's next start of Codex.
		if m.args.InstalledDetail {
			result.Detail = ops.UsageMaintenanceRestartManual
		}
		return result
	}
	if reason != "" || !shared(ctx, original.session.Name) {
		return result
	}
	if deadline, _ := ctx.Deadline(); plan.respawn && time.Until(deadline) < codexRestartExit+codexRespawnConfirm+5*time.Second {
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
		again, state, reason := m.planCodexRestart(ctx, current, inst.Launcher)
		if reason != "" || again.line != plan.line || again.start != plan.start || again.startDir != plan.startDir ||
			again.shell != plan.shell || !sameEvidence(evidence, state) {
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
		// Codex did not leave: nothing more is sent.
		return result
	}
	release, err = holder.HoldWrites(ctx)
	if err != nil {
		return result
	}
	if !shared(ctx, checked.session.Name) || !plan.respawn && !shellWaiting(ctx, plan) {
		release()
		return result
	}
	sent := time.Now()
	confirm := codexRestartConfirm
	if plan.respawn {
		// tmux runs the pane's own start command again in the same pane.
		err = host.RespawnUsageMonitor(ctx, plan.shell, checked.session.HostID, checked.session.Name, plan.start, plan.startDir)
		confirm = codexRespawnConfirm
	} else {
		err = host.ResumeUsageMonitorShell(ctx, plan.shell, checked.session.HostID, checked.session.Name, plan.line)
	}
	release()
	if err != nil {
		return result
	}
	return m.confirmCodexResume(ctx, checked, plan, sent, confirm)
}

// awaitCodexExit waits until the Codex process is gone and its shell is
// the pane's foreground again.
func (m *usageMaintenanceRun) awaitCodexExit(ctx context.Context, original monitorSession, plan codexRestartPlan) bool {
	wait, stop := context.WithTimeout(ctx, codexRestartExit)
	defer stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		if agentdetect.ProcessBirth(original.process.pid) != original.process.birth && (plan.respawn || shellWaiting(wait, plan)) {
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
	if strings.Join(args, "\x00") != strings.Join(plan.args, "\x00") || procCwd(current.process.pid) != plan.cwd {
		return ""
	}
	lineage := maintenanceForegroundLineage(ctx, current)
	if plan.respawn {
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
	if c.standalone() {
		version, _ = c.standaloneRunningVersion(ctx, running)
	} else {
		version = c.version(ctx, running)
	}
	if version != m.receipt.Available || c.confirmAccount(ctx, running, current.process.profile, m.args.Monitor) != "" {
		return ""
	}
	s, found, err := m.state.MonitorHarnessState(ctx, current.session.Name, current.pane.ID, "codex", current.session.Created.Unix(), time.Now())
	if err != nil || !found || s.NativeID != plan.native || s.ProcessPID != current.process.pid || s.ProcessBirth != current.process.birth ||
		s.SessionStarted.Before(sent) {
		return ""
	}
	return current.process.binding(current.session, current.pane, "codex")
}
