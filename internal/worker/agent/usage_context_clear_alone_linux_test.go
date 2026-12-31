//go:build linux && !android

package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/testutil/tmuxtest"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
	"github.com/patrick-1984/ai-minion/internal/worker/term/tmux"
)

// A session left alone records nothing for longer than the Worker keeps its
// lifecycle state: Claude Code's own registry then names its conversation,
// before the clear and after it. Anything that speaks against a rest (a
// young process, a busy entry, work an older event left open, no entry)
// types nothing.
func TestUsageContextClearSessionLeftAlone(t *testing.T) {
	binary := maintenanceTestBinary(t)
	fixture := maintenanceFixtureVersion(binary, maintenanceClaudeOld)
	const thread, next = "f1643221-937d-4479-a6c5-ec9f3a5cc00b", "0b0f2f7e-5a53-4f0e-9a53-6a1c0c1d2e3f"
	const before = "a1643221-937d-4479-a6c5-ec9f3a5cc00b"
	for _, tc := range []struct {
		name, wanted string
		cleared      bool
	}{
		{"hook_reports", "cleared", true},
		{"silent", "cleared", true},
		{"never_used", "cleared", true},
		// Nothing tells whether it was used: Claude Code last changed its
		// status long after the start, with a start and no turn reported or
		// with all events gone.
		{"began_without_transcript", "needs_turn", false},
		{"unknown_without_transcript", "needs_turn", false},
		// Its events are recent and complete, its transcript is not there.
		{"turn_without_transcript", "needs_turn", false},
		{"turn_unreadable", "needs_turn", false},
		// What was said cannot be opened again, or may not be.
		{"unreadable", "needs_turn", false},
		{"used_without_transcript", "needs_turn", false},
		// Its transcript is that of the directory the session was started in.
		{"moved", "cleared", true},
		{"same_conversation", "uncertain", true},
		{"other_event", "uncertain", true},
		{"young", "recent", false},
		{"busy_entry", "busy", false},
		{"unregistered", "needs_turn", false},
		{"open_schedule", "recent", false},
		// The status line repaints for days; the wake-up is still to come.
		{"old_open_schedule", "recent", false},
		{"began_unused", "fresh", false},
		// A harness update opened it again; all that was said is still there.
		{"resumed_unused", "cleared", true},
		// The last report came late, from the conversation before this one,
		// whose start is not kept any more: what this one reported counts.
		{"late_heartbeat_open_schedule", "recent", false},
		{"late_wake_up_of_the_one_before", "cleared", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			alone, confirm := restartAloneAfter, usageContextClearConfirm
			t.Cleanup(func() { restartAloneAfter, usageContextClearConfirm = alone, confirm })
			restartAloneAfter, usageContextClearConfirm = 300*time.Millisecond, 2*time.Second
			if tc.name == "young" {
				restartAloneAfter = time.Hour
			}
			var host *usageContextClearTestHost
			ex, srv := realExecutorWith(t, func(_ *tmuxtest.Server, h term.SessionHost) term.SessionHost {
				host = &usageContextClearTestHost{Host: h.(*tmux.Host)}
				return host
			})
			workerID, owner, grant, state := maintenanceTestEnrollment(t, ex)
			ex.registerUsageContextClear()
			home := privateMonitorFixtureDir(t)
			profile := filepath.Join(home, ".claude")
			installed := filepath.Join(home, ".local", "share", "claude", "versions", maintenanceClaudeOld)
			launcher := filepath.Join(home, ".local", "bin", "claude")
			maintenanceTestWrite(t, filepath.Join(profile, "settings.json"), []byte(`{"statusLine":{"command":"minion _claude-export"}}`), 0o600)
			maintenanceTestWrite(t, filepath.Join(profile, ".credentials.json"), []byte("{}"), 0o600)
			maintenanceTestWrite(t, filepath.Join(home, ".usage-maintenance-fixture"), nil, 0o600)
			maintenanceTestWrite(t, installed, fixture, 0o700)
			if err := os.MkdirAll(filepath.Dir(launcher), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(installed, launcher); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", filepath.Dir(launcher)+string(os.PathListSeparator)+os.Getenv("PATH"))
			pane := srv.NewSession("context", "env", "-i", "HOME="+home, "PATH=/usr/bin:/bin", "TERM=xterm-256color",
				"/bin/sh", "-c", `cd "$HOME" && exec "$@"`, "context-fixture", launcher)
			srv.WaitFor(pane, "Claude fixture "+maintenanceClaudeOld, 5*time.Second)
			m, current := maintenanceTestTarget(t, ex, workerID, "claude", "Anthropic", "context")
			a := ops.UsageContextClearArgs{Target: m.Target, Monitor: m.Monitor, Revision: m.Revision, AttemptID: m.AttemptID}
			transcript := func(id string) string {
				return filepath.Join(profile, "projects", claudeProjectDir(procCwd(current.process.pid)), id+".jsonl")
			}
			register := func(id, status string) {
				t.Helper()
				_, started, _ := cutLast(current.process.birth, ":")
				maintenanceTestWrite(t, filepath.Join(profile, "sessions", fmt.Sprint(current.process.pid)+".json"),
					fmt.Appendf(nil, `{"pid":%d,"sessionId":%q,"procStart":%q,"version":%q,"status":%q,"startedAt":1000000,"statusUpdatedAt":%d}`,
						current.process.pid, id, started, maintenanceClaudeOld, status, map[bool]int{true: 1000733, false: 9000000}[tc.name == "never_used"]), 0o600)
			}
			record := func(kind, entity, conversation string, ago time.Duration) {
				t.Helper()
				event := store.HarnessEvent{Harness: "claude", Session: current.session.Name, Pane: current.pane.ID,
					Created: current.session.Created.Unix(), ProcessPID: current.process.pid, ProcessBirth: current.process.birth,
					NativeID: ops.UsageID("claude-state-session", grant, conversation), At: time.Now(), Kind: kind, Entity: entity}
				if kind == "turn_succeeded" {
					event.Registry, event.SchedulesKnown, event.PendingSchedules = map[string]string{}, true, strings.Contains(tc.name, "schedule")
				}
				if err := state.RecordHarnessEvent(context.Background(), grant, event); err != nil {
					t.Error(err)
					return
				}
				if ago > 0 {
					if _, err := state.DB().ExecContext(context.Background(), `UPDATE harness_events SET at=at-?`, ago.Nanoseconds()); err != nil {
						t.Error(err)
					}
				}
			}
			switch tc.name {
			case "unregistered":
			case "busy_entry":
				register(thread, "busy")
			default:
				register(thread, "idle")
			}
			switch tc.name {
			case "never_used", "used_without_transcript", "began_without_transcript", "unknown_without_transcript", "turn_without_transcript":
			case "moved":
				maintenanceTestWrite(t, filepath.Join(profile, "projects", "-elsewhere", thread+".jsonl"), []byte("{}\n"), 0o600)
			default:
				maintenanceTestWrite(t, transcript(thread), []byte("{}\n"), 0o600)
			}
			switch tc.name {
			case "unreadable", "turn_unreadable":
				if err := os.Chmod(transcript(thread), 0); err != nil {
					t.Fatal(err)
				}
			case "began_without_transcript":
				record("session_start", "", thread, 2*time.Hour)
			case "used_without_transcript":
				record("turn_start", "", thread, 0)
				record("turn_end", "", thread, 2*time.Hour)
			case "open_schedule":
				// The last turn ended two hours ago and left a wake-up.
				record("turn_succeeded", "", thread, 2*time.Hour)
			case "old_open_schedule":
				record("turn_succeeded", "", thread, 25*time.Hour)
				record("heartbeat", "", thread, 0)
			case "began_unused":
				record("session_start", store.HarnessClearStart, thread, 2*time.Hour)
			case "resumed_unused":
				record("session_start", "", thread, 2*time.Hour)
			case "late_heartbeat_open_schedule":
				record("turn_succeeded", "", thread, 25*time.Hour)
				record("heartbeat", "", before, 0)
			case "late_wake_up_of_the_one_before":
				record("turn_succeeded", "", thread, 0)
				if err := state.RecordHarnessEvent(t.Context(), grant, store.HarnessEvent{Harness: "claude", Session: current.session.Name, Pane: current.pane.ID,
					Created: current.session.Created.Unix(), ProcessPID: current.process.pid, ProcessBirth: current.process.birth,
					NativeID: ops.UsageID("claude-state-session", grant, before), At: time.Now(), Kind: "subagent_end",
					Entity: ops.UsageID("fixture", "agent"), SchedulesKnown: true, PendingSchedules: true}); err != nil {
					t.Fatal(err)
				}
				record("heartbeat", "", thread, 25*time.Hour)
				if _, err := state.DB().ExecContext(t.Context(), `DELETE FROM harness_events WHERE kind='heartbeat'`); err != nil {
					t.Fatal(err)
				}
			default:
				// The status line repaints on a timer: not an activity.
				record("heartbeat", "", thread, 0)
			}
			switch tc.name {
			case "turn_without_transcript", "turn_unreadable":
				// The turn ended eleven minutes ago, the status line still
				// reports: the ordinary evidence.
				if _, err := state.DB().ExecContext(t.Context(), `DELETE FROM harness_events`); err != nil {
					t.Fatal(err)
				}
				record("turn_start", "", thread, 0)
				record("turn_succeeded", "", thread, 0)
				record("heartbeat", "", thread, usageContextClearIdle+time.Minute)
			}
			if tc.name != "young" {
				time.Sleep(restartAloneAfter + 150*time.Millisecond)
			}
			// The hooks of the harness run in other processes. They commit
			// after the Worker releases the store's write lock.
			var hooks sync.WaitGroup
			t.Cleanup(hooks.Wait)
			host.afterClear = func() {
				if tc.name == "same_conversation" {
					return
				}
				register(next, "idle")
				// Claude Code writes the command it ran into the new
				// conversation's transcript.
				maintenanceTestWrite(t, transcript(next), []byte("{}\n"), 0o600)
				switch tc.name {
				case "hook_reports", "late_wake_up_of_the_one_before":
					hooks.Go(func() { record("session_start", store.HarnessClearStart, next, 0) })
				case "other_event":
					// Its hooks do report, and not a clear.
					hooks.Go(func() { record("session_start", "", next, 0) })
				}
			}
			got := contextClearTestCall(t, ex, owner, a)
			if got.Status != tc.wanted {
				t.Fatalf("result = %q, want %q", got.Status, tc.wanted)
			}
			assertMaintenanceFixtureFile(t, filepath.Join(home, "clear.fixture"), tc.cleared, "/clear\n")
			receipt, err := state.UsageMaintenanceReceipt(t.Context(), grant, usageContextClearKey(a.Monitor.SessionID))
			if err != nil {
				t.Fatal(err)
			}
			began := ""
			if tc.wanted == "cleared" {
				file, _ := claudeTranscriptAt(profile, procCwd(current.process.pid), next)
				began = clearedMark(ops.UsageID("claude-state-session", grant, next), file)
			}
			if !tc.cleared && receipt != (store.UsageMaintenanceReceipt{}) ||
				tc.cleared && (receipt.Phase != tc.wanted || receipt.Conversation != ops.UsageID("claude-state-session", grant, thread) || receipt.Cleared != began) {
				t.Fatalf("local record = %+v", receipt)
			}
			if tc.wanted != "cleared" {
				return
			}
			// What the clear began is left alone while nobody uses it, and
			// cleared again after it was used.
			time.Sleep(restartAloneAfter + 150*time.Millisecond)
			a.AttemptID = ops.NewUUIDv7()
			if again := contextClearTestCall(t, ex, owner, a); again.Status != "fresh" {
				t.Fatalf("second attempt on the new conversation = %q", again.Status)
			}
			assertMaintenanceFixtureFile(t, filepath.Join(home, "clear.fixture"), true, "/clear\n")
			if tc.name != "silent" {
				return
			}
			// A short turn right after the clear, by a harness whose hooks
			// report nothing.
			maintenanceTestWrite(t, transcript(next), []byte("{}\n{}\n"), 0o600)
			host.afterClear = func() { register(thread, "idle") }
			a.AttemptID = ops.NewUUIDv7()
			if again := contextClearTestCall(t, ex, owner, a); again.Status != "cleared" {
				t.Fatalf("attempt after the conversation was used = %q", again.Status)
			}
		})
	}
}
