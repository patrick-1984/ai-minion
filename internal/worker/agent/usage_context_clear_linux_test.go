//go:build linux && !android

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/testutil/tmuxtest"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
	"github.com/patrick-1984/ai-minion/internal/worker/term/tmux"
)

type usageContextClearTestHost struct {
	*tmux.Host
	beforeClear func()
	afterClear  func()
	// lastRead runs once on the first editor read after armed is set: the
	// last read before the Worker's final checks.
	armed    bool
	lastRead func()
}

func (h *usageContextClearTestHost) UsageMonitorSnapshot(ctx context.Context, p term.PaneRef) (ops.Screen, error) {
	screen, err := h.Host.UsageMonitorSnapshot(ctx, p)
	if h.armed && h.lastRead != nil {
		h.armed = false
		h.lastRead()
	}
	return screen, err
}

func (h *usageContextClearTestHost) ClearUsageMonitor(ctx context.Context, p term.PaneRef, sid, name string, cursor ops.Cursor, row string) error {
	if h.beforeClear != nil {
		h.beforeClear()
	}
	err := h.Host.ClearUsageMonitor(ctx, p, sid, name, cursor, row)
	if err == nil && h.afterClear != nil {
		h.afterClear()
	}
	return err
}

// usageContextClearTestState runs a hook right after the Worker records
// its receipt, which is the last write before the final checks and keys.
type usageContextClearTestState struct {
	*store.Store
	afterReceipt func()
}

func (s *usageContextClearTestState) AdvanceUsageMaintenance(ctx context.Context, grant, session string, before, after store.UsageMaintenanceReceipt) (bool, error) {
	ok, err := s.Store.AdvanceUsageMaintenance(ctx, grant, session, before, after)
	if ok && err == nil && after.Phase == "clearing" && s.afterReceipt != nil {
		s.afterReceipt()
	}
	return ok, err
}

func contextClearTestCall(t *testing.T, ex *Executor, owner string, a ops.UsageContextClearArgs) ops.UsageContextClearResult {
	t.Helper()
	stream := contextClearTestStream(t, ex, owner, a)
	if got := stream.types(t); !slices.Equal(got, []string{proto.TypeOpResult}) {
		t.Fatalf("context clear did not return a result: %v", stream.errorFrame(t).Code)
	}
	var frame OpResultFrame
	if json.Unmarshal(stream.frame(0), &frame) != nil {
		t.Fatal("invalid context clear result frame")
	}
	var result ops.UsageContextClearResult
	if json.Unmarshal(frame.Result, &result) != nil || result.Validate() != nil {
		t.Fatal("invalid context clear result")
	}
	return result
}

func contextClearTestStream(t *testing.T, ex *Executor, owner string, a ops.UsageContextClearArgs) *fakeOpStream {
	t.Helper()
	server, err := NewOpServer(OpServerConfig{Executor: ex, Policy: ex.policy})
	if err != nil {
		t.Fatal(err)
	}
	access := policymap.Map{Serial: 1, WorkerID: a.Target.WorkerID, IssuedAt: time.Now().UnixMilli(),
		Users: []policymap.User{{UserID: owner, Name: "fixture-owner", Actions: []ops.Action{ops.ActionOperate}}}}
	link := linkFrom(mapLink(t, access))
	link.Welcome = HubWelcome{WorkerID: a.Target.WorkerID, OwnerID: owner}
	stream := newFakeOpStream(t, map[string]any{"type": proto.TypeOpRequest, "op": ops.OpUsageContextClear,
		"origin": proto.Origin{Kind: proto.OriginUser, UserID: owner}, "actions": []ops.Action{ops.ActionOperate}, "args": a})
	server.ServeStream(withLink(t.Context(), link), stream)
	return stream
}

func TestUsageContextClearConstants(t *testing.T) {
	if ops.UsageContextClearInterval != 12*time.Hour || ops.UsageContextClearIdle != 10*time.Minute ||
		usageContextClearIdle != ops.UsageContextClearIdle || usageContextClearCommand != "/clear" {
		t.Fatal("context clear schedule or command changed")
	}
	if usageContextClearIdle >= store.UsageMonitorStateAge {
		t.Fatal("the idle minimum leaves no window inside the lifecycle evidence")
	}
}

func TestUsageContextClearWireRefusesIndirectCallers(t *testing.T) {
	o := newLegacyOriginEnv(t, "owner-workers")
	o.ex.Handle(ops.OpUsageContextClear, func(context.Context, Request) (any, error) {
		t.Fatal("an indirect context clear stream reached the operation handler")
		return nil, nil
	})
	approved := &Link{Welcome: HubWelcome{WorkerID: selfWorker, OwnerID: ownerA}}
	for _, tc := range []struct {
		name   string
		origin proto.Origin
		link   *Link
		proof  any
	}{
		{name: "owner without a live enrollment", origin: proto.Origin{Kind: proto.OriginUser, UserID: ownerA}},
		{name: "another user", origin: proto.Origin{Kind: proto.OriginUser, UserID: ownerB}, link: approved},
		{name: "act as owner", origin: proto.Origin{Kind: proto.OriginUser, UserID: ownerA, ActorID: ownerB}, link: approved},
		{name: "owner API key", origin: proto.Origin{Kind: proto.OriginAPIKey, UserID: ownerA, KeyID: "test-key"}, link: approved},
		{name: "source Worker", origin: *workerOrigin(peerWorker, "peer-fingerprint", ownerA), link: approved},
		{name: "pending Worker", origin: proto.Origin{Kind: proto.OriginUser, UserID: ownerA}, link: &Link{Welcome: HubWelcome{WorkerID: selfWorker, OwnerID: ownerA, Pending: true}}},
		{name: "caller proof", origin: proto.Origin{Kind: proto.OriginUser, UserID: ownerA}, link: approved, proof: map[string]any{"op": ops.OpUsageContextClear}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame := map[string]any{"type": proto.TypeOpRequest, "op": ops.OpUsageContextClear, "origin": tc.origin,
				"actions": []ops.Action{ops.ActionOperate}, "args": map[string]any{}}
			if tc.proof != nil {
				frame["caller"] = tc.proof
			}
			stream := newFakeOpStream(t, frame)
			o.srv.ServeStream(withLink(t.Context(), tc.link), stream)
			if got := stream.errorFrame(t).Code; got != proto.CodeForbidden {
				t.Fatalf("indirect context clear result = %s", got)
			}
		})
	}
}

// TestUsageContextClearClaudeTmux drives the real tmux host and a synthetic
// native Claude console. Lifecycle evidence is written as the hooks would
// write it and then aged in the Worker store, so the idle minimum is the
// production constant.
func TestUsageContextClearClaudeTmux(t *testing.T) {
	binary := maintenanceTestBinary(t)
	fixture := maintenanceFixtureVersion(binary, maintenanceClaudeOld)
	const thread, next = "f1643221-937d-4479-a6c5-ec9f3a5cc00b", "0b0f2f7e-5a53-4f0e-9a53-6a1c0c1d2e3f"
	for _, tc := range []struct {
		name, wanted string
		cleared      bool
	}{
		{"cleared", "cleared", true},
		// Claude Code shows its own dimmed suggestion for the next prompt.
		{"suggested", "cleared", true},
		// A person made that suggestion a draft right before the keys.
		{"suggestion_taken", "busy", false},
		{"recent", "recent", false},
		{"draft", "busy", false},
		{"running_turn", "busy", false},
		{"pending_schedule", "busy", false},
		{"fresh", "fresh", false},
		// An earlier conversation opened again a moment ago still holds
		// everything said in it: not new, and cleared once it was left alone
		// (TestUsageContextClearSessionLeftAlone).
		{"resumed", "needs_turn", false},
		{"not_shared", "not_shared", false},
		{"preview_only", "", false},
		{"attached", "busy", false},
		{"other_session", "changed", false},
		{"other_binding", "changed", false},
		{"unconfirmed", "uncertain", true},
		{"wrong_process_start", "uncertain", true},
		{"generic_start", "uncertain", true},
		{"renamed_unshared", "busy", false},
		{"turn_after_receipt", "busy", false},
		{"signed_out", "signed_out", false},
		{"other_account", "changed", false},
		{"share_after_last_read", "not_shared", false},
		{"turn_after_last_read", "busy", false},
		{"login_after_last_read", "changed", false},
		{"share_during_keys", "cleared", true},
		{"turn_during_keys", "cleared", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var host *usageContextClearTestHost
			ex, srv := realExecutorWith(t, func(_ *tmuxtest.Server, h term.SessionHost) term.SessionHost {
				host = &usageContextClearTestHost{Host: h.(*tmux.Host)}
				return host
			})
			workerID, owner, grant, state := maintenanceTestEnrollment(t, ex)
			ex.registerUsageContextClear()
			if !slices.Contains(ex.Features(), proto.FeatureUsageContextClearV1) {
				t.Fatal("a Linux tmux Worker with guarded input does not announce context clearing")
			}
			start := func(name string) (string, string) {
				home := privateMonitorFixtureDir(t)
				profile := filepath.Join(home, ".claude")
				installed := filepath.Join(home, ".local", "share", "claude", "versions", maintenanceClaudeOld)
				launcher := filepath.Join(home, ".local", "bin", "claude")
				maintenanceTestWrite(t, filepath.Join(profile, "settings.json"), []byte(`{"statusLine":{"command":"minion _claude-export"}}`), 0o600)
				maintenanceTestWrite(t, filepath.Join(profile, ".credentials.json"), []byte("{}"), 0o600)
				maintenanceTestWrite(t, filepath.Join(home, ".usage-maintenance-fixture"), nil, 0o600)
				if tc.name == "draft" && name == "context" {
					maintenanceTestWrite(t, filepath.Join(home, "draft.fixture"), []byte("unsent fixture draft"), 0o600)
				}
				if strings.HasPrefix(tc.name, "suggest") {
					maintenanceTestWrite(t, filepath.Join(home, "layout-2135.fixture"), nil, 0o600)
					maintenanceTestWrite(t, filepath.Join(home, "suggestion.fixture"), []byte("next fixture prompt"), 0o600)
				}
				if name == "context" {
					// The Worker's own account probe runs this launcher.
					t.Setenv("PATH", filepath.Dir(launcher)+string(os.PathListSeparator)+os.Getenv("PATH"))
				}
				maintenanceTestWrite(t, installed, fixture, 0o700)
				if err := os.MkdirAll(filepath.Dir(launcher), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(installed, launcher); err != nil {
					t.Fatal(err)
				}
				pane := srv.NewSession(name, "env", "-i", "HOME="+home, "PATH=/usr/bin:/bin", "TERM=xterm-256color",
					"/bin/sh", "-c", `cd "$HOME" && exec "$@"`, "context-fixture", launcher)
				srv.WaitFor(pane, "Claude fixture "+maintenanceClaudeOld, 5*time.Second)
				return home, pane
			}
			home, pane := start("context")
			m, current := maintenanceTestTarget(t, ex, workerID, "claude", "Anthropic", "context")
			switch tc.name {
			case "signed_out":
				maintenanceTestWrite(t, filepath.Join(home, "signed-out.fixture"), nil, 0o600)
			case "other_account":
				// The same process and profile now report another login.
				maintenanceTestWrite(t, filepath.Join(home, "claude-account.fixture"), []byte("another-fixture-claude"), 0o600)
			}
			a := ops.UsageContextClearArgs{Target: m.Target, Monitor: m.Monitor, Revision: m.Revision, AttemptID: m.AttemptID}
			var otherHome string
			if strings.HasPrefix(tc.name, "other_") {
				otherHome, _ = start("other")
			}
			// Claude Code registers the conversation it holds and keeps its transcript.
			register := func(id string) {
				t.Helper()
				profile := filepath.Join(home, ".claude")
				_, started, _ := cutLast(current.process.birth, ":")
				maintenanceTestWrite(t, filepath.Join(profile, "projects", claudeProjectDir(procCwd(current.process.pid)), id+".jsonl"), []byte("{}\n"), 0o600)
				maintenanceTestWrite(t, filepath.Join(profile, "sessions", fmt.Sprint(current.process.pid)+".json"),
					fmt.Appendf(nil, `{"pid":%d,"sessionId":%q,"procStart":%q,"version":%q,"status":"idle","startedAt":1000000,"statusUpdatedAt":9000000}`,
						current.process.pid, id, started, maintenanceClaudeOld), 0o600)
			}
			register(thread)

			type commitResult struct {
				at  time.Time
				err error
			}
			committed := make(chan commitResult, 1)
			var keysSent time.Time
			var hook func()
			record := func(p monitorSession, conversation string, kinds ...string) {
				t.Helper()
				for _, kind := range kinds {
					event := store.HarnessEvent{Harness: "claude", Session: p.session.Name, Pane: p.pane.ID, Created: p.session.Created.Unix(),
						ProcessPID: p.process.pid, ProcessBirth: p.process.birth, NativeID: ops.UsageID("claude-state-session", grant, conversation),
						At: time.Now(), Kind: kind}
					switch kind {
					case "turn_succeeded":
						event.Registry, event.SchedulesKnown = map[string]string{}, true
						event.PendingSchedules = tc.name == "pending_schedule"
					case "turn_start":
						event.Entity = ops.UsageID("fixture-turn")
					case "session_clear":
						event.Kind, event.Entity = "session_start", store.HarnessClearStart
					}
					if err := state.RecordHarnessEvent(context.Background(), grant, event); err != nil {
						t.Error(err)
						return
					}
				}
			}
			// The hooks report only after the session was created. Age the
			// recorded evidence to stand for a conversation idle since then.
			age := func(d time.Duration) {
				t.Helper()
				if _, err := state.DB().ExecContext(t.Context(), `UPDATE harness_events SET at=at-?`, d.Nanoseconds()); err != nil {
					t.Fatal(err)
				}
			}
			switch tc.name {
			case "fresh":
				record(current, thread, "session_clear", "heartbeat")
			case "resumed":
				record(current, thread, "session_start", "heartbeat")
			case "running_turn":
				record(current, thread, "turn_succeeded", "turn_start", "heartbeat")
			default:
				record(current, thread, "turn_succeeded", "heartbeat")
			}
			if tc.name != "recent" {
				age(ops.UsageContextClearIdle + time.Minute)
			}
			switch tc.name {
			case "not_shared":
				if err := state.SaveShare(store.ShareSelection{Mode: store.ShareSelect}); err != nil {
					t.Fatal(err)
				}
			case "preview_only":
				ex.policy.SetPreviewOnly(true)
			case "attached":
				srv.AttachControlClient("context")
				eventually(t, func() bool {
					out, err := srv.Tmux("display-message", "-p", "-t", pane, "#{session_attached}")
					return err == nil && strings.TrimSpace(string(out)) == "1"
				})
			case "other_session":
				a.Target.SessionName, a.Monitor.Name = "other", "other"
			case "other_binding":
				_, other := maintenanceTestTarget(t, ex, workerID, "claude", "Anthropic", "other")
				a.Monitor.Binding = other.process.binding(other.session, other.pane, "claude")
			case "renamed_unshared":
				// Only the selected name is shared. A rename after the
				// last check makes the session private before the keys.
				if err := state.SaveShare(store.ShareSelection{Mode: store.ShareSelect, Sessions: []string{"context"}}); err != nil {
					t.Fatal(err)
				}
				host.beforeClear = func() {
					if _, err := srv.Tmux("rename-session", "-t", "=context", "renamed"); err != nil {
						t.Fatal(err)
					}
				}
			case "share_after_last_read", "turn_after_last_read", "login_after_last_read":
				// The change lands after every check but the final re-reads.
				host.lastRead = func() {
					switch tc.name {
					case "share_after_last_read":
						if err := state.SaveShare(store.ShareSelection{Mode: store.ShareNone}); err != nil {
							t.Fatal(err)
						}
					case "turn_after_last_read":
						record(current, thread, "turn_start")
					default:
						// Another process replaces the profile's stored login.
						maintenanceTestWrite(t, filepath.Join(home, ".claude", ".credentials.json"), []byte(`{"replaced":true}`), 0o600)
					}
				}
				wrapped := &usageContextClearTestState{Store: state, afterReceipt: func() { host.armed = true }}
				ex.Handle(ops.OpUsageContextClear, func(ctx context.Context, rq Request) (any, error) {
					return ex.usageContextClear(ctx, rq, host, wrapped)
				})
			case "suggestion_taken":
				host.beforeClear = func() {
					srv.SendKeys(pane, "Tab")
					eventually(t, func() bool {
						screen, err := host.Host.UsageMonitorSnapshot(t.Context(), current.pane)
						if err != nil {
							return false
						}
						_, _, reason := claudeMonitorComposer(screen, "")
						return reason == "busy"
					})
				}
			case "share_during_keys", "turn_during_keys":
				// A share change or a hook event that arrives while the Worker
				// holds the store's write lock commits only after the keys.
				host.beforeClear = func() {
					go func() {
						var err error
						if tc.name == "share_during_keys" {
							err = state.SaveShare(store.ShareSelection{Mode: store.ShareNone})
						} else {
							err = state.RecordHarnessEvent(context.Background(), grant, store.HarnessEvent{Harness: "claude", Session: current.session.Name,
								Pane: current.pane.ID, Created: current.session.Created.Unix(), ProcessPID: current.process.pid, ProcessBirth: current.process.birth,
								NativeID: ops.UsageID("claude-state-session", grant, thread), At: time.Now(), Kind: "turn_start", Entity: ops.UsageID("fixture-turn")})
						}
						committed <- commitResult{time.Now(), err}
					}()
					time.Sleep(300 * time.Millisecond)
				}
			case "turn_after_receipt":
				// A wakeup starts a turn while the receipt is written.
				wrapped := &usageContextClearTestState{Store: state, afterReceipt: func() { record(current, thread, "turn_start") }}
				ex.Handle(ops.OpUsageContextClear, func(ctx context.Context, rq Request) (any, error) {
					return ex.usageContextClear(ctx, rq, host, wrapped)
				})
			}
			// The hooks of the harness run in other processes. They commit after
			// the Worker releases the store's write lock.
			var hooks sync.WaitGroup
			t.Cleanup(hooks.Wait)
			host.afterClear = func() {
				keysSent = time.Now()
				hooks.Go(func() { hook() })
			}
			hook = func() {
				switch tc.name {
				case "unconfirmed":
				case "generic_start":
					// A start that the harness did not report as its clear.
					record(current, "a resumed synthetic conversation", "session_start", "heartbeat")
				case "wrong_process_start":
					// A new conversation reported by another process
					// generation cannot confirm this clear.
					event := store.HarnessEvent{Harness: "claude", Session: current.session.Name, Pane: current.pane.ID,
						Created: current.session.Created.Unix(), ProcessPID: os.Getpid(), ProcessBirth: "another-generation",
						NativeID: ops.UsageID("claude-state-session", grant, "a different synthetic conversation"), At: time.Now(), Kind: "session_start",
						Entity: store.HarnessClearStart}
					_ = state.RecordHarnessEvent(context.Background(), grant, event)
				default:
					register(next)
					record(current, next, "session_clear", "heartbeat")
				}
			}

			// Without the scheduler's authenticated link nothing runs.
			raw, err := json.Marshal(a)
			if err != nil {
				t.Fatal(err)
			}
			direct := Request{Op: ops.OpUsageContextClear, Origin: &proto.Origin{Kind: proto.OriginUser, UserID: owner},
				Actions: []ops.Action{ops.ActionOperate}, TargetWorkerID: a.Target.WorkerID, Args: raw}
			if _, err := ex.Execute(t.Context(), direct); err == nil {
				t.Fatal("direct request executed without a scheduler link")
			}
			if tc.wanted == "" {
				// A preview-only Worker refuses the write before the handler.
				if code := contextClearTestStream(t, ex, owner, a).errorFrame(t).Code; code != proto.CodeForbidden {
					t.Fatalf("preview-only Worker answered %s", code)
				}
				assertMaintenanceFixtureFile(t, filepath.Join(home, "clear.fixture"), false, "")
				return
			}
			got := contextClearTestCall(t, ex, owner, a)
			if got.Status != tc.wanted {
				t.Fatalf("result = %q, want %q", got.Status, tc.wanted)
			}
			assertMaintenanceFixtureFile(t, filepath.Join(home, "clear.fixture"), tc.cleared, "/clear\n")
			if strings.HasSuffix(tc.name, "_during_keys") {
				c := <-committed
				if c.err != nil || !c.at.After(keysSent) {
					t.Fatalf("a competing write committed before the keys: %v", c.err)
				}
			}
			assertMaintenanceFixtureFile(t, filepath.Join(home, "restart.fixture"), false, "")
			if otherHome != "" {
				assertMaintenanceFixtureFile(t, filepath.Join(otherHome, "clear.fixture"), false, "")
				assertMaintenanceFixtureFile(t, filepath.Join(otherHome, "restart.fixture"), false, "")
			}
			if tc.name == "draft" {
				srv.WaitFor(pane, "unsent fixture draft", 5*time.Second)
			}
			if tc.name == "suggestion_taken" {
				// The draft is as the person left it, and nothing was submitted.
				if row := srv.Capture(pane); !strings.Contains(row, "❯\u00a0next fixture prompt\n") {
					t.Fatalf("the draft changed:\n%s", row)
				}
			}
			receipt, err := state.UsageMaintenanceReceipt(t.Context(), grant, usageContextClearKey(a.Monitor.SessionID))
			if err != nil {
				t.Fatal(err)
			}
			if tc.cleared {
				// The local record names the attempt and its outcome only.
				if receipt.Revision != a.Revision || receipt.Attempt != a.AttemptID || receipt.Phase != tc.wanted ||
					receipt.Conversation != ops.UsageID("claude-state-session", grant, thread) || receipt.StartedAt == 0 {
					t.Fatalf("local record = %+v", receipt)
				}
				// A repeated attempt reports the recorded outcome and types nothing.
				// After the late share change the session refuses before the record is read.
				if again := contextClearTestCall(t, ex, owner, a); again.Status != tc.wanted && (tc.name != "share_during_keys" || again.Status != "not_shared") {
					t.Fatalf("replayed attempt = %q", again.Status)
				}
				assertMaintenanceFixtureFile(t, filepath.Join(home, "clear.fixture"), true, "/clear\n")
			} else if late := tc.name == "renamed_unshared" || tc.name == "suggestion_taken" || tc.name == "turn_after_receipt" || strings.HasSuffix(tc.name, "_after_last_read"); late {
				// Refused after the receipt: the record names the refusal.
				if receipt.Attempt != a.AttemptID || receipt.Phase != tc.wanted {
					t.Fatalf("late refusal record = %+v", receipt)
				}
			} else if receipt != (store.UsageMaintenanceReceipt{}) {
				t.Fatalf("a refused clear left a record: %+v", receipt)
			}
			maintenance, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID)
			if err != nil || maintenance != (store.UsageMaintenanceReceipt{}) {
				t.Fatal("a context clear changed the maintenance receipt")
			}
			if tc.name == "cleared" {
				// The new conversation has had no turn: the next attempt
				// leaves it alone.
				a.AttemptID = ops.NewUUIDv7()
				if next := contextClearTestCall(t, ex, owner, a); next.Status != "fresh" {
					t.Fatalf("second attempt on the new conversation = %q", next.Status)
				}
				assertMaintenanceFixtureFile(t, filepath.Join(home, "clear.fixture"), true, "/clear\n")
				srv.WaitFor(pane, "Claude fixture "+maintenanceClaudeOld, 5*time.Second)
			}
		})
	}
}

func TestUsageContextClearRefusesCodex(t *testing.T) {
	ex, _ := realExecutor(t)
	workerID, owner, _, _ := maintenanceTestEnrollment(t, ex)
	ex.registerUsageContextClear()
	a := ops.UsageContextClearArgs{Target: ops.Target{WorkerID: workerID, SessionName: "codex"}, Revision: ops.NewUUIDv7(), AttemptID: ops.NewUUIDv7(),
		Monitor: ops.UsageMonitorTarget{Name: "codex", SessionID: ops.UsageID("fixture-session"), Binding: ops.UsageID("fixture-binding"),
			Harness: "codex", AccountID: ops.UsageID("fixture-account"), Provider: "OpenAI", AuthMode: "subscription",
			ExpiresAt: time.Now().Add(45 * time.Second).UnixMilli()}}
	if got := contextClearTestCall(t, ex, owner, a); got.Status != "unsupported" {
		t.Fatalf("Codex context clear = %q", got.Status)
	}
}
