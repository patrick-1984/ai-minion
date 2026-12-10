package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// replacedBy reads the pointer of a refusal of an old operation.
func replacedBy(t *testing.T, body string) (proto.Code, string, string) {
	t.Helper()
	var e struct {
		Error struct {
			Code    proto.Code     `json:"code"`
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &e); err != nil {
		t.Fatalf("not an error body: %s", body)
	}
	use, _ := e.Error.Details["replaced_by"].(string)
	page, _ := e.Error.Details["page"].(string)
	return e.Error.Code, use, page
}

// On a Hub that is not converted the old operations work as in v0.33; once
// it is converted each of them is refused with conflict and a pointer, the
// user-managed switch still works, and control_list shows only it.
func TestOldControlOperationsOnAConvertedHub(t *testing.T) {
	k := newSessionControlStack(t)
	ctx := context.Background()
	boss, target := k.worker(k.admin, "boss", store.WorkerKindPrivate), k.worker(k.admin, "ci", store.WorkerKindPrivate)
	k.as(k.admin)
	master := map[string]any{"worker_id": boss.ID, "session_name": "boss", "master": true}
	accept := map[string]any{"worker_id": target.ID, "source_worker_id": boss.ID, "accept": true}
	for name, c := range map[string]struct {
		op   string
		args map[string]any
	}{"master": {ops.OpControlSetMaster, master}, "accept": {ops.OpControlSetAccept, accept}} {
		if code, body := k.call(c.op, c.args); code != http.StatusOK {
			t.Fatalf("%s before the conversion = %d %s", name, code, body)
		}
	}
	if code, body := k.call(ops.OpSessionControlList, map[string]any{}); code != http.StatusOK || !strings.Contains(body, boss.ID) {
		t.Fatalf("session_control_list before the conversion = %d %s", code, body)
	}

	if _, err := k.st.ConvertAccess(ctx, store.ConvertOptions{}); err != nil {
		t.Fatal(err)
	}
	refused := []struct {
		op, use string
		args    map[string]any
	}{
		{ops.OpControlSetMaster, ops.OpGrantSet, map[string]any{"worker_id": boss.ID, "session_name": "boss", "master": false}},
		{ops.OpControlSetAccept, ops.OpGrantSet, map[string]any{"worker_id": target.ID, "source_worker_id": boss.ID, "accept": false}},
		{ops.OpControlCheck, ops.OpAccessExplain, map[string]any{"worker_id": target.ID, "session_name": "build"}},
		{ops.OpSessionControlList, ops.OpGrantList + " and " + ops.OpGrantSet, map[string]any{}},
		{ops.OpSessionControlSet, ops.OpGrantList + " and " + ops.OpGrantSet, map[string]any{"worker_id": boss.ID, "session_name": "boss", "targets": []any{}}},
		{ops.OpControlSetWorker, ops.OpGrantSet, map[string]any{"worker_id": target.ID, "accept_all": true}},
	}
	for _, c := range refused {
		code, body := k.call(c.op, c.args)
		if code != http.StatusConflict {
			t.Errorf("%s on a converted Hub = %d %s", c.op, code, body)
			continue
		}
		if got, use, page := replacedBy(t, body); got != proto.CodeConflict || use != c.use || page != AccessPage {
			t.Errorf("%s: code %s, replaced by %q, page %q", c.op, got, use, page)
		}
	}
	// The master session was not deleted by the refused call: the old
	// tables stay as they were, unread.
	if m, err := k.st.MasterSession(ctx, boss.ID, "boss"); err != nil || m.SessionName != "boss" {
		t.Fatalf("the refused call changed the old tables: %+v, %v", m, err)
	}
	// The people switch stays (and a stale accept-all precondition is no
	// precondition any more).
	off := false
	if code, body := k.call(ops.OpControlSetWorker, map[string]any{"worker_id": target.ID, "user_managed": off, "if_accept_all": true}); code != http.StatusOK {
		t.Fatalf("user_managed on a converted Hub = %d %s", code, body)
	}
	if c, err := k.st.WorkerControl(ctx, target.ID); err != nil || c.UserManaged {
		t.Fatalf("user_managed = %+v, %v", c, err)
	}
	code, body := k.call(ops.OpControlList, map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("control_list = %d %s", code, body)
	}
	var list ops.ControlListResult
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatal(err)
	}
	for _, w := range list.Workers {
		if len(w.Masters) != 0 || len(w.Accepts) != 0 || w.AcceptAll || w.BoundMasters != nil {
			t.Errorf("control_list of a converted Hub shows old settings: %+v", w)
		}
		if w.WorkerID == target.ID && w.UserManaged {
			t.Errorf("control_list lost the switch: %+v", w)
		}
	}
}

// control_set_bound_master is refused on a converted Hub, before the live lane
// is asked; on a Hub that is not converted it reaches the lane.
func TestBoundMasterOperationOnAConvertedHub(t *testing.T) {
	k := newKindStack(t)
	cat := ops.NewRegistry()
	op, ok := ops.Lookup(ops.OpControlSetBoundMaster)
	if !ok {
		t.Fatal("no control_set_bound_master")
	}
	cat.Register(op)
	handlers := NewRegistry(cat)
	calls := 0
	if err := RegisterBoundMaster(handlers, k.st, func(context.Context, store.WorkerRow, ops.ControlSetBoundMasterArgs, string) (bool, error) {
		calls++
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	k.mux = http.NewServeMux()
	d := &Dispatcher{Catalog: cat, Handlers: handlers, Auth: k.authn, Authz: k.az, Audit: k.audit, Log: testLogger(&strings.Builder{})}
	if _, err := NewRouter(d, k.mux); err != nil {
		t.Fatal(err)
	}
	w := k.worker(k.admin, "boss", store.WorkerKindPrivate)
	k.as(k.admin)
	args := func() map[string]any {
		return map[string]any{"worker_id": w.ID, "session_name": "boss", "incarnation_id": "0123456789abcdef0123456789abcdef",
			"master": true, "if_generation": 0}
	}
	if code, body := k.call(ops.OpControlSetBoundMaster, args()); code != http.StatusOK || calls != 1 {
		t.Fatalf("before the conversion = %d %s (lane asked %d times)", code, body, calls)
	}
	if _, err := k.st.ConvertAccess(context.Background(), store.ConvertOptions{}); err != nil {
		t.Fatal(err)
	}
	code, body := k.call(ops.OpControlSetBoundMaster, args())
	if code != http.StatusConflict || calls != 1 {
		t.Fatalf("on a converted Hub = %d %s (lane asked %d times)", code, body, calls)
	}
	if _, use, _ := replacedBy(t, body); !strings.Contains(use, ops.OpGrantBind) {
		t.Fatalf("pointer = %q", use)
	}
}
