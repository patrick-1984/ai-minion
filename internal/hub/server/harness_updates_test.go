package server

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/testutil/hubstore"
)

type fakeHarnessDecider struct {
	owner   string
	manager string
}

func (f fakeHarnessDecider) DecideOwner(_ context.Context, p authz.Principal, _ ops.ActionSet, _ authz.Resource) (string, error) {
	if p.UserID != f.owner && p.UserID != f.manager && p.UserID != "grantee" {
		return "", proto.NewError(proto.CodeNotFound, "not found")
	}
	return f.owner, nil
}

func (f fakeHarnessDecider) Decide(_ context.Context, p authz.Principal, _ ops.ActionSet, _ authz.Resource) error {
	if p.UserID == f.manager {
		return nil
	}
	return proto.NewError(proto.CodeForbidden, "not allowed")
}

// The owner and an administrator may switch a Worker's harness updates; a
// grantee with operate, a stranger, a Worker identity and an act-as session
// may not.
func TestHarnessUpdatesSwitchIsOwnerOrAdministrator(t *testing.T) {
	az := fakeHarnessDecider{owner: "owner", manager: "admin"}
	w := ops.NewUUIDv7()
	for _, tc := range []struct {
		name  string
		p     authz.Principal
		actor string
		ok    bool
	}{
		{"owner", authz.NewSessionPrincipal("owner"), "owner", true},
		{"administrator", authz.NewSessionPrincipal("admin"), "admin", true},
		{"grantee", authz.NewSessionPrincipal("grantee"), "grantee", false},
		{"stranger", authz.NewSessionPrincipal("stranger"), "stranger", false},
		{"worker", authz.NewWorkerPrincipal(w), "w", false},
		{"no actor", authz.NewSessionPrincipal("owner"), "", false},
	} {
		if err := allowHarnessUpdatesSet(t.Context(), az, tc.p, tc.actor, w); (err == nil) != tc.ok {
			t.Errorf("%s: allowed = %v", tc.name, err == nil)
		}
	}
	actAs := authz.NewSessionPrincipal("owner")
	actAs.ActorID = "admin"
	if allowHarnessUpdatesSet(t.Context(), az, actAs, "admin", w) == nil {
		t.Error("an act-as session was allowed")
	}
}

// The scheduler sends the stored switch to a Worker that announces the
// feature, records its answer and skips an older Worker.
func TestHarnessUpdatesSchedulerSendsTheSwitch(t *testing.T) {
	st := openHubStoreForTest(t)
	workerID, ownerID := hubTestWorker(t, st)
	if err := st.SetWorkerHarnessUpdates(t.Context(), workerID, false, ownerID); err != nil {
		t.Fatal(err)
	}
	var sent []ops.HarnessUpdatesArgs
	now := time.Now().UnixMilli()
	s := &harnessUpdatesScheduler{db: st, log: discardLogger(), pending: map[string]bool{}, wake: make(chan struct{}, 1),
		call: func(_ context.Context, _ workers.Online, a ops.HarnessUpdatesArgs) (ops.HarnessUpdatesResult, error) {
			sent = append(sent, a)
			return ops.HarnessUpdatesResult{LocalEnabled: true, HubEnabled: a.HubEnabled, IntervalSecs: 21600, Harnesses: []ops.HarnessUpdateState{
				{Name: "codex", Install: "standalone", Installed: "0.179.0", Outcome: ops.HarnessUpdateCurrent, CheckedAt: &now}}}, nil
		}}
	older := workers.Online{WorkerID: workerID, OwnerID: ownerID, Ops: []string{ops.OpWorkerUsage}}
	s.sync(t.Context(), older)
	if len(sent) != 0 {
		t.Fatal("an older Worker was sent the switch")
	}
	current := workers.Online{WorkerID: workerID, OwnerID: ownerID, Ops: []string{ops.OpHarnessUpdates},
		Features: []string{proto.FeatureHarnessUpdatesV1}}
	s.sync(t.Context(), current)
	if len(sent) != 1 || sent[0].HubEnabled || sent[0].WorkerID != workerID {
		t.Fatalf("sent %+v", sent)
	}
	if on, _ := st.WorkerHarnessUpdatesEnabled(t.Context(), workerID); on {
		t.Fatal("the record changed the switch")
	}
}

func openHubStoreForTest(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(hubstore.Dir(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func hubTestWorker(t *testing.T, st *store.Store) (string, string) {
	t.Helper()
	ctx := t.Context()
	u := store.UserRow{ID: store.NewID(), Username: "harness-owner", PasswordHash: "x", CredentialVersion: 1, CreatedAt: 1, UpdatedAt: 1}
	if err := st.CreateUser(ctx, store.CreateUserParams{User: u, Role: "user"}); err != nil {
		t.Fatal(err)
	}
	w := store.WorkerRow{ID: store.NewID(), Pub: bytes.Repeat([]byte{7}, 32), Name: "linux", OwnerID: u.ID, Kind: store.WorkerKindPrivate, CreatedAt: 1}
	if err := st.InsertWorker(ctx, nil, w); err != nil {
		t.Fatal(err)
	}
	return w.ID, u.ID
}
