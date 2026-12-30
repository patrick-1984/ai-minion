//go:build linux && !android

package agent

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

func TestFreshStartScriptParsing(t *testing.T) {
	documented := `/opt/example/bin/wb-session --wait-ready codex && bash -lic 'codex -c model_reasoning_effort=high'; exec bash -l`
	for _, tc := range []struct {
		name, script string
		words        string
		ok           bool
	}{
		{"documented", documented, "codex -c model_reasoning_effort=high", true},
		{"direct", `/opt/example/bin/wb-session --wait-ready codex && codex --no-alt-screen; exec bash -l`, "codex --no-alt-screen", true},
		{"plain nested", `bash -lc 'codex'; exec /bin/bash -l`, "codex", true},
		{"two invocations", `bash -lic 'codex' || codex; exec bash -l`, "", false},
		{"two commands nested", `bash -lic 'true; codex'; exec bash -l`, "", false},
		{"expansion nested", `bash -lic 'codex $OPTS'; exec bash -l`, "", false},
		{"redirection nested", `bash -lic 'codex >/tmp/log'; exec bash -l`, "", false},
		{"no shell at the end", `bash -lic 'codex'`, "", false},
		{"two -c", `bash -c -c 'codex'; exec bash -l`, "", false},
		{"argument after the string", `bash -lic 'codex' name; exec bash -l`, "", false},
		{"nested elsewhere", `bash -lic 'codex'; env sh -c "codex resume x"; exec bash -l`, "", false},
		{"assignment before", `CODEX_HOME=/opt/example/profile codex; exec bash -l`, "", false},
		{"assignment nested", `bash -lic 'CODEX_HOME=/opt/example/profile codex'; exec bash -l`, "", false},
		{"wrapper before", `exec codex; exec bash -l`, "", false},
		{"env split string", `env -S codex; codex; exec bash -l`, "", false},
	} {
		words, shell, ok := freshStartInvocation(tc.script, "codex")
		if ok != tc.ok || ok && (strings.Join(words, " ") != tc.words || shell != "bash") {
			t.Errorf("%s: %q %q %v", tc.name, words, shell, ok)
		}
	}
	// A prompt or another subcommand is not a fresh interactive launch.
	if _, ok := codexRestartOptions([]string{"fix the bug"}); ok {
		t.Error("a prompt was accepted")
	}
	if id, _, ok := parseCodexResume([]string{"codex", "-m", "x", "--no-alt-screen", "resume", codexRestartConversation}); !ok || id != codexRestartConversation {
		t.Errorf("global options before resume: %q %v", id, ok)
	}
	if _, _, ok := parseCodexResume([]string{"codex", "-m", "a", "resume", codexRestartConversation, "-m", "b"}); ok {
		t.Error("options before and after resume were accepted")
	}
	for _, args := range [][]string{nil, {}} {
		if _, _, ok := parseCodexResume(args); ok {
			t.Error("an empty command line was accepted")
		}
		if codexNoPositional(args) {
			t.Error("an empty command line has no positional argument")
		}
	}
	if !codexNoPositional([]string{"/opt/example/codex", "-c", `sandbox_mode="workspace-write"`, "--no-alt-screen"}) ||
		codexNoPositional([]string{"/opt/example/codex", "-m", "x", "fix the bug"}) {
		t.Error("prompt detection on the running command line")
	}
	if startResumesOnly(`env -S codex; codex resume `+codexRestartConversation+`; exec bash -l`, "codex", codexRestartConversation, codexResumeOf) {
		t.Error("env -S passed the resuming shape")
	}
}

// A pane started fresh by the documented script: the start script runs
// Codex once through a nested login shell, without a conversation, and then
// execs a login shell. After the quit, that login shell runs the script's
// own invocation with "resume <id>", so a shell function named like the
// harness applies again. Refusals: a prompt argument, two invocations, a
// nested string with two commands, a quit that does not exit, and a shell
// that is busy after the exit: nothing more is typed.
func TestUsageMaintenanceCodexFreshStartPane(t *testing.T) {
	binary := maintenanceTestBinary(t)
	ex, srv := realExecutor(t)
	workerID, owner, grant, state := maintenanceTestEnrollment(t, ex)
	home := maintenanceFixtureHome(t, "")
	profile, binDir := filepath.Join(home, ".codex"), filepath.Join(home, ".local", "bin")
	const running, available = "0.178.1", "0.179.1"
	root, launcher, triple := writeStandaloneFixture(t, profile, binDir, running, maintenanceFixtureVersion(binary, running))
	fakeCodexStandaloneRelease(t, available, triple, maintenanceFixtureVersion(binary, available))
	for _, f := range []string{".usage-maintenance-fixture", "codex-tui.fixture"} {
		maintenanceTestWrite(t, filepath.Join(home, f), nil, 0o600)
	}
	maintenanceTestWrite(t, filepath.Join(home, "codex-update.fixture"), []byte(available), 0o600)
	// The user's login shell: codex is a function that adds an option.
	maintenanceTestWrite(t, filepath.Join(home, ".bash_profile"), []byte(`if [ -f "$HOME/prompt-function.fixture" ]; then
  codex() { "`+launcher+`" -m gpt-6.2-sol "$@" "summarise the repository"; }
elif [ -f "$HOME/other-model.fixture" ]; then
  codex() { "`+launcher+`" -m gpt-6.2-astra "$@"; }
else
  codex() { "`+launcher+`" -m gpt-6.2-sol "$@"; }
fi
if [ -f "$HOME/busy-login.fixture" ]; then sleep 30; fi
if [ -f "$HOME/asking-login.fixture" ]; then read -r answer; echo "read:<$answer>"; fi
if [ -f "$HOME/key-login.fixture" ]; then read -rsn1 -p "Press any key"; fi
`), 0o600)
	saved := codexRestartQuiet
	codexRestartQuiet = 200 * time.Millisecond
	t.Cleanup(func() { codexRestartQuiet = saved })
	native := ops.UsageID("codex-thread", grant, codexRestartConversation)
	shell := "/bin/bash"
	script := func(body string) string {
		return `test -n "$CLEAN" || exec env -i CLEAN=1 HOME=` + home + ` PATH=` + binDir + `:/usr/bin:/bin TERM=xterm-256color /bin/bash -c "$BASH_EXECUTION_STRING"; ` +
			`cd ` + home + ` && : prepared codex && ` + body + `; exec ` + shell + ` -l`
	}
	start := func(name, body string) monitorSession {
		t.Helper()
		pane := srv.NewSession(name, "/bin/bash", "-c", script(body))
		srv.WaitFor(pane, "Codex fixture ", 5*time.Second)
		time.Sleep(200 * time.Millisecond)
		_, before := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", name)
		if err := state.RecordHarnessEvent(t.Context(), grant, store.HarnessEvent{ProcessPID: before.process.pid, ProcessBirth: before.process.birth,
			Session: name, Pane: before.pane.ID, Harness: "codex", NativeID: native, Kind: "session_start", Created: before.session.Created.Unix(), At: time.Now()}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(300 * time.Millisecond)
		return before
	}
	call := func(name string) ops.UsageMaintenanceResult {
		t.Helper()
		a, _ := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", name)
		a.InstalledDetail = true
		return withoutWait(maintenanceAfterInstall(t, ex, owner, a))
	}
	quits := func() int {
		raw, _ := os.ReadFile(filepath.Join(home, "quit.fixture"))
		return strings.Count(string(raw), "\n")
	}
	starts := func() []string {
		raw, _ := os.ReadFile(filepath.Join(home, "codex-start.fixture"))
		return strings.Split(strings.TrimSpace(string(raw)), "\n")
	}
	manual := ops.UsageMaintenanceResult{Status: "installed", RunningVersion: running, AvailableVersion: available, Detail: ops.UsageMaintenanceRestartManual}

	// Every session runs the old release before the first call installs.
	before := start("codex-fresh", `bash -lic 'codex --no-alt-screen'`)
	start("codex-prompt", `bash -lic 'codex fixprompt'`)
	// A shell function that appends a prompt: the replay would submit it.
	maintenanceTestWrite(t, filepath.Join(home, "prompt-function.fixture"), nil, 0o600)
	start("codex-prompt-function", `bash -lic 'codex'`)
	if err := os.Remove(filepath.Join(home, "prompt-function.fixture")); err != nil {
		t.Fatal(err)
	}
	start("codex-twice", `bash -lic 'codex' || codex`)
	start("codex-two-commands", `bash -lic 'true; codex'`)
	stubborn := start("codex-stubborn", `bash -lic 'codex'`)
	busy := start("codex-busy", `bash -lic 'codex'`)
	asking := start("codex-asking", `bash -lic 'codex'`)
	changed := start("codex-changed", `bash -lic 'codex'`)
	start("codex-key", `bash -lic 'codex'`)
	start("codex-job", `sleep 90 & bash -lic 'codex'`)
	shell = "/bin/sh"
	start("codex-sh-login", `bash -lic 'codex'`)

	for name, reason := range map[string]string{"codex-prompt": "prompt", "codex-prompt-function": "prompt",
		"codex-twice": "start_invocations", "codex-two-commands": "start_not_plain"} {
		if got := call(name); got != withReason(manual, reason) || quits() != 0 {
			t.Fatalf("%s = %+v (quits %d)", name, got, quits())
		}
	}

	// A login shell without a line editor never shows that it is at its
	// prompt: Codex is not asked to leave.
	a, _ := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-sh-login")
	if got := maintenanceAfterInstall(t, ex, owner, a); got.Status != "installed" || got.Reason != "wait_start_shape" || quits() != 0 {
		t.Fatalf("login shell without a line editor = %+v (quits %d)", got, quits())
	}

	// A background job of the start script stays with the login shell, which
	// would then get nothing typed: Codex is not asked to leave.
	a, _ = maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-job")
	if got := maintenanceAfterInstall(t, ex, owner, a); got.Status != "installed" || got.Reason != "wait_activity" || quits() != 0 {
		t.Fatalf("shell with a background job = %+v (quits %d)", got, quits())
	}

	// The documented shape end to end.
	done := make(chan struct{})
	go func() {
		defer close(done)
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			lines := starts()
			if strings.Contains(lines[len(lines)-1], "resume "+codexRestartConversation) {
				host, _ := ex.monitorHost()
				sessions, _ := host.ListUsageSessions(t.Context())
				for _, s := range sessions {
					if s.Name != "codex-fresh" {
						continue
					}
					pane, _ := s.ActivePane()
					pid := usageDetector.Snapshot(usageProcTimeout).ForegroundPID(t.Context(), pane.Ref.PID, "codex")
					if p, reason := readMonitorProcess("codex", pid); reason == "" && pid != before.process.pid {
						_ = state.RecordHarnessEvent(t.Context(), grant, store.HarnessEvent{ProcessPID: pid, ProcessBirth: p.birth, Session: s.Name,
							Pane: pane.Ref.ID, Harness: "codex", NativeID: native, Kind: "session_start", Created: s.Created.Unix(), At: time.Now()})
						return
					}
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
	got := call("codex-fresh")
	<-done
	lines := starts()
	if got.Status != "resumed" || got.RunningVersion != available || got.Binding == "" || quits() != 1 {
		t.Fatalf("fresh restart = %+v (quits %d), starts %q", got, quits(), lines)
	}
	if last := lines[len(lines)-1]; last != "-m gpt-6.2-sol --no-alt-screen resume "+codexRestartConversation+" @"+available {
		t.Fatalf("the typed line did not go through the user's shell function: %q", last)
	}
	_, resumed := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-fresh")
	image, _ := os.Readlink(filepath.Join(procRoot, strconv.Itoa(resumed.process.pid), "exe"))
	if image != filepath.Join(root, "releases", available+"-"+triple, "bin", "codex") || resumed.pane.ID != before.pane.ID || resumed.pane.PID != before.pane.PID {
		t.Fatalf("the resumed process runs %q in pane %s", image, resumed.pane.ID)
	}

	// The same restart with its confirmation lost: the receipt still says
	// "restarting" and the Hub names the process that quit. A later attempt
	// recognises the new process by the rule of the first one, although the
	// user's shell function added an option, and types nothing. A Codex that
	// resumes another conversation is not that restart.
	savedLate := restartLateAfter
	restartLateAfter = 0
	t.Cleanup(func() { restartLateAfter = savedLate })
	a, _ = maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-fresh")
	receipt, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID)
	if err != nil || receipt.Phase != "resumed" {
		t.Fatalf("receipt after the restart = %+v, %v", receipt, err)
	}
	for _, conversation := range []string{codexOtherConversation, codexRestartConversation} {
		lost := receipt
		lost.Phase, lost.NewBinding, lost.Conversation = "restarting", "", ops.UsageID("codex-thread", grant, conversation)
		if ok, err := state.AdvanceUsageMaintenance(t.Context(), grant, a.Monitor.SessionID, receipt, lost); err != nil || !ok {
			t.Fatalf("rewind the receipt: %v", err)
		}
		a.Revision, a.Monitor.Binding, a.AttemptID = lost.Revision, lost.OldBinding, ops.NewUUIDv7()
		want := ops.UsageMaintenanceResult{Status: "uncertain", RunningVersion: running, AvailableVersion: available}
		if conversation == codexRestartConversation {
			want = got
		}
		if late := maintenanceAfterInstall(t, ex, owner, a); late != want || quits() != 1 {
			t.Fatalf("late confirmation of %s = %+v (quits %d)", conversation, late, quits())
		}
		if receipt, err = state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID); err != nil {
			t.Fatal(err)
		}
	}

	// A quit that does not exit: uncertain, nothing typed afterwards.
	count := len(starts())
	maintenanceTestWrite(t, filepath.Join(home, "codex-ignore-quit.fixture"), nil, 0o600)
	if got := call("codex-stubborn"); got.Status != "uncertain" || quits() != 2 || len(starts()) != count {
		t.Fatalf("ignored quit = %+v (quits %d, starts %d -> %d)", got, quits(), count, len(starts()))
	}
	if _, after := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-stubborn"); after.process != stubborn.process {
		t.Fatal("the stubborn Codex was replaced")
	}
	if err := os.Remove(filepath.Join(home, "codex-ignore-quit.fixture")); err != nil {
		t.Fatal(err)
	}

	// The login shell runs a program after the exit: nothing is typed.
	maintenanceTestWrite(t, filepath.Join(home, "busy-login.fixture"), nil, 0o600)
	if got := call("codex-busy"); got.Status != "uncertain" || quits() != 3 || len(starts()) != count {
		t.Fatalf("busy shell = %+v (quits %d, starts %d -> %d)", got, quits(), count, len(starts()))
	}
	_ = busy
	if err := os.Remove(filepath.Join(home, "busy-login.fixture")); err != nil {
		t.Fatal(err)
	}

	// The login shell reads an answer itself, a builtin without a child: that
	// is no prompt, and nothing is typed into it.
	maintenanceTestWrite(t, filepath.Join(home, "asking-login.fixture"), nil, 0o600)
	if got := call("codex-asking"); got.Status != "uncertain" || quits() != 4 || len(starts()) != count {
		t.Fatalf("shell that asks = %+v (quits %d, starts %d -> %d)", got, quits(), count, len(starts()))
	}
	srv.SendKeys(asking.pane.ID, "mine", "Enter")
	srv.WaitFor(asking.pane.ID, "read:<mine>", 5*time.Second)
	if err := os.Remove(filepath.Join(home, "asking-login.fixture")); err != nil {
		t.Fatal(err)
	}

	// The login shell waits for any key: it does not get the first character
	// of the start command, which then runs as a whole.
	maintenanceTestWrite(t, filepath.Join(home, "key-login.fixture"), nil, 0o600)
	call("codex-key")
	if last := starts(); quits() != 5 || len(last) != count+1 || last[count] != "-m gpt-6.2-sol resume "+codexRestartConversation+" @"+available {
		t.Fatalf("shell that waits for a key: quits %d, starts %q", quits(), last)
	}
	count++
	if err := os.Remove(filepath.Join(home, "key-login.fixture")); err != nil {
		t.Fatal(err)
	}

	// The user's shell function gives Codex another model now than the
	// process that was stopped had: that is not the restart of the receipt,
	// neither at once nor for a later attempt.
	maintenanceTestWrite(t, filepath.Join(home, "other-model.fixture"), nil, 0o600)
	a, _ = maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-changed")
	for range 2 {
		a.AttemptID, a.Monitor.ExpiresAt = ops.NewUUIDv7(), time.Now().Add(45*time.Second).UnixMilli()
		if got := maintenanceAfterInstall(t, ex, owner, a); got.Status != "uncertain" || got.Binding != "" || quits() != 6 || len(starts()) != count+1 {
			t.Fatalf("restart with another model = %+v (quits %d, starts %q)", got, quits(), starts())
		}
	}
	if last := starts()[count]; last != "-m gpt-6.2-astra resume "+codexRestartConversation+" @"+available {
		t.Fatalf("the changed function started %q", last)
	}
	if _, after := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-changed"); after.process == changed.process {
		t.Fatal("the old Codex still runs")
	}
}
