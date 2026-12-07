package api

import (
	"context"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// fakeWorkerAccess answers worker_access_get with a fixed result, built for
// the owner owner, and counts the questions.
type fakeWorkerAccess struct {
	res   ops.WorkerAccessGetResult
	owner string
	asked []string
}

func (f *fakeWorkerAccess) WorkerAccessOwned(_ context.Context, id string) (ops.WorkerAccessGetResult, string, error) {
	f.asked = append(f.asked, id)
	return f.res, f.owner, nil
}

// TestAccessViewOperation: who can access a Worker is shown to its owner and
// to an administrator; someone who reads the Worker through a grant, an
// administrator acting as another user and a Worker identity are refused
// without the map being read; an unknown Worker is not found. The operation
// registers against the Default catalog.
func TestAccessViewOperation(t *testing.T) {
	wid := ops.NewUUIDv7()
	serial := uint64(9)
	src := &fakeWorkerAccess{res: ops.WorkerAccessGetResult{Map: &ops.WorkerAccessMap{Serial: 9, WorkerID: wid}, AckedSerial: &serial}, owner: "alice"}
	st := &fakeWorkerHiddenStore{owners: map[string]string{wid: "alice"}}
	h := workerAccessHandler{src: src, st: st, dec: userManagerDecider{admins: map[string]bool{"root": true}}}
	args := ops.WorkerAccessGetArgs{WorkerID: wid}
	for _, tc := range []struct {
		name string
		p    authz.Principal
		ok   bool
	}{
		{"owner", authz.NewSessionPrincipal("alice"), true},
		{"owner's key", authz.NewAPIKeyPrincipal("alice", allScope{}, ""), true},
		{"admin", authz.NewSessionPrincipal("root"), true},
		{"grant holder", authz.NewSessionPrincipal("carol"), false},
		{"admin acting as carol", authz.NewActAsPrincipal("root", "carol", time.Now().Add(time.Hour)), false},
		{"Worker", authz.NewWorkerPrincipal("w1"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src.asked = nil
			res, err := h.get(context.Background(), &Call{Principal: tc.p}, args)
			if tc.ok != (err == nil) {
				t.Fatalf("err = %v, want ok=%v", err, tc.ok)
			}
			if !tc.ok {
				if len(src.asked) != 0 || ErrorOf(err).Code != proto.CodeForbidden {
					t.Errorf("refused call read the map (%v) or returned %v", src.asked, err)
				}
				return
			}
			if len(src.asked) != 1 || src.asked[0] != wid || res.Map == nil || res.Map.Serial != 9 || res.AckedSerial == nil || *res.AckedSerial != 9 {
				t.Errorf("asked %v, result %+v", src.asked, res)
			}
		})
	}
	// The map was built while the Worker belonged to bob (reassigned and
	// back between the owner lookup and the map's read): alice is refused,
	// an administrator still sees it.
	src.owner = "bob"
	if _, err := h.get(context.Background(), &Call{Principal: authz.NewSessionPrincipal("alice")}, args); ErrorOf(err).Code != proto.CodeForbidden {
		t.Errorf("owner shown a map of another owner: %v", err)
	}
	if _, err := h.get(context.Background(), &Call{Principal: authz.NewSessionPrincipal("root")}, args); err != nil {
		t.Errorf("admin: %v", err)
	}
	src.owner = "alice"
	unknown := ops.WorkerAccessGetArgs{WorkerID: ops.NewUUIDv7()}
	if _, err := h.get(context.Background(), &Call{Principal: authz.NewSessionPrincipal("root")}, unknown); ErrorOf(err).Code != proto.CodeNotFound {
		t.Errorf("unknown Worker: %v", err)
	}

	cat := ops.NewRegistry()
	cat.Register(ops.WorkerAccessGetOp())
	if err := RegisterWorkerAccess(NewRegistry(cat), src, st, h.dec); err != nil {
		t.Fatal(err)
	}
	if err := RegisterWorkerAccess(NewRegistry(cat), nil, st, h.dec); err == nil {
		t.Error("registered without the access maps")
	}
	if err := RegisterWorkerAccess(NewRegistry(ops.Default), src, st, h.dec); err != nil {
		t.Errorf("Default catalog: %v", err)
	}
}
