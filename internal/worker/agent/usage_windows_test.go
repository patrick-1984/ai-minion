//go:build windows

package agent

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
	"github.com/patrick-1984/ai-minion/internal/worker/term/conpty"
	"github.com/patrick-1984/ai-minion/internal/worker/term/tmux"
)

// The Windows Worker has no process access: the capability is off and the
// adapter reads nothing, not even the Worker's own process.
func TestWindowsUsageHasNoProcessAccess(t *testing.T) {
	if platformProcessAccess() || processAccessReadable() {
		t.Fatal("the Windows adapter claims process access")
	}
	if env, _, ok := processAccess(os.Getpid(), true); ok || len(env) != 0 {
		t.Fatalf("the Windows adapter read a process: %v", env)
	}
}

// With the real Windows adapters an explicitly attributed subscription
// observation keeps its account (v0.35.15 behaviour).
func TestWindowsWorkerUsageKeepsTheExplicitAttribution(t *testing.T) {
	session, accounts, account := attributedUsageSession(t)
	if session.AccountID != account || session.AuthMode != "subscription" || !hasUsageAccount(accounts, account) {
		t.Fatalf("the explicit attribution was lost: %+v %+v", session, accounts)
	}
}

// A psmux stand-in: the version check passes and the server has no panes.
func fakePsmuxExec(_ context.Context, args []string, _ []byte) ([]byte, []byte, error) {
	if slices.Contains(args, "-V") {
		return []byte("tmux 3.4.0\npsmux 3.4.0 (synthetic)\n"), nil, nil
	}
	return nil, nil, nil
}

// A Windows Worker announces none of the Linux-only usage features on either
// session host, and still serves the ordinary worker_usage report.
func TestWindowsWorkerAnnouncesNoLinuxUsageFeatures(t *testing.T) {
	psmux, err := tmux.NewPsmux("psmux.exe", tmux.WithExec(fakePsmuxExec))
	if err != nil {
		t.Fatal(err)
	}
	for name, host := range map[string]term.SessionHost{"conpty": conpty.New(), "psmux": psmux} {
		t.Run(name, func(t *testing.T) {
			st, err := store.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			policy := NewPolicy(st)
			policy.SetWorkerID(selfWorker)
			ex, err := NewExecutor(Config{Host: host, Classifier: newFakeClassifier(), State: st, Policy: policy})
			if err != nil {
				t.Fatal(err)
			}
			// As the module start of an ordinary (not Claude app) Worker.
			ex.registerUsage(st)
			ex.registerUsageMaintenance()
			features := ex.Features()
			for _, f := range []string{proto.FeatureUsageMonitorV1, proto.FeatureUsagePrivateMonitorV1,
				proto.FeatureUsageMonitorModelV1, proto.FeatureClaudeQuotaV1, proto.FeatureUsageMaintenanceV1} {
				if slices.Contains(features, f) {
					t.Errorf("announced %s: %v", f, features)
				}
			}
			if !ex.handles(ops.OpWorkerUsage) || ex.handles(ops.OpUsageMaintenance) {
				t.Fatalf("worker_usage handled = %t, usage_maintenance handled = %t",
					ex.handles(ops.OpWorkerUsage), ex.handles(ops.OpUsageMaintenance))
			}
			ctx := context.Background()
			en := store.Enrollment{HubPub: make([]byte, 32), WorkerID: selfWorker, Owner: "synthetic-owner"}
			en.HubPub[0] = 9
			if err := st.SaveEnrollment(ctx, en); err != nil {
				t.Fatal(err)
			}
			if err := st.UpdateWelcome(ctx, store.WelcomeInfo{WorkerID: en.WorkerID, Owner: en.Owner, UsagePolicy: ops.UsageVersion}); err != nil {
				t.Fatal(err)
			}
			args, err := json.Marshal(ops.WorkerUsageArgs{WorkerID: selfWorker})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := ex.Execute(ctx, Request{Op: ops.OpWorkerUsage, Actions: allActions, Args: args})
			if err != nil {
				t.Fatal(err)
			}
			var report ops.UsageReport
			if err := json.Unmarshal(raw, &report); err != nil || report.Version != ops.UsageVersion || !strings.Contains(string(raw), `"sessions"`) {
				t.Fatalf("worker_usage report = %s, %v", raw, err)
			}
		})
	}
}

// The signed hello the connector sends, not only the executor's list: on
// both Windows session hosts it carries none of the Linux-only usage
// features and still announces worker_usage.
func TestWindowsHelloAnnouncesNoLinuxUsageFeatures(t *testing.T) {
	for _, name := range []string{"conpty", "psmux"} {
		t.Run(name, func(t *testing.T) {
			var host term.SessionHost = conpty.New()
			if name == "psmux" {
				h, err := tmux.NewPsmux("psmux.exe", tmux.WithExec(fakePsmuxExec))
				if err != nil {
					t.Fatal(err)
				}
				host = h
			}
			hub, err := identity.GenerateKey()
			if err != nil {
				t.Fatal(err)
			}
			c, err := startConnectorRuntimeOn(t, host, map[string]string{"MINION_SERVER": "https://hub.example:8443"}, enrolledState(t, hub, false))
			if err != nil {
				t.Fatal(err)
			}
			c.dialer.script(func(p ConnectParams) (*Attempt, error) {
				return &Attempt{Pin: p.Pin, OpPub: p.Pin.Pub, TranscriptHash: randomHash(), Version: proto.Current,
					Reply: Reply{Type: proto.TypeWelcome, Welcome: okWelcome()}, Session: newFakeSession()}, nil
			})
			conn, _ := Lookup[*Connector](c.rt)
			eventually(t, func() bool { return conn.Status().State == ConnConnected })
			hello := c.dialer.call(0)
			for _, f := range []string{proto.FeatureUsageMonitorV1, proto.FeatureUsagePrivateMonitorV1,
				proto.FeatureUsageMonitorModelV1, proto.FeatureClaudeQuotaV1, proto.FeatureUsageMaintenanceV1} {
				if slices.Contains(hello.Features, f) {
					t.Errorf("the hello announces %s: %v", f, hello.Features)
				}
			}
			if !slices.Contains(hello.Ops, ops.OpWorkerUsage) || slices.Contains(hello.Ops, ops.OpUsageMaintenance) {
				t.Fatalf("hello ops %v: worker_usage must be announced, usage_maintenance not", hello.Ops)
			}
		})
	}
}
