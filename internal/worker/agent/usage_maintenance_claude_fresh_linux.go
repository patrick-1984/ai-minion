//go:build linux && !android

package agent

import (
	"context"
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
	// plain: a plain shell (claudePlainPane), typed into only at its prompt.
	plain bool
}

// claudeShellHost types one literal command line into the shell a harness
// left.
type claudeShellHost interface {
	ResumeUsageMonitorShell(context.Context, term.PaneRef, string, string, string) error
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
func claudeFreshPane(ctx context.Context, current monitorSession) (claudeFreshStart, bool) {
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
	if !scripted && filepath.Base(strings.TrimPrefix(paneProc.Args[0], "-")) != shell {
		return none, false
	}
	// No conversation and nothing to submit in the script's own invocation.
	launch, ok := parseClaudeMaintenanceArgs(append([]string{"claude"}, invocation[1:]...))
	if !ok || launch.resume != "" || launch.continueRecent {
		return none, false
	}
	line, ok := term.LiteralLine(invocation)
	cwd, birth := procCwd(current.process.pid), agentdetect.ProcessBirth(paneProc.PID)
	if !ok || cwd == "" || birth == "" || procCwd(paneProc.PID) != cwd {
		return none, false
	}
	return claudeFreshStart{shell: term.PaneRef{ID: current.pane.ID, PID: paneProc.PID, Command: shell}, shellBirth: birth, cwd: cwd,
		start: start, invocation: line}, true
}

// A terminal whose pane runs a plain interactive shell: tmux started its
// default shell (the start command is empty) or a bare interactive shell, and
// the person typed claude into it. Claude Code is a job of that shell. After
// Claude Code has left by its own exit command, the same shell gets the
// command line it ran, with the held conversation, the model and the effort:
// the fresh-start shape without a script.

// claudeShellStart is the start of a pane whose own shell can start Claude
// Code again after its exit command: a fresh-start pane (claudeFreshPane) or
// a plain shell (claudePlainPane). The waiting code tells why there is none.
func claudeShellStart(ctx context.Context, current monitorSession) (claudeFreshStart, string) {
	if start, ok := claudeFreshPane(ctx, current); ok {
		return start, ""
	}
	return claudePlainPane(ctx, current)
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
// session holds now (plainRestartWords). A wrapper that replaced itself by
// the program (exec) leaves the program's path and arguments, its own
// additions included, and the new process is verified to name the held
// conversation, model and effort. The options must be ones this maintenance
// types (parseClaudeMaintenanceArgs) and literal words; otherwise the shape
// waits with wait_start_command.
func claudePlainPane(ctx context.Context, current monitorSession) (claudeFreshStart, string) {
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
	if !parsed || !literal {
		return none, "wait_start_command"
	}
	return claudeFreshStart{shell: term.PaneRef{ID: current.pane.ID, PID: paneProc.PID, Command: shell}, shellBirth: birth, cwd: cwd,
		start: start, invocation: line, plain: true}, ""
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

// shellPrompt is the positive evidence that a plain shell waits at its
// prompt: after Claude Code left, an idle shell without a child can still be
// running a builtin (a person typed "claude; read answer"), which would
// read the typed line. bash and zsh read a command line with their line
// editor, which turns canonical mode and echo off; a read builtin, cat or a
// shell without line editing reads in canonical mode. A fresh-start pane
// needs no such evidence: its script ends in exec of the login shell.
func (s claudeFreshStart) shellPrompt(ctx context.Context, host any) bool {
	if !s.plain {
		return true
	}
	prompts, ok := host.(paneShellHost)
	return ok && prompts.UsageMonitorShellPrompt(ctx, s.shell)
}

// words are the words of the script's invocation.
func (s claudeFreshStart) words() []string {
	words, _ := shellWords(s.invocation)
	return words
}

// line is the command line for the login shell: the script's own invocation
// with the held conversation and, unless the invocation names exactly these
// already, the model and effort of the session. The waiting code tells why
// there is none: the invocation names another model or effort, or only one
// of the two (wait_start_model), or a conversation, or the line cannot be
// typed literally (wait_start_command). For a plain shell the line starts
// the same program for what the session holds now (plainRestartWords).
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
	typed := slices.Clone(words)
	switch {
	case s.plain:
		typed = plainRestartWords(words, id, keeps)
	case launch.continueRecent || launch.resume != "":
		return "", "wait_start_command"
	case launch.model == keeps.model && launch.effort == keeps.effort:
		typed = append(typed, "--resume", id)
	case launch.model != "" || launch.effort != "":
		return "", "wait_start_model"
	default:
		typed = append(typed, "--resume", id, "--model", keeps.model, "--effort", keeps.effort)
	}
	// What the shell starts must read back as exactly this conversation,
	// model and effort.
	again, ok := parseClaudeMaintenanceArgs(append([]string{"claude"}, typed[1:]...))
	line, literal := term.LiteralLine(typed)
	sameModel := again.model == keeps.model || s.plain && claudePinnedModel(again.model, keeps.model)
	if !ok || !literal || again.resume != id || !sameModel || again.effort != keeps.effort {
		return "", "wait_start_command"
	}
	return line, ""
}

// plainRestartWords is the command line a plain shell gets to start the same
// program again for the conversation, model and effort the session holds
// now. The options of the job's command line are partly a wrapper's
// defaults, and the person may have changed model, effort and conversation
// since (/model, /effort, /clear): the values of --model, --effort and
// --resume (-r) are replaced by the held ones in place, --continue (-c) is
// dropped, and whichever of the three is missing is appended (--resume
// first). A --model that pins an explicit id of the held family
// (claudePinnedModel) stays: the status row names only the family. --settings
// and --permission-mode stay as they are. The words were accepted by
// parseClaudeMaintenanceArgs, so each option has its value.
func plainRestartWords(words []string, id string, keeps claudeStartOptions) []string {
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
			if claudePinnedModel(pinned, keeps.model) {
				value = pinned
			}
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

// claudePinnedModel reports whether model is an explicit model id of the
// family that alias names: not an alias itself, and the alias is one of its
// hyphen-separated parts, ignoring case ("claude-opus-5-5" for "opus").
func claudePinnedModel(model, alias string) bool {
	if alias == "" || !claudeMaintenanceModel.MatchString(model) || !strings.HasPrefix(strings.ToLower(model), "claude-") {
		return false
	}
	return slices.Contains(strings.Split(strings.ToLower(model), "-"), strings.ToLower(alias))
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
	if !filepath.IsAbs(profile) || filepath.Clean(profile) != profile || !filepath.IsAbs(cwd) || len(id) != 36 || !nativeConversationID(id) {
		return false
	}
	// From the profile directory down, each component is opened by its
	// name relative to the one before and is never a link: neither the
	// projects directory, nor the directory of this working directory, nor
	// the file can lead elsewhere. The answer is read from the opened file.
	const directory = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	at, err := unix.Open(profile, directory, 0)
	if err != nil {
		return false
	}
	defer func() { _ = unix.Close(at) }()
	for _, name := range []string{"projects", claudeProjectDir(filepath.Clean(cwd))} {
		next, err := unix.Openat(at, name, directory, 0)
		if err != nil {
			return false
		}
		_ = unix.Close(at)
		at = next
	}
	fd, err := unix.Openat(at, id+".jsonl", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		// Also a file its owner cannot read.
		return false
	}
	defer func() { _ = unix.Close(fd) }()
	var info unix.Stat_t
	if unix.Fstat(fd, &info) != nil {
		return false
	}
	return info.Mode&unix.S_IFMT == unix.S_IFREG && int(info.Uid) == os.Geteuid() && info.Mode&0o400 != 0 && info.Size > 0
}

// finishFreshClaude follows Claude Code's exit command in a pane that was
// started fresh. Once the Claude Code process is gone and the pane process
// is the idle login shell (the same process, in the foreground, with no
// child; a plain shell also at its prompt, shellPrompt), the command line is
// typed into that shell, once, under the store's write lock and the terminal
// host's own guards, and the new process is confirmed like any restart. If Claude Code does not leave, or the shell is
// not idle, nothing is typed and the result is uncertain: a later attempt
// looks at it again (lateClaudeResume).
func (m *usageMaintenanceRun) finishFreshClaude(ctx context.Context, original monitorSession, start claudeFreshStart, line string, unlock func()) ops.UsageMaintenanceResult {
	r := m.receipt
	uncertain := ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: r.Running, AvailableVersion: r.Available}
	host, hostOK := m.host.(claudeShellHost)
	holder, holds := m.state.(interface {
		HoldWrites(context.Context) (func(), error)
	})
	if !hostOK || !holds {
		return uncertain
	}
	wait, stop := context.WithTimeout(ctx, harnessRestartExit)
	defer stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for agentdetect.ProcessBirth(original.process.pid) == original.process.birth || !shellWaiting(wait, start.waits()) ||
		!start.shellPrompt(wait, m.host) {
		select {
		case <-wait.Done():
			// Claude Code did not leave, or its shell runs something.
			return uncertain
		case <-tick.C:
		}
	}
	release, err := holder.HoldWrites(ctx)
	if err != nil {
		return uncertain
	}
	if m.check(ctx) != "" || !m.ordinaryInput(ctx, original) || !shellWaiting(ctx, start.waits()) || !start.shellPrompt(ctx, m.host) {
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
	return m.confirmClaudeResumeWithin(ctx, respawnConfirmWindow(ctx))
}
