//go:build e2e && linux

package e2e

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/agentdetect"
	"github.com/patrick-1984/ai-minion/internal/worker/term/tmux"
)

func TestLinuxUsageMaintenanceSchedulerOwnsTheWorkerCall(t *testing.T) {
	if os.Geteuid() == 0 || os.Geteuid() != os.Getuid() ||
		(runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("maintenance requires an unprivileged x86-64 or ARM64 Worker")
	}

	h := startShareHub(t)
	wireResults := make(chan maintenanceWireResult, 4)
	h.wsv.SetTelemetry(maintenanceTelemetry{results: wireResults})
	e := &shareE2E{t: t, ph: h}
	owner, headers := e.user("fixture-maintenance-owner")
	_, foreign := e.user("fixture-maintenance-foreign")
	home, profile, bin := t.TempDir(), t.TempDir(), t.TempDir()
	const (
		name        = "fixture-maintenance"
		nativeLabel = "fixture-subscription@example.invalid"
		nativeID    = "fixture-maintenance-account"
		consoleMark = "fixture-private-monitor-console"
	)
	input := filepath.Join(home, "unexpected-console-input")
	ready := filepath.Join(home, "fixture-ready")
	for filename, body := range map[string]string{
		".credentials.json": "{}",
		"settings.json":     `{"disableAllHooks":true}`,
		"account":           `{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","accountId":"` + nativeID + `","email":"` + nativeLabel + `","subscriptionType":"max"}`,
	} {
		if err := os.WriteFile(filepath.Join(profile, filename), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(monitorClaudeProbe), 0700); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The named test subprocess can attest the profile but falls outside
	// the supported native installer layout. No vendor query is possible.
	process := filepath.Join(t.TempDir(), "claude")
	if err := os.Symlink(exe, process); err != nil {
		t.Fatal(err)
	}
	pane := controllerPane{name, []string{
		"env", "-i", "PATH=/usr/bin:/bin", "HOME=" + home, "CLAUDE_CONFIG_DIR=" + profile,
		"MINION_E2E_MONITOR_PANE_READY=" + ready, "MINION_E2E_MONITOR_PANE_INPUT=" + input,
		"MINION_E2E_MONITOR_PANE_PASSIVE=1",
		"/bin/sh", "-c", `cd "$HOME" && exec "$@"`, "fixture", process, "-test.run=^TestLinuxUsageMonitorPaneFixture$",
	}}
	c := startControllerPanes(t, h, owner, "fixture-maintenance-worker", "none", bin, profileWorkerBinary(t), false, []controllerPane{pane})
	e.wid = c.wid
	socket, _, _ := strings.Cut(c.tmux[c.panes[name]], ",")
	host, err := tmux.New(socket)
	if err != nil {
		t.Fatal(err)
	}
	if !host.Version().AtLeast(3, 1) {
		t.Skip("scheduled maintenance requires private tmux 3.1 or later")
	}
	on, ok := h.wsv.Registry().Get(c.wid)
	if !ok || !on.HasFeature(proto.FeaturePolicyMap) ||
		!on.HasFeature(proto.FeatureUsageMonitorV1) || !on.HasFeature(proto.FeatureUsageMaintenanceV1) ||
		!on.Announces(ops.OpUsageMaintenance) {
		t.Fatal("the enrolled Worker did not announce maintenance and map support")
	}

	ctx := t.Context()
	local := client.Local(client.WithSocketPath(filepath.Join(c.rt, "minion", "worker.sock")),
		client.WithSourcePane(c.panes[name]))
	waitFor(t, "authenticated Worker policy map", func() bool {
		raw, err := local.Call(ctx, agent.OpLocalAccess, nil)
		var access agent.AccessReply
		return err == nil && json.Unmarshal(raw, &access) == nil &&
			access.Enforcement == agent.AccessMapEnforced && access.Map != nil
	})
	waitFor(t, "fixture process to render its pane", func() bool {
		_, err := os.Stat(ready)
		return err == nil
	})
	pidText, err := os.ReadFile(ready)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(pidText))
	if err != nil {
		t.Fatal(err)
	}
	birth := agentdetect.ProcessBirth(pid)
	if birth == "" {
		t.Fatal("the fixture process did not have a verifiable birth")
	}

	get := func(caller map[string]string) ops.UsageListResult {
		t.Helper()
		code, body := h.do(http.MethodPost, "/api/v1/ops/"+ops.OpUsageList,
			ops.UsageListArgs{Section: "sessions", WorkerID: c.wid}, caller)
		var out ops.UsageListResult
		if code != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil {
			t.Fatalf("read fixture Usage HTTP %d", code)
		}
		if strings.Contains(body, profile) || strings.Contains(body, consoleMark) {
			t.Fatal("Usage exposed local profile or console data")
		}
		return out
	}
	var row ops.UsageSessionRow
	waitFor(t, "native account and current pane in Usage", func() bool {
		out := get(headers)
		if len(out.Sessions) != 1 {
			return false
		}
		r := out.Sessions[0]
		if r.Name == name && r.Harness == "claude" && r.AuthMode == "subscription" &&
			r.NativeLabel == nativeLabel && r.AccountID == ops.UsageID("subscription", "Anthropic", nativeID, "") &&
			r.MonitorBinding != "" && r.StoppedAt == nil {
			row = r
			return true
		}
		return false
	})

	set := func(caller map[string]string, args ops.UsageMonitorSetArgs, want int) {
		t.Helper()
		code, _ := h.do(http.MethodPost, "/api/v1/ops/"+ops.OpUsageMonitorSet, args, caller)
		if code != want {
			t.Fatalf("monitor request returned HTTP %d, want %d", code, want)
		}
	}
	selectArgs := ops.UsageMonitorSetArgs{WorkerID: c.wid, SessionID: row.ID, AccountID: row.AccountID,
		Binding: row.MonitorBinding, Enabled: true}
	set(foreign, selectArgs, http.StatusNotFound)
	set(headers, selectArgs, http.StatusOK)
	current := func() ops.UsageMonitor {
		t.Helper()
		out := get(headers)
		if len(out.Monitors) != 1 {
			t.Fatalf("expected one monitor, got %d", len(out.Monitors))
		}
		return out.Monitors[0]
	}
	initial := current()
	if initial.AutoUpdate || initial.LastUpdateCheck != 0 || initial.NativeLabel != nativeLabel ||
		initial.AccountID != row.AccountID || initial.Binding != row.MonitorBinding || initial.Revision == "" {
		t.Fatal("nomination did not preserve the provider identity and separate maintenance default")
	}

	auto := true
	modify := selectArgs
	modify.AutoUpdate, modify.Revision = &auto, initial.Revision
	code, body := h.do(http.MethodPost, "/api/v1/ops/"+ops.OpAPIKeyCreate, map[string]any{
		"name": "fixture-maintenance-key", "actions": []string{"read", "operate"},
		"resources": []map[string]string{{"kind": "worker", "worker_id": c.wid}},
	}, headers)
	var key ops.APIKeyCreateResult
	if code != http.StatusOK || json.Unmarshal([]byte(body), &key) != nil || key.Key == "" {
		t.Fatalf("create fixture credential HTTP %d", code)
	}
	keyHeaders := asKey(key.Key)
	if viaKey := get(keyHeaders); len(viaKey.Sessions) != 1 || len(viaKey.Monitors) != 0 || viaKey.Sessions[0].MonitorBinding != "" {
		t.Fatal("a Worker read key saw private monitoring authority")
	}
	set(keyHeaders, modify, http.StatusForbidden)

	forged := ops.UsageMaintenanceArgs{
		Target: ops.Target{WorkerID: c.wid, SessionName: row.Name},
		Monitor: ops.UsageMonitorTarget{SessionID: row.ID, Name: row.Name, AccountID: row.AccountID,
			Provider: row.Provider, Harness: row.Harness, AuthMode: row.AuthMode, Binding: row.MonitorBinding,
			ExpiresAt: time.Now().Add(45 * time.Second).UnixMilli()},
		Revision: initial.Revision, AttemptID: store.NewID(),
	}
	if err := forged.Validate(); err != nil {
		t.Fatal(err)
	}
	for i, caller := range []map[string]string{headers, keyHeaders} {
		code, _ := h.do(http.MethodPost, "/api/v1/ops/"+ops.OpUsageMaintenance, forged, caller)
		if code != http.StatusNotImplemented {
			t.Fatalf("direct maintenance caller %d returned HTTP %d", i, code)
		}
	}
	if _, err := local.Call(ctx, ops.OpUsageMaintenance, forged); proto.CodeOf(err) != proto.CodeForbidden {
		t.Fatalf("local Worker call returned %v", err)
	}
	op, ok := ops.Lookup(ops.OpUsageMaintenance)
	if !ok {
		t.Fatal("maintenance operation missing from internal catalog")
	}
	if code, out := c.cli(t, name, op.CLICommand()); code == 0 || !strings.Contains(out, "unknown command") {
		t.Fatal("the Worker CLI exposed scheduled maintenance as an ordinary command")
	}

	auditRows := func() []store.AuditRow {
		t.Helper()
		out, err := h.st.ListAudit(ctx, store.AuditQuery{Actor: owner, Action: "usage_monitor.maintenance", Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if len(auditRows()) != 0 || current().AutoUpdate {
		t.Fatal("an indirect caller started or enabled maintenance")
	}

	optedAt := time.Now().UnixMilli()
	set(headers, modify, http.StatusOK)
	var finished ops.UsageMonitor
	deadline := time.Now().Add(45 * time.Second)
	for {
		finished = current()
		if finished.UpdateStatus == "launch_config" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("scheduled Worker reply missing, maintenance=%s monitor=%s checked=%t",
				finished.UpdateStatus, finished.Status, finished.LastUpdateCheck != 0)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !finished.AutoUpdate || finished.Revision == initial.Revision || finished.LastUpdateCheck < optedAt ||
		finished.AccountID != row.AccountID || finished.Binding != row.MonitorBinding || finished.NativeLabel != nativeLabel ||
		finished.RunningVersion != "" || finished.AvailableVersion != "" {
		t.Fatal("the safe refusal changed the selected provider identity or version")
	}
	persisted, err := h.st.UsageMonitors(ctx, owner, c.wid)
	if err != nil || len(persisted) != 1 {
		t.Fatalf("independent read did not retain the monitor: %v", err)
	}
	saved := persisted[0]
	if !saved.AutoUpdate || saved.UpdateStatus != finished.UpdateStatus || saved.LastUpdateCheck != finished.LastUpdateCheck ||
		saved.Revision != finished.Revision || saved.AccountID != finished.AccountID ||
		saved.NativeLabel != finished.NativeLabel || saved.Binding != finished.Binding {
		t.Fatal("independent read did not preserve the Worker outcome and provider identity")
	}

	if code, _ := e.read(headers, ops.OpSessionCapture, name); code != http.StatusForbidden {
		t.Fatalf("private maintenance changed console visibility: capture HTTP %d", code)
	}

	records := auditRows()
	if len(records) != 2 || records[0].Outcome != "unsupported" || records[1].Outcome != "reserved" ||
		records[0].Target != c.wid || records[1].Target != c.wid || records[0].TS < optedAt {
		t.Fatal("the scheduler did not record one admitted call and one authenticated Worker result")
	}
	select {
	case wire := <-wireResults:
		if wire.frameType != proto.TypeOpResult || wire.result.Status != "unsupported" || wire.result.Detail != "launch_config" ||
			wire.workerID != c.wid || wire.target != "" && wire.target != c.wid ||
			wire.namedTarget.WorkerID != c.wid || wire.namedTarget.SessionName != row.Name || !wire.operates ||
			wire.origin.Kind != proto.OriginUser || wire.origin.UserID != owner ||
			wire.origin.ActorID != "" || wire.origin.KeyID != "" || wire.origin.Grant ||
			wire.origin.SourceWorkerID != "" {
			t.Fatalf("wire reply type=%q status=%q detail=%q worker_match=%t target_match=%t session_match=%t operate=%t origin=%q owner_match=%t",
				wire.frameType, wire.result.Status, wire.result.Detail, wire.workerID == c.wid, wire.namedTarget.WorkerID == c.wid,
				wire.namedTarget.SessionName == row.Name, wire.operates, wire.origin.Kind, wire.origin.UserID == owner)
		}
	default:
		t.Fatal("the Hub did not receive a result frame on the authenticated maintenance stream")
	}
	t.Log("worker policy map active, owner maintenance request sent, unsupported launch configuration received, provider identity and private console preserved")

	auto = false
	modify.Revision = finished.Revision
	set(headers, modify, http.StatusOK)
	disabled := current()
	if disabled.AutoUpdate || disabled.UpdateStatus != "off" || disabled.Revision == finished.Revision ||
		disabled.NativeLabel != nativeLabel || disabled.Binding != row.MonitorBinding {
		t.Fatal("turning off updates did not preserve the monitor designation")
	}
	set(headers, ops.UsageMonitorSetArgs{WorkerID: c.wid, SessionID: row.ID, Revision: finished.Revision}, http.StatusConflict)
	set(headers, ops.UsageMonitorSetArgs{WorkerID: c.wid, SessionID: row.ID, Revision: disabled.Revision}, http.StatusOK)
	if out := get(headers); len(out.Monitors) != 0 {
		t.Fatal("stopped monitor remained visible")
	}
	if _, err := os.Stat(input); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the maintenance refusal sent console input")
	}
	if agentdetect.ProcessBirth(pid) != birth {
		t.Fatal("the unsupported fixture was restarted")
	}
}

type maintenanceTelemetry struct {
	results chan<- maintenanceWireResult
}

func (m maintenanceTelemetry) Conn(conn net.Conn) (net.Conn, workers.ConnTelemetry) {
	return conn, m
}
func (maintenanceTelemetry) Authenticated(string)                           {}
func (maintenanceTelemetry) Closed(bool)                                    {}
func (maintenanceTelemetry) OpRouted(string, string, string, time.Duration) {}
func (maintenanceTelemetry) CallServed(string, string, string)              {}
func (maintenanceTelemetry) Admission(string, bool)                         {}
func (maintenanceTelemetry) TurnIngest(string)                              {}

func (m maintenanceTelemetry) FrameTap(workerID, _ string) transport.FrameTap {
	return &maintenanceTap{workerID: workerID, results: m.results}
}

type maintenanceWireResult struct {
	workerID    string
	target      string
	namedTarget ops.Target
	origin      proto.Origin
	operates    bool
	frameType   string
	result      ops.UsageMaintenanceResult
}

// maintenanceTap correlates only the scheduled operation and its terminal
// reply. It retains typed synthetic metadata and never stores frame bodies.
type maintenanceTap struct {
	workerID string
	requests sync.Map
	results  chan<- maintenanceWireResult
}

func (m *maintenanceTap) TapFrame(frame transport.TapFrame) {
	if frame.Kind != transport.KindOp {
		return
	}
	if frame.End {
		m.requests.Delete(frame.Stream)
		return
	}
	if frame.Sent {
		var req struct {
			Type    string       `json:"type"`
			Op      string       `json:"op"`
			Target  string       `json:"target_worker_id"`
			Actions []ops.Action `json:"actions"`
			Origin  proto.Origin `json:"origin"`
			Args    struct {
				Target ops.Target `json:"target"`
			} `json:"args"`
		}
		if json.Unmarshal(frame.Body, &req) == nil && req.Type == proto.TypeOpRequest && req.Op == ops.OpUsageMaintenance {
			m.requests.Store(frame.Stream, maintenanceWireResult{
				workerID: m.workerID, target: req.Target, namedTarget: req.Args.Target,
				origin: req.Origin, operates: slices.Contains(req.Actions, ops.ActionOperate),
			})
		}
		return
	}
	started, ok := m.requests.Load(frame.Stream)
	if !ok {
		return
	}
	var reply struct {
		Type   string                     `json:"type"`
		Result ops.UsageMaintenanceResult `json:"result"`
	}
	if json.Unmarshal(frame.Body, &reply) != nil || reply.Type == proto.TypeOpProgress {
		return
	}
	m.requests.Delete(frame.Stream)
	observed := started.(maintenanceWireResult)
	observed.frameType, observed.result = reply.Type, reply.Result
	select {
	case m.results <- observed:
	default:
	}
}
