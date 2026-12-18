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

const codexRestartConversation = "f1643221-937d-4479-a6c5-ec9f3a5cc00b"

func TestCodexRestartOptionsRefuseUntypedLaunches(t *testing.T) {
	for _, tc := range []struct {
		args []string
		ok   bool
	}{
		{nil, true},
		{[]string{"-m", "gpt-6.2-sol", "--sandbox=workspace-write", "--no-alt-screen"}, true},
		{[]string{"fix the bug"}, false},                 // a prompt is never replayed
		{[]string{"--", "-m"}, false},                    // nor anything after --
		{[]string{"-c", `model="quoted"`}, false},        // a value that needs quoting
		{[]string{"-m", "a;rm"}, false},                  // shell syntax
		{[]string{"--profile", "work"}, false},           // an option the policy does not accept
		{[]string{"-c", "model_provider=custom"}, false}, // a routing override
		{[]string{"-a", "on-request", "-s", "read-only"}, true},
	} {
		if _, ok := codexRestartOptions(tc.args); ok != tc.ok {
			t.Errorf("options %q accepted = %v, want %v", tc.args, ok, tc.ok)
		}
	}
	for _, args := range [][]string{{"bash", "-c", "codex"}, {"bash", "--rcfile", "x"}, {}} {
		if shellInteractive(args) {
			t.Errorf("shell %q accepted as interactive", args)
		}
	}
	if !shellInteractive([]string{"/bin/bash", "-i"}) || !shellInteractive([]string{"-bash"}) {
		t.Error("an interactive shell was refused")
	}
}

// A managed, idle Codex is restarted on the new version, resuming the same
// conversation, only when everything holds. Refusals first: a draft, an
// attached client, an unshared session, a busy turn, missing or foreign
// lifecycle evidence, and a shell that would not remain each install the
// update but type nothing.
func TestUsageMaintenanceCodexRestartsIdleManagedSession(t *testing.T) {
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

	// A Codex started by "bash -c" leaves no shell to start it again.
	scripted := srv.NewSession("codex-scripted", "env", "-i", "HOME="+home, "PATH="+binDir+":/usr/bin:/bin", "TERM=xterm-256color",
		"/bin/bash", "-c", launcher+"; exec /bin/bash -i")
	srv.WaitFor(scripted, "Codex fixture "+running, 5*time.Second)
	session := srv.NewSession("codex-restart", "env", "-i", "HOME="+home, "PATH="+binDir+":/usr/bin:/bin", "TERM=xterm-256color", "/bin/bash", "-i")
	srv.WaitFor(session, "$", 5*time.Second)
	srv.SendKeys(session, launcher, "Enter")
	srv.WaitFor(session, "Codex fixture "+running, 5*time.Second)
	time.Sleep(200 * time.Millisecond)

	native := ops.UsageID("codex-thread", grant, codexRestartConversation)
	evidence := func(name string, before monitorSession, id, kind string, at time.Time) {
		t.Helper()
		e := store.HarnessEvent{ProcessPID: before.process.pid, ProcessBirth: before.process.birth, Session: name, Pane: before.pane.ID,
			Harness: "codex", NativeID: id, Kind: kind, Created: before.session.Created.Unix(), At: at}
		if kind == "turn_start" || kind == "turn_end" {
			e.Entity = ops.UsageID("codex-turn", grant, codexRestartConversation, "turn-1")
		}
		if err := state.RecordHarnessEvent(t.Context(), grant, e); err != nil {
			t.Fatal(err)
		}
	}
	quitRecorded := func() bool {
		_, err := os.Stat(filepath.Join(home, "quit.fixture"))
		return err == nil
	}
	call := func(name string) (ops.UsageMaintenanceResult, monitorSession) {
		t.Helper()
		a, before := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", name)
		return maintenanceTestCall(t, ex, owner, a), before
	}
	installed := ops.UsageMaintenanceResult{Status: "installed", RunningVersion: running, AvailableVersion: available}

	// A Codex whose conversation cannot be established (not resumed by id,
	// no recorded conversation open): the update installs, nothing is typed.
	maintenanceTestWrite(t, filepath.Join(home, "codex-no-rollout.fixture"), nil, 0o600)
	unknown := srv.NewSession("codex-unknown", "env", "-i", "HOME="+home, "PATH="+binDir+":/usr/bin:/bin", "TERM=xterm-256color", "/bin/bash", "-i")
	srv.WaitFor(unknown, "$", 5*time.Second)
	srv.SendKeys(unknown, launcher, "Enter")
	srv.WaitFor(unknown, "Codex fixture "+running, 5*time.Second)
	if err := os.Remove(filepath.Join(home, "codex-no-rollout.fixture")); err != nil {
		t.Fatal(err)
	}
	_, unknownBefore := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-unknown")
	evidence("codex-unknown", unknownBefore, native, "session_start", time.Now())
	time.Sleep(300 * time.Millisecond)
	if got, _ := call("codex-unknown"); got != installed || quitRecorded() {
		t.Fatalf("unknown conversation = %+v", got)
	}
	// No lifecycle evidence: the update installs (beside the running
	// process), nothing is typed.
	if got, _ := call("codex-restart"); got != installed || quitRecorded() {
		t.Fatalf("without evidence = %+v (quit typed %v)", got, quitRecorded())
	}
	if raw, _ := os.ReadFile(filepath.Join(home, "update.fixture")); string(raw) != available+"\n" {
		t.Fatalf("the vendor updater ran %q, want once", raw)
	}
	if link, err := os.Readlink(filepath.Join(root, "current")); err != nil || link != filepath.Join(root, "releases", available+"-"+triple) {
		t.Fatalf("the vendor updater did not install: %q", link)
	}
	_, before := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-restart")
	start := time.Now()
	// Evidence of another conversation: refused.
	evidence("codex-restart", before, ops.UsageID("codex-thread", grant, "ebcf1a65-b9f8-4656-8ca0-646e581ff55b"), "session_start", start)
	time.Sleep(300 * time.Millisecond)
	if got, _ := call("codex-restart"); got != installed || quitRecorded() {
		t.Fatalf("foreign conversation = %+v", got)
	}
	// A running turn of the right conversation: refused.
	evidence("codex-restart", before, native, "session_start", start.Add(100*time.Millisecond))
	evidence("codex-restart", before, native, "turn_start", start.Add(200*time.Millisecond))
	time.Sleep(300 * time.Millisecond)
	if got, _ := call("codex-restart"); got != installed || quitRecorded() {
		t.Fatalf("busy turn = %+v", got)
	}
	evidence("codex-restart", before, native, "turn_end", time.Now())
	time.Sleep(300 * time.Millisecond)
	// A draft in the editor: refused.
	srv.SendKeys(session, "draft")
	srv.WaitFor(session, "› draft", 5*time.Second)
	if got, _ := call("codex-restart"); got != installed || quitRecorded() {
		t.Fatalf("draft = %+v", got)
	}
	for range 5 {
		srv.SendKeys(session, "BSpace")
	}
	srv.WaitFor(session, "Ask Codex", 5*time.Second)
	// An attached client: refused.
	srv.AttachControlClient("codex-restart")
	if got, _ := call("codex-restart"); got != installed || quitRecorded() {
		t.Fatalf("attached = %+v", got)
	}
	if _, err := srv.Tmux("detach-client", "-s", "codex-restart"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	// The scripted session has evidence too, but no shell would remain.
	_, scriptedBefore := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-scripted")
	evidence("codex-scripted", scriptedBefore, native, "session_start", time.Now())
	time.Sleep(300 * time.Millisecond)
	if got, _ := call("codex-scripted"); got != installed || quitRecorded() {
		t.Fatalf("scripted launch = %+v", got)
	}
	// Unshared for ordinary input: the update stays installed, nothing typed.
	if err := state.SaveShare(store.ShareSelection{Mode: store.ShareNone}); err != nil {
		t.Fatal(err)
	}
	if got, _ := call("codex-restart"); got != installed || quitRecorded() {
		t.Fatalf("unshared = %+v", got)
	}
	if err := state.SaveShare(store.ShareSelection{Mode: store.ShareAll}); err != nil {
		t.Fatal(err)
	}

	// Everything holds: Codex leaves with /quit and the shell starts the
	// same launcher again on the same conversation. The test stands in for
	// the lifecycle hook of the new process.
	done := make(chan struct{})
	go func() {
		defer close(done)
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			raw, _ := os.ReadFile(filepath.Join(home, "codex-start.fixture"))
			if strings.Contains(string(raw), "resume "+codexRestartConversation+" @"+available) {
				host, _ := ex.monitorHost()
				sessions, _ := host.ListUsageSessions(t.Context())
				for _, s := range sessions {
					if s.Name != "codex-restart" {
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
			time.Sleep(50 * time.Millisecond)
		}
	}()
	got, _ := call("codex-restart")
	<-done
	if got.Status != "resumed" || got.RunningVersion != available || got.Binding == "" || !quitRecorded() {
		raw, _ := os.ReadFile(filepath.Join(home, "codex-start.fixture"))
		t.Fatalf("restart = %+v, starts %q, screen:\n%s", got, raw, srv.Capture(session))
	}
	raw, _ := os.ReadFile(filepath.Join(home, "codex-start.fixture"))
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if last := lines[len(lines)-1]; last != "resume "+codexRestartConversation+" @"+available {
		t.Fatalf("the restart started %q", last)
	}
	_, after := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-restart")
	image, err := os.Readlink(filepath.Join(procRoot, strconv.Itoa(after.process.pid), "exe"))
	if err != nil || image != filepath.Join(root, "releases", available+"-"+triple, "bin", "codex") || after.pane.ID != before.pane.ID {
		t.Fatalf("the resumed process runs %q in pane %s", image, after.pane.ID)
	}
	// The same attempt is never typed twice; a new one finds it current.
	a, _ := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-restart")
	a.Monitor.Binding = got.Binding
	if again := maintenanceTestCall(t, ex, owner, a); again.Status != "current" {
		t.Fatalf("after the restart = %+v", again)
	}
	if quits, _ := os.ReadFile(filepath.Join(home, "quit.fixture")); strings.Count(string(quits), "\n") != 1 {
		t.Fatalf("/quit was typed %d times", strings.Count(string(quits), "\n"))
	}
}
