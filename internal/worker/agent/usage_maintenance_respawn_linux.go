//go:build linux && !android

package agent

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

// A pane whose own start command resumes the monitored conversation can be
// restarted by tmux: once the harness has left, respawn-pane runs the same
// start command again in the same pane. This is shared by the Codex and the
// Claude Code restart.

// paneRespawnHost respawns a pane under the guards of the monitor input.
type paneRespawnHost interface {
	paneStartHost
	RespawnUsageMonitor(context.Context, term.PaneRef, string, string, string, string) error
}

// paneRespawn is the verified start of a pane: the pane process (whose
// pid and birth the respawn guard and the confirmation check), its start
// command and start directory.
type paneRespawn struct {
	pane       term.PaneRef // pane id, pane process pid and its command name
	paneBirth  string
	start, dir string
	id         string // the conversation the start command resumes
	// The pane process's shell and its -c script, and whether tmux started
	// that process from separate words (asWords) or from one command line
	// run by its default shell: what a start command with another
	// conversation has to repeat.
	argv0, script string
	asWords       bool
}

// wrappedPane accepts the shape: the harness process runs in the terminal's
// foreground group as a descendant of the pane process through system
// shells only; the pane process is "<shell> -c <script>" and is what the
// pane's start command starts; the script runs the harness command exactly
// once, resuming conversation id, and names no other resume. Otherwise it
// returns the code of ops.UsageMaintenanceRestartReasons that refused.
func wrappedPane(ctx context.Context, current monitorSession, command, id string, resumeOf func([]string) (string, bool)) (paneRespawn, string) {
	host := current.starts
	if host == nil {
		return paneRespawn{}, "terminal"
	}
	if id == "" {
		return paneRespawn{}, "conversation"
	}
	lineage := maintenanceForegroundLineage(ctx, current)
	if len(lineage) < 2 || len(lineage) > 4 || lineage[0].PID != current.process.pid || lineage[len(lineage)-1].PID != current.pane.PID ||
		!lineage[0].Foreground() {
		return paneRespawn{}, "lineage"
	}
	for _, shell := range lineage[1:] {
		if !maintenanceSystemShell(shell.PID) {
			return paneRespawn{}, "lineage"
		}
	}
	paneProc := lineage[len(lineage)-1]
	if len(paneProc.Args) != 3 || paneProc.Args[1] != "-c" {
		return paneRespawn{}, "lineage"
	}
	start, dir, ok := host.UsageMonitorStart(ctx, current.pane)
	if reason := startCommandReason(start, ok, paneProc.Args); reason != "" {
		return paneRespawn{}, reason
	}
	if !startResumesOnly(paneProc.Args[2], command, id, resumeOf) {
		return paneRespawn{}, startScriptReason(paneProc.Args[2], command, id, resumeOf)
	}
	if dir == "" {
		dir = procCwd(paneProc.PID)
	}
	birth := agentdetect.ProcessBirth(paneProc.PID)
	if dir == "" || birth == "" {
		return paneRespawn{}, "start_unreadable"
	}
	words, split := shellWords(start)
	return paneRespawn{pane: term.PaneRef{ID: current.pane.ID, PID: paneProc.PID, Command: filepath.Base(strings.TrimPrefix(paneProc.Args[0], "-"))},
		paneBirth: birth, start: start, dir: dir, id: id,
		argv0: paneProc.Args[0], script: paneProc.Args[2], asWords: start != paneProc.Args[2] && split && slices.Equal(words, paneProc.Args)}, ""
}

// startInvocation returns the words of the one harness invocation of a start
// script, command first.
func startInvocation(script, command string) ([]string, bool) {
	commands, ok := shellCommands(script)
	if !ok {
		return nil, false
	}
	var found []string
	for _, words := range commands {
		i := commandWord(words)
		if i >= len(words) || filepath.Base(words[i]) != command {
			continue
		}
		if found != nil {
			return nil, false
		}
		found = append([]string{command}, words[i+1:]...)
	}
	return found, found != nil
}

// startResumeID reads the one conversation a start script resumes, when the
// script has the accepted shape for that conversation (startResumesOnly).
func startResumeID(script, command string, resumeOf func([]string) (string, bool)) (string, bool) {
	commands, ok := shellCommands(script)
	if !ok {
		return "", false
	}
	for _, words := range commands {
		i := commandWord(words)
		if i >= len(words) || filepath.Base(words[i]) != command {
			continue
		}
		id, ok := resumeOf(append([]string{command}, words[i+1:]...))
		if !ok || id == "" || !startResumesOnly(script, command, id, resumeOf) {
			return "", false
		}
		return id, true
	}
	return "", false
}

// startCommandReason refuses a start command tmux did not report (read is
// false) or that is not what started the pane process.
func startCommandReason(start string, read bool, argv []string) string {
	switch {
	case !read:
		return "start_unreadable"
	case !sameStartCommand(start, argv):
		return "start_mismatch"
	}
	return ""
}

// startScriptReason names why a start script was refused by
// startResumesOnly (resumeOf set) or freshStartInvocation (resumeOf nil):
// it does not end in a login shell, runs the harness more than once,
// resumes another conversation, or runs it in a way that is not read.
func startScriptReason(script, command, id string, resumeOf func([]string) (string, bool)) string {
	commands, ok := shellCommands(script)
	if !ok || splitsStrings(commands) {
		return "start_not_plain"
	}
	if len(commands) == 0 || !execsShell(commands[len(commands)-1]) {
		return "start_no_shell"
	}
	var invocations [][]string
	nested := 0
	for _, words := range commands {
		i := commandWord(words)
		if i < len(words) && filepath.Base(words[i]) == command {
			invocations = append(invocations, append([]string{command}, words[i+1:]...))
		} else if inner, ok := nestedShellString(words[min(i, len(words)):]); ok && strings.Contains(inner, command) {
			nested++
		}
	}
	if len(invocations)+nested > 1 {
		return "start_invocations"
	}
	if resumeOf != nil && len(invocations) == 1 {
		if resumed, ok := resumeOf(invocations[0]); ok && resumed != id {
			return "start_other"
		}
	}
	return "start_not_plain"
}

// codexResumeOf reads the conversation of a Codex invocation.
func codexResumeOf(words []string) (string, bool) {
	id, _, ok := parseCodexResume(words)
	return id, ok
}

// claudeResumeOf reads the conversation of a Claude Code invocation with
// the launch options the maintenance accepts.
func claudeResumeOf(words []string) (string, bool) {
	launch, ok := parseClaudeMaintenanceArgs(words)
	return launch.resume, ok
}

// sameStartCommand: tmux reruns the pane's start command, so it must be
// what started the running pane process: the shell's -c string itself, or
// the same argv written as one command line.
func sameStartCommand(start string, argv []string) bool {
	if start == argv[2] {
		return true
	}
	words, ok := shellWords(start)
	// tmux shows a one-string command quoted ("...") and runs it with its
	// default shell; a command given as words is shown word by word.
	return ok && (slices.Equal(words, argv) || len(words) == 1 && words[0] == argv[2])
}

// startResumesOnly reports whether a start script invokes the harness
// command exactly once, also counting invocations behind env, exec,
// command, nohup or time and in every branch; that invocation resumes the
// given conversation (resumeOf reads its words, command first); and the
// script ends in "exec <system shell>" so the pane stays open after the
// harness. A nested script naming the harness, command substitution, a
// here-document or unbalanced quotes is not read.
func startResumesOnly(script, command, id string, resumeOf func([]string) (string, bool)) bool {
	commands, ok := shellCommands(script)
	if !ok || len(commands) == 0 || !execsShell(commands[len(commands)-1]) || splitsStrings(commands) {
		return false
	}
	invocations := 0
	for _, words := range commands {
		for _, w := range words {
			if strings.ContainsAny(w, " \t\n;&|") && strings.Contains(w, command) {
				return false
			}
		}
		// env -S runs its value as a command line that is not read here.
		if slices.ContainsFunc(words, func(w string) bool { return filepath.Base(w) == "env" }) && slices.ContainsFunc(words, func(w string) bool {
			return strings.HasPrefix(w, "-S") || strings.HasPrefix(w, "--split-string")
		}) {
			return false
		}
		i := commandWord(words)
		if i >= len(words) || filepath.Base(words[i]) != command {
			continue
		}
		invocations++
		resumed, ok := resumeOf(append([]string{command}, words[i+1:]...))
		if !ok || resumed != id {
			return false
		}
	}
	return invocations == 1
}

// commandWord returns the index of the program a simple command runs,
// past assignments and the wrappers exec, command, nohup, time, ! and env
// (with its options and assignments).
func commandWord(words []string) int {
	i := 0
	for i < len(words) {
		switch w := words[i]; {
		case w == "command" && i+1 < len(words) && (words[i+1] == "-v" || words[i+1] == "-V"):
			// command -v only looks a name up.
			return len(words)
		case w == "exec" || w == "!" || w == "command" || w == "nohup" || w == "time" || shellAssignment(w):
			i++
		case w == "env":
			i++
			for i < len(words) && (strings.HasPrefix(words[i], "-") || shellAssignment(words[i])) {
				switch words[i] {
				case "-u", "--unset", "-C", "--chdir":
					// These take the next word as their value.
					i++
				case "-S", "--split-string":
					// Its value is itself a command line: treat the
					// word as the program so the caller refuses it.
					return i
				}
				if strings.HasPrefix(words[i], "-S") || strings.HasPrefix(words[i], "--split-string=") {
					return i
				}
				i++
			}
		default:
			return i
		}
	}
	return i
}

func shellAssignment(w string) bool {
	name, _, ok := strings.Cut(w, "=")
	if !ok || name == "" {
		return false
	}
	for i, r := range name {
		letter := r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		digit := i > 0 && r >= '0' && r <= '9'
		if !letter && !digit {
			return false
		}
	}
	return true
}

// execsShell: the command is "exec <system shell>" with only -l / -i
// style options, so the pane keeps an interactive shell after the harness.
func execsShell(words []string) bool {
	if len(words) < 2 || words[0] != "exec" {
		return false
	}
	switch filepath.Base(words[1]) {
	case "bash", "sh", "dash", "zsh":
	default:
		return false
	}
	return shellInteractive(words[1:])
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

// finishWrappedClaude follows the native restart of a Claude Code whose
// pane start command resumes the same conversation. If Claude restarts in
// place, the ordinary confirmation applies. If it leaves, and the pane's
// start script has finished (its process is now an interactive shell with
// no harness below it), tmux runs the start command again in the same
// pane and the new process is confirmed like a restart in place. If Claude
// neither restarts nor leaves within the bound, nothing more happens and
// the result is uncertain.
//
// resume names the conversation when the start command resumes another one
// (the process held it after Claude Code's clear command): tmux then runs
// the start command with that conversation in place of the old one, and
// that command becomes the pane's start command. Empty: the start command
// runs as it is. keeps names the model and effort the start command has to
// name as well; zero leaves them. respawns is false when a start by tmux
// could give the session another permission mode, model or effort: then only
// a restart in place is confirmed, and a pane left at its shell stays there
// with an uncertain result. sameStart is asked once more right before tmux
// starts it: a settings file may have changed since the keys. hashes are those
// of the verified release.
func (m *usageMaintenanceRun) finishWrappedClaude(ctx context.Context, original monitorSession, plan paneRespawn, resume string, keeps claudeStartOptions, respawns bool, sameStart func() bool, hashes []string, unlock func()) ops.UsageMaintenanceResult {
	r := m.receipt
	uncertain := ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: r.Running, AvailableVersion: r.Available}
	host, hostOK := original.starts.(paneRespawnHost)
	var replacement []string
	if resume == "" {
		resume = plan.id
	}
	if respawns && (resume != plan.id || keeps != (claudeStartOptions{})) {
		words, ok := plan.restarting("claude", resume, keeps, claudeResumeOf)
		if _, replaces := original.starts.(paneReplaceHost); !ok || words != nil && !replaces {
			return uncertain
		}
		replacement, plan.id = words, resume
	}
	holder, holds := m.state.(interface {
		HoldWrites(context.Context) (func(), error)
	})
	if !hostOK || !holds || len(hashes) == 0 {
		return uncertain
	}
	more := harnessExitWait(original.process)
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		if binding := m.resumedClaudeBinding(ctx, hashes); binding != "" {
			r.Phase, r.NewBinding = "resumed", binding
			if m.save(ctx, r) {
				return ops.UsageMaintenanceResult{Status: "resumed", Binding: binding, RunningVersion: r.Available, AvailableVersion: r.Available}
			}
			return uncertain
		}
		if agentdetect.ProcessBirth(original.process.pid) != original.process.birth && paneStartFinished(ctx, plan) {
			if !respawns {
				return uncertain
			}
			break
		}
		if !more() {
			// Claude neither restarted nor left: respawn nothing.
			return uncertain
		}
		select {
		case <-ctx.Done():
			return uncertain
		case <-tick.C:
		}
	}
	if words, ok := startInvocation(plan.script, "claude"); ok && r.Effort != keeps.effort {
		// Claude Code left on its own restart command: the start by tmux
		// names what the new process has to run with.
		r.Model, r.Effort = keeps.modelFor(namedModel(words)), keeps.effort
		if !m.save(ctx, r) {
			return uncertain
		}
	}
	release, err := holder.HoldWrites(ctx)
	if err != nil {
		return uncertain
	}
	// The start command reopens plan.id: only when that is the
	// conversation the restart was for.
	if m.check(ctx) != "" || !paneStartFinished(ctx, plan) || !sameStart() || r.Conversation != ops.UsageID("claude-state-session", m.grant, plan.id) ||
		r.Unobserved && !m.ordinaryInput(ctx, original) {
		release()
		return uncertain
	}
	if replacement != nil {
		err = original.starts.(paneReplaceHost).RespawnUsageMonitorAs(ctx, plan.pane, original.session.HostID, original.session.Name, plan.start, plan.dir, replacement)
	} else {
		err = host.RespawnUsageMonitor(ctx, plan.pane, original.session.HostID, original.session.Name, plan.start, plan.dir)
	}
	release()
	if err != nil {
		return uncertain
	}
	// Nothing more is typed: the pane is free during the long wait for a
	// start command that may first wait for its environment.
	unlock()
	return m.confirmClaudeResumeWithin(ctx, hashes, respawnConfirmWindow(ctx))
}

// paneStartFinished: the pane process is the same process, its start
// script has ended in an interactive shell and no Claude Code or Codex runs
// below it.
func paneStartFinished(ctx context.Context, plan paneRespawn) bool {
	if agentdetect.ProcessBirth(plan.pane.PID) != plan.paneBirth {
		return false
	}
	dir := openOwnedProc(plan.pane.PID)
	if dir == nil {
		return false
	}
	args := procCommandArgs(dir)
	_ = dir.Close()
	if !shellInteractive(args) || !maintenanceSystemShell(plan.pane.PID) {
		return false
	}
	// The shell itself holds the terminal and runs nothing.
	lineage, err := (agentdetect.ProcSource{Root: procRoot}).Ancestors(ctx, plan.pane.PID, plan.pane.PID)
	if err != nil || len(lineage) != 1 || !lineage[0].Foreground() || !lineage[0].Running() {
		return false
	}
	pid := strconv.Itoa(plan.pane.PID)
	if children, err := os.ReadFile(filepath.Join(procRoot, pid, "task", pid, "children")); err != nil || strings.TrimSpace(string(children)) != "" {
		return false
	}
	detector := usageDetector.Snapshot(usageProcTimeout)
	return detector.ForegroundPID(ctx, plan.pane.PID, "claude") <= 0 && detector.ForegroundPID(ctx, plan.pane.PID, "codex") <= 0
}

// freshStartInvocation reads a start script that started the harness
// without a conversation: it ends in "exec <system shell>" and runs the
// harness exactly once, directly or as the whole content of one nested
// "<system shell> -lic '<command>'" (-lc, -ic, -c). It returns that
// invocation's words and the shell the script execs. A nested string with
// more than one command, an expansion, a redirection or quoting is not
// read; nor is any other nested string naming the harness.
//
// The words are typed again later, so nothing may stand before the harness
// or before the nested shell that the typed line would not repeat: an
// assignment (a profile directory for this one command) or a wrapper (env,
// command, exec). And the script's control flow must show that its last
// command, the exec of the shell, is reached whenever the harness has left
// and that the harness cannot run a second time (freshStartFlow).
func freshStartInvocation(script, command string) ([]string, string, bool) {
	commands, ok := shellCommands(script)
	if !ok || len(commands) == 0 || !execsShell(commands[len(commands)-1]) || splitsStrings(commands) || !freshStartFlow(script) {
		return nil, "", false
	}
	var found [][]string
	harness := -1
	for at, words := range commands {
		if harness >= 0 && at < len(commands)-1 && len(words) > 0 && words[0] == "exec" {
			// Another exec after the harness: the last command may never run.
			return nil, "", false
		}
		i := commandWord(words)
		if i >= len(words) {
			continue
		}
		if inner, nested := nestedShellString(words[i:]); i != 0 && nested && strings.Contains(inner, command) {
			// An assignment or wrapper before the nested shell would be
			// lost by the replay as well.
			return nil, "", false
		}
		if filepath.Base(words[i]) == command || func() bool {
			inner, nested := nestedShellString(words[i:])
			return nested && strings.Contains(inner, command)
		}() {
			harness = at
		}
		if filepath.Base(words[i]) == command {
			if i != 0 {
				// An assignment or wrapper before it would be lost by the
				// replay; only the bare command and its options repeat.
				return nil, "", false
			}
			found = append(found, words)
			continue
		}
		if inner, nested := nestedShellString(words[i:]); nested && strings.Contains(inner, command) {
			if strings.ContainsAny(inner, "$`\\\"'();&|<>*?[]{}~#!\n\t") {
				return nil, "", false
			}
			cmds, ok := shellCommands(inner)
			if !ok || len(cmds) != 1 || commandWord(cmds[0]) != 0 || filepath.Base(cmds[0][0]) != command {
				return nil, "", false
			}
			found = append(found, cmds[0])
			continue
		}
		for _, w := range words {
			if strings.ContainsAny(w, " \t\n;&|") && strings.Contains(w, command) {
				return nil, "", false
			}
		}
	}
	if len(found) != 1 {
		return nil, "", false
	}
	return found[0], filepath.Base(commands[len(commands)-1][1]), true
}

// freshStartFlow reports whether a start script's control flow is plain
// enough to know what happens after the harness: the last command stands by
// itself at the top level, after ";" or a line break (not after "&&" or
// "||", which would make it depend on how the command before ended, and not
// inside a group or a compound command), no loop can run anything a second
// time, and nothing leaves the script early (exit, return). Quoted text is
// not looked at.
func freshStartFlow(script string) bool {
	rs := []rune(strings.TrimRight(script, " \t\n"))
	depth, last, lastSep := 0, -1, ""
	var word strings.Builder
	words := 0 // words of the current command
	endWord := func() bool {
		w := word.String()
		word.Reset()
		if w == "" {
			return true
		}
		first := words == 0
		words++
		switch w {
		case "while", "until", "for", "select", "done", "exit", "return", "break", "continue", "function", "case", "esac", "trap":
			if first {
				return false
			}
		case "{", "if":
			if first {
				depth++
				words = 0
			}
		case "}", "fi":
			if first {
				depth--
				words = 0
			}
		case "then", "else", "elif", "do":
			if first {
				words = 0
			}
		}
		return depth >= 0
	}
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '\\':
			i++
			word.WriteRune('x')
		case r == '\'':
			for i++; i < len(rs) && rs[i] != '\''; i++ {
			}
			word.WriteRune('x')
		case r == '"':
			for i++; i < len(rs) && rs[i] != '"'; i++ {
				if rs[i] == '\\' {
					i++
				}
			}
			word.WriteRune('x')
		case r == '#' && word.Len() == 0:
			for i < len(rs) && rs[i] != '\n' {
				i++
			}
			i--
		case r == ' ' || r == '\t':
			if !endWord() {
				return false
			}
		case r == '(' || r == ')':
			if !endWord() {
				return false
			}
			if r == '(' {
				depth++
			} else {
				depth--
			}
			if depth < 0 {
				return false
			}
			words = 0
		case r == ';' || r == '\n' || r == '&' || r == '|':
			if !endWord() {
				return false
			}
			sep := string(r)
			if (r == '&' || r == '|') && i+1 < len(rs) && rs[i+1] == r {
				sep += string(r)
				i++
			}
			if depth == 0 {
				last, lastSep = i, sep
			}
			words = 0
		default:
			word.WriteRune(r)
		}
	}
	if !endWord() || depth != 0 {
		return false
	}
	// What follows the last top-level separator is the last command, whole
	// (a script without one is a single command or one group).
	tail, ok := shellCommands(string(rs[last+1:]))
	return ok && len(tail) == 1 && execsShell(tail[0]) && (last < 0 || lastSep == ";" || lastSep == "\n")
}

// nestedShellString returns the command string of "<system shell>
// -<l|i|c...> '<string>'" with exactly one -c and nothing after the string.
func nestedShellString(words []string) (string, bool) {
	if len(words) < 3 {
		return "", false
	}
	switch filepath.Base(words[0]) {
	case "bash", "sh", "dash", "zsh":
	default:
		return "", false
	}
	cs := 0
	for _, option := range words[1 : len(words)-1] {
		if len(option) < 2 || option[0] != '-' || strings.Trim(option[1:], "lic") != "" {
			return "", false
		}
		cs += strings.Count(option, "c")
	}
	return words[len(words)-1], cs == 1
}

// splitsStrings reports whether a script runs env with -S/--split-string,
// which turns a word into a command line this reader does not follow.
func splitsStrings(commands [][]string) bool {
	for _, words := range commands {
		env := false
		for _, w := range words {
			if filepath.Base(w) == "env" {
				env = true
				continue
			}
			if env && (strings.HasPrefix(w, "-S") || strings.HasPrefix(w, "--split-string")) {
				return true
			}
		}
	}
	return false
}
