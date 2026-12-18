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
	const thread = "f1643221-937d-4479-a6c5-ec9f3a5cc00b"
	for _, tc := range []struct{ name, wanted, detail string }{
		{"in_place", "resumed", ""},
		{"leaves", "resumed", ""},
		{"swapped", "unsupported", "launch_config"},
		{"twice", "unsupported", "launch_config"},
		{"stuck", "uncertain", ""},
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
			ex, srv := realExecutorWith(t, func(_ *tmuxtest.Server, h term.SessionHost) term.SessionHost {
				return &usageMaintenanceTestHost{Host: h.(*tmux.Host)}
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
			case "leaves":
				maintenanceTestWrite(t, filepath.Join(home, "restart-exits.fixture"), nil, 0o600)
			case "stuck":
				maintenanceTestWrite(t, filepath.Join(home, "restart-ignored.fixture"), nil, 0o600)
			}
			// The script cleans its environment once and runs the same
			// string again, so the pane process is "bash -c <script>".
			script := `test -n "$CLEAN" || exec env -i CLEAN=1 HOME=` + home + ` PATH=/usr/bin:/bin TERM=xterm-256color /bin/bash -c "$BASH_EXECUTION_STRING"; ` +
				`: restored claude ` + thread + `; ( cd ` + home + ` && { ` + body + `; } ); exec /bin/bash -i`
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
			writeEvents(before, false)
			// Stands in for the lifecycle hooks of the restarted process.
			done := make(chan struct{})
			go func() {
				defer close(done)
				deadline := time.Now().Add(30 * time.Second)
				for time.Now().Before(deadline) {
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
			if tc.wanted != "resumed" {
				// Nothing restarted: no lifecycle evidence is coming.
				_ = os.WriteFile(filepath.Join(home, "claude-start.fixture"), []byte("@"+maintenanceClaudeNew+"\n"), 0o600)
			}
			<-done
			if got.Status != tc.wanted || got.Detail != tc.detail {
				raw, _ := os.ReadFile(filepath.Join(home, "claude-start.fixture"))
				t.Fatalf("result = %+v, want %s %s; starts %q", got, tc.wanted, tc.detail, raw)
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
			}
			if tc.wanted == "resumed" {
				image, err := os.Readlink(filepath.Join(procRoot, fmt.Sprint(after.process.pid), "exe"))
				if err != nil || image != filepath.Join(versions, maintenanceClaudeNew) {
					t.Fatalf("the resumed process runs %q", image)
				}
			}
			restarted := tc.name == "in_place" || tc.name == "leaves" || tc.name == "stuck"
			assertMaintenanceFixtureFile(t, filepath.Join(home, "restart.fixture"), restarted, "/restart\n")
			assertMaintenanceFixtureFile(t, filepath.Join(home, "install.fixture"), false, "")
		})
	}
}
