package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// actionDecider allows the actions it lists, for every principal and resource,
// and records the resources.
type actionDecider struct {
	allow map[ops.Action]bool
	seen  []authz.Resource
}

func (d *actionDecider) Decide(_ context.Context, _ authz.Principal, accepted ops.ActionSet, res authz.Resource) error {
	d.seen = append(d.seen, res)
	for a := range d.allow {
		if accepted.Permits(a) {
			return nil
		}
	}
	return proto.NewError(proto.CodeForbidden, "no")
}

// D9: each action is the Hub's decision for this caller and destination; the
// People and API keys switch refuses session actions of people; a key's
// missing action, expiry and session limit and a session's grants with their
// expiry are reported.
func TestWorkerRightsGet(t *testing.T) {
	wid, ctx := ops.NewUUIDv7(), context.Background()
	all := map[ops.Action]bool{ops.ActionRead: true, ops.ActionOperate: true, ops.ActionFileRead: true, ops.ActionFileWrite: true, ops.ActionAppInstall: true}
	rights := func(r ops.WorkerRightsGetResult) map[ops.Action]ops.WorkerRight {
		out := map[ops.Action]ops.WorkerRight{}
		for _, x := range r.Rights {
			out[x.Action] = x
		}
		return out
	}

	// The owner, People and API keys on.
	h := workerRightsHandlers{deps: WorkerRightsDeps{Decider: &actionDecider{allow: all}}}
	res, err := h.get(ctx, &Call{Principal: authz.NewSessionPrincipal("alice")}, ops.WorkerRightsGetArgs{WorkerID: wid})
	if err != nil || len(res.Rights) != 5 {
		t.Fatalf("owner = %+v, %v", res, err)
	}
	for a, r := range rights(res) {
		if !r.Allowed {
			t.Errorf("owner %s refused: %s", a, r.Reason)
		}
	}

	// People and API keys off: view and type are refused, with the reason.
	off := workerRightsHandlers{deps: WorkerRightsDeps{Decider: &actionDecider{allow: all},
		UserManaged: func(context.Context, string) (bool, error) { return false, nil }}}
	res, _ = off.get(ctx, &Call{Principal: authz.NewSessionPrincipal("alice")}, ops.WorkerRightsGetArgs{WorkerID: wid})
	r := rights(res)
	if r[ops.ActionRead].Allowed || r[ops.ActionOperate].Allowed || !strings.Contains(r[ops.ActionOperate].Reason, "People and API keys is off") ||
		!r[ops.ActionFileWrite].Allowed {
		t.Errorf("people off = %+v", res.Rights)
	}

	// An API key without app_install, limited to one session, with an expiry.
	exp := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	key := store.APIKeyRow{ID: "k1", Actions: []string{"file_read", "file_write", "read"}, ExpiresAt: exp.UnixMilli(),
		Scopes: []store.APIKeyScopeRow{{Kind: ops.KeyResourceSession, WorkerID: wid, SessionName: "work"}}}
	d := &actionDecider{allow: map[ops.Action]bool{ops.ActionRead: true}}
	kh := workerRightsHandlers{deps: WorkerRightsDeps{Decider: d,
		APIKey: func(context.Context, string) (store.APIKeyRow, error) { return key, nil }}}
	p := authz.NewAPIKeyPrincipal("alice", nil, "").WithKeyID("k1")
	res, err = kh.get(ctx, &Call{Principal: p}, ops.WorkerRightsGetArgs{WorkerID: wid, Session: "work"})
	if err != nil {
		t.Fatal(err)
	}
	r = rights(res)
	if !strings.Contains(r[ops.ActionAppInstall].Reason, "does not name app_install") || res.KeyExpiresAt == nil ||
		!time.Time(*res.KeyExpiresAt).Equal(exp) || len(res.KeySessions) != 1 || res.KeySessions[0] != "work" {
		t.Errorf("key = %+v", res)
	}
	if sr, ok := d.seen[0].(authz.SessionResource); !ok || sr.Name != "work" || sr.WorkerID != wid {
		t.Errorf("decided on %#v, want the session", d.seen[0])
	}

	// A calling session with grants: those on this Worker, with their expiry.
	g := authz.DirectGrant{ID: "g1", TargetWorkerID: wid, TargetSession: "work", Level: authz.LevelControl, ExpiresAt: &exp, FilesPush: true}
	other := authz.DirectGrant{ID: "g2", TargetWorkerID: ops.NewUUIDv7(), Level: authz.LevelView}
	wp := authz.NewWorkerSessionPrincipal(ops.NewUUIDv7(), "main", nil, []authz.DirectGrant{g, other})
	res, _ = h.get(ctx, &Call{Principal: wp}, ops.WorkerRightsGetArgs{WorkerID: wid})
	if len(res.Grants) != 1 || res.Grants[0].ID != "g1" || res.Grants[0].Level != "control" || res.Grants[0].ExpiresAt == nil ||
		len(res.Grants[0].Flags) != 1 || res.Grants[0].Flags[0] != ops.FlagFilesPush {
		t.Errorf("grants = %+v", res.Grants)
	}
}
