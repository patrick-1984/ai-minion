//go:build linux && !android

package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

type memHarnessStore struct {
	mu   sync.Mutex
	rows map[string]string
}

func (m *memHarnessStore) HarnessUpdateRecord(_ context.Context, name string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	body, ok := m.rows[name]
	return body, ok, nil
}

func (m *memHarnessStore) SetHarnessUpdateRecord(_ context.Context, name, body string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.rows == nil {
		m.rows = map[string]string{}
	}
	m.rows[name] = body
	return nil
}

func testHarnessUpdater(st harnessUpdateStore, local func() bool) *harnessUpdater {
	u := newHarnessUpdater(st, slog.New(slog.NewTextHandler(io.Discard, nil)), local)
	u.jitter = func(time.Duration) time.Duration { return 0 }
	return u
}

// withHarnessHome points the identification at a private fixture home and
// a chosen environment.
func withHarnessHome(t *testing.T, home string, env ...string) {
	t.Helper()
	saved := harnessUpdateHome
	harnessUpdateHome = func() (string, []byte) { return home, []byte(strings.Join(env, "\x00")) }
	t.Cleanup(func() { harnessUpdateHome = saved })
}

func harnessFixtureStandalone(t *testing.T, binary []byte, release string) (home, root, launcher, triple string) {
	t.Helper()
	home = maintenanceFixtureHome(t, "")
	maintenanceTestWrite(t, filepath.Join(home, ".usage-maintenance-fixture"), nil, 0o600)
	root, launcher, triple = writeStandaloneFixture(t, filepath.Join(home, ".codex"), filepath.Join(home, ".local", "bin"), release,
		maintenanceFixtureVersion(binary, release))
	return home, root, launcher, triple
}

// Refusals first: an installation that is missing, not a standard layout,
// under a network or update policy, or served by a managed background
// server is never handed to an updater.
func TestHarnessUpdatesIdentifyOnlyVerifiedInstallations(t *testing.T) {
	binary := maintenanceTestBinary(t)
	empty := privateMonitorFixtureDir(t)
	withHarnessHome(t, empty)
	for _, inst := range findHarnessInstallations(t.Context()) {
		if !inst.Missing || inst.Launcher != "" {
			t.Fatalf("an empty home has an installation: %+v", inst)
		}
	}
	odd := privateMonitorFixtureDir(t)
	maintenanceTestWrite(t, filepath.Join(odd, ".local", "bin", "codex"), []byte("#!/bin/sh\n"), 0o700)
	maintenanceTestWrite(t, filepath.Join(odd, ".local", "bin", "claude"), []byte("#!/bin/sh\n"), 0o700)
	withHarnessHome(t, odd)
	for _, inst := range findHarnessInstallations(t.Context()) {
		if inst.Skip != ops.HarnessUpdateDetailLayout || inst.Launcher != "" {
			t.Fatalf("a launcher outside a verified layout was accepted: %+v", inst)
		}
	}
	home, _, launcher, _ := harnessFixtureStandalone(t, binary, "0.178.0")
	withHarnessHome(t, home, "HTTPS_PROXY=http://192.0.2.10:3128")
	if inst := findCodexHarnessInstallation(t.Context(), home, []byte("HTTPS_PROXY=http://192.0.2.10:3128")); inst.Skip != ops.HarnessUpdateDetailManaged {
		t.Fatalf("a network policy was not respected: %+v", inst)
	}
	inst := findCodexHarnessInstallation(t.Context(), home, nil)
	if inst.Skip != "" || inst.Kind != "standalone" || inst.Launcher != launcher || inst.Verify == nil {
		t.Fatalf("the standard standalone layout was not identified: %+v", inst)
	}
	for _, e := range inst.Env {
		if k, _, _ := strings.Cut(e, "="); k != "HOME" && k != "PATH" && k != "TERM" && k != "NO_COLOR" && k != "LANG" {
			t.Fatalf("the updater environment carries %s", k)
		}
	}
	maintenanceTestWrite(t, filepath.Join(home, ".codex", "app-server-daemon", "daemon-updater.pid"), []byte("1"), 0o600)
	if inst := findCodexHarnessInstallation(t.Context(), home, nil); inst.Skip != ops.HarnessUpdateDetailServer {
		t.Fatalf("a managed background server was not respected: %+v", inst)
	}
	claudeHome := privateMonitorFixtureDir(t)
	versions := filepath.Join(claudeHome, ".local", "share", "claude", "versions")
	maintenanceTestWrite(t, filepath.Join(versions, "2.1.300"), maintenanceFixtureVersion(binary, "2.1.300"), 0o700)
	if err := os.MkdirAll(filepath.Join(claudeHome, ".local", "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(versions, "2.1.300"), filepath.Join(claudeHome, ".local", "bin", "claude")); err != nil {
		t.Fatal(err)
	}
	if inst := findClaudeHarnessInstallation(t.Context(), claudeHome, nil); inst.Skip != "" || inst.Kind != "native" {
		t.Fatalf("the native Claude layout was not identified: %+v", inst)
	}
	if inst := findClaudeHarnessInstallation(t.Context(), claudeHome, []byte("DISABLE_AUTOUPDATER=1")); inst.Skip != ops.HarnessUpdateDetailManaged {
		t.Fatalf("an update policy was not respected: %+v", inst)
	}
	maintenanceTestWrite(t, filepath.Join(claudeHome, ".claude", "settings.json"), []byte(`{"autoUpdates":false}`), 0o600)
	if inst := findClaudeHarnessInstallation(t.Context(), claudeHome, nil); inst.Skip != ops.HarnessUpdateDetailManaged {
		t.Fatalf("a settings update policy was not respected: %+v", inst)
	}
}

// The scheduled check installs beside running processes of the same
// installation: no running, busy or second process holds it back, and the
// running processes keep their release.
func TestHarnessUpdatesInstallBesideRunningProcesses(t *testing.T) {
	binary := maintenanceTestBinary(t)
	home, root, launcher, triple := harnessFixtureStandalone(t, binary, "0.178.0")
	withHarnessHome(t, home)
	verifier := verifyCodexStandaloneAsset
	verifyCodexStandaloneAsset = func(_ context.Context, version, name string, _ [sha256.Size]byte, file *os.File) bool {
		return file != nil && name == "codex-"+triple && version == "0.179.0"
	}
	t.Cleanup(func() { verifyCodexStandaloneAsset = verifier })
	// Two interactive processes of the installation, one of them "busy"
	// (reading its input), both started from the old release.
	var procs []*exec.Cmd
	for range 2 {
		cmd := exec.CommandContext(t.Context(), launcher)
		cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = in.Close() })
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		procs = append(procs, cmd)
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	}
	oldImage := filepath.Join(root, "releases", "0.178.0-"+triple, "bin", "codex")
	waitImage := func(pid int, want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			image, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "exe"))
			if err == nil && image == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("process %d runs %q, want %q", pid, image, want)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	for _, p := range procs {
		waitImage(p.Process.Pid, oldImage)
	}
	maintenanceTestWrite(t, filepath.Join(home, "codex-update.fixture"), []byte("0.179.0"), 0o600)
	st := &memHarnessStore{}
	u := testHarnessUpdater(st, func() bool { return true })
	u.CheckAll(t.Context())
	status := u.Status(t.Context())
	var codex ops.HarnessUpdateState
	for _, h := range status.Harnesses {
		if h.Name == "codex" {
			codex = h
		}
	}
	if codex.Outcome != ops.HarnessUpdateUpdated || codex.Previous != "0.178.0" || codex.Installed != "0.179.0" || codex.Install != "standalone" ||
		codex.UpdatedAt == nil || status.Validate() != nil {
		t.Fatalf("scheduled check = %+v", status)
	}
	if link, err := os.Readlink(filepath.Join(root, "current")); err != nil || link != filepath.Join(root, "releases", "0.179.0-"+triple) {
		t.Fatalf("the vendor updater did not select the new release: %q", link)
	}
	for _, p := range procs {
		waitImage(p.Process.Pid, oldImage)
	}
	// Nothing newer: the next check is current and keeps the update time.
	u.CheckAll(t.Context())
	for _, h := range u.Status(t.Context()).Harnesses {
		if h.Name == "codex" && (h.Outcome != ops.HarnessUpdateCurrent || h.UpdatedAt == nil || *h.UpdatedAt != *codex.UpdatedAt) {
			t.Fatalf("repeated check = %+v", h)
		}
	}
}

// A failing or hanging updater is reported with its exit status or as a
// timeout, keeps no output and is not retried before the next check.
func TestHarnessUpdatesReportFailureAndTimeout(t *testing.T) {
	binary := maintenanceTestBinary(t)
	home, _, _, _ := harnessFixtureStandalone(t, binary, "0.178.0")
	withHarnessHome(t, home)
	st := &memHarnessStore{}
	u := testHarnessUpdater(st, func() bool { return true })
	maintenanceTestWrite(t, filepath.Join(home, "update-fail.fixture"), nil, 0o600)
	u.CheckAll(t.Context())
	codexState := func() []ops.HarnessUpdateState {
		for _, h := range u.Status(t.Context()).Harnesses {
			if h.Name == "codex" {
				return []ops.HarnessUpdateState{h}
			}
		}
		return nil
	}
	got := codexState()
	if len(got) != 1 || got[0].Outcome != ops.HarnessUpdateFailed || got[0].ExitCode != 7 || got[0].Installed != "0.178.0" {
		t.Fatalf("failed updater = %+v", got)
	}
	if strings.Contains(st.rows["codex"], "failed\n") {
		t.Fatal("updater output reached the record")
	}
	if err := os.Remove(filepath.Join(home, "update-fail.fixture")); err != nil {
		t.Fatal(err)
	}
	maintenanceTestWrite(t, filepath.Join(home, "update-hang.fixture"), nil, 0o600)
	saved := harnessUpdaterDeadline
	harnessUpdaterDeadline = 500 * time.Millisecond
	t.Cleanup(func() { harnessUpdaterDeadline = saved })
	started := time.Now()
	u.CheckAll(t.Context())
	got = codexState()
	if len(got) != 1 || got[0].Outcome != ops.HarnessUpdateTimeout || time.Since(started) > 20*time.Second {
		t.Fatalf("hanging updater = %+v after %v", got, time.Since(started))
	}
}

// The schedule over two simulated days: every 6 hours (with jitter), a
// failing updater is not retried in a loop, and either switch stops it.
func TestHarnessUpdatesScheduleAndSwitches(t *testing.T) {
	type tc struct {
		name           string
		local, hub     bool
		minRuns, max   int
		wantNextOnStop bool
	}
	for _, c := range []tc{
		{"on", true, true, 7, 8, true},
		{"local off", false, true, 0, 0, false},
		{"hub off", true, false, 0, 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			st := &memHarnessStore{}
			var mu sync.Mutex
			clock := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
			start := clock
			u := testHarnessUpdater(st, func() bool { return c.local })
			u.jitter = func(d time.Duration) time.Duration { return d / 2 }
			u.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			u.after = func(d time.Duration) <-chan time.Time {
				mu.Lock()
				clock = clock.Add(d)
				now := clock
				mu.Unlock()
				if now.Sub(start) > 48*time.Hour {
					cancel()
				}
				ch := make(chan time.Time, 1)
				ch <- now
				return ch
			}
			var runs []time.Time
			u.find = func(context.Context) []harnessInstallation {
				return []harnessInstallation{{Name: "codex", Kind: "standalone", Key: "k", Launcher: "/fixture/codex"}}
			}
			u.version = func(context.Context, harnessInstallation) string { return "0.178.0" }
			u.update = func(context.Context, harnessInstallation) harnessUpdaterRun {
				runs = append(runs, u.now())
				return harnessUpdaterRun{Started: true, Exit: 1}
			}
			if err := u.SetHub(t.Context(), c.hub); err != nil {
				t.Fatal(err)
			}
			u.Run(ctx)
			if len(runs) < c.minRuns || len(runs) > c.max {
				t.Fatalf("%d updater runs in two days, want %d to %d", len(runs), c.minRuns, c.max)
			}
			for i := 1; i < len(runs); i++ {
				if gap := runs[i].Sub(runs[i-1]); gap < harnessUpdateInterval-harnessUpdateJitter {
					t.Fatalf("a failed check was retried after %v", gap)
				}
			}
			if len(runs) > 0 && runs[0].Sub(start) < harnessUpdateFirstCheck {
				t.Fatal("the first check ran right at start")
			}
			status := u.Status(t.Context())
			if status.Enabled != (c.local && c.hub) || (status.NextCheckAt != nil) != c.wantNextOnStop || status.Validate() != nil {
				t.Fatalf("status = %+v", status)
			}
		})
	}
}

// Only the current owner's Hub scheduler on the authenticated link sets the
// Hub's switch; every other caller is refused and changes nothing.
func TestHarnessUpdatesOpRefusesOtherCallers(t *testing.T) {
	ex, _ := realExecutor(t)
	workerID, owner, _, st := maintenanceTestEnrollment(t, ex)
	u := testHarnessUpdater(st, func() bool { return true })
	ex.Handle(ops.OpHarnessUpdates, func(ctx context.Context, rq Request) (any, error) { return ex.harnessUpdatesOp(ctx, rq, u) })
	args := ops.HarnessUpdatesArgs{WorkerID: workerID, HubEnabled: false}
	raw, _ := json.Marshal(args)
	rq := Request{Op: ops.OpHarnessUpdates, Origin: &proto.Origin{Kind: proto.OriginUser, UserID: owner},
		Actions: []ops.Action{ops.ActionOperate}, TargetWorkerID: workerID, Args: raw}
	link := context.WithValue(t.Context(), usageMaintenanceLinkKey{}, usageMaintenanceLink{ctx: t.Context()})
	for name, call := range map[string]func() error{
		"no link": func() error { _, err := ex.harnessUpdatesOp(t.Context(), rq, u); return err },
		"another user": func() error {
			other := rq
			other.Origin = &proto.Origin{Kind: proto.OriginUser, UserID: ops.NewUUIDv7()}
			_, err := ex.harnessUpdatesOp(link, other, u)
			return err
		},
		"another worker": func() error {
			other := rq
			other.Args, _ = json.Marshal(ops.HarnessUpdatesArgs{WorkerID: ops.NewUUIDv7()})
			other.TargetWorkerID = ""
			_, err := ex.harnessUpdatesOp(link, other, u)
			return err
		},
		"act as": func() error {
			other := rq
			other.Origin = &proto.Origin{Kind: proto.OriginUser, UserID: owner, ActorID: ops.NewUUIDv7()}
			_, err := ex.harnessUpdatesOp(link, other, u)
			return err
		},
	} {
		if err := call(); err == nil {
			t.Fatalf("%s: the Hub switch was accepted", name)
		}
		if !u.hubEnabled(t.Context()) {
			t.Fatalf("%s: a refused call changed the Hub switch", name)
		}
	}
	got, err := ex.harnessUpdatesOp(link, rq, u)
	if err != nil || got.HubEnabled || got.Enabled || got.NextCheckAt != nil || got.Validate() != nil {
		t.Fatalf("owner's scheduler = %+v, %v", got, err)
	}
}

// The scheduled check in a terminal: a Codex with an attached client, a
// second Codex with a draft in its editor (busy for input) and an ordinary
// unmanaged session all keep running untouched while the update installs.
// The scheduled check never types: the screens stay as they were.
func TestHarnessUpdatesScheduledInstallTypesNothing(t *testing.T) {
	binary := maintenanceTestBinary(t)
	_, srv := realExecutor(t)
	home, root, launcher, triple := harnessFixtureStandalone(t, binary, "0.178.0")
	withHarnessHome(t, home)
	maintenanceTestWrite(t, filepath.Join(home, "codex-tui.fixture"), nil, 0o600)
	maintenanceTestWrite(t, filepath.Join(home, "codex-update.fixture"), []byte("0.179.0"), 0o600)
	verifier := verifyCodexStandaloneAsset
	verifyCodexStandaloneAsset = func(_ context.Context, version, name string, _ [sha256.Size]byte, file *os.File) bool {
		return file != nil && name == "codex-"+triple
	}
	t.Cleanup(func() { verifyCodexStandaloneAsset = verifier })
	env := []string{"env", "-i", "HOME=" + home, "PATH=" + filepath.Dir(launcher) + ":/usr/bin:/bin", "TERM=xterm-256color"}
	attached := srv.NewSession("attached", append(env, launcher)...)
	busy := srv.NewSession("busy", append(env, launcher)...)
	for _, s := range []string{attached, busy} {
		srv.WaitFor(s, "Codex fixture 0.178.0", 5*time.Second)
	}
	srv.AttachControlClient("attached")
	srv.SendKeys(busy, "half a prompt")
	srv.WaitFor(busy, "› half a prompt", 5*time.Second)
	before := map[string]string{attached: srv.Capture(attached), busy: srv.Capture(busy)}
	u := testHarnessUpdater(&memHarnessStore{}, func() bool { return true })
	u.CheckAll(t.Context())
	var codex ops.HarnessUpdateState
	for _, h := range u.Status(t.Context()).Harnesses {
		if h.Name == "codex" {
			codex = h
		}
	}
	if codex.Outcome != ops.HarnessUpdateUpdated || codex.Installed != "0.179.0" {
		t.Fatalf("scheduled check = %+v", codex)
	}
	if link, err := os.Readlink(filepath.Join(root, "current")); err != nil || link != filepath.Join(root, "releases", "0.179.0-"+triple) {
		t.Fatalf("not installed: %q", link)
	}
	time.Sleep(200 * time.Millisecond)
	for target, screen := range before {
		if now := srv.Capture(target); now != screen {
			t.Fatalf("the scheduled check changed %s:\n%s\nwas:\n%s", target, now, screen)
		}
	}
	for _, f := range []string{"quit.fixture", "prompt.fixture"} {
		if _, err := os.Stat(filepath.Join(home, f)); err == nil {
			t.Fatalf("input reached a session (%s)", f)
		}
	}
}

// Claude Code: the native launcher's own updater installs a new version
// beside the running one; the Worker counts it as updated only when the
// installed binary matches the published release checksum.
func TestHarnessUpdatesClaudeVendorUpdater(t *testing.T) {
	binary := maintenanceTestBinary(t)
	home := maintenanceFixtureHome(t, "")
	maintenanceTestWrite(t, filepath.Join(home, ".usage-maintenance-fixture"), nil, 0o600)
	versions := filepath.Join(home, ".local", "share", "claude", "versions")
	maintenanceTestWrite(t, filepath.Join(versions, "2.1.300"), maintenanceFixtureVersion(binary, "2.1.300"), 0o700)
	if err := os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(versions, "2.1.300"), filepath.Join(home, ".local", "bin", "claude")); err != nil {
		t.Fatal(err)
	}
	withHarnessHome(t, home)
	maintenanceTestWrite(t, filepath.Join(home, "claude-update.fixture"), []byte("2.1.400"), 0o600)
	published := sha256.Sum256(maintenanceFixtureVersion(binary, "2.1.400"))
	platform := "linux-x64"
	if strings.Contains(codexArchTriple(), "aarch64") {
		platform = "linux-arm64"
	}
	maintenanceTestClient(t, func(req *http.Request) (string, bool) {
		if req.URL.String() != claudeReleaseOrigin+"2.1.400/manifest.json" {
			return "", false
		}
		return `{"version":"2.1.400","platforms":{"` + platform + `":{"checksum":"` + hex.EncodeToString(published[:]) + `"}}}`, true
	})
	u := testHarnessUpdater(&memHarnessStore{}, func() bool { return true })
	u.CheckAll(t.Context())
	var claude ops.HarnessUpdateState
	for _, h := range u.Status(t.Context()).Harnesses {
		if h.Name == "claude" {
			claude = h
		}
	}
	if claude.Outcome != ops.HarnessUpdateUpdated || claude.Previous != "2.1.300" || claude.Installed != "2.1.400" || claude.Install != "native" {
		t.Fatalf("claude check = %+v", claude)
	}
	if env, err := os.ReadFile(filepath.Join(home, "update-env.fixture")); err != nil || string(env) != "HOME,LANG,NO_COLOR,PATH,TERM\n" {
		t.Fatalf("the updater got the environment %q, %v", env, err)
	}
	if _, err := os.Stat(filepath.Join(versions, "2.1.300")); err != nil {
		t.Fatal("the previous version was removed")
	}
}

// Review fixes of the scheduler: a pinned standalone Codex is skipped, a
// switch turned off while a check waits for the running updater stops it
// before the updater starts, an interrupted sweep records no completed
// check, and a canceled, unstartable or failed run is told apart.
func TestHarnessUpdatesPinnedQueuedInterruptedOutcomes(t *testing.T) {
	binary := maintenanceTestBinary(t)
	home, root, _, _ := harnessFixtureStandalone(t, binary, "0.178.0")
	withHarnessHome(t, home)
	if err := os.Remove(filepath.Join(root, codexUpdateMarker)); err != nil {
		t.Fatal(err)
	}
	if inst := findCodexHarnessInstallation(t.Context(), home, nil); inst.Skip != ops.HarnessUpdateDetailPinned {
		t.Fatalf("a pinned installation = %+v", inst)
	}
	pinned := testHarnessUpdater(&memHarnessStore{}, func() bool { return true })
	pinned.CheckAll(t.Context())
	if _, err := os.Stat(filepath.Join(home, "update.fixture")); err == nil {
		t.Fatal("the updater ran on a pinned installation")
	}

	// Off while queued.
	on := atomic.Bool{}
	on.Store(true)
	queued := testHarnessUpdater(&memHarnessStore{}, on.Load)
	queued.find = func(context.Context) []harnessInstallation {
		return []harnessInstallation{{Name: "codex", Kind: "standalone", Key: "k", Launcher: "/fixture/codex"}}
	}
	queued.version = func(context.Context, harnessInstallation) string { return "0.178.0" }
	var runs atomic.Int32
	queued.update = func(context.Context, harnessInstallation) harnessUpdaterRun {
		runs.Add(1)
		return harnessUpdaterRun{Started: true}
	}
	queued.sem <- struct{}{} // another updater is running
	done := make(chan struct{})
	go func() { defer close(done); queued.CheckAll(t.Context()) }()
	time.Sleep(100 * time.Millisecond)
	on.Store(false)
	<-queued.sem
	<-done
	if runs.Load() != 0 {
		t.Fatal("a check queued before the switch went off still ran the updater")
	}

	// A monitor's request does not wait behind the running updater, where
	// it would start after the owner withdrew the monitor: it starts nothing
	// and says that an updater runs. The next request, which only a current
	// selection makes, runs at once.
	on.Store(true)
	inst := queued.find(t.Context())[0]
	selected := atomic.Bool{}
	selected.Store(true)
	settled := func() bool {
		for deadline := time.Now().Add(5 * time.Second); !queued.idle("k"); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				return false
			}
		}
		return true
	}
	allowed := func(context.Context) bool { return selected.Load() }
	queued.sem <- struct{}{} // another updater is running
	if !queued.Request(inst, false, func(context.Context) bool { return true }) {
		t.Fatal("a request behind a running updater did not say that one runs")
	}
	<-queued.sem // the owner withdrew the monitor meanwhile; no pass follows
	time.Sleep(100 * time.Millisecond)
	if !settled() || runs.Load() != 0 {
		t.Fatalf("a request behind another updater ran it %d times afterwards", runs.Load())
	}
	// Withdrawn between the request and the updater: nothing runs, and the
	// selection's return does not wait for the gap between two runs.
	selected.Store(false)
	if !queued.Request(inst, false, allowed) || !settled() || runs.Load() != 0 {
		t.Fatalf("a withdrawn request ran the updater %d times", runs.Load())
	}
	selected.Store(true)
	if !queued.Request(inst, false, allowed) || !settled() || runs.Load() != 1 {
		t.Fatalf("the request of a current selection ran the updater %d times", runs.Load())
	}
	if queued.Request(inst, false, allowed) || runs.Load() != 1 {
		t.Fatal("a second request within the gap ran the updater")
	}
	// The scheduled check, enabled by itself, still waits for its turn.
	queued.sem <- struct{}{}
	done = make(chan struct{})
	go func() { defer close(done); queued.CheckAll(t.Context()) }()
	time.Sleep(50 * time.Millisecond)
	<-queued.sem
	<-done
	if runs.Load() != 2 {
		t.Fatalf("the scheduled check behind another updater ran it %d times", runs.Load()-1)
	}

	// An interrupted sweep: canceled between two harnesses.
	st := &memHarnessStore{}
	sweep := testHarnessUpdater(st, func() bool { return true })
	ctx, cancel := context.WithCancel(t.Context())
	sweep.find = func(context.Context) []harnessInstallation {
		return []harnessInstallation{{Name: "claude", Kind: "native", Key: "a", Launcher: "/fixture/claude"},
			{Name: "codex", Kind: "standalone", Key: "b", Launcher: "/fixture/codex"}}
	}
	sweep.version = func(context.Context, harnessInstallation) string { return "1.0.0" }
	sweep.update = func(_ context.Context, inst harnessInstallation) harnessUpdaterRun {
		if inst.Name == "codex" {
			t.Error("the sweep went on after cancel")
		}
		cancel()
		return harnessUpdaterRun{Started: true}
	}
	if sweep.CheckAll(ctx) {
		t.Fatal("an interrupted sweep reported completion")
	}
	// The same through the schedule: Run starts the sweep, the sweep is
	// canceled after the first harness, nothing is recorded as completed.
	ctx, cancel = context.WithCancel(t.Context())
	t.Cleanup(cancel)
	var clockMu sync.Mutex
	clock := time.Now()
	sweep.now = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return clock }
	sweep.after = func(d time.Duration) <-chan time.Time {
		clockMu.Lock()
		clock = clock.Add(d)
		clockMu.Unlock()
		ch := make(chan time.Time, 1)
		ch <- time.Now()
		return ch
	}
	sweep.Run(ctx)
	if _, found := st.rows["schedule"]; found {
		t.Fatal("an interrupted sweep recorded a completed check")
	}

	// Outcomes of the runner.
	canceled, stop := context.WithCancel(t.Context())
	stop()
	script := filepath.Join(home, "fail-update")
	maintenanceTestWrite(t, script, []byte("#!/bin/sh\nexit 4\n"), 0o700)
	if r := runHarnessUpdater(canceled, harnessInstallation{Launcher: script, Dir: home}); !r.Canceled {
		t.Fatalf("canceled run = %+v", r)
	}
	if r := runHarnessUpdater(t.Context(), harnessInstallation{Launcher: filepath.Join(home, "missing"), Dir: home}); r.Started || r.Canceled {
		t.Fatalf("unstartable run = %+v", r)
	}
	if r := runHarnessUpdater(t.Context(), harnessInstallation{Launcher: script, Dir: home, Env: []string{"PATH=/usr/bin:/bin"}}); !r.Started || r.Exit != 4 {
		t.Fatalf("failed run = %+v", r)
	}
}
