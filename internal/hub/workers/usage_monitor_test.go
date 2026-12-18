package workers

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func TestUsageMonitorFinalAdmission(t *testing.T) {
	w := wAlicePi1
	expected := Online{WorkerID: w.ID, OwnerID: w.OwnerID, TranscriptHash: []byte("first-connection"),
		Ops:      []string{ops.OpSendText, ops.OpWorkerUsage},
		Features: []string{proto.FeatureUsageMonitorV1, proto.FeatureUsageMonitorModelV1, proto.FeatureSendTextAgentOnly, proto.FeatureSendTextSubmit}}
	slices.Sort(expected.Features)
	target := ops.UsageMonitorTarget{Name: "research", SessionID: ops.UsageID("sid"), Binding: ops.UsageID("birth"),
		Harness: "claude", Provider: "Anthropic", AuthMode: "subscription", AccountID: ops.UsageID("stable"), ExpiresAt: time.Now().Add(30 * time.Second).UnixMilli()}
	a := ops.SendTextArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, Target: ops.Target{WorkerID: w.ID, SessionName: target.Name},
		Text: ops.UsageMonitorPrompt, AgentOnly: true, Submit: true, Monitor: &target}
	for _, tc := range []string{"unchanged", "unmarked", "reconnect", "reassigned", "downgrade", "model downgrade", "pending", "private downgrade", "private"} {
		t.Run(tc, func(t *testing.T) {
			r := newRig(t, nil)
			expected, target, a := expected, target, a
			if tc == "private" || tc == "private downgrade" {
				target.PrivatePrompt = true
				a.Monitor = &target
				expected.Features = proto.NormaliseFeatures(append(slices.Clone(expected.Features), proto.FeatureUsagePrivateMonitorV1))
			}
			r.be.online[w.ID] = expected
			r.be.beforeOpen = func(b *fakeBackend) {
				on := b.online[w.ID]
				switch tc {
				case "reconnect":
					on.TranscriptHash = []byte("replacement")
				case "reassigned":
					on.OwnerID = idBob
				case "model downgrade":
					on.Features = slices.DeleteFunc(slices.Clone(on.Features), func(v string) bool { return v == proto.FeatureUsageMonitorModelV1 })
				case "private downgrade":
					on.Features = slices.DeleteFunc(slices.Clone(on.Features), func(v string) bool { return v == proto.FeatureUsagePrivateMonitorV1 })
				case "downgrade":
					on.Features = nil
				case "pending":
					on.Pending = true
				}
				b.online[w.ID] = on
			}
			st := newFakeStream(resultFrame(t, ops.WriteResult{Outcome: ops.OutcomeDelivered}))
			r.script(st)
			checked := 0
			_, err := r.rt.CallUsageMonitor(t.Context(), expected, a, func(context.Context) (bool, error) {
				checked++
				return tc != "unmarked", nil
			})
			if tc == "unchanged" || tc == "private" {
				if err != nil || checked != 1 {
					t.Fatalf("valid reservation: %v, checks %d", err, checked)
				}
				req := st.request(t)
				if req.RequestID != a.RequestID || req.Origin.Kind != proto.OriginUser || req.Origin.UserID != w.OwnerID || req.Origin.ActorID != "" || req.TargetWorkerID != "" {
					t.Fatalf("wrong owner or stamp: %+v", req)
				}
			} else if tc == "reconnect" && code(err) != proto.CodeWorkerOffline {
				t.Fatalf("same-owner reconnect must allow a later check: %v", err)
			} else if err == nil || len(st.written) != 0 {
				t.Fatalf("stale dispatch wrote %d frames, error %v", len(st.written), err)
			}
		})
	}
	// The same fields may not enter through normal, local or brokered calls.
	r := newRig(t, nil)
	raw, _ := json.Marshal(a)
	for _, args := range []any{a, &a, json.RawMessage(raw)} {
		_, err := r.rt.Call(t.Context(), CallRequest{Principal: routeAlice(), WorkerID: w.ID, Session: target.Name, Op: ops.OpSendText, Args: args})
		if code(err) != proto.CodeForbidden || r.be.openCount() != 0 {
			t.Fatalf("unscheduled operation was admitted: %T, %v", args, err)
		}
	}
}

func TestUsageMaintenanceOnlyScheduledOnOneWorkerLink(t *testing.T) {
	w := wAlicePi1
	until := time.Now().Add(45 * time.Second).UnixMilli()
	on := Online{WorkerID: w.ID, OwnerID: w.OwnerID, TranscriptHash: []byte("original-link"),
		Ops: []string{ops.OpUsageMaintenance}, Features: []string{proto.FeatureUsageMaintenanceV1, proto.FeatureUsageMonitorV1}}
	slices.Sort(on.Features)
	a := ops.UsageMaintenanceArgs{Target: ops.Target{WorkerID: w.ID, SessionName: "research"}, Revision: ops.NewUUIDv7(), AttemptID: ops.NewUUIDv7(),
		Monitor: ops.UsageMonitorTarget{Name: "research", Binding: ops.UsageID("bound"), AccountID: ops.UsageID("user"), SessionID: ops.UsageID("session"), Provider: "Anthropic", Harness: "claude", AuthMode: "subscription", ExpiresAt: until}}
	for _, mode := range []string{"scheduled", "plain", "withdrawn", "downgrade", "replacement", "owner"} {
		t.Run(mode, func(t *testing.T) {
			r := newRig(t, nil)
			r.be.online[w.ID] = on
			r.be.beforeOpen = func(b *fakeBackend) {
				v := b.online[w.ID]
				switch mode {
				case "downgrade":
					v.Features = []string{proto.FeatureUsageMonitorV1}
				case "replacement":
					v.TranscriptHash = []byte("other-link")
				case "owner":
					v.OwnerID = idBob
				}
				b.online[w.ID] = v
			}
			st := newFakeStream(resultFrame(t, ops.UsageMaintenanceResult{Status: "busy"}))
			r.script(st)
			if mode == "plain" {
				raw, _ := json.Marshal(a)
				for _, args := range []any{a, &a, json.RawMessage(raw)} {
					_, err := r.rt.Call(t.Context(), CallRequest{Principal: routeAlice(), WorkerID: w.ID, Session: a.Monitor.Name, Op: ops.OpUsageMaintenance, Args: args})
					if code(err) != proto.CodeForbidden || r.be.openCount() != 0 {
						t.Fatalf("ordinary request admitted: %v", err)
					}
				}
				return
			}
			result, err := r.rt.CallUsageMonitor(t.Context(), on, a, func(context.Context) (bool, error) { return mode != "withdrawn", nil })
			if mode == "scheduled" {
				if err != nil || result.(ops.UsageMaintenanceResult).Status != "busy" {
					t.Fatalf("scheduled result: %v", err)
				}
				req := st.request(t)
				if req.Op != ops.OpUsageMaintenance || req.Origin.Kind != proto.OriginUser || req.Origin.UserID != w.OwnerID || req.Origin.ActorID != "" {
					t.Fatal("wrong owner on maintenance request")
				}
			} else if err == nil || len(st.written) != 0 {
				t.Fatalf("stale dispatch wrote %d frames", len(st.written))
			}
		})
	}
}

func TestUsageContextClearOnlyScheduledOnOneCapableWorkerLink(t *testing.T) {
	w := wAlicePi1
	until := time.Now().Add(45 * time.Second).UnixMilli()
	on := Online{WorkerID: w.ID, OwnerID: w.OwnerID, TranscriptHash: []byte("original-link"),
		Ops: []string{ops.OpUsageContextClear}, Features: []string{proto.FeatureUsageContextClearV1, proto.FeatureUsageMonitorV1}}
	slices.Sort(on.Features)
	a := ops.UsageContextClearArgs{Target: ops.Target{WorkerID: w.ID, SessionName: "research"}, Revision: ops.NewUUIDv7(), AttemptID: ops.NewUUIDv7(),
		Monitor: ops.UsageMonitorTarget{Name: "research", Binding: ops.UsageID("bound"), AccountID: ops.UsageID("user"), SessionID: ops.UsageID("session"), Provider: "Anthropic", Harness: "claude", AuthMode: "subscription", ExpiresAt: until}}
	for _, mode := range []string{"scheduled", "plain", "older", "withdrawn", "downgrade", "replacement", "owner"} {
		t.Run(mode, func(t *testing.T) {
			r := newRig(t, nil)
			expected := on
			if mode == "older" {
				expected.Features = []string{proto.FeatureUsageMaintenanceV1, proto.FeatureUsageMonitorV1}
			}
			r.be.online[w.ID] = expected
			r.be.beforeOpen = func(b *fakeBackend) {
				v := b.online[w.ID]
				switch mode {
				case "downgrade":
					v.Features = []string{proto.FeatureUsageMonitorV1}
				case "replacement":
					v.TranscriptHash = []byte("other-link")
				case "owner":
					v.OwnerID = idBob
				}
				b.online[w.ID] = v
			}
			st := newFakeStream(resultFrame(t, ops.UsageContextClearResult{Status: "busy"}))
			r.script(st)
			if mode == "plain" {
				raw, _ := json.Marshal(a)
				for _, args := range []any{a, &a, json.RawMessage(raw)} {
					_, err := r.rt.Call(t.Context(), CallRequest{Principal: routeAlice(), WorkerID: w.ID, Session: a.Monitor.Name, Op: ops.OpUsageContextClear, Args: args})
					if code(err) != proto.CodeForbidden || r.be.openCount() != 0 {
						t.Fatalf("ordinary request admitted: %v", err)
					}
				}
				return
			}
			result, err := r.rt.CallUsageMonitor(t.Context(), expected, a, func(context.Context) (bool, error) { return mode != "withdrawn", nil })
			if mode == "scheduled" {
				if err != nil || result.(ops.UsageContextClearResult).Status != "busy" {
					t.Fatalf("scheduled result: %v", err)
				}
				req := st.request(t)
				if req.Op != ops.OpUsageContextClear || req.Origin.Kind != proto.OriginUser || req.Origin.UserID != w.OwnerID || req.Origin.ActorID != "" {
					t.Fatal("wrong owner on context clear request")
				}
			} else if err == nil || len(st.written) != 0 || mode == "older" && r.be.openCount() != 0 {
				t.Fatalf("stale or unsupported dispatch wrote %d frames", len(st.written))
			}
		})
	}
}
