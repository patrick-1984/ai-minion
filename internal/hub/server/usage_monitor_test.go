package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func monitorHTTPData(t *testing.T, d *dashHub, owner string) ops.UsageMonitorSetArgs {
	t.Helper()
	worker := d.enrol("workstation", owner, store.WorkerKindPrivate)
	now := time.Now()
	s := ops.UsageSession{ID: ops.UsageID("fixture"), Name: "research", Provider: "Anthropic", Harness: "claude", AuthMode: "subscription",
		AccountID: ops.UsageID("fixture-account"), MonitorBinding: ops.UsageID("fixture-generation"),
		ObservedAt: now.UnixMilli(), Source: "session-host"}
	used := 32.0
	a := ops.UsageAccount{ID: s.AccountID, SourceSessionID: s.ID, Provider: s.Provider, AuthMode: s.AuthMode, Source: "claude-statusline",
		ObservedAt: now.Add(-20 * time.Minute).UnixMilli(), Windows: []ops.UsageWindow{{Scope: "five_hour", Period: "rolling", UsedPercent: &used}}}
	if err := d.st.SaveUsage(t.Context(), worker, owner, ops.UsageReport{Version: ops.UsageVersion, Complete: true,
		ObservedAt: now.UnixMilli(), Sessions: []ops.UsageSession{s}, Accounts: []ops.UsageAccount{a}}, now); err != nil {
		t.Fatal(err)
	}
	return ops.UsageMonitorSetArgs{WorkerID: worker, SessionID: ops.UsageID("hub-session", worker, s.ID), AccountID: s.AccountID, Binding: s.MonitorBinding, Enabled: true}
}

func TestUsageMonitorHTTPPrivateOwner(t *testing.T) {
	d, keys := startUsageHTTPHub(t)
	ownerID := d.user("member")
	owner, _ := d.login("member")
	admin, _ := d.login("root")
	a := monitorHTTPData(t, d, ownerID)
	keys.mu.Lock()
	keys.known["mn_monitor_scope"] = api.KeyIdentity{KeyID: "monitor-scope", Principal: authz.NewAPIKeyPrincipal(ownerID,
		keyScope{"": {ops.ActionRead, ops.ActionOperate}, a.WorkerID: {ops.ActionRead, ops.ActionOperate}}, "")}
	keys.mu.Unlock()
	key := asKey("mn_monitor_scope")
	call := func(header map[string]string, op string, arg any, want int) string {
		t.Helper()
		status, body, _ := d.hc.do(http.MethodPost, ops.RESTPrefix+op, arg, header)
		if status != want {
			t.Fatalf("%s HTTP %d, want %d: %s", op, status, want, body)
		}
		return body
	}
	list := func(header map[string]string) ops.UsageListResult {
		t.Helper()
		b := call(header, ops.OpUsageList, ops.UsageListArgs{Section: "sessions", WorkerID: a.WorkerID}, http.StatusOK)
		var out ops.UsageListResult
		if err := json.Unmarshal([]byte(b), &out); err != nil || len(out.Sessions) != 1 {
			t.Fatalf("usage readback: %v, %s", err, b)
		}
		return out
	}
	if got := list(owner); got.Sessions[0].MonitorBinding != a.Binding || len(got.Monitors) != 0 {
		t.Fatal("missing initial owner binding")
	}
	call(admin, ops.OpUsageMonitorSet, a, http.StatusNotFound)
	call(key, ops.OpUsageMonitorSet, a, http.StatusForbidden)
	bad := a
	bad.AccountID = ops.UsageID("wrong")
	call(owner, ops.OpUsageMonitorSet, bad, http.StatusConflict)
	// Public JSON must be rejected before the guard could be stripped from
	// an apparent ordinary send or from a Worker inventory read.
	for _, name := range []string{"monitor", "Monitor", "MONITOR"} {
		call(owner, ops.OpWorkerUsage, map[string]any{"worker_id": a.WorkerID, name: map[string]any{}}, http.StatusBadRequest)
		call(owner, ops.OpSendText, map[string]any{"request_id": ops.NewUUIDv7(),
			"target": ops.Target{WorkerID: a.WorkerID, SessionName: "research"}, "text": "test", name: map[string]any{}}, http.StatusBadRequest)
	}
	call(owner, ops.OpUsageMonitorSet, a, http.StatusOK)
	limit := time.Now().Add(4 * time.Second)
	var saved ops.UsageMonitor
	for {
		got := list(owner)
		if len(got.Monitors) != 1 {
			t.Fatalf("missing designation: %+v", got.Monitors)
		}
		saved = got.Monitors[0]
		if saved.Status == "offline" {
			break
		}
		if time.Now().After(limit) {
			t.Fatalf("first check not woken: %+v", saved)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if saved.NextCheck-saved.LastCheck < int64(5*time.Minute/time.Millisecond) || saved.LastPrompt != 0 {
		t.Fatal("offline monitor lost its cadence or prompted")
	}
	if page := d.page("/usage?view=monitors", owner); !strings.Contains(page, "Stop monitoring") || !strings.Contains(page, "Worker is offline") {
		t.Fatal("saved setting missing on the authenticated page")
	}
	private := func(header map[string]string) {
		t.Helper()
		if got := list(header); len(got.Monitors) != 0 || got.Sessions[0].MonitorBinding != "" {
			t.Fatal("monitor visible to another principal")
		}
	}
	private(admin)
	private(key)
	// A revisioned resume needs a capable online Worker in the owner's
	// own browser. It may never run as a scoped API client or a viewer.
	resume := a
	resume.Revision = saved.Revision
	call(key, ops.OpUsageMonitorSet, resume, http.StatusForbidden)
	call(owner, ops.OpUsageMonitorSet, resume, http.StatusConflict)
	partial := resume
	partial.Binding = ""
	call(owner, ops.OpUsageMonitorSet, partial, http.StatusBadRequest)
	if current := list(owner).Monitors[0]; current.Revision != saved.Revision || current.AutoUpdate {
		t.Fatal("declined resume changed the monitor")
	}
	call(admin, ops.OpActAsStart, map[string]any{"request_id": ops.NewUUIDv7(), "user_id": ownerID, "duration_minutes": 5}, http.StatusOK)
	private(admin)
	call(admin, ops.OpUsageMonitorSet, a, http.StatusForbidden)
	call(admin, ops.OpUsageMonitorSet, resume, http.StatusForbidden)
	a.Enabled = false
	a.Revision = ops.NewUUIDv7()
	call(owner, ops.OpUsageMonitorSet, a, http.StatusConflict)
	a.Revision = saved.Revision
	call(owner, ops.OpUsageMonitorSet, a, http.StatusOK)
	if got := list(owner); len(got.Monitors) != 0 {
		t.Fatal("owner could not remove designation")
	}
}

func TestUsageMonitorDeliveryEvidence(t *testing.T) {
	timeout := context.DeadlineExceeded
	for _, tt := range []struct {
		got        any
		err        error
		dispatched bool
		want       string
	}{
		{ops.WriteResult{Outcome: ops.OutcomeDelivered}, nil, true, "awaiting"},
		{ops.WriteResult{Outcome: ops.OutcomePartial, Reason: "monitor_busy"}, nil, true, "uncertain"},
		{ops.WriteResult{Outcome: ops.OutcomeUnknown}, nil, true, "uncertain"},
		{nil, timeout, true, "uncertain"},
		{nil, proto.NewError(proto.CodeForbidden, "refused"), true, "uncertain"},
		{nil, proto.NewError(proto.CodeNotShared, ""), false, "not_shared"},
		{ops.WriteResult{Outcome: ops.OutcomeFailedNotSent, Reason: "monitor_signed_out"}, nil, true, "signed_out"},
		{ops.WriteResult{Outcome: ops.OutcomeFailedNotSent, Reason: "untrusted reason"}, nil, true, "failed"},
	} {
		if got := usageMonitorDelivery(tt.got, tt.err, tt.dispatched); got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
}

func TestUsageMonitorBoundedChecks(t *testing.T) {
	d, _ := startUsageHTTPHub(t)
	owner := d.user("monitor-user")
	a := monitorHTTPData(t, d, owner)
	on := workers.Online{WorkerID: a.WorkerID, OwnerID: owner, TranscriptHash: []byte("test"),
		Ops: []string{ops.OpWorkerUsage, ops.OpSendText}, Features: []string{proto.FeatureUsageMonitorV1, proto.FeatureSendTextSubmit, proto.FeatureSendTextAgentOnly}}
	slices.Sort(on.Ops)
	slices.Sort(on.Features)
	for _, tc := range []struct {
		name, want     string
		probes, writes int
	}{
		{"older", "worker_update", 0, 0}, {"missing feature", "worker_update", 1, 0}, {"invalid report", "unavailable", 1, 0},
		{"wrong provider", "unsupported", 1, 0}, {"revoked before send", "", 1, 0}, {"report busy", "busy", 1, 0},
		{"audit failure", "failed", 1, 0}, {"lost response", "uncertain", 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			// Claim just ahead of the live clock, before the periodic hub loop.
			now := time.Now().Add(time.Hour)
			if err := d.st.SetUsageMonitor(ctx, owner, a, now); err != nil {
				t.Fatal(err)
			}
			job, err := d.st.ClaimUsageMonitor(ctx, now)
			if err != nil || job.AttemptID == "" {
				t.Fatalf("claim: %v", err)
			}
			remove := func() {
				err := d.st.SetUsageMonitor(ctx, owner, ops.UsageMonitorSetArgs{WorkerID: a.WorkerID, SessionID: a.SessionID, Revision: job.Revision}, now)
				if err != nil {
					t.Fatal(err)
				}
			}
			current := on
			if tc.name == "older" {
				current.Features = nil
			}
			if tc.name == "missing feature" {
				current.Features = []string{proto.FeatureUsageMonitorV1}
			}
			probes, writes := 0, 0
			s := &usageMonitorScheduler{db: d.st, log: slog.New(slog.DiscardHandler), online: func(string) (workers.Online, bool) { return current, true }}
			s.audit = func(_ context.Context, ev audit.Event) error {
				if ev.Actor != owner || ev.Target != a.WorkerID || ev.Detail != "" || ev.Source != "" {
					t.Fatal("unscoped monitor audit")
				}
				if tc.name == "audit failure" {
					return errors.New("audit unavailable")
				}
				return nil
			}
			s.call = func(ctx context.Context, _ workers.Online, args any, check func(context.Context) (bool, error)) (any, error) {
				if _, ok := args.(ops.SendTextArgs); ok && tc.name == "revoked before send" {
					remove()
				}
				ok, err := check(ctx)
				if err != nil || !ok {
					return nil, proto.NewError(proto.CodeForbidden, "stale")
				}
				switch v := args.(type) {
				case ops.WorkerUsageArgs:
					probes++
					if v.Validate() != nil || v.Monitor == nil || v.Monitor.AccountID != a.AccountID {
						t.Fatal("wrong probe")
					}
					report := ops.UsageReport{Version: ops.UsageVersion, ObservedAt: time.Now().UnixMilli(), MonitorStatus: "ready", MonitorVerified: true}
					switch tc.name {
					case "report busy":
						report.MonitorStatus = "busy"
					case "invalid report":
						report.Complete = true
					case "wrong provider":
						report.MonitorStatus = "native"
					}
					return report, nil
				case ops.SendTextArgs:
					if v.Validate() != nil || v.RequestID != job.AttemptID || v.Monitor == nil || v.Monitor.Binding != a.Binding {
						t.Fatal("wrong prompt reservation")
					}
					writes++
					return nil, context.DeadlineExceeded
				}
				t.Fatalf("unexpected call %T", args)
				return nil, nil
			}
			s.check(ctx, job)
			result, err := s.db.UsageMonitors(ctx, owner, a.WorkerID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(result) != 0 {
					t.Fatal("revocation was overwritten")
				}
			} else {
				if len(result) != 1 || result[0].Status != tc.want {
					t.Fatalf("expected %s, got %+v", tc.want, result)
				}
				remove()
			}
			if probes != tc.probes || writes != tc.writes {
				t.Fatalf("dispatched %d probes and %d writes", probes, writes)
			}
			// Keep each case independent of the previous account reservation.
			if _, err := d.st.DB().ExecContext(ctx, "DELETE FROM usage_monitor_prompts"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestMonitorPrivatePromptNegotiation(t *testing.T) {
	id := ops.NewUUIDv7()
	owner := ops.NewUUIDv7()
	on := workers.Online{WorkerID: id, OwnerID: owner, TranscriptHash: []byte("test"),
		Ops: []string{ops.OpWorkerUsage, ops.OpSendText}, Features: proto.NormaliseFeatures([]string{proto.FeatureUsageMonitorV1, proto.FeatureUsagePrivateMonitorV1})}
	slices.Sort(on.Ops)
	for _, tc := range []struct {
		name             string
		granted, capable bool
		expected         string
	}{
		{"prior selection", false, true, "busy"},
		{"new selection", true, true, "busy"},
		{"older Worker", true, false, "worker_update"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			job := store.MonitorJob{UsageMonitor: ops.UsageMonitor{PrivatePrompt: tc.granted, WorkerID: id, SessionID: ops.UsageID("private"),
				Name: "session", Harness: "claude", Provider: "Anthropic", AccountID: ops.UsageID("subscription"), Binding: ops.UsageID("process"), AuthMode: "subscription"}, OwnerID: owner}
			current := on
			if !tc.capable {
				current.Features = []string{proto.FeatureUsageMonitorV1}
			}
			s := &usageMonitorScheduler{online: func(string) (workers.Online, bool) { return current, true }}
			s.call = func(ctx context.Context, _ workers.Online, args any, _ func(context.Context) (bool, error)) (any, error) {
				a, ok := args.(ops.WorkerUsageArgs)
				if !tc.capable || !ok || a.Monitor == nil || a.Monitor.PrivatePrompt != tc.granted {
					t.Fatal("unreviewed or downgraded private authority")
				}
				return ops.UsageReport{Version: ops.UsageVersion, MonitorStatus: "busy", ObservedAt: time.Now().UnixMilli()}, nil
			}
			if got := s.evaluate(t.Context(), &job); got != tc.expected {
				t.Fatalf("got %s, expected %s", got, tc.expected)
			}
		})
	}
}

func TestPrivateRefreshWithdrawalStopsPendingInput(t *testing.T) {
	d, _ := startUsageHTTPHub(t)
	owner := d.user("monitor-owner")
	a := monitorHTTPData(t, d, owner)
	ctx := t.Context()
	now := time.Now()
	if _, err := d.st.DB().ExecContext(ctx, "UPDATE usage_accounts SET body=json_set(body,'$.native_label','fixture@example.invalid') WHERE worker_id=? AND account_id=?", a.WorkerID, a.AccountID); err != nil {
		t.Fatal(err)
	}
	a.PrivatePrompt = true
	if err := d.st.SetUsageMonitor(ctx, owner, a, now); err != nil {
		t.Fatal(err)
	}
	job, err := d.st.ClaimUsageMonitor(ctx, now)
	if err != nil || job.AttemptID == "" || !job.PrivatePrompt {
		t.Fatalf("unable to claim private selection %v", err)
	}
	job.AccountVerified = true
	if ok, err := d.st.ReserveUsagePrompt(ctx, job, now); !ok || err != nil {
		t.Fatalf("reserve %t %v", ok, err)
	}
	s := &usageMonitorScheduler{db: d.st, log: slog.New(slog.DiscardHandler), audit: func(context.Context, audit.Event) error { return nil }}
	s.call = func(call context.Context, _ workers.Online, args any, current func(context.Context) (bool, error)) (any, error) {
		ok, err := current(call)
		if !ok || err != nil {
			t.Fatalf("refused before withdrawal: %v", err)
		}
		if err := d.st.SetUsageMonitor(ctx, owner, ops.UsageMonitorSetArgs{WorkerID: a.WorkerID, SessionID: a.SessionID, Revision: job.Revision}, now); err != nil {
			t.Fatal(err)
		}
		select {
		case <-call.Done():
			return nil, call.Err()
		case <-time.After(2 * time.Second):
			t.Fatal("private prompt stream continued after owner withdrawal")
			return nil, nil
		}
	}
	target := &ops.UsageMonitorTarget{Name: job.Name, SessionID: job.SessionID, Provider: job.Provider, Harness: job.Harness, AuthMode: job.AuthMode, AccountID: job.AccountID, Binding: job.Binding, PrivatePrompt: true, ExpiresAt: now.Add(30 * time.Second).UnixMilli()}
	status := s.prompt(ctx, workers.Online{WorkerID: a.WorkerID, OwnerID: owner}, job, target, func(call context.Context) (bool, error) { return d.st.MonitorCurrent(call, job, time.Now()) })
	if status != "uncertain" {
		t.Fatalf("unacknowledged input became retryable: %s", status)
	}
	var held bool
	if err := d.st.DB().QueryRowContext(ctx, "SELECT held FROM usage_monitor_prompts WHERE account_id=?", a.AccountID).Scan(&held); err != nil || !held {
		t.Fatalf("lost hold: %v", err)
	}
}
