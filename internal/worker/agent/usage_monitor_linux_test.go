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
	listUsage       func(context.Context) ([]term.Session, error)
	beforeInventory func(context.Context)
}

func (h *monitorChangingHost) ListUsageSessions(ctx context.Context) ([]term.Session, error) {
	if h.beforeInventory != nil {
		h.beforeInventory(ctx)
	}
	if h.listUsage != nil {
		return h.listUsage(ctx)
	}
	return h.Host.ListUsageSessions(ctx)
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
		{name: "private_stream_reset", action: "private_stream_reset", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "shared_stream_reset", action: "shared_stream_reset", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "shared_pause_before_turn", action: "shared_pause", outcome: ops.OutcomeFailedNotSent, reason: "monitor_not_shared"},
		{name: "private_pause_before_turn", action: "private_pause", outcome: ops.OutcomeFailedNotSent, reason: "monitor_not_shared"},
		{name: "shared_pause_during_last_check", action: "shared_late_pause", outcome: ops.OutcomeFailedNotSent, reason: "monitor_not_shared"},
		{name: "private_pause_during_last_check", action: "private_late_pause", outcome: ops.OutcomeFailedNotSent, reason: "monitor_not_shared"},
		{name: "private_draft", action: "private", draft: "do not send", outcome: ops.OutcomeDelivered},
		{name: "private_wrong_account", action: "private", login: `{"loggedIn":true,"authMethod":"claude.ai","accountId":"other"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_changed"},
		{name: "private_direct", action: "private_direct"},
		{name: "private_preview", action: "private_preview"},
		{name: "verified_wrap", action: "wrapped", outcome: ops.OutcomeDelivered},
		{name: "verified_xdg_install", action: "xdg", outcome: ops.OutcomeDelivered},
		{name: "painted_caret", change: "painted", outcome: ops.OutcomeDelivered},
		{name: "painted_draft", change: "painted", draft: "draft", outcome: ops.OutcomeDelivered},
		{name: "draft", draft: "unfinished owner text", outcome: ops.OutcomeDelivered},
		{name: "account_changes_during_preflight", action: "account_changed", outcome: ops.OutcomeFailedNotSent, reason: "monitor_changed"},
		{name: "harness_replaced_during_preflight", action: "replace_cli", outcome: ops.OutcomeFailedNotSent, reason: "monitor_model_unavailable"},
		{name: "supported_after_upgrade", action: "updated_cli", outcome: ops.OutcomeDelivered},
		{name: "unknown_plugin_after_upgrade", action: "updated_plugin", outcome: ops.OutcomeFailedNotSent, reason: "monitor_model_unavailable"},
		{name: "active_model_substitution", action: "updated_model", outcome: ops.OutcomeFailedNotSent, reason: "monitor_model_unavailable"},
		{name: "unexpected_mcp_server", action: "mcp", outcome: ops.OutcomeFailedNotSent, reason: "monitor_model_unavailable"},
		{name: "unexpected_tool_request", action: "tool", outcome: ops.OutcomeUnknown, reason: "monitor_unavailable"},
		{name: "unknown_quota_response", action: "quota_missing", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "quota_unknown_window", action: "quota_unknown_window", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "quota_duplicate_limit", action: "quota_duplicate_limit", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "quota_invalid_value", action: "quota_invalid_value", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "quota_invalid_reset", action: "quota_invalid_reset", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "quota_missing_value", action: "quota_missing_value", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "quota_model_window_invalid", action: "quota_model_window_invalid", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "quota_expired_and_unrecognized", action: "quota_expired_and_unrecognized", outcome: ops.OutcomeDelivered},
		{name: "quota_missing_windows", action: "quota_missing_windows", outcome: ops.OutcomeDelivered},
		// The members Claude Code 2.1.358 answers with, no window running.
		{name: "quota_current_release", action: "quota_current_release", outcome: ops.OutcomeDelivered},
		{name: "quota_running_in_list", action: "quota_running_in_list", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "quota_percent_without_reset", action: "quota_percent_without_reset", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "quota_unknown_without_reset", action: "quota_unknown_without_reset", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "team_subscription", action: "team", login: `{"loggedIn":true,"authMethod":"claude.ai","accountId":"monitor-test","subscriptionType":"team"}`, outcome: ops.OutcomeDelivered},
		{name: "team_settings_on_their_way", action: "team_pending", login: `{"loggedIn":true,"authMethod":"claude.ai","accountId":"monitor-test","subscriptionType":"team"}`, outcome: ops.OutcomeDelivered},
		{name: "team_saved_settings", action: "team_saved", login: `{"loggedIn":true,"authMethod":"claude.ai","accountId":"monitor-test","subscriptionType":"team"}`, outcome: ops.OutcomeDelivered},
		{name: "team_native_quota", action: "team_native", login: `{"loggedIn":true,"authMethod":"claude.ai","accountId":"monitor-test","subscriptionType":"team"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_native"},
		{name: "team_settings_unknown", action: "team_failed", login: `{"loggedIn":true,"authMethod":"claude.ai","accountId":"monitor-test","subscriptionType":"team"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_model_unavailable"},
		{name: "team_organization_settings", action: "team_managed", login: `{"loggedIn":true,"authMethod":"claude.ai","accountId":"monitor-test","subscriptionType":"team"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_organization_settings"},
		{name: "enterprise_subscription_native_only", login: `{"loggedIn":true,"authMethod":"claude.ai","accountId":"monitor-test","subscriptionType":"enterprise"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_model_unavailable"},
		{name: "unsupported_detached_protocol", action: "unsupported_detached_protocol", outcome: ops.OutcomeFailedNotSent, reason: "monitor_model_unavailable"},
		{name: "different_model_in_turn_receipt", action: "bad_receipt", outcome: ops.OutcomeUnknown, reason: "monitor_unavailable"},
		{name: "native_quota_avoids_turn", action: "native", outcome: ops.OutcomeFailedNotSent, reason: "monitor_native"},
		{name: "stale_native_quota_allows_check", action: "stale_native", outcome: ops.OutcomeDelivered},
		{name: "wrong_account", login: `{"loggedIn":true,"authMethod":"claude.ai","accountId":"other"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_changed"},
		{name: "signed_out", login: `{"loggedIn":false,"authMethod":"none"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_signed_out"},
		{name: "ambiguous_auth", login: `{"authMethod":"none"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "wrong_instance", action: "replace", outcome: ops.OutcomeFailedNotSent, reason: "monitor_changed"},
		{name: "request_expired", action: "expired", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "session_temporarily_absent", action: "absent", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "session_inventory_unavailable", action: "inventory_error", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "process_replaced", action: "restart", outcome: ops.OutcomeFailedNotSent, reason: "monitor_changed"},
		{name: "missing_heartbeat", action: "no_heartbeat", outcome: ops.OutcomeDelivered},
		{name: "schedule_evidence_missing", action: "unknown_schedule", outcome: ops.OutcomeDelivered},
		{name: "scheduled_work", action: "schedule", outcome: ops.OutcomeDelivered},
		{name: "runtime_auth_stale", action: "auth_failure", outcome: ops.OutcomeFailedNotSent, reason: "monitor_signed_out"},
		{name: "runtime_auth_recovered", action: "auth_recovered", outcome: ops.OutcomeDelivered},
		{name: "runtime_auth_login_renewed", action: "auth_renewed", outcome: ops.OutcomeDelivered},
		{name: "runtime_auth_other_login_renewed", action: "auth_renewed", login: `{"loggedIn":true,"authMethod":"claude.ai","accountId":"other"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_signed_out"},
		{name: "runtime_auth_native_resumed", action: "auth_resumed", outcome: ops.OutcomeDelivered},
		{name: "pending_runtime_auth_native_logout", action: "auth_resumed", login: `{"loggedIn":false,"authMethod":"none"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_signed_out"},
		{name: "pending_runtime_auth_native_account_changed", action: "auth_resumed", login: `{"loggedIn":true,"authMethod":"claude.ai","accountId":"other"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_changed"},
		{name: "runtime_auth_busy", action: "auth_busy", outcome: ops.OutcomeFailedNotSent, reason: "monitor_signed_out"},
		{name: "runtime_auth_unshared", action: "auth_unshared"},
		{name: "wrong_routed_stamp", action: "stamp"},
		{name: "exporter_overridden", action: "override_exporter", outcome: ops.OutcomeDelivered},
		{name: "provider_override", action: "route_override", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unsupported"},
		{name: "shell", action: "shell", outcome: ops.OutcomeFailedNotSent, reason: "monitor_unavailable"},
		{name: "attached", action: "attached", outcome: ops.OutcomeDelivered},
		{name: "synchronized", action: "synchronized", outcome: ops.OutcomeDelivered},
		{name: "preview_only", action: "preview"},
		{name: "unshared", action: "unshared"},
		{name: "wrong_owner", action: "owner"},
	}
	if legacy {
		// In 3.0a session_attached can miss an active control client, so no
		// console input is safe. The message is not console input.
		cases = []monitorCase{
			{name: "verified_and_once", outcome: ops.OutcomeDelivered},
			{name: "signed_out", login: `{"loggedIn":false,"authMethod":"none"}`, outcome: ops.OutcomeFailedNotSent, reason: "monitor_signed_out"},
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
			var auth map[string]any
			if err := json.Unmarshal([]byte(login), &auth); err != nil {
				t.Fatal(err)
			}
			auth["apiProvider"], auth["email"] = "firstParty", "monitor@example.invalid"
			if auth["subscriptionType"] == nil {
				auth["subscriptionType"] = "max"
			}
			authFixture, _ := json.Marshal(auth)
			writeMonitorFixture(t, filepath.Join(profile, "auth-fixture"), string(authFixture), 0o600)
			writeMonitorFixture(t, filepath.Join(dir, "claude"), `#!/bin/sh
[ "$*" = 'auth status' ] || exit 2
cat -- "$CLAUDE_CONFIG_DIR/auth-fixture"
`, 0o700)
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("CLAUDE_CONFIG_DIR", "")
			writeMonitorFixture(t, filepath.Join(profile, "scenario"), tc.action, 0o600)
			if strings.HasPrefix(tc.action, "team") {
				// Claude Code's copy of what the organization set.
				settings := "{}"
				if tc.action == "team_managed" {
					settings = `{"env":{}}`
				}
				writeMonitorFixture(t, filepath.Join(profile, "remote-settings.json"), settings, 0o600)
			}
			var dataHome string
			if tc.action == "xdg" {
				dataHome = filepath.Join(profile, "data")
			}
			launcher := installClaudeMonitorFixture(t, dir, dataHome, claudeMonitorMinVersion)
			if strings.HasPrefix(tc.action, "updated_") {
				next := installClaudeMonitorFixture(t, dir, dataHome, "2.1.352")
				if next != launcher {
					t.Fatal("fixture launcher changed paths")
				}
			}
			file := filepath.Join(dir, "submitted")
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			child := filepath.Join(profile, "claude")
			if err := os.Symlink(exe, child); err != nil {
				t.Fatal(err)
			}
			fixture := []string{"env", "-i", "PATH=/usr/bin:/bin", "TERM=xterm-256color", "HOME=" + dir, "ANTHROPIC_API_KEY=", "ANTHROPIC_AUTH_TOKEN=", "ANTHROPIC_BASE_URL=", "CLAUDE_CODE_OAUTH_TOKEN=",
				"CLAUDE_CODE_USE_BEDROCK=", "CLAUDE_CODE_USE_VERTEX=", "CLAUDE_CODE_USE_FOUNDRY=", "CLAUDE_CONFIG_DIR=" + profile,
				"MINION_TEST_MONITOR_CONSOLE=" + file, "MINION_TEST_MONITOR_DRAFT=" + tc.draft, "MINION_TEST_MONITOR_CHANGE=" + tc.change}
			if dataHome != "" {
				fixture = append(fixture, "XDG_DATA_HOME="+dataHome)
			}
			fixture = append(fixture, child, "-test.run=^TestUsageMonitorConsoleFixture$")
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
				if tc.action == "auth_renewed" {
					// The failure is a day old, the status line still repaints,
					// and the profile has been signed in again since.
					if _, err := st.DB().ExecContext(ctx, "UPDATE harness_events SET at=at-? WHERE kind<>'heartbeat'", (26 * time.Hour).Nanoseconds()); err != nil {
						t.Fatal(err)
					}
					writeMonitorFixture(t, filepath.Join(profile, ".credentials.json"), `{"renewed":1}`, 0o600)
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
			preflightReached := func() bool {
				_, err := os.Stat(filepath.Join(profile, "preflight"))
				return err == nil
			}
			switch tc.action {
			case "replace_cli":
				syntheticHost.beforeInventory = func(context.Context) {
					if preflightReached() {
						installClaudeMonitorFixture(t, dir, dataHome, "2.1.352")
					}
				}
			}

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
			if want := map[string]string{"signed_out": "signed_out", "verified_and_once": "ready", "draft": "ready", "unshared": "not_shared",
				"missing_heartbeat": "ready", "schedule_evidence_missing": "ready", "scheduled_work": "ready", "runtime_auth_stale": "signed_out",
				"runtime_auth_recovered": "ready", "runtime_auth_login_renewed": "ready", "runtime_auth_other_login_renewed": "changed", "runtime_auth_unshared": "signed_out", "runtime_auth_native_resumed": "ready", "attached": "ready",
				"pending_runtime_auth_native_logout": "signed_out", "pending_runtime_auth_native_account_changed": "changed", "request_expired": "unavailable",
				"session_temporarily_absent": "unavailable", "session_inventory_unavailable": "unavailable", "wrong_instance": "changed", "process_replaced": "changed",
				"runtime_auth_busy": "signed_out", "exporter_overridden": "ready",
				"provider_override": "unsupported", "wrong_account": "changed", "ambiguous_auth": "unavailable"}[tc.name]; want != "" {
				wantVerified := want == "ready" || want == "not_shared"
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
				if tc.action == "private" || strings.HasSuffix(tc.action, "_stream_reset") || strings.HasSuffix(tc.action, "_pause") {
					var onStream func(*fakeOpStream)
					var workPaused func() bool
					if strings.HasSuffix(tc.action, "_stream_reset") {
						onStream = func(st *fakeOpStream) {
							syntheticHost.beforeInventory = func(ctx context.Context) {
								if !preflightReached() {
									return
								}
								st.abandon()
								select {
								case <-ctx.Done():
								case <-time.After(500 * time.Millisecond):
								}
							}
						}
					}
					if strings.HasSuffix(tc.action, "_pause") {
						workPaused = preflightReached
					}
					if strings.HasSuffix(tc.action, "_late_pause") {
						// The pause arrives while the last check lists the sessions.
						paused := false
						workPaused = func() bool { return paused }
						syntheticHost.beforeInventory = func(context.Context) { paused = paused || preflightReached() }
					}
					return usageMonitorStreamCall(t, ex, owner, args, onStream, workPaused)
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
			if tc.action != "shell" && srv.Capture(socketTarget) != before {
				t.Fatal("the isolated refresh changed the interactive pane")
			}
			if tc.outcome == ops.OutcomeDelivered {
				if res := write(); res.Outcome != ops.OutcomeDelivered {
					t.Fatalf("changed cached outcome = %+v", res)
				}
			}
			out, _ := os.ReadFile(filepath.Join(profile, "isolated-turn"))
			if (tc.outcome == ops.OutcomeDelivered && string(out) != ops.UsageMonitorPrompt+"\n") ||
				(tc.outcome == ops.OutcomeFailedNotSent && len(out) > 0) ||
				(tc.outcome == ops.OutcomeUnknown && string(out) != ops.UsageMonitorPrompt+"\n") {
				t.Fatalf("unexpected isolated submissions: %q", out)
			}
			if out, _ := os.ReadFile(file); len(out) > 0 {
				t.Fatalf("monitor typed into the conversation: %q", out)
			}
		})
	}
}

// What a quota reply says about running windows decides whether the paid
// message may be sent. Claude Code adds members with every other release.
func TestClaudeMonitorQuotaUnmeasured(t *testing.T) {
	now := time.Now()
	past, ahead := now.Add(-time.Hour).UTC().Format(time.RFC3339), now.Add(time.Hour).UTC().Format(time.RFC3339)
	current, old := now.Add(-time.Minute).UTC().Format(time.RFC3339), now.Add(-8*24*time.Hour).UTC().Format(time.RFC3339)
	for _, tc := range []struct {
		name, limits string
		unmeasured   bool
	}{
		{"nothing", `null`, true},
		{"empty members", `{"five_hour":null,"seven_day":null,"cinder_cove":null,"model_scoped":[],"limits":[]}`, true},
		{"harmless metadata", `{"tier":"standard","meter":{"warning":75},"severity":2,"flags":[1,2,3],"spend":{"used":{"amount_minor":900},"limit":null}}`, true},
		{"zero and null values", `{"limits":[{"kind":"weekly_all","percent":0,"resets_at":null}],"extra_usage":{"utilization":null},"other":{"used_percentage":0}}`, true},
		{"paid extra usage", `{"five_hour":null,"seven_day":null,"extra_usage":{"is_enabled":true,"utilization":14},"spend":{"percent":14}}`, true},
		{"extra usage with a running reset", `{"extra_usage":{"utilization":14,"resets_at":"` + ahead + `"}}`, false},
		{"expired entry", `{"limits":[{"kind":"weekly_all","percent":81,"resets_at":"` + past + `","models":[{"percent":5}]}]}`, true},
		{"breakdown of a week that is over", `{"seven_day_breakdown":{"as_of":"` + old + `","rows":[{"key":"chat","percent":2}]}}`, true},
		{"breakdown of a window that is over", `{"seven_day":{"utilization":81,"resets_at":"` + past + `"},"seven_day_breakdown":{"as_of":"` + current + `","rows":[{"percent":2}]}}`, true},
		{"breakdown of this week", `{"seven_day_breakdown":{"as_of":"` + current + `","rows":[{"key":"chat","percent":2}]}}`, false},
		{"list entry without a reset", `{"limits":[{"kind":"weekly_all","percent":81,"resets_at":null}]}`, false},
		{"expired beside running", `{"limits":[{"percent":100,"resets_at":"` + past + `"},{"percent":4}]}`, false},
		{"unknown utilization", `{"new_cycle":{"utilization":90}}`, false},
		{"unknown used percentage", `{"new_cycle":{"detail":[{"used_percentage":0.4}]}}`, false},
		{"another spelling", `{"newCycle":{"usedPercent":12}}`, false},
		{"running without a percentage", `{"new_cycle":{"resets_at":"` + ahead + `"}}`, false},
	} {
		if got := claudeMonitorQuotaUnmeasured(json.RawMessage(tc.limits), now); got != tc.unmeasured {
			t.Errorf("%s: unmeasured = %t, want %t", tc.name, got, tc.unmeasured)
		}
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
func usageMonitorStreamCall(t *testing.T, ex *Executor, owner string, a ops.SendTextArgs, onStream func(*fakeOpStream), paused func() bool) ops.WriteResult {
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
		t.Fatalf("refresh refused by authenticated Worker: %v", stream.errorFrame(t).Code)
	}
	var frame OpResultFrame
	var result ops.WriteResult
	if json.Unmarshal(stream.frame(0), &frame) != nil || json.Unmarshal(frame.Result, &result) != nil {
		t.Fatal("invalid monitor result")
	}
	if err := ex.checkPolicy(t.Context(), a.Target, true); (err != nil) != a.Monitor.PrivatePrompt {
		t.Fatal("monitor changed console access")
	}
	return result
}

func installClaudeMonitorFixture(t *testing.T, home, dataHome, version string) string {
	t.Helper()
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	versions := filepath.Join(dataHome, "claude", "versions")
	bin := filepath.Join(home, ".local", "bin", "claude")
	for _, dir := range []string{versions, filepath.Dir(bin)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(versions, version)
	script := strings.ReplaceAll(claudeMonitorFixtureScript, "FIXTURE_VERSION", version)
	writeMonitorFixture(t, file, script, 0o700)
	if err := os.Remove(bin); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.Symlink(file, bin); err != nil {
		t.Fatal(err)
	}
	return bin
}

const claudeMonitorFixtureScript = `#!/bin/sh
case "$*" in
  *"auth status") cat "$CLAUDE_CONFIG_DIR/auth-fixture"; exit ;;
esac
test -n "$CLAUDE_CONFIG_DIR" && test "$CLAUDE_CODE_DISABLE_MODEL_ACCESS_FALLBACK" = 1 || exit 2
test "$CLAUDE_CODE_MAX_RETRIES" = 0 && test "$CLAUDE_CODE_MAX_OUTPUT_TOKENS" = 16 || exit 2
case "$*" in
  *"--no-session-persistence --system-prompt-snapshot off --safe-mode --restricted --setting-sources "*) ;;
  *) exit 2 ;;
esac
case "$*" in
  *"--tools  --disallowed-tools * --strict-mcp-config --mcp-config "*) ;;
  *) exit 2 ;;
esac
case "$*" in
  *"--model claude-haiku-5-5 --effort low") ;;
  *) exit 2 ;;
esac
mode=$(cat "$CLAUDE_CONFIG_DIR/scenario")
plan=max label="Claude Max" served=ineligible
case "$mode" in
  team) plan=team label="Claude Team" served=ok ;;
  team_pending) plan=team label="Claude Team" served=pending ;;
  team_saved) plan=team label="Claude Team" served=stale_cache ;;
  team_*) plan=team label="Claude Team" served=failed ;;
esac
session=00000000-0000-4000-8000-000000000003
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"request_id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"subtype":"initialize"'*)
      capabilities='["get_usage_detached_v1"]'
      [ "$mode" != unsupported_detached_protocol ] || capabilities='[]'
      response='{"capabilities":'"$capabilities"',"account":{"email":"monitor@example.invalid","apiProvider":"firstParty","subscriptionType":"'"$label"'"},"claude_code_version":"FIXTURE_VERSION","current_permission_mode":"dontAsk","session_state":"idle","fast_mode_state":"off","work_in_flight":{"busy":false,"background_tasks":0,"session_crons":0},"models":[{"value":"haiku","resolvedModel":"claude-haiku-5-5","supportedEffortLevels":["low"]}]}'
      ;;
    *'"subtype":"get_settings"'*)
      active=claude-haiku-5-5
      [ "$mode" != updated_model ] || active=claude-opus-5-5
      response='{"effective":` + claudeMonitorSettings + `,"sources":[{"source":"flagSettings"}],"served_settings_state":"'"$served"'","applied":{"model":"'"$active"'","effort":"low","apiProvider":"firstParty"}}'
      [ "$served" != pending ] || served=ok
      ;;
    *'"subtype":"mcp_status"'*)
      response='{"mcpServers":[]}'
      [ "$mode" != mcp ] || response='{"mcpServers":[{"name":"unverified"}]}'
      ;;
    *'"subtype":"reload_plugins"'*)
      active='[]'
      [ "$mode" != updated_plugin ] || active='[{"name":"new-vendor-plugin"}]'
      response='{"commands":[],"agents":[],"plugins":'"$active"',"mcpServers":[],"error_count":0,"held":false}'
      ;;
    *'"subtype":"get_usage"'*)
      touch "$CLAUDE_CONFIG_DIR/preflight"
      case "$mode" in
        account_changed)
          printf '%s' '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","accountId":"other","email":"other@example.invalid","subscriptionType":"max"}' > "$CLAUDE_CONFIG_DIR/auth-fixture"
          ;;
      esac
      limits='null'
      [ "$mode" != native ] && [ "$mode" != team_native ] || limits='{"five_hour":{"utilization":3,"resets_at":"2099-12-01T04:30:00Z"}}'
      [ "$mode" != stale_native ] || limits='{"five_hour":{"utilization":3,"resets_at":"2000-12-01T04:30:00Z"}}'
      case "$mode" in
        quota_unknown_window) limits='{"new_cycle":{"utilization":90,"resets_at":"2099-12-01T04:30:00Z"}}' ;;
        quota_duplicate_limit) limits='{"five_hour":{"utilization":90,"resets_at":"2099-12-01T04:30:00Z"},"five_hour":null}' ;;
        quota_invalid_value) limits='{"five_hour":{"utilization":101,"resets_at":"2000-12-01T04:30:00Z"}}' ;;
        quota_invalid_reset) limits='{"five_hour":{"utilization":10,"resets_at":"invalid"}}' ;;
        quota_missing_value) limits='{"five_hour":{"resets_at":"2000-12-01T04:30:00Z"}}' ;;
        quota_model_window_invalid) limits='{"model_scoped":[{"utilization":30,"resets_at":"2000-12-01T04:30:00Z"}]}' ;;
        quota_expired_and_unrecognized) limits='{"five_hour":{"utilization":81,"resets_at":"2000-12-01T04:30:00Z"},"new_cycle":{}}' ;;
        quota_current_release) limits='{"five_hour":null,"seven_day":null,"seven_day_opus":null,"cinder_cove":null,"extra_usage":{"is_enabled":false,"utilization":null,"weekly":null},"limits":[{"kind":"weekly_all","percent":100,"resets_at":"2000-12-01T04:30:00Z","scope":null}],"meter":{"warning":75},"spend":{"used":{"amount_minor":0},"percent":0,"limit":null},"seven_day_breakdown":{"as_of":"2000-12-01T04:30:00Z","rows":[{"key":"chat","percent":2}]},"model_scoped":[]}' ;;
        quota_running_in_list) limits='{"five_hour":null,"seven_day":null,"limits":[{"kind":"weekly_all","percent":4,"resets_at":"2099-12-01T04:30:00Z"}],"model_scoped":[]}' ;;
        quota_percent_without_reset) limits='{"five_hour":null,"seven_day":null,"limits":[{"kind":"weekly_all","percent":81,"resets_at":null}],"model_scoped":[]}' ;;
        quota_unknown_without_reset) limits='{"new_cycle":{"utilization":90}}' ;;
        quota_missing_windows) limits='{"five_hour":null,"model_scoped":[]}' ;;
      esac
      response='{"subscription_type":"'"$plan"'","rate_limits_available":true,"rate_limits":'"$limits"'}'
      [ "$mode" != quota_missing ] || response='{"subscription_type":"max","rate_limits_available":true}'
      ;;
    *'"type":"user"'*)
      printf '%s\n' "$line" | sed -n 's/.*"content":"\([^"]*\)".*/\1/p' >> "$CLAUDE_CONFIG_DIR/isolated-turn"
      printf '%s\n' '{"type":"system","subtype":"init","session_id":"'"$session"'","cwd":"'"$PWD"'","model":"claude-haiku-5-5","claude_code_version":"FIXTURE_VERSION","permissionMode":"dontAsk","apiKeySource":"none","tools":[],"mcp_servers":[],"skills":[],"plugins":[]}'
      if [ "$mode" = tool ]; then
        printf '%s\n' '{"type":"control_request","request":{"subtype":"can_use_tool","tool_name":"Bash"}}'
        continue
      fi
      printf '%s\n' '{"type":"assistant","session_id":"'"$session"'","parent_tool_use_id":null,"message":{"model":"claude-haiku-5-5","content":[{"type":"text","text":"OK"}]}}'
      model=claude-haiku-5-5
      [ "$mode" != bad_receipt ] || model=claude-opus-5-5
      printf '%s\n' '{"type":"result","subtype":"success","session_id":"'"$session"'","is_error":false,"num_turns":1,"modelUsage":{"'"$model"'":{"inputTokens":12,"outputTokens":2}}}'
      continue
      ;;
    *) exit 2 ;;
  esac
  printf '%s\n' '{"type":"control_response","response":{"request_id":"'"$id"'","subtype":"success","response":'"$response"'}}'
done
`
