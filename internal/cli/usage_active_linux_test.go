//go:build linux && !android

package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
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
