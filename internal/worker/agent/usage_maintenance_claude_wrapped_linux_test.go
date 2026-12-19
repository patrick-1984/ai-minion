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
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
	"github.com/patrick-1984/ai-minion/internal/worker/term/tmux"
)

func TestClaudeStartCommandParsing(t *testing.T) {
	const id = "f1643221-937d-4479-a6c5-ec9f3a5cc00b"
	wrapped := `: wb-restored claude ` + id + `; /opt/wb/wb-session --wait-ready claude && ( . /opt/wb/wb-tool-env claude && { cd "$HOME"; claude --model opus --effort medium --resume ` + id + `; } ); exec bash -l`
	for _, tc := range []struct {
		name, script, id string
		ok               bool
	}{
		{"wrapped", wrapped, id, true},
		{"other id", wrapped, "ebcf1a65-b9f8-4656-8ca0-646e581ff55b", false},
		{"two invocations", wrapped + "; claude --resume " + id, id, false},
		{"continue beside", strings.Replace(wrapped, "exec bash -l", "claude --continue", 1), id, false},
		{"unknown flag", strings.Replace(wrapped, "--effort medium", "--dangerously-skip-permissions", 1), id, false},
		{"no resume", strings.Replace(wrapped, "--resume "+id, "", 1), id, false},
		{"env branch", strings.Replace(wrapped, "exec bash -l", "env FOO=1 claude --continue || true; exec bash -l", 1), id, false},
		{"command wrapper", strings.Replace(wrapped, "exec bash -l", "command claude --continue; exec bash -l", 1), id, false},
		{"nested script", strings.Replace(wrapped, "exec bash -l", `bash -c "claude --continue"; exec bash -l`, 1), id, false},
		{"pane closes after", strings.TrimSuffix(wrapped, "; exec bash -l"), id, false},
		{"other shell end", strings.Replace(wrapped, "exec bash -l", "exec bash -c true", 1), id, false},
		{"test -r before", "test -r /etc/profile && " + wrapped, id, true},
	} {
		if got := startResumesOnly(tc.script, "claude", tc.id, claudeResumeOf); got != tc.ok {
			t.Errorf("%s: start resumes only = %v, want %v", tc.name, got, tc.ok)
		}
	}
}

// A Claude Code started by its pane's own start command (a shell -c
// script that resumes the conversation): after the scheduled `claude
// update` installed a newer release, the native /restart restarts it in
// place, or, if Claude leaves, tmux runs the start command again in the same
// pane. Refusals first: another conversation in the process than in the
// start command, two invocations in the start command (both keep today's
// launch_config answer), and a restart that neither happens nor leaves.
func TestUsageMaintenanceClaudeWrappedPane(t *testing.T) {
	binary := maintenanceTestBinary(t)
	old, newer := maintenanceFixtureVersion(binary, maintenanceClaudeOld), maintenanceFixtureVersion(binary, maintenanceClaudeNew)
	for _, tc := range []struct{ name, wanted, detail string }{
		{"in_place", "resumed", ""},
		{"layout_2135", "resumed", ""},
		{"leaves", "resumed", ""},
		{"fast_exit", "resumed", ""},
		{"swapped", "unsupported", "launch_config"},
		{"twice", "unsupported", "launch_config"},
		{"no_shell_end", "unsupported", "launch_config"},
		{"cleared", "installed", ""},
		{"busy_shell", "uncertain", ""},
		{"stuck", "uncertain", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			thread := "f1643221-937d-4479-a6c5-ec9f3a5cc00b"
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
			maintenanceTestWrite(t, filepath.Join(home, "offer.fixture"), nil, 0o600)
			maintenanceTestWrite(t, filepath.Join(versions, maintenanceClaudeOld), old, 0o700)
			if err := os.MkdirAll(filepath.Dir(launcher), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(versions, maintenanceClaudeOld), launcher); err != nil {
				t.Fatal(err)
			}
			invocation := launcher + " --model opus --effort medium --resume " + thread
			body := invocation
			switch tc.name {
			case "twice":
				body = invocation + " || " + invocation
			case "swapped":
				maintenanceTestWrite(t, filepath.Join(home, "claude-swap.fixture"), []byte("ebcf1a65-b9f8-4656-8ca0-646e581ff55b"), 0o600)
			case "layout_2135":
				maintenanceTestWrite(t, filepath.Join(home, "layout-2135.fixture"), nil, 0o600)
			case "leaves", "fast_exit":
				maintenanceTestWrite(t, filepath.Join(home, "restart-exits.fixture"), nil, 0o600)
			case "busy_shell":
				// The login shell left behind starts a foreground program.
				maintenanceTestWrite(t, filepath.Join(home, "restart-exits.fixture"), nil, 0o600)
				maintenanceTestWrite(t, filepath.Join(home, ".bashrc"), []byte("sleep 30\n"), 0o600)
			case "stuck":
				maintenanceTestWrite(t, filepath.Join(home, "restart-ignored.fixture"), nil, 0o600)
			}
			// The script cleans its environment once and runs the same
			// string again, so the pane process is "bash -c <script>".
			end := "; exec /bin/bash -i"
			if tc.name == "no_shell_end" {
				end = ""
			}
			script := `test -n "$CLEAN" || exec env -i CLEAN=1 HOME=` + home + ` PATH=/usr/bin:/bin TERM=xterm-256color /bin/bash -c "$BASH_EXECUTION_STRING"; ` +
				`: restored claude ` + thread + `; ( cd ` + home + ` && { ` + body + `; } )` + end
			pane := srv.NewSession("maintenance", "/bin/bash", "-c", script)
			srv.WaitFor(pane, "Claude fixture "+maintenanceClaudeOld, 5*time.Second)
			if err := os.Remove(filepath.Join(home, "claude-swap.fixture")); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			// The scheduled claude update installed the newer release.
			maintenanceTestWrite(t, filepath.Join(versions, maintenanceClaudeNew), newer, 0o700)
			if err := os.Symlink(filepath.Join(versions, maintenanceClaudeNew), launcher+".next"); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(launcher+".next", launcher); err != nil {
				t.Fatal(err)
			}
			a, before := maintenanceTestTarget(t, ex, workerID, "claude", "Anthropic", "maintenance")
			writeEvents := func(p monitorSession, sessionStart bool) {
				t.Helper()
				kinds := []string{"turn_succeeded", "heartbeat"}
				if sessionStart {
					kinds = append([]string{"session_start"}, kinds...)
				}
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
			if tc.name == "cleared" {
				// /clear started conversation B in the same process.
				thread = "ebcf1a65-b9f8-4656-8ca0-646e581ff55b"
			}
			writeEvents(before, false)
			thread = "f1643221-937d-4479-a6c5-ec9f3a5cc00b"
			if tc.name == "fast_exit" {
				// Claude leaves before the Worker could look at it again.
				host.afterRestart = func() {
					eventually(t, func() bool { return agentdetect.ProcessBirth(before.process.pid) != before.process.birth })
				}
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
						host, _ := ex.monitorHost()
						sessions, _ := host.ListUsageSessions(t.Context())
						for _, s := range sessions {
							if s.Name != "maintenance" {
								continue
							}
							p, _ := s.ActivePane()
							pid := usageDetector.Snapshot(usageProcTimeout).ForegroundPID(t.Context(), p.Ref.PID, "claude")
							if proc, reason := readMonitorProcess("claude", pid); reason == "" {
								writeEvents(monitorSession{session: s, pane: p.Ref, process: proc}, true)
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
			if got.Status != tc.wanted || got.Detail != tc.detail {
				raw, _ := os.ReadFile(filepath.Join(home, "claude-start.fixture"))
				t.Fatalf("result = %+v, want %s %s; starts %q", got, tc.wanted, tc.detail, raw)
			}
			if tc.name == "busy_shell" {
				out, err := srv.Tmux("display-message", "-p", "-t", pane, "#{pane_pid}")
				if err != nil || strings.TrimSpace(out) != fmt.Sprint(before.pane.PID) {
					t.Fatalf("the pane was respawned over a shell that runs a program (pane pid %q)", out)
				}
				assertMaintenanceFixtureFile(t, filepath.Join(home, "restart.fixture"), true, "/restart\n")
				return
			}
			_, after := maintenanceTestTarget(t, ex, workerID, "claude", "Anthropic", "maintenance")
			switch tc.name {
			case "in_place":
				if after.pane.PID != before.pane.PID || after.process.pid != before.process.pid {
					t.Fatal("a restart in place changed the pane or process")
				}
			case "leaves":
				if after.pane.PID == before.pane.PID || after.pane.ID != before.pane.ID || got.Binding == "" {
					t.Fatalf("the start command did not run again in the same pane: %+v", got)
				}
			case "stuck":
				if after.pane.PID != before.pane.PID || after.process != before.process {
					t.Fatal("the pane was respawned although Claude did not leave")
				}
			case "fast_exit":
				if after.pane.PID == before.pane.PID || got.Binding == "" {
					t.Fatalf("a fast exit was not followed by the respawn: %+v", got)
				}
			}
			if tc.wanted == "resumed" {
				image, err := os.Readlink(filepath.Join(procRoot, fmt.Sprint(after.process.pid), "exe"))
				if err != nil || image != filepath.Join(versions, maintenanceClaudeNew) {
					t.Fatalf("the resumed process runs %q", image)
				}
			}
			restarted := tc.name == "in_place" || tc.name == "layout_2135" || tc.name == "leaves" || tc.name == "fast_exit" || tc.name == "stuck" || tc.name == "busy_shell"
			assertMaintenanceFixtureFile(t, filepath.Join(home, "restart.fixture"), restarted, "/restart\n")
			assertMaintenanceFixtureFile(t, filepath.Join(home, "install.fixture"), false, "")
		})
	}
}
