//go:build linux && !android

package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

// The start scripts measured on restored workbench panes (neutral paths and
// ids), as the pane process runs them and as tmux shows the start command.
func measuredStartScript(harness, invocation string) string {
	return `: wb-restored ` + harness + ` 3f2b8c1e-5d4a-4c7b-9e2f-0a1b2c3d4e5f; /opt/example/bin/wb-session --wait-ready ` + harness +
		` && ( . /opt/example/bin/wb-tool-env ` + harness + ` && { command -v ` + harness +
		` >/dev/null && env -u EXAMPLE_API_KEY tmux set-option -p -t "$TMUX_PANE" @wb-ran 1 2>/dev/null; ` + invocation + `; } ); exec bash -l`
}

func tmuxQuoted(script string) string {
	return `"` + strings.NewReplacer(`"`, `\"`, `$`, `\$`).Replace(script) + `"`
}

func TestMeasuredWorkbenchStartScripts(t *testing.T) {
	const id = "3f2b8c1e-5d4a-4c7b-9e2f-0a1b2c3d4e5f"
	for _, tc := range []struct {
		harness, invocation string
		resumeOf            func([]string) (string, bool)
	}{
		{"codex", "codex resume " + id, codexResumeOf},
		{"claude", "claude --resume " + id, claudeResumeOf},
	} {
		script := measuredStartScript(tc.harness, tc.invocation)
		argv := []string{"bash", "-c", script}
		if !sameStartCommand(tmuxQuoted(script), argv) {
			t.Errorf("%s: the tmux-quoted start command does not match the pane process", tc.harness)
		}
		if !startResumesOnly(script, tc.harness, id, tc.resumeOf) {
			t.Errorf("%s: the measured start script was refused", tc.harness)
		}
		// command -v only looks the name up; env -u takes a value.
		if startResumesOnly(strings.Replace(script, "tmux set-option", tc.harness, 1), tc.harness, id, tc.resumeOf) {
			t.Errorf("%s: an invocation behind env -u was not counted", tc.harness)
		}
		if startResumesOnly(strings.Replace(script, "command -v "+tc.harness+" >/dev/null", "command "+tc.harness, 1), tc.harness, id, tc.resumeOf) {
			t.Errorf("%s: an invocation behind command was not counted", tc.harness)
		}
		if startResumesOnly(strings.Replace(script, "command -v "+tc.harness+" >/dev/null", "env -S "+tc.harness, 1), tc.harness, id, tc.resumeOf) {
			t.Errorf("%s: a script using env -S was accepted", tc.harness)
		}
		if sameStartCommand(tmuxQuoted(script+" "), argv) {
			t.Errorf("%s: another start command matched", tc.harness)
		}
	}
}

// A packaged settings file may skip the bypass-mode confirmation; it changes
// nothing a restart reruns. Elsewhere, or as another value, it is refused.
func TestClaudePackagedSettingsSkipPrompt(t *testing.T) {
	for _, tc := range []struct {
		raw      string
		packaged bool
		ok       bool
	}{
		{`{"skipDangerousModePermissionPrompt":true,"hooks":{}}`, true, true},
		{`{"skipDangerousModePermissionPrompt":false,"hooks":{}}`, true, true},
		{`{"skipDangerousModePermissionPrompt":"yes","hooks":{}}`, true, false},
		{`{"skipDangerousModePermissionPrompt":true,"skipDangerousModePermissionPrompt":true,"hooks":{}}`, true, false},
		{`{"skipDangerousModePermissionPrompt":true,"ultracode":true}`, false, false},
		{`{"skipDangerousModePermissionPrompt":true,"permissions":{}}`, true, false},
	} {
		if got := claudeStartupSettingsAllowed([]byte(tc.raw), tc.packaged); got != tc.ok {
			t.Errorf("%s packaged=%v: allowed %v", tc.raw, tc.packaged, got)
		}
	}
}

// A Codex daemon pid file of an earlier boot or of a process that no longer
// runs does not hold the installation back; a live one or one that cannot
// be read does.
func TestStaleCodexDaemonPIDFile(t *testing.T) {
	dir := privateMonitorFixtureDir(t)
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		t.Skip("no boot id")
	}
	current := strings.TrimSpace(string(boot))
	for _, tc := range []struct {
		name, body string
		stale      bool
	}{
		{"earlier boot", `{"pid":` + fmt.Sprint(os.Getpid()) + `,"processIdentity":{"bootId":"00000000-0000-4000-8000-000000000000"}}`, true},
		{"gone", `{"pid":2147483000,"processIdentity":{"bootId":"` + current + `"}}`, true},
		{"running", `{"pid":` + fmt.Sprint(os.Getpid()) + `,"processIdentity":{"bootId":"` + current + `"}}`, false},
		{"unreadable", `not json`, false},
	} {
		path := filepath.Join(dir, tc.name+".pid")
		maintenanceTestWrite(t, path, []byte(tc.body), 0o600)
		if got := staleCodexDaemonPID(path); got != tc.stale {
			t.Errorf("%s: stale = %v", tc.name, got)
		}
	}
	profile := filepath.Join(dir, "profile")
	maintenanceTestWrite(t, filepath.Join(profile, "app-server-daemon", "daemon-updater.pid"),
		[]byte(`{"pid":2147483000,"processIdentity":{"bootId":"00000000-0000-4000-8000-000000000000"}}`), 0o600)
	if !standaloneDaemonInactive(profile) {
		t.Fatal("a stale daemon pid file held the installation back")
	}
	maintenanceTestWrite(t, filepath.Join(profile, "app-server-daemon", "app-server-updater.pid"),
		[]byte(`{"pid":`+fmt.Sprint(os.Getpid())+`,"processIdentity":{"bootId":"`+current+`"}}`), 0o600)
	if standaloneDaemonInactive(profile) {
		t.Fatal("a running daemon was ignored")
	}
}

// The editors measured on real panes: Claude Code 2.1.35x shows the hardware
// caret after its no-break-space prompt, writes the session name into the
// upper rule and puts its restart offer above the editor; Codex shows
// earlier user messages with the same prompt glyph.
func TestMeasuredEditorScreens(t *testing.T) {
	rule := strings.Repeat("─", 62)
	labelled := strings.Repeat("─", 52) + " project ─"
	claude := ops.Screen{Height: 8, Cursor: &ops.Cursor{Row: 4, Col: 2}, Lines: []string{
		"earlier output", "", "                    ✔ Update installed · /restart to apply", labelled, "❯\u00a0", rule,
		"  Opus 5.5 medium · project", "  ⏵⏵ auto mode on (shift+tab to cycle) · ← 2 agents"}}
	composer, _, reason := claudeMonitorComposer(claude, "")
	if reason != "" {
		t.Fatalf("the measured Claude editor was refused: %s", reason)
	}
	if row, offer := claudeRestartOffer(claude, composer.cursor.Row); row != 2 || offer == "" {
		t.Fatalf("the offer above the editor was not found: %d %q", row, offer)
	}
	if mode := claudePermissionMode(claude, composer.cursor.Row); mode != "auto" {
		t.Fatalf("mode = %q", mode)
	}
	draft := claude
	draft.Lines = append([]string(nil), claude.Lines...)
	draft.Lines[4] = "❯\u00a0draft"
	if _, _, reason := claudeMonitorComposer(draft, ""); reason == "" {
		t.Fatal("a draft was accepted")
	}
	// Claude Code's own suggestion for the next prompt, measured on idle
	// panes: dimmed text behind the prompt with the hardware caret before it.
	// The editor is empty; the row is kept as shown for the guard at tmux.
	suggested := draft
	suggested.Lines = append([]string(nil), claude.Lines...)
	suggested.Lines[4] = "❯\u00a0check whether the release is live"
	suggested.Spans = []ops.StyleSpan{{Line: 4, Start: 2, End: 35, Dim: true}}
	if c, scrubbed, reason := claudeMonitorComposer(suggested, ""); reason != "" || c.row != term.MonitorSuggestedRow || c.digest != composer.digest || scrubbed.Lines[4] != "❯" {
		t.Fatalf("a suggestion in the empty editor = %q, %+v", reason, c)
	}
	for name, change := range map[string]func(*ops.Screen){
		"typed text":  func(s *ops.Screen) { s.Spans = nil },
		"typed start": func(s *ops.Screen) { s.Spans[0].Start = 7 },
		"typed end":   func(s *ops.Screen) { s.Spans[0].End = 30 },
		"typed middle": func(s *ops.Screen) {
			s.Spans = []ops.StyleSpan{{Line: 4, Start: 2, End: 10, Dim: true}, {Line: 4, Start: 11, End: 35, Dim: true}}
		},
		"caret in the text":     func(s *ops.Screen) { s.Cursor = &ops.Cursor{Row: 4, Col: 9} },
		"dimmed elsewhere":      func(s *ops.Screen) { s.Spans[0].Line = 0 },
		"not dimmed but styled": func(s *ops.Screen) { s.Spans[0].Dim, s.Spans[0].Bold = false, true },
		"two rows":              func(s *ops.Screen) { s.Lines[5] = "  and a second row" },
	} {
		bad := suggested
		bad.Lines, bad.Spans = append([]string(nil), suggested.Lines...), append([]ops.StyleSpan(nil), suggested.Spans...)
		change(&bad)
		if _, _, reason := claudeMonitorComposer(bad, ""); reason == "" {
			t.Errorf("%s was taken for an empty editor", name)
		}
	}
	mismatched := claude
	mismatched.Lines = append([]string(nil), claude.Lines...)
	mismatched.Lines[3] = strings.Repeat("─", 40) + " project ─"
	if _, _, reason := claudeMonitorComposer(mismatched, ""); reason == "" {
		t.Fatal("rules of different width were accepted")
	}
	codex := ops.Screen{Height: 7, Cursor: &ops.Cursor{Row: 3, Col: 2}, Lines: []string{
		"› an earlier message", "answer", "", "› Ask Codex to do anything", rule, "  model · ~/project", "  Earlier messages available. ? shortcuts"},
		Spans: []ops.StyleSpan{{Line: 3, Start: 2, End: 26, Dim: true}}}
	if _, ok := codexMonitorComposer(codex); !ok {
		t.Fatal("earlier user messages refused the Codex editor")
	}
	codex.Lines[0] = "› Ask Codex to do anything"
	if _, ok := codexMonitorComposer(codex); ok {
		t.Fatal("a row identical to the editor row was accepted")
	}
}

// A screen measured on a managed workbench session that nobody uses: fresh
// header after /clear, the empty editor between its rules, the status row,
// and a mode row that ends in the agents hint. No restart offer. Every
// helper of the exit path reads it; none takes the hint for work.
func TestMeasuredIdleClaudeScreenWithAgentHint(t *testing.T) {
	rule := strings.Repeat("─", 62)
	for name, upper := range map[string]string{"plain rule": rule, "labelled rule": strings.Repeat("─", 55) + " wb-5 ─"} {
		for _, prompt := range []string{"❯\u00a0", "❯ "} {
			for _, hint := range []string{" · ← 1 agent", " · ← 2 agents", " · ← for agents", ""} {
				screen := ops.Screen{Height: 9, Cursor: &ops.Cursor{Row: 5, Col: 2}, Lines: []string{
					" ▐▛███▜▌   Claude Code v2.1.339", "▝▜█████▛▘  Haiku 5.5 · Claude Max", "  ▘▘ ▝▝    ~/code/example", "",
					upper, prompt, rule, "  Haiku 5.5 medium · wb-5", "  ⏵⏵ auto mode on (shift+tab to cycle)" + hint}}
				what := name + ", prompt " + prompt + ", hint " + hint
				composer, clean, reason := claudeMonitorComposer(screen, "")
				if prompt == "❯ " {
					// Releases with the status and mode rows draw the prompt
					// with a no-break space (measured on four live editors).
					// An ordinary space belongs to the older layout with
					// "? for shortcuts" under the rule and is not this editor.
					if reason == "" {
						t.Fatalf("%s: an editor of mixed layouts was accepted", what)
					}
					continue
				}
				if reason != "" {
					t.Fatalf("%s: the editor was refused: %s", what, reason)
				}
				if row, offer := claudeRestartOffer(screen, composer.cursor.Row); row != 0 || offer != "" {
					t.Fatalf("%s: an offer was read: %d %q", what, row, offer)
				}
				if mode := claudePermissionMode(screen, composer.cursor.Row); mode != "auto" {
					t.Fatalf("%s: mode = %q", what, mode)
				}
				if keeps, ok := claudeStatusOptions(screen, composer.cursor.Row); !ok || keeps != (claudeStartOptions{model: "haiku", version: "5.5", effort: "medium"}) {
					t.Fatalf("%s: status row = %+v, %v", what, keeps, ok)
				}
				class := agentdetect.Classify(t.Context(), agentdetect.Input{Command: "claude", Screen: clean})
				if class.Kind != ops.PaneKindAgentPrefix+"claude" || class.State != ops.PaneStateStable || class.Background {
					t.Fatalf("%s: classified as %+v", what, class)
				}
			}
		}
	}
}
