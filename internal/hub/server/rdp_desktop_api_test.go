package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/testutil/hubstore"
)

// A saved RDP desktop on a complete Hub: listed to its owner as a desktop
// Worker, refused by every generic Worker boundary with a stable code, and
// managed only by the owner's own direct browser session.
func TestRDPDesktopWorkerRoutingRefusals(t *testing.T) {
	t.Setenv("MINION_ADMIN_USERNAME", "root")
	t.Setenv("MINION_ADMIN_PASSWORD", dashRootPassword)
	reg := DefaultRegistry.Clone()
	d := &dashHub{t: t}
	if err := reg.Register("grab_desktop", 95, func(_ context.Context, env *Env) error {
		var err error
		if d.st, err = Require[*store.Store](env); err != nil {
			return err
		}
		d.mgr, err = Require[*session.Manager](env)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	d.h = startHub(t, &Config{DataDir: hubstore.Dir(t)}, reg)
	d.hc = newHubClient(t, d.h, "https")
	root, _ := d.login("root")
	rootID := d.userID("root")

	type reply struct {
		code int
		body string
		err  struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
	}
	call := func(op string, args any, hdr map[string]string) reply {
		t.Helper()
		code, body, _ := d.hc.do("POST", "/api/v1/ops/"+op, args, hdr)
		r := reply{code: code, body: body}
		var env struct {
			Error *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(body), &env) == nil && env.Error != nil {
			r.err.Code, r.err.Message = env.Error.Code, env.Error.Message
		}
		return r
	}
	saved := call(ops.OpRDPManage, map[string]any{"action": "save", "address": "desktop.example", "username": "fixture", "save_key": ops.NewUUIDv7()}, root)
	var res ops.RDPManageResult
	if saved.code != 200 || json.Unmarshal([]byte(saved.body), &res) != nil || res.Saved == nil {
		t.Fatalf("save = %d %s", saved.code, saved.body)
	}
	desk := res.Saved.WorkerID

	// The owner sees a desktop Worker with its own readiness; it is never online.
	list := call(ops.OpWorkersList, map[string]any{"all": true}, root)
	var wl ops.WorkersListResult
	if list.code != 200 || json.Unmarshal([]byte(list.body), &wl) != nil {
		t.Fatalf("workers_list = %d %s", list.code, list.body)
	}
	found := false
	for _, w := range wl.Workers {
		if w.ID == desk {
			found = true
			if w.Online || w.Kind != ops.WorkerKindDesktop || w.Desktop == nil || w.Desktop.State != ops.RDPDesktopSignInNeeded || len(w.Ops) != 0 {
				t.Fatalf("desktop Worker listed as %+v", w)
			}
		}
	}
	if !found {
		t.Fatal("the saved desktop is not listed as a Worker")
	}

	// Every generic Worker boundary refuses it with unsupported_op naming rdp_list.
	other := (&dashHub{t: t, st: d.st}).user("other-owner")
	for name, c := range map[string]struct {
		op   string
		args any
	}{
		"sessions_list": {ops.OpSessionsList, map[string]any{"worker_id": desk}},
		"send_text":     {ops.OpSendText, map[string]any{"target": map[string]any{"worker_id": desk, "session_name": "main"}, "text": "hello", "request_id": ops.NewUUIDv7()}},
		"file_list":     {ops.OpFileList, map[string]any{"target": map[string]any{"worker_id": desk, "session_name": "main"}}},
		"worker_update": {ops.OpWorkerUpdate, map[string]any{"worker_id": desk, "version": "v0.0.1"}},
		"reassign":      {ops.OpWorkerReassign, map[string]any{"worker_id": desk, "user_id": other, "request_id": ops.NewUUIDv7()}},
		"remove":        {ops.OpWorkerRemove, map[string]any{"worker_id": desk, "request_id": ops.NewUUIDv7()}},
		"grant target":  {ops.OpGrantSet, map[string]any{"source_scope": "everyone", "target_worker_id": desk, "level": "view", "request_id": ops.NewUUIDv7()}},
		"grant source":  {ops.OpGrantSet, map[string]any{"source_scope": "session", "source_worker_id": desk, "source_session": "main", "target_worker_id": ops.NewUUIDv7(), "level": "control", "request_id": ops.NewUUIDv7()}},
		"key binding": {ops.OpAPIKeyCreate, map[string]any{"name": "bound", "never": true, "actions": []string{"read"}, "bound_worker_id": desk,
			"resources": []map[string]any{{"kind": "worker", "worker_id": desk}}}},
	} {
		r := call(c.op, c.args, root)
		if r.err.Code != string(proto.CodeUnsupportedOp) || !strings.Contains(r.err.Message, "rdp_list") {
			t.Errorf("%s on a desktop Worker = %d %s", name, r.code, r.body)
		}
	}
	if rows, _ := d.st.RDPDesktops(context.Background(), rootID); len(rows) != 1 || rows[0].OwnerID != rootID {
		t.Fatal("a refused operation changed the desktop")
	}

	// Round 2, finding 9: an enrolled Worker cannot take the desktop's name,
	// and a textual target naming the desktop never routes to a Worker.
	idKey, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := d.st.InsertWorker(context.Background(), nil, store.WorkerRow{ID: store.NewID(), Pub: idKey.Public(), Name: res.Saved.WorkerName,
		OwnerID: rootID, Kind: store.WorkerKindPrivate, CreatedAt: 1}); !errors.Is(err, store.ErrWorkerNameTaken) {
		t.Fatalf("an enrolled Worker took the desktop's name: %v", err)
	}
	if r := call(ops.OpSendText, map[string]any{"target": res.Saved.WorkerName + ":main", "text": "hello", "request_id": ops.NewUUIDv7()}, root); r.err.Code != string(proto.CodeUnsupportedOp) {
		t.Fatalf("a textual desktop target = %d %s", r.code, r.body)
	}

	// A foreign administrator: no desktop in its list, an unknown Worker to it.
	d.sqlExec("INSERT INTO user_roles(user_id,role,source) VALUES (?,'admin','local')", other)
	foreign, _ := d.login("other-owner")
	if r := call(ops.OpWorkersList, map[string]any{"all": true}, foreign); strings.Contains(r.body, desk) {
		t.Fatal("another administrator lists the desktop")
	}
	if r := call(ops.OpSessionsList, map[string]any{"worker_id": desk}, foreign); r.err.Code == string(proto.CodeUnsupportedOp) || r.code == 200 {
		t.Fatalf("a foreign administrator learned of the desktop: %d %s", r.code, r.body)
	}
	if r := call(ops.OpRDPManage, map[string]any{"action": "pause", "desktop_worker_id": desk}, foreign); r.code == 200 {
		t.Fatal("a foreign administrator paused the desktop")
	}

	// An API key of the owner neither lists, manages nor uses it.
	key := call(ops.OpAPIKeyCreate, map[string]any{"name": "reader", "never": true, "actions": []string{"read"},
		"resources": []map[string]any{{"kind": "user", "user_id": rootID}}}, root)
	var created ops.APIKeyCreateResult
	if key.code != 200 || json.Unmarshal([]byte(key.body), &created) != nil || created.Key == "" {
		t.Fatalf("apikey_create = %d %s", key.code, key.body)
	}
	bearer := asKey(created.Key)
	if r := call(ops.OpWorkersList, map[string]any{}, bearer); r.code != 200 || strings.Contains(r.body, desk) {
		t.Fatalf("an API key listed the desktop Worker: %d %s", r.code, r.body)
	}
	for _, c := range []struct {
		op   string
		args any
	}{
		{ops.OpRDPManage, map[string]any{"action": "grant", "desktop_worker_id": desk, "worker_id": ops.NewUUIDv7(), "access": "view"}},
		{ops.OpRDPList, map[string]any{}},
	} {
		if r := call(c.op, c.args, bearer); r.code == 200 || r.err.Code != string(proto.CodeForbidden) {
			t.Errorf("API key %s = %d %s", c.op, r.code, r.body)
		}
	}

	// A scoped API key of the owner gets the same answer for the desktop ID
	// as for an unknown Worker ID (review follow-up 12).
	real := d.enrol("root-real", rootID, store.WorkerKindPrivate)
	scoped := call(ops.OpAPIKeyCreate, map[string]any{"name": "scoped", "never": true, "actions": []string{"read"},
		"resources": []map[string]any{{"kind": "worker", "worker_id": real}}}, root)
	var scopedKey ops.APIKeyCreateResult
	if scoped.code != 200 || json.Unmarshal([]byte(scoped.body), &scopedKey) != nil {
		t.Fatalf("scoped apikey_create = %d %s", scoped.code, scoped.body)
	}
	hidden := call(ops.OpSessionsList, map[string]any{"worker_id": desk}, asKey(scopedKey.Key))
	unknown := call(ops.OpSessionsList, map[string]any{"worker_id": ops.NewUUIDv7()}, asKey(scopedKey.Key))
	if hidden.code != unknown.code || hidden.err != unknown.err || hidden.err.Code == string(proto.CodeUnsupportedOp) {
		t.Fatalf("a scoped key told a desktop from an unknown Worker: %d %s / %d %s", hidden.code, hidden.body, unknown.code, unknown.body)
	}

	// Act-as: the administrator's browser acting as someone else manages nothing.
	member := (&dashHub{t: t, st: d.st}).user("acted-member")
	actor, _ := d.login("root")
	if r := call(ops.OpActAsStart, map[string]any{"user_id": member, "request_id": ops.NewUUIDv7()}, actor); r.code != 200 {
		t.Fatalf("act_as_start = %d %s", r.code, r.body)
	}
	if r := call(ops.OpRDPManage, map[string]any{"action": "save", "address": "desktop.example", "username": "fixture", "save_key": ops.NewUUIDv7()}, actor); r.code == 200 || r.err.Code != string(proto.CodeForbidden) {
		t.Fatalf("act-as save = %d %s", r.code, r.body)
	}

	// A demoted owner (admin role removed, user role kept) manages nothing.
	d.sqlExec("INSERT INTO user_roles(user_id,role,source) VALUES (?,'user','local')", rootID)
	d.sqlExec("DELETE FROM user_roles WHERE user_id=? AND role='admin'", rootID)
	if r := call(ops.OpRDPManage, map[string]any{"action": "pause", "desktop_worker_id": desk}, root); r.code == 200 || r.err.Code != string(proto.CodeForbidden) {
		t.Fatalf("demoted owner pause = %d %s", r.code, r.body)
	}
}

func (d *dashHub) sqlExec(stmt string, args ...any) {
	d.t.Helper()
	if _, err := d.st.DB().Exec(stmt, args...); err != nil {
		d.t.Fatal(err)
	}
}
