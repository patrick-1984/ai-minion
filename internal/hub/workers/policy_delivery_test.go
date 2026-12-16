package workers

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// memPolicyStore is a PolicyDeliveryStore in memory.
type memPolicyStore struct {
	mu         sync.Mutex
	unattended bool
	migrateAsk bool
	del        store.PolicyDelivery
	has        bool
	applied    chan uint64
}

func (m *memPolicyStore) IsWorkerUnattended(context.Context, string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.unattended, nil
}

func (m *memPolicyStore) WorkerAskMigrated(context.Context, string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.migrateAsk, nil
}

func (m *memPolicyStore) WorkerPolicyDelivery(context.Context, string) (store.PolicyDelivery, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.del, m.has, nil
}

func (m *memPolicyStore) MarkWorkerPolicyApplied(_ context.Context, _ string, rev uint64) error {
	m.mu.Lock()
	if rev == m.del.Revision {
		m.del.Applied = rev
	}
	m.mu.Unlock()
	m.applied <- rev
	return nil
}

func (m *memPolicyStore) change(on bool) {
	m.mu.Lock()
	m.unattended, m.has = on, true
	m.del.Revision++
	m.mu.Unlock()
}

func policyOnline(id string, features ...string) Online {
	on := rbOnline(id, "alice", 7)
	on.Features = features
	return on
}

func policyAck(body json.RawMessage) any {
	var f proto.HubPolicyApply
	_ = json.Unmarshal(body, &f)
	res, _ := json.Marshal(proto.HubPolicyAck{Revision: f.Revision})
	return OpResult{Type: proto.TypeOpResult, Result: res}
}

func waitApplied(t *testing.T, ch chan uint64) uint64 {
	t.Helper()
	select {
	case rev := <-ch:
		return rev
	case <-time.After(5 * time.Second):
		t.Fatal("the delivery was not acknowledged")
	}
	return 0
}

// D10: a change is sent live on the existing connection, which stays open;
// the revision is recorded as applied only after the Worker's acknowledgement.
func TestPolicyDeliveryIsLiveAndAcknowledged(t *testing.T) {
	hs, w := newRBPair(t, policyAck)
	r := NewRegistry()
	on := policyOnline("w1", proto.FeatureHubPolicyV1)
	r.Add(on, hs)
	st := &memPolicyStore{applied: make(chan uint64, 4)}
	d := NewPolicyDelivery(t.Context(), st, r, nil)
	st.change(true)
	d.Deliver("w1")
	if rev := waitApplied(t, st.applied); rev != 1 {
		t.Fatalf("applied %d", rev)
	}
	var f proto.HubPolicyApply
	if err := json.Unmarshal(<-w.frames, &f); err != nil || f.Type != proto.TypeHubPolicyApply || f.WorkerID != "w1" || !f.Unattended || f.Revision != 1 {
		t.Fatalf("frame %+v (%v)", f, err)
	}
	select {
	case <-hs.Done():
		t.Fatal("the delivery ended the connection")
	default:
	}
	if !r.IsOnline("w1") {
		t.Fatal("the Worker went offline")
	}
	// Removal is a change too.
	st.change(false)
	d.Deliver("w1")
	if rev := waitApplied(t, st.applied); rev != 2 {
		t.Fatalf("applied %d", rev)
	}
	del, ok, _ := st.WorkerPolicyDelivery(t.Context(), "w1")
	if got := PolicyState(del, ok, on, true); got != PolicyStateApplied {
		t.Fatalf("state %q", got)
	}
}

// A refused or lost delivery is retried; nothing is marked applied before the
// acknowledgement.
func TestPolicyDeliveryRetries(t *testing.T) {
	var calls atomic.Int32
	hs, _ := newRBPair(t, func(body json.RawMessage) any {
		if calls.Add(1) == 1 {
			return proto.ErrorFrame{Type: proto.TypeError, Code: proto.CodeInternal, Message: "disk full"}
		}
		return policyAck(body)
	})
	r := NewRegistry()
	r.Add(policyOnline("w1", proto.FeatureHubPolicyV1), hs)
	st := &memPolicyStore{applied: make(chan uint64, 4)}
	d := NewPolicyDelivery(t.Context(), st, r, nil)
	d.delays = []time.Duration{10 * time.Millisecond}
	st.change(true)
	d.Deliver("w1")
	if rev := waitApplied(t, st.applied); rev != 1 || calls.Load() < 2 {
		t.Fatalf("applied %d after %d calls", rev, calls.Load())
	}
}

// A Worker without the feature gets no frame (unsupported); an offline
// Worker gets the change when it connects (the registry hook).
func TestPolicyDeliveryUnsupportedAndReconnect(t *testing.T) {
	hs, w := newRBPair(t, policyAck)
	r := NewRegistry()
	st := &memPolicyStore{applied: make(chan uint64, 4)}
	d := NewPolicyDelivery(t.Context(), st, r, nil)
	old := policyOnline("w1")
	r.Add(old, hs)
	st.change(true)
	d.Deliver("w1")
	time.Sleep(50 * time.Millisecond)
	select {
	case <-w.frames:
		t.Fatal("a Worker without the feature got the frame")
	default:
	}
	del, ok, _ := st.WorkerPolicyDelivery(t.Context(), "w1")
	if got := PolicyState(del, ok, old, true); got != PolicyStateUnsupported {
		t.Fatalf("state %q", got)
	}
	if got := PolicyState(del, ok, Online{}, false); got != PolicyStateSaved {
		t.Fatalf("offline state %q", got)
	}
	// The Worker reconnects with the feature: the hook delivers.
	hs2, _ := newRBPair(t, policyAck)
	on := policyOnline("w1", proto.FeatureHubPolicyV1)
	on.TranscriptHash[0] = 9
	r.Add(on, hs2)
	if rev := waitApplied(t, st.applied); rev != 1 {
		t.Fatalf("applied %d", rev)
	}
	if got := PolicyState(store.PolicyDelivery{Revision: 2, Applied: 1}, true, on, true); got != PolicyStatePending {
		t.Fatalf("pending state %q", got)
	}
}

// Gate finding 24: the frame states the Hub's side of file transfer.
func TestPolicyDeliveryCarriesTheHubFileRule(t *testing.T) {
	hs, w := newRBPair(t, policyAck)
	r := NewRegistry()
	r.Add(policyOnline("w1", proto.FeatureHubPolicyV1), hs)
	st := &memPolicyStore{applied: make(chan uint64, 4)}
	d := NewPolicyDelivery(t.Context(), st, r, nil)
	d.UseFiles(func(context.Context, string) (ops.HubFileRule, error) {
		return ops.HubFileRuleOf(ops.FilePolicyPushOnly, ""), nil
	})
	st.change(false)
	d.DeliverAll()
	waitApplied(t, st.applied)
	var f proto.HubPolicyApply
	if err := json.Unmarshal(<-w.frames, &f); err != nil || f.FilesSend != ops.FileRuleHubOff || f.FilesReceive != ops.FileRuleAllowed {
		t.Fatalf("frame %+v (%v)", f, err)
	}
}
