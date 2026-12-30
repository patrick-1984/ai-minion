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

const codexOtherConversation = "ebcf1a65-b9f8-4656-8ca0-646e581ff55b"

func TestCodexResumeAndStartCommandParsing(t *testing.T) {
	id := codexRestartConversation
	for _, tc := range []struct {
		args   []string
		id     string
		parsed bool
	}{
		{[]string{"codex", "resume", id}, id, true},
		{[]string{"codex", "resume", "-c", "sandbox_mode=danger-full-access", id}, id, true},
		{[]string{"codex", "resume", id, "-m", "gpt-6.2-sol"}, id, true},
		{[]string{"codex", "resume", "--config=a=b", id, "--no-alt-screen"}, id, true},
		{[]string{"codex", "resume", id, id}, "", false},
		{[]string{"codex", "resume", "-c", id}, "", false}, // the id is the option's value
		{[]string{"codex", "resume", "--", id}, "", false},
		{[]string{"codex", "resume", "notes"}, "", false},
		{[]string{"codex", "-m", "x"}, "", true},
	} {
		got, _, ok := parseCodexResume(tc.args)
		if got != tc.id || ok != tc.parsed {
			t.Errorf("parse %q = %q %v", tc.args, got, ok)
		}
	}
	wrapped := `: wb-restored codex ` + id + `; /opt/wb/wb-session --wait-ready codex && ( . /opt/wb/wb-tool-env codex && { cd "$HOME"; codex resume -c sandbox_mode="danger-full-access" ` + id + `; } ); exec bash -l`
	for _, tc := range []struct {
		name, script, id string
		ok               bool
	}{
		{"wrapped", wrapped, id, true},
		{"other id", wrapped, codexOtherConversation, false},
		{"two resumes", wrapped + "; codex resume " + id, id, false},
		{"another codex", strings.Replace(wrapped, "exec bash -l", "codex", 1), id, false},
		{"claude resume beside", wrapped + "; claude --resume " + id, id, false},
		{"command substitution", strings.Replace(wrapped, "cd \"$HOME\"", "cd $(pwd)", 1), id, false},
		{"backquote", wrapped + "; echo `id`", id, false},
		{"unbalanced quote", wrapped + ` "`, id, false},
		{"variable id", `codex resume "$ID"`, id, false},
	} {
		if got := startResumesOnly(tc.script, "codex", tc.id, codexResumeOf); got != tc.ok {
			t.Errorf("%s: start resumes only = %v, want %v", tc.name, got, tc.ok)
		}
	}
	if !sameStartCommand("x", []string{"/bin/bash", "-c", "x"}) || !sameStartCommand(`/bin/bash -c 'a b'`, []string{"/bin/bash", "-c", "a b"}) ||
		sameStartCommand(`/bin/bash -c 'a c'`, []string{"/bin/bash", "-c", "a b"}) {
		t.Error("start command comparison")
	}
}

// A pane whose own start command (a shell -c string run under tmux) resumes
// the same conversation: Codex leaves with /quit and tmux runs the start
// command again in the same pane. Refusals first: an id the start command
// does not name, two resumes in the start command, and a quit that does
// not end Codex.
func TestUsageMaintenanceCodexRespawnsWrappedPane(t *testing.T) {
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
	saved := codexRestartQuiet
	codexRestartQuiet = 200 * time.Millisecond
	t.Cleanup(func() { codexRestartQuiet = saved })
	id := codexRestartConversation
	native := ops.UsageID("codex-thread", grant, id)
	// The script cleans its environment once and runs the same string
	// again, so the pane process is "bash -c <script>" with a known
	// environment, like a workbench pane.
	job := ""
	script := func(body string) string {
		return `test -n "$CLEAN" || exec env -i CLEAN=1 HOME=` + home + ` PATH=` + binDir + `:/usr/bin:/bin TERM=xterm-256color /bin/bash -c "$BASH_EXECUTION_STRING"; ` +
			job + `: restored codex ` + id + `; ( cd ` + home + ` && { ` + body + `; } ); exec /bin/bash -i`
	}
	start := func(name, body string) monitorSession {
		t.Helper()
		pane := srv.NewSession(name, "/bin/bash", "-c", script(body))
		srv.WaitFor(pane, "Codex fixture ", 5*time.Second)
		time.Sleep(200 * time.Millisecond)
		_, before := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", name)
		e := func(kind string, at time.Time) {
			ev := store.HarnessEvent{ProcessPID: before.process.pid, ProcessBirth: before.process.birth, Session: name, Pane: before.pane.ID,
				Harness: "codex", NativeID: native, Kind: kind, Created: before.session.Created.Unix(), At: at}
			if kind == "turn_end" {
				ev.Entity = ops.UsageID("codex-turn", grant, id, "turn-1")
			}
			if err := state.RecordHarnessEvent(t.Context(), grant, ev); err != nil {
				t.Fatal(err)
			}
		}
		e("session_start", time.Now())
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
	manual := ops.UsageMaintenanceResult{Status: "installed", RunningVersion: running, AvailableVersion: available, Detail: ops.UsageMaintenanceRestartManual}
	resumeLine := launcher + " resume -c sandbox_mode=workspace-write " + id

	// Every session runs the old release before the first call installs.
	start("codex-twice", resumeLine+" || "+resumeLine)
	maintenanceTestWrite(t, filepath.Join(home, "codex-swap.fixture"), []byte(codexOtherConversation), 0o600)
	start("codex-swapped", resumeLine)
	if err := os.Remove(filepath.Join(home, "codex-swap.fixture")); err != nil {
		t.Fatal(err)
	}
	stubborn := start("codex-stubborn", resumeLine)
	before := start("codex-wrapped", resumeLine)
	job = "sleep 90 & "
	start("codex-job", resumeLine)
	job = ""
	start("codex-nested-job", "sleep 90 & "+resumeLine)

	// A background job of the start command outlives Codex: tmux would not
	// start it again. One below its nested shell would end with the pane.
	for _, name := range []string{"codex-job", "codex-nested-job"} {
		a, _ := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", name)
		if got := maintenanceAfterInstall(t, ex, owner, a); got.Status != "installed" || got.Reason != "wait_activity" || quits() != 0 {
			t.Fatalf("%s = %+v (quits %d)", name, got, quits())
		}
	}
	// Two resumes in the start command: the shape cannot be repeated.
	if got := call("codex-twice"); got != withReason(manual, "start_invocations") || quits() != 0 {
		t.Fatalf("two resumes = %+v (quits %d)", got, quits())
	}
	// The process resumes another conversation than its start command.
	if got := call("codex-swapped"); got != withReason(manual, "start_other") || quits() != 0 {
		t.Fatalf("id mismatch = %+v (quits %d)", got, quits())
	}
	// A quit that does not end Codex: no respawn, uncertain.
	maintenanceTestWrite(t, filepath.Join(home, "codex-ignore-quit.fixture"), nil, 0o600)
	if got := call("codex-stubborn"); got.Status != "uncertain" || quits() != 1 {
		t.Fatalf("ignored quit = %+v (quits %d)", got, quits())
	}
	_, after := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-stubborn")
	if after.process != stubborn.process || after.pane.PID != stubborn.pane.PID {
		t.Fatal("the pane was respawned although Codex did not leave")
	}
	if err := os.Remove(filepath.Join(home, "codex-ignore-quit.fixture")); err != nil {
		t.Fatal(err)
	}

	// The wrapped shape: quit once, tmux runs the start command again.
	done := make(chan struct{})
	go func() {
		defer close(done)
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			host, _ := ex.monitorHost()
			sessions, _ := host.ListUsageSessions(t.Context())
			for _, s := range sessions {
				if s.Name != "codex-wrapped" {
					continue
				}
				pane, _ := s.ActivePane()
				pid := usageDetector.Snapshot(usageProcTimeout).ForegroundPID(t.Context(), pane.Ref.PID, "codex")
				if p, reason := readMonitorProcess("codex", pid); reason == "" && pid != before.process.pid && pane.Ref.PID != before.pane.PID {
					_ = state.RecordHarnessEvent(t.Context(), grant, store.HarnessEvent{ProcessPID: pid, ProcessBirth: p.birth, Session: s.Name,
						Pane: pane.Ref.ID, Harness: "codex", NativeID: native, Kind: "session_start", Created: s.Created.Unix(), At: time.Now()})
					return
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
	got := call("codex-wrapped")
	<-done
	if got.Status != "resumed" || got.RunningVersion != available || got.Binding == "" || quits() != 2 {
		raw, _ := os.ReadFile(filepath.Join(home, "codex-start.fixture"))
		t.Fatalf("respawn = %+v (quits %d), starts %q", got, quits(), raw)
	}
	_, resumed := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-wrapped")
	image, err := os.Readlink(filepath.Join(procRoot, strconv.Itoa(resumed.process.pid), "exe"))
	if err != nil || image != filepath.Join(root, "releases", available+"-"+triple, "bin", "codex") ||
		resumed.pane.ID != before.pane.ID || resumed.pane.PID == before.pane.PID {
		t.Fatalf("the resumed process runs %q in pane %s (pid %d, was %d)", image, resumed.pane.ID, resumed.pane.PID, before.pane.PID)
	}
	raw, _ := os.ReadFile(filepath.Join(home, "codex-start.fixture"))
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if last := lines[len(lines)-1]; last != "resume -c sandbox_mode=workspace-write "+id+" @"+available {
		t.Fatalf("the respawn started %q", last)
	}
}

// A Codex that its pane's start command resumed and that moved to another
// conversation since (/new, /clear, /resume): tmux runs the start command
// for the conversation Codex holds. While the lifecycle evidence names
// another one, while Codex holds none open, or while the start command names
// the old one in a place Minion does not change, nothing is typed.
func TestUsageMaintenanceCodexRespawnsHeldConversation(t *testing.T) {
	binary := maintenanceTestBinary(t)
	ex, srv := realExecutor(t)
	workerID, owner, grant, state := maintenanceTestEnrollment(t, ex)
	home := maintenanceFixtureHome(t, "")
	profile, binDir := filepath.Join(home, ".codex"), filepath.Join(home, ".local", "bin")
	const running, available = "0.178.1", "0.179.1"
	_, launcher, triple := writeStandaloneFixture(t, profile, binDir, running, maintenanceFixtureVersion(binary, running))
	fakeCodexStandaloneRelease(t, available, triple, maintenanceFixtureVersion(binary, available))
	for _, f := range []string{".usage-maintenance-fixture", "codex-tui.fixture"} {
		maintenanceTestWrite(t, filepath.Join(home, f), nil, 0o600)
	}
	maintenanceTestWrite(t, filepath.Join(home, "codex-update.fixture"), []byte(available), 0o600)
	saved := codexRestartQuiet
	codexRestartQuiet = 200 * time.Millisecond
	t.Cleanup(func() { codexRestartQuiet = saved })
	const left, held = codexRestartConversation, codexOtherConversation
	// The shape of a restored workbench pane: the marker, the preparation,
	// Codex and a shell. extra stands between the marker and Codex.
	start := func(name, extra, fixture string) monitorSession {
		t.Helper()
		maintenanceTestWrite(t, filepath.Join(home, fixture), []byte(held), 0o600)
		pane := srv.NewSession(name, "/bin/bash", "-c", `: restored codex `+left+`; test -n "$CLEAN" || exec env -i CLEAN=1 HOME=`+home+
			` PATH=`+binDir+`:/usr/bin:/bin TERM=xterm-256color /bin/bash -c "$BASH_EXECUTION_STRING"; `+extra+
			`( cd `+home+` && { `+launcher+` resume -c sandbox_mode=workspace-write `+left+`; } ); exec /bin/bash -i`)
		srv.WaitFor(pane, "Codex fixture "+running, 5*time.Second)
		if err := os.Remove(filepath.Join(home, fixture)); err != nil {
			t.Fatal(err)
		}
		_, before := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", name)
		return before
	}
	call := func(name, evidence string) ops.UsageMaintenanceResult {
		t.Helper()
		a, now := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", name)
		a.InstalledDetail = true
		if err := state.RecordHarnessEvent(t.Context(), grant, store.HarnessEvent{ProcessPID: now.process.pid, ProcessBirth: now.process.birth, Session: name,
			Pane: now.pane.ID, Harness: "codex", NativeID: ops.UsageID("codex-thread", grant, evidence), Kind: "session_start",
			Created: now.session.Created.Unix(), At: time.Now()}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(300 * time.Millisecond)
		return maintenanceAfterInstall(t, ex, owner, a)
	}
	starts := func() []string {
		raw, _ := os.ReadFile(filepath.Join(home, "codex-start.fixture"))
		return strings.Split(strings.TrimSpace(string(raw)), "\n")
	}
	before := start("codex-moved", "", "codex-held.fixture")
	start("codex-named", ": again "+left+"; ", "codex-held.fixture")
	start("codex-empty", "", "codex-no-rollout.fixture")
	if got := codexOpenConversation(before.process.pid, before.process.profile); got != held {
		t.Fatalf("the fixture holds %q", got)
	}
	for _, tc := range []struct{ name, evidence, reason string }{
		{"codex-moved", left, "wait_conversation"},
		{"codex-named", held, "wait_start_command"},
		{"codex-empty", left, "wait_conversation"},
	} {
		if got := call(tc.name, tc.evidence); got.Status != "installed" || got.Reason != tc.reason || got.Detail != "" || len(starts()) != 3 {
			t.Fatalf("%s with evidence of %s = %+v, starts %q", tc.name, tc.evidence, got, starts())
		}
	}
	const resumed = "resume -c sandbox_mode=workspace-write " + held + " @" + available
	got := call("codex-moved", held)
	if lines := starts(); got.Status != "resumed" || got.RunningVersion != available || len(lines) != 4 || lines[3] != resumed {
		t.Fatalf("restart of the held conversation = %+v, starts %q", got, lines)
	}
	// The new start command is the pane's own from now on.
	_, after := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-moved")
	host, _ := ex.monitorHost()
	command, _, _ := host.(codexRestartHost).UsageMonitorStart(t.Context(), after.pane)
	if after.pane.ID != before.pane.ID || strings.Contains(command, left) || strings.Count(command, held) != 2 {
		t.Fatalf("start command after the restart: %q", command)
	}
}
