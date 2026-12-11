package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// On the real Hub: a plain user is refused the control ops; a Worker that is
// not user-managed refuses people its sessions; the operations of master
// sessions are gone (v0.34.1).
func TestMinionControlOnTheRealHub(t *testing.T) {
	ah := startRemoveHub(t)
	ctx := context.Background()
	alice := ah.user(t, "alice")
	mk := func(name string) store.WorkerRow {
		w := store.WorkerRow{ID: store.NewID(), Pub: mustKey(t).Public(), Name: name, OwnerID: alice,
			Kind: store.WorkerKindPrivate, CreatedAt: time.Now().UnixMilli()}
		if err := ah.st.InsertWorker(ctx, nil, w); err != nil {
			t.Fatal(err)
		}
		return w
	}
	boss, target := mk("boss-box"), mk("ci")
	op := func(user, name string, args map[string]any) apiResp {
		if name != ops.OpControlList {
			args["request_id"] = ops.NewUUIDv7()
		}
		tok, csrf := ah.login(t, user)
		return ah.call(t, "POST", "/api/v1/ops/"+name, args, asSession(tok, csrf))
	}
	if r := op("alice", ops.OpControlList, map[string]any{}); r.code != 403 {
		t.Fatalf("control_list by a user = %d %s, want 403", r.code, r.body)
	}
	for _, gone := range []string{"control_set_master", "control_set_accept", "control_set_bound_master", "control_check",
		"session_control_list", "session_control_set"} {
		if r := op("root", gone, map[string]any{"worker_id": boss.ID}); r.code != 501 || !strings.Contains(r.body, "unsupported_op") {
			t.Fatalf("%s = %d %s, want unsupported_op", gone, r.code, r.body)
		}
	}
	r := op("root", ops.OpControlList, map[string]any{})
	if r.code != 200 || strings.Contains(r.body, "accept") || strings.Contains(r.body, `"masters"`) {
		t.Fatalf("control_list = %d %s", r.code, r.body)
	}
	// Not user-managed: people are refused the Worker's sessions (before routing).
	if r := op("root", ops.OpControlSetWorker, map[string]any{"worker_id": target.ID, "user_managed": false}); r.code != 200 {
		t.Fatalf("set worker = %d %s", r.code, r.body)
	}
	tok, csrf := ah.login(t, "alice")
	r = ah.call(t, "GET", "/api/v1/ops/sessions_list?worker_id="+target.ID, nil, asSession(tok, csrf))
	var env struct {
		Error struct {
			Code proto.Code `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal([]byte(r.body), &env)
	if env.Error.Code != proto.CodeForbidden {
		t.Fatalf("sessions_list on a Worker that is not user-managed = %d %s", r.code, r.body)
	}
	// The other Worker stays user-managed (it is offline: routed, not refused).
	r = ah.call(t, "GET", "/api/v1/ops/sessions_list?worker_id="+boss.ID, nil, asSession(tok, csrf))
	_ = json.Unmarshal([]byte(r.body), &env)
	if env.Error.Code != proto.CodeWorkerOffline {
		t.Fatalf("sessions_list on a user-managed Worker = %d %s", r.code, r.body)
	}
}

func TestOnlyFullWorkersCanBeMasters(t *testing.T) {
	full := workers.Online{Facts: transport.WorkerFacts{Build: "v0.9.0"}}
	old := workers.Online{Features: []string{proto.FeaturePipeCausal, proto.FeatureTextVerbatim}}
	thin := workers.Online{Features: []string{proto.FeatureTextVerbatim}}
	if !canBeMaster(full, true) || !canBeMaster(old, true) || canBeMaster(thin, true) || !canBeMaster(thin, false) {
		t.Fatal("full and 0.8 online = master, thin online = not, offline = may be")
	}
}

// The Hub start converts and drops the tables of Minion control; the
// people switch still works.
func TestMinionControlOnAConvertedHub(t *testing.T) {
	ah, _ := startRemoveHubConverted(t, true)
	ctx := context.Background()
	if !ah.st.AccessConverted() {
		t.Fatal("the Hub did not convert at its start")
	}
	if pending, err := ah.st.AccessRemovalPending(ctx); err != nil || pending {
		t.Fatalf("removal pending = %v, %v", pending, err)
	}
	alice := ah.user(t, "alice")
	w := store.WorkerRow{ID: store.NewID(), Pub: mustKey(t).Public(), Name: "boss-box", OwnerID: alice,
		Kind: store.WorkerKindPrivate, CreatedAt: time.Now().UnixMilli()}
	if err := ah.st.InsertWorker(ctx, nil, w); err != nil {
		t.Fatal(err)
	}
	tok, csrf := ah.login(t, "root")
	r := ah.call(t, "POST", "/api/v1/ops/"+ops.OpControlSetWorker, map[string]any{"request_id": ops.NewUUIDv7(),
		"worker_id": w.ID, "user_managed": false}, asSession(tok, csrf))
	if r.code != 200 {
		t.Fatalf("user_managed = %d %s", r.code, r.body)
	}
	r = ah.call(t, "POST", "/api/v1/ops/"+ops.OpControlSetWorker, map[string]any{"request_id": ops.NewUUIDv7(),
		"worker_id": w.ID, "accept_all": true}, asSession(tok, csrf))
	if r.code != 400 || !strings.Contains(r.body, "refuses members it does not declare") {
		t.Fatalf("accept_all = %d %s, want invalid_argument (no such member)", r.code, r.body)
	}
}
