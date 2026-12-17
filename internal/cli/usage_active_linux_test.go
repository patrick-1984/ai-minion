//go:build linux && !android

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
)

func TestActiveProfileInstallWithoutWorkerProfiles(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		name := "default_on"
		if accepted {
			name = "accepted"
		}
		t.Run(name, func(t *testing.T) {
			home, state, res := autoInstallFixture(t, accepted, nil)
			bin := t.TempDir()
			t.Setenv("PATH", bin)
			if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\necho 'codex-cli 0.171.0'\n"), 0700); err != nil {
				t.Fatal(err)
			}
			lookup := func(string) (string, bool) { return "", false }
			var claude []agent.ClaudeUsageProfile
			var codex []string
			for _, path := range []string{"a/.claude", "b/.claude", "c/.codex", "d/.codex"} {
				dir := filepath.Join(home, path)
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if filepath.Base(dir) == ".claude" {
					claude = append(claude, agent.ClaudeUsageProfile{Dir: dir, Home: filepath.Dir(dir)})
					mustWrite(t, filepath.Join(dir, "settings.json"), []byte(`{"statusLine":{"type":"command","command":"keep-me"}}`))
				} else {
					codex = append(codex, dir)
					mustWrite(t, filepath.Join(dir, "hooks.json"), []byte(`{"keep":true}`))
				}
			}
			called := false
			discover := func(context.Context) ([]agent.ClaudeUsageProfile, []string) { called = true; return claude, codex }
			c, x := exporterProfiles(t.Context(), state, discover)
			if called != accepted || len(c) != len(x) || accepted && len(c) != 2 {
				t.Fatal("unexpected profile discovery")
			}
			// Exercise the inner permission checks too, including a duplicate path.
			run := func() {
				autoInstallClaudeExporter(t.Context(), res, state, lookup, append(claude, claude[0])...)
				autoInstallCodexExporter(t.Context(), res, state, lookup, codex...)
			}
			run()
			read := func(path string) []byte {
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			before := map[string][]byte{}
			for _, profile := range claude {
				dir := profile.Dir
				path := filepath.Join(dir, "settings.json")
				before[path] = read(path)
				if bytes.Contains(before[path], []byte(claudeUsageMarker)) != accepted {
					t.Fatal("wrong Claude install state")
				}
				if accepted {
					m, err := readClaudeUsageManifest(filepath.Join(dir, claudeUsageManifest))
					if err != nil || m == nil || m.PreviousLine != "keep-me" {
						t.Fatal("lost prior status line")
					}
				} else if string(before[path]) != `{"statusLine":{"type":"command","command":"keep-me"}}` {
					t.Fatal("default_on changed settings")
				}
			}
			for _, dir := range codex {
				path := filepath.Join(dir, "hooks.json")
				before[path] = read(path)
				if bytes.Contains(before[path], []byte(codexExportCommand)) != accepted || !bytes.Contains(before[path], []byte(`"keep"`)) {
					t.Fatal("wrong Codex install state")
				}
				if !accepted && string(before[path]) != `{"keep":true}` {
					t.Fatal("default_on changed hooks")
				}
			}
			run()
			for path, raw := range before {
				if !bytes.Equal(raw, read(path)) {
					t.Fatal("repeat changed profile")
				}
			}
			for _, dir := range []string{".claude", ".codex"} {
				if _, err := os.Stat(filepath.Join(home, dir)); !os.IsNotExist(err) {
					t.Fatal("created a default profile")
				}
			}
		})
	}
}

func TestActiveClaudeCallbackKeepsProfileModesSeparate(t *testing.T) {
	st, en := claudeFixtureEnrollment(t, true)
	grant, err := st.UsageGrantID(t.Context(), en.WorkerID)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	profile := filepath.Join(home, ".claude")
	if err := os.Mkdir(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	account := ops.UsageID("subscription", "profile-mode")
	now := time.Now()
	started := now.Add(-time.Minute).UnixMilli()
	report := ops.UsageReport{ObservedAt: now.Add(time.Minute).UnixMilli()}
	for _, tc := range []struct {
		name, mode string
		override   string
		auto, want bool
	}{
		{name: "home-selected", mode: claudeProfileHome, auto: true, want: true},
		{name: "wrong-override", mode: claudeProfileHome, override: profile, auto: true},
		{name: "override-selected", mode: claudeProfileOverride, override: profile, auto: true, want: true},
		{name: "wrong-home", mode: claudeProfileOverride, auto: true},
		{name: "old-auto-manifest", auto: true, want: true},
		{name: "operator-binding", want: true},
	} {
		m := claudeUsageIntegration{StateDir: st.Dir(), Grant: claudeUsageGrant(grant), Account: account, Auto: tc.auto, AutoProfileMode: tc.mode}
		lookup := func(name string) (string, bool) {
			env := map[string]string{"HOME": home, "CLAUDE_CONFIG_DIR": tc.override}
			value, ok := env[name]
			return value, ok
		}
		raw := []byte(`{"session_id":"` + tc.name + `","rate_limits":{"seven_day":{"used_percentage":5,"resets_at":1800000000}}}`)
		recordBoundClaudeUsage(t.Context(), m, "status-line", tc.name, "", 0, 0, "", claudeAccessSubscription, raw, now, lookup, profile)
		report.Sessions = append(report.Sessions, ops.UsageSession{ID: ops.UsageID("host-session", tc.name), Name: tc.name, StartedAt: &started})
		if err := st.NativeUsage(t.Context(), &report, 0); err != nil {
			t.Fatal(err)
		}
		last := report.Sessions[len(report.Sessions)-1]
		if (last.AccountID == account) != tc.want {
			t.Errorf("%s attributed to %q, want account: %t", tc.name, last.AccountID, tc.want)
		}
	}
}

func TestAutoClaudeExporterKeepsMeasuredWindowsOnlyInCurrentScope(t *testing.T) {
	st, en := claudeFixtureEnrollment(t, true)
	grant, err := st.UsageGrantID(t.Context(), en.WorkerID)
	if err != nil {
		t.Fatal(err)
	}
	home, profile := t.TempDir(), t.TempDir()
	credentials := filepath.Join(profile, ".credentials.json")
	if err := os.WriteFile(credentials, []byte(`{"fixture":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(t.TempDir(), "claude")
	if err := os.Symlink("/bin/sh", program); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	process := exec.CommandContext(ctx, program, "-c", "printf ready; read -r ignored")
	process.Dir = home
	process.Env = []string{"HOME=" + home, "CLAUDE_CONFIG_DIR=" + profile, "PATH=/usr/bin:/bin"}
	stdin, err := process.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := process.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = process.Wait()
	})
	var ready [5]byte
	if _, err := io.ReadFull(stdout, ready[:]); err != nil || string(ready[:]) != "ready" {
		t.Fatalf("synthetic process did not start: %v", err)
	}

	pid := process.Process.Pid
	birth := agentdetect.ProcessBirth(pid)
	created := time.Now().Add(-time.Minute).Unix()
	const pane = "%8"
	scope := agent.ClaudeQuotaScope(pid, birth, profile, pane, created)
	if scope == "" {
		t.Fatal("could not attest synthetic pane and credentials")
	}
	if err := os.WriteFile(filepath.Join(profile, ".claude.json"), []byte(`{"fixture":"updated settings"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if agent.ClaudeQuotaScope(pid, birth, profile, pane, created) != scope {
		t.Fatal("changing regular profile metadata invalidated the credential scope")
	}
	account := ops.UsageID("subscription", "Anthropic", "synthetic-claude", "")
	manifest := claudeUsageIntegration{StateDir: st.Dir(), Grant: claudeUsageGrant(grant), Account: account,
		Auto: true, AutoProfileMode: claudeProfileOverride, Plan: "max"}
	lookup := func(name string) (string, bool) { return profile, name == "CLAUDE_CONFIG_DIR" }

	observed := time.Now().Add(-time.Second)
	fiveHourReset := time.Now().Add(time.Hour).Unix()
	first := []byte(fmt.Sprintf(`{"session_id":"fixture-native","cost":{"total_api_duration_ms":50},"rate_limits":{"five_hour":{"used_percentage":37,"resets_at":%d},"seven_day":{"used_percentage":44,"resets_at":%d}}}`,
		fiveHourReset, fiveHourReset+86400))
	absent := []byte(`{"session_id":"fixture-native","cost":{"total_api_duration_ms":50}}`)
	recordBoundClaudeUsage(ctx, manifest, "status-line", "fixture", pane, created, pid, birth,
		claudeAccessSubscription, first, observed, lookup, profile)

	sessionID := ops.UsageID("host", "fixture")
	read := func(accountID, verifiedScope string, at time.Time) ops.UsageReport {
		t.Helper()
		start := created * 1000
		report := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: at.UnixMilli(),
			Sessions: []ops.UsageSession{{ID: sessionID, Name: "fixture", Harness: "claude",
				Provider: "Anthropic", AccountID: accountID, AuthMode: "subscription",
				Source: "session-host", StartedAt: &start}}}
		if err := st.NativeUsageWithClaudeScopes(ctx, &report, 0, map[string]string{sessionID: verifiedScope}); err != nil {
			t.Fatal(err)
		}
		return report
	}
	if got := read(account, scope, time.Now()); len(got.Accounts) != 1 || len(got.Accounts[0].Windows) != 2 {
		t.Fatal("first measurement was lost with the current scope")
	}
	if got := read(account, "", time.Now()); len(got.Accounts) != 0 {
		t.Fatal("a prior scoped measurement became available without its live proof")
	}
	recordBoundClaudeUsage(ctx, manifest, "status-line", "fixture", pane, created, pid, birth,
		claudeAccessSubscription, absent, observed.Add(time.Millisecond), lookup, profile)
	current := read(account, scope, time.Now())
	if len(current.Accounts) != 1 || len(current.Accounts[0].Windows) != 2 ||
		current.Accounts[0].ObservedAt != observed.UnixMilli() || current.Accounts[0].ID != account {
		t.Fatal("empty redraw erased measured windows or changed their observation time")
	}
	raw, err := json.Marshal(current)
	if err != nil || strings.Contains(string(raw), scope) || strings.Contains(string(raw), profile) {
		t.Fatal("local quota scope entered the wire report")
	}

	if err := os.WriteFile(credentials, []byte(`{"fixture":2,"replace":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	replacement := agent.ClaudeQuotaScope(pid, birth, profile, pane, created)
	if replacement == "" || replacement == scope {
		t.Fatal("credential replacement did not change the retained reading scope")
	}
	for _, tc := range []struct {
		name, account, scope string
		at                   time.Time
	}{
		{"legacy unbound", account, "", time.Now()},
		{"different account", ops.UsageID("subscription", "new"), scope, time.Now()},
		{"changed credentials", account, replacement, time.Now()},
		{"changed session generation", account,
			agent.ClaudeQuotaScope(pid, birth, profile, pane, created+1), time.Now()},
		{"expired windows", account, scope, time.Unix(fiveHourReset+86401, 0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := read(tc.account, tc.scope, tc.at); len(got.Accounts) != 0 {
				t.Fatal("stale quota crossed an identity or time boundary")
			}
		})
	}

	legacy := manifest
	legacy.Auto, legacy.AutoProfileMode = false, ""
	partialAt := observed.Add(2 * time.Millisecond)
	partial := []byte(fmt.Sprintf(`{"session_id":"fixture-native","cost":{"total_api_duration_ms":50},"rate_limits":{"seven_day":{"used_percentage":55,"resets_at":%d}}}`, fiveHourReset+86400))
	recordBoundClaudeUsage(ctx, legacy, "status-line", "fixture", pane, created, pid, birth,
		claudeAccessSubscription, partial, partialAt, lookup, profile)
	if got := read(account, "", time.Now()); len(got.Accounts) != 1 || len(got.Accounts[0].Windows) != 1 ||
		got.Accounts[0].ObservedAt != partialAt.UnixMilli() {
		t.Fatal("legacy reading inherited a window or timestamp from a different scope")
	}
}
