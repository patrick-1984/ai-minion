package apikey

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

func loginKey(t *testing.T, h *harness, user, label string) (string, ops.APIKeyInfo) {
	t.Helper()
	key, info, err := h.svc.CreateLoginKey(context.Background(), LoginKey{UserID: user, CredentialVersion: 1, DeviceLabel: label,
		Detail: "origin=login method=device source=192.0.2.10"})
	if err != nil {
		t.Fatalf("CreateLoginKey: %v", err)
	}
	return key, info
}

// A login key (epic E8) has the origin login and the device label as its
// name, no expiry, and the rights of its owner: everything the owner may do
// and nothing more.
func TestLoginKeyHasTheOwnersRightsAndNoExpiry(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	key, info := loginKey(t, h, h.alice, "laptop")
	if info.Origin != ops.APIKeyOriginLogin || info.DeviceLabel != "laptop" || info.Name != "laptop" || info.ExpiresAt != nil ||
		info.OwnerID != h.alice || len(info.Resources) != 1 || info.Resources[0].Kind != ops.KeyResourceEverything {
		t.Fatalf("login key = %+v", info)
	}
	for _, a := range []ops.Action{ops.ActionRead, ops.ActionOperate, ops.ActionMessage, ops.ActionManage,
		ops.ActionFileRead, ops.ActionFileWrite, ops.ActionAppInstall} {
		if !slices.Contains(info.Actions, a) {
			t.Errorf("the login key lacks %s", a)
		}
	}
	decide := func(a ops.Action, r authz.Resource) error {
		id, err := authenticate(h, key)
		if err != nil {
			t.Fatalf("authenticate: %v", err)
		}
		return h.az.Decide(ctx, id.Principal, ops.MustActionSet(a), r)
	}
	if err := decide(ops.ActionOperate, authz.WorkerResource{ID: h.wAlice}); err != nil {
		t.Errorf("operate on the owner's Worker: %v", err)
	}
	wantCode(t, decide(ops.ActionRead, authz.WorkerResource{ID: h.wBob}), proto.CodeNotFound)
	wantCode(t, decide(ops.ActionManage, authz.UserResource{ID: h.alice}), proto.CodeForbidden)
	// No expiry: the key works ten years later.
	h.clock.advance(10 * 365 * 24 * time.Hour)
	if _, err := authenticate(h, key); err != nil {
		t.Fatalf("ten years later: %v", err)
	}
	// The creation is audited with its detail and without the key.
	events, err := h.st.ListAudit(ctx, store.AuditQuery{Action: AuditActionCreate, Limit: 5})
	if err != nil || len(events) != 1 || events[0].Actor != h.alice || events[0].Target != info.ID ||
		events[0].Detail != "origin=login method=device source=192.0.2.10" {
		t.Fatalf("audit = %+v, %v", events, err)
	}
}

// Every sign-in makes its own key: a second login key with the same device
// label leaves the first one valid.
func TestLoginKeySecondSignInLeavesTheFirstKeyValid(t *testing.T) {
	h := newHarness(t)
	first, a := loginKey(t, h, h.alice, "laptop")
	second, b := loginKey(t, h, h.alice, "laptop")
	if a.ID == b.ID || first == second {
		t.Fatal("the second sign-in returned the first key")
	}
	for _, k := range []string{first, second} {
		if _, err := authenticate(h, k); err != nil {
			t.Errorf("a login key is not valid: %v", err)
		}
	}
}

// A login key is refused when the account changed after its sign-in was
// decided: deactivated, or other credentials.
func TestLoginKeyRefusedForAChangedAccount(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	_, _, err := h.svc.CreateLoginKey(ctx, LoginKey{UserID: h.alice, CredentialVersion: 2, DeviceLabel: "laptop"})
	if !errors.Is(err, ErrLoginStale) {
		t.Fatalf("other credential version: %v", err)
	}
	h.exec(`UPDATE users SET active = 0 WHERE id = ?`, h.bob)
	if _, _, err := h.svc.CreateLoginKey(ctx, LoginKey{UserID: h.bob, CredentialVersion: 1, DeviceLabel: "laptop"}); !errors.Is(err, ErrLoginStale) {
		t.Fatalf("deactivated account: %v", err)
	}
	if keys, _ := h.st.ListAPIKeys(ctx, ""); len(keys) != 0 {
		t.Fatalf("keys were made: %+v", keys)
	}
}

// A login key may revoke itself (`minion logout`) and nothing else; a key a
// person made may not revoke itself.
func TestLoginKeyRevokesItselfOnly(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	key, info := loginKey(t, h, h.alice, "laptop")
	_, other := loginKey(t, h, h.alice, "desktop")
	plain := mustCreate(t, h, session(h.alice), args([]ops.KeyResource{workerRef(h.wAlice)}, ops.ActionRead, ops.ActionOperate))
	principal := func(token string) authz.Principal {
		id, err := authenticate(h, token)
		if err != nil {
			t.Fatalf("authenticate: %v", err)
		}
		return id.Principal
	}
	wantCode(t, h.svc.Revoke(ctx, principal(key), other.ID), proto.CodeForbidden)
	wantCode(t, h.svc.Revoke(ctx, principal(plain.Key), plain.Info.ID), proto.CodeForbidden)
	if err := h.svc.Revoke(ctx, principal(key), info.ID); err != nil {
		t.Fatalf("a login key revokes itself: %v", err)
	}
	if _, err := authenticate(h, key); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("the revoked login key authenticates: %v", err)
	}
	for _, id := range []string{other.ID, plain.Info.ID} {
		if row, _ := h.st.APIKeyByID(ctx, id); row.RevokedAt != 0 {
			t.Errorf("key %s was revoked", id)
		}
	}
}
