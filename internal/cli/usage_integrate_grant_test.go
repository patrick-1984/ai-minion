package cli

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
)

// A profile integrated by a release whose grant token did not yet include
// the owner id: its status line and hooks are dropped by the export until
// the installer rewrites the manifest with the current token. A manifest of
// another enrollment stays a conflict, and that conflict is logged once.
func TestUsageIntegrateClaudeRefreshesOlderGrantToken(t *testing.T) {
	st, en := claudeFixtureEnrollment(t, true)
	ctx := context.Background()
	profile := t.TempDir()
	desired := claudeUsageIntegration{Version: 1, Binary: "/opt/minion/bin/minion", StateDir: st.Dir(), Shell: "/bin/sh"}
	if changed, err := installClaudeUsage(ctx, profile, desired, nil); err != nil || !changed {
		t.Fatalf("first install = %v, %v", changed, err)
	}
	manifest := filepath.Join(profile, claudeUsageManifest)
	read := func() claudeUsageIntegration {
		t.Helper()
		m, err := readClaudeUsageManifest(manifest)
		if err != nil || m == nil {
			t.Fatalf("manifest: %v", err)
		}
		return *m
	}
	write := func(m claudeUsageIntegration) {
		t.Helper()
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if err := identity.WritePrivate(manifest, append(raw, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	samples := func() (sessions, events int) {
		t.Helper()
		if err := st.DB().QueryRow("SELECT count(*) FROM usage_native").Scan(&sessions); err != nil {
			t.Fatal(err)
		}
		if err := st.DB().QueryRow("SELECT count(*) FROM usage_native_events").Scan(&events); err != nil {
			t.Fatal(err)
		}
		return sessions, events
	}
	status := []byte(`{"session_id":"test-session","version":"2.1.347","model":{"id":"synthetic-model"},"workspace":{"current_dir":"/synthetic/folder"}}`)
	prompt := []byte(`{"session_id":"test-session","hook_event_name":"UserPromptSubmit","prompt_id":"test-prompt-id"}`)
	export := func() {
		t.Helper()
		m := read()
		recordClaudeUsage(ctx, m, "status-line", "fixture", claudeAccessSubscription, status, time.Now())
		recordClaudeUsage(ctx, m, "UserPromptSubmit", "fixture", claudeAccessSubscription, prompt, time.Now())
	}

	current := read()
	// The token of v0.20.3 to v0.35.7, written out here independently.
	older := claudeUsageGrant(strings.ToUpper(hex.EncodeToString(en.HubPub)) + ":" + en.WorkerID + ":" + en.Owner)
	if older == current.Grant {
		t.Fatal("the fixture does not distinguish the older token")
	}
	stale := current
	stale.Grant = older
	write(stale)
	export()
	if sessions, events := samples(); sessions != 0 || events != 0 {
		t.Fatalf("an older token recorded %d sessions and %d events before the refresh", sessions, events)
	}

	settings := readClaudeFixture(t, profile, "settings.json")
	if changed, err := installClaudeUsage(ctx, profile, desired, nil); err != nil || !changed {
		t.Fatalf("refresh of the older token = %v, %v", changed, err)
	}
	if got := read(); got != current {
		t.Fatalf("refreshed manifest = %+v, want %+v", got, current)
	}
	if after := readClaudeFixture(t, profile, "settings.json"); string(after) != string(settings) {
		t.Fatal("the refresh rewrote the profile settings")
	}
	if changed, err := installClaudeUsage(ctx, profile, desired, nil); err != nil || changed {
		t.Fatalf("second pass after the refresh = %v, %v", changed, err)
	}
	export()
	if sessions, events := samples(); sessions != 1 || events != 1 {
		t.Fatalf("after the refresh the export recorded %d sessions and %d events", sessions, events)
	}

	// Ownership is still the binary, the state directory and the enrollment.
	for name, change := range map[string]func(*claudeUsageIntegration){
		"another enrollment":          func(m *claudeUsageIntegration) { m.Grant = claudeUsageGrant("another enrollment") },
		"older token, another binary": func(m *claudeUsageIntegration) { m.Grant, m.Binary = older, "/opt/other/minion" },
		"older token, another state":  func(m *claudeUsageIntegration) { m.Grant, m.StateDir = older, t.TempDir() },
	} {
		foreign := current
		change(&foreign)
		write(foreign)
		if changed, err := installClaudeUsage(ctx, profile, desired, nil); err == nil || changed || !strings.Contains(err.Error(), "different Minion setup") {
			t.Fatalf("%s: install = %v, %v", name, changed, err)
		}
		if got := read(); got != foreign {
			t.Fatalf("%s: the manifest was rewritten", name)
		}
	}

	var notices []string
	previous := claudeInstallNotice
	t.Cleanup(func() { claudeInstallNotice = previous })
	claudeInstallNotice = func(msg string, args ...any) {
		notices = append(notices, strings.TrimSpace(msg+" "+fmt.Sprintln(args...)))
	}
	// The log line carries a reason code: no profile path, no error text.
	foreign := current
	foreign.Grant = claudeUsageGrant("another enrollment")
	write(foreign)
	_, conflict := installClaudeUsage(ctx, profile, desired, nil)
	if conflict == nil || claudeExporterConflictCode(conflict) != "other_minion_setup" {
		t.Fatalf("conflict code of %v = %q", conflict, claudeExporterConflictCode(conflict))
	}
	noteClaudeExporterConflict(profile, claudeExporterConflictCode(conflict))
	noteClaudeExporterConflict(profile, claudeExporterConflictCode(conflict))
	if len(notices) != 1 || !strings.HasSuffix(notices[0], "reason other_minion_setup") || strings.Contains(notices[0], profile) ||
		strings.Contains(notices[0], filepath.Base(profile)) || strings.Contains(notices[0], conflict.Error()) {
		t.Fatalf("conflict notices = %q", notices)
	}
	secret := fmt.Errorf("read Claude Code settings: open %s/settings.json: synthetic-private-text", profile)
	if code := claudeExporterConflictCode(secret); code != "settings_unreadable" {
		t.Fatalf("code = %q", code)
	}
	noteClaudeExporterConflict(profile, claudeExporterConflictCode(secret))
	if len(notices) != 2 || strings.Contains(notices[1], "synthetic-private-text") || strings.Contains(notices[1], profile) {
		t.Fatalf("a changed conflict was not reported by code only: %q", notices)
	}
	if code := claudeExporterConflictCode(fmt.Errorf("unforeseen %s", profile)); code != "other" {
		t.Fatalf("an unknown error has code %q", code)
	}
}
