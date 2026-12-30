//go:build linux && !android

package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/testutil/tmuxtest"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
	"github.com/patrick-1984/ai-minion/internal/worker/term/tmux"
)

const (
	maintenanceClaudeOld = "2.1.321"
	maintenanceClaudeNew = "2.1.322"
	maintenanceCodexOld  = "0.121.0"
	maintenanceCodexNew  = "0.122.0"
)

type maintenanceReleaseTransport func(*http.Request) (string, bool)

func (f maintenanceReleaseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body, ok := f(req)
	status := http.StatusOK
	if !ok {
		status = http.StatusNotFound
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
}

func maintenanceTestClient(t *testing.T, handler maintenanceReleaseTransport) {
	t.Helper()
	old := maintenanceReleaseClient
	maintenanceReleaseClient = &http.Client{Transport: handler}
	t.Cleanup(func() { maintenanceReleaseClient = old })
}

const maintenanceFixtureService = `0::/system.slice/system-minion\x2dworker.slice/minion-worker@fixture.service`

// A private tmux socket inherits the test runner's cgroup. Model only
// the group of the test Worker, its private synthetic executables and
// its deliberately launched foreground CLI. All real UID, process,
// filesystem, policy, account and terminal checks still run.
func maintenanceFixtureHome(t *testing.T, client string) string {
	t.Helper()
	home := privateMonitorFixtureDir(t)
	original := maintenanceProcessGroup
	t.Cleanup(func() { maintenanceProcessGroup = original })
	maintenanceProcessGroup = func(dir *os.File) (string, bool) {
		exe, err := os.Readlink(filepath.Join(dir.Name(), "exe"))
		if err == nil && (dir.Name() == filepath.Join(procRoot, fmt.Sprint(os.Getpid())) ||
			strings.HasPrefix(exe, home+"/") || client != "" && exe == client) {
			return maintenanceFixtureService, true
		}
		return original(dir)
	}
	return home
}

func TestUsageMaintenanceWorkerService(t *testing.T) {
	const service = maintenanceFixtureService
	const direct = "0::/system.slice/minion-worker@engineer-01.service"
	for _, tc := range []struct {
		name, target, worker string
		want                 bool
	}{
		{"template slice", service, service, true},
		{"direct", direct, direct, true},
		{"another worker", service, direct, false},
		{"unrelated service", "0::/system.slice/hosted-compute-agent.service", "0::/system.slice/hosted-compute-agent.service", false},
		{"nested", direct + "/child", direct + "/child", false},
		{"child service", direct + "/sub.service", direct + "/sub.service", false},
		{"empty user", "0::/system.slice/minion-worker@.service", "0::/system.slice/minion-worker@.service", false},
		{"unavailable", "", "", false},
		{"unknown controller", "1:cpu:/system.slice/minion-worker@fixture.service", "1:cpu:/system.slice/minion-worker@fixture.service", false},
		{"extra hierarchy", direct + "\n1:cpu:/", direct + "\n1:cpu:/", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if sameWorkerService(tc.target, tc.worker) != tc.want {
				t.Fatal("wrong service boundary")
			}
		})
	}
	// The service match never overrides a protected launch or unreadable
	// evidence. All cases here are refusals, even on an unsupported host.
	self := openOwnedProc(os.Getpid())
	if self == nil {
		t.Fatal("cannot read test process")
	}
	defer func() { _ = self.Close() }()
	saved := maintenanceProcessGroup
	t.Cleanup(func() { maintenanceProcessGroup = saved })
	for _, group := range []string{"", "0::/system.slice/other.service", "0::/system.slice/minion-worker@inference.service",
		"0::/system.slice/minion-worker@coder.service", "0::/system.slice/minion-worker@vllm.service"} {
		maintenanceProcessGroup = func(*os.File) (string, bool) { return group, group != "" }
		if !protectedHarnessProcess(self, nil) {
			t.Fatal("protected service admitted")
		}
	}
	maintenanceProcessGroup = func(*os.File) (string, bool) { return service, true }
	for _, key := range []string{"CODER_AGENT_ID", "CODE_SERVER_CONFIG", "CLAUDE_CODE_ENTRYPOINT", "WSL_DISTRO_NAME", "CODEX_THREAD_ID", "AI_WORKBENCH_SESSION"} {
		if !protectedHarnessProcess(self, []byte(key+"=fixture\x00")) {
			t.Fatalf("protected launch %s admitted", key)
		}
	}
}

func maintenanceTestBinary(t *testing.T) []byte {
	t.Helper()
	if os.Geteuid() == 0 || runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("requires an unprivileged user and a supported native harness architecture")
	}
	path := filepath.Join(t.TempDir(), "fake-harness")
	out, err := exec.CommandContext(t.Context(), "go", "build", "-o", path, "./testdata/usage-maintenance/main.go").CombinedOutput()
	if err != nil {
		t.Fatalf("build synthetic harness: %v\n%s", err, out)
	}
	binary, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return binary
}

func maintenanceFixtureVersion(binary []byte, version string) []byte {
	return append(bytes.Clone(binary), "\nfixture-release="+version+"\n"...)
}

func maintenanceTestWrite(t *testing.T, path string, body []byte, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, perm); err != nil {
		t.Fatal(err)
	}
}

func maintenanceTestEnrollment(t *testing.T, ex *Executor) (string, string, string, *store.Store) {
	t.Helper()
	st := ex.state.(*store.Store)
	workerID, owner := ops.NewUUIDv7(), ops.NewUUIDv7()
	ex.policy.SetWorkerID(workerID)
	ex.policy.SetOwnerID(owner)
	ctx := t.Context()
	if err := st.SaveEnrollment(ctx, store.Enrollment{HubPub: bytes.Repeat([]byte{1}, 32), WorkerID: workerID, Owner: "owner", OwnerID: owner}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateWelcome(ctx, store.WelcomeInfo{WorkerID: workerID, Owner: "owner", OwnerID: owner, UsagePolicy: ops.UsageVersion}); err != nil {
		t.Fatal(err)
	}
	grant, err := st.UsageMonitorGrantID(ctx, workerID, owner)
	if err != nil || grant == "" {
		t.Fatalf("maintenance enrollment: %v", err)
	}
	ex.registerUsageMaintenance()
	if !slices.Contains(ex.Features(), proto.FeatureUsageMaintenanceV1) {
		t.Skip("requires guarded tmux monitor writes")
	}
	return workerID, owner, grant, st
}

func maintenanceTestTarget(t *testing.T, ex *Executor, workerID, harness, provider, name string) (ops.UsageMaintenanceArgs, monitorSession) {
	t.Helper()
	host, ok := ex.monitorHost()
	if !ok {
		t.Fatal("private tmux does not report monitor sessions")
	}
	sessions, err := host.ListUsageSessions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sessions {
		if s.Name != name {
			continue
		}
		pane, active := s.ActivePane()
		if !active {
			t.Fatal("synthetic harness pane missing")
		}
		pid := agentdetect.New().ForegroundPID(t.Context(), pane.Ref.PID, harness)
		p, reason := readMonitorProcess(harness, pid)
		if reason != "" {
			t.Fatalf("synthetic foreground process is not attributed: %s (%d)", reason, pid)
		}
		acct, _ := subscriptionAccount(provider, nativeAccount{AccountID: "fixture-" + harness}, time.Now().UnixMilli())
		return ops.UsageMaintenanceArgs{Target: ops.Target{WorkerID: workerID, SessionName: s.Name}, Revision: ops.NewUUIDv7(), AttemptID: ops.NewUUIDv7(),
			Monitor: ops.UsageMonitorTarget{Name: s.Name, SessionID: ops.UsageID("hub-session", workerID, usageHostSessionID(s)),
				Binding: p.binding(s, pane.Ref, harness), Harness: harness, AccountID: acct.ID, Provider: provider,
				AuthMode: "subscription", ExpiresAt: time.Now().Add(45 * time.Second).UnixMilli()}}, monitorSession{session: s, pane: pane.Ref, process: p}
	}
	t.Fatal("private tmux session missing")
	return ops.UsageMaintenanceArgs{}, monitorSession{}
}

func maintenanceTestCall(t *testing.T, ex *Executor, owner string, a ops.UsageMaintenanceArgs) ops.UsageMaintenanceResult {
	t.Helper()
	stream := maintenanceTestStream(t.Context(), t, ex, owner, a)
	if got := stream.types(t); !slices.Equal(got, []string{proto.TypeOpResult}) {
		t.Fatalf("maintenance did not return a result: %v", stream.errorFrame(t).Code)
	}
	var frame OpResultFrame
	if json.Unmarshal(stream.frame(0), &frame) != nil {
		t.Fatal("invalid maintenance result frame")
	}
	var result ops.UsageMaintenanceResult
	if json.Unmarshal(frame.Result, &result) != nil || result.Validate() != nil {
		t.Fatal("invalid maintenance result")
	}
	return result
}

// maintenanceTestStream serves one request over a Hub link that ends with ctx.
func maintenanceTestStream(ctx context.Context, t *testing.T, ex *Executor, owner string, a ops.UsageMaintenanceArgs) *fakeOpStream {
	t.Helper()
	server, err := NewOpServer(OpServerConfig{Executor: ex, Policy: ex.policy})
	if err != nil {
		t.Fatal(err)
	}
	access := policymap.Map{Serial: 1, WorkerID: a.Target.WorkerID, IssuedAt: time.Now().UnixMilli(),
		Users: []policymap.User{{UserID: owner, Name: "fixture-owner", Actions: []ops.Action{ops.ActionOperate}}}}
	link := linkFrom(mapLink(t, access))
	link.Welcome = HubWelcome{WorkerID: a.Target.WorkerID, OwnerID: owner}
	stream := newFakeOpStream(t, map[string]any{"type": proto.TypeOpRequest, "op": ops.OpUsageMaintenance,
		"origin": proto.Origin{Kind: proto.OriginUser, UserID: owner}, "actions": []ops.Action{ops.ActionOperate}, "args": a})
	server.ServeStream(withLink(ctx, link), stream)
	return stream
}

// maintenanceAfterInstall repeats a maintenance call while the vendor
// updater it asked for runs in the background (busy), as the Hub's next
// passes would.
func maintenanceAfterInstall(t *testing.T, ex *Executor, owner string, a ops.UsageMaintenanceArgs) ops.UsageMaintenanceResult {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		got := maintenanceTestCall(t, ex, owner, a)
		if got.Status != "busy" || time.Now().After(deadline) {
			return got
		}
		time.Sleep(100 * time.Millisecond)
		a.AttemptID = ops.NewUUIDv7()
		a.Monitor.ExpiresAt = time.Now().Add(45 * time.Second).UnixMilli()
	}
}

func maintenanceTestRequest(t *testing.T, owner string, a ops.UsageMaintenanceArgs) Request {
	t.Helper()
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	return Request{Op: ops.OpUsageMaintenance, Origin: &proto.Origin{Kind: proto.OriginUser, UserID: owner},
		Actions: []ops.Action{ops.ActionOperate}, TargetWorkerID: a.Target.WorkerID, Args: raw}
}

func TestUsageMaintenanceWireRefusesIndirectCallers(t *testing.T) {
	o := newLegacyOriginEnv(t, "owner-workers")
	o.ex.Handle(ops.OpUsageMaintenance, func(context.Context, Request) (any, error) {
		t.Fatal("an indirect maintenance stream reached the operation handler")
		return nil, nil
	})
	approved := &Link{Welcome: HubWelcome{WorkerID: selfWorker, OwnerID: ownerA}}
	for _, tc := range []struct {
		name   string
		origin proto.Origin
		link   *Link
		proof  any
	}{
		{name: "owner without a live enrollment", origin: proto.Origin{Kind: proto.OriginUser, UserID: ownerA}},
		{name: "another user", origin: proto.Origin{Kind: proto.OriginUser, UserID: ownerB}, link: approved},
		{name: "act as owner", origin: proto.Origin{Kind: proto.OriginUser, UserID: ownerA, ActorID: ownerB}, link: approved},
		{name: "owner API key", origin: proto.Origin{Kind: proto.OriginAPIKey, UserID: ownerA, KeyID: "test-key"}, link: approved},
		{name: "source Worker", origin: *workerOrigin(peerWorker, "peer-fingerprint", ownerA), link: approved},
		{name: "pending Worker", origin: proto.Origin{Kind: proto.OriginUser, UserID: ownerA}, link: &Link{Welcome: HubWelcome{WorkerID: selfWorker, OwnerID: ownerA, Pending: true}}},
		{name: "caller proof", origin: proto.Origin{Kind: proto.OriginUser, UserID: ownerA}, link: approved, proof: map[string]any{"op": ops.OpUsageMaintenance}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame := map[string]any{"type": proto.TypeOpRequest, "op": ops.OpUsageMaintenance, "origin": tc.origin,
				"actions": []ops.Action{ops.ActionOperate}, "args": map[string]any{}}
			if tc.proof != nil {
				frame["caller"] = tc.proof
			}
			stream := newFakeOpStream(t, frame)
			o.srv.ServeStream(withLink(t.Context(), tc.link), stream)
			if got := stream.errorFrame(t).Code; got != proto.CodeForbidden {
				t.Fatalf("indirect maintenance result = %s", got)
			}
		})
	}
}

// The shells of the fixtures have small profiles.
func init() { harnessRestartExit, harnessShellReady = 5*time.Second, 4*time.Second }

type usageMaintenanceTestHost struct {
	*tmux.Host
	beforeRestart func()
	afterRestart  func()
	// eventsAfterRestart stands in for the lifecycle hooks of the restarted
	// process. It runs beside the caller, which holds the store's write
	// lock until the restart keys are delivered: like a real hook, its
	// writes land once the lock is free. The test waits on events.
	eventsAfterRestart func()
	events             sync.WaitGroup
}

func (h *usageMaintenanceTestHost) RestartUsageMonitor(ctx context.Context, p term.PaneRef, sid string, cursor ops.Cursor, row string, offerRow int, offer string) error {
	if h.beforeRestart != nil {
		h.beforeRestart()
	}
	err := h.Host.RestartUsageMonitor(ctx, p, sid, cursor, row, offerRow, offer)
	if err == nil && h.afterRestart != nil {
		h.afterRestart()
	}
	if record := h.eventsAfterRestart; err == nil && record != nil {
		h.events.Go(record)
	}
	return err
}

// The keys that are bound to a session name go through the same hooks.
func (h *usageMaintenanceTestHost) RestartUsageMonitorNamed(ctx context.Context, p term.PaneRef, sid, name string, cursor ops.Cursor, row string, offerRow int, offer string) error {
	if h.beforeRestart != nil {
		h.beforeRestart()
	}
	err := h.Host.RestartUsageMonitorNamed(ctx, p, sid, name, cursor, row, offerRow, offer)
	if err == nil && h.afterRestart != nil {
		h.afterRestart()
	}
	if record := h.eventsAfterRestart; err == nil && record != nil {
		h.events.Go(record)
	}
	return err
}

func (h *usageMaintenanceTestHost) ExitUsageMonitor(ctx context.Context, p term.PaneRef, sid, name string, cursor ops.Cursor, row string) error {
	if h.beforeRestart != nil {
		h.beforeRestart()
	}
	return h.Host.ExitUsageMonitor(ctx, p, sid, name, cursor, row)
}

// maintenanceTestClaudeConversation writes what Claude Code keeps of a used
// conversation: its record of the process that holds it and the transcript
// under the profile's projects directory for the process's directory.
func maintenanceTestClaudeConversation(t *testing.T, p monitorProcess, id string) {
	t.Helper()
	_, started, _ := cutLast(p.birth, ":")
	maintenanceTestWrite(t, filepath.Join(p.profile, "sessions", fmt.Sprint(p.pid)+".json"),
		fmt.Appendf(nil, `{"pid":%d,"sessionId":%q,"procStart":%q,"version":%q,"status":"idle"}`, p.pid, id, started, maintenanceClaudeOld), 0o600)
	maintenanceTestWrite(t, filepath.Join(p.profile, "projects", claudeProjectDir(procCwd(p.pid)), id+".jsonl"), []byte("{}\n"), 0o600)
}

func TestUsageMaintenanceClaudeLaunchArgs(t *testing.T) {
	const thread = "f1643221-937d-4479-a6c5-ec9f3a5cc00b"
	if got, ok := parseClaudeMaintenanceArgs([]string{"claude", "--model", "opus[1m]"}); !ok || got.model != "opus[1m]" {
		t.Fatal("supported long context alias refused")
	}
	for _, option := range []string{"--continue", "-c"} {
		if got, ok := parseClaudeMaintenanceArgs([]string{"claude", option, "--model", "opus"}); !ok || !got.continueRecent || got.model != "opus" {
			t.Fatalf("continue option %s was refused: %+v", option, got)
		}
	}
	want := claudeMaintenanceArgs{model: "claude-opus-5-5", effort: "xhigh", resume: thread}
	for _, args := range [][]string{
		{"claude", "--model", "claude-opus-5-5", "--effort=xhigh", "--resume", thread},
		{"claude", "-r=" + thread, "--effort", "xhigh", "--model=claude-opus-5-5"},
	} {
		if got, ok := parseClaudeMaintenanceArgs(args); !ok || got != want {
			t.Fatalf("known launch options = %+v, %t", got, ok)
		}
	}
	// The command line Claude Code 2.1.353 gave itself at /restart, as
	// measured: ten words, with the options it adds.
	measured := []string{"/home/example/.local/bin/claude", "--resume", thread, "--settings", "/opt/example/claude-settings.json",
		"--model", "haiku", "--effort", "medium", "--permission-mode", "auto"}
	if got, ok := parseClaudeMaintenanceArgs(measured); !ok || got != (claudeMaintenanceArgs{model: "haiku", effort: "medium", resume: thread,
		settings: "/opt/example/claude-settings.json", permissionMode: "auto"}) {
		t.Fatalf("the measured restart command line = %+v, %t", got, ok)
	}
	for _, mode := range []string{"default", "manual", "acceptEdits", "auto"} {
		if got, ok := parseClaudeMaintenanceArgs([]string{"claude", "--permission-mode=" + mode}); !ok || got.permissionMode != mode {
			t.Errorf("start mode %s refused", mode)
		}
	}
	// The same policy before and after that restart: the options Claude
	// Code adds or changes are not part of it, the settings file is.
	home := maintenanceFixtureHome(t, "")
	policy := func(args ...string) string {
		t.Helper()
		launch, ok := parseClaudeMaintenanceArgs(append([]string{"claude"}, args...))
		if !ok {
			t.Fatalf("launch %v refused", args)
		}
		m := claudeMaintenanceProcess{home: home, profile: filepath.Join(home, ".claude"), cwd: home, launch: launch, startupSettings: "{}"}
		if !m.readPolicy([]byte("HOME=" + home + "\x00PATH=/usr/bin\x00")) {
			t.Fatal("policy unreadable")
		}
		return m.policy
	}
	before := policy("--model", "opus", "--effort", "medium", "--settings", "/opt/example/claude-settings.json", "--resume", thread)
	if after := policy(measured[1:]...); after != before {
		t.Fatal("the options Claude Code adds at /restart changed the policy")
	}
	if policy("--settings", "/opt/other/claude-settings.json", "--resume", thread) == before || policy("--resume", thread) == before {
		t.Fatal("another settings file left the policy unchanged")
	}
	for _, args := range [][]string{
		{"claude", "--model", "opus", "--model", "sonnet"},
		{"claude", "--effort=high", "--effort=auto"},
		{"claude", "--resume", thread, "-r", thread},
		{"claude", "--model", "--dangerously-skip-permissions"},
		{"claude", "--model=provider/opus"},
		{"claude", "--effort=high\n--settings"},
		{"claude", "--settings="},
		{"claude", "--settings", `{"ultracode":true}`, "--settings", `{"ultracode":true}`},
		{"claude", "--model", "opus", "--", "/restart"},
		{"claude", "--resume", "conversation title"},
		{"claude", "--continue=1"},
		{"claude", "--continue", "-c"},
		{"claude", "--continue", "--resume", thread},
		{"claude", "--resume", thread, "--continue"},
		{"claude", "--permission-mode", "bypassPermissions"},
		{"claude", "--permission-mode", "dontAsk"},
		{"claude", "--permission-mode", "plan"},
		{"claude", "--permission-mode", "Auto"},
		{"claude", "--permission-mode="},
		{"claude", "--permission-mode", "auto", "--permission-mode", "auto"},
		{"claude", "--resume", thread, "--settings", "/opt/example/claude-settings.json", "--model", "haiku", "--effort", "medium", "--permission-mode", "auto", "--model"},
	} {
		if _, ok := parseClaudeMaintenanceArgs(args); ok {
			t.Errorf("unverified launch options were accepted: %v", args)
		}
	}
}

func TestUsageMaintenanceClaudeStartupSettings(t *testing.T) {
	for _, tc := range []struct {
		name, data     string
		packaged, want bool
	}{
		{"inline ultracode", `{"ultracode":true}`, false, true},
		{"packaged hooks", `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"/usr/bin/true"}]}]}}`, true, true},
		{"inline hooks", `{"hooks":{}}`, false, false},
		{"inline environment", `{"ultracode":true,"env":{"HTTPS_PROXY":"example.invalid"}}`, false, false},
		{"packaged permission override", `{"hooks":{},"permissions":{"defaultMode":"bypassPermissions"}}`, true, false},
		{"packaged update override", `{"hooks":{},"autoUpdatesChannel":"stable"}`, true, false},
		{"duplicate", `{"ultracode":true,"ultracode":true}`, false, false},
		{"wrong case", `{"UltraCode":true}`, false, false},
		{"bad hook shape", `{"hooks":[]}`, true, false},
		{"trailing object", `{"ultracode":true}{}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if claudeStartupSettingsAllowed([]byte(tc.data), tc.packaged) != tc.want {
				t.Fatalf("startup settings acceptance differs from %v", tc.want)
			}
		})
	}
	userFile := filepath.Join(t.TempDir(), "claude-settings.json")
	maintenanceTestWrite(t, userFile, []byte(`{"ultracode":true}`), 0o600)
	if _, ok := claudeStartupSettings(userFile); ok {
		t.Fatal("accepted an arbitrary user settings file")
	}
	launch, ok := parseClaudeMaintenanceArgs([]string{"claude", "--effort=ultracode", `--settings={"ultracode":true}`})
	if !ok || launch.effort != "ultracode" || launch.settings != `{"ultracode":true}` {
		t.Fatalf("startup model options = %+v, %t", launch, ok)
	}
}

func TestUsageMaintenanceClaudeDisablePolicy(t *testing.T) {
	for _, tc := range []struct {
		entry   string
		blocked bool
	}{
		{"DISABLE_AUTOUPDATER=0", false},
		{"DISABLE_UPDATES=false", false},
		{"DISABLE_NONESSENTIAL_TRAFFIC=FaLsE", false},
		{"DISABLE_NONESSENTIAL_TRAFFIC=1", true},
		{"DISABLE_AUTOUPDATER=off", true},
		{"DISABLE_UPDATES=true", true},
		{"CLAUDE_CODE_SKIP_UPDATE_CHECK=false", true},
		{"HTTPS_PROXY=false", true},
		{"SSL_CERT_FILE=0", true},
	} {
		if maintenanceEnvironmentBlocked([]byte(tc.entry+"\x00"), true) != tc.blocked {
			t.Errorf("launch policy entry %s has the wrong disposition", tc.entry)
		}
	}
	if !maintenancePolicyRestricted([]byte("DISABLE_UPDATES=0\x00")) {
		t.Fatal("Claude boolean interpretation leaked into another harness")
	}
	m := claudeMaintenanceProcess{}
	if !m.checkSettings([]byte(`{"env":{"DISABLE_UPDATES":"false"}}`), false) ||
		m.checkSettings([]byte(`{"env":{"DISABLE_UPDATES":"true"}}`), false) {
		t.Fatal("profile policy disagrees with Claude disable-flag semantics")
	}
}

func TestUsageMaintenanceClaudeDataHome(t *testing.T) {
	home, profile := t.TempDir(), t.TempDir()
	localData, profileData := filepath.Join(home, "data"), filepath.Join(profile, "data")
	for _, path := range []string{localData, profileData} {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(home, "redirected")
	if err := os.Symlink(profileData, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, configured string
		want             string
		allowed          bool
	}{
		{"unset", "HOME=" + home, "", true},
		{"within home", "XDG_DATA_HOME=" + localData, localData, true},
		{"within separate profile", "XDG_DATA_HOME=" + profileData, profileData, true},
		{"explicit empty", "XDG_DATA_HOME=", "", false},
		{"relative", "XDG_DATA_HOME=local-data", "", false},
		{"unrelated", "XDG_DATA_HOME=" + t.TempDir(), "", false},
		{"symlink", "XDG_DATA_HOME=" + link, "", false},
		{"duplicate", "XDG_DATA_HOME=" + localData + "\x00XDG_DATA_HOME=" + profileData, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := claudeMaintenanceDataHome([]byte(tc.configured+"\x00"), home, profile)
			if ok != tc.allowed || got != tc.want {
				t.Fatalf("data home accepted = %t with expected path = %t", ok, got == tc.want)
			}
		})
	}
}

func TestUsageMaintenanceClaudeNativeTmux(t *testing.T) {
	binary := maintenanceTestBinary(t)
	old, newer := maintenanceFixtureVersion(binary, maintenanceClaudeOld), maintenanceFixtureVersion(binary, maintenanceClaudeNew)
	const externalWrapper = `#!/bin/sh
exec "$HOME/.local/bin/claude" "$@"
`
	const customLauncher = `#!/bin/bash
exec -a "$0" "$XDG_DATA_HOME/claude/versions/` + maintenanceClaudeOld + `" "$@"
`
	refusals := map[string]string{
		"private_child_no_job_control": "launch_config",
		"private_child_unknown_flag":   "launch_config",
		"private_child_protected":      "protected",
		"private_workbench_inference":  "protected",
		"private_workbench_other_unit": "protected",
		"private_workbench_proxy":      "managed",
		"private_xdg_custom_launcher":  "installer_layout",
		"private_xdg_other_home":       "launch_config",
		"private_xdg_relative":         "launch_config",
		"private_copied_launcher":      "installer_layout",
		"manager_disabled":             "managed",
		"process_updates_disabled":     "managed",
		"process_proxy_policy":         "managed",
	}
	for _, tc := range []struct{ name, channel, wanted string }{
		{"resumed", maintenanceClaudeNew, "resumed"},
		{"private", maintenanceClaudeNew, "resumed"},
		{"private_draft", maintenanceClaudeNew, "installed"},
		{"private_wrong_account", maintenanceClaudeNew, "changed"},
		{"private_child", maintenanceClaudeNew, "resumed"},
		{"private_child_no_job_control", maintenanceClaudeNew, "unsupported"},
		{"private_child_unknown_flag", maintenanceClaudeNew, "unsupported"},
		{"private_child_protected", maintenanceClaudeNew, "unsupported"},
		{"private_child_exited_before_keys", maintenanceClaudeNew, "installed"},
		// Claude Code's own /restart chooses the model and effort options
		// of the new command line: they are not compared.
		{"private_child_lost_model", maintenanceClaudeNew, "resumed"},
		{"private_child_wrong_resume", maintenanceClaudeNew, "uncertain"},
		{"private_workbench_nested", maintenanceClaudeNew, "resumed"},
		{"private_workbench_draft", maintenanceClaudeNew, "installed"},
		{"private_workbench_inference", maintenanceClaudeNew, "unsupported"},
		{"private_workbench_other_unit", maintenanceClaudeNew, "unsupported"},
		{"private_workbench_proxy", maintenanceClaudeNew, "unsupported"},
		{"private_xdg_native", maintenanceClaudeNew, "resumed"},
		{"private_xdg_exec_wrapper", maintenanceClaudeNew, "resumed"},
		{"private_xdg_custom_launcher", maintenanceClaudeNew, "unsupported"},
		{"private_xdg_unverified_running", maintenanceClaudeNew, "unavailable"},
		{"private_xdg_unverified_installed", maintenanceClaudeNew, "uncertain"},
		{"private_xdg_other_home", maintenanceClaudeNew, "unsupported"},
		{"private_xdg_relative", maintenanceClaudeNew, "unsupported"},
		{"private_shared_installed", maintenanceClaudeNew, "resumed"},
		{"private_copied_launcher", maintenanceClaudeNew, "unsupported"},
		{"no_offer", maintenanceClaudeNew, "installed"},
		{"draft", maintenanceClaudeNew, "installed"},
		{"late_attachment", maintenanceClaudeNew, "installed"},
		{"second_consumer", maintenanceClaudeNew, "busy"},
		{"manager_disabled", maintenanceClaudeNew, "unsupported"},
		{"process_updates_disabled", maintenanceClaudeNew, "unsupported"},
		{"process_proxy_policy", maintenanceClaudeNew, "unsupported"},
		{"lost_install_receipt", maintenanceClaudeNew, "uncertain"},
		{"lost_install_receipt_older_channel", "2.1.320", "uncertain"},
		{"lost_restart_receipt", maintenanceClaudeNew, "uncertain"},
		{"wrong_conversation", maintenanceClaudeNew, "uncertain"},
		{"wrong_account", maintenanceClaudeNew, "changed"},
		{"same_release", maintenanceClaudeOld, "current"},
		{"older_channel", "2.1.320", "current"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			maintenanceTestClient(t, func(req *http.Request) (string, bool) {
				if !strings.HasPrefix(req.URL.String(), claudeReleaseOrigin) {
					t.Error("unexpected release request")
					return "", false
				}
				platform := "linux-x64"
				if runtime.GOARCH == "arm64" {
					platform = "linux-arm64"
				}
				if strings.HasSuffix(req.URL.Path, "/latest") {
					return tc.channel + "\n", true
				}
				for v, data := range map[string][]byte{maintenanceClaudeOld: old, maintenanceClaudeNew: newer} {
					if strings.HasSuffix(req.URL.Path, "/"+v+"/manifest.json") {
						if tc.name == "private_xdg_unverified_running" && v == maintenanceClaudeOld {
							data = newer
						}
						return fmt.Sprintf(`{"version":%q,"platforms":{%q:{"checksum":%q}}}`, v, platform, fmt.Sprintf("%x", sha256.Sum256(data))), true
					}
				}
				return "", false
			})
			var host *usageMaintenanceTestHost
			ex, srv := realExecutorWith(t, func(_ *tmuxtest.Server, h term.SessionHost) term.SessionHost {
				host = &usageMaintenanceTestHost{Host: h.(*tmux.Host)}
				return host
			})
			workerID, owner, grant, state := maintenanceTestEnrollment(t, ex)
			home := maintenanceFixtureHome(t, "")
			workbench := strings.HasPrefix(tc.name, "private_workbench_")
			if workbench {
				group := "0::/coder"
				switch tc.name {
				case "private_workbench_inference":
					group = "0::/coder/inference"
				case "private_workbench_other_unit":
					group = "0::/system.slice/coder-agent.service"
				}
				originalGroup := maintenanceProcessGroup
				t.Cleanup(func() { maintenanceProcessGroup = originalGroup })
				maintenanceProcessGroup = func(dir *os.File) (string, bool) {
					if current, ok := originalGroup(dir); !ok || current != maintenanceFixtureService {
						return current, ok
					}
					return group, true
				}
			}
			profile := filepath.Join(home, ".claude")
			launcher := filepath.Join(home, ".local", "bin", "claude")
			dataHome := filepath.Join(home, ".local", "share")
			if strings.HasPrefix(tc.name, "private_xdg_") && tc.name != "private_xdg_other_home" && tc.name != "private_xdg_relative" {
				profile, dataHome = filepath.Join(home, "isolated-profile"), filepath.Join(home, "local-data")
				maintenanceTestWrite(t, filepath.Join(home, "claude-profile.fixture"), []byte(profile), 0o600)
			}
			installed := filepath.Join(dataHome, "claude", "versions", maintenanceClaudeOld)
			settings := `{"statusLine":{"command":"minion _claude-export"}}`
			if tc.name == "manager_disabled" {
				settings = `{"statusLine":{"command":"minion _claude-export"},"autoUpdates":false}`
			}
			maintenanceTestWrite(t, filepath.Join(profile, "settings.json"), []byte(settings), 0o600)
			maintenanceTestWrite(t, filepath.Join(profile, ".credentials.json"), []byte("{}"), 0o600)
			maintenanceTestWrite(t, filepath.Join(home, ".usage-maintenance-fixture"), nil, 0o600)
			if tc.name != "no_offer" {
				maintenanceTestWrite(t, filepath.Join(home, "offer.fixture"), nil, 0o600)
			}
			if tc.name == "draft" || tc.name == "private_draft" || tc.name == "private_workbench_draft" {
				maintenanceTestWrite(t, filepath.Join(home, "draft.fixture"), []byte("unsent fixture draft"), 0o600)
			}
			if tc.name == "private_child_lost_model" {
				maintenanceTestWrite(t, filepath.Join(home, "lost-model.fixture"), nil, 0o600)
			}
			if tc.name == "private_child_wrong_resume" {
				maintenanceTestWrite(t, filepath.Join(home, "wrong-resume.fixture"), nil, 0o600)
			}
			artifact := newer
			if tc.name == "private_xdg_unverified_installed" {
				artifact = old
			}
			maintenanceTestWrite(t, filepath.Join(home, "fixture-artifacts", maintenanceClaudeNew), artifact, 0o700)
			maintenanceTestWrite(t, installed, old, 0o700)
			if err := os.MkdirAll(filepath.Dir(launcher), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(installed, launcher); err != nil {
				t.Fatal(err)
			}
			if tc.name == "private_copied_launcher" {
				if err := os.Remove(launcher); err != nil {
					t.Fatal(err)
				}
				maintenanceTestWrite(t, launcher, old, 0o700)
			}
			if tc.name == "private_xdg_custom_launcher" {
				if err := os.Remove(launcher); err != nil {
					t.Fatal(err)
				}
				maintenanceTestWrite(t, launcher, []byte(customLauncher), 0o700)
			}
			t.Setenv("PATH", filepath.Dir(launcher)+string(os.PathListSeparator)+os.Getenv("PATH"))
			start := launcher
			if tc.name == "private_xdg_exec_wrapper" {
				start = filepath.Join(home, "profile-bin", "start-claude")
				maintenanceTestWrite(t, start, []byte(externalWrapper), 0o700)
			}
			args := []string{"env", "-i", "HOME=" + home, "PATH=/usr/bin:/bin", "TERM=xterm-256color", "/bin/sh", "-c", `cd "$HOME" && exec "$@"`, "maintenance-fixture", start}
			if strings.HasPrefix(tc.name, "private_child") {
				args[5] = "/bin/bash"
				args[7] = `set -m; cd "$HOME" && "$@"; exit $?`
				args = append(args, "--model", "opus", "--effort=medium")
			}
			if workbench {
				args[5] = "/bin/bash"
				args[7] = `cd "$HOME" && /bin/bash --noprofile --norc -ic '"$@"; exit $?' fixture-shell "$@"; exit $?`
				args = append(args, "--model", "opus", "--effort=medium")
				args = slices.Insert(args, 2, "CODER_SYNTHETIC_GUARD=1", "AI_WORKBENCH_SESSION=fixture")
			}
			switch tc.name {
			case "private_xdg_native", "private_xdg_exec_wrapper", "private_xdg_custom_launcher",
				"private_xdg_unverified_running", "private_xdg_unverified_installed":
				args = slices.Insert(args, 2, "XDG_DATA_HOME="+dataHome, "CLAUDE_CONFIG_DIR="+profile)
			case "private_xdg_other_home":
				args = slices.Insert(args, 2, "XDG_DATA_HOME="+maintenanceFixtureHome(t, ""))
			case "private_xdg_relative":
				args = slices.Insert(args, 2, "XDG_DATA_HOME=local-data")
			case "private_child_no_job_control":
				args[7] = `cd "$HOME" && "$@"; exit $?`
			case "private_child_unknown_flag":
				args = append(args, "--settings", `{"ultracode":true,"permissions":{"defaultMode":"bypassPermissions"}}`)
			case "private_child_protected":
				args = slices.Insert(args, 2, "CODER_SYNTHETIC_GUARD=1", "CLAUDE_CODE_ENTRYPOINT=sdk")
			case "private_workbench_nested":
				args = append(args, "--continue", "--settings", `{"ultracode":true}`)
				args = slices.Insert(args, 2, "DISABLE_AUTOUPDATER=0")
			case "private_child_exited_before_keys":
				args[7] = `set -m; cd "$HOME" && "$@"; exec /bin/bash --noprofile --norc -i`
			case "process_updates_disabled":
				args = slices.Insert(args, 2, "DISABLE_UPDATES=1")
			case "process_proxy_policy", "private_workbench_proxy":
				args = slices.Insert(args, 2, "https_proxy=http://proxy.example.invalid:3012")
			}
			selected := srv.NewSession("maintenance", args...)
			srv.WaitFor(selected, "Claude fixture "+maintenanceClaudeOld, 5*time.Second)
			var other string
			if tc.name == "second_consumer" || tc.name == "private_shared_installed" {
				peerProfile := t.TempDir()
				peerArgs := slices.Insert(slices.Clone(args), 2, "CLAUDE_CONFIG_DIR="+peerProfile)
				other = srv.NewSession("other", peerArgs...)
				srv.WaitFor(other, "Claude fixture "+maintenanceClaudeOld, 5*time.Second)
			}
			if tc.name == "private_shared_installed" {
				ready := filepath.Join(filepath.Dir(installed), maintenanceClaudeNew)
				maintenanceTestWrite(t, ready, newer, 0o700)
				if err := os.Symlink(ready, launcher+".next"); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(launcher+".next", launcher); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "late_attachment" {
				host.beforeRestart = func() {
					srv.AttachControlClient("maintenance")
					deadline := time.Now().Add(2 * time.Second)
					for time.Now().Before(deadline) {
						out, err := srv.Tmux("display-message", "-p", "-t", selected, "#{session_attached}")
						if err == nil && strings.TrimSpace(string(out)) == "1" {
							return
						}
						time.Sleep(10 * time.Millisecond)
					}
					t.Fatal("late private control client never attached")
				}
			}
			a, current := maintenanceTestTarget(t, ex, workerID, "claude", "Anthropic", "maintenance")
			if tc.name == "private_child_exited_before_keys" {
				host.beforeRestart = func() {
					p, err := os.FindProcess(current.process.pid)
					if err != nil {
						t.Fatal(err)
					}
					if err := p.Signal(syscall.SIGTERM); err != nil {
						t.Fatal(err)
					}
					eventually(t, func() bool {
						out, err := srv.Tmux("display-message", "-p", "-t", selected, "#{pane_current_command}")
						return err == nil && strings.TrimSpace(string(out)) == "bash"
					})
				}
			}
			private := strings.HasPrefix(tc.name, "private")
			if private {
				if err := state.SaveShare(store.ShareSelection{Mode: store.ShareSelect}); err != nil {
					t.Fatal(err)
				}
				if ok, err := ex.Policy().Shared(t.Context(), a.Monitor.Name); err != nil || ok {
					t.Fatal("private session is shared")
				}
			}
			if tc.name == "wrong_account" || tc.name == "private_wrong_account" {
				a.Monitor.AccountID = ops.UsageID("another fixture account")
			}
			if strings.HasPrefix(tc.name, "lost_install_receipt") || tc.name == "lost_restart_receipt" {
				phase := "installing"
				if tc.name == "lost_restart_receipt" {
					phase = "restarting"
				}
				inFlight := store.UsageMaintenanceReceipt{Revision: a.Revision, Attempt: ops.NewUUIDv7(), OldBinding: a.Monitor.Binding,
					Phase: phase, Running: maintenanceClaudeOld, Available: maintenanceClaudeNew, StartedAt: time.Now().UnixNano()}
				ok, err := state.AdvanceUsageMaintenance(t.Context(), grant, a.Monitor.SessionID, store.UsageMaintenanceReceipt{}, inFlight)
				if err != nil || !ok {
					t.Fatalf("record missing acknowledgement: %v", err)
				}
			}
			writeEvents := func(p monitorSession, thread string, sessionStart bool) {
				t.Helper()
				kinds := []string{"turn_succeeded", "heartbeat"}
				if sessionStart {
					kinds = append([]string{"session_start"}, kinds...)
				}
				for _, kind := range kinds {
					event := store.HarnessEvent{Harness: "claude", Session: p.session.Name, Pane: p.pane.ID, Created: p.session.Created.Unix(),
						ProcessPID: p.process.pid, ProcessBirth: p.process.birth, NativeID: ops.UsageID("claude-state-session", grant, thread), At: time.Now(), Kind: kind}
					if kind == "turn_succeeded" {
						event.Registry, event.SchedulesKnown = map[string]string{}, true
					}
					if err := state.RecordHarnessEvent(t.Context(), grant, event); err != nil {
						t.Fatal(err)
					}
				}
			}
			const thread = "f1643221-937d-4479-a6c5-ec9f3a5cc00b"
			// An older live session can still provide fresh conversation and
			// idle evidence when its initial startup event has aged out.
			// Claude Code's own record of the process and the transcript of
			// the conversation it holds: without them nothing is restarted.
			maintenanceTestClaudeConversation(t, current.process, thread)
			writeEvents(current, thread, false)
			host.eventsAfterRestart = func() {
				srv.WaitFor(selected, "Claude fixture "+maintenanceClaudeNew, 5*time.Second)
				_, resumed := maintenanceTestTarget(t, ex, workerID, "claude", "Anthropic", "maintenance")
				if tc.name == "wrong_conversation" {
					writeEvents(resumed, "different synthetic conversation", true)
					return
				}
				writeEvents(resumed, thread, true)
			}
			// Direct owner claims and an actor using the owner's identity do
			// not carry the authenticated scheduler link.
			rq := maintenanceTestRequest(t, owner, a)
			if _, err := ex.Execute(t.Context(), rq); err == nil {
				t.Fatal("direct request executed without a scheduler link")
			}
			if tc.name == "private" {
				// Legacy links cannot independently recheck the access map.
				ctx := context.WithValue(t.Context(), usageMaintenanceLinkKey{}, usageMaintenanceLink{ctx: t.Context()})
				raw, err := ex.Execute(ctx, rq)
				var refused ops.UsageMaintenanceResult
				if err != nil || json.Unmarshal(raw, &refused) != nil || refused.Status != "not_shared" {
					t.Fatalf("private maintenance without an access map: %+v %v", refused, err)
				}
			}
			got := maintenanceTestCall(t, ex, owner, a)
			host.events.Wait()
			if tc.name == "no_offer" && got.Reason != "wait_start_shape" {
				// Not a pane whose start could run it again: it waits for
				// Claude Code's own offer, and says which kind of start it is.
				t.Fatalf("a pane without the restart offer waits for %q", got.Reason)
			}
			if got.Status != tc.wanted || got.Detail != refusals[tc.name] {
				t.Fatalf("result = %+v, want %s %s", got, tc.wanted, refusals[tc.name])
			}
			if private {
				if ok, err := ex.Policy().Shared(t.Context(), a.Monitor.Name); err != nil || ok {
					t.Fatal("maintenance opened the console")
				}
				if err := ex.checkPolicy(t.Context(), a.Target, true); err == nil {
					t.Fatal("ordinary console write became authorized")
				}
			}
			if got.Status == "resumed" {
				if got.Binding != a.Monitor.Binding || got.RunningVersion != maintenanceClaudeNew || got.AvailableVersion != maintenanceClaudeNew {
					t.Fatalf("resume changed the attested process in an exec-preserved pane: %+v", got)
				}
				if again := maintenanceTestCall(t, ex, owner, a); again != got {
					t.Fatalf("replayed result = %+v, want %+v", again, got)
				}
				state, verified := ex.inspectMonitor(t.Context(), workerID, a.Monitor)
				if (state != "ready" && (!private || state != "not_shared")) || !verified {
					t.Fatalf("ordinary monitor check after resume: %s %t", state, verified)
				}
			}
			if tc.name == "wrong_conversation" {
				a.AttemptID = ops.NewUUIDv7()
				if again := maintenanceTestCall(t, ex, owner, a); again.Status != "uncertain" || again.Binding != "" {
					t.Fatalf("an unrelated conversation acquired a binding: %+v", again)
				}
			}
			if other != "" {
				srv.WaitFor(other, "Claude fixture "+maintenanceClaudeOld, 5*time.Second)
			}
			if tc.name == "private_workbench_draft" {
				srv.WaitFor(selected, "unsent fixture draft", 5*time.Second)
			}
			attemptedRestart := got.Status == "resumed" || tc.name == "wrong_conversation" ||
				tc.name == "private_child_lost_model" || tc.name == "private_child_wrong_resume"
			assertMaintenanceFixtureFile(t, filepath.Join(home, "restart.fixture"), attemptedRestart, "/restart\n")
			assertMaintenanceFixtureFile(t, filepath.Join(home, "install.fixture"),
				tc.name == "private_xdg_unverified_installed" || tc.name != "private_shared_installed" && (attemptedRestart || got.Status == "installed"),
				maintenanceClaudeNew+"\n")
			switch tc.name {
			case "private_xdg_custom_launcher":
				assertMaintenanceFixtureFile(t, launcher, true, customLauncher)
			case "private_xdg_exec_wrapper":
				assertMaintenanceFixtureFile(t, start, true, externalWrapper)
			}
		})
	}
}

func TestUsageMaintenanceClaudeSharedWorkbenchTmux(t *testing.T) {
	binary := maintenanceTestBinary(t)
	old, newer := maintenanceFixtureVersion(binary, maintenanceClaudeOld), maintenanceFixtureVersion(binary, maintenanceClaudeNew)
	for _, tc := range []struct{ name, status, detail string }{
		{"adopt_with_foreground_wrapper", "resumed", ""},
		{"adopt_only_selected", "resumed", ""},
		{"foreign_profile_link", "unsupported", "installer_layout"},
		{"bad_artifact_digest", "unavailable", ""},
		{"stable_peer", "unsupported", "managed"},
		{"disabled_peer", "unsupported", "managed"},
		{"pinned_peer", "unsupported", "managed"},
		{"proxy_peer", "unsupported", "managed"},
		{"policy_changes_during_download", "busy", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			platform := "linux-x64"
			if runtime.GOARCH == "arm64" {
				platform = "linux-arm64"
			}
			downloads := 0
			var onDownload func()
			maintenanceTestClient(t, func(req *http.Request) (string, bool) {
				path, ok := strings.CutPrefix(req.URL.String(), claudeReleaseOrigin)
				if !ok {
					t.Error("unexpected release request")
					return "", false
				}
				switch path {
				case "latest":
					return maintenanceClaudeNew + "\n", true
				case maintenanceClaudeNew + "/" + platform + "/claude":
					downloads++
					if onDownload != nil {
						onDownload()
					}
					if tc.name == "bad_artifact_digest" {
						return string(old), true
					}
					return string(newer), true
				}
				for v, data := range map[string][]byte{maintenanceClaudeOld: old, maintenanceClaudeNew: newer} {
					if path == v+"/manifest.json" {
						return fmt.Sprintf(`{"version":%q,"platforms":{%q:{"checksum":%q}}}`, v, platform, fmt.Sprintf("%x", sha256.Sum256(data))), true
					}
				}
				return "", false
			})
			var host *usageMaintenanceTestHost
			ex, srv := realExecutorWith(t, func(_ *tmuxtest.Server, h term.SessionHost) term.SessionHost {
				host = &usageMaintenanceTestHost{Host: h.(*tmux.Host)}
				return host
			})
			workerID, owner, grant, state := maintenanceTestEnrollment(t, ex)
			if err := state.SaveShare(store.ShareSelection{Mode: store.ShareSelect}); err != nil {
				t.Fatal(err)
			}
			common := maintenanceFixtureHome(t, "")
			t.Setenv("HOME", common)
			originalGroup := maintenanceProcessGroup
			t.Cleanup(func() { maintenanceProcessGroup = originalGroup })
			maintenanceProcessGroup = func(dir *os.File) (string, bool) {
				if group, ok := originalGroup(dir); !ok || group != maintenanceFixtureService {
					return group, ok
				}
				return "0::/user.slice/session-fixture.scope", true
			}
			commonBin := filepath.Join(common, ".local", "bin", "claude")
			versions := filepath.Join(common, ".local", "share", "claude", "versions")
			oldPath, newPath := filepath.Join(versions, maintenanceClaudeOld), filepath.Join(versions, maintenanceClaudeNew)
			maintenanceTestWrite(t, oldPath, old, 0o700)
			oldInode, err := os.Stat(oldPath)
			if err != nil {
				t.Fatal(err)
			}

			link := func(path, target string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			}
			link(commonBin, oldPath)
			wrapper := filepath.Join(common, ".local", "share", "ai-workbench", "bin", "claude")
			maintenanceTestWrite(t, wrapper, []byte("#!/bin/bash\n\"$HOME/.local/bin/claude\" \"$@\"; exit $?\n"), 0o700)
			type sessionFixture struct {
				account, pane, home, launcher, target string
				start                                 monitorSession
			}
			var pair []sessionFixture
			for _, name := range []string{"first", "second"} {
				home := filepath.Join(common, ".local", "share", "homes", name)
				account := "fixture-claude-" + name
				settings := `{"statusLine":{"command":"minion _claude-export"}}`
				if name == "second" {
					switch tc.name {
					case "stable_peer":
						settings = `{"autoUpdatesChannel":"stable"}`
					case "disabled_peer":
						settings = `{"autoUpdates":false}`
					case "pinned_peer":
						settings = `{"minimumVersion":"2.1.321"}`
					}
				}
				maintenanceTestWrite(t, filepath.Join(home, ".claude", "settings.json"), []byte(settings), 0o600)
				maintenanceTestWrite(t, filepath.Join(home, ".claude", ".credentials.json"), []byte("{}"), 0o600)
				maintenanceTestWrite(t, filepath.Join(home, ".usage-maintenance-fixture"), nil, 0o600)
				maintenanceTestWrite(t, filepath.Join(home, "claude-account.fixture"), []byte(account), 0o600)
				maintenanceTestWrite(t, filepath.Join(home, "offer.fixture"), nil, 0o600)
				launcher, target := filepath.Join(home, ".local", "bin", "claude"), commonBin
				if name == "first" && tc.name == "foreign_profile_link" {
					target = filepath.Join(common, "other", "claude")
					link(target, commonBin)
				}
				link(launcher, target)
				args := []string{"env", "-i", "HOME=" + home, "PATH=/usr/bin:/bin", "TERM=xterm-256color", "CODER_SYNTHETIC_GUARD=1", "/bin/bash"}
				if name == "second" && tc.name == "proxy_peer" {
					args = slices.Insert(args, 2, "HTTPS_PROXY=http://proxy.example.invalid:3012")
				}
				if tc.name == "adopt_with_foreground_wrapper" {
					args = append(args, wrapper)
					if name == "second" {
						maintenanceTestWrite(t, filepath.Join(home, "draft.fixture"), []byte("unsubmitted sibling draft"), 0o600)
					}
				} else {
					args = append(args, "-c", `set -m; "$@"; exit $?`, "fixture-shell", launcher)
				}
				pane := srv.NewSession(name, args...)
				srv.WaitFor(pane, "Claude fixture "+maintenanceClaudeOld, 5*time.Second)
				_, process := maintenanceTestTarget(t, ex, workerID, "claude", "Anthropic", name)
				pair = append(pair, sessionFixture{account, pane, home, launcher, target, process})
			}
			if pair[0].start.process.pid == pair[1].start.process.pid || pair[0].start.process.profile == pair[1].start.process.profile {
				t.Fatal("fixtures do not have separate processes and profiles")
			}
			if tc.name == "policy_changes_during_download" {
				onDownload = func() {
					maintenanceTestWrite(t, filepath.Join(pair[1].home, ".claude", "settings.json"), []byte(`{"autoUpdatesChannel":"stable"}`), 0o600)
				}
			}
			writeEvents := func(p monitorSession, sessionStart bool) {
				t.Helper()
				kinds := []string{"turn_succeeded", "heartbeat"}
				if sessionStart {
					kinds = append([]string{"session_start"}, kinds...)
				}
				for _, kind := range kinds {
					ev := store.HarnessEvent{Harness: "claude", Session: p.session.Name, Pane: p.pane.ID, Created: p.session.Created.Unix(),
						ProcessPID: p.process.pid, ProcessBirth: p.process.birth, At: time.Now(), Kind: kind,
						NativeID: ops.UsageID("claude-state-session", grant, "f1643221-937d-4479-a6c5-ec9f3a5cc00b")}
					if kind == "turn_succeeded" {
						ev.Registry, ev.SchedulesKnown = map[string]string{}, true
					}
					if err := state.RecordHarnessEvent(t.Context(), grant, ev); err != nil {
						t.Fatal(err)
					}
				}
			}
			maintain := func(p sessionFixture) ops.UsageMaintenanceResult {
				t.Helper()
				a, process := maintenanceTestTarget(t, ex, workerID, "claude", "Anthropic", p.start.session.Name)
				account, _ := subscriptionAccount("Anthropic", nativeAccount{AccountID: p.account}, time.Now().UnixMilli())
				a.Monitor.AccountID = account.ID
				maintenanceTestClaudeConversation(t, process.process, "f1643221-937d-4479-a6c5-ec9f3a5cc00b")
				writeEvents(process, false)
				host.eventsAfterRestart = func() {
					srv.WaitFor(p.pane, "Claude fixture "+maintenanceClaudeNew, 5*time.Second)
					_, next := maintenanceTestTarget(t, ex, workerID, "claude", "Anthropic", p.start.session.Name)
					writeEvents(next, true)
				}
				defer host.events.Wait()
				return maintenanceTestCall(t, ex, owner, a)
			}
			if got := maintain(pair[0]); got.Status != tc.status || got.Detail != tc.detail {
				t.Fatalf("first profile result = %+v, want %s %s", got, tc.status, tc.detail)
			}
			for _, p := range pair {
				if got, err := os.Readlink(p.launcher); err != nil || got != p.target {
					t.Fatalf("profile launcher changed: %q, %v", got, err)
				}
				assertMaintenanceFixtureFile(t, filepath.Join(p.home, "install.fixture"), false, "")
				assertMaintenanceFixtureFile(t, filepath.Join(p.home, ".claude", ".credentials.json"), true, "{}")
			}
			assertMaintenanceFixtureFile(t, filepath.Join(pair[0].home, "restart.fixture"), tc.status == "resumed", "/restart\n")
			assertMaintenanceFixtureFile(t, filepath.Join(pair[1].home, "restart.fixture"), false, "")
			_, sibling := maintenanceTestTarget(t, ex, workerID, "claude", "Anthropic", "second")
			siblingFile, err := os.Stat(filepath.Join(procRoot, fmt.Sprint(sibling.process.pid), "exe"))
			if err != nil || sibling.process != pair[1].start.process || !os.SameFile(siblingFile, oldInode) {
				t.Fatalf("the unselected sibling changed runtime identity or executable: %v", err)
			}
			if tc.name == "adopt_with_foreground_wrapper" {
				srv.WaitFor(pair[1].pane, "unsubmitted sibling draft", 5*time.Second)
			}
			if tc.name == "adopt_with_foreground_wrapper" {
				// It says what it waits for, with the draft untouched.
				if got := maintain(pair[1]); got.Status != "installed" || got.Reason != "wait_screen" {
					t.Fatalf("second profile with a draft = %+v", got)
				}
				assertMaintenanceFixtureFile(t, filepath.Join(pair[1].home, "restart.fixture"), false, "")
			} else if tc.status == "resumed" {
				if got := maintain(pair[1]); got.Status != "resumed" {
					t.Fatalf("second profile could not adopt the staged release: %+v", got)
				}
				assertMaintenanceFixtureFile(t, filepath.Join(pair[1].home, "restart.fixture"), true, "/restart\n")
			}
			wantLink, wantDownloads := oldPath, 0
			if tc.status == "installed" || tc.status == "resumed" {
				wantLink, wantDownloads = newPath, 1
			} else if tc.name == "bad_artifact_digest" || tc.name == "policy_changes_during_download" {
				wantDownloads = 1
			}
			if got, err := os.Readlink(commonBin); err != nil || got != wantLink || downloads != wantDownloads {
				t.Fatalf("common launcher = %q, downloads = %d, want %q and %d: %v", got, downloads, wantLink, wantDownloads, err)
			}
			assertMaintenanceFixtureFile(t, newPath, wantLink == newPath || tc.name == "policy_changes_during_download", string(newer))
			if info, err := os.Stat(oldPath); err != nil || !os.SameFile(info, oldInode) {
				t.Fatalf("the previous release was removed or replaced: %v", err)
			}
		})
	}
}

func assertMaintenanceFixtureFile(t *testing.T, path string, exists bool, expected string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if exists && (err != nil || string(raw) != expected) || !exists && !os.IsNotExist(err) {
		t.Fatalf("fixture evidence %s: len=%d error=%v", filepath.Base(path), len(raw), err)
	}
}

func TestUsageMaintenanceCodexPackagesStayOnTheirRunningThread(t *testing.T) {
	binary := maintenanceTestBinary(t)
	old, newer := maintenanceFixtureVersion(binary, maintenanceCodexOld), maintenanceFixtureVersion(binary, maintenanceCodexNew)
	maintenanceTestClient(t, func(req *http.Request) (string, bool) {
		if req.URL.String() != codexNPMRegistry+"/@openai%2Fcodex/latest" {
			t.Error("unexpected Codex release request")
			return "", false
		}
		return fmt.Sprintf(`{"name":"@openai/codex","version":%q,"dist":{"tarball":%q,"integrity":%q}}`, maintenanceCodexNew,
			codexNPMRegistry+"/@openai/codex/-/codex-"+maintenanceCodexNew+".tgz", "sha512-"+base64.StdEncoding.EncodeToString(make([]byte, 64))), true
	})
	ex, srv := realExecutor(t)
	workerID, owner, grant, state := maintenanceTestEnrollment(t, ex)
	home := maintenanceFixtureHome(t, "")
	profile := filepath.Join(home, ".codex")
	prefix := filepath.Join(home, ".npm-global")
	platform, triple := "linux-x64", "x86_64-unknown-linux-musl"
	if runtime.GOARCH == "arm64" {
		platform, triple = "linux-arm64", "aarch64-unknown-linux-musl"
	}
	c := codexMaintenanceInstall{home: home, prefix: prefix, packageDir: codexNPMPackage(prefix), platform: platform, triple: triple}
	maintenanceTestWrite(t, filepath.Join(profile, "auth.json"), []byte(`{"tokens":{}}`), 0o600)
	maintenanceTestWrite(t, filepath.Join(home, ".usage-maintenance-fixture"), nil, 0o600)
	writePackage := func(to, release string, data []byte) {
		t.Helper()
		maintenanceTestWrite(t, filepath.Join(to, "package.json"), []byte(fmt.Sprintf(`{"name":"@openai/codex","version":%q,"bin":{"codex":"bin/codex.js"}}`, release)), 0o600)
		maintenanceTestWrite(t, filepath.Join(to, "bin", "codex.js"), data, 0o700)
		maintenanceTestWrite(t, c.binaryPaths(to)[0], data, 0o700)
	}
	writePackage(c.packageDir, maintenanceCodexOld, old)
	maintenanceTestWrite(t, filepath.Join(home, ".npmrc"), []byte("prefix="+prefix+"\n"), 0o600)
	launcher := filepath.Join(prefix, "bin", "codex")
	if err := os.MkdirAll(filepath.Dir(launcher), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(c.packageDir, "bin", "codex.js"), launcher); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(launcher)+string(os.PathListSeparator)+os.Getenv("PATH"))
	selected := srv.NewSession("codex-maintenance", "env", "-i", "HOME="+home, "PATH=/usr/bin:/bin", "TERM=xterm-256color", "/bin/sh", "-c", `cd "$HOME" && exec "$@"`, "maintenance-fixture", c.binaryPaths(c.packageDir)[0])
	srv.WaitFor(selected, "Codex fixture "+maintenanceCodexOld, 5*time.Second)
	a, before := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-maintenance")
	// The install is the vendor's own updater (codex update), never the
	// Worker's staging: the staging seam must stay unused.
	original := runCodexNPM
	runCodexNPM = func(context.Context, string, string, string) bool {
		t.Error("the Worker staged a package itself instead of running the vendor updater")
		return false
	}
	t.Cleanup(func() { runCodexNPM = original })
	_ = newer
	maintenanceTestWrite(t, filepath.Join(home, "codex-update.fixture"), []byte(maintenanceCodexNew), 0o600)
	for range 2 {
		got := maintenanceAfterInstall(t, ex, owner, a)
		if want := (ops.UsageMaintenanceResult{Status: "installed", RunningVersion: maintenanceCodexOld, AvailableVersion: maintenanceCodexNew}); got != want {
			t.Fatalf("Codex maintenance result %+v, want %+v", got, want)
		}
		a.AttemptID = ops.NewUUIDv7()
	}
	_, after := maintenanceTestTarget(t, ex, workerID, "codex", "OpenAI", "codex-maintenance")
	updates, err := os.ReadFile(filepath.Join(home, "update.fixture"))
	if err != nil || before.process != after.process || !before.pane.Same(after.pane) || string(updates) != maintenanceCodexNew+"\n" {
		t.Fatalf("Codex running thread changed or the vendor updater ran %q", updates)
	}
	if env, err := os.ReadFile(filepath.Join(home, "update-env.fixture")); err != nil ||
		string(env) != "HOME,LANG,NO_COLOR,NO_UPDATE_NOTIFIER,NPM_CONFIG_PREFIX,PATH,TERM\n" {
		t.Fatalf("the vendor updater got the environment %q, %v", env, err)
	}
	// The vendor updater is atomic itself: no Worker staging receipt.
	r, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID)
	if err != nil || r.Phase != "" || r.NewBinding != "" {
		t.Fatalf("expected no staging receipt, got phase %q, error %v", r.Phase, err)
	}
}

// A leftover "autoUpdates": false that Claude Code itself marks as not
// applying to the native installation is not an update policy.
func TestUsageMaintenanceClaudeProtectedNativeUpdates(t *testing.T) {
	for data, want := range map[string]bool{
		`{"autoUpdates":false}`: false,
		`{"autoUpdates":false,"autoUpdatesProtectedForNative":true}`:  true,
		`{"autoUpdates":false,"autoUpdatesProtectedForNative":false}`: false,
		`{"autoUpdates":true}`: true,
		`{"autoUpdatesProtectedForNative":true,"disableAutoUpdater":true}`: false,
	} {
		m := claudeMaintenanceProcess{}
		if m.checkSettings([]byte(data), false) != want {
			t.Fatalf("%s: acceptance differs from %v", data, want)
		}
	}
}
