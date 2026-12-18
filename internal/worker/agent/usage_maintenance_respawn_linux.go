//go:build linux && !android

package agent

import (
	"context"
	"path/filepath"
	"slices"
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
}

// wrappedPane accepts the shape: the harness process runs in the terminal's
// foreground group as a descendant of the pane process through system
// shells only; the pane process is "<shell> -c <script>" and is what the
// pane's start command starts; the script runs the harness command exactly
// once, resuming conversation id, and names no other resume.
func wrappedPane(ctx context.Context, current monitorSession, command, id string, resumeOf func([]string) (string, bool)) (paneRespawn, bool) {
	host := current.starts
	if host == nil || id == "" {
		return paneRespawn{}, false
	}
	lineage := maintenanceForegroundLineage(ctx, current)
	if len(lineage) < 2 || len(lineage) > 4 || lineage[0].PID != current.process.pid || lineage[len(lineage)-1].PID != current.pane.PID ||
		!lineage[0].Foreground() {
		return paneRespawn{}, false
	}
	for _, shell := range lineage[1:] {
		if !maintenanceSystemShell(shell.PID) {
			return paneRespawn{}, false
		}
	}
	paneProc := lineage[len(lineage)-1]
	if len(paneProc.Args) != 3 || paneProc.Args[1] != "-c" {
		return paneRespawn{}, false
	}
	start, dir, ok := host.UsageMonitorStart(ctx, current.pane)
	if !ok || !sameStartCommand(start, paneProc.Args) || !startResumesOnly(paneProc.Args[2], command, id, resumeOf) {
		return paneRespawn{}, false
	}
	if dir == "" {
		dir = procCwd(paneProc.PID)
	}
	birth := agentdetect.ProcessBirth(paneProc.PID)
	if dir == "" || birth == "" {
		return paneRespawn{}, false
	}
	return paneRespawn{pane: term.PaneRef{ID: current.pane.ID, PID: paneProc.PID, Command: filepath.Base(strings.TrimPrefix(paneProc.Args[0], "-"))},
		paneBirth: birth, start: start, dir: dir}, true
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
	return ok && slices.Equal(words, argv)
}

// startResumesOnly reports whether a start script runs exactly one
// invocation of the harness command, that invocation resumes the given
// conversation (resumeOf reads it from the invocation's words, command
// first), and the script names no other resume. A script with command
// substitution, a here-document or unbalanced quotes is not read.
func startResumesOnly(script, command, id string, resumeOf func([]string) (string, bool)) bool {
	commands, ok := shellCommands(script)
	if !ok {
		return false
	}
	invocations, resumes := 0, 0
	for _, words := range commands {
		for _, w := range words {
			if w == "resume" || w == "--resume" || w == "-r" || strings.HasPrefix(w, "--resume=") {
				resumes++
			}
		}
		i := 0
		for i < len(words) && (words[i] == "exec" || words[i] == "!" || words[i] == "command" || strings.Contains(words[i], "=") && !strings.HasPrefix(words[i], "-")) {
			i++
		}
		if i >= len(words) || filepath.Base(words[i]) != command {
			continue
		}
		invocations++
		resumed, ok := resumeOf(append([]string{command}, words[i+1:]...))
		if !ok || resumed != id {
			return false
		}
	}
	return invocations == 1 && resumes == 1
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
func (m *usageMaintenanceRun) finishWrappedClaude(ctx context.Context, original monitorSession, plan paneRespawn) ops.UsageMaintenanceResult {
	r := m.receipt
	uncertain := ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: r.Running, AvailableVersion: r.Available}
	host, hostOK := original.starts.(paneRespawnHost)
	holder, holds := m.state.(interface {
		HoldWrites(context.Context) (func(), error)
	})
	hashes := claudeReleaseHashes(ctx, r.Available)
	if !hostOK || !holds || len(hashes) == 0 {
		return uncertain
	}
	wait, stop := context.WithTimeout(ctx, harnessRestartExit)
	defer stop()
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		if binding := m.resumedClaudeBinding(wait, hashes); binding != "" {
			r.Phase, r.NewBinding = "resumed", binding
			if m.save(wait, r) {
				return ops.UsageMaintenanceResult{Status: "resumed", Binding: binding, RunningVersion: r.Available, AvailableVersion: r.Available}
			}
			return uncertain
		}
		if agentdetect.ProcessBirth(original.process.pid) != original.process.birth && paneStartFinished(wait, plan) {
			break
		}
		select {
		case <-wait.Done():
			// Claude neither restarted nor left: respawn nothing.
			return uncertain
		case <-tick.C:
		}
	}
	release, err := holder.HoldWrites(ctx)
	if err != nil {
		return uncertain
	}
	if m.check(ctx) != "" || !paneStartFinished(ctx, plan) {
		release()
		return uncertain
	}
	err = host.RespawnUsageMonitor(ctx, plan.pane, original.session.HostID, original.session.Name, plan.start, plan.dir)
	release()
	if err != nil {
		return uncertain
	}
	return m.confirmClaudeResumeWithin(ctx, harnessRespawnConfirm)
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
	detector := usageDetector.Snapshot(usageProcTimeout)
	return detector.ForegroundPID(ctx, plan.pane.PID, "claude") <= 0 && detector.ForegroundPID(ctx, plan.pane.PID, "codex") <= 0
}
