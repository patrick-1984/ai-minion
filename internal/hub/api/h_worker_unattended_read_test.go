package api

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// unattendedRig is a real workers.Router over fixed Workers, deliveries,
// connections and update policies: the read handler sees what workers_list
// (and so the Worker page) computes from them.
type unattendedRig struct {
	recs       []workers.WorkerRecord
	online     map[string]workers.Online
	unattended map[string]bool
	deliveries map[string]store.PolicyDelivery
	effective  map[string]store.WorkerAppUpdate
	hidden     map[string]bool
}

func (r *unattendedRig) Workers(context.Context) ([]workers.WorkerRecord, error) { return r.recs, nil }
func (r *unattendedRig) WorkerOwner(_ context.Context, id string) (string, error) {
	for _, w := range r.recs {
		if w.ID == id {
			return w.OwnerID, nil
		}
	}
	return "", authz.ErrNotFound
}
func (r *unattendedRig) User(_ context.Context, id string) (authz.UserState, error) {
	switch id {
	case "root":
		return authz.UserState{Role: authz.RoleAdmin, Active: true}, nil
	case "alice", "bob":
		return authz.UserState{Role: authz.RoleUser, Active: true}, nil
	}
	return authz.UserState{}, authz.ErrNotFound
}
func (r *unattendedRig) Get(id string) (workers.Online, bool) { o, ok := r.online[id]; return o, ok }
func (r *unattendedRig) OpenOp(context.Context, string, string, func(workers.Online) error, ...string) (workers.OpStream, error) {
	return nil, errors.New("not used")
}
func (r *unattendedRig) UnattendedWorkers(context.Context) (map[string]bool, error) {
	return r.unattended, nil
}
func (r *unattendedRig) ListPolicyDeliveries(context.Context) (map[string]store.PolicyDelivery, error) {
	return r.deliveries, nil
}
func (r *unattendedRig) WorkerAppUpdatePolicy(_ context.Context, id string) (string, error) {
	return r.effective[id].Policy, nil
}
func (r *unattendedRig) WorkerAppUpdatePolicies(context.Context) (map[string]string, error) {
	out := map[string]string{}
	for id, e := range r.effective {
		out[id] = e.Policy
	}
	return out, nil
}
func (r *unattendedRig) EffectiveWorkerAppUpdates(context.Context) (map[string]store.WorkerAppUpdate, error) {
	return r.effective, nil
}
func (r *unattendedRig) WorkerHiddenSessions(_ context.Context, id string) (*bool, error) {
	if v, ok := r.hidden[id]; ok {
		return &v, nil
	}
	return nil, nil
}
func (r *unattendedRig) ListWorkerHiddenSessions(context.Context) (map[string]bool, error) {
	return r.hidden, nil
}

// Item 5: worker_unattended and its alias worker_unattended_panel answer
// from the same live calculation as the Worker page: applied, pending,
// saved (offline) and unsupported come from the delivery record, the
// connection and the announced features; an explicit Manual or Off wins over
// the preset's automatic updates. A caller who cannot read the Worker is
// refused by the dispatcher (read on the Worker), and an unknown one is
// not found.
func TestWorkerUnattendedRead(t *testing.T) {
	ids := map[string]string{}
	for _, n := range []string{"applied", "pending", "offline", "old", "manual", "off", "plain"} {
		ids[n] = ops.NewUUIDv7()
	}
	r := &unattendedRig{online: map[string]workers.Online{}, unattended: map[string]bool{},
		deliveries: map[string]store.PolicyDelivery{}, effective: map[string]store.WorkerAppUpdate{}, hidden: map[string]bool{}}
	policy := []string{proto.FeatureHubPolicyV1}
	for n, id := range ids {
		r.recs = append(r.recs, workers.WorkerRecord{ID: id, Name: n, OwnerID: "alice", Kind: "private"})
		if n == "plain" {
			continue
		}
		r.unattended[id] = true
		r.effective[id] = store.WorkerAppUpdate{WorkerID: id, Policy: ops.WorkerAppUpdateAuto, Source: store.AppUpdateSourceUnattended, UpdatedBy: "root"}
		r.online[id] = workers.Online{WorkerID: id, OwnerID: "alice", Features: policy, ConnectedAt: time.Now()}
		r.deliveries[id] = store.PolicyDelivery{Revision: 2, Applied: 1} // sent, not confirmed
	}
	r.deliveries[ids["applied"]] = store.PolicyDelivery{Revision: 2, Applied: 2}
	delete(r.online, ids["offline"])
	r.online[ids["old"]] = workers.Online{WorkerID: ids["old"], OwnerID: "alice", ConnectedAt: time.Now()}
	r.effective[ids["manual"]] = store.WorkerAppUpdate{WorkerID: ids["manual"], Policy: ops.WorkerAppUpdateManual, Source: store.AppUpdateSourceHubManual, UpdatedBy: "root"}
	r.effective[ids["off"]] = store.WorkerAppUpdate{WorkerID: ids["off"], Policy: ops.WorkerAppUpdateOff, Source: store.AppUpdateSourceHubOff, UpdatedBy: "root"}
	r.hidden[ids["applied"]] = true

	rt, err := workers.NewRouter(workers.RouterConfig{Backend: r, Directory: r, Authz: authz.New(r, r),
		WorkerUnattended: r, WorkerAppUpdate: r, WorkerHiddenSessions: r, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	setAt := time.UnixMilli(1_800_000_000_000)
	deps := WorkerUnattendedReadDeps{
		Worker: func(ctx context.Context, p authz.Principal, id string) (ops.WorkerInfo, bool, error) {
			list, err := rt.ListWorkers(ctx, p, true)
			for _, w := range list {
				if w.ID == id {
					return w, true, err
				}
			}
			return ops.WorkerInfo{}, false, err
		},
		Preset: func(_ context.Context, id string) (store.WorkerUnattended, bool, error) {
			return store.WorkerUnattended{By: "root", At: setAt.UnixMilli()}, r.unattended[id], nil
		},
	}
	reg := NewRegistry(ops.Default)
	if err := RegisterWorkerUnattendedRead(reg, deps); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{ops.OpWorkerUnattended, ops.OpWorkerUnattendedPanel} {
		op, ok := ops.Lookup(name)
		if !ok || op.Scope != ops.ScopeHub || len(op.Actions) != 1 || op.Actions[0] != ops.ActionRead || op.Write || op.Mutates {
			t.Fatalf("%s registered as %+v", name, op)
		}
		reg.mu.RLock()
		_, has := reg.byName[name]
		reg.mu.RUnlock()
		if !has {
			t.Fatalf("%s has no handler", name)
		}
	}

	owner := &Call{Principal: authz.NewSessionPrincipal("alice"), Identity: Identity{Actor: "alice"}}
	read := func(name string) ops.WorkerUnattendedResult {
		t.Helper()
		res, err := deps.read(context.Background(), owner, ops.WorkerUnattendedArgs{WorkerID: ids[name]})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return res
	}
	for _, tc := range []struct {
		name, state, mode, source string
		online                    bool
	}{
		{"applied", "applied", ops.WorkerAppUpdateAuto, store.AppUpdateSourceUnattended, true},
		{"pending", "pending", ops.WorkerAppUpdateAuto, store.AppUpdateSourceUnattended, true},
		{"offline", "saved", ops.WorkerAppUpdateAuto, store.AppUpdateSourceUnattended, false},
		{"old", "unsupported", ops.WorkerAppUpdateAuto, store.AppUpdateSourceUnattended, true},
		{"manual", "pending", ops.WorkerAppUpdateManual, store.AppUpdateSourceHubManual, true},
		{"off", "pending", ops.WorkerAppUpdateOff, store.AppUpdateSourceHubOff, true},
		{"plain", "", ops.WorkerAppUpdateManual, store.AppUpdateSourceLegacyManual, false},
	} {
		got := read(tc.name)
		unattended := tc.name != "plain"
		if got.WorkerID != ids[tc.name] || got.Unattended != unattended || got.State != tc.state || got.UpdateMode != tc.mode ||
			got.UpdateModeSource != tc.source || got.Online != tc.online {
			t.Errorf("%s: %+v", tc.name, got)
		}
		if unattended && (got.SetBy != "root" || got.SetAt == nil || !got.SetAt.Time().Equal(setAt)) {
			t.Errorf("%s: set by %q at %v", tc.name, got.SetBy, got.SetAt)
		}
		if !unattended && (got.SetBy != "" || got.SetAt != nil) {
			t.Errorf("%s: set by %q at %v", tc.name, got.SetBy, got.SetAt)
		}
	}
	if got := read("applied"); got.HiddenSessions != "allow" {
		t.Errorf("hidden sessions = %q", got.HiddenSessions)
	}
	if got := read("pending"); got.HiddenSessions != "" {
		t.Errorf("no own choice: hidden sessions = %q", got.HiddenSessions)
	}
	// Another user cannot see the Worker: not found (the dispatcher refuses
	// read on it before the handler runs).
	bob := &Call{Principal: authz.NewSessionPrincipal("bob"), Identity: Identity{Actor: "bob"}}
	if _, err := deps.read(context.Background(), bob, ops.WorkerUnattendedArgs{WorkerID: ids["applied"]}); ErrorOf(err).Code != proto.CodeNotFound {
		t.Errorf("another user: %v", err)
	}
	if _, err := deps.read(context.Background(), owner, ops.WorkerUnattendedArgs{WorkerID: ops.NewUUIDv7()}); ErrorOf(err).Code != proto.CodeNotFound {
		t.Errorf("unknown: %v", err)
	}
}
