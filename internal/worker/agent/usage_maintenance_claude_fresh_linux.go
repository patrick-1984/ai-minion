//go:build linux && !android

package agent

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

// A terminal that was started fresh, the way a new workbench session is: its
// start script runs Claude Code once without a conversation and then execs a
// login shell. tmux cannot resume a conversation by running that script
// again. After Claude Code has left by its own exit command, the login shell
// the script leaves can: it gets the script's own invocation with the held
// conversation, the model and the effort. That is the shape Codex has in
// codexRestartPlan.fresh.

// claudeFreshStart is the verified start of such a pane, or of a plain
// shell (claudePlainPane).
type claudeFreshStart struct {
	shell      term.PaneRef // the pane process: the script, later its login shell
	shellBirth string
	cwd        string
	start      string // the pane's start command as tmux reports it
	// invocation is the script's one Claude Code invocation, command first;
	// for a plain shell the command line it ran.
	invocation string
	// environment is what stands before the invocation so that it uses the
	// profile of the running process whatever the shell exports: env with
	// assignments and the program, or empty (shellEnvironment).
	environment string
	// plain: a plain shell (claudePlainPane), typed into only at its prompt.
	plain bool
}

// claudeShellHost types one literal command line into the shell a harness
// left.
type claudeShellHost interface {
	ResumeUsageMonitorShell(context.Context, term.PaneRef, string, string, string) error
	EmptyUsageMonitorShell(context.Context, term.PaneRef, string, string) error
}

// claudeFreshPane accepts a Claude Code whose pane was started by a script
// that runs Claude Code exactly once, without naming a conversation,
// directly or as the whole content of one nested login shell string, and
// ends in "exec <system shell>" (freshStartInvocation). Claude Code runs in
// the terminal's foreground below the pane process through system shells
// only, in the directory of the pane process. The pane process is either
// still that script ("<shell> -c <script>", checked against the start
// command) or, after an earlier restart of this kind, the login shell the
// script left, of which Claude Code is a job; tmux's record of the start
// command stays the same for the life of the pane process.
func claudeFreshPane(ctx context.Context, current monitorSession, launcher string) (claudeFreshStart, bool) {
	none := claudeFreshStart{}
	if current.starts == nil {
		return none, false
	}
	lineage := maintenanceForegroundLineage(ctx, current)
	if len(lineage) < 2 || len(lineage) > 4 || lineage[0].PID != current.process.pid || lineage[len(lineage)-1].PID != current.pane.PID ||
		!lineage[0].Foreground() {
		return none, false
	}
	for _, shell := range lineage[1:] {
		if !maintenanceSystemShell(shell.PID) {
			return none, false
		}
	}
	paneProc := lineage[len(lineage)-1]
	start, _, ok := current.starts.UsageMonitorStart(ctx, current.pane)
	if !ok || len(paneProc.Args) == 0 {
		return none, false
	}
	var script string
	scripted := len(paneProc.Args) == 3 && paneProc.Args[1] == "-c"
	switch {
	case scripted:
		if !sameStartCommand(start, paneProc.Args) {
			return none, false
		}
		script = paneProc.Args[2]
	case shellInteractive(paneProc.Args) && !paneProc.Foreground():
		// The script has ended in its login shell. What tmux started the
		// pane process with is still the script.
		script = start
		if words, split := shellWords(start); split && len(words) == 1 {
			script = words[0]
		} else if split && len(words) == 3 && words[1] == "-c" {
			script = words[2]
		}
	default:
		return none, false
	}
	invocation, shell, ok := freshStartInvocation(script, "claude")
	if !ok {
		return none, false
	}
	if !promptShell(shell) || !scripted && filepath.Base(strings.TrimPrefix(paneProc.Args[0], "-")) != shell {
		return none, false
	}
	// No conversation and nothing to submit in the script's own invocation.
	launch, ok := parseClaudeMaintenanceArgs(append([]string{"claude"}, invocation[1:]...))
	if !ok || launch.resume != "" || launch.continueRecent {
		return none, false
	}
	line, ok := term.LiteralLine(invocation)
	cwd, birth := procCwd(current.process.pid), agentdetect.ProcessBirth(paneProc.PID)
	environment, kept := shellEnvironment(current.process.pid, paneProc.PID, invocation[0], launcher)
	if !ok || !kept || cwd == "" || birth == "" || procCwd(paneProc.PID) != cwd {
		return none, false
	}
	return claudeFreshStart{shell: term.PaneRef{ID: current.pane.ID, PID: paneProc.PID, Command: shell}, shellBirth: birth, cwd: cwd,
		start: start, invocation: line, environment: environment}, true
}

// A terminal whose pane runs a plain interactive shell: tmux started its
// default shell (the start command is empty) or a bare interactive shell, and
// the person typed claude into it. Claude Code is a job of that shell. After
// Claude Code has left by its own exit command, the same shell gets the
// command line it ran, with the held conversation, the model and the effort:
// the fresh-start shape without a script.

// claudeShellStart is the start of a pane whose own shell can start Claude
// Code again after its exit command: a fresh-start pane (claudeFreshPane) or
// a plain shell (claudePlainPane). launcher is the verified path of the
// installation. The waiting code tells why there is none.
func claudeShellStart(ctx context.Context, current monitorSession, launcher string) (claudeFreshStart, string) {
	start, ok := claudeFreshPane(ctx, current, launcher)
	if !ok {
		plain, wait := claudePlainPane(ctx, current, launcher)
		if wait != "" {
			return claudeFreshStart{}, wait
		}
		start = plain
	}
	if shellRunsMore(maintenanceForegroundLineage(ctx, current)) {
		return claudeFreshStart{}, "wait_activity"
	}
	return start, ""
}

// claudePlainPane accepts a Claude Code that the pane's own interactive
// shell runs as its job. The start command is empty or exactly the pane
// process's own words, which name bash or zsh without a command; the pane
// process is that shell, not in the foreground; Claude Code is the job it
// started, directly below it, leading the terminal's foreground group, in
// the shell's directory. These two shells read a command line with their
// line editor, which the Worker sees in the terminal's mode before it types
// (paneShellPrompt). A job between the shell and Claude Code (a wrapper
// script that runs the program as its child) is not this shape: the restart
// gate takes Claude Code only as the leader of the foreground group.
// Anything else waits with wait_start_shape.
//
// The command line starts the job's program as it was started ("claude",
// which the person's shell looks up again, or the absolute path of a program
// of that name) with its options, for the conversation, model and effort the
// session holds now (heldRestartWords). A wrapper that replaced itself by
// the program (exec) leaves the program's path and arguments, its own
// additions included, and the new process is verified to name the held
// conversation, model and effort. The options must be ones this maintenance
// types (parseClaudeMaintenanceArgs) and literal words; otherwise the shape
// waits with wait_start_command.
func claudePlainPane(ctx context.Context, current monitorSession, launcher string) (claudeFreshStart, string) {
	const shape = "wait_start_shape"
	none := claudeFreshStart{}
	if current.starts == nil {
		return none, shape
	}
	lineage := maintenanceForegroundLineage(ctx, current)
	if len(lineage) != 2 || lineage[0].PID != current.process.pid || lineage[1].PID != current.pane.PID ||
		!lineage[0].Foreground() || lineage[0].PGRP != lineage[0].PID || !maintenanceSystemShell(lineage[1].PID) {
		return none, shape
	}
	paneProc, job := lineage[1], lineage[0]
	if !shellInteractive(paneProc.Args) || paneProc.Foreground() {
		return none, shape
	}
	shell := filepath.Base(strings.TrimPrefix(paneProc.Args[0], "-"))
	if shell != "bash" && shell != "zsh" {
		return none, shape
	}
	// tmux's record of the start command stays the same for the life of the
	// pane process: no script ran before this shell.
	start, _, ok := current.starts.UsageMonitorStart(ctx, current.pane)
	if !ok {
		return none, shape
	}
	if start != "" {
		if words, split := shellWords(start); !split || !slices.Equal(words, paneProc.Args) {
			return none, shape
		}
	}
	cwd, birth := procCwd(current.process.pid), agentdetect.ProcessBirth(paneProc.PID)
	if cwd == "" || birth == "" || procCwd(paneProc.PID) != cwd {
		return none, shape
	}
	invocation, ok := plainShellInvocation(job.Args)
	if !ok {
		return none, shape
	}
	_, parsed := parseClaudeMaintenanceArgs(invocation)
	line, literal := term.LiteralLine(invocation)
	environment, kept := shellEnvironment(current.process.pid, paneProc.PID, invocation[0], launcher)
	if !parsed || !literal || !kept {
		return none, "wait_start_command"
	}
	return claudeFreshStart{shell: term.PaneRef{ID: current.pane.ID, PID: paneProc.PID, Command: shell}, shellBirth: birth, cwd: cwd,
		start: start, invocation: line, environment: environment, plain: true}, ""
}

// shellEnvironment is what a command line typed into the shell needs before
// the program so that it uses the same profile and installation as the
// running process. A person may have named them for that one command
// ("CLAUDE_CONFIG_DIR=... claude"), and what the shell exports by now cannot
// be read: the environment it was started with is compared, and whatever the
// process has different, and its profile in any case, is named again. False
// when the process lacks a value the shell has, or a value cannot be typed.
//
// The line then names both programs by their paths, for "claude" the
// launcher of the verified installation: an alias, a function or a remembered
// command of the shell could stand for either name, and env sees none of them.
func shellEnvironment(process, shell int, program, launcher string) (string, bool) {
	const env = "/usr/bin/env"
	read := func(pid int) ([]byte, bool) {
		dir := openOwnedProc(pid)
		if dir == nil {
			return nil, false
		}
		defer func() { _ = dir.Close() }()
		return readProcFile(dir, "environ", processEnvLimit)
	}
	runs, ok := read(process)
	starts, shellOK := read(shell)
	if !ok || !shellOK {
		return "", false
	}
	var words []string
	for _, name := range []string{"HOME", "XDG_DATA_HOME", "CLAUDE_CONFIG_DIR"} {
		value, given := procEnvValue(runs, name), procEnvValue(starts, name)
		switch {
		case value == given && (value == "" || name != "CLAUDE_CONFIG_DIR"):
		case value == "":
			return "", false
		default:
			words = append(words, name+"="+value)
		}
	}
	if len(words) == 0 {
		return "", true
	}
	if program == "claude" {
		program = launcher
	}
	if !filepath.IsAbs(program) || unix.Access(env, unix.X_OK) != nil {
		return "", false
	}
	return term.LiteralLine(append(append([]string{env}, words...), program))
}

// plainShellInvocation is the command line an interactive shell ran to
// start Claude Code as its job, command first: the job's own arguments,
// started as "claude" or by an absolute path ending in /claude.
func plainShellInvocation(args []string) ([]string, bool) {
	if len(args) == 0 || args[0] != "claude" &&
		(!filepath.IsAbs(args[0]) || filepath.Clean(args[0]) != args[0] || filepath.Base(args[0]) != "claude") {
		return nil, false
	}
	return slices.Clone(args), true
}

// paneShellHost tells whether the pane's terminal is in the mode of a line
// editor reading a command (tmux.Host.UsageMonitorShellPrompt).
type paneShellHost interface {
	UsageMonitorShellPrompt(context.Context, term.PaneRef) bool
}

// shellPrompt is the positive evidence that the shell waits at its prompt:
// after Claude Code left, an idle shell without a child can still be running
// a builtin (a person typed "claude; read answer", or the profile of a login
// shell asks something), which would read the typed line. bash and zsh read a
// command line with their line editor, which turns canonical mode and echo
// off; a read builtin, cat or a shell without line editing reads in canonical
// mode. (A "read -e" uses the line editor itself; see codexShellReady.)
func (s claudeFreshStart) shellPrompt(ctx context.Context, host any) bool {
	prompts, ok := host.(paneShellHost)
	return ok && prompts.UsageMonitorShellPrompt(ctx, s.shell)
}

// words are the words of the script's invocation.
func (s claudeFreshStart) words() []string {
	words, _ := shellWords(s.invocation)
	return words
}

// line is the command line for the shell: the same program and options for
// the conversation, the model and the effort the session holds now
// (heldRestartWords). There is none (wait_start_command) when a script's
// invocation names a conversation itself or the line cannot be typed
// literally.
func (s claudeFreshStart) line(id string, keeps claudeStartOptions) (string, string) {
	words := s.words()
	if len(words) == 0 || len(id) != 36 || !nativeConversationID(id) ||
		!claudeMaintenanceModel.MatchString(keeps.model) || !slices.Contains(claudeLaunchEfforts, keeps.effort) {
		return "", "wait_start_command"
	}
	launch, ok := parseClaudeMaintenanceArgs(append([]string{"claude"}, words[1:]...))
	if !ok {
		return "", "wait_start_command"
	}
	if !s.plain && (launch.continueRecent || launch.resume != "") {
		return "", "wait_start_command"
	}
	typed := heldRestartWords(words, id, keeps)
	// What the shell starts must read back as exactly this conversation,
	// model and effort.
	again, ok := parseClaudeMaintenanceArgs(append([]string{"claude"}, typed[1:]...))
	line, literal := term.LiteralLine(typed)
	if !ok || !literal || again.resume != id || again.model != keeps.modelFor(launch.model) || again.effort != keeps.effort {
		return "", "wait_start_command"
	}
	if s.environment != "" {
		// It ends in the program's path, which stands for the name.
		options, _ := term.LiteralLine(typed[1:])
		line = s.environment + " " + options
	}
	return line, ""
}

// heldRestartWords is the command line a shell gets to start the same
// program again for the conversation, model and effort the session holds
// now. The options of the command line are partly a wrapper's or a script's
// defaults, and the person may have changed model, effort and conversation
// since (/model, /effort, /clear): the values of --model, --effort and
// --resume (-r) are replaced by the held ones in place, --continue (-c) is
// dropped, and whichever of the three is missing is appended (--resume
// first). A --model that pins an explicit id stays while the session uses
// that model (modelFor). --settings and --permission-mode stay as they are.
// The words were accepted by parseClaudeMaintenanceArgs, so each option has
// its value.
func heldRestartWords(words []string, id string, keeps claudeStartOptions) []string {
	held := map[string]string{"--model": keeps.model, "--effort": keeps.effort, "--resume": id, "-r": id}
	typed, named := []string{words[0]}, map[string]bool{}
	for i := 1; i < len(words); i++ {
		flag, _, inline := strings.Cut(words[i], "=")
		value, replaced := held[flag]
		if flag == "-r" {
			flag = "--resume"
		}
		if flag == "--model" {
			pinned := strings.TrimPrefix(words[i], "--model=")
			if !inline && i+1 < len(words) {
				pinned = words[i+1]
			}
			value = keeps.modelFor(pinned)
		}
		switch {
		case flag == "--continue" || flag == "-c":
		case replaced && inline:
			typed, named[flag] = append(typed, flag+"="+value), true
		case replaced:
			typed, named[flag] = append(typed, flag, value), true
			i++
		case !inline && (flag == "--settings" || flag == "--permission-mode") && i+1 < len(words):
			typed = append(typed, words[i], words[i+1])
			i++
		default:
			typed = append(typed, words[i])
		}
	}
	if !named["--resume"] {
		typed = append(typed, "--resume", id)
	}
	if !named["--model"] {
		typed = append(typed, "--model", keeps.model)
	}
	if !named["--effort"] {
		typed = append(typed, "--effort", keeps.effort)
	}
	return typed
}

// waits is the pane's login shell as the Codex restart waits for it: the
// same process, in the foreground, in the same directory, with no child.
func (s claudeFreshStart) waits() codexRestartPlan {
	return codexRestartPlan{shell: s.shell, shellBirth: s.shellBirth, cwd: s.cwd}
}

// claudeProjectDir is the name Claude Code gives the directory of a working
// directory's conversations under <profile>/projects: every character that
// is not a letter or digit becomes "-". (Compared with the directories of
// this kind on a workbench: "/" and "-" are confirmed that way.)
func claudeProjectDir(cwd string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, cwd)
}

// claudeTranscript reports whether a conversation can be resumed from a
// start in cwd: Claude Code keeps it as <profile>/projects/<directory
// name>/<id>.jsonl once it has received any input (its clear command
// counts). A conversation that was never used has no such file, and
// "claude --resume <id>" then ends with "No conversation found" and leaves
// the terminal at its shell. The file must be a regular, non-empty file of
// the Worker's user.
func claudeTranscript(profile, cwd, id string) bool {
	_, found := claudeTranscriptAt(profile, cwd, id)
	return found == transcriptPresent
}

// claudeTranscriptFile tells one state of a transcript from another.
type claudeTranscriptFile struct{ size, written int64 }

// What is known about a conversation's transcript. A file that cannot be
// read, a link and every other failure is unknown, never absent: the
// conversation may well have been used.
type transcriptState int

const (
	transcriptUnknown transcriptState = iota
	transcriptAbsent
	transcriptPresent
)

// claudeTranscriptAt looks for the transcript a start in cwd resumes.
func claudeTranscriptAt(profile, cwd, id string) (claudeTranscriptFile, transcriptState) {
	if !filepath.IsAbs(cwd) {
		return claudeTranscriptFile{}, transcriptUnknown
	}
	return claudeTranscriptIn(profile, claudeProjectDir(filepath.Clean(cwd)), id)
}

// claudeTranscriptAnywhere looks for the conversation's transcript in cwd
// and, when it is not there, under every other working directory of the
// profile: a session that was moved to another directory keeps its file.
func claudeTranscriptAnywhere(profile, cwd, id string) (claudeTranscriptFile, transcriptState) {
	file, found := claudeTranscriptAt(profile, cwd, id)
	if found != transcriptAbsent {
		return file, found
	}
	const most = 20000
	projects := filepath.Join(profile, "projects")
	dir, err := os.Open(projects)
	if err != nil {
		if os.IsNotExist(err) {
			return claudeTranscriptFile{}, transcriptAbsent
		}
		return claudeTranscriptFile{}, transcriptUnknown
	}
	names, err := dir.Readdirnames(most)
	_ = dir.Close()
	if err != nil && !errors.Is(err, io.EOF) || len(names) == most {
		return claudeTranscriptFile{}, transcriptUnknown
	}
	for _, name := range names {
		switch _, err := os.Lstat(filepath.Join(projects, name, id+".jsonl")); {
		case err == nil:
			return claudeTranscriptIn(profile, name, id)
		case !errors.Is(err, unix.ENOENT) && !errors.Is(err, unix.ENOTDIR):
			return claudeTranscriptFile{}, transcriptUnknown
		}
	}
	return claudeTranscriptFile{}, transcriptAbsent
}

func claudeTranscriptIn(profile, project, id string) (claudeTranscriptFile, transcriptState) {
	none := claudeTranscriptFile{}
	if !filepath.IsAbs(profile) || filepath.Clean(profile) != profile || len(id) != 36 || !nativeConversationID(id) {
		return none, transcriptUnknown
	}
	// From the profile directory down, each component is opened by its
	// name relative to the one before and is never a link: neither the
	// projects directory, nor the directory of this working directory, nor
	// the file can lead elsewhere. The answer is read from the opened file.
	const directory = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	missing := func(err error) transcriptState {
		if errors.Is(err, unix.ENOENT) {
			return transcriptAbsent
		}
		return transcriptUnknown
	}
	at, err := unix.Open(profile, directory, 0)
	if err != nil {
		return none, transcriptUnknown
	}
	defer func() { _ = unix.Close(at) }()
	for _, name := range []string{"projects", project} {
		next, err := unix.Openat(at, name, directory, 0)
		if err != nil {
			return none, missing(err)
		}
		_ = unix.Close(at)
		at = next
	}
	fd, err := unix.Openat(at, id+".jsonl", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		// Also a file its owner cannot read.
		return none, missing(err)
	}
	defer func() { _ = unix.Close(fd) }()
	var info unix.Stat_t
	if unix.Fstat(fd, &info) != nil || info.Mode&unix.S_IFMT != unix.S_IFREG || int(info.Uid) != os.Geteuid() || info.Mode&0o400 == 0 {
		return none, transcriptUnknown
	}
	if info.Size <= 0 {
		return none, transcriptAbsent
	}
	return claudeTranscriptFile{size: info.Size, written: unix.TimespecToNsec(info.Mtim)}, transcriptPresent
}

// finishFreshClaude follows Claude Code's exit command in a pane that was
// started fresh. Once the Claude Code process is gone and the pane process
// is the idle login shell (the same process, in the foreground, with no
// child, at its prompt), the command line is typed into that shell, once, under the store's write lock and the terminal
// host's own guards, and the new process is confirmed like any restart. If
// Claude Code does not leave, the shell is not idle or the line would give
// another permission mode by now (sameStart), nothing is typed and the result
// is uncertain: a later attempt looks at it again (lateClaudeResume).
func (m *usageMaintenanceRun) finishFreshClaude(ctx context.Context, original monitorSession, start claudeFreshStart, line string, sameStart func() bool, hashes []string, unlock func()) ops.UsageMaintenanceResult {
	r := m.receipt
	uncertain := ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: r.Running, AvailableVersion: r.Available}
	host, hostOK := m.host.(claudeShellHost)
	holder, holds := m.state.(interface {
		HoldWrites(context.Context) (func(), error)
	})
	if !hostOK || !holds {
		return uncertain
	}
	more := harnessExitWait(original.process)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for agentdetect.ProcessBirth(original.process.pid) == original.process.birth || !shellWaiting(ctx, start.waits()) ||
		!start.shellPrompt(ctx, m.host) {
		if !more() {
			// Claude Code did not leave, or its shell runs something.
			return uncertain
		}
		select {
		case <-ctx.Done():
			return uncertain
		case <-tick.C:
		}
	}
	allowed := func() bool { return m.check(ctx) == "" && m.ordinaryInput(ctx, original) && sameStart() }
	ready := func() bool { return shellWaiting(ctx, start.waits()) && start.shellPrompt(ctx, m.host) }
	if !emptyShellLine(ctx, host, holder, start.shell, original.session, allowed, ready) {
		return uncertain
	}
	release, err := holder.HoldWrites(ctx)
	if err != nil {
		return uncertain
	}
	if !allowed() || !ready() {
		release()
		return uncertain
	}
	err = host.ResumeUsageMonitorShell(ctx, start.shell, original.session.HostID, original.session.Name, line)
	release()
	if err != nil {
		return uncertain
	}
	// Nothing more is typed: the pane is free during the wait.
	unlock()
	return m.confirmClaudeResumeWithin(ctx, hashes, respawnConfirmWindow(ctx))
}
