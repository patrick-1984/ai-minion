package workers

import (
	"context"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func retireRequestWithReason(reason string) map[string]any {
	rq := retireRequest()
	rq["args"].(map[string]any)["reason"] = reason
	return rq
}

// A Worker that leaves its Hub on `minion worker reset` or `worker up
// --replace` (P6) is retired like any other, and the audit record names its
// reason; a reason the Hub does not know retires the Worker without one.
func TestWorkerLeaveReasonIsAuditedWithTheRetirement(t *testing.T) {
	for _, tc := range []struct{ reason, detail string }{
		{ops.RetireReasonReset, "reason=reset"},
		{ops.RetireReasonReplace, "reason=replace"},
		{"something else", ""},
	} {
		h := newTestHub(t, nil)
		key := newKey(t)
		w := h.enrol(key, "owner-1", "pi")
		sess := h.admitted(key)
		eventually(t, "the Worker to be online", func() bool { return h.svc.Registry().IsOnline(w.ID) })
		if typ, body := callOnce(t, sess, retireRequestWithReason(tc.reason)); typ != proto.TypeOpResult {
			t.Fatalf("reason %q: answer = %s", tc.reason, body)
		}
		if _, err := h.st.TombstoneByPub(context.Background(), key.Public()); err != nil {
			t.Errorf("reason %q: no tombstone: %v", tc.reason, err)
		}
		page, err := h.audit.List(context.Background(), audit.Filter{Action: ops.OpWorkerRetire})
		if err != nil || len(page.Events) != 1 || page.Events[0].Detail != tc.detail {
			t.Errorf("reason %q: audit = %+v err=%v, want detail %q", tc.reason, page, err, tc.detail)
		}
	}
}

// The Hub's removal (the one the Hub module installs, which audits inside its
// transaction) records the reason in its worker.remove record.
func TestWorkerLeaveReasonReachesTheRemovalAuditRecord(t *testing.T) {
	h := newTestHub(t, nil)
	key := newKey(t)
	w := h.enrol(key, "owner-1", "pi")
	rm, err := NewRemover(RemoveConfig{Store: h.st, Auditor: h.audit})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.SetRemoveWorker(func(ctx context.Context, id, by, reason string, _ int64) error {
		_, err := rm.Remove(ctx, RemoveActor{ID: by, Reason: reason}, id)
		return err
	}, true)
	sess := h.admitted(key)
	eventually(t, "the Worker to be online", func() bool { return h.svc.Registry().IsOnline(w.ID) })
	if typ, body := callOnce(t, sess, retireRequestWithReason(ops.RetireReasonReplace)); typ != proto.TypeOpResult {
		t.Fatalf("answer = %s", body)
	}
	page, err := h.audit.List(context.Background(), audit.Filter{Action: AuditActionWorkerRemove})
	if err != nil || len(page.Events) != 1 {
		t.Fatalf("audit = %+v err=%v", page, err)
	}
	if e := page.Events[0]; e.Actor != "worker:"+w.ID || e.Target != w.ID || e.Detail != "reason=replace" {
		t.Errorf("event = %+v", e)
	}
}
