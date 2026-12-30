//go:build linux && !android

package agent

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
	"github.com/patrick-1984/ai-minion/internal/worker/term/tmux"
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
		{[]string{"-c", `model="quoted"`}, true},         // typed inside single quotes
		{[]string{"-c", `model='quoted'`}, false},        // a value with a single quote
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
	// The shell function shape of a workbench: a -c value with double quotes.
	srv.SendKeys(session, launcher+` -c 'sandbox_mode="danger-full-access"'`, "Enter")
	srv.WaitFor(session, "Codex fixture "+running, 5*time.Second)
	// Another one left alone, for a command that is typed and not submitted.
	unsettled := srv.NewSession("codex-unsettled", "env", "-i", "HOME="+home, "PATH="+binDir+":/usr/bin:/bin", "TERM=xterm-256color", "/bin/bash", "-i")
	srv.WaitFor(unsettled, "$", 5*time.Second)
	srv.SendKeys(unsettled, launcher, "Enter")
	srv.WaitFor(unsettled, "Codex fixture "+running, 5*time.Second)
	// A session left alone: no lifecycle evidence is ever recorded for it.
	quiet := srv.NewSession("codex-quiet", "env", "-i", "HOME="+home, "PATH="+binDir+":/usr/bin:/bin", "TERM=xterm-256color", "/bin/bash", "-i")
	srv.WaitFor(quiet, "$", 5*time.Second)
	srv.SendKeys(quiet, launcher, "Enter")
	srv.WaitFor(quiet, "Codex fixture "+running, 5*time.Second)
	time.Sleep(200 * time.Millisecond)
	const resumedArgs = "resume " + codexRestartConversation + ` -c sandbox_mode="danger-full-access" @`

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
		return withoutWait(maintenanceAfterInstall(t, ex, owner, a)), before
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
	// A session without any lifecycle event whose process started a moment
	// ago has had no time to report one: nothing is typed.
	if got, _ := call("codex-quiet"); got != installed || quitRecorded() || maintenanceTestWait != "wait_activity" {
		t.Fatalf("young silent session = %+v, waits for %q", got, maintenanceTestWait)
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
	if maintenanceTestWait != "wait_conversation" {
		t.Fatalf("foreign conversation waits for %q", maintenanceTestWait)
	}
	// A running turn of the right conversation: refused.
	evidence("codex-restart", before, native, "session_start", start.Add(100*time.Millisecond))
	evidence("codex-restart", before, native, "turn_start", start.Add(200*time.Millisecond))
	time.Sleep(300 * time.Millisecond)
	if got, _ := call("codex-restart"); got != installed || quitRecorded() {
		t.Fatalf("busy turn = %+v", got)
	}
	if maintenanceTestWait != "wait_activity" {
		t.Fatalf("busy turn waits for %q", maintenanceTestWait)
	}
	evidence("codex-restart", before, native, "turn_end", time.Now())
	time.Sleep(300 * time.Millisecond)
	// A draft in the editor: refused.
	srv.SendKeys(session, "draft")
	srv.WaitFor(session, "› draft", 5*time.Second)
	if got, _ := call("codex-restart"); got != installed || quitRecorded() {
		t.Fatalf("draft = %+v", got)
	}
	if maintenanceTestWait != "wait_screen" {
		t.Fatalf("draft waits for %q", maintenanceTestWait)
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
	if maintenanceTestWait != "wait_shared" {
		t.Fatalf("unshared waits for %q", maintenanceTestWait)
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
			if strings.Contains(string(raw), resumedArgs+available) {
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
	// The resumed process received the identical argument; the shell got
	// the value inside single quotes.
	if last := lines[len(lines)-1]; last != resumedArgs+available {
		t.Fatalf("the restart started %q", last)
	}
	if history, err := srv.Tmux("capture-pane", "-p", "-J", "-S", "-200", "-t", session); err != nil ||
		!strings.Contains(history, launcher+" resume "+codexRestartConversation+` -c 'sandbox_mode="danger-full-access"'`) {
		t.Fatalf("typed line not found (%v):\n%s", err, history)
	}
	_, after := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-restart")
	image, err := os.Readlink(filepath.Join(procRoot, strconv.Itoa(after.process.pid), "exe"))
	if err != nil || image != filepath.Join(root, "releases", available+"-"+triple, "bin", "codex") || after.pane.ID != before.pane.ID {
		t.Fatalf("the resumed process runs %q in pane %s", image, after.pane.ID)
	}
	// The same attempt is never typed twice; a new one finds it current.
	a, _ := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-restart")
	a.Monitor.Binding = got.Binding
	if again := maintenanceAfterInstall(t, ex, owner, a); again.Status != "current" {
		t.Fatalf("after the restart = %+v", again)
	}
	if quits, _ := os.ReadFile(filepath.Join(home, "quit.fixture")); strings.Count(string(quits), "\n") != 1 {
		t.Fatalf("/quit was typed %d times", strings.Count(string(quits), "\n"))
	}
	// The session left alone: no turn and no lifecycle event for the whole
	// window, by a process older than it. The conversation its process
	// holds open stands in for the evidence before the restart and confirms
	// the new process after it.
	savedAlone := restartAloneAfter
	restartAloneAfter = 2 * time.Second
	t.Cleanup(func() { restartAloneAfter = savedAlone })
	idle, left := call("codex-quiet")
	if idle.Status != "resumed" || idle.RunningVersion != available || idle.Binding == "" {
		t.Fatalf("idle session = %+v, screen:\n%s", idle, srv.Capture(quiet))
	}
	if quits, _ := os.ReadFile(filepath.Join(home, "quit.fixture")); strings.Count(string(quits), "\n") != 2 {
		t.Fatalf("/quit was typed %d times", strings.Count(string(quits), "\n"))
	}

	// The command is typed and its Enter is refused, because the editor row
	// does not show exactly the command at that moment. The command is taken
	// out of the editor again and nothing was started: the receipt says
	// "installed", Codex runs on and its editor is empty. The next attempt
	// restarts it.
	maintenanceTestWrite(t, filepath.Join(home, "codex-quit-unsettled.fixture"), nil, 0o600)
	typed, _ := call("codex-unsettled")
	shown := srv.Capture(unsettled)
	if typed != installed || strings.Contains(shown, "/quit") || !strings.Contains(shown, "Codex fixture "+running) || !strings.Contains(shown, "Ask Codex to do anything") {
		t.Fatalf("a command that was not submitted = %+v, screen:\n%s", typed, shown)
	}
	if quits, _ := os.ReadFile(filepath.Join(home, "quit.fixture")); strings.Count(string(quits), "\n") != 2 {
		t.Fatalf("/quit was submitted %d times", strings.Count(string(quits), "\n"))
	}
	if err := os.Remove(filepath.Join(home, "codex-quit-unsettled.fixture")); err != nil {
		t.Fatal(err)
	}
	if next, _ := call("codex-unsettled"); next.Status != "resumed" || next.RunningVersion != available || next.Binding == "" {
		t.Fatalf("after the removed draft = %+v, screen:\n%s", next, srv.Capture(unsettled))
	}
	if quits, _ := os.ReadFile(filepath.Join(home, "quit.fixture")); strings.Count(string(quits), "\n") != 3 {
		t.Fatalf("/quit was submitted %d times", strings.Count(string(quits), "\n"))
	}

	// A restart that was typed and whose confirmation was lost: the receipt
	// still says "restarting" and the Hub still names the process that
	// quit. A later attempt on a fresh receipt only waits. Once the receipt
	// is old enough it recognises the restarted process from what the
	// receipt kept and types nothing: with lifecycle evidence of the new
	// process (codex-restart) and without any (codex-quiet).
	quits := func() int {
		raw, _ := os.ReadFile(filepath.Join(home, "quit.fixture"))
		return strings.Count(string(raw), "\n")
	}
	savedLate := restartLateAfter
	t.Cleanup(func() { restartLateAfter = savedLate })
	for name, confirmed := range map[string]string{"codex-restart": got.Binding, "codex-quiet": idle.Binding} {
		a, _ := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", name)
		receipt, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID)
		if err != nil || receipt.Phase != "resumed" || receipt.NewBinding != confirmed || receipt.OldBinding == confirmed {
			t.Fatalf("%s: receipt after the restart = %+v, %v", name, receipt, err)
		}
		// The Worker confirmed and stored the restart, but its answer did
		// not arrive: the Hub asks again, as a new attempt, for the process
		// that quit. The stored receipt answers; nothing is typed.
		a.Revision, a.Monitor.Binding, a.AttemptID = receipt.Revision, receipt.OldBinding, ops.NewUUIDv7()
		stored := maintenanceAfterInstall(t, ex, owner, a)
		if stored.Status != "resumed" || stored.Binding != confirmed || stored.RunningVersion != available || quits() != 3 {
			t.Fatalf("%s: follow-up after a stored confirmation = %+v, /quit typed %d times", name, stored, quits())
		}
		if receipt, err = state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID); err != nil ||
			receipt.Phase != "resumed" || receipt.NewBinding != confirmed || receipt.Attempt != a.AttemptID {
			t.Fatalf("%s: receipt after the follow-up = %+v, %v", name, receipt, err)
		}
		// Another process than the confirmed one is not answered from it.
		wrong := receipt
		wrong.NewBinding = ops.UsageID("another-process")
		if ok, err := state.AdvanceUsageMaintenance(t.Context(), grant, a.Monitor.SessionID, receipt, wrong); err != nil || !ok {
			t.Fatalf("%s: change the receipt: %v", name, err)
		}
		a.AttemptID = ops.NewUUIDv7()
		if other := maintenanceAfterInstall(t, ex, owner, a); other.Status == "resumed" || quits() != 3 {
			t.Fatalf("%s: a stored confirmation of another process answered: %+v", name, other)
		}
		if ok, err := state.AdvanceUsageMaintenance(t.Context(), grant, a.Monitor.SessionID, wrong, receipt); err != nil || !ok {
			t.Fatalf("%s: put the receipt back: %v", name, err)
		}
		lost := receipt
		lost.Phase, lost.NewBinding = "restarting", ""
		if ok, err := state.AdvanceUsageMaintenance(t.Context(), grant, a.Monitor.SessionID, receipt, lost); err != nil || !ok {
			t.Fatalf("%s: rewind the receipt: %v", name, err)
		}
		a.Revision, a.Monitor.Binding = lost.Revision, lost.OldBinding
		restartLateAfter = time.Hour
		if fresh := maintenanceAfterInstall(t, ex, owner, a); fresh.Status != "uncertain" {
			t.Fatalf("%s: attempt on a fresh receipt = %+v", name, fresh)
		}
		restartLateAfter = 0
		a.AttemptID = ops.NewUUIDv7()
		if name == "codex-quiet" {
			// The Codex that quit reported its end, after the receipt was
			// written; the new one has nothing to report until it is used.
			evidence(name, left, native, "session_end", time.Unix(0, receipt.StartedAt).Add(time.Millisecond))
		}
		late := maintenanceAfterInstall(t, ex, owner, a)
		if late.Status != "resumed" || late.Binding != confirmed || late.RunningVersion != available || quits() != 3 {
			t.Fatalf("%s: late confirmation = %+v, /quit typed %d times", name, late, quits())
		}
		if settled, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID); err != nil ||
			settled.Phase != "resumed" || settled.NewBinding != confirmed || settled.Attempt != a.AttemptID {
			t.Fatalf("%s: receipt after the late confirmation = %+v, %v", name, settled, err)
		}
	}
	// Another command line than the restart was to start is not that
	// restart: the receipt stays as it is.
	a, _ = maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-quiet")
	receipt, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	other := receipt
	other.Phase, other.NewBinding, other.Executable = "restarting", "", ops.UsageID("codex-restart-launch", launcher, "resume", codexRestartConversation, "--search")
	if ok, err := state.AdvanceUsageMaintenance(t.Context(), grant, a.Monitor.SessionID, receipt, other); err != nil || !ok {
		t.Fatalf("rewind the receipt: %v", err)
	}
	a.Revision, a.Monitor.Binding, a.AttemptID = other.Revision, other.OldBinding, ops.NewUUIDv7()
	if late := maintenanceAfterInstall(t, ex, owner, a); late.Status != "uncertain" || quits() != 3 {
		t.Fatalf("another command line was confirmed late: %+v", late)
	}

	// A "restarting" receipt whose process is still there on the old
	// release: Codex never left. The receipt goes back to "installed" and
	// the ordinary flow decides anew (here: this Codex cannot be restarted,
	// the update waits for its next start); the late look types nothing.
	a, stays := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-unknown")
	earlier, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	c, detail := readCodexMaintenance(t.Context(), stays, earlier)
	if detail != "" {
		t.Fatalf("fixture installation: %s", detail)
	}
	stuck := store.UsageMaintenanceReceipt{Revision: a.Revision, Attempt: ops.NewUUIDv7(), Phase: "restarting", OldBinding: a.Monitor.Binding,
		Running: running, Available: available, Install: c.installID(), Pane: maintenancePane(stays), Conversation: native,
		Executable: ops.UsageID("codex-restart-launch", launcher, "resume", codexRestartConversation), StartedAt: time.Now().Add(-time.Hour).UnixNano()}
	if ok, err := state.AdvanceUsageMaintenance(t.Context(), grant, a.Monitor.SessionID, earlier, stuck); err != nil || !ok {
		t.Fatalf("record the unconfirmed restart: %v", err)
	}
	restartLateAfter = 2 * time.Minute
	again := withoutWait(maintenanceAfterInstall(t, ex, owner, a))
	settled, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID)
	if err != nil || again.Status != "installed" || again.RunningVersion != running || settled.Phase == "restarting" || !settled.Rearmed || quits() != 3 {
		t.Fatalf("a restart that never happened = %+v, receipt %+v, /quit typed %d times, %v", again, settled, quits(), err)
	}
	// That happens once per selection. A second unconfirmed restart of it
	// (the receipt carries the mark on) is only observed, attempt after
	// attempt: the receipt stays and nothing is decided anew.
	second := settled
	second.Phase, second.Attempt, second.StartedAt = "restarting", ops.NewUUIDv7(), time.Now().Add(-time.Hour).UnixNano()
	if ok, err := state.AdvanceUsageMaintenance(t.Context(), grant, a.Monitor.SessionID, settled, second); err != nil || !ok {
		t.Fatalf("record the second unconfirmed restart: %v", err)
	}
	for range 3 {
		a.AttemptID = ops.NewUUIDv7()
		observed := maintenanceAfterInstall(t, ex, owner, a)
		kept, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID)
		if err != nil || observed.Status != "uncertain" || kept != second || quits() != 3 {
			t.Fatalf("a second restart that never happened = %+v, receipt %+v, /quit typed %d times, %v", observed, kept, quits(), err)
		}
	}
}

// maintenanceTestWait is the waiting reason of the last call that went
// through withoutWait, which removes it so that the result still compares
// with a plain installed one.
var maintenanceTestWait string

func withoutWait(r ops.UsageMaintenanceResult) ops.UsageMaintenanceResult {
	maintenanceTestWait = ""
	if ops.ValidWaitReason(r.Reason) {
		maintenanceTestWait, r.Reason = r.Reason, ""
	}
	return r
}

// The editor must be empty as a whole: a multiline draft whose first row
// is blank refuses, and so does a screen without the editor's footer.
func TestCodexMonitorComposerRefusesMultilineDraft(t *testing.T) {
	screen := func(lines ...string) ops.Screen {
		return ops.Screen{Height: len(lines), Lines: lines, Cursor: &ops.Cursor{Row: 1, Col: 2}}
	}
	if _, ok := codexMonitorComposer(screen("Codex", "› ", strings.Repeat("─", 40), "  ⏎ send   ? for shortcuts")); !ok {
		t.Fatal("an empty editor was refused")
	}
	if _, ok := codexMonitorComposer(screen("Codex", "› ", "  second line of a draft", "", "  ⏎ send")); ok {
		t.Fatal("a multiline draft with a blank first row was accepted")
	}
	if _, ok := codexMonitorComposer(screen("Codex", "› ", "  Press ⏎ to continue", "  ? for shortcuts")); ok {
		t.Fatal("draft text that looks like a hint was accepted")
	}
	if _, ok := codexMonitorComposer(screen("Codex", "› ", "", "")); ok {
		t.Fatal("an editor without its footer was accepted")
	}
	// The layout of Codex 0.178: a rule under the editor, a status row and
	// the hint; the placeholder is dim text.
	rule := strings.Repeat("─", 40)
	real := screen(rule, "› Ask Codex to do anything", rule, "  GPT medium · ~/code", "  ← for agents · ? for shortcuts")
	real.Spans = []ops.StyleSpan{{Line: 1, Start: 2, End: 26, Dim: true}}
	if _, ok := codexMonitorComposer(real); !ok {
		t.Fatal("the empty editor of the current layout was refused")
	}
	// The layout without a rule under the editor (measured on Codex 0.178
	// with a new conversation): the dimmed placeholder shows that the whole
	// editor is empty; the same rows without a placeholder do not.
	bare := screen("  Local  ^x b cycle", "› Ask Codex to do anything", "", "  GPT low · ~/code · name", "  ← for agents · ? for shortcuts")
	bare.Spans = []ops.StyleSpan{{Line: 1, Start: 2, End: 26, Dim: true}}
	if _, ok := codexMonitorComposer(bare); !ok {
		t.Fatal("the empty editor of the layout without a rule was refused")
	}
	bare.Spans = nil
	if _, ok := codexMonitorComposer(bare); ok {
		t.Fatal("text in the editor that is not the placeholder was accepted")
	}
	if _, ok := codexMonitorComposer(screen("  Local  ^x b cycle", "› ", "", "  GPT low · ~/code · name", "  ← for agents · ? for shortcuts")); ok {
		t.Fatal("an editor without placeholder and without rule was accepted")
	}
	// Codex shows another placeholder once the conversation has a turn, and
	// other releases have others: the dimming counts, over the whole text.
	for _, footer := range [][]string{
		{"  GPT low · ~/code · name", "  ← for agents · ? for shortcuts"},
		{"  model · ~/code", "  Earlier messages available. ? shortcuts"},
		{"  GPT-6.1 Terra low   ~/code   name", ""},
	} {
		follow := screen("  Local  ^x b cycle", "› Ask a follow-up question", "", footer[0], footer[1])
		follow.Spans = []ops.StyleSpan{{Line: 1, Start: 2, End: 26, Dim: true}}
		if _, ok := codexMonitorComposer(follow); !ok {
			t.Fatalf("another placeholder above %q was refused", footer)
		}
		follow.Spans[0].End = 20
		if _, ok := codexMonitorComposer(follow); ok {
			t.Fatal("text that is dimmed only in part was accepted")
		}
	}
	// A row directly under the editor, or no footer of Codex: refused.
	multi := screen("  Local", "› Ask Codex to do anything", "  and a second row", "  GPT low · ~/code · name", "  ← for agents · ? for shortcuts")
	multi.Spans = []ops.StyleSpan{{Line: 1, Start: 2, End: 26, Dim: true}}
	if _, ok := codexMonitorComposer(multi); ok {
		t.Fatal("a row directly under the editor was accepted")
	}
	nohint := screen("  Local", "› Ask Codex to do anything", "", "  some other program", "")
	nohint.Spans = []ops.StyleSpan{{Line: 1, Start: 2, End: 26, Dim: true}}
	if _, ok := codexMonitorComposer(nohint); ok {
		t.Fatal("a layout without a footer of Codex was accepted")
	}
	draft := screen(rule, "› ", "  second line of a draft", rule, "  ? for shortcuts")
	if _, ok := codexMonitorComposer(draft); ok {
		t.Fatal("a multiline draft above the rule was accepted")
	}
}

// Review fixes of the restart: an installed version that cannot be
// verified, a Codex replaced between the checks and the keys, and a launch
// whose profile the shell would not give again: nothing is typed.
func TestUsageMaintenanceCodexRestartRefusesUnverifiedReplacedOrScoped(t *testing.T) {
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
	native := ops.UsageID("codex-thread", grant, codexRestartConversation)
	env := []string{"env", "-i", "HOME=" + home, "PATH=" + binDir + ":/usr/bin:/bin", "TERM=xterm-256color"}
	start := func(name, line string, extra ...string) (string, monitorSession) {
		t.Helper()
		pane := srv.NewSession(name, append(append(append([]string(nil), env...), extra...), "/bin/bash", "-i")...)
		srv.WaitFor(pane, "$", 5*time.Second)
		srv.SendKeys(pane, line, "Enter")
		srv.WaitFor(pane, "Codex fixture ", 5*time.Second)
		time.Sleep(200 * time.Millisecond)
		_, before := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", name)
		if err := state.RecordHarnessEvent(t.Context(), grant, store.HarnessEvent{ProcessPID: before.process.pid, ProcessBirth: before.process.birth,
			Session: name, Pane: before.pane.ID, Harness: "codex", NativeID: native, Kind: "session_start", Created: before.session.Created.Unix(), At: time.Now()}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(300 * time.Millisecond)
		return pane, before
	}
	quits := func() int {
		raw, _ := os.ReadFile(filepath.Join(home, "quit.fixture"))
		return strings.Count(string(raw), "\n")
	}
	call := func(name string) ops.UsageMaintenanceResult {
		t.Helper()
		a, _ := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", name)
		a.InstalledDetail = true
		return maintenanceAfterInstall(t, ex, owner, a)
	}
	replacedPane, _ := start("codex-replaced", launcher)
	start("codex-unverified", launcher)
	// A command-scoped profile: the shell's own environment names another.
	start("codex-scoped", "CODEX_HOME="+profile+" "+launcher, "CODEX_HOME="+filepath.Join(home, "other-profile"))
	start("codex-timeout", "timeout --foreground 600 "+launcher)
	// Codex as the pane's own program: no shell to start it again.
	direct := srv.NewSession("codex-direct", append(append([]string(nil), env...), launcher)...)
	srv.WaitFor(direct, "Codex fixture ", 5*time.Second)

	// A shell without a line editor never shows that it is at its prompt:
	// Codex is not asked to leave.
	plain := srv.NewSession("codex-sh", append(append([]string(nil), env...), "/bin/sh", "-i")...)
	srv.WaitFor(plain, "$", 5*time.Second)
	srv.SendKeys(plain, launcher, "Enter")
	srv.WaitFor(plain, "Codex fixture ", 5*time.Second)
	// A shell that goes on with a builtin once Codex has left.
	readPane, _ := start("codex-read", launcher+`; read -r answer; echo "read:<$answer>"`)

	// Unverified: the signature check of the installed release fails.
	verifier := verifyCodexStandaloneAsset
	verifyCodexStandaloneAsset = func(ctx context.Context, version, name string, hash [sha256.Size]byte, file *os.File) bool {
		if version == available {
			return false
		}
		return verifier(ctx, version, name, hash, file)
	}
	if got := call("codex-unverified"); got.Status != "installed" || quits() != 0 {
		t.Fatalf("unverified install = %+v (quits %d)", got, quits())
	}
	verifyCodexStandaloneAsset = verifier

	if got := call("codex-scoped"); got.Status != "installed" || got.Detail != ops.UsageMaintenanceRestartManual || got.Reason != "profile" || quits() != 0 {
		t.Fatalf("command-scoped profile = %+v (quits %d)", got, quits())
	}
	// Another program between the shell and Codex.
	if got := call("codex-timeout"); got.Status != "installed" || got.Detail != ops.UsageMaintenanceRestartManual || got.Reason != "lineage" || quits() != 0 {
		t.Fatalf("program in between = %+v (quits %d)", got, quits())
	}
	if got := call("codex-direct"); got.Status != "installed" || got.Detail != ops.UsageMaintenanceRestartManual || got.Reason != "no_shell" || quits() != 0 {
		t.Fatalf("pane program = %+v (quits %d)", got, quits())
	}

	if got := call("codex-sh"); got.Status != "installed" || got.Detail != "" || got.Reason != "wait_start_shape" || quits() != 0 {
		t.Fatalf("shell without a line editor = %+v (quits %d)", got, quits())
	}

	// Replaced between the checks and the keys: the old Codex ends and a
	// new one starts in the same shell before the final check.
	replaced := false
	codexBeforeFinalCheck = func() {
		replaced = true
		_, old := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-replaced")
		_ = syscall.Kill(old.process.pid, syscall.SIGKILL)
		srv.WaitFor(replacedPane, "$", 5*time.Second)
		srv.SendKeys(replacedPane, "reset; "+launcher, "Enter")
		srv.WaitFor(replacedPane, "Codex fixture "+available, 5*time.Second)
		time.Sleep(200 * time.Millisecond)
	}
	t.Cleanup(func() { codexBeforeFinalCheck = nil })
	got := call("codex-replaced")
	codexBeforeFinalCheck = nil
	if !replaced || got.Status != "installed" || quits() != 0 {
		t.Fatalf("replaced Codex = %+v (replaced %v, quits %d)", got, replaced, quits())
	}

	// Codex leaves, and the same idle shell without a child reads an answer:
	// that is no prompt, and nothing is typed into it.
	if got := call("codex-read"); got.Status != "uncertain" || quits() != 1 {
		t.Fatalf("shell that reads an answer = %+v (quits %d)", got, quits())
	}
	srv.SendKeys(readPane, "mine", "Enter")
	srv.WaitFor(readPane, "read:<mine>", 5*time.Second)
}

// A preview-only Worker still receives the Hub's switch: harness_updates
// reaches no session.
func TestHarnessUpdatesSwitchReachesPreviewOnlyWorker(t *testing.T) {
	ex, _ := realExecutor(t)
	workerID, owner, _, st := maintenanceTestEnrollment(t, ex)
	u := testHarnessUpdater(st, func() bool { return true })
	ex.Handle(ops.OpHarnessUpdates, func(ctx context.Context, rq Request) (any, error) { return ex.harnessUpdatesOp(ctx, rq, u) })
	ex.policy.SetHubPreviewOnly(true)
	t.Cleanup(func() { ex.policy.SetHubPreviewOnly(false) })
	server, err := NewOpServer(OpServerConfig{Executor: ex, Policy: ex.policy})
	if err != nil {
		t.Fatal(err)
	}
	access := policymap.Map{Serial: 1, WorkerID: workerID, IssuedAt: time.Now().UnixMilli(),
		Users: []policymap.User{{UserID: owner, Name: "fixture-owner", Actions: []ops.Action{ops.ActionOperate}}}}
	link := linkFrom(mapLink(t, access))
	link.Welcome = HubWelcome{WorkerID: workerID, OwnerID: owner}
	stream := newFakeOpStream(t, map[string]any{"type": proto.TypeOpRequest, "op": ops.OpHarnessUpdates,
		"origin": proto.Origin{Kind: proto.OriginUser, UserID: owner}, "actions": []ops.Action{ops.ActionOperate},
		"args": ops.HarnessUpdatesArgs{WorkerID: workerID, HubEnabled: false}})
	server.ServeStream(withLink(t.Context(), link), stream)
	if got := stream.types(t); !slices.Equal(got, []string{proto.TypeOpResult}) {
		t.Fatalf("the switch was refused on a preview-only Worker: %v", stream.errorFrame(t).Code)
	}
	if u.hubEnabled(t.Context()) {
		t.Fatal("Off did not arrive")
	}
}

// The editor that holds exactly the Worker's exit command and nothing else:
// alone, with Codex's own command row for it above (measured with Codex
// 0.180), or followed by a line break, without that row (measured with Codex
// 0.178 and 0.180 after the command and Enter in one burst), in the layout
// with rules and in the one without.
func TestCodexQuitDraft(t *testing.T) {
	screen := func(row int, col int, lines ...string) ops.Screen {
		return ops.Screen{Height: len(lines), Lines: lines, Cursor: &ops.Cursor{Row: row, Col: col}}
	}
	rule, popup, status := strings.Repeat("─", 40), "› /quit  exit Codex", "  GPT-6.3 Astra medium · /path"
	for name, tc := range map[string]struct {
		screen    ops.Screen
		lineBreak bool
	}{
		"with rules":               {screen(3, 7, "Codex", popup, rule, "› /quit   ", rule, status, ""), false},
		"without rules":            {screen(2, 7, "Codex", popup, "› /quit", "", status, ""), false},
		"popup above":              {screen(2, 7, "Codex", popup, "› /quit", rule, status), false},
		"line break with rules":    {screen(2, 2, rule, "› /quit", "", rule, "  GPT-6.3 Astra medium · …"), true},
		"line break without rules": {screen(4, 2, "  Local  ^x b cycle", "", "", "› /quit", "   ", "", "  GPT-6.1 Terra low · ~/code/wb-6 · watcher-codex"), true},
		"line break, wider status": {screen(4, 2, "  Local  ^x b cycle", "", "", "› /quit", "   ", "", "  GPT-6.1 Terra low   ~/code/wb-6   watcher-codex"), true},
	} {
		left, ok := codexQuitDraft(tc.screen)
		if !ok || left.row != "› /quit" || left.cursor != *tc.screen.Cursor || left.lineBreak != tc.lineBreak {
			t.Errorf("%s: the exit command was not recognised: %+v %v", name, left, ok)
		}
	}
	for name, s := range map[string]ops.Screen{
		"no popup":                  screen(3, 7, "Codex", "", rule, "› /quit", rule, status),
		"popup too high":            screen(4, 7, "Codex", popup, rule, "earlier", "› /quit", status),
		"popup of another":          screen(2, 7, "Codex", "› /quiz  quiz Codex", "› /quit", "", status),
		"popup without description": screen(2, 7, "Codex", "› /quit", "Codex", "› /quit", status),
		"more text":                 screen(2, 8, "Codex", popup, "› /quit!", "", status),
		"cursor elsewhere":          screen(2, 5, "Codex", popup, "› /quit", "", status),
		"the same above":            screen(3, 7, "› /quit", popup, rule, "› /quit", status),
		"no editor":                 screen(2, 7, "Codex", popup, "$ /quit", "", status),
		// The line break shape.
		"break: cursor elsewhere":   screen(2, 4, rule, "› /quit", "", rule, status),
		"break: cursor on command":  screen(1, 2, rule, "› /quit", "", rule, status),
		"break: third row of text":  screen(2, 2, rule, "› /quit", "", "  more", rule, status),
		"break: text on second row": screen(2, 2, rule, "› /quit", "  x", rule, status),
		"break: text after command": screen(2, 2, rule, "› /quit x", "", rule, status),
		"break: the same above":     screen(3, 2, "› /quit", rule, "› /quit", "", rule),
		"break: status directly":    screen(2, 2, rule, "› /quit", "", status),
		"break: blank, blank, text": screen(3, 2, "", "", "› /quit", "", "", "  more", "", status),
		"break: text above":         screen(3, 2, "", "  earlier", "› /quit", "", "", status),
		"break: rule above only":    screen(2, 2, rule, "› /quit", "", "", status),
		"break: no status row":      screen(3, 2, "", "", "› /quit", "", "", ""),
		"break: at the screen top":  screen(1, 2, "› /quit", "", rule),
	} {
		if _, ok := codexQuitDraft(s); ok {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A Codex that was started with "resume <id>" (every Codex the Worker
// restarted) and moved to another conversation since (/new, /clear, /resume)
// restarts on the conversation it holds. While the lifecycle evidence names
// another one than it holds, nothing is typed.
func TestUsageMaintenanceCodexRestartsHeldConversation(t *testing.T) {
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
	maintenanceTestWrite(t, filepath.Join(home, "codex-held.fixture"), []byte(codexRestartConversation), 0o600)
	saved := codexRestartQuiet
	codexRestartQuiet = 200 * time.Millisecond
	t.Cleanup(func() { codexRestartQuiet = saved })
	session := srv.NewSession("codex-held", "env", "-i", "HOME="+home, "PATH="+binDir+":/usr/bin:/bin", "TERM=xterm-256color", "/bin/bash", "-i")
	srv.WaitFor(session, "$", 5*time.Second)
	srv.SendKeys(session, launcher+" resume "+codexOtherConversation, "Enter")
	srv.WaitFor(session, "Codex fixture "+running, 5*time.Second)
	call := func(evidence string) ops.UsageMaintenanceResult {
		t.Helper()
		a, before := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-held")
		if err := state.RecordHarnessEvent(t.Context(), grant, store.HarnessEvent{ProcessPID: before.process.pid, ProcessBirth: before.process.birth,
			Session: "codex-held", Pane: before.pane.ID, Harness: "codex", NativeID: ops.UsageID("codex-thread", grant, evidence), Kind: "session_start",
			Created: before.session.Created.Unix(), At: time.Now()}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(300 * time.Millisecond)
		return maintenanceAfterInstall(t, ex, owner, a)
	}
	starts := func() []string {
		raw, _ := os.ReadFile(filepath.Join(home, "codex-start.fixture"))
		return strings.Split(strings.TrimSpace(string(raw)), "\n")
	}
	if got := call(codexOtherConversation); got.Status != "installed" || got.Reason != "wait_conversation" || len(starts()) != 1 {
		t.Fatalf("evidence of the conversation that was left = %+v, starts %q", got, starts())
	}
	if got := call(codexRestartConversation); got.Status != "resumed" || got.RunningVersion != available ||
		len(starts()) != 2 || starts()[1] != "resume "+codexRestartConversation+" @"+available {
		t.Fatalf("restart on the held conversation = %+v, starts %q, screen:\n%s", got, starts(), srv.Capture(session))
	}
}

// codexQuitTestHost runs afterQuit once the exit command was submitted.
type codexQuitTestHost struct {
	*tmux.Host
	afterQuit func()
}

func (h *codexQuitTestHost) QuitUsageMonitor(ctx context.Context, p term.PaneRef, sid, name string, cursor ops.Cursor, row string) error {
	err := h.Host.QuitUsageMonitor(ctx, p, sid, name, cursor, row)
	if err == nil {
		h.afterQuit()
	}
	return err
}

// The network is gone from the moment Codex was asked to leave: the restart
// is finished and confirmed with what was verified before, without a second
// proof of the release from the network.
func TestUsageMaintenanceCodexRestartNeedsNoNetworkAfterTheExit(t *testing.T) {
	binary := maintenanceTestBinary(t)
	ex, srv := realExecutor(t)
	host := &codexQuitTestHost{Host: ex.host.(*tmux.Host)}
	ex.host = host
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
	var offline atomic.Bool
	host.afterQuit = func() { offline.Store(true) }
	online := verifyCodexStandaloneAsset
	verifyCodexStandaloneAsset = func(ctx context.Context, release, asset string, digest [sha256.Size]byte, file *os.File) bool {
		return !offline.Load() && online(ctx, release, asset, digest, file)
	}
	t.Cleanup(func() { verifyCodexStandaloneAsset = online })
	session := srv.NewSession("codex-offline", "env", "-i", "HOME="+home, "PATH="+binDir+":/usr/bin:/bin", "TERM=xterm-256color", "/bin/bash", "-i")
	srv.WaitFor(session, "$", 5*time.Second)
	srv.SendKeys(session, launcher, "Enter")
	srv.WaitFor(session, "Codex fixture "+running, 5*time.Second)
	a, before := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-offline")
	if err := state.RecordHarnessEvent(t.Context(), grant, store.HarnessEvent{ProcessPID: before.process.pid, ProcessBirth: before.process.birth,
		Session: "codex-offline", Pane: before.pane.ID, Harness: "codex", NativeID: ops.UsageID("codex-thread", grant, codexRestartConversation),
		Kind: "session_start", Created: before.session.Created.Unix(), At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if got := maintenanceAfterInstall(t, ex, owner, a); got.Status != "resumed" || got.RunningVersion != available || !offline.Load() {
		t.Fatalf("restart without a network after the exit = %+v (offline %v), screen:\n%s", got, offline.Load(), srv.Capture(session))
	}
}

// The connection to the Hub ends right after Codex was asked to leave: the
// terminal still gets its Codex back on the same conversation. A session that
// is no longer shared, or a Worker that is preview-only by then, gets nothing.
func TestUsageMaintenanceCodexRestartSurvivesALostHub(t *testing.T) {
	binary := maintenanceTestBinary(t)
	ex, srv := realExecutor(t)
	host := &codexQuitTestHost{Host: ex.host.(*tmux.Host)}
	ex.host = host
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
	starts := func() int {
		raw, _ := os.ReadFile(filepath.Join(home, "codex-start.fixture"))
		return strings.Count(string(raw), "\n")
	}
	targets := map[string]ops.UsageMaintenanceArgs{}
	for _, name := range []string{"codex-kept", "codex-withdrawn"} {
		session := srv.NewSession(name, "env", "-i", "HOME="+home, "PATH="+binDir+":/usr/bin:/bin", "TERM=xterm-256color", "/bin/bash", "-i")
		srv.WaitFor(session, "$", 5*time.Second)
		srv.SendKeys(session, launcher, "Enter")
		srv.WaitFor(session, "Codex fixture "+running, 5*time.Second)
		a, before := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", name)
		if err := state.RecordHarnessEvent(t.Context(), grant, store.HarnessEvent{ProcessPID: before.process.pid, ProcessBirth: before.process.birth,
			Session: name, Pane: before.pane.ID, Harness: "codex", NativeID: ops.UsageID("codex-thread", grant, codexRestartConversation),
			Kind: "session_start", Created: before.session.Created.Unix(), At: time.Now()}); err != nil {
			t.Fatal(err)
		}
		targets[name] = a
	}
	time.Sleep(300 * time.Millisecond)
	server, err := NewOpServer(OpServerConfig{Executor: ex, Policy: ex.policy})
	if err != nil {
		t.Fatal(err)
	}
	// call is one request over a connection that ends with the exit command.
	call := func(name string, withdraw bool) {
		t.Helper()
		access := policymap.Map{Serial: 1, WorkerID: workerID, IssuedAt: time.Now().UnixMilli(),
			Users: []policymap.User{{UserID: owner, Name: "fixture-owner", Actions: []ops.Action{ops.ActionOperate}}}}
		link := linkFrom(mapLink(t, access))
		link.Welcome = HubWelcome{WorkerID: workerID, OwnerID: owner}
		connection, lost := context.WithCancel(t.Context())
		defer lost()
		host.afterQuit = func() {
			if withdraw {
				ex.policy.SetHubPreviewOnly(true)
			}
			lost()
		}
		a := targets[name]
		a.AttemptID, a.Monitor.ExpiresAt = ops.NewUUIDv7(), time.Now().Add(45*time.Second).UnixMilli()
		server.ServeStream(withLink(connection, link), newFakeOpStream(t, map[string]any{"type": proto.TypeOpRequest, "op": ops.OpUsageMaintenance,
			"origin": proto.Origin{Kind: proto.OriginUser, UserID: owner}, "actions": []ops.Action{ops.ActionOperate}, "args": a}))
		if connection.Err() == nil {
			t.Fatalf("%s: Codex was not asked to leave", name)
		}
	}
	// The vendor updater runs first, over a connection that stays.
	host.afterQuit = func() {}
	if first := maintenanceTestCall(t, ex, owner, targets["codex-kept"]); first.Status != "busy" {
		t.Fatalf("installation = %+v", first)
	}
	eventually(t, func() bool {
		_, err := os.Stat(filepath.Join(profile, "packages", "standalone", "releases", available+"-"+triple, "bin", "codex"))
		return err == nil && ex.harnessUpdaterFor().idle(ops.UsageID("maintenance-install", filepath.Join(profile, "packages", "standalone")))
	})
	time.Sleep(500 * time.Millisecond)
	call("codex-withdrawn", true)
	time.Sleep(time.Second)
	if starts() != 2 {
		t.Fatalf("a withdrawn session got its Codex started: %d starts", starts())
	}
	ex.policy.SetHubPreviewOnly(false)
	call("codex-kept", false)
	eventually(t, func() bool { return starts() == 3 })
}

// Worker v0.35.35 typed Codex's exit command and its Enter in one burst;
// Codex took the Enter as a line break of a paste and the command stayed in
// the editor (line_break), so every later restart waited for an editor with
// text. An Enter that is lost leaves the command alone (alone). The Worker
// now removes such a command when its own receipt shows that an earlier
// attempt typed it into this very Codex process and never saw Codex leave,
// and restarts in the same attempt. The same command typed by a person, in
// a session for which this Worker typed nothing, stays where it is.
func TestUsageMaintenanceCodexRemovesOwnQuitDraft(t *testing.T) {
	for _, layout := range []string{"rules", "no_rules"} {
		for _, shape := range []string{"alone", "line_break"} {
			t.Run(layout+"/"+shape, func(t *testing.T) { codexOwnQuitDraft(t, layout == "no_rules", shape == "line_break") })
		}
	}
}

func codexOwnQuitDraft(t *testing.T, noRules, lineBreak bool) {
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
	if noRules {
		// The layout without rules: the editor, an empty row, the status row.
		maintenanceTestWrite(t, filepath.Join(home, "codex-no-rule.fixture"), nil, 0o600)
	}
	saved, savedLate := codexRestartQuiet, restartLateAfter
	codexRestartQuiet = 200 * time.Millisecond
	t.Cleanup(func() { codexRestartQuiet, restartLateAfter = saved, savedLate })
	native := ops.UsageID("codex-thread", grant, codexRestartConversation)
	start := func(name string) string {
		t.Helper()
		session := srv.NewSession(name, "env", "-i", "HOME="+home, "PATH="+binDir+":/usr/bin:/bin", "TERM=xterm-256color", "/bin/bash", "-i")
		srv.WaitFor(session, "$", 5*time.Second)
		srv.SendKeys(session, launcher, "Enter")
		srv.WaitFor(session, "Codex fixture "+running, 5*time.Second)
		_, before := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", name)
		if err := state.RecordHarnessEvent(t.Context(), grant, store.HarnessEvent{ProcessPID: before.process.pid, ProcessBirth: before.process.birth,
			Session: name, Pane: before.pane.ID, Harness: "codex", NativeID: native, Kind: "session_start", Created: before.session.Created.Unix(), At: time.Now()}); err != nil {
			t.Fatal(err)
		}
		return session
	}
	quits := func() int {
		raw, _ := os.ReadFile(filepath.Join(home, "quit.fixture"))
		return strings.Count(string(raw), "\n")
	}
	person, left := start("codex-person"), start("codex-left")
	time.Sleep(300 * time.Millisecond)

	// A person typed the command and did not submit it: nothing of this
	// Worker's is in the editor, the restart waits.
	if lineBreak {
		// In one burst, as a paste: the Enter is a line break.
		srv.SendKeys(person, "/quit", "Enter")
	} else {
		srv.SendKeys(person, "/quit")
	}
	srv.WaitFor(person, "› /quit", 5*time.Second)
	a, _ := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-person")
	if got := withoutWait(maintenanceAfterInstall(t, ex, owner, a)); got.Status != "installed" || maintenanceTestWait != "wait_screen" ||
		!strings.Contains(srv.Capture(person), "› /quit") {
		t.Fatalf("a person's command = %+v (waits for %q), screen:\n%s", got, maintenanceTestWait, srv.Capture(person))
	}

	// The earlier attempt: the command is typed, and its Enter never
	// arrives as one. Codex runs on with the command in its editor and the
	// receipt says "restarting".
	enter := "codex-swallow-quit.fixture"
	if lineBreak {
		enter = "codex-paste-quit.fixture"
	}
	maintenanceTestWrite(t, filepath.Join(home, enter), nil, 0o600)
	a, before := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-left")
	if got := maintenanceAfterInstall(t, ex, owner, a); got.Status != "uncertain" || !strings.Contains(srv.Capture(left), "› /quit") || quits() != 0 {
		t.Fatalf("the swallowed exit command = %+v, screen:\n%s", got, srv.Capture(left))
	}
	if receipt, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID); err != nil || receipt.Phase != "restarting" {
		t.Fatalf("receipt of the swallowed exit command = %+v, %v", receipt, err)
	}
	if err := os.Remove(filepath.Join(home, enter)); err != nil {
		t.Fatal(err)
	}

	// A later attempt for the same selection: the old release still runs,
	// the receipt goes back to "installed", the Worker's own command is
	// taken out of the editor and Codex restarts on the same conversation.
	restartLateAfter = 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			raw, _ := os.ReadFile(filepath.Join(home, "codex-start.fixture"))
			if strings.Contains(string(raw), "resume "+codexRestartConversation+" @"+available) {
				host, _ := ex.monitorHost()
				sessions, _ := host.ListUsageSessions(t.Context())
				for _, s := range sessions {
					if s.Name != "codex-left" {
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
	a.AttemptID, a.Monitor.ExpiresAt = ops.NewUUIDv7(), time.Now().Add(45*time.Second).UnixMilli()
	got := maintenanceAfterInstall(t, ex, owner, a)
	<-done
	if got.Status != "resumed" || got.RunningVersion != available || got.Binding == "" || quits() != 1 {
		raw, _ := os.ReadFile(filepath.Join(home, "codex-start.fixture"))
		t.Fatalf("after the leftover = %+v, /quit submitted %d times, starts %q, screen:\n%s", got, quits(), raw, srv.Capture(left))
	}
	if receipt, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID); err != nil || receipt.Phase != "resumed" || !receipt.Rearmed {
		t.Fatalf("receipt after the restart = %+v, %v", receipt, err)
	}
	// The person's command is still there.
	if !strings.Contains(srv.Capture(person), "› /quit") {
		t.Fatalf("the person's command was touched:\n%s", srv.Capture(person))
	}
}

// A second restart that was not confirmed is only observed, never tried a
// third time. Once per Codex process the Worker sets it back all the same
// when Codex's editor still holds the Worker's own exit command (here with
// the line break of a paste, in the layout without rules, as measured on a
// live session): that try never reached Codex. The command is removed and
// Codex restarts (leftover). With an empty editor nothing changes (empty),
// and a process that was set back that way once stays observed (second).
func TestUsageMaintenanceCodexReopensOwnStuckQuit(t *testing.T) {
	for _, mode := range []string{"leftover", "empty", "second"} {
		t.Run(mode, func(t *testing.T) { codexReopenedQuit(t, mode) })
	}
}

func codexReopenedQuit(t *testing.T, mode string) {
	binary := maintenanceTestBinary(t)
	ex, srv := realExecutor(t)
	workerID, owner, grant, state := maintenanceTestEnrollment(t, ex)
	home := maintenanceFixtureHome(t, "")
	profile, binDir := filepath.Join(home, ".codex"), filepath.Join(home, ".local", "bin")
	const running, available = "0.178.1", "0.179.1"
	_, launcher, triple := writeStandaloneFixture(t, profile, binDir, running, maintenanceFixtureVersion(binary, running))
	fakeCodexStandaloneRelease(t, available, triple, maintenanceFixtureVersion(binary, available))
	for _, f := range []string{".usage-maintenance-fixture", "codex-tui.fixture", "codex-no-rule.fixture", "codex-paste-quit.fixture"} {
		maintenanceTestWrite(t, filepath.Join(home, f), nil, 0o600)
	}
	// The placeholder of a conversation that has had a turn.
	maintenanceTestWrite(t, filepath.Join(home, "codex-placeholder.fixture"), []byte("Ask a follow-up question"), 0o600)
	maintenanceTestWrite(t, filepath.Join(home, "codex-update.fixture"), []byte(available), 0o600)
	saved, savedLate := codexRestartQuiet, restartLateAfter
	codexRestartQuiet = 200 * time.Millisecond
	t.Cleanup(func() { codexRestartQuiet, restartLateAfter = saved, savedLate })
	native := ops.UsageID("codex-thread", grant, codexRestartConversation)
	session := srv.NewSession("codex-stuck", "env", "-i", "HOME="+home, "PATH="+binDir+":/usr/bin:/bin", "TERM=xterm-256color", "/bin/bash", "-i")
	srv.WaitFor(session, "$", 5*time.Second)
	srv.SendKeys(session, launcher, "Enter")
	srv.WaitFor(session, "Codex fixture "+running, 5*time.Second)
	a, before := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-stuck")
	if err := state.RecordHarnessEvent(t.Context(), grant, store.HarnessEvent{ProcessPID: before.process.pid, ProcessBirth: before.process.birth,
		Session: "codex-stuck", Pane: before.pane.ID, Harness: "codex", NativeID: native, Kind: "session_start", Created: before.session.Created.Unix(), At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	quits := func() int {
		raw, _ := os.ReadFile(filepath.Join(home, "quit.fixture"))
		return strings.Count(string(raw), "\n")
	}
	// The exit command is typed and its Enter becomes a line break.
	if got := maintenanceAfterInstall(t, ex, owner, a); got.Status != "uncertain" || quits() != 0 {
		t.Fatalf("the exit command taken as a paste = %+v, screen:\n%s", got, srv.Capture(session))
	}
	if err := os.Remove(filepath.Join(home, "codex-paste-quit.fixture")); err != nil {
		t.Fatal(err)
	}
	// A later look set the receipt back once, and the restart was tried and
	// not confirmed a second time.
	receipt, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID)
	if err != nil || receipt.Phase != "restarting" || receipt.Rearmed {
		t.Fatalf("receipt of the first restart = %+v, %v", receipt, err)
	}
	stuck := receipt
	stuck.Rearmed, stuck.StartedAt = true, time.Now().Add(-time.Hour).UnixNano()
	switch mode {
	case "second":
		stuck.Reopened = stuck.OldBinding
	case "empty":
		// The editor is empty again.
		srv.SendKeys(session, "BSpace", "BSpace", "BSpace", "BSpace", "BSpace", "BSpace")
		srv.WaitFor(session, "? for shortcuts", 5*time.Second)
	}
	if ok, err := state.AdvanceUsageMaintenance(t.Context(), grant, a.Monitor.SessionID, receipt, stuck); err != nil || !ok {
		t.Fatalf("record the second unconfirmed restart: %v", err)
	}
	restartLateAfter = 0
	done, stop := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case <-stop:
				return
			default:
			}
			raw, _ := os.ReadFile(filepath.Join(home, "codex-start.fixture"))
			if strings.Contains(string(raw), "resume "+codexRestartConversation+" @"+available) {
				host, _ := ex.monitorHost()
				sessions, _ := host.ListUsageSessions(t.Context())
				for _, s := range sessions {
					if s.Name != "codex-stuck" {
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
	a.AttemptID, a.Monitor.ExpiresAt = ops.NewUUIDv7(), time.Now().Add(45*time.Second).UnixMilli()
	got := maintenanceAfterInstall(t, ex, owner, a)
	close(stop)
	<-done
	after, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	if mode != "leftover" {
		// Only observed: the receipt stays, nothing is typed or removed.
		if got.Status != "uncertain" || after != stuck || quits() != 0 {
			t.Fatalf("%s = %+v, receipt %+v, /quit submitted %d times", mode, got, after, quits())
		}
		if mode == "second" && !strings.Contains(srv.Capture(session), "› /quit") {
			t.Fatalf("the command was removed although the process was set back before:\n%s", srv.Capture(session))
		}
		return
	}
	if got.Status != "resumed" || got.RunningVersion != available || got.Binding == "" || quits() != 1 {
		raw, _ := os.ReadFile(filepath.Join(home, "codex-start.fixture"))
		t.Fatalf("after the stuck exit command = %+v, /quit submitted %d times, starts %q, screen:\n%s", got, quits(), raw, srv.Capture(session))
	}
	if after.Phase != "resumed" || !after.Rearmed || after.Reopened != stuck.OldBinding {
		t.Fatalf("receipt after the restart = %+v", after)
	}
}
