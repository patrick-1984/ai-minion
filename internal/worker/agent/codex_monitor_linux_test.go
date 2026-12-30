//go:build linux && !android

package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/testutil/tmuxtest"
	"github.com/patrick-1984/ai-minion/internal/worker/localapi"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

const dedicatedCodexOld = "0.178.1"
const dedicatedCodexNew = "0.179.1"

func TestDedicatedCodexMonitorLease(t *testing.T) {
	binary := maintenanceTestBinary(t)
	old := maintenanceFixtureVersion(binary, dedicatedCodexOld)
	clientBin := filepath.Join(t.TempDir(), "minion")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", clientBin, "./cmd/minion")
	cmd.Dir = "../../.."
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build the foreground Minion CLI: %v\n%s", err, output)
	}
	if output, err := exec.CommandContext(t.Context(), clientBin, "worker", "codex-monitor", "--help").CombinedOutput(); err != nil ||
		!strings.Contains(string(output), "dedicated Codex subscription monitor") || !strings.Contains(string(output), "Ctrl-C") {
		t.Fatal("the Linux CLI help did not describe the dedicated foreground command")
	}
	for _, tc := range []struct {
		name, result, release string
	}{
		{"resumes_the_dedicated_reader", "resumed", dedicatedCodexNew},
		{"standalone_resumes_the_dedicated_reader", "resumed", dedicatedCodexNew},
		{"handoff_that_never_began", "resumed", dedicatedCodexNew},
		{"different_provider_account", "uncertain", dedicatedCodexNew},
		{"remote_control_not_disabled", "installed", "0.180.0"},
		{"withdrawal_after_staging", "busy", dedicatedCodexNew},
	} {
		t.Run(tc.name, func(t *testing.T) {
			newer := maintenanceFixtureVersion(binary, tc.release)
			ex, srv := realExecutor(t)
			workerID, owner, grant, _ := maintenanceTestEnrollment(t, ex)
			ex.registerUsage(ex.state.(usageRegistration))
			runtimeDir := startDedicatedMonitorLocalAPI(t, ex)
			home := maintenanceFixtureHome(t, clientBin)
			profile := filepath.Join(home, "isolated-codex")
			maintenanceTestWrite(t, filepath.Join(profile, "fixture-profile"), nil, 0o600)
			maintenanceTestWrite(t, filepath.Join(home, ".usage-maintenance-fixture"), nil, 0o600)
			if tc.result == "uncertain" {
				maintenanceTestWrite(t, filepath.Join(home, "wrong-account.fixture"), nil, 0o600)
			}
			c := codexMaintenanceCandidates(home)[0]
			var npmCalls int
			calls := &npmCalls
			standalone := tc.name == "standalone_resumes_the_dedicated_reader"
			if standalone {
				_, _, triple := writeStandaloneFixture(t, profile, filepath.Join(home, ".local", "bin"), dedicatedCodexOld, old)
				calls = fakeCodexStandaloneRelease(t, tc.release, triple, newer)
			} else {
				maintenanceTestClient(t, func(req *http.Request) (string, bool) {
					if req.URL.String() != codexNPMRegistry+"/@openai%2Fcodex/latest" {
						t.Error("unexpected release metadata request")
						return "", false
					}
					return fmt.Sprintf(`{"name":"@openai/codex","version":%q,"dist":{"tarball":%q,"integrity":%q}}`, tc.release,
						codexNPMRegistry+"/@openai/codex/-/codex-"+tc.release+".tgz", "sha512-"+base64.StdEncoding.EncodeToString(make([]byte, 64))), true
				})
				writeDedicatedPackage(t, c, c.packageDir, dedicatedCodexOld, old)
				launcher := filepath.Join(c.prefix, "bin", "codex")
				if err := os.MkdirAll(filepath.Dir(launcher), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(c.packageDir, "bin", "codex.js"), launcher); err != nil {
					t.Fatal(err)
				}
			}
			arg := `trap ':' INT
"$1" -i HOME="$2" CODEX_HOME="$3" XDG_RUNTIME_DIR="$4" PATH=/usr/bin:/bin TERM=xterm-256color TMUX="$TMUX" TMUX_PANE="$TMUX_PANE" "$5" worker codex-monitor
printf 'foreground-shell-returned\n'
exec /bin/sh`
			target := srv.NewSession("dedicated", "/bin/sh", "-c", arg, "fixture", "/usr/bin/env", home, profile, runtimeDir, clientBin)
			srv.WaitFor(target, "Dedicated Codex subscription monitor.", 8*time.Second)
			if strings.Contains(srv.Capture(target), "fixture-codex@example.invalid") || strings.Contains(srv.Capture(target), profile) {
				t.Fatal("the foreground command exposed private account or filesystem data")
			}
			a, lease := dedicatedUsageTarget(t, ex, workerID)
			if lease.child.version != dedicatedCodexOld || lease.pane.process.profile != profile || lease.pane.process.home != home ||
				lease.pkg.standalone() != standalone {
				t.Fatal("the live dedicated process did not use the exact isolated profile")
			}
			originalChild := lease.child.process.Pid
			if status, verified := ex.inspectMonitor(t.Context(), workerID, a.Monitor); status != "native" || !verified {
				t.Fatalf("monitor observation = %s/%t", status, verified)
			}
			account, err, done := ex.codexMonitorLimits(t.Context(), a.Monitor.AccountID)
			if err != nil || !done || account.ID != a.Monitor.AccountID || len(account.Windows) != 1 {
				t.Fatalf("attached dedicated quota read did not return the exact subscription: %v", err)
			}
			original := runCodexNPM
			runCodexNPM = func(_ context.Context, h, stage, version string) bool {
				npmCalls++
				if standalone || h != home || version != tc.release {
					t.Fatal("unexpected staged release or installation")
				}
				writeDedicatedPackage(t, c, codexNPMPackage(stage), version, newer)
				if tc.name == "withdrawal_after_staging" {
					ex.policy.SetHubPreviewOnly(true)
				}
				return true
			}
			t.Cleanup(func() { runCodexNPM = original })
			// An operator attaching before maintenance prevents even staging.
			srv.AttachControlClient("dedicated")
			waitDedicatedAttachment(t, srv, target, "1")
			if r := maintenanceTestCall(t, ex, owner, a); r.Status != "busy" || *calls != 0 {
				t.Fatalf("attached dedicated monitor: %+v, staged %d", r, *calls)
			}
			if _, err := srv.Tmux("detach-client", "-s", "=dedicated"); err != nil {
				t.Fatal(err)
			}
			waitDedicatedAttachment(t, srv, target, "0")
			a.AttemptID = ops.NewUUIDv7()
			state := ex.state.(*store.Store)
			if tc.name == "handoff_that_never_began" {
				// An earlier attempt recorded its handoff and lost its caller
				// before the reader was asked to stop: the reader of the
				// receipt still runs. A later attempt decides anew.
				if ok, err := state.AdvanceUsageMaintenance(t.Context(), grant, a.Monitor.SessionID, store.UsageMaintenanceReceipt{},
					store.UsageMaintenanceReceipt{Revision: a.Revision, Attempt: ops.NewUUIDv7(), Phase: "restarting", OldBinding: a.Monitor.Binding,
						Running: dedicatedCodexOld, Available: tc.release, Install: ops.UsageID("maintenance-install", c.packageDir), Pane: maintenancePane(lease.pane),
						Executable: ops.UsageID("dedicated-codex-child", lease.child.birth), StartedAt: time.Now().UnixNano()}); err != nil || !ok {
					t.Fatalf("record the handoff that never began: %v", err)
				}
			}
			result := maintenanceTestCall(t, ex, owner, a)
			if result.Status != tc.result || *calls != 1 || result.AvailableVersion != tc.release {
				t.Fatalf("dedicated maintenance result = %+v, staged %d", result, *calls)
			}
			if tc.result == "resumed" {
				if result.RunningVersion != tc.release || result.Binding != a.Monitor.Binding || lease.child.process.Pid == originalChild {
					t.Fatalf("resume did not replace only the engine: %+v", result)
				}
				again, _ := dedicatedUsageTarget(t, ex, workerID)
				if again.Monitor.Binding != a.Monitor.Binding || again.Monitor.AccountID != a.Monitor.AccountID {
					t.Fatal("dedicated restart required re-nomination")
				}
				if status, verified := ex.inspectMonitor(t.Context(), workerID, again.Monitor); status != "native" || !verified {
					t.Fatalf("monitor observation after restart = %s/%t", status, verified)
				}
			} else if tc.result == "uncertain" && (result.Binding != "" || lease.summary.Load() != nil) {
				t.Fatal("a replacement process using a different account was presented as verified")
			} else if tc.result == "installed" && (result.Binding != "" || lease.child.process.Pid != originalChild) {
				t.Fatal("an unsafe preflight disturbed the original process")
			}
			switch tc.name {
			case "different_provider_account":
				srv.WaitFor(target, "foreground-shell-returned", 5*time.Second)
				if len(ex.codexMonitors.list()) != 0 {
					t.Fatal("dead reader was left running")
				}
			case "withdrawal_after_staging":
				ex.policy.SetHubPreviewOnly(false)
				f, version, ok := c.installedBinary(c.packageDir)
				if !ok || version != dedicatedCodexOld || lease.child.process.Pid != originalChild {
					t.Fatal("withdrawal allowed a live package or child change")
				}
				_ = f.Close()
			default:
				if got := maintenanceTestCall(t, ex, owner, a); got.Status != tc.result || *calls != 1 {
					t.Fatalf("a duplicate maintenance request changed the outcome: %+v, staged %d", got, *calls)
				}
			}
			if tc.result == "resumed" {
				// The reader was replaced and its caller was gone before the
				// answer: the receipt still says "restarting", and the Hub asks
				// again as a new attempt. The live reader is the successor the
				// receipt describes; nothing is replaced or installed again.
				receipt, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID)
				if err != nil || receipt.Phase != "resumed" {
					t.Fatalf("receipt after the handoff = %+v, %v", receipt, err)
				}
				lost, successor := receipt, lease.child.process.Pid
				lost.Phase, lost.NewBinding = "restarting", ""
				if ok, err := state.AdvanceUsageMaintenance(t.Context(), grant, a.Monitor.SessionID, receipt, lost); err != nil || !ok {
					t.Fatalf("rewind the receipt: %v", err)
				}
				later := a
				later.AttemptID = ops.NewUUIDv7()
				if got := maintenanceTestCall(t, ex, owner, later); got != result || *calls != 1 || lease.child.process.Pid != successor {
					t.Fatalf("a later attempt after a lost handoff = %+v, staged %d", got, *calls)
				}
				if settled, err := state.UsageMaintenanceReceipt(t.Context(), grant, a.Monitor.SessionID); err != nil || settled.Phase != "resumed" || settled.Attempt != later.AttemptID {
					t.Fatalf("receipt after the later attempt = %+v, %v", settled, err)
				}
			}
			starts := dedicatedCodexOld + "\n"
			if tc.result == "resumed" || tc.result == "uncertain" {
				starts += tc.release + "\n"
			}
			assertMaintenanceFixtureFile(t, filepath.Join(home, "app-start.fixture"), true, starts)
			assertDedicatedRPCOnly(t, home)
			if tc.name == "resumes_the_dedicated_reader" {
				// Exercise recovery after the remote caller has gone away.
				// The separate foreground lease still authorizes only this reader.
				lease.mu.Lock()
				r := usageMaintenanceRun{executor: ex, args: a}
				opened, info, version, ok := lease.dedicatedExecutable(t.Context(), tc.release)
				if !ok {
					lease.mu.Unlock()
					t.Fatal("fixture update unavailable")
				}
				replaced := r.finishReaderHandoff(lease, opened, info, version)
				_ = opened.Close()
				lease.mu.Unlock()
				if !replaced || lease.summary.Load() == nil || lease.summary.Load().account.ID != a.Monitor.AccountID {
					t.Fatal("lost caller stranded an authorized account reader")
				}
				if *calls != 1 {
					t.Fatal("recovery repeated a package installation")
				}
			}
			if tc.result != "uncertain" {
				srv.SendKeys(target, "C-c")
			}
			srv.WaitFor(target, "foreground-shell-returned", 5*time.Second)
			until := time.Now().Add(4 * time.Second)
			for len(ex.codexMonitors.list()) != 0 && time.Now().Before(until) {
				time.Sleep(10 * time.Millisecond)
			}
			if len(ex.codexMonitors.list()) != 0 {
				t.Fatal("Ctrl-C did not release the dedicated monitor")
			}
		})
	}
}

func startDedicatedMonitorLocalAPI(t *testing.T, ex *Executor) string {
	t.Helper()
	runtimeDir := shortRunDir(t)
	env := config.SystemPathEnv()
	env.Getenv = func(key string) string {
		if key == "XDG_RUNTIME_DIR" {
			return runtimeDir
		}
		return ""
	}
	socket, err := localapi.SocketPath(env)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := localapi.Listen(socket)
	if err != nil {
		t.Fatal(err)
	}
	server, err := localapi.New(localapi.Config{Executor: localExecutor{ex: ex}})
	if err != nil {
		_ = listener.Close()
		t.Fatal(err)
	}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Close(ctx)
	})
	return runtimeDir
}

func writeDedicatedPackage(t *testing.T, c codexMaintenanceInstall, path, release string, data []byte) {
	t.Helper()
	maintenanceTestWrite(t, filepath.Join(path, "package.json"), []byte(fmt.Sprintf(`{"name":"@openai/codex","version":%q,"bin":{"codex":"bin/codex.js"}}`, release)), 0o600)
	maintenanceTestWrite(t, filepath.Join(path, "bin", "codex.js"), data, 0o700)
	maintenanceTestWrite(t, c.binaryPaths(path)[0], data, 0o700)
}

func waitDedicatedAttachment(t *testing.T, srv *tmuxtest.Server, target, expected string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		out, err := srv.Tmux("display-message", "-p", "-t", target, "#{session_attached}")
		if err == nil && strings.TrimSpace(string(out)) == expected {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("private tmux did not confirm the requested attachment state")
}

func dedicatedUsageTarget(t *testing.T, ex *Executor, workerID string) (ops.UsageMaintenanceArgs, *codexOwnedMonitor) {
	t.Helper()
	report, err := usageSnapshotWithProfiles(t.Context(), ex.host, nil, ex.codexMonitorSummary)
	if err != nil || len(report.Sessions) != 1 || len(report.Accounts) != 1 {
		t.Fatalf("dedicated monitor inventory rows: %d %d %v", len(report.Sessions), len(report.Accounts), err)
	}
	row := report.Sessions[0]
	active := ex.codexMonitors.list()
	if row.Harness != "codex" || row.Provider != "OpenAI" || row.AuthMode != "subscription" || row.AccountID == "" || row.MonitorBinding == "" || len(active) != 1 {
		t.Fatal("the dedicated CLI did not expose a nominated Codex subscription")
	}
	raw, err := json.Marshal(report)
	if err != nil || strings.Contains(string(raw), active[0].pane.process.profile) || strings.Contains(string(raw), "fixture-profile") {
		t.Fatal("dedicated monitor inventory leaked private profile data")
	}
	return ops.UsageMaintenanceArgs{Target: ops.Target{WorkerID: workerID, SessionName: row.Name}, Revision: ops.NewUUIDv7(), AttemptID: ops.NewUUIDv7(),
		Monitor: ops.UsageMonitorTarget{Name: row.Name, SessionID: ops.UsageID("hub-session", workerID, row.ID), Binding: row.MonitorBinding,
			Harness: row.Harness, AccountID: row.AccountID, Provider: row.Provider, AuthMode: row.AuthMode, ExpiresAt: time.Now().Add(45 * time.Second).UnixMilli()}}, active[0]
}

func assertDedicatedRPCOnly(t *testing.T, home string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, "app-rpc.fixture"))
	if err != nil || !strings.Contains(string(raw), "account/rateLimits/read\n") {
		t.Fatal("missing dedicated metadata activity proof")
	}
	for rpc := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
		switch rpc {
		case "initialize", "initialized", "account/read", "account/rateLimits/read":
		default:
			t.Fatal("the dedicated child observed an unapproved RPC")
		}
	}
}
