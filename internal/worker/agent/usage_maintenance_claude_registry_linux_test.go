//go:build linux && !android

package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
)

// Claude Code's registry entry counts only for the very process it names:
// an entry left behind by an earlier process with the same pid, a link, a
// file others can write, another pid or a malformed conversation is refused.
func TestClaudeRegisteredConversation(t *testing.T) {
	const id = "5231dc71-a003-4bc4-9ae9-64efd85d1014"
	home := maintenanceFixtureHome(t, "")
	profile := filepath.Join(home, ".claude")
	pid := os.Getpid()
	birth := agentdetect.ProcessBirth(pid)
	_, started, ok := cutLast(birth, ":")
	if !ok || started == "" {
		t.Fatalf("process birth %q has no start time", birth)
	}
	p := monitorProcess{pid: pid, birth: birth, profile: profile}
	path := filepath.Join(profile, "sessions", fmt.Sprint(pid)+".json")
	entry := func(pid int, start, session string) []byte {
		return fmt.Appendf(nil, `{"pid":%d,"sessionId":%q,"procStart":%s,"version":"2.1.347","status":"idle","cwd":"/synthetic"}`, pid, session, start)
	}
	if _, ok := claudeRegistered(p); ok {
		t.Fatal("a missing entry was read")
	}
	// Claude Code writes the start time as a string or as a number.
	for _, start := range []string{`"` + started + `"`, started} {
		maintenanceTestWrite(t, path, entry(pid, start, id), 0o600)
		got, ok := claudeRegistered(p)
		if !ok || got.SessionID != id || got.Version != "2.1.347" || got.Status != "idle" {
			t.Fatalf("entry with start %s = %+v, %v", start, got, ok)
		}
	}
	for name, body := range map[string][]byte{
		"earlier process":    entry(pid, `"`+started+`0"`, id),
		"another pid":        entry(pid+1, `"`+started+`"`, id),
		"no start time":      fmt.Appendf(nil, `{"pid":%d,"sessionId":%q}`, pid, id),
		"upper-case id":      entry(pid, `"`+started+`"`, strings.ToUpper(id)),
		"shell syntax in id": entry(pid, `"`+started+`"`, id[:30]+"; id #"),
		"not an id":          entry(pid, `"`+started+`"`, "latest"),
		"not JSON":           []byte("5231dc71"),
	} {
		maintenanceTestWrite(t, path, body, 0o600)
		if got, ok := claudeRegistered(p); ok {
			t.Errorf("%s: read as %+v", name, got)
		}
	}
	maintenanceTestWrite(t, path, entry(pid, `"`+started+`"`, id), 0o600)
	if _, ok := claudeRegistered(monitorProcess{pid: pid, birth: birth + "0", profile: profile}); ok {
		t.Error("an entry was read for another process generation")
	}
	if err := os.Chmod(path, 0o666); err != nil {
		t.Fatal(err)
	}
	if _, ok := claudeRegistered(p); ok {
		t.Error("an entry others can write was read")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(home, "elsewhere.json")
	maintenanceTestWrite(t, target, entry(pid, `"`+started+`"`, id), 0o600)
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, ok := claudeRegistered(p); ok {
		t.Error("a linked entry was read")
	}
}

// The start command for another conversation differs from the pane's own
// only in the id, still runs Claude Code exactly once, and is refused when
// it could not be handed to tmux literally.
func TestClaudeStartCommandForHeldConversation(t *testing.T) {
	const named, held = "385ba768-fb74-48f2-8108-62f7db4829bb", "5231dc71-a003-4bc4-9ae9-64efd85d1014"
	// The measured workbench shape: the restore marker at the very start
	// and the resume argument name the conversation, nothing else does.
	script := strings.Replace(measuredStartScript("claude", "claude --model opus --effort medium --resume "+named),
		"3f2b8c1e-5d4a-4c7b-9e2f-0a1b2c3d4e5f", named, 1)
	if !strings.HasPrefix(script, ": wb-restored claude "+named+";") || strings.Count(script, named) != 2 {
		t.Fatalf("fixture script %q", script)
	}
	if got, ok := startResumeID(script, "claude", claudeResumeOf); !ok || got != named {
		t.Fatalf("conversation of the measured start script = %q, %v", got, ok)
	}
	plan := paneRespawn{id: named, argv0: "bash", script: script}
	if words, ok := plan.resuming("claude", named, claudeResumeOf); !ok || words != nil {
		t.Fatalf("the pane's own conversation needs no other command: %q, %v", words, ok)
	}
	words, ok := plan.resuming("claude", held, claudeResumeOf)
	// Byte for byte the same script but for the two ids.
	want := ": wb-restored claude " + held + ";" + strings.Replace(strings.TrimPrefix(script, ": wb-restored claude "+named+";"), "--resume "+named, "--resume "+held, 1)
	if len(want) != len(script) || !ok || len(words) != 1 || strings.Contains(words[0], named) || words[0] != want ||
		!startResumesOnly(words[0], "claude", held, claudeResumeOf) || startResumesOnly(words[0], "claude", named, claudeResumeOf) {
		t.Fatalf("start command for the held conversation = %q, %v", words, ok)
	}
	if got, ok := startResumeID(words[0], "claude", claudeResumeOf); !ok || got != held {
		t.Fatalf("the new start command resumes %q, %v", got, ok)
	}
	bare := paneRespawn{id: named, argv0: "bash", script: "cd /srv/work && claude --resume " + named + "; exec bash -l"}
	if words, ok := bare.resuming("claude", held, claudeResumeOf); !ok || len(words) != 1 || words[0] != "cd /srv/work && claude --resume "+held+"; exec bash -l" {
		t.Fatalf("start command without a marker = %q, %v", words, ok)
	}
	plan.asWords = true
	if words, ok := plan.resuming("claude", held, claudeResumeOf); !ok || !slices.Equal(words, []string{"bash", "-c", want}) {
		t.Fatalf("start words for the held conversation = %q, %v", words, ok)
	}
	for name, tc := range map[string]struct {
		plan paneRespawn
		id   string
	}{
		"id with shell syntax": {plan, held[:30] + ";id"},
		"empty id":             {plan, ""},
		"start names no uuid":  {paneRespawn{id: "latest", argv0: "bash", script: strings.ReplaceAll(script, named, "latest")}, held},
		"single quote":         {paneRespawn{id: named, argv0: "bash", script: "echo 'x'; " + script}, held},
		"several lines":        {paneRespawn{id: named, argv0: "bash", script: "true\n" + script}, held},
		"second invocation":    {paneRespawn{id: named, argv0: "bash", script: script + "; claude --resume " + named}, held},
		"id in a directory": {paneRespawn{id: named, argv0: "bash",
			script: strings.Replace(script, "{ command -v", "{ cd /srv/sessions/"+named+" && command -v", 1)}, held},
		"id in a settings path": {paneRespawn{id: named, argv0: "bash",
			script: strings.Replace(script, "--resume "+named, "--settings /srv/"+named+"/settings.json --resume "+named, 1)}, held},
		"id only in a path": {paneRespawn{id: named, argv0: "bash",
			script: strings.Replace(strings.Replace(script, "--resume "+named, `--resume "`+named[:8]+`"`+named[8:], 1), "{ command -v", "{ cd /srv/"+named+" && command -v", 1)}, held},
		"marker not at the start": {paneRespawn{id: named, argv0: "bash", script: "true; " + script}, held},
		"second marker":           {paneRespawn{id: named, argv0: "bash", script: strings.Replace(script, "exec bash -l", ": "+named+"; exec bash -l", 1)}, held},
		"id twice in the marker":  {paneRespawn{id: named, argv0: "bash", script: strings.Replace(script, "claude "+named+";", named+" "+named+";", 1)}, held},
		"id inside a marker word": {paneRespawn{id: named, argv0: "bash", script: strings.Replace(script, "claude "+named+";", "claude x"+named+";", 1)}, held},
		"unread process":          {paneRespawn{id: named, script: script}, held},
	} {
		if words, ok := tc.plan.resuming("claude", tc.id, claudeResumeOf); ok {
			t.Errorf("%s: accepted as %q", name, words)
		}
	}
	if _, ok := startResumeID(script+"; claude --resume "+named, "claude", claudeResumeOf); ok {
		t.Error("a start script with two invocations names a conversation")
	}
}

// The status row under the editor tells the model and effort of the session
// only in the measured form; the start command then names them directly
// after the resume id, once, and nothing else changes.
func TestClaudeStartCommandKeepsModelAndEffort(t *testing.T) {
	screen := func(status string) ops.Screen {
		return ops.Screen{Lines: []string{"header", "", "──── wb-5 ─", "❯\u00a0", "─────", status, "  ⏵⏵ auto mode on (shift+tab to cycle) · ← 2 agents"}}
	}
	for status, want := range map[string]claudeStartOptions{
		"  Haiku 5.5 medium · wb-5": {model: "haiku", version: "5.5", effort: "medium"},
		"  Opus 5.5 medium · wb-5":  {model: "opus", version: "5.5", effort: "medium"},
		"  Haiku 5.5 medium · nh":   {model: "haiku", version: "5.5", effort: "medium"},
		"  Sonnet 5 xhigh · a b":    {model: "sonnet", version: "5", effort: "xhigh"},
		"  Fable 5.2 max · x":       {model: "fable", version: "5.2", effort: "max"},
	} {
		if got, ok := claudeStatusOptions(screen(status), 3); !ok || got != want {
			t.Errorf("status row %q = %+v, %v", status, got, ok)
		}
	}
	for _, status := range []string{
		"  Opus 5.5 (1M context) medium · wb-5", "  Opus 5.5 [1m] medium · wb-5", "  Nova 5.5 medium · wb-5", "  Opus 5.5 · wb-5",
		"  Opus medium · wb-5", "  Opus 5.5 extreme · wb-5", "  Opus 5.5 medium", "  opus 5.5 medium · wb-5", "", "  Haiku 5.5 medium ·",
	} {
		if got, ok := claudeStatusOptions(screen(status), 3); ok {
			t.Errorf("status row %q read as %+v", status, got)
		}
	}
	// No status row at all: the mode row follows the editor's rule.
	if _, ok := claudeStatusOptions(ops.Screen{Lines: []string{"❯ ", "─────", "  ⏵⏵ auto mode on"}}, 0); ok {
		t.Error("a screen without a status row told a model")
	}

	const named, held = "385ba768-fb74-48f2-8108-62f7db4829bb", "5231dc71-a003-4bc4-9ae9-64efd85d1014"
	script := strings.Replace(measuredStartScript("claude", "claude --resume "+named), "3f2b8c1e-5d4a-4c7b-9e2f-0a1b2c3d4e5f", named, 1)
	plan := paneRespawn{id: named, argv0: "bash", script: script}
	keeps := claudeStartOptions{model: "haiku", effort: "medium"}
	// The conversation unchanged: only the four words are new.
	words, ok := plan.restarting("claude", named, keeps, claudeResumeOf)
	want := strings.Replace(script, "claude --resume "+named, "claude --resume "+named+" --model haiku --effort medium", 1)
	if !ok || len(words) != 1 || words[0] != want || len(want) != len(script)+len(" --model haiku --effort medium") {
		t.Fatalf("start command keeping the model = %q, %v", words, ok)
	}
	// A second update finds them there and adds nothing.
	again := paneRespawn{id: named, argv0: "bash", script: want}
	if words, ok := again.restarting("claude", named, keeps, claudeResumeOf); !ok || words != nil {
		t.Fatalf("a start command that names them already = %q, %v", words, ok)
	}
	// Another conversation and the model together.
	words, ok = plan.restarting("claude", held, keeps, claudeResumeOf)
	if both := strings.ReplaceAll(want, named, held); !ok || len(words) != 1 || words[0] != both {
		t.Fatalf("start command for the held conversation keeping the model = %q, %v", words, ok)
	}
	if launch, ok := parseClaudeMaintenanceArgs(mustInvocation(t, words[0])); !ok || launch.resume != held || launch.model != "haiku" || launch.effort != "medium" {
		t.Fatalf("the new invocation = %+v, %v", launch, ok)
	}
	for name, tc := range map[string]struct {
		script string
		keeps  claudeStartOptions
	}{
		"a quoted model":     {strings.Replace(script, "--resume", "--model \"opus\" --effort medium --resume", 1), keeps},
		"unknown model":      {script, claudeStartOptions{model: "nova;id", effort: "medium"}},
		"unknown effort":     {script, claudeStartOptions{model: "haiku", effort: "extreme"}},
		"model without both": {script, claudeStartOptions{model: "haiku"}},
		"id also in a path":  {strings.Replace(script, "{ command -v", "{ cd /srv/"+named+" && command -v", 1), keeps},
	} {
		if words, ok := (paneRespawn{id: named, argv0: "bash", script: tc.script}).restarting("claude", named, tc.keeps, claudeResumeOf); ok {
			t.Errorf("%s: accepted as %q", name, words)
		}
	}
	// The person chose another model or effort since the start command was
	// written (by a launcher or by an earlier restart): the session's own
	// values take their place, wherever they stood, and nothing else changes.
	for name, old := range map[string]string{
		"another model before":  "--model opus --effort medium --resume " + named,
		"another effort before": "--model haiku --effort high --resume " + named,
		"only the model":        "--model haiku --resume " + named,
		"only the effort":       "--effort=high --resume " + named,
		"another model after":   "--resume " + named + " --model opus --effort medium",
		"with equals signs":     "--effort=max --resume " + named + " --model=claude-opus-5-5",
	} {
		stale := paneRespawn{id: named, argv0: "bash", script: strings.Replace(script, "--resume "+named, old, 1)}
		if words, ok := stale.restarting("claude", named, keeps, claudeResumeOf); !ok || len(words) != 1 || words[0] != want {
			t.Errorf("%s: start command = %q, %v; want %q", name, words, ok, want)
		}
		if words, ok := stale.restarting("claude", held, keeps, claudeResumeOf); !ok || len(words) != 1 || words[0] != strings.ReplaceAll(want, named, held) {
			t.Errorf("%s, another conversation: start command = %q, %v", name, words, ok)
		}
	}
	// A pinned id of the family the session uses stays as it is.
	pinned := strings.Replace(want, "--model haiku", "--model claude-haiku-5-5", 1)
	if words, ok := (paneRespawn{id: named, argv0: "bash", script: pinned}).restarting("claude", named, keeps, claudeResumeOf); !ok || words != nil {
		t.Errorf("a pinned model of the same family = %q, %v", words, ok)
	}
	// The resume id written with "=": the words still follow it.
	equals := paneRespawn{id: named, argv0: "bash", script: "claude --resume=" + named + "; exec bash -l"}
	if words, ok := equals.restarting("claude", named, keeps, claudeResumeOf); !ok || len(words) != 1 ||
		words[0] != "claude --resume="+named+" --model haiku --effort medium; exec bash -l" {
		t.Fatalf("start command with --resume=<id> = %q, %v", words, ok)
	}
}

func mustInvocation(t *testing.T, script string) []string {
	t.Helper()
	words, ok := startInvocation(script, "claude")
	if !ok {
		t.Fatalf("no single invocation in %q", script)
	}
	return words
}
