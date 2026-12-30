//go:build linux && !android

package agent

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/testutil/tmuxtest"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
	"github.com/patrick-1984/ai-minion/internal/worker/term/tmux"
)

// The directory of a working directory's conversations, as Claude Code
// names it, and what counts as a transcript.
func TestClaudeTranscriptOfAConversation(t *testing.T) {
	for cwd, want := range map[string]string{
		"/home/example/code/wb-1":   "-home-example-code-wb-1",
		"/home/example":             "-home-example",
		"/srv/a.b/c_d e":            "-srv-a-b-c-d-e",
		"/home/example/code/nh/sub": "-home-example-code-nh-sub",
	} {
		if got := claudeProjectDir(cwd); got != want {
			t.Errorf("project directory of %q = %q, want %q", cwd, got, want)
		}
	}
	const id = "5231dc71-a003-4bc4-9ae9-64efd85d1014"
	home := maintenanceFixtureHome(t, "")
	profile, cwd := filepath.Join(home, ".claude"), filepath.Join(home, "work")
	path := filepath.Join(profile, "projects", claudeProjectDir(cwd), id+".jsonl")
	if claudeTranscript(profile, cwd, id) {
		t.Fatal("a conversation without a projects directory can be resumed")
	}
	maintenanceTestWrite(t, path, nil, 0o600)
	if claudeTranscript(profile, cwd, id) {
		t.Fatal("an empty transcript counts")
	}
	maintenanceTestWrite(t, path, []byte("{}\n"), 0o600)
	if !claudeTranscript(profile, cwd, id) {
		t.Fatal("a transcript was not found")
	}
	if claudeTranscript(profile, filepath.Join(home, "elsewhere"), id) || claudeTranscript(profile, cwd, "ebcf1a65-b9f8-4656-8ca0-646e581ff55b") ||
		claudeTranscript(profile, cwd, "../"+id) || claudeTranscript("relative", cwd, id) {
		t.Fatal("another directory, conversation or path found the transcript")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "other.jsonl"), path); err != nil {
		t.Fatal(err)
	}
	maintenanceTestWrite(t, filepath.Join(home, "other.jsonl"), []byte("{}\n"), 0o600)
	if claudeTranscript(profile, cwd, id) {
		t.Fatal("a linked transcript counts")
	}
	// A file its owner cannot read.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	maintenanceTestWrite(t, path, []byte("{}\n"), 0o600)
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 && claudeTranscript(profile, cwd, id) {
		t.Fatal("an unreadable transcript counts")
	}
	if err := os.Chmod(path, 0o200); err != nil {
		t.Fatal(err)
	}
	if claudeTranscript(profile, cwd, id) {
		t.Fatal("a transcript without read permission for its owner counts")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if !claudeTranscript(profile, cwd, id) {
		t.Fatal("the transcript is not found any more")
	}
	// No component may be a link: not the directory of the working
	// directory, not the projects directory, not the profile.
	project := filepath.Join(profile, "projects", claudeProjectDir(cwd))
	for name, link := range map[string]string{"project directory": project, "projects directory": filepath.Join(profile, "projects"), "profile": profile} {
		moved := link + ".real"
		if err := os.Rename(link, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(moved, link); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s: fixture: the linked path does not lead to the transcript: %v", name, err)
		}
		if claudeTranscript(profile, cwd, id) {
			t.Errorf("a transcript behind a linked %s counts", name)
		}
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(moved, link); err != nil {
			t.Fatal(err)
		}
	}
	if !claudeTranscript(profile, cwd, id) {
		t.Fatal("the transcript is not found any more")
	}
}

// What a start script must show before its harness may be made to leave:
// the typed line repeats everything the script gave the harness, the exec of
// the login shell is reached whenever the harness has left, and the harness
// cannot run a second time.
func TestFreshStartScriptShapes(t *testing.T) {
	for script, want := range map[string]bool{
		// The workbench form and its plain relatives.
		`wb-session --wait-ready claude && bash -lic 'claude --model opus'; exec bash -l`: true,
		`cd /srv/work && claude; exec bash -l`:                                            true,
		"cd /srv/work\nbash -lic 'claude'\nexec bash -l":                                  true,
		`test -r /etc/profile && { cd /srv/work; bash -lic 'claude'; }; exec bash -l`:     true,
		`if test -d /srv/work; then cd /srv/work; fi; bash -lic 'claude'; exec bash -l`:   true,
		`( cd /srv/work && bash -lic 'claude' ); exec bash -l`:                            true,
		// The shell is reached only when the command before it failed, or
		// only when it succeeded.
		`bash -lic 'claude' || exec bash -l`: false,
		`bash -lic 'claude' && exec bash -l`: false,
		`claude || exec bash -l`:             false,
		// The script may end before its last command.
		`bash -lic 'claude' && exit; exec bash -l`:           false,
		`bash -lic 'claude'; exit 0; exec bash -l`:           false,
		`bash -lic 'claude'; exec true; exec bash -l`:        false,
		`{ bash -lic 'claude'; exec bash -l; }`:              false,
		`( bash -lic 'claude'; exec bash -l )`:               false,
		`if true; then bash -lic 'claude'; exec bash -l; fi`: false,
		// The harness may run again.
		`while true; do bash -lic 'claude'; done; exec bash -l`:   false,
		`until false; do claude; done; exec bash -l`:              false,
		`for i in 1 2; do bash -lic 'claude'; done; exec bash -l`: false,
		// Something the typed line would not repeat.
		`CLAUDE_CONFIG_DIR=/srv/profile bash -lic 'claude'; exec bash -l`:     false,
		`env CLAUDE_CONFIG_DIR=/srv/profile bash -lic 'claude'; exec bash -l`: false,
		`command bash -lic 'claude'; exec bash -l`:                            false,
		`CLAUDE_CONFIG_DIR=/srv/profile claude; exec bash -l`:                 false,
		`env -u HOME claude; exec bash -l`:                                    false,
		`nice bash -lic 'claude --model opus'; exec bash -l`:                  false,
	} {
		if _, _, ok := freshStartInvocation(script, "claude"); ok != want {
			t.Errorf("fresh start %q = %v, want %v", script, ok, want)
		}
	}
	// The earlier exec that only replaces the script by itself in a clean
	// environment (the tests' own form) stands before the harness.
	if _, _, ok := freshStartInvocation(`test -n "$CLEAN" || exec env -i CLEAN=1 /bin/bash -c "$BASH_EXECUTION_STRING"; cd /srv && bash -lic 'claude'; exec /bin/bash -l`, "claude"); !ok {
		t.Error("an exec before the harness refused the script")
	}
}

// The command line for the login shell of a fresh-start pane.
func TestClaudeFreshStartLine(t *testing.T) {
	const id = "5231dc71-a003-4bc4-9ae9-64efd85d1014"
	keeps := claudeStartOptions{model: "haiku", effort: "medium"}
	for invocation, want := range map[string]string{
		"claude":                               "claude --resume " + id + " --model haiku --effort medium",
		"claude --permission-mode auto":        "claude --permission-mode auto --resume " + id + " --model haiku --effort medium",
		"claude --model haiku --effort medium": "claude --model haiku --effort medium --resume " + id,
		"/opt/example/bin/claude --effort=medium --model=haiku": "/opt/example/bin/claude '--effort=medium' '--model=haiku' --resume " + id,
		// The person chose another model or effort since.
		"claude --model opus --effort medium": "claude --model haiku --effort medium --resume " + id,
		"claude --model haiku --effort high":  "claude --model haiku --effort medium --resume " + id,
		"claude --model haiku":                "claude --model haiku --resume " + id + " --effort medium",
	} {
		if line, wait := (claudeFreshStart{invocation: invocation}).line(id, keeps); wait != "" || line != want {
			t.Errorf("%q: line %q, waits for %q; want %q", invocation, line, wait, want)
		}
	}
	for invocation, want := range map[string]string{
		"claude --resume " + id:                 "wait_start_command",
		"claude --dangerously-skip-permissions": "wait_start_command",
		"":                                      "wait_start_command",
	} {
		if line, wait := (claudeFreshStart{invocation: invocation}).line(id, keeps); wait != want || line != "" {
			t.Errorf("%q: line %q, waits for %q; want %q", invocation, line, wait, want)
		}
	}
	if line, wait := (claudeFreshStart{invocation: "claude"}).line("latest", keeps); wait != "wait_start_command" || line != "" {
		t.Errorf("a conversation that is no id gave %q, %q", line, wait)
	}
	if line, wait := (claudeFreshStart{invocation: "claude"}).line(id, claudeStartOptions{model: "haiku;id", effort: "medium"}); wait != "wait_start_command" || line != "" {
		t.Errorf("a model that is no alias gave %q, %q", line, wait)
	}
}

// A terminal that was started fresh, the way a new workbench session is: its
// start script runs Claude Code once without a conversation, inside one
// login shell string, and then execs a login shell. Without Claude Code's
// own restart offer, Claude Code leaves by its exit command and that login
// shell gets the script's own invocation with the held conversation, the
// model and the effort, typed once. The same pane is restarted the same way
// the next time. Nothing is typed when the conversation was never used, when
// the session does not allow ordinary input or when the start names another
// model, and nothing is typed into the shell when Claude Code does not leave
// or the shell runs something. With the offer on the screen Claude Code's
// own /restart is used as before.
func TestUsageMaintenanceClaudeFreshStartPane(t *testing.T) {
	binary := maintenanceTestBinary(t)
	old, newer := maintenanceFixtureVersion(binary, maintenanceClaudeOld), maintenanceFixtureVersion(binary, maintenanceClaudeNew)
	const thread = "f1643221-937d-4479-a6c5-ec9f3a5cc00b"
	for _, tc := range []struct{ name, wanted, reason, typed string }{
		{"fresh", "resumed", "", "/exit\n"},
		{"alone", "resumed", "", "/exit\n"},
		{"offer", "resumed", "", "/restart\n"},
		{"unused", "installed", "wait_unused", ""},
		{"unshared", "installed", "wait_shared", ""},
		{"other_model", "resumed", "", "/exit\n"},
		{"unregistered", "installed", "wait_conversation", ""},
		{"twice", "installed", "wait_start_shape", ""},
		// The shell is reached only when Claude Code failed.
		{"shell_on_failure", "installed", "wait_start_shape", ""},
		// A profile given to the nested shell only.
		{"one_shot_profile", "installed", "wait_start_shape", ""},
		// The session is renamed between the decision and the keys.
		{"renamed", "installed", "", ""},
		// With the offer: the conversation was never used.
		{"offer_unused", "installed", "wait_unused", ""},
		{"stays", "uncertain", "", "/exit\n"},
		{"busy_shell", "uncertain", "", "/exit\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "alone" {
				previous := restartAloneAfter
				t.Cleanup(func() { restartAloneAfter = previous })
				restartAloneAfter = 300 * time.Millisecond
			}
			maintenanceTestClient(t, func(req *http.Request) (string, bool) {
				platform := "linux-x64"
				if runtime.GOARCH == "arm64" {
					platform = "linux-arm64"
				}
				if strings.HasSuffix(req.URL.Path, "/latest") {
					return maintenanceClaudeNew + "\n", true
				}
				for v, data := range map[string][]byte{maintenanceClaudeOld: old, maintenanceClaudeNew: newer} {
					if strings.HasSuffix(req.URL.Path, "/"+v+"/manifest.json") {
						return fmt.Sprintf(`{"version":%q,"platforms":{%q:{"checksum":%q}}}`, v, platform, fmt.Sprintf("%x", sha256.Sum256(data))), true
					}
				}
				return "", false
			})
			var host *usageMaintenanceTestHost
			ex, srv := realExecutorWith(t, func(_ *tmuxtest.Server, h term.SessionHost) term.SessionHost {
				host = &usageMaintenanceTestHost{Host: h.(*tmux.Host)}
				return host
			})
			workerID, owner, grant, state := maintenanceTestEnrollment(t, ex)
			home := maintenanceFixtureHome(t, "")
			profile := filepath.Join(home, ".claude")
			launcher := filepath.Join(home, ".local", "bin", "claude")
			versions := filepath.Join(home, ".local", "share", "claude", "versions")
			maintenanceTestWrite(t, filepath.Join(profile, "settings.json"), []byte(`{"statusLine":{"command":"minion _claude-export"}}`), 0o600)
			maintenanceTestWrite(t, filepath.Join(profile, ".credentials.json"), []byte("{}"), 0o600)
			maintenanceTestWrite(t, filepath.Join(home, ".usage-maintenance-fixture"), nil, 0o600)
			// The layout with the status row; the session uses Haiku.
			maintenanceTestWrite(t, filepath.Join(home, "layout-2135.fixture"), nil, 0o600)
			maintenanceTestWrite(t, filepath.Join(home, "status-row.fixture"), []byte("  Haiku 5.5 medium · project"), 0o600)
			maintenanceTestWrite(t, filepath.Join(home, "claude-transcripts.fixture"), nil, 0o600)
			maintenanceTestWrite(t, filepath.Join(home, ".bash_profile"), []byte("if [ -f \"$HOME/busy-login.fixture\" ]; then sleep 30; fi\n"), 0o600)
			transcript := filepath.Join(profile, "projects", claudeProjectDir(home), thread+".jsonl")
			if tc.name != "unused" && tc.name != "offer_unused" {
				// The conversation was used: Claude Code kept a transcript.
				maintenanceTestWrite(t, transcript, []byte("{}\n"), 0o600)
			}
			if tc.name == "offer" || tc.name == "offer_unused" {
				maintenanceTestWrite(t, filepath.Join(home, "offer.fixture"), nil, 0o600)
			}
			if tc.name == "stays" {
				maintenanceTestWrite(t, filepath.Join(home, "exit-ignored.fixture"), nil, 0o600)
			}
			maintenanceTestWrite(t, filepath.Join(versions, maintenanceClaudeOld), old, 0o700)
			if err := os.MkdirAll(filepath.Dir(launcher), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(versions, maintenanceClaudeOld), launcher); err != nil {
				t.Fatal(err)
			}
			invocation := launcher
			if tc.name == "other_model" {
				invocation = launcher + " --model opus --effort medium"
			}
			body := `bash -lic '` + invocation + `'`
			if tc.name == "twice" {
				// The script may run Claude Code a second time: it is not
				// known which invocation a new start would have to repeat.
				body += ` || ` + body
			}
			end := "; exec /bin/bash -l"
			switch tc.name {
			case "shell_on_failure":
				end = " || exec /bin/bash -l"
			case "one_shot_profile":
				body = "CLAUDE_CONFIG_DIR=" + profile + " " + body
			}
			script := `test -n "$CLEAN" || exec env -i CLEAN=1 HOME=` + home + ` PATH=/usr/bin:/bin TERM=xterm-256color /bin/bash -c "$BASH_EXECUTION_STRING"; ` +
				`cd ` + home + ` && : prepared claude && ` + body + end
			pane := srv.NewSession("maintenance", "/bin/bash", "-c", script)
			srv.WaitFor(pane, "Claude fixture "+maintenanceClaudeOld, 5*time.Second)
			// The scheduled claude update installed the newer release.
			maintenanceTestWrite(t, filepath.Join(versions, maintenanceClaudeNew), newer, 0o700)
			if err := os.Symlink(filepath.Join(versions, maintenanceClaudeNew), launcher+".next"); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(launcher+".next", launcher); err != nil {
				t.Fatal(err)
			}
			a, before := maintenanceTestTarget(t, ex, workerID, "claude", "Anthropic", "maintenance")
			register := func(p monitorProcess, version string) {
				t.Helper()
				_, started, _ := cutLast(p.birth, ":")
				maintenanceTestWrite(t, filepath.Join(profile, "sessions", fmt.Sprint(p.pid)+".json"),
					fmt.Appendf(nil, `{"pid":%d,"sessionId":%q,"procStart":%q,"version":%q,"status":"idle"}`, p.pid, thread, started, version), 0o600)
			}
			writeEvents := func(p monitorSession, kinds ...string) {
				t.Helper()
				for _, kind := range kinds {
					event := store.HarnessEvent{Harness: "claude", Session: p.session.Name, Pane: p.pane.ID, Created: p.session.Created.Unix(),
						ProcessPID: p.process.pid, ProcessBirth: p.process.birth, NativeID: ops.UsageID("claude-state-session", grant, thread), At: time.Now(), Kind: kind}
					if kind == "turn_succeeded" {
						event.Registry, event.SchedulesKnown = map[string]string{}, true
					}
					if err := state.RecordHarnessEvent(t.Context(), grant, event); err != nil {
						t.Fatal(err)
					}
				}
			}
			if tc.name != "unregistered" {
				register(before.process, maintenanceClaudeOld)
			}
			if tc.name == "alone" {
				// Nothing was ever recorded for this session.
				time.Sleep(restartAloneAfter + 150*time.Millisecond)
			} else {
				writeEvents(before, "turn_succeeded", "heartbeat")
			}
			switch tc.name {
			case "unshared":
				if err := state.SaveShare(store.ShareSelection{Mode: store.ShareSelect}); err != nil {
					t.Fatal(err)
				}
			case "renamed":
				// Ordinary input was allowed for a session of this name.
				host.beforeRestart = func() {
					if out, err := srv.Tmux("rename-session", "-t", pane, "another"); err != nil {
						t.Errorf("rename: %v: %s", err, out)
					}
				}
			case "busy_shell":
				// The login shell the script leaves starts a program.
				maintenanceTestWrite(t, filepath.Join(home, "busy-login.fixture"), nil, 0o600)
			}
			if tc.name == "stays" || tc.name == "busy_shell" {
				window := harnessRespawnConfirm
				t.Cleanup(func() { harnessRespawnConfirm = window })
				harnessRespawnConfirm = time.Second
			}
			// Stands in for the lifecycle hooks of the restarted process.
			done, stop := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(done)
				deadline := time.Now().Add(30 * time.Second)
				for time.Now().Before(deadline) {
					select {
					case <-stop:
						return
					default:
					}
					raw, _ := os.ReadFile(filepath.Join(home, "claude-start.fixture"))
					if strings.Contains(string(raw), "@"+maintenanceClaudeNew) {
						sessions, _ := host.ListUsageSessions(t.Context())
						for _, s := range sessions {
							if s.Name != "maintenance" {
								continue
							}
							p, _ := s.ActivePane()
							pid := usageDetector.Snapshot(usageProcTimeout).ForegroundPID(t.Context(), p.Ref.PID, "claude")
							if proc, reason := readMonitorProcess("claude", pid); reason == "" {
								register(proc, maintenanceClaudeNew)
								writeEvents(monitorSession{session: s, pane: p.Ref, process: proc}, "session_start", "turn_succeeded", "heartbeat")
								return
							}
						}
					}
					time.Sleep(100 * time.Millisecond)
				}
			}()
			got := maintenanceTestCall(t, ex, owner, a)
			close(stop)
			<-done
			if tc.name == "renamed" {
				if out, err := srv.Tmux("rename-session", "-t", "=another:", "maintenance"); err != nil {
					t.Fatalf("the session was not renamed before the keys: %v: %s", err, out)
				}
				srv.WaitFor(pane, "Claude fixture "+maintenanceClaudeOld, 5*time.Second)
			}
			starts := func() []string {
				raw, _ := os.ReadFile(filepath.Join(home, "claude-start.fixture"))
				var lines []string
				for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
					if strings.HasSuffix(line, "@"+maintenanceClaudeNew) {
						lines = append(lines, line)
					}
				}
				return lines
			}
			if got.Status != tc.wanted || got.Reason != tc.reason {
				t.Fatalf("result = %+v, want %s %s; starts %q, screen:\n%s", got, tc.wanted, tc.reason, starts(), srv.Capture(pane))
			}
			assertMaintenanceFixtureFile(t, filepath.Join(home, "restart.fixture"), tc.typed != "", tc.typed)
			if _, err := os.Stat(filepath.Join(home, "claude-not-found.fixture")); err == nil {
				t.Fatal("a conversation without a transcript was resumed")
			}
			if tc.wanted != "resumed" {
				// Nothing was typed into the shell, whatever was typed
				// into Claude Code.
				if lines := starts(); len(lines) != 0 {
					t.Fatalf("Claude Code was started again: %q", lines)
				}
				if history, err := srv.Tmux("capture-pane", "-p", "-J", "-S", "-200", "-t", pane); err != nil || strings.Contains(history, "--resume") {
					t.Fatalf("a command line was typed (%v):\n%s", err, history)
				}
				return
			}
			_, after := maintenanceTestTarget(t, ex, workerID, "claude", "Anthropic", "maintenance")
			image, err := os.Readlink(filepath.Join(procRoot, fmt.Sprint(after.process.pid), "exe"))
			if err != nil || image != filepath.Join(versions, maintenanceClaudeNew) || got.Binding == "" || after.pane.ID != before.pane.ID {
				t.Fatalf("the resumed process runs %q: %+v", image, got)
			}
			if tc.name == "offer" {
				// Claude Code's own restart, in place.
				if lines := starts(); len(lines) != 1 || after.process.pid != before.process.pid {
					t.Fatalf("restart in place: starts %q", lines)
				}
				return
			}
			// The login shell of the same pane process started it, once,
			// with the conversation, the model and the effort.
			want := "--resume " + thread + " --model haiku --effort medium @" + maintenanceClaudeNew
			if tc.name == "other_model" {
				// The script's own options, with the values the person chose.
				want = "--model haiku --effort medium --resume " + thread + " @" + maintenanceClaudeNew
			}
			if lines := starts(); len(lines) != 1 || lines[0] != want || after.pane.PID != before.pane.PID || after.process.pid == before.process.pid {
				t.Fatalf("starts on the new release = %q, want %q; pane process %d, before %d", lines, want, after.pane.PID, before.pane.PID)
			}
			receipt, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID)
			if err != nil || receipt.Phase != "resumed" || receipt.Model != "haiku" || receipt.Effort != "medium" {
				t.Fatalf("receipt = %+v, %v", receipt, err)
			}
			// The next update finds the same kind of pane: the pane
			// process is the script's login shell now, Claude Code is its
			// job and resumes the conversation, and the line would be the
			// same again.
			after.starts = host
			if _, wrapped := claudeWrappedPane(t.Context(), after); wrapped {
				t.Fatal("a fresh-start pane is taken for one whose start command resumes")
			}
			again, ok := claudeFreshPane(t.Context(), after, launcher)
			if !ok || again.shell.PID != before.pane.PID {
				t.Fatalf("the restarted pane is not recognised: %+v", again)
			}
			next := launcher + " " + strings.TrimSuffix(want, " @"+maintenanceClaudeNew)
			if line, wait := again.line(thread, claudeStartOptions{model: "haiku", effort: "medium"}); wait != "" || line != next {
				t.Fatalf("the next line = %q, %q", line, wait)
			}
			if _, detail := readClaudeMaintenance(t.Context(), after); detail != "" {
				t.Fatalf("the restarted pane is not maintained: %s", detail)
			}
		})
	}
}

// What a plain shell ran: the job it started, reduced to "claude" and the
// job's own options.
func TestPlainShellInvocation(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"claude"}, "claude"},
		{[]string{"claude", "--model", "opus"}, "claude --model opus"},
		// A wrapper that replaced itself by the program: its path stays.
		{[]string{"/home/example/.local/bin/claude", "--settings", "/opt/x/claude-settings.json"}, "/home/example/.local/bin/claude --settings /opt/x/claude-settings.json"},
		{[]string{"./claude"}, ""},
		{[]string{"bin/claude"}, ""},
		{[]string{"/opt/wb/../bin/claude"}, ""},
		{[]string{"/opt/wb/claude-dev"}, ""},
		// A wrapper script that stays between the shell and the program.
		{[]string{"bash", "/opt/wb/bin/claude"}, ""},
		{[]string{"/bin/bash", "/opt/wb/bin/claude", "--effort", "high"}, ""},
		{nil, ""},
	} {
		words, ok := plainShellInvocation(tc.args)
		if got := strings.Join(words, " "); ok != (tc.want != "") || got != tc.want {
			t.Errorf("%q = %q %v, want %q", tc.args, got, ok, tc.want)
		}
	}
	// The line a plain shell gets starts the same program for what the
	// session holds now: --model, --effort and --resume take the held
	// values in place, --continue goes, what is missing is appended, the
	// settings and the mode stay. A line an earlier restart typed is typed
	// again unchanged.
	const id, other = "5231dc71-a003-4bc4-9ae9-64efd85d1014", "ebcf1a65-b9f8-4656-8ca0-646e581ff55b"
	keeps := claudeStartOptions{model: "haiku", effort: "medium"}
	plain := func(words ...string) claudeFreshStart {
		line, ok := term.LiteralLine(words)
		if !ok {
			t.Fatalf("fixture words %q cannot be typed", words)
		}
		return claudeFreshStart{invocation: line, plain: true}
	}
	inline := `{"ultracode":true}`
	quoted, _ := term.LiteralWord(inline)
	for _, tc := range []struct {
		start claudeFreshStart
		want  string
	}{
		{plain("/abs/claude", "--model", "opus", "--effort", "medium", "--settings", "/opt/x/settings.json"),
			"/abs/claude --model haiku --effort medium --settings /opt/x/settings.json --resume " + id},
		{plain("claude", "--resume", other), "claude --resume " + id + " --model haiku --effort medium"},
		{plain("claude", "-r", other, "--effort", "high"), "claude --resume " + id + " --effort medium --model haiku"},
		{plain("claude", "-c"), "claude --resume " + id + " --model haiku --effort medium"},
		{plain("claude", "--continue", "--model", "opus"), "claude --model haiku --resume " + id + " --effort medium"},
		{plain("claude", "--model=opus", "--effort=high", "--permission-mode", "auto"), "claude '--model=haiku' '--effort=medium' --permission-mode auto --resume " + id},
		{plain("/abs/claude", "--settings", inline), "/abs/claude --settings " + quoted + " --resume " + id + " --model haiku --effort medium"},
		{plain("claude", "--resume", id, "--model", "haiku", "--effort", "medium"), "claude --resume " + id + " --model haiku --effort medium"},
		// A pinned id of the held family stays; one of another family goes.
		{plain("claude", "--model", "claude-haiku-5-5", "--effort", "high"), "claude --model claude-haiku-5-5 --effort medium --resume " + id},
		{plain("claude", "--model=claude-haiku-5"), "claude '--model=claude-haiku-5' --resume " + id + " --effort medium"},
		{plain("claude", "--model", "claude-opus-5-5"), "claude --model haiku --resume " + id + " --effort medium"},
	} {
		if line, wait := tc.start.line(id, keeps); wait != "" || line != tc.want {
			t.Errorf("%q: line %q, waits for %q; want %q", tc.start.invocation, line, wait, tc.want)
		}
	}
	for _, start := range []claudeFreshStart{plain("claude", "fix"), plain("claude", "-p"), plain("claude", "--dangerously-skip-permissions"),
		plain("claude", "--permission-mode", "bypassPermissions")} {
		if line, wait := start.line(id, keeps); wait != "wait_start_command" || line != "" {
			t.Errorf("%q: line %q, waits for %q", start.invocation, line, wait)
		}
	}
	// The line names the model the session uses: an alias follows its family,
	// an explicit id stays while the session uses exactly that model.
	for _, tc := range []struct{ named, shown, want string }{
		{"claude-haiku-5-5", "5.5", "claude-haiku-5-5"}, {"claude-haiku-5-5-20261001", "5.5", "claude-haiku-5-5-20261001"},
		{"claude-haiku-5", "5", "claude-haiku-5"}, {"claude-haiku-4-5", "5.5", "claude-haiku-5-5"}, {"claude-haiku-5", "5.5", "claude-haiku-5-5"},
		{"claude-haiku-5-5", "5", "claude-haiku-5"}, {"claude-haiku-5-5", "", "claude-haiku-5-5"},
		{"haiku", "5.5", "haiku"}, {"", "5.5", "haiku"}, {"opus", "5.5", "haiku"}, {"claude-opus-5-5", "5.5", "haiku"}, {"claude-haikus-5", "5", "haiku"},
	} {
		if got := (claudeStartOptions{model: "haiku", version: tc.shown, effort: "medium"}).modelFor(tc.named); got != tc.want {
			t.Errorf("a line naming %q while Haiku %s is used names %q next, want %q", tc.named, tc.shown, got, tc.want)
		}
	}
	// The profile a person gave that one command is named again.
	alt := plain("/abs/claude")
	alt.environment = "env 'CLAUDE_CONFIG_DIR=/srv/alt' /abs/claude"
	if line, wait := alt.line(id, keeps); wait != "" || line != "env 'CLAUDE_CONFIG_DIR=/srv/alt' /abs/claude --resume "+id+" --model haiku --effort medium" || !term.LiteralLineValid(line) {
		t.Errorf("line with a profile = %q, waits for %q", line, wait)
	}
	// A fresh-start script names no conversation and keeps its own model.
	for _, invocation := range []string{"claude --resume " + other, "claude --continue"} {
		if line, wait := (claudeFreshStart{invocation: invocation}).line(id, keeps); wait != "wait_start_command" || line != "" {
			t.Errorf("%q: line %q, waits for %q", invocation, line, wait)
		}
	}
}

// A terminal that runs tmux's default shell (no start command), into which
// the person typed claude: Claude Code is that shell's job. Without Claude
// Code's own restart offer, Claude Code leaves by its exit command and the
// same shell gets the command line it ran, with the held conversation, the
// model and the effort, typed once: plain "claude", with options of its own
// (options), through a wrapper that replaced itself by the program and added
// its defaults (wrapper), or the line an earlier restart of this kind typed,
// which is typed unchanged (again); the program's own path is typed back
// as it was started. A line that names another model (other_model), another
// conversation (other_conversation) or the most recent one (continue) starts
// it for what the session holds now. Nothing is typed when the shell is in
// another directory than Claude Code (other_dir), when the shell is no bash
// or zsh (sh_shell), or when the shell, after Claude Code left, reads a line
// itself instead of being at its prompt (read_after: Claude Code leaves, the
// line is not typed).
func TestUsageMaintenanceClaudePlainShell(t *testing.T) {
	binary := maintenanceTestBinary(t)
	old, newer := maintenanceFixtureVersion(binary, maintenanceClaudeOld), maintenanceFixtureVersion(binary, maintenanceClaudeNew)
	const thread = "f1643221-937d-4479-a6c5-ec9f3a5cc00b"
	const other = "ebcf1a65-b9f8-4656-8ca0-646e581ff55b"
	for _, tc := range []struct{ name, typed, wanted, reason, start string }{
		{"plain", "claude", "resumed", "", "--resume " + thread + " --model haiku --effort medium"},
		{"options", "claude --permission-mode auto", "resumed", "", "--permission-mode auto --resume " + thread + " --model haiku --effort medium"},
		{"wrapper", "claude", "resumed", "", "--model haiku --effort medium --resume " + thread},
		{"again", "claude --resume " + thread + " --model haiku --effort medium", "resumed", "", "--resume " + thread + " --model haiku --effort medium"},
		{"other_model", "claude --model opus --effort medium", "resumed", "", "--model haiku --effort medium --resume " + thread},
		{"other_conversation", "claude --resume " + other, "resumed", "", "--resume " + thread + " --model haiku --effort medium"},
		{"continue", "claude --continue", "resumed", "", "--resume " + thread + " --model haiku --effort medium"},
		// A pinned id of the family the status row shows stays.
		{"pinned", "claude --model claude-haiku-5-5 --effort high", "resumed", "", "--model claude-haiku-5-5 --effort medium --resume " + thread},
		// The session moved to another version of the family since.
		{"pinned_other", "claude --model claude-haiku-4-5 --effort high", "resumed", "", "--model claude-haiku-5-5 --effort medium --resume " + thread},
		// The profile was given to that one command.
		{"one_shot_profile", `CLAUDE_CONFIG_DIR="$HOME/alt" claude`, "resumed", "", "--resume " + thread + " --model haiku --effort medium"},
		// Only the person's own alias finds the program.
		{"alias_profile", `CLAUDE_CONFIG_DIR="$HOME/alt" claude`, "resumed", "", "--resume " + thread + " --model haiku --effort medium"},
		// The alias would name another profile than the person gave.
		{"other_alias_profile", `env CLAUDE_CONFIG_DIR="$HOME/alt" claude`, "resumed", "", "--resume " + thread + " --model haiku --effort medium"},
		// The shell runs another program than the path finds, or another env.
		{"hash_profile", `CLAUDE_CONFIG_DIR="$HOME/alt" claude`, "resumed", "", "--resume " + thread + " --model haiku --effort medium"},
		{"env_function_profile", `CLAUDE_CONFIG_DIR="$HOME/alt" claude`, "resumed", "", "--resume " + thread + " --model haiku --effort medium"},
		// bash's Ctrl-O runs a line of the history and puts the next one into
		// the editor: that one must not run with the start command.
		{"next_history_line", "", "resumed", "", "--resume " + thread + " --model haiku --effort medium"},
		// A question that reads one key takes the first one.
		{"key_question", "claude; read -rsn1 answer", "resumed", "", "--resume " + thread + " --model haiku --effort medium"},
		// Another job of the shell would be in the way after the exit.
		{"background_job", "sleep 90 & claude", "installed", "wait_activity", ""},
		// Claude Code shows its own suggestion for the next prompt.
		{"suggested", "claude", "resumed", "", "--resume " + thread + " --model haiku --effort medium"},
		{"other_dir", `cd / && (cd "$HOME" && exec claude)`, "installed", "wait_start_shape", ""},
		{"sh_shell", "claude", "installed", "wait_start_shape", ""},
		{"read_after", "claude; read answer", "uncertain", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			maintenanceTestClient(t, func(req *http.Request) (string, bool) {
				platform := "linux-x64"
				if runtime.GOARCH == "arm64" {
					platform = "linux-arm64"
				}
				if strings.HasSuffix(req.URL.Path, "/latest") {
					return maintenanceClaudeNew + "\n", true
				}
				for v, data := range map[string][]byte{maintenanceClaudeOld: old, maintenanceClaudeNew: newer} {
					if strings.HasSuffix(req.URL.Path, "/"+v+"/manifest.json") {
						return fmt.Sprintf(`{"version":%q,"platforms":{%q:{"checksum":%q}}}`, v, platform, fmt.Sprintf("%x", sha256.Sum256(data))), true
					}
				}
				return "", false
			})
			var host *usageMaintenanceTestHost
			ex, srv := realExecutorWith(t, func(_ *tmuxtest.Server, h term.SessionHost) term.SessionHost {
				host = &usageMaintenanceTestHost{Host: h.(*tmux.Host)}
				return host
			})
			workerID, owner, grant, state := maintenanceTestEnrollment(t, ex)
			home := maintenanceFixtureHome(t, "")
			profile := filepath.Join(home, ".claude")
			if strings.HasSuffix(tc.name, "_profile") {
				profile = filepath.Join(home, "alt")
				maintenanceTestWrite(t, filepath.Join(home, "claude-profile.fixture"), []byte(profile), 0o600)
			}
			if tc.name == "suggested" {
				maintenanceTestWrite(t, filepath.Join(home, "suggestion.fixture"), []byte("next fixture prompt"), 0o600)
			}
			launcher := filepath.Join(home, ".local", "bin", "claude")
			versions := filepath.Join(home, ".local", "share", "claude", "versions")
			maintenanceTestWrite(t, filepath.Join(profile, "settings.json"), []byte(`{"statusLine":{"command":"minion _claude-export"}}`), 0o600)
			maintenanceTestWrite(t, filepath.Join(profile, ".credentials.json"), []byte("{}"), 0o600)
			maintenanceTestWrite(t, filepath.Join(home, ".usage-maintenance-fixture"), nil, 0o600)
			// The layout with the status row; the session uses Haiku.
			maintenanceTestWrite(t, filepath.Join(home, "layout-2135.fixture"), nil, 0o600)
			maintenanceTestWrite(t, filepath.Join(home, "status-row.fixture"), []byte("  Haiku 5.5 medium · project"), 0o600)
			maintenanceTestWrite(t, filepath.Join(home, "claude-transcripts.fixture"), nil, 0o600)
			for _, id := range []string{thread, other} {
				maintenanceTestWrite(t, filepath.Join(profile, "projects", claudeProjectDir(home), id+".jsonl"), []byte("{}\n"), 0o600)
			}
			maintenanceTestWrite(t, filepath.Join(versions, maintenanceClaudeOld), old, 0o700)
			if err := os.MkdirAll(filepath.Dir(launcher), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(versions, maintenanceClaudeOld), launcher); err != nil {
				t.Fatal(err)
			}
			path := filepath.Dir(launcher) + ":/usr/bin:/bin"
			if tc.name == "wrapper" {
				// Like the workbench wrapper: it adds a default model and
				// effort only when the command line names none, and replaces
				// itself by the program.
				wrapper := filepath.Join(home, "wb", "claude")
				maintenanceTestWrite(t, wrapper, []byte("#!/bin/bash\nd=()\n"+
					"case \" $* \" in *\" --model \"*) ;; *) d+=(--model haiku) ;; esac\n"+
					"case \" $* \" in *\" --effort \"*) ;; *) d+=(--effort medium) ;; esac\n"+
					"exec \""+launcher+"\" \"${d[@]}\" \"$@\"\n"), 0o700)
				path = filepath.Dir(wrapper) + ":" + path
			}
			if tc.name == "alias_profile" {
				maintenanceTestWrite(t, filepath.Join(home, ".bashrc"), []byte("alias claude='PATH=\"$HOME/.local/bin:$PATH\" claude'\n"), 0o600)
				path = "/usr/bin:/bin"
			}
			if tc.name == "other_alias_profile" {
				maintenanceTestWrite(t, filepath.Join(home, ".bashrc"), []byte("alias claude='CLAUDE_CONFIG_DIR=\"$HOME/.claude\" claude'\n"), 0o600)
			}
			if tc.name == "hash_profile" {
				other := filepath.Join(home, "other", "claude")
				maintenanceTestWrite(t, other, []byte("#!/bin/bash\necho another program\n"), 0o700)
				path = filepath.Dir(other) + ":" + path
				maintenanceTestWrite(t, filepath.Join(home, ".bashrc"), []byte("hash -p "+launcher+" claude\n"), 0o600)
			}
			if tc.name == "env_function_profile" {
				maintenanceTestWrite(t, filepath.Join(home, ".bashrc"), []byte("env() { echo another program; }\n"), 0o600)
			}
			maintenanceTestWrite(t, filepath.Join(home, ".bash_history"), []byte("claude\ntouch from-history\n"), 0o600)
			// tmux starts its default shell, a login shell, which replaces
			// itself once by an interactive shell in a clean environment:
			// the pane process stays, and its start command stays empty.
			shell := "/bin/bash"
			if tc.name == "sh_shell" {
				shell = "/bin/sh"
			}
			maintenanceTestWrite(t, filepath.Join(home, ".bash_profile"), []byte(`test -n "$CLEAN" || exec env -i CLEAN=1 HOME=`+home+
				` PATH=`+path+` TERM=xterm-256color `+shell+` -i`+"\n"), 0o600)
			for _, option := range [][]string{{"set-option", "-g", "default-shell", "/bin/bash"}, {"set-environment", "-g", "HOME", home}} {
				if out, err := srv.Tmux(option...); err != nil {
					t.Fatalf("%q: %v: %s", option, err, out)
				}
			}
			if out, err := srv.Tmux("new-session", "-d", "-s", "maintenance", "-x", "200", "-y", "50", "-c", home); err != nil {
				t.Fatalf("new session: %v: %s", err, out)
			}
			pane := "=maintenance:"
			// The interactive shell runs, and its prompt is up.
			eventually(t, func() bool {
				out, err := srv.Tmux("display-message", "-p", "-t", pane, "#{pane_pid}")
				if err != nil {
					return false
				}
				raw, _ := os.ReadFile(filepath.Join(procRoot, strings.TrimSpace(out), "cmdline"))
				return string(raw) == shell+"\x00-i\x00" && strings.Contains(srv.Capture(pane), "$")
			})
			if tc.name == "next_history_line" {
				srv.SendKeys(pane, "Up", "Up", "C-o")
			} else {
				srv.SendKeys(pane, tc.typed, "Enter")
			}
			srv.WaitFor(pane, "Claude fixture "+maintenanceClaudeOld, 5*time.Second)
			// The scheduled claude update installed the newer release.
			maintenanceTestWrite(t, filepath.Join(versions, maintenanceClaudeNew), newer, 0o700)
			if err := os.Symlink(filepath.Join(versions, maintenanceClaudeNew), launcher+".next"); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(launcher+".next", launcher); err != nil {
				t.Fatal(err)
			}
			a, before := maintenanceTestTarget(t, ex, workerID, "claude", "Anthropic", "maintenance")
			register := func(p monitorProcess, version string) {
				t.Helper()
				_, started, _ := cutLast(p.birth, ":")
				maintenanceTestWrite(t, filepath.Join(profile, "sessions", fmt.Sprint(p.pid)+".json"),
					fmt.Appendf(nil, `{"pid":%d,"sessionId":%q,"procStart":%q,"version":%q,"status":"idle"}`, p.pid, thread, started, version), 0o600)
			}
			writeEvents := func(p monitorSession, kinds ...string) {
				t.Helper()
				for _, kind := range kinds {
					event := store.HarnessEvent{Harness: "claude", Session: p.session.Name, Pane: p.pane.ID, Created: p.session.Created.Unix(),
						ProcessPID: p.process.pid, ProcessBirth: p.process.birth, NativeID: ops.UsageID("claude-state-session", grant, thread), At: time.Now(), Kind: kind}
					if kind == "turn_succeeded" {
						event.Registry, event.SchedulesKnown = map[string]string{}, true
					}
					if err := state.RecordHarnessEvent(t.Context(), grant, event); err != nil {
						t.Fatal(err)
					}
				}
			}
			// The process holds the thread (for other_conversation: after
			// its clear command).
			register(before.process, maintenanceClaudeOld)
			writeEvents(before, "turn_succeeded", "heartbeat")
			// Stands in for the lifecycle hooks of the restarted process.
			done, stop := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(done)
				deadline := time.Now().Add(30 * time.Second)
				for time.Now().Before(deadline) {
					select {
					case <-stop:
						return
					default:
					}
					raw, _ := os.ReadFile(filepath.Join(home, "claude-start.fixture"))
					if strings.Contains(string(raw), "@"+maintenanceClaudeNew) {
						sessions, _ := host.ListUsageSessions(t.Context())
						for _, s := range sessions {
							if s.Name != "maintenance" {
								continue
							}
							p, _ := s.ActivePane()
							pid := usageDetector.Snapshot(usageProcTimeout).ForegroundPID(t.Context(), p.Ref.PID, "claude")
							if proc, reason := readMonitorProcess("claude", pid); reason == "" {
								register(proc, maintenanceClaudeNew)
								writeEvents(monitorSession{session: s, pane: p.Ref, process: proc}, "session_start", "turn_succeeded", "heartbeat")
								return
							}
						}
					}
					time.Sleep(100 * time.Millisecond)
				}
			}()
			got := maintenanceTestCall(t, ex, owner, a)
			close(stop)
			<-done
			starts := func() []string {
				raw, _ := os.ReadFile(filepath.Join(home, "claude-start.fixture"))
				var lines []string
				for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
					if strings.HasSuffix(line, "@"+maintenanceClaudeNew) {
						lines = append(lines, line)
					}
				}
				return lines
			}
			if got.Status != tc.wanted || got.Reason != tc.reason {
				t.Fatalf("result = %+v, want %s %s; starts %q, screen:\n%s", got, tc.wanted, tc.reason, starts(), srv.Capture(pane))
			}
			if tc.name == "read_after" {
				// Claude Code left; the shell's read builtin took the
				// terminal and got nothing.
				assertMaintenanceFixtureFile(t, filepath.Join(home, "restart.fixture"), true, "/exit\n")
				if history, err := srv.Tmux("capture-pane", "-p", "-J", "-S", "-200", "-t", pane); err != nil || strings.Contains(history, "--resume") || len(starts()) != 0 {
					t.Fatalf("a command line was typed into a read (%v):\n%s", err, history)
				}
				return
			}
			if tc.wanted != "resumed" {
				assertMaintenanceFixtureFile(t, filepath.Join(home, "restart.fixture"), false, "")
				if lines := starts(); len(lines) != 0 {
					t.Fatalf("Claude Code was started again: %q", lines)
				}
				return
			}
			assertMaintenanceFixtureFile(t, filepath.Join(home, "restart.fixture"), true, "/exit\n")
			_, after := maintenanceTestTarget(t, ex, workerID, "claude", "Anthropic", "maintenance")
			image, err := os.Readlink(filepath.Join(procRoot, fmt.Sprint(after.process.pid), "exe"))
			if err != nil || image != filepath.Join(versions, maintenanceClaudeNew) || got.Binding == "" || after.pane.ID != before.pane.ID {
				t.Fatalf("the resumed process runs %q: %+v", image, got)
			}
			// The same shell started it, once, with the conversation, the
			// model and the effort.
			if lines := starts(); len(lines) != 1 || lines[0] != tc.start+" @"+maintenanceClaudeNew || after.pane.PID != before.pane.PID ||
				after.process.pid == before.process.pid {
				t.Fatalf("starts on the new release = %q, want %q; pane process %d, before %d", lines, tc.start, after.pane.PID, before.pane.PID)
			}
			receipt, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID)
			if err != nil || receipt.Phase != "resumed" || receipt.Model != map[bool]string{true: "claude-haiku-5-5", false: "haiku"}[strings.HasPrefix(tc.name, "pinned")] || receipt.Effort != "medium" {
				t.Fatalf("receipt = %+v, %v", receipt, err)
			}
			// The next update finds the same kind of pane, and its shell
			// would get the line it ran this time, unchanged.
			after.starts = host
			again, wait := claudeShellStart(t.Context(), after, launcher)
			if wait != "" || again.shell.PID != before.pane.PID || again.start != "" {
				t.Fatalf("the restarted pane is not recognised: %+v, %q", again, wait)
			}
			command := "claude"
			if tc.name == "wrapper" {
				// The wrapper replaced itself by the program: its path is typed.
				command = launcher
			}
			if strings.HasSuffix(tc.name, "_profile") {
				// The program by its path: the alias counts no more.
				command = "/usr/bin/env 'CLAUDE_CONFIG_DIR=" + profile + "' " + launcher
			}
			if _, err := os.Stat(filepath.Join(home, "from-history")); err == nil {
				t.Fatal("the next line of the history was run")
			}
			if line, wait := again.line(thread, claudeStartOptions{model: "haiku", version: "5.5", effort: "medium"}); wait != "" || line != command+" "+tc.start {
				t.Fatalf("the next line = %q, %q", line, wait)
			}
			if _, detail := readClaudeMaintenance(t.Context(), after); detail != "" {
				t.Fatalf("the restarted pane is not maintained: %s", detail)
			}
		})
	}
}
