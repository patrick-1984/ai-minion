package server

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func TestUsageMaintenanceRechecksAndRecordsEvidence(t *testing.T) {
	d, _ := startUsageHTTPHub(t)
	owner := d.user("maintenance-test")
	for _, test := range []struct {
		name, status string
		called       bool
	}{
		{"offline", "offline", false}, {"old-worker", "worker_update", false}, {"missing-op", "worker_update", false},
		{"wrong-owner", "changed", false}, {"no-audit", "failed", false}, {"no-reservation", "unavailable", true},
		{"uncertain", "uncertain", true}, {"malformed", "uncertain", true}, {"installed", "installed", true},
		{"confirmed", "resumed", true}, {"withdrawn", "off", true},
		// A restart reason only explains: a known one is kept, one from a
		// newer Worker is dropped and the result stays installed.
		{"named-reason", "installed_manual", true}, {"newer-reason", "installed_manual", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			// A future due time keeps the composed periodic scheduler away from
			// this manual clock. Worker leases still have the real live deadline.
			now := time.Now().Add(2 * time.Hour)
			args := monitorHTTPData(t, d, owner)
			read := func() ops.UsageMonitor {
				rows, err := d.st.UsageMonitors(ctx, owner, args.WorkerID)
				if err != nil || len(rows) != 1 {
					t.Fatalf("saved rows: %d %v", len(rows), err)
				}
				return rows[0]
			}
			if err := d.st.SetUsageMonitor(ctx, owner, args, now); err != nil {
				t.Fatal(err)
			}
			enabled := true
			args.Revision = read().Revision
			args.AutoUpdate = &enabled
			if err := d.st.SetUsageMonitor(ctx, owner, args, now); err != nil {
				t.Fatal(err)
			}
			job, err := d.st.ClaimUsageMaintenance(ctx, now)
			if err != nil || job.AttemptID == "" || job.SessionID != args.SessionID {
				t.Fatalf("maintenance claim: %v", err)
			}
			on := workers.Online{WorkerID: job.WorkerID, OwnerID: owner, TranscriptHash: []byte("private-connection"),
				Ops: []string{ops.OpUsageMaintenance}, Features: []string{proto.FeatureUsageMonitorV1, proto.FeatureUsageMaintenanceV1}}
			slices.Sort(on.Features)
			switch test.name {
			case "old-worker":
				on.Features = []string{proto.FeatureUsageMonitorV1}
			case "missing-op":
				on.Ops = nil
			case "wrong-owner":
				on.OwnerID = "other"
			}
			called := false
			s := &usageMonitorScheduler{db: d.st, log: slog.New(slog.DiscardHandler), online: func(string) (workers.Online, bool) { return on, test.name != "offline" }}
			var events []string
			s.audit = func(_ context.Context, e audit.Event) error {
				if e.Actor != owner || e.Target != args.WorkerID || e.Action != "usage_monitor.maintenance" || e.Detail != "" || e.Source != "" {
					t.Fatal("excessive audit data")
				}
				events = append(events, e.Outcome)
				if test.name == "no-audit" {
					return errors.New("unavailable")
				}
				return nil
			}
			s.call = func(callCtx context.Context, _ workers.Online, raw any, admit func(context.Context) (bool, error)) (any, error) {
				called = true
				wire := raw.(ops.UsageMaintenanceArgs)
				if wire.Validate() != nil || wire.AttemptID != job.AttemptID || wire.Revision != job.Revision || wire.Monitor.Binding != job.Binding || !wire.Monitor.Live(time.Now()) {
					t.Fatal("invalid scheduled request")
				}
				answer := ops.UsageMaintenanceResult{Status: "resumed", Binding: ops.UsageID("new-generation"), RunningVersion: "2.1.321", AvailableVersion: "2.1.321"}
				if test.name == "no-reservation" {
					return answer, nil
				}
				if ok, err := admit(callCtx); err != nil || !ok {
					t.Fatalf("dispatch failed: %v", err)
				}
				switch test.name {
				case "uncertain":
					return nil, context.DeadlineExceeded
				case "malformed":
					answer.RunningVersion = "private-text"
				case "installed", "named-reason", "newer-reason":
					answer.Status = "installed"
					answer.RunningVersion = "2.1.313"
					answer.Binding = ""
					if test.name != "installed" {
						answer.Detail, answer.Reason = ops.UsageMaintenanceRestartManual, "value:-c"
					}
					if test.name == "newer-reason" {
						answer.Reason = "newer_code"
					}
				case "withdrawn":
					enabled = false
					args.Revision = job.Revision
					if err := d.st.SetUsageMonitor(ctx, owner, args, now); err != nil {
						t.Fatal(err)
					}
					select {
					case <-callCtx.Done():
					case <-time.After(4 * time.Second):
						t.Fatal("live RPC ignored withdrawn grant")
					}
				}
				return answer, nil
			}
			s.maintain(ctx, job)
			result := read()
			if called != test.called || result.UpdateStatus != test.status {
				t.Fatalf("call=%t status=%q, want %t/%s", called, result.UpdateStatus, test.called, test.status)
			}
			if want := map[string]string{"named-reason": "value:-c"}[test.name]; result.UpdateReason != want {
				t.Fatalf("reason %q, want %q", result.UpdateReason, want)
			}
			// The installed retry (15 minutes after the real finish time).
			if retry := time.Until(time.UnixMilli(result.NextUpdate)); test.name == "newer-reason" && (retry < 14*time.Minute || retry > 15*time.Minute) {
				t.Fatalf("retry in %v, want 15 minutes", retry)
			}
			if test.called && (len(events) != 2 || events[0] != "reserved") {
				t.Fatalf("audit trace %v", events)
			}
			if (result.Binding != job.Binding) != (test.name == "confirmed") {
				t.Fatal("unexpected process handoff")
			}
			if err := d.st.SetUsageMonitor(ctx, owner, ops.UsageMonitorSetArgs{WorkerID: job.WorkerID, SessionID: job.SessionID, Revision: result.Revision}, now); err != nil {
				t.Fatal(err)
			}
			if _, err := d.st.DB().ExecContext(ctx, "DELETE FROM workers WHERE id=?", job.WorkerID); err != nil {
				t.Fatal(err)
			}
		})
	}
}
