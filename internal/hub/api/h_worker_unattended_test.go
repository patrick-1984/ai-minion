package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

type fakeUnattendedStore struct {
	pending bool
	on      map[string]bool
	by      string
	hidden  store.UnattendedHidden
	uc      bool
}

func (f *fakeUnattendedStore) SetWorkerUnattended(_ context.Context, id string, on, uc bool, by string) (bool, store.UnattendedHidden, error) {
	if f.pending {
		return false, 0, store.ErrWorkerPending
	}
	changed := f.on[id] != on
	f.on[id], f.by, f.uc = on, by, uc
	if !on {
		return changed, store.UnattendedHiddenUnchanged, nil
	}
	return changed, f.hidden, nil
}

// Contract C1 and AND-24: one administrator action assigns the preset with
// the real actor, delivers it to the connected Worker, and names any refusal
// that stays in force. An act-as session, a Worker, a pending Worker and a
// non-Android Worker are refused.
func TestWorkerUnattendedSet(t *testing.T) {
	wid := ops.NewUUIDv7()
	args := ops.WorkerUnattendedSetArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, WorkerID: wid, Unattended: true}
	newH := func(st *fakeUnattendedStore, hub, os string, delivered *[]string) workerUnattendedHandlers {
		return workerUnattendedHandlers{st: st, deps: WorkerUnattendedDeps{
			HubHidden: func() string { return hub },
			Platform:  func(context.Context, string) (string, error) { return os, nil },
			Deliver:   func(id string) { *delivered = append(*delivered, id) },
			State:     func(context.Context, string) string { return "pending" },
		}}
	}
	var sent []string
	st := &fakeUnattendedStore{on: map[string]bool{}, hidden: store.UnattendedHiddenAllowed}
	h := newH(st, config.HiddenSessionsUserControlled, "android", &sent)
	c := &Call{Principal: authz.NewSessionPrincipal("root"), Identity: Identity{Actor: "root"}}
	res, err := h.set(context.Background(), c, args)
	if err != nil || !st.on[wid] || st.by != "root" || !st.uc || len(sent) != 1 || len(res.Warnings) != 1 ||
		res.Warnings[0].Code != WarnPolicyDelivery || c.AuditDetail != "unattended=true" {
		t.Fatalf("assign: res %+v err %v store %+v sent %v audit %q", res, err, st, sent, c.AuditDetail)
	}
	// Again: nothing changes, nothing is delivered.
	if _, err := h.set(context.Background(), c, args); err != nil || len(sent) != 1 {
		t.Fatalf("repeat: err %v sent %v", err, sent)
	}
	// Explicit refusals are shown on assignment.
	for _, tc := range []struct {
		hub    string
		hidden store.UnattendedHidden
		want   string
	}{
		{config.HiddenSessionsDisabled, store.UnattendedHiddenUnchanged, "disabled on this Hub"},
		{config.HiddenSessionsUserControlled, store.UnattendedHiddenKeptRefuse, "Refuse"},
	} {
		st := &fakeUnattendedStore{on: map[string]bool{}, hidden: tc.hidden}
		res, err := newH(st, tc.hub, "android", &sent).set(context.Background(), &Call{Principal: authz.NewSessionPrincipal("root"), Identity: Identity{Actor: "root"}}, args)
		if err != nil || len(res.Warnings) != 2 || !strings.Contains(res.Warnings[0].Message, tc.want) {
			t.Errorf("hub %s: res %+v err %v", tc.hub, res, err)
		}
	}
	// Removal: no warning.
	off := args
	off.Unattended = false
	if res, err := h.set(context.Background(), c, off); err != nil || st.on[wid] || len(res.Warnings) != 1 {
		t.Errorf("remove: %+v %v", res, err)
	}
	// Refusals.
	for _, tc := range []struct {
		name string
		p    authz.Principal
		st   *fakeUnattendedStore
		os   string
		code proto.Code
	}{
		{"act-as", authz.NewActAsPrincipal("root", "carol", time.Now().Add(time.Hour)), &fakeUnattendedStore{on: map[string]bool{}}, "android", proto.CodeForbidden},
		{"worker", authz.NewWorkerPrincipal("w1"), &fakeUnattendedStore{on: map[string]bool{}}, "android", proto.CodeForbidden},
		{"pending", authz.NewSessionPrincipal("root"), &fakeUnattendedStore{on: map[string]bool{}, pending: true}, "android", proto.CodeConflict},
		{"linux", authz.NewSessionPrincipal("root"), &fakeUnattendedStore{on: map[string]bool{}}, "linux", proto.CodeInvalidArgument},
	} {
		_, err := newH(tc.st, config.HiddenSessionsUserControlled, tc.os, &sent).set(context.Background(), &Call{Principal: tc.p, Identity: Identity{Actor: "x"}}, args)
		if ErrorOf(err).Code != tc.code || len(tc.st.on) != 0 {
			t.Errorf("%s: err %v stored %v", tc.name, err, tc.st.on)
		}
	}
	// D10: a Worker the Hub has never seen connect (platform unknown) is not
	// assigned; removal is always allowed.
	st2 := &fakeUnattendedStore{on: map[string]bool{}}
	if _, err := newH(st2, config.HiddenSessionsUserControlled, "", &sent).set(context.Background(), c, args); ErrorOf(err).Code != proto.CodeConflict || st2.on[wid] {
		t.Errorf("unknown platform: %v", err)
	}
	if _, err := newH(st2, config.HiddenSessionsUserControlled, "linux", &sent).set(context.Background(), c, off); err != nil {
		t.Errorf("removal from a desktop Worker: %v", err)
	}
}
