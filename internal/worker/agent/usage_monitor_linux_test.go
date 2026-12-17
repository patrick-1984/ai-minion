//go:build linux && !android

package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/testutil/tmuxtest"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
	"github.com/patrick-1984/ai-minion/internal/worker/term/tmux"
)

type monitorChangingHost struct {
	*tmux.Host
	listUsage    func(context.Context) ([]term.Session, error)
	beforePaste  func(term.PaneRef)
	afterPaste   func(context.Context)
	beforeSubmit func(term.PaneRef)
}

func (h *monitorChangingHost) ListUsageSessions(ctx context.Context) ([]term.Session, error) {
	if h.listUsage != nil {
		return h.listUsage(ctx)
	}
	return h.Host.ListUsageSessions(ctx)
}

func (h *monitorChangingHost) PasteUsageMonitor(ctx context.Context, p term.PaneRef, sid string, c ops.Cursor, row string) error {
	if h.beforePaste != nil {
		h.beforePaste(p)
	}
	err := h.Host.PasteUsageMonitor(ctx, p, sid, c, row)
	if err == nil && h.afterPaste != nil {
		h.afterPaste(ctx)
	}
	return err
}

func (h *monitorChangingHost) SubmitUsageMonitor(ctx context.Context, p term.PaneRef, sid string, c ops.Cursor, row string) error {
	if h.beforeSubmit != nil {
		h.beforeSubmit(p)
	}
	return h.Host.SubmitUsageMonitor(ctx, p, sid, c, row)
}

// A process umask of 0002 otherwise leaves the test home writable by
// its group. A real Worker correctly refuses such a profile.
func privateMonitorFixtureDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestUsageMonitorCodexNeedsPositiveSignOut(t *testing.T) {
	for _, tc := range []struct {
		name, result string
		signedOut    bool
	}{
		{"explicit", `{"account":null,"requiresOpenaiAuth":true}`, true},
		{"missing", `{"requiresOpenaiAuth":true}`, false},
		{"null", `{"account":null}`, false},
		{"disabled", `{"account":null,"requiresOpenaiAuth":false}`, false},
		{"malformed", `{"account":[],"requiresOpenaiAuth":true}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent bytes.Buffer
			response := `{"id":1,"result":{}}` + "\n" + `{"id":2,"result":` + tc.result + "}\n"
			pipe := codexStatusPipe{scanner: bufio.NewScanner(strings.NewReader(response)), input: json.NewEncoder(&sent)}
			_, err := readCodexAccountStatus(pipe, "", time.Now(), true)
			var status nativeAuthStatus
			if got := errors.As(err, &status) && status.status == "signed_out"; got != tc.signedOut {
				t.Fatalf("evidence = %v, sign-out = %t", err, got)
			}
			if !strings.Contains(sent.String(), `"refreshToken":false`) || strings.Contains(sent.String(), "rateLimits/read") {
				t.Fatal("monitor issued a different native action")
			}
		})
	}
}

// TestUsageMonitorConsoleFixture only renders and reads a console when the
// integration test launches this binary on a private tmux socket. It also
// gives the test a precise record of bytes submitted to the fake harness.
func TestUsageMonitorConsoleFixture(t *testing.T) {
	path := os.Getenv("MINION_TEST_MONITOR_CONSOLE")
	if path == "" {
		return
	}
	cmd := exec.Command("stty", "raw", "-echo")
	cmd.Stdin = os.Stdin
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	glyphs := strings.Repeat("─", 65)
	paint := func(input string) {
		if os.Getenv("MINION_TEST_MONITOR_CHANGE") == "painted" {
			// A modern interactive editor uses an inverse space for the
			// caret. Typing hides the navigation hint.
			hint := ""
			if input == "" {
				hint = " · ← for agents"
			}
			fmt.Printf("\x1b[?25l\x1b[2J\x1b[H%s\r\n❯\u00a0%s\x1b[7m \x1b[0m\r\n%s\r\n  ⏸ manual mode on%s\x1b[2;%dH", glyphs, input, glyphs, hint, 3+len(input))
			return
		}
		fmt.Printf("\x1b[2J\x1b[H%s\r\n❯ %s\r\n%s\r\n  ? for shortcuts", glyphs, input, glyphs)
		if os.Getenv("MINION_TEST_MONITOR_CHANGE") == "duplicate" && input == ops.UsageMonitorPrompt {
			fmt.Printf("\r\n❯ %s", input)
		}
		fmt.Printf("\x1b[2;%dH", 3+len(input))
	}
	draft := os.Getenv("MINION_TEST_MONITOR_DRAFT")
	paint(draft)
	read := bufio.NewReader(os.Stdin)
	for {
		b, err := read.ReadByte()
		if err != nil {
			return
		}
		if b == '\r' {
			f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = fmt.Fprintln(f, draft)
			_ = f.Close()
			draft = ""
		} else if b == '!' && draft != "" {
			draft = "x" + draft[1:]
		} else if b == '!' {
			// Simulate a newly rendered prompt at the exact same cursor.
			fmt.Print("\x1b[2;1Hx\x1b[2;3H")
			continue
		} else if b >= ' ' && b <= '~' {
			draft += string(b)
		}
		if os.Getenv("MINION_TEST_MONITOR_CHANGE") == "1" && draft == ops.UsageMonitorPrompt {
			draft = "x" + draft[1:]
		}
		if os.Getenv("MINION_TEST_MONITOR_CHANGE") == "account" && draft == ops.UsageMonitorPrompt {
			writeMonitorFixture(t, filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "auth-fixture"), `{"loggedIn":true,"authMethod":"claude.ai","accountId":"new"}`, 0o600)
		}
		paint(draft)
	}
}

func TestUsageMonitorTmux(t *testing.T) {
	probe, _ := realExecutor(t)
	legacy := !probe.host.(*tmux.Host).Version().AtLeast(3, 1)
	type monitorCase struct {
		name, draft, change, login, action string
		outcome                            ops.Outcome
		reason                             string
	}
	cases := []monitorCase{
		{name: "verified_and_once", outcome: ops.OutcomeDelivered},
		{name: "private_link", action: "private", outcome: ops.OutcomeDelivered},
		{name: "private_stream_reset", action: "private_stream_reset", outcome: ops.OutcomePartial, reason: "monitor_unavailable"},
		{name: "private_pause_after_paste", action: "private_pause_after_paste", outcome: ops.OutcomePartial, reason: "monitor_not_shared"},
		{name: "private_draft", action: "private", draft: "do not send", outcome: ops.OutcomeFailedNotSent, reason: "monitor_busy"},
		{name: "private_wrong_account", action: "private", login: `{"loggedIn":true,"authMethod":"claude.ai","accountId":"other"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_changed"},
		{name: "private_direct", action: "private_direct"},
		{name: "private_preview", action: "private_preview"},
		{name: "verified_wrap", action: "wrapped", outcome: ops.OutcomeDelivered},
		{name: "painted_caret", change: "painted", outcome: ops.OutcomeDelivered},
		{name: "painted_draft", change: "painted", draft: "draft", outcome: ops.OutcomeFailedNotSent, reason: "monitor_busy"},
		{name: "draft", draft: "unfinished owner text", outcome: ops.OutcomeFailedNotSent, reason: "monitor_busy"},
		{name: "changed_after_paste", change: "1", outcome: ops.OutcomePartial, reason: "monitor_busy"},
		{name: "duplicate_staged_row", change: "duplicate", outcome: ops.OutcomePartial, reason: "monitor_editor_unavailable"},
		{name: "empty_row_changed_in_tmux_queue", action: "race_paste", outcome: ops.OutcomeFailedNotSent, reason: "monitor_busy"},
		{name: "same_length_staged_row_changed_in_tmux_queue", action: "race_enter", outcome: ops.OutcomePartial, reason: "monitor_busy"},
		{name: "account_changed_after_paste", change: "account", outcome: ops.OutcomePartial, reason: "monitor_changed"},
		{name: "wrong_account", login: `{"loggedIn":true,"authMethod":"claude.ai","accountId":"other"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_changed"},
		{name: "signed_out", login: `{"loggedIn":false,"authMethod":"none"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_signed_out"},
		{name: "ambiguous_auth", login: `{"authMethod":"none"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "wrong_instance", action: "replace", outcome: ops.OutcomeFailedNotSent, reason: "monitor_changed"},
		{name: "request_expired", action: "expired", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "session_temporarily_absent", action: "absent", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "session_inventory_unavailable", action: "inventory_error", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "process_replaced", action: "restart", outcome: ops.OutcomeFailedNotSent, reason: "monitor_changed"},
		{name: "missing_heartbeat", action: "no_heartbeat", outcome: ops.OutcomeFailedNotSent, reason: "monitor_needs_turn"},
		{name: "schedule_evidence_missing", action: "unknown_schedule", outcome: ops.OutcomeFailedNotSent, reason: "monitor_needs_turn"},
		{name: "scheduled_work", action: "schedule", outcome: ops.OutcomeFailedNotSent, reason: "monitor_busy"},
		{name: "runtime_auth_stale", action: "auth_failure", outcome: ops.OutcomeFailedNotSent, reason: "monitor_signed_out"},
		{name: "runtime_auth_recovered", action: "auth_recovered", outcome: ops.OutcomeDelivered},
		{name: "runtime_auth_native_resumed", action: "auth_resumed", outcome: ops.OutcomeFailedNotSent, reason: "monitor_needs_turn"},
		{name: "pending_runtime_auth_native_logout", action: "auth_resumed", login: `{"loggedIn":false,"authMethod":"none"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_needs_turn"},
		{name: "pending_runtime_auth_native_account_changed", action: "auth_resumed", login: `{"loggedIn":true,"authMethod":"claude.ai","accountId":"other"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_needs_turn"},
		{name: "runtime_auth_busy", action: "auth_busy", outcome: ops.OutcomeFailedNotSent, reason: "monitor_signed_out"},
		{name: "runtime_auth_unshared", action: "auth_unshared"},
		{name: "wrong_routed_stamp", action: "stamp"},
		{name: "exporter_overridden", action: "override_exporter", outcome: ops.OutcomeFailedNotSent, reason: "monitor_no_exporter"},
		{name: "provider_override", action: "route_override", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unsupported"},
		{name: "shell", action: "shell", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "attached", action: "attached", outcome: ops.OutcomeFailedNotSent, reason: "monitor_busy"},
		{name: "synchronized", action: "synchronized", outcome: ops.OutcomeFailedNotSent, reason: "monitor_busy"},
		{name: "preview_only", action: "preview"},
		{name: "unshared", action: "unshared"},
		{name: "wrong_owner", action: "owner"},
	}
	if legacy {
		// In 3.0a session_attached can miss an active control client.
		// Authentication checks are still available but no input is safe.
		cases = []monitorCase{
			{name: "passive_legacy", outcome: ops.OutcomeFailedNotSent, reason: "monitor_terminal_upgrade"},
			{name: "signed_out", login: `{"loggedIn":false,"authMethod":"none"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_terminal_upgrade"},
			{name: "unshared", action: "unshared"},
			{name: "wrong_owner", action: "owner"},
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			var syntheticHost *monitorChangingHost
			ex, srv := realExecutorWith(t, func(srv *tmuxtest.Server, host term.SessionHost) term.SessionHost {
				h := &monitorChangingHost{Host: host.(*tmux.Host)}
				syntheticHost = h
				switch tc.action {
				case "race_paste":
					h.beforePaste = func(p term.PaneRef) {
						srv.SendKeys(p.ID, "!")
						srv.WaitFor(p.ID, "\nx\n", 3*time.Second)
					}
				case "race_enter":
					h.beforeSubmit = func(p term.PaneRef) {
						srv.SendKeys(p.ID, "!")
						srv.WaitFor(p.ID, "xeply OK only. No tools.", 3*time.Second)
					}
				}
				return h
			})
			st := ex.state.(*store.Store)
			workerID, owner := ops.NewUUIDv7(), ops.NewUUIDv7()
			ex.Policy().SetWorkerID(workerID)
			ex.Policy().SetOwnerID(owner)
			if err := st.SaveEnrollment(ctx, store.Enrollment{HubPub: bytes.Repeat([]byte{1}, 32), WorkerID: workerID, Owner: "test", OwnerID: owner}); err != nil {
				t.Fatal(err)
			}
			welcome := store.WelcomeInfo{WorkerID: workerID, Owner: "test", OwnerID: owner, UsagePolicy: ops.UsageVersion}
			if err := st.UpdateWelcome(ctx, welcome); err != nil {
				t.Fatal(err)
			}
			grant, err := st.UsageMonitorGrantID(ctx, workerID, owner)
			if err != nil || grant == "" {
				t.Fatalf("no effective grant: %v", err)
			}
			ex.registerUsage(st)
			if !slices.Contains(ex.Features(), proto.FeatureUsageMonitorV1) {
				t.Fatal("capable Worker did not advertise monitor support")
			}

			dir := privateMonitorFixtureDir(t)
			profile := filepath.Join(dir, "profile")
			if err := os.Mkdir(profile, 0o700); err != nil {
				t.Fatal(err)
			}
			writeMonitorFixture(t, filepath.Join(profile, "settings.json"), `{"statusLine":{"command":"minion _claude-export"}}`, 0o600)
			writeMonitorFixture(t, filepath.Join(profile, ".credentials.json"), `{}`, 0o600)
			login := tc.login
			if login == "" {
				login = `{"loggedIn":true,"authMethod":"claude.ai","accountId":"monitor-test"}`
			}
			writeMonitorFixture(t, filepath.Join(profile, "auth-fixture"), login, 0o600)
			writeMonitorFixture(t, filepath.Join(dir, "claude"), "#!/bin/sh\n[ \"$*\" = 'auth status' ] || exit 2\ncat -- \"$CLAUDE_CONFIG_DIR/auth-fixture\"\n", 0o700)
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("CLAUDE_CONFIG_DIR", "")
			file := filepath.Join(dir, "submitted")
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			child := filepath.Join(profile, "claude")
			if err := os.Symlink(exe, child); err != nil {
				t.Fatal(err)
			}
			fixture := []string{"env", "ANTHROPIC_API_KEY=", "ANTHROPIC_AUTH_TOKEN=", "ANTHROPIC_BASE_URL=", "CLAUDE_CODE_OAUTH_TOKEN=",
				"CLAUDE_CODE_USE_BEDROCK=", "CLAUDE_CODE_USE_VERTEX=", "CLAUDE_CODE_USE_FOUNDRY=", "CLAUDE_CONFIG_DIR=" + profile,
				"MINION_TEST_MONITOR_CONSOLE=" + file, "MINION_TEST_MONITOR_DRAFT=" + tc.draft, "MINION_TEST_MONITOR_CHANGE=" + tc.change,
				child, "-test.run=^TestUsageMonitorConsoleFixture$"}
			if tc.action == "wrapped" {
				fixture = append([]string{"sh", "-c", `"$@"; :`, "monitor-wrapper"}, fixture...)
			}
			socketTarget := srv.NewSession("monitor", fixture...)
			ready := "? for shortcuts"
			if tc.change == "painted" {
				ready = "manual mode on"
			}
			srv.WaitFor(socketTarget, ready, 5*time.Second)
			host, _ := ex.monitorHost()
			ss, err := host.ListUsageSessions(ctx)
			if err != nil || len(ss) != 1 {
				t.Fatalf("monitor sessions = %d, %v", len(ss), err)
			}
			session := ss[0]
			pane, _ := session.ActivePane()
			pid := agentdetect.New().ForegroundPID(ctx, pane.Ref.PID, "claude")
			if pid <= 0 {
				t.Fatalf("fixture is not confirmed foreground: pane command=%q", pane.Ref.Command)
			}
			event := store.HarnessEvent{Harness: "claude", Session: session.Name, Pane: pane.Ref.ID, Created: session.Created.Unix(),
				ProcessPID: pid, ProcessBirth: agentdetect.ProcessBirth(pid), NativeID: ops.UsageID("fake-native"),
				At: time.Now().Add(-time.Millisecond), Kind: "turn_succeeded", Registry: map[string]string{},
				SchedulesKnown: tc.action != "unknown_schedule", PendingSchedules: tc.action == "schedule"}
			if err := st.RecordHarnessEvent(ctx, grant, event); err != nil {
				t.Fatal(err)
			}
			if tc.action != "no_heartbeat" {
				event.At, event.Kind, event.Registry = time.Now().Add(-time.Microsecond), "heartbeat", nil
				event.SchedulesKnown, event.PendingSchedules = false, false
				if err := st.RecordHarnessEvent(ctx, grant, event); err != nil {
					t.Fatal(err)
				}
			}
			if strings.HasPrefix(tc.action, "auth_") {
				for _, kind := range []string{"turn_auth_failed", "turn_end", "heartbeat"} {
					event.At, event.Kind = time.Now(), kind
					if err := st.RecordHarnessEvent(ctx, grant, event); err != nil {
						t.Fatal(err)
					}
				}
				if tc.action == "auth_recovered" {
					event.At, event.Kind, event.Registry = time.Now(), "turn_succeeded", map[string]string{}
					event.SchedulesKnown = true
					if err := st.RecordHarnessEvent(ctx, grant, event); err != nil {
						t.Fatal(err)
					}
				}
				if tc.action == "auth_resumed" || tc.action == "auth_busy" {
					kind := "turn_start"
					if tc.action == "auth_resumed" {
						kind, event.NativeID = "session_start", ops.UsageID("fake resumed native")
					}
					event.At, event.Kind = time.Now(), kind
					if err := st.RecordHarnessEvent(ctx, grant, event); err != nil {
						t.Fatal(err)
					}
				}
			}
			account, _ := subscriptionAccount("Anthropic", nativeAccount{AccountID: "monitor-test"}, time.Now().UnixMilli())
			r, err := usageSnapshot(ctx, ex.host)
			if err != nil || len(r.Sessions) != 1 || r.Sessions[0].MonitorBinding == "" {
				t.Fatalf("could not attest monitor binding: %v", err)
			}
			m := ops.UsageMonitorTarget{SessionID: ops.UsageID("hub-session", workerID, r.Sessions[0].ID), Name: session.Name, Binding: r.Sessions[0].MonitorBinding,
				AccountID: account.ID, Provider: account.Provider, Harness: "claude", AuthMode: "subscription", ExpiresAt: time.Now().Add(20 * time.Second).UnixMilli()}
			if tc.action == "replace" {
				m.Binding = ops.UsageID("unrelated instance")
			}
			if tc.action == "expired" {
				m.ExpiresAt = time.Now().Add(-time.Second).UnixMilli()
			}
			if tc.action == "absent" {
				syntheticHost.listUsage = func(context.Context) ([]term.Session, error) { return nil, nil }
			}
			if tc.action == "inventory_error" {
				syntheticHost.listUsage = func(context.Context) ([]term.Session, error) { return nil, errors.New("synthetic inventory error") }
			}
			if tc.action == "shell" {
				if _, err := srv.Tmux("respawn-pane", "-k", "-t", pane.Ref.ID, "sh"); err != nil {
					t.Fatal(err)
				}
			}
			if tc.action == "restart" {
				if _, err := srv.Tmux(append([]string{"respawn-pane", "-k", "-t", pane.Ref.ID}, fixture...)...); err != nil {
					t.Fatal(err)
				}
				srv.WaitFor(socketTarget, "? for shortcuts", 5*time.Second)
			}
			if tc.action == "attached" {
				srv.AttachControlClient(session.Name)
				eventually(t, func() bool {
					ss, err := host.ListUsageSessions(ctx)
					return err == nil && len(ss) == 1 && ss[0].Attached
				})
			}
			if tc.action == "synchronized" {
				if _, err := srv.Tmux("set-window-option", "-t", pane.Ref.ID, "synchronize-panes", "on"); err != nil {
					t.Fatal(err)
				}
			}
			m.PrivatePrompt = strings.HasPrefix(tc.action, "private")
			if tc.action == "unshared" || tc.action == "auth_unshared" || m.PrivatePrompt {
				if err := st.SaveShare(store.ShareSelection{Mode: store.ShareSelect}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.action == "preview" || tc.action == "private_preview" {
				ex.Policy().SetPreviewOnly(true)
			}
			if tc.action == "override_exporter" {
				writeMonitorFixture(t, filepath.Join(profile, "settings.local.json"), `{"statusLine":{"command":"false"}}`, 0o600)
			}
			if tc.action == "route_override" {
				writeMonitorFixture(t, filepath.Join(profile, "settings.local.json"), `{"env":{"CLAUDE_CODE_USE_BEDROCK":"1"}}`, 0o600)
			}
			if tc.name == "signed_out" || tc.name == "pending_runtime_auth_native_logout" {
				if err := os.Remove(filepath.Join(profile, ".credentials.json")); err != nil {
					t.Fatal(err)
				}
			}
			if want := map[string]string{"passive_legacy": "terminal_upgrade", "signed_out": "signed_out", "verified_and_once": "ready", "draft": "busy", "unshared": "not_shared",
				"missing_heartbeat": "needs_turn", "schedule_evidence_missing": "needs_turn", "scheduled_work": "busy", "runtime_auth_stale": "signed_out",
				"runtime_auth_recovered": "ready", "runtime_auth_unshared": "signed_out", "runtime_auth_native_resumed": "needs_turn",
				"pending_runtime_auth_native_logout": "signed_out", "pending_runtime_auth_native_account_changed": "changed", "request_expired": "unavailable",
				"session_temporarily_absent": "unavailable", "session_inventory_unavailable": "unavailable", "wrong_instance": "changed", "process_replaced": "changed",
				"runtime_auth_busy": "signed_out", "exporter_overridden": "no_exporter",
				"provider_override": "unsupported", "wrong_account": "changed", "ambiguous_auth": "unavailable"}[tc.name]; want != "" {
				wantVerified := want == "terminal_upgrade" || want == "ready" || want == "busy" || want == "not_shared" || want == "no_exporter" || want == "needs_turn"
				wantVerified = wantVerified && tc.action != "auth_resumed"
				b, _ := json.Marshal(ops.WorkerUsageArgs{WorkerID: workerID, Monitor: &m})
				collector := &proto.Origin{Kind: proto.OriginWorker, SourceWorkerID: workerID, SourceWorkerOwnerID: owner, SourceWorkerFP: "test-fingerprint"}
				got, err := ex.Execute(ctx, Request{Op: ops.OpWorkerUsage, Actions: allActions, Args: b, Origin: collector, TargetWorkerID: workerID})
				var observed ops.UsageReport
				if err != nil || json.Unmarshal(got, &observed) != nil || observed.MonitorStatus != want || observed.MonitorVerified != wantVerified || len(observed.Accounts)+len(observed.Sessions) != 0 {
					t.Fatalf("typed observation = %s, %v; want %s/verified=%t", got, err, want, wantVerified)
				}
			}
			args := ops.SendTextArgs{Monitor: &m, WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, Target: ops.Target{WorkerID: workerID, SessionName: session.Name}, Text: ops.UsageMonitorPrompt, Submit: true, AgentOnly: true}
			b, _ := json.Marshal(args)
			origin := &proto.Origin{Kind: proto.OriginUser, UserID: owner}
			if tc.action == "owner" {
				origin.UserID = ops.NewUUIDv7()
			}
			request := Request{Op: ops.OpSendText, Actions: allActions, Args: b, Origin: origin}
			if tc.action == "stamp" {
				request.TargetWorkerID = ops.NewUUIDv7()
			}
			if tc.outcome == "" {
				before := srv.Capture(socketTarget)
				_, err := ex.Execute(ctx, request)
				if ae, ok := AsAPIError(err); !ok || ae.Code != proto.CodeForbidden {
					t.Fatalf("expected policy refusal, got %v", err)
				}
				if out, _ := os.ReadFile(file); len(out) > 0 {
					t.Fatalf("policy refusal submitted bytes: %q", out)
				}
				if srv.Capture(socketTarget) != before {
					t.Fatal("policy refusal changed the pane")
				}
				return
			}
			write := func() ops.WriteResult {
				t.Helper()
				if tc.action == "private" || tc.action == "private_stream_reset" || tc.action == "private_pause_after_paste" {
					var onStream func(*fakeOpStream)
					var workPaused func() bool
					if tc.action == "private_stream_reset" {
						onStream = func(st *fakeOpStream) {
							syntheticHost.afterPaste = func(ctx context.Context) {
								srv.WaitFor(socketTarget, ops.UsageMonitorPrompt, 3*time.Second)
								st.abandon()
								select {
								case <-ctx.Done():
								case <-time.After(500 * time.Millisecond):
								}
							}
						}
					}
					if tc.action == "private_pause_after_paste" {
						paused := false
						syntheticHost.afterPaste = func(context.Context) { paused = true }
						workPaused = func() bool { return paused }
					}
					return privateMonitorCall(t, ex, owner, args, onStream, workPaused)
				}
				got, err := ex.Execute(ctx, request)
				var res ops.WriteResult
				if err != nil || json.Unmarshal(got, &res) != nil {
					t.Fatalf("write = %s, %v", got, err)
				}
				return res
			}
			before := srv.Capture(socketTarget)
			if tc.action == "private" {
				if err := ex.checkPolicy(ctx, args.Target, true); err == nil {
					t.Fatal("the ordinary console must remain private")
				}
			}
			if res := write(); res.Outcome != tc.outcome || res.Reason != tc.reason || res.Forceable || res.Pane != nil {
				t.Fatalf("write result = %+v, want %s/%s", res, tc.outcome, tc.reason)
			}
			if tc.outcome == ops.OutcomeFailedNotSent && tc.action != "shell" && tc.action != "race_paste" && srv.Capture(socketTarget) != before {
				t.Fatal("a no-send result changed the pane")
			}
			if tc.outcome == ops.OutcomePartial {
				after := srv.Capture(socketTarget)
				if res := write(); res.Outcome != ops.OutcomePartial || res.Reason != tc.reason || srv.Capture(socketTarget) != after {
					t.Fatalf("a repeat of partial delivery affected the pane or changed its result: %+v", res)
				}
			}
			if tc.outcome == ops.OutcomeDelivered {
				if res := write(); res.Outcome != ops.OutcomeDelivered {
					t.Fatalf("changed cached outcome = %+v", res)
				}
				eventually(t, func() bool {
					out, _ := os.ReadFile(file)
					return string(out) == ops.UsageMonitorPrompt+"\n"
				})
			}
			out, _ := os.ReadFile(file)
			if (tc.outcome == ops.OutcomeDelivered && string(out) != ops.UsageMonitorPrompt+"\n") || (tc.outcome != ops.OutcomeDelivered && len(out) > 0) {
				t.Fatalf("unexpected submitted bytes: %q", out)
			}
		})
	}
}

func writeMonitorFixture(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func TestUsageMonitorPaintedCaretRequiresExactPosition(t *testing.T) {
	rule := strings.Repeat("─", 60)
	screen := func(text string) ops.Screen {
		pos := 2 + len(text)
		return ops.Screen{Width: 60, Height: 5, Lines: []string{rule, "❯\u00a0" + text + " ", rule, "  model · context 9%", "  ⏸ manual mode on"},
			Spans: []ops.StyleSpan{{Line: 1, Start: pos, End: pos + 1, Inverse: true}}}
	}
	empty := screen("")
	empty.Lines[4] += " · ← for agents"
	a, _, status := claudeMonitorComposer(empty, "")
	if status != "" {
		t.Fatalf("missing software caret: %s", status)
	}
	b, _, status := claudeMonitorComposer(screen(ops.UsageMonitorPrompt), ops.UsageMonitorPrompt)
	if status != "" || a.digest != b.digest {
		t.Fatalf("staging changed the editor: %s", status)
	}
	// tmux 3.3 keeps the space cells vacated by the footer navigation
	// hint on a monitor capture. Only that padding can be discounted.
	padded := screen(ops.UsageMonitorPrompt)
	padded.Lines[4] += strings.Repeat(" ", 15)
	withPadding, _, why := claudeMonitorComposer(padded, ops.UsageMonitorPrompt)
	if why != "" || withPadding.digest != a.digest {
		t.Fatal("footer padding hid a matching editor")
	}
	padded.Lines[4] = "  ⏵⏵ auto mode on"
	changed, _, why := claudeMonitorComposer(padded, ops.UsageMonitorPrompt)
	if why == "" && changed.digest == a.digest {
		t.Fatal("real mode change was ignored with the footer padding")
	}
	for name, change := range map[string]func(*ops.Screen){
		"missing":                 func(s *ops.Screen) { s.Spans = nil },
		"hidden draft":            func(s *ops.Screen) { s.Lines[1] += "hidden" },
		"extra spaces":            func(s *ops.Screen) { s.Lines[1] += "  " },
		"moved":                   func(s *ops.Screen) { s.Spans[0].Start++ },
		"wide selection":          func(s *ops.Screen) { s.Spans[0].End++ },
		"other mode":              func(s *ops.Screen) { s.Lines[3] = "  Approve execution?"; s.Lines[4] = "" },
		"absent rule":             func(s *ops.Screen) { s.Lines[0] = "" },
		"visible cursor mismatch": func(s *ops.Screen) { s.Cursor = &ops.Cursor{Col: 2, Row: 1} },
	} {
		bad := screen("")
		change(&bad)
		if _, _, reason := claudeMonitorComposer(bad, ""); reason == "" {
			t.Errorf("%s was accepted", name)
		}
	}
}

// Use the authenticated operation stream, including its access map. A bare
// Executor call carrying the same monitor body cannot open a private console.
func privateMonitorCall(t *testing.T, ex *Executor, owner string, a ops.SendTextArgs, onStream func(*fakeOpStream), paused func() bool) ops.WriteResult {
	t.Helper()
	server, err := NewOpServer(OpServerConfig{Executor: ex, Policy: ex.policy, WorkPaused: paused})
	if err != nil {
		t.Fatal(err)
	}
	access := policymap.Map{Serial: 1, WorkerID: a.Target.WorkerID, IssuedAt: time.Now().UnixMilli(),
		Users: []policymap.User{{UserID: owner, Name: "fixture-owner", Actions: []ops.Action{ops.ActionOperate}}}}
	link := linkFrom(mapLink(t, access))
	link.Welcome = HubWelcome{WorkerID: a.Target.WorkerID, OwnerID: owner}
	stream := newFakeOpStream(t, map[string]any{"type": proto.TypeOpRequest, "op": ops.OpSendText, "request_id": a.RequestID,
		"origin": proto.Origin{Kind: proto.OriginUser, UserID: owner}, "actions": []ops.Action{ops.ActionOperate}, "args": a})
	if onStream != nil {
		onStream(stream)
	}
	server.ServeStream(withLink(t.Context(), link), stream)
	if got := stream.types(t); !slices.Equal(got, []string{proto.TypeOpResult}) {
		t.Fatalf("private refresh refused by authenticated Worker: %v", stream.errorFrame(t).Code)
	}
	var frame OpResultFrame
	var result ops.WriteResult
	if json.Unmarshal(stream.frame(0), &frame) != nil || json.Unmarshal(frame.Result, &result) != nil {
		t.Fatal("invalid monitor result")
	}
	if err := ex.checkPolicy(t.Context(), a.Target, true); err == nil {
		t.Fatal("private monitor opened console access")
	}
	return result
}
