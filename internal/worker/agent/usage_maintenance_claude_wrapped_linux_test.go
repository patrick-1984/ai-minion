//go:build linux && !android

package agent

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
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
//
// After Claude Code's clear command the process holds another conversation
// than its start command names (cleared_*): with Claude Code's own registry
// entry of that process the restart is for the current conversation, in
// place or, when Claude leaves, by a start command that names it instead.
// Without the entry it waits. A session left alone (alone_*) has no
// lifecycle event at all: the registry names its conversation and calls it
// idle, a status line heartbeat does not count as activity, and a restart
// whose new process records nothing either is confirmed from its registry
// entry. It needs a process older than the window (alone_young), a session
// that allows ordinary input (alone_unshared), the same answers once more
// under the store's write lock (alone_busy_at_fence), and a new process that
// records nothing rather than something else (alone_ended). A registry
// entry that is not idle refuses with lifecycle evidence too
// (cleared_busy_entry), and a start command that names the old conversation
// anywhere but in its leading marker and its resume argument is not
// rewritten (cleared_elsewhere).
//
// Without Claude Code's restart offer on the screen (no_offer_*), Claude
// Code leaves by its own exit command, typed once, and tmux runs the start
// command again. A restart that was not confirmed in time (late_*) is
// settled by a later attempt without typing: confirmed when the restarted
// process is there, decided anew when the old release still runs, and left
// alone while the receipt is fresh.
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
		{"cleared_in_place", "resumed", ""},
		{"cleared_leaves", "resumed", ""},
		{"alone_in_place", "resumed", ""},
		{"alone_leaves", "resumed", ""},
		{"alone_silent", "resumed", ""},
		{"alone_cleared_leaves", "resumed", ""},
		{"alone_cleared_line_leaves", "resumed", ""},
		{"alone_busy", "installed", ""},
		{"alone_unregistered", "installed", ""},
		{"alone_stale_entry", "installed", ""},
		{"alone_recent", "installed", ""},
		{"alone_young", "installed", ""},
		{"alone_unshared", "installed", ""},
		{"alone_busy_at_fence", "installed", ""},
		{"alone_ended", "uncertain", ""},
		{"cleared_busy_entry", "installed", ""},
		{"cleared_elsewhere", "installed", ""},
		{"no_offer_exits", "resumed", ""},
		{"no_offer_alone_cleared_exits", "resumed", ""},
		{"late_confirmed", "resumed", ""},
		{"late_retry", "resumed", ""},
		// The restart is tried once more and never a third time.
		{"late_stuck", "uncertain", ""},
		// Only an earlier generation of the same process is retained.
		{"late_alone_silent", "resumed", ""},
		// Claude left, tmux started it again, and the new process (another
		// pid) reported only after the confirmation had given up.
		{"late_respawned_leaves", "resumed", ""},
		// The start command would give another mode than the screen shows.
		{"no_offer_mode_differs", "installed", ""},
		{"no_offer_mode_equal_exits", "resumed", ""},
		{"no_offer_mode_unknown", "installed", ""},
		// The status row does not tell the model and effort to keep.
		{"no_offer_status_unknown", "installed", ""},
		// The start command names another model than the session uses (the
		// person chose it since): the session's own takes its place.
		{"no_offer_other_model_exits", "resumed", ""},
		// A background job of the start command outlives Claude Code: tmux
		// would not start it again. One below a nested shell would end with
		// the pane, and Claude Code's own /restart can end in an exit too.
		{"no_offer_job_exits", "installed", ""},
		{"no_offer_nested_job_exits", "installed", ""},
		{"offered_job", "installed", ""},
		// The start command names the conversation in a second place.
		{"no_offer_command_fixed", "installed", ""},
		// The conversation has no transcript: there is nothing to resume.
		{"unused", "installed", ""},
		// tmux could not pass the start directory on.
		{"apostrophe_dir", "unsupported", "launch_config"},
		{"busy_shell", "uncertain", ""},
		{"stuck", "uncertain", ""},
		// Claude left after its own restart command, and the start command
		// would give another mode than the screen showed, or the session's
		// model and effort are not known: tmux does not start it.
		{"left_mode_unknown", "uncertain", ""},
		// The launcher in the start command adds a mode of its own, which
		// only the command line of the running process shows.
		{"left_launcher_mode", "uncertain", ""},
		{"no_offer_launcher_mode", "installed", ""},
		// The settings give another mode from the moment Claude left.
		{"left_settings_changed", "uncertain", ""},
		// Nothing is fetched and no connection is needed once it left.
		{"manifest_gone_leaves", "resumed", ""},
		{"link_lost_leaves", "resumed", ""},
		// The start command pins the model the session uses.
		{"no_offer_pinned_exits", "resumed", ""},
		// Claude Code shows its own suggestion for the next prompt.
		{"suggested_leaves", "resumed", ""},
		{"no_offer_suggested_exits", "resumed", ""},
		{"left_status_unknown", "uncertain", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			thread := "f1643221-937d-4479-a6c5-ec9f3a5cc00b"
			const other = "ebcf1a65-b9f8-4656-8ca0-646e581ff55b"
			alone := strings.Contains(tc.name, "alone_")
			cleared := strings.Contains(tc.name, "cleared")
			exits := strings.HasSuffix(tc.name, "exits")
			leaves := strings.HasSuffix(tc.name, "leaves") || exits
			late := strings.HasPrefix(tc.name, "late_")
			// The start by tmux gives the mode the screen shows.
			sameMode := leaves && tc.name != "no_offer_mode_equal_exits" || tc.name == "fast_exit" || tc.name == "left_status_unknown"
			if alone && tc.name != "alone_young" {
				// The fixture process is a moment old, not an hour.
				previous := restartAloneAfter
				t.Cleanup(func() { restartAloneAfter = previous })
				restartAloneAfter = 300 * time.Millisecond
			}
			var offline atomic.Bool
			maintenanceTestClient(t, func(req *http.Request) (string, bool) {
				if offline.Load() {
					return "", false
				}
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
			settings := `{"statusLine":{"command":"minion _claude-export"}}`
			if sameMode {
				// The mode a start without the option gives is configured.
				settings = `{"statusLine":{"command":"minion _claude-export"},"permissions":{"defaultMode":"auto"}}`
			}
			manual := strings.HasSuffix(tc.name, "launcher_mode") || tc.name == "left_settings_changed"
			if manual {
				settings = `{"statusLine":{"command":"minion _claude-export"},"permissions":{"defaultMode":"manual"}}`
				maintenanceTestWrite(t, filepath.Join(home, "mode-row.fixture"), []byte("⏸ manual mode on"), 0o600)
			}
			if strings.Contains(tc.name, "suggested") {
				maintenanceTestWrite(t, filepath.Join(home, "suggestion.fixture"), []byte("next fixture prompt"), 0o600)
			}
			maintenanceTestWrite(t, filepath.Join(profile, "settings.json"), []byte(settings), 0o600)
			maintenanceTestWrite(t, filepath.Join(profile, ".credentials.json"), []byte("{}"), 0o600)
			// Both conversations have been used: Claude Code keeps a
			// transcript of each, and the fixture resumes only those.
			maintenanceTestWrite(t, filepath.Join(home, "claude-transcripts.fixture"), nil, 0o600)
			for _, id := range []string{thread, other} {
				maintenanceTestWrite(t, filepath.Join(profile, "projects", claudeProjectDir(home), id+".jsonl"), []byte("{}\n"), 0o600)
			}
			maintenanceTestWrite(t, filepath.Join(home, ".usage-maintenance-fixture"), nil, 0o600)
			if !strings.Contains(tc.name, "no_offer") {
				maintenanceTestWrite(t, filepath.Join(home, "offer.fixture"), nil, 0o600)
			}
			maintenanceTestWrite(t, filepath.Join(versions, maintenanceClaudeOld), old, 0o700)
			if err := os.MkdirAll(filepath.Dir(launcher), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(versions, maintenanceClaudeOld), launcher); err != nil {
				t.Fatal(err)
			}
			invocation := launcher + " --model opus --effort medium --resume " + thread
			// The model and effort the session uses, by its status row. The
			// exit path writes them into the start command, which names
			// none here: a launcher would otherwise add its own default.
			kept := "opus"
			switch tc.name {
			case "no_offer_mode_differs":
				invocation = launcher + " --model opus --effort medium --permission-mode auto --resume " + thread
			case "no_offer_mode_equal_exits":
				invocation = launcher + " --permission-mode auto --resume " + thread
			case "no_offer_pinned_exits":
				kept = "claude-opus-5-5"
				invocation = launcher + " --model claude-opus-5-5 --effort medium --resume " + thread
			case "no_offer_suggested_exits":
				invocation = launcher + " --resume " + thread
			case "left_launcher_mode", "no_offer_launcher_mode":
				wrapper := filepath.Join(home, "wb", "claude")
				maintenanceTestWrite(t, wrapper, []byte("#!/bin/sh\nexec "+launcher+" --permission-mode auto \"$@\"\n"), 0o700)
				invocation = wrapper + " --model opus --effort medium --resume " + thread
			case "no_offer_exits":
				// The person switched this session to another model.
				kept = "haiku"
				maintenanceTestWrite(t, filepath.Join(home, "status-row.fixture"), []byte("  Haiku 5.5 medium · project"), 0o600)
				invocation = launcher + " --resume " + thread
			case "no_offer_alone_cleared_exits", "no_offer_status_unknown", "no_offer_command_fixed":
				invocation = launcher + " --resume " + thread
			case "no_offer_other_model_exits":
				kept = "haiku"
				maintenanceTestWrite(t, filepath.Join(home, "status-row.fixture"), []byte("  Haiku 5.5 medium · project"), 0o600)
			}
			if tc.name == "no_offer_status_unknown" || tc.name == "left_status_unknown" {
				maintenanceTestWrite(t, filepath.Join(home, "status-row.fixture"), []byte("  Opus 5.5 (1M context) medium · project"), 0o600)
			}
			if exits || sameMode || manual || tc.name == "no_offer_status_unknown" || tc.name == "no_offer_command_fixed" {
				// This layout has the status row and shows "auto mode on".
				maintenanceTestWrite(t, filepath.Join(home, "layout-2135.fixture"), nil, 0o600)
			}
			body := invocation
			switch tc.name {
			case "twice":
				body = invocation + " || " + invocation
			case "swapped":
				maintenanceTestWrite(t, filepath.Join(home, "claude-swap.fixture"), []byte("ebcf1a65-b9f8-4656-8ca0-646e581ff55b"), 0o600)
			case "layout_2135":
				maintenanceTestWrite(t, filepath.Join(home, "layout-2135.fixture"), nil, 0o600)
			case "leaves", "fast_exit", "cleared_leaves", "alone_leaves", "alone_cleared_leaves", "alone_cleared_line_leaves", "late_respawned_leaves",
				"left_mode_unknown", "left_status_unknown", "left_launcher_mode", "left_settings_changed", "manifest_gone_leaves", "link_lost_leaves",
				"suggested_leaves":
				maintenanceTestWrite(t, filepath.Join(home, "restart-exits.fixture"), nil, 0o600)
			case "late_retry", "late_stuck":
				// The first restart is typed and does nothing.
				maintenanceTestWrite(t, filepath.Join(home, "restart-ignored.fixture"), nil, 0o600)
			case "no_offer_command_fixed":
				body = "FIXTURE_LOG=" + home + "/" + thread + ".log " + invocation
			case "cleared_elsewhere":
				// The conversation id is also part of a path.
				body = "FIXTURE_LOG=" + home + "/" + thread + ".log " + invocation
			case "cleared_in_place":
				// Claude Code restarts into the conversation it holds.
				maintenanceTestWrite(t, filepath.Join(home, "wrong-resume.fixture"), nil, 0o600)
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
			job := ""
			switch tc.name {
			case "no_offer_job_exits", "offered_job":
				job = "sleep 90 & "
			case "no_offer_nested_job_exits":
				body = "sleep 90 & " + body
			}
			script := `: restored claude ` + thread + `; test -n "$CLEAN" || exec env -i CLEAN=1 HOME=` + home + ` PATH=/usr/bin:/bin TERM=xterm-256color /bin/bash -c "$BASH_EXECUTION_STRING"; ` +
				job + `( cd ` + home + ` && { ` + body + `; } )` + end
			var pane string
			switch tc.name {
			case "apostrophe_dir":
				dir := filepath.Join(t.TempDir(), "it's here")
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if out, err := srv.Tmux("new-session", "-d", "-s", "maintenance", "-x", "200", "-y", "50", "-c", dir, "--", "/bin/bash", "-c", script); err != nil {
					t.Fatalf("new session: %v: %s", err, out)
				}
				pane = "maintenance:"
			case "alone_cleared_line_leaves":
				// The workbench shape: one command line that tmux runs with
				// its default shell and shows quoted as the start command.
				if out, err := srv.Tmux("set-option", "-g", "default-shell", "/bin/bash"); err != nil {
					t.Fatalf("default shell: %v: %s", err, out)
				}
				if out, err := srv.Tmux("new-session", "-d", "-s", "maintenance", "-x", "200", "-y", "50", "--", script); err != nil {
					t.Fatalf("new session: %v: %s", err, out)
				}
				pane = "maintenance:"
			default:
				pane = srv.NewSession("maintenance", "/bin/bash", "-c", script)
			}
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
			// Claude Code's own registry entry of a process.
			register := func(p monitorProcess, id, version, status string) {
				t.Helper()
				_, started, _ := cutLast(p.birth, ":")
				if tc.name == "alone_stale_entry" {
					started += "0" // left behind by an earlier process with this pid
				}
				maintenanceTestWrite(t, filepath.Join(profile, "sessions", fmt.Sprint(p.pid)+".json"),
					fmt.Appendf(nil, `{"pid":%d,"sessionId":%q,"procStart":%q,"version":%q,"status":%q}`, p.pid, id, started, version, status), 0o600)
			}
			writeKinds := func(p monitorSession, kinds ...string) {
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
			writeEvents := func(p monitorSession, sessionStart bool) {
				t.Helper()
				if sessionStart {
					writeKinds(p, "session_start", "turn_succeeded", "heartbeat")
					return
				}
				writeKinds(p, "turn_succeeded", "heartbeat")
			}
			// The conversation the process holds, and the restart is for.
			held := thread
			if cleared {
				// /clear started conversation B in the same process.
				held = other
			}
			thread = held
			switch {
			case !alone:
				writeEvents(before, false)
			case tc.name == "late_alone_silent":
				// An earlier generation of this very process, hours old:
				// retained, and no evidence of any later restart.
				if _, err := state.DB().ExecContext(t.Context(), `INSERT INTO harness_events(session,pane,created,pid,birth,harness,native,kind,entity,registry,at)
					VALUES(?,?,?,?,?,'claude',?,'session_start','','null',?)`, before.session.Name, before.pane.ID, before.session.Created.Unix(),
					before.process.pid, before.process.birth, ops.UsageID("claude-state-session", grant, held), time.Now().Add(-2*time.Hour).UnixNano()); err != nil {
					t.Fatal(err)
				}
			case tc.name == "alone_in_place":
				// The status line repaints on a timer: not an activity.
				writeKinds(before, "heartbeat")
			}
			switch {
			case tc.name == "cleared" || tc.name == "alone_unregistered" || !alone && !cleared:
			case tc.name == "alone_busy" || tc.name == "cleared_busy_entry":
				register(before.process, held, maintenanceClaudeOld, "busy")
			default:
				register(before.process, held, maintenanceClaudeOld, "idle")
			}
			if alone && tc.name != "alone_young" {
				// Older than the shortened window, with nothing recorded in it.
				time.Sleep(restartAloneAfter + 150*time.Millisecond)
			}
			switch tc.name {
			case "alone_recent":
				// The conversation ended a moment ago: nothing is known yet.
				writeKinds(before, "session_end")
			case "alone_unshared":
				// The access map authorizes the call; the session itself
				// does not allow ordinary input.
				if err := state.SaveShare(store.ShareSelection{Mode: store.ShareSelect}); err != nil {
					t.Fatal(err)
				}
			case "unused":
				// Nothing was ever said in the conversation the process holds.
				if err := os.Remove(filepath.Join(profile, "projects", claudeProjectDir(home), held+".jsonl")); err != nil {
					t.Fatal(err)
				}
			case "alone_busy_at_fence":
				// Claude Code starts working after every check passed once.
				t.Cleanup(func() { claudeBeforeFinalCheck = nil })
				claudeBeforeFinalCheck = func() { register(before.process, held, maintenanceClaudeOld, "busy") }
			}
			if tc.name == "fast_exit" {
				// Claude leaves before the Worker could look at it again.
				host.afterRestart = func() {
					eventually(t, func() bool { return agentdetect.ProcessBirth(before.process.pid) != before.process.birth })
				}
			}
			// Stands in for the lifecycle hooks of the restarted process.
			done, stop, hold := make(chan struct{}), make(chan struct{}), make(chan struct{})
			if tc.name == "late_respawned_leaves" {
				// The start command takes longer than the confirmation waits.
				window := harnessRespawnConfirm
				t.Cleanup(func() { harnessRespawnConfirm = window })
				harnessRespawnConfirm = time.Second
			}
			if tc.name != "late_confirmed" && tc.name != "late_alone_silent" && tc.name != "late_respawned_leaves" {
				close(hold)
			}
			go func() {
				defer close(done)
				deadline := time.Now().Add(30 * time.Second)
				for time.Now().Before(deadline) {
					select {
					case <-stop:
						return
					default:
					}
					select {
					case <-hold:
					default:
						// The hooks of the restarted process are late.
						time.Sleep(50 * time.Millisecond)
						continue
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
								if tc.name == "alone_ended" {
									// The new process reports, but nothing
									// that says it is this conversation at rest.
									// The report lands before the registry
									// entry: an idle entry over complete
									// silence is a confirmed restart, so the
									// other order would let a confirmation
									// that looks in between succeed.
									writeKinds(monitorSession{session: s, pane: p.Ref, process: proc}, "session_end")
									register(proc, held, maintenanceClaudeNew, "idle")
									return
								}
								if tc.name == "alone_silent" || tc.name == "late_alone_silent" {
									// The exporter stays silent: only Claude
									// Code's registry tells of the new process.
									register(proc, held, maintenanceClaudeNew, "idle")
									return
								}
								writeEvents(monitorSession{session: s, pane: p.Ref, process: proc}, true)
								return
							}
						}
					}
					time.Sleep(100 * time.Millisecond)
				}
			}()
			var got ops.UsageMaintenanceResult
			switch tc.name {
			case "left_settings_changed":
				host.afterRestart = func() {
					maintenanceTestWrite(t, filepath.Join(profile, "settings.json"), []byte(strings.Replace(settings, "manual", "auto", 1)), 0o600)
				}
			case "manifest_gone_leaves":
				host.afterRestart = func() { offline.Store(true) }
			}
			if tc.name == "link_lost_leaves" {
				ctx, lose := context.WithCancel(t.Context())
				host.afterRestart = lose
				maintenanceTestStream(ctx, t, ex, owner, a)
				// Nobody waits for the answer any more; the receipt keeps it.
				eventually(t, func() bool {
					receipt, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID)
					got = ops.UsageMaintenanceResult{Status: receipt.Phase, Binding: receipt.NewBinding}
					return err == nil && receipt.Phase == "resumed"
				})
			} else {
				got = maintenanceTestCall(t, ex, owner, a)
			}
			if late {
				// The restart was typed and not confirmed in time.
				if got.Status != "uncertain" {
					t.Fatalf("first attempt = %+v, want uncertain", got)
				}
				assertMaintenanceFixtureFile(t, filepath.Join(home, "restart.fixture"), true, "/restart\n")
				attempt := func() ops.UsageMaintenanceResult {
					t.Helper()
					a.AttemptID = ops.NewUUIDv7()
					a.Monitor.ExpiresAt = time.Now().Add(45 * time.Second).UnixMilli()
					return maintenanceTestCall(t, ex, owner, a)
				}
				// Another attempt, while the receipt is fresh, only waits.
				if fresh := attempt(); fresh.Status != "uncertain" {
					t.Fatalf("attempt on a fresh receipt = %+v, want uncertain", fresh)
				}
				assertMaintenanceFixtureFile(t, filepath.Join(home, "restart.fixture"), true, "/restart\n")
				previous := restartLateAfter
				t.Cleanup(func() { restartLateAfter = previous })
				restartLateAfter = 0
				switch tc.name {
				case "late_stuck":
					// Asked once more, Claude Code does nothing again. The
					// further looks only observe.
					for i := range 3 {
						if again := attempt(); again.Status != "uncertain" {
							t.Fatalf("late attempt %d = %+v, want uncertain", i+1, again)
						}
						assertMaintenanceFixtureFile(t, filepath.Join(home, "restart.fixture"), true, "/restart\n/restart\n")
					}
				case "late_confirmed", "late_alone_silent", "late_respawned_leaves":
					// The restarted process reports at last.
					close(hold)
					<-done
				default:
					// Claude Code would restart now, were it asked again.
					if err := os.Remove(filepath.Join(home, "restart-ignored.fixture")); err != nil {
						t.Fatal(err)
					}
				}
				got = attempt()
			}
			close(stop)
			<-done
			if got.Status != tc.wanted || got.Detail != tc.detail {
				raw, _ := os.ReadFile(filepath.Join(home, "claude-start.fixture"))
				t.Fatalf("result = %+v, want %s %s; starts %q", got, tc.wanted, tc.detail, raw)
			}
			if wait := map[string]string{"cleared": "wait_conversation", "alone_unregistered": "wait_conversation", "alone_stale_entry": "wait_conversation",
				"alone_busy": "wait_activity", "alone_recent": "wait_activity", "alone_young": "wait_activity", "alone_unshared": "wait_shared",
				"cleared_busy_entry": "wait_activity", "cleared_elsewhere": "wait_conversation",
				"no_offer_mode_differs": "wait_start_mode", "no_offer_launcher_mode": "wait_start_mode", "no_offer_mode_unknown": "wait_start_mode",
				"no_offer_status_unknown": "wait_status_row",
				"no_offer_command_fixed":  "wait_start_command", "unused": "wait_unused", "no_offer_job_exits": "wait_activity",
				"no_offer_nested_job_exits": "wait_activity", "offered_job": "wait_activity"}[tc.name]; got.Reason != wait {
				t.Fatalf("waiting reason = %q, want %q", got.Reason, wait)
			}
			if tc.name == "busy_shell" {
				out, err := srv.Tmux("display-message", "-p", "-t", pane, "#{pane_pid}")
				if err != nil || strings.TrimSpace(out) != fmt.Sprint(before.pane.PID) {
					t.Fatalf("the pane was respawned over a shell that runs a program (pane pid %q)", out)
				}
				assertMaintenanceFixtureFile(t, filepath.Join(home, "restart.fixture"), true, "/restart\n")
				return
			}
			if strings.HasPrefix(tc.name, "left_") {
				out, err := srv.Tmux("display-message", "-p", "-t", pane, "#{pane_pid}")
				raw, _ := os.ReadFile(filepath.Join(home, "claude-start.fixture"))
				if err != nil || strings.TrimSpace(out) != fmt.Sprint(before.pane.PID) || strings.Contains(string(raw), "@"+maintenanceClaudeNew) {
					t.Fatalf("tmux started the session again (pane pid %q, starts %q)", out, raw)
				}
				return
			}
			_, after := maintenanceTestTarget(t, ex, workerID, "claude", "Anthropic", "maintenance")
			if strings.Contains(tc.name, "job") {
				assertMaintenanceFixtureFile(t, filepath.Join(home, "restart.fixture"), false, "")
				if after.pane.PID != before.pane.PID || after.process.pid != before.process.pid {
					t.Fatal("a session with a background job was restarted")
				}
				return
			}
			switch tc.name {
			case "in_place":
				if after.pane.PID != before.pane.PID || after.process.pid != before.process.pid {
					t.Fatal("a restart in place changed the pane or process")
				}
			case "leaves", "alone_leaves", "late_respawned_leaves", "manifest_gone_leaves", "link_lost_leaves", "suggested_leaves":
				if after.pane.PID == before.pane.PID || after.pane.ID != before.pane.ID || got.Binding == "" {
					t.Fatalf("the start command did not run again in the same pane: %+v", got)
				}
			case "cleared_in_place", "alone_in_place", "alone_silent":
				if after.pane.PID != before.pane.PID || after.process.pid != before.process.pid {
					t.Fatal("a restart in place changed the pane or process")
				}
			case "late_confirmed", "late_retry", "late_alone_silent":
				if after.pane.PID != before.pane.PID || after.process.pid != before.process.pid || got.Binding == "" {
					t.Fatalf("a restart in place changed the pane or process: %+v", got)
				}
			case "no_offer_exits", "no_offer_mode_equal_exits", "no_offer_other_model_exits", "no_offer_pinned_exits", "no_offer_suggested_exits":
				if after.pane.PID == before.pane.PID || after.pane.ID != before.pane.ID || got.Binding == "" {
					t.Fatalf("the start command did not run again in the same pane: %+v", got)
				}
			case "cleared_leaves", "alone_cleared_leaves", "alone_cleared_line_leaves", "no_offer_alone_cleared_exits":
				// tmux ran the start command with the held conversation in
				// place of the one it named, once, and keeps it as the
				// pane's start command.
				start, err := srv.Tmux("display-message", "-p", "-t", pane, "#{pane_start_command}")
				if err != nil || after.pane.PID == before.pane.PID || after.pane.ID != before.pane.ID || got.Binding == "" ||
					strings.Contains(start, "f1643221-937d-4479-a6c5-ec9f3a5cc00b") || strings.Count(start, other) != 2 {
					t.Fatalf("the pane was not started again for the held conversation: %+v, start %q, %v", got, start, err)
				}
				after.starts = host
				if again, ok := claudeWrappedPane(t.Context(), after); !ok || again.id != other {
					t.Fatalf("the new start command is not the pane's own: %+v", again)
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
			if tc.wanted == "resumed" {
				// Exactly one start on the new release, resuming the held
				// conversation and no other.
				raw, _ := os.ReadFile(filepath.Join(home, "claude-start.fixture"))
				starts := 0
				for _, line := range strings.Split(string(raw), "\n") {
					if !strings.HasSuffix(line, "@"+maintenanceClaudeNew) {
						continue
					}
					starts++
					if !strings.Contains(line, "--resume "+held) || leaves && !exits && !strings.Contains(line, "--model opus --effort medium") ||
						exits && !strings.Contains(line, "--resume "+held+" --model "+kept+" --effort medium") && line != strings.TrimPrefix(invocation, launcher+" ")+" @"+maintenanceClaudeNew {
						t.Fatalf("the restarted Claude was started as %q, want conversation %s", line, held)
					}
				}
				if starts != 1 {
					t.Fatalf("the new release started %d times: %q", starts, raw)
				}
			}
			if exits {
				// The pane's start command names the model and effort the
				// session had, once, directly after the conversation; the
				// next update finds nothing to add.
				start, err := srv.Tmux("display-message", "-p", "-t", pane, "#{pane_start_command}")
				after.starts = host
				plan, wrapped := claudeWrappedPane(t.Context(), after)
				words, ok := plan.restarting("claude", held, claudeStartOptions{model: strings.TrimSuffix(strings.TrimPrefix(kept, "claude-"), "-5-5"), version: "5.5", effort: "medium"}, claudeResumeOf)
				if err != nil || strings.Count(start, "--model") != 1 || strings.Count(start, "--effort") != 1 ||
					!strings.Contains(start, "--resume "+held+" --model "+kept+" --effort medium") && tc.name != "no_offer_pinned_exits" || !wrapped || !ok || words != nil {
					t.Fatalf("start command after the exit = %q (%v), again %q %v %v", start, err, words, wrapped, ok)
				}
				if receipt, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID); err != nil || receipt.Model != kept || receipt.Effort != "medium" {
					t.Fatalf("receipt of the exit = %+v, %v", receipt, err)
				}
			}
			switch tc.name {
			case "leaves", "in_place", "no_offer_exits":
				// The confirmation was stored but its answer did not
				// arrive: the Hub asks again, as a new attempt, for the
				// process it knows. The stored receipt answers for the
				// successor that still runs; nothing is typed again.
				typedBefore, _ := os.ReadFile(filepath.Join(home, "restart.fixture"))
				a.AttemptID = ops.NewUUIDv7()
				a.Monitor.ExpiresAt = time.Now().Add(45 * time.Second).UnixMilli()
				stored := maintenanceTestCall(t, ex, owner, a)
				typedAfter, _ := os.ReadFile(filepath.Join(home, "restart.fixture"))
				receipt, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID)
				if err != nil || stored.Status != "resumed" || stored.Binding != got.Binding || stored.RunningVersion != maintenanceClaudeNew ||
					string(typedAfter) != string(typedBefore) || receipt.Phase != "resumed" || receipt.Attempt != a.AttemptID {
					t.Fatalf("follow-up after a stored confirmation = %+v, receipt %+v, typed %q, %v", stored, receipt, typedAfter, err)
				}
				// A receipt that names another process does not answer.
				wrong := receipt
				wrong.NewBinding = ops.UsageID("another-process")
				if ok, err := state.AdvanceUsageMaintenance(t.Context(), grant, a.Monitor.SessionID, receipt, wrong); err != nil || !ok {
					t.Fatalf("change the receipt: %v", err)
				}
				a.AttemptID = ops.NewUUIDv7()
				other := maintenanceTestCall(t, ex, owner, a)
				typedAfter, _ = os.ReadFile(filepath.Join(home, "restart.fixture"))
				if tc.name != "in_place" && other.Status == "resumed" || string(typedAfter) != string(typedBefore) {
					t.Fatalf("a stored confirmation of another process answered: %+v, typed %q", other, typedAfter)
				}
			}
			restarted := tc.wanted == "resumed" || tc.name == "stuck" || tc.name == "busy_shell" || tc.name == "alone_ended" || tc.name == "late_stuck"
			typed := "/restart\n"
			switch {
			case exits:
				// Claude Code's own exit command, once.
				typed = "/exit\n"
			case tc.name == "late_retry" || tc.name == "late_stuck":
				// The late look typed nothing; the ordinary flow asked again.
				typed = "/restart\n/restart\n"
			}
			assertMaintenanceFixtureFile(t, filepath.Join(home, "restart.fixture"), restarted, typed)
			assertMaintenanceFixtureFile(t, filepath.Join(home, "install.fixture"), false, "")
		})
	}
}
