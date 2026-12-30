package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// TestUsageContextClearSchedulesAndRecordsOutcome runs the scheduler step
// against the real store with a manual clock: nothing is due before the
// interval, only a capable Worker is called, the reservation is audited
// before the call, and each outcome sets the next attempt or holds.
func TestUsageContextClearSchedulesAndRecordsOutcome(t *testing.T) {
	d, _ := startUsageHTTPHub(t)
	owner := d.user("context-test")
	for _, test := range []struct {
		name, status string
		called       bool
		next         time.Duration
	}{
		{"offline", "offline", false, 30 * time.Minute},
		{"old-worker", "worker_update", false, time.Hour},
		{"missing-op", "worker_update", false, time.Hour},
		{"wrong-owner", "changed", false, 30 * time.Minute},
		{"no-audit", "failed", false, 30 * time.Minute},
		{"no-reservation", "unavailable", true, 30 * time.Minute},
		{"refused-before-send", "changed", true, 30 * time.Minute},
		{"refused-after-send", "not_shared", true, time.Hour},
		{"withdrawn-after-send", "uncertain", true, ops.UsageContextClearInterval},
		{"rate-limited-after-send", "busy", true, ops.UsageContextClearIdle},
		{"cleared", "cleared", true, ops.UsageContextClearInterval},
		{"fresh", "fresh", true, time.Hour},
		{"recent", "recent", true, ops.UsageContextClearIdle},
		{"busy", "busy", true, ops.UsageContextClearIdle},
		{"not-shared", "not_shared", true, time.Hour},
		{"lost-reply", "uncertain", true, ops.UsageContextClearInterval},
		{"malformed", "uncertain", true, ops.UsageContextClearInterval},
		// A clear already sent when the owner switches clearing off cannot be
		// recalled. Its outcome is recorded and nothing more is scheduled.
		{"withdrawn", "cleared", true, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			// A manual clock far from the composed periodic scheduler. The
			// Worker deadline in the request still uses the real time.
			base := time.Now().Add(2 * time.Hour)
			args := monitorHTTPData(t, d, owner)
			read := func() ops.UsageMonitor {
				rows, err := d.st.UsageMonitors(ctx, owner, args.WorkerID)
				if err != nil || len(rows) != 1 {
					t.Fatalf("saved rows: %d %v", len(rows), err)
				}
				return rows[0]
			}
			if err := d.st.SetUsageMonitor(ctx, owner, args, base); err != nil {
				t.Fatal(err)
			}
			selected := read()
			if !selected.KeepSmall || selected.ClearStatus != "" || selected.LastClear != 0 ||
				selected.NextClear != base.Add(ops.UsageContextClearInterval).UnixMilli() {
				t.Fatalf("a managed session did not default to keeping its context small: %+v", selected)
			}
			if job, err := d.st.ClaimUsageContextClear(ctx, base.Add(ops.UsageContextClearInterval-time.Second)); err != nil || job.SessionID != "" {
				t.Fatalf("claimed before the interval: %v", err)
			}
			now := base.Add(ops.UsageContextClearInterval + time.Second)
			job, err := d.st.ClaimUsageContextClear(ctx, now)
			if err != nil || job.AttemptID == "" || job.SessionID != args.SessionID {
				t.Fatalf("due claim: %v", err)
			}
			if again, err := d.st.ClaimUsageContextClear(ctx, now); err != nil || again.SessionID != "" {
				t.Fatal("a second clear was claimed for the same Worker")
			}
			if quota, err := d.st.ClaimUsageMonitor(ctx, now); err != nil || quota.SessionID == args.SessionID {
				t.Fatal("a quota check overlapped the clear of the same session")
			}
			on := workers.Online{WorkerID: job.WorkerID, OwnerID: owner, TranscriptHash: []byte("private-connection"),
				Ops: []string{ops.OpUsageContextClear}, Features: []string{proto.FeatureUsageMonitorV1, proto.FeatureUsageContextClearV1}}
			slices.Sort(on.Features)
			switch test.name {
			case "old-worker":
				on.Features = []string{proto.FeatureUsageMonitorV1, proto.FeatureUsageMaintenanceV1}
			case "missing-op":
				on.Ops = []string{ops.OpUsageMaintenance}
			case "wrong-owner":
				on.OwnerID = "other"
			}
			called := false
			s := &usageMonitorScheduler{db: d.st, log: slog.New(slog.DiscardHandler), online: func(string) (workers.Online, bool) { return on, test.name != "offline" }}
			var events []string
			s.audit = func(_ context.Context, e audit.Event) error {
				if e.Actor != owner || e.Target != args.WorkerID || e.Action != "usage_monitor.context_clear" || e.Detail != "" || e.Source != "" {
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
				wire := raw.(ops.UsageContextClearArgs)
				if wire.Validate() != nil || wire.AttemptID != job.AttemptID || wire.Revision != job.Revision || wire.Monitor.Binding != job.Binding ||
					wire.Target.SessionName != job.Name || wire.Monitor.PrivatePrompt || !wire.Monitor.Live(time.Now()) {
					t.Fatal("invalid scheduled request")
				}
				answer := ops.UsageContextClearResult{Status: "cleared"}
				switch test.name {
				case "no-reservation":
					return answer, nil
				case "refused-before-send":
					return nil, proto.NewError(proto.CodeForbidden, "preview-only")
				}
				if ok, err := admit(callCtx); err != nil || !ok {
					t.Fatalf("dispatch failed: %v", err)
				}
				switch test.name {
				case "refused-after-send":
					// A preview-only Worker refuses the request before its handler.
					refusal := proto.NewError(proto.CodeForbidden, "the Worker is preview-only")
					refusal.Details = json.RawMessage(`{"reason":"preview_only"}`)
					return nil, refusal
				case "rate-limited-after-send":
					// Every operation slot of the Worker was busy: the handler never ran.
					return nil, proto.NewError(proto.CodeRateLimited, "the Worker serves too many operations at once")
				case "withdrawn-after-send":
					// A withdrawal while the request ran proves nothing.
					refusal := proto.NewError(proto.CodeForbidden, "access withdrawn")
					refusal.Details = json.RawMessage(`{"reason":"access_withdrawn"}`)
					return nil, refusal
				case "fresh", "recent", "busy":
					answer.Status = test.status
				case "not-shared":
					answer.Status = "not_shared"
				case "lost-reply":
					return nil, context.DeadlineExceeded
				case "malformed":
					answer.Status = "typed arbitrary text"
				case "withdrawn":
					off := false
					change := ops.UsageMonitorSetArgs{WorkerID: args.WorkerID, SessionID: args.SessionID, Revision: job.Revision, Enabled: true, KeepSmall: &off}
					if err := d.st.SetUsageMonitor(ctx, owner, change, now); err != nil {
						t.Fatal(err)
					}
					select {
					case <-callCtx.Done():
					case <-time.After(4 * time.Second):
						t.Fatal("live RPC ignored the withdrawn preference")
					}
				}
				return answer, nil
			}
			finished := time.Now()
			s.clearContext(ctx, job)
			result := read()
			if called != test.called || result.ClearStatus != test.status {
				t.Fatalf("call=%t status=%q, want %t/%s", called, result.ClearStatus, test.called, test.status)
			}
			if test.called && (len(events) != 2 || events[0] != "reserved" || events[1] != test.status && test.name != "withdrawn") {
				t.Fatalf("audit trace %v", events)
			}
			if test.name == "offline" || test.name == "old-worker" || test.name == "missing-op" || test.name == "wrong-owner" {
				if len(events) != 0 {
					t.Fatal("an attempt without a capable Worker was audited as reserved")
				}
			}
			// The scheduler records with the real clock.
			if test.next == 0 {
				if result.NextClear != 0 {
					t.Fatalf("held outcome scheduled another clear: %+v", result)
				}
				if held, err := d.st.ClaimUsageContextClear(ctx, now.Add(48*time.Hour)); err != nil || held.SessionID == args.SessionID {
					t.Fatal("a held or withdrawn clear was claimed again")
				}
			} else if result.NextClear < finished.Add(test.next).UnixMilli() || result.NextClear > time.Now().Add(test.next).UnixMilli() {
				t.Fatalf("next clear after %s = %d", test.status, result.NextClear)
			}
			if (result.LastClear != 0) != (test.status == "cleared") {
				t.Fatalf("last clear time %d after %s", result.LastClear, test.status)
			}
			if result.Revision != job.Revision || result.Binding != job.Binding || result.AutoUpdate || result.PrivatePrompt {
				t.Fatal("a clear outcome changed the selection or another permission")
			}
			if test.name == "lost-reply" {
				// The owner need not wait for the next one.
				off, on := false, true
				change := ops.UsageMonitorSetArgs{WorkerID: args.WorkerID, SessionID: args.SessionID, Revision: result.Revision, Enabled: true, KeepSmall: &off}
				if err := d.st.SetUsageMonitor(ctx, owner, change, now); err != nil {
					t.Fatal(err)
				}
				change.KeepSmall = &on
				if err := d.st.SetUsageMonitor(ctx, owner, change, now); err != nil {
					t.Fatal(err)
				}
				if again := read(); !again.KeepSmall || again.ClearStatus != "" || again.NextClear != now.Add(ops.UsageContextClearInterval).UnixMilli() {
					t.Fatalf("re-enabling did not start a new interval: %+v", again)
				}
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

// TestUsageContextClearPreferenceWithoutLiveWorker switches clearing off and
// on through the owner's HTTP session while the Worker is offline.
func TestUsageContextClearPreferenceWithoutLiveWorker(t *testing.T) {
	d, _ := startUsageHTTPHub(t)
	ownerID := d.user("member")
	owner, _ := d.login("member")
	a := monitorHTTPData(t, d, ownerID)
	call := func(arg any, want int) string {
		t.Helper()
		status, body, _ := d.hc.do(http.MethodPost, ops.RESTPrefix+ops.OpUsageMonitorSet, arg, owner)
		if status != want {
			t.Fatalf("HTTP %d, want %d: %s", status, want, body)
		}
		return body
	}
	call(a, http.StatusOK)
	rows, err := d.st.UsageMonitors(t.Context(), ownerID, a.WorkerID)
	if err != nil || len(rows) != 1 || !rows[0].KeepSmall {
		t.Fatalf("selection: %+v %v", rows, err)
	}
	for _, on := range []bool{false, true} {
		change := ops.UsageMonitorSetArgs{WorkerID: a.WorkerID, SessionID: a.SessionID, Revision: rows[0].Revision, Enabled: true, KeepSmall: &on}
		var result ops.UsageMonitorSetResult
		if json.Unmarshal([]byte(call(change, http.StatusOK)), &result) != nil || !result.Enabled || result.ClearUnresolved {
			t.Fatalf("preference result: %+v", result)
		}
		saved, err := d.st.UsageMonitors(t.Context(), ownerID, a.WorkerID)
		if err != nil || saved[0].KeepSmall != on {
			t.Fatalf("offline preference change to %t not saved", on)
		}
	}
}
