//go:build linux && !android

package agent

import (
	"slices"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

// Every refusal of a Codex restart names the check that refused it with a
// closed code, an option name at most. The real-terminal cases (lineage,
// profile, start command scripts, prompts) are in the restart, respawn and
// fresh-start tests; the rest is decided here from the same inputs.
func TestCodexRestartReasonsNameTheRefusingCheck(t *testing.T) {
	const id = codexRestartConversation
	launcher := "/opt/example/bin/codex"
	same := func() bool { return true }
	other := func() bool { return false }
	produced := map[string]bool{}
	check := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s = %q, want %q", what, got, want)
		}
		if want != "" {
			if !ops.ValidRestartReason(got) {
				t.Errorf("%s: %q is not a valid reason", what, got)
			}
			code, _, _ := strings.Cut(got, ":")
			produced[code] = true
		}
	}
	interactive := func(options []string, launcher string, sameDir bool, profile func() bool, conversation string) string {
		_, ok := codexRestartOptions(options)
		return interactiveRestartReason(options, ok, launcher, sameDir, profile, conversation)
	}
	check("accepted", interactive([]string{"-c", `sandbox_mode="danger-full-access"`}, launcher, true, same, id), "")
	check("prompt", interactive([]string{"fix the bug"}, launcher, true, same, id), "prompt")
	check("after --", interactive([]string{"--", "-m"}, launcher, true, same, id), "prompt")
	check("profile option", interactive([]string{"--profile", "work"}, launcher, true, same, id), "option:--profile")
	check("odd option", interactive([]string{"-Z"}, launcher, true, same, id), "option:--option")
	check("image option", interactive([]string{"-i", "a.png"}, launcher, true, same, id), "option:-i")
	check("unnamed option", interactive([]string{"--x9=1"}, launcher, true, same, id), "option:--option")
	check("single quote", interactive([]string{"-c", `model='quoted'`}, launcher, true, same, id), "value:-c")
	check("shell syntax", interactive([]string{"-m", "a;rm"}, launcher, true, same, id), "value:-m")
	check("quote-only value", interactive([]string{"-m", `""`}, launcher, true, same, id), "value:-m")
	check("attached short option", interactive([]string{"-CSomeDir"}, launcher, true, same, id), "option:--option")
	check("routing", interactive([]string{"--config=model_provider=custom"}, launcher, true, same, id), "value:--config")
	check("launcher", interactive(nil, "codex", true, same, id), "launcher")
	check("launcher space", interactive(nil, "/opt/example dir/codex", true, same, id), "launcher")
	check("directory", interactive(nil, launcher, false, same, id), "directory")
	check("profile", interactive(nil, launcher, true, other, id), "profile")
	check("conversation", interactive(nil, launcher, true, same, ""), "conversation")

	check("options around resume", codexResumeReason([]string{"codex", "-m", "x", "resume", id, "-s", "read-only"}), "options_around")
	check("resume prompt", codexResumeReason([]string{"codex", "resume", id, "more"}), "prompt")
	check("resume picker", codexResumeReason([]string{"codex", "resume"}), "conversation")
	check("resume picker with options", codexResumeReason([]string{"codex", "resume", "-m", "gpt-6.2-sol"}), "conversation")
	check("subcommand", codexOptionsReason([]string{"exec", "x"}), "prompt")
	check("remote", codexOptionsReason([]string{"--remote", "ws://example.invalid"}), "option:--remote")

	argv := []string{"bash", "-c", "codex resume " + id + "; exec bash -l"}
	check("start read", startCommandReason(argv[2], true, argv), "")
	check("start unreadable", startCommandReason("", false, argv), "start_unreadable")
	check("start mismatch", startCommandReason("bash -c 'codex; exec bash -l'", true, argv), "start_mismatch")

	for _, tc := range []struct{ script, id, want string }{
		{"codex resume " + id + " || codex resume " + id + "; exec bash -l", id, "start_invocations"},
		{"codex resume " + id + "; exec bash -l", "ebcf1a65-b9f8-4656-8ca0-646e581ff55b", "start_other"},
		{"codex resume " + id, id, "start_no_shell"},
		{"codex resume $(cat id); exec bash -l", id, "start_not_plain"},
		{"env -S 'codex resume " + id + "'; exec bash -l", id, "start_not_plain"},
	} {
		if startResumesOnly(tc.script, "codex", tc.id, codexResumeOf) {
			t.Fatalf("script %q accepted", tc.script)
		}
		check("resume script "+tc.want, startScriptReason(tc.script, "codex", tc.id, codexResumeOf), tc.want)
	}
	for _, tc := range []struct{ script, want string }{
		{`bash -lic 'codex' || codex; exec bash -l`, "start_invocations"},
		{`bash -lic 'true; codex'; exec bash -l`, "start_not_plain"},
		{`FOO=1 codex; exec bash -l`, "start_not_plain"},
		{`bash -lic 'codex'`, "start_no_shell"},
	} {
		if _, _, ok := freshStartInvocation(tc.script, "codex"); ok {
			t.Fatalf("fresh script %q accepted", tc.script)
		}
		check("fresh script "+tc.want, startScriptReason(tc.script, "codex", "", nil), tc.want)
	}

	// A Worker without terminal support for the restart.
	var m usageMaintenanceRun
	_, _, reason := m.planCodexRestart(t.Context(), monitorSession{}, launcher)
	check("terminal", reason, "terminal")
	// lineage and no_shell are produced by the real-terminal refusal test.
	produced["lineage"], produced["no_shell"] = true, true

	for _, code := range ops.UsageMaintenanceRestartReasons {
		if !produced[code] {
			t.Errorf("no case produces reason %q", code)
		}
	}
	for code := range produced {
		if !slices.Contains(ops.UsageMaintenanceRestartReasons, code) {
			t.Errorf("unlisted reason %q", code)
		}
	}
}

// The reason travels only with an installed update whose restart is left to
// the owner, and only to a Hub that asked for details: an older Hub
// receives neither field.
func TestManualRestartCarriesTheReasonOnlyWhenAsked(t *testing.T) {
	installed := ops.UsageMaintenanceResult{Status: "installed", RunningVersion: "0.178.1", AvailableVersion: "0.179.1"}
	var old usageMaintenanceRun
	if got := old.manualRestart(installed, "value:-c"); got != installed {
		t.Fatalf("older Hub received %+v", got)
	}
	m := usageMaintenanceRun{args: ops.UsageMaintenanceArgs{InstalledDetail: true}}
	got := m.manualRestart(installed, "value:-c")
	if got.Detail != ops.UsageMaintenanceRestartManual || got.Reason != "value:-c" || got.Validate() != nil {
		t.Fatalf("newer Hub received %+v (%v)", got, got.Validate())
	}
	if got := m.manualRestart(installed, "value:sandbox_mode=x"); got.Detail != ops.UsageMaintenanceRestartManual || got.Reason != "" {
		t.Fatalf("an invalid reason was sent: %+v", got)
	}
}

// A double-quoted value is typed inside single quotes, so the shell passes
// the identical argument; the typed line keeps the other words bare.
func TestCodexShellLineQuotesDoubleQuotedWords(t *testing.T) {
	typed, ok := codexRestartOptions([]string{"-c", `sandbox_mode="danger-full-access"`, "-m", "gpt-6.2-sol"})
	if !ok {
		t.Fatal("a double-quoted preference was refused")
	}
	line, _ := term.LiteralLine(append([]string{"/opt/example/bin/codex", "resume", codexRestartConversation}, typed...))
	if want := `/opt/example/bin/codex resume ` + codexRestartConversation + ` -c 'sandbox_mode="danger-full-access"' -m gpt-6.2-sol`; line != want {
		t.Fatalf("line = %q, want %q", line, want)
	}
	words, ok := shellWords(line)
	if !ok || words[4] != `sandbox_mode="danger-full-access"` {
		t.Fatalf("the shell reads %q", words)
	}
	for _, value := range []string{`""`, `"`, "", `model='x'`, `model="a\b"`, `model="$HOME"`, "model=\"`id`\"", "model=\"a\nb\"", "model=\"a\x01\""} {
		if _, ok := codexRestartOptions([]string{"-c", value}); ok {
			t.Errorf("value %q accepted", value)
		}
	}
}

func withReason(r ops.UsageMaintenanceResult, reason string) ops.UsageMaintenanceResult {
	r.Reason = reason
	return r
}
