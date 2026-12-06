package workers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// codeRig is an invitation service over a store that records the Hub root,
// with the users alice and bob and the active admin root.
type codeRig struct {
	st    *store.Store
	inv   *Invitations
	audit *audit.Log
	clock *testClock
	fpr   identity.Fingerprint
}

func newCodeRig(t *testing.T, rootFunc func(real identity.Fingerprint) func(context.Context) (identity.Fingerprint, error)) *codeRig {
	t.Helper()
	st := openStore(t, t.TempDir())
	key := newKey(t)
	if err := st.PutHubIdentity(context.Background(), store.HubIdentityRow{Pub: key.Public(), Fingerprint: key.Fingerprint().String(), CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	r := &codeRig{st: st, audit: audit.New(st), clock: &testClock{t: time.UnixMilli(1_800_000_000_000)}, fpr: key.Fingerprint()}
	cfg := InvitationsConfig{Store: st, HubFingerprint: r.fpr, Auditor: r.audit, Now: r.clock.Now}
	if rootFunc != nil {
		cfg.RootFunc = rootFunc(r.fpr)
	}
	inv, err := NewInvitations(cfg)
	if err != nil {
		t.Fatal(err)
	}
	r.inv = inv
	for _, id := range []string{alice.UserID, bob.UserID, root.UserID} {
		ensureUser(t, st, id)
	}
	if _, err := st.DB().Exec(`INSERT INTO user_roles (user_id, role, source) VALUES (?, 'admin', 'local')`, root.UserID); err != nil {
		t.Fatal(err)
	}
	return r
}

// redeem enrolls the Worker key byte k with the code, as the enroll handler
// does after the code exchange.
func (r *codeRig) redeem(t *testing.T, c CodeCreated, k byte) (store.EnrollResult, error) {
	t.Helper()
	return r.st.EnrollWithCode(context.Background(), store.EnrollCodeParams{
		PairingID: c.PairingID, Pub: bytes.Repeat([]byte{k}, 32), Name: "pi", WorkerID: store.NewID(), Now: store.UnixMS(r.clock.Now()),
	})
}

var codeForm = regexp.MustCompile(`^MN-[0-9A-HJKMNP-TV-Z]{4}-[0-9A-HJKMNP-TV-Z]{4}$`)

func TestInvitationCodeCreateReturnsTheCodeOnceAndSealsIt(t *testing.T) {
	r := newCodeRig(t, nil)
	ctx := context.Background()
	c, err := r.inv.CreateCode(ctx, alice, CodeCreateArgs{Label: "lab", WorkerName: "pi"})
	if err != nil {
		t.Fatal(err)
	}
	created := r.clock.Now().UTC()
	if !codeForm.MatchString(c.Code.String()) || c.PairingID != c.Code.PairingID() || c.ID == "" {
		t.Fatalf("created = %v %q", c.Code, c.PairingID)
	}
	// Default validity: one hour.
	if !c.CreatedAt.Equal(created) || !c.ExpiresAt.Equal(created.Add(time.Hour)) || c.ApproveAtOnce || c.Label != "lab" || c.WorkerName != "pi" {
		t.Errorf("created = %+v", c)
	}
	row, err := r.st.InvitationCodeByID(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.CreatorID != alice.UserID || row.RootID != r.fpr.String() || !row.Sealed || row.ExpiresAt != store.UnixMS(created.Add(time.Hour)) {
		t.Errorf("row = %+v", row)
	}
	if open, err := r.st.InvitationCodeSecret(ctx, c.ID); err != nil || open.Canonical() != c.Code.Canonical() {
		t.Errorf("sealed code = %v, %v", open, err)
	}
	// The code is in no list and no audit event.
	list, err := r.inv.ListCodes(ctx, alice, false)
	if err != nil || len(list) != 1 || list[0].ID != c.ID || list[0].State != CodeActive {
		t.Fatalf("list = %+v, %v", list, err)
	}
	raw, _ := json.Marshal(list)
	page, _ := r.audit.List(ctx, audit.Filter{})
	events, _ := json.Marshal(page.Events)
	for _, form := range []string{c.Code.Canonical(), c.Code.String()} {
		if bytes.Contains(raw, []byte(form)) || bytes.Contains(events, []byte(form)) {
			t.Error("the code leaks into the list or the audit log")
		}
	}
	created2, _ := r.audit.List(ctx, audit.Filter{Action: AuditInvitationCreate})
	if len(created2.Events) != 1 || created2.Events[0].Target != c.ID || created2.Events[0].Actor != alice.UserID {
		t.Errorf("audit = %+v", created2.Events)
	}
	// Two codes differ.
	c2, err := r.inv.CreateCode(ctx, alice, CodeCreateArgs{})
	if err != nil || c2.Code.Canonical() == c.Code.Canonical() || c2.PairingID == c.PairingID || c2.ID == c.ID {
		t.Errorf("second code = %v %q, %v", c2.Code, c2.PairingID, err)
	}
}

func TestInvitationCodeValidityByRole(t *testing.T) {
	r := newCodeRig(t, nil)
	ctx := context.Background()
	created := r.clock.Now().UTC()
	week := 7 * 24 * time.Hour
	for _, c := range []struct {
		name   string
		caller InvitationCaller
		args   CodeCreateArgs
		want   time.Duration // 0: unlimited
		code   proto.Code    // "" when created
	}{
		{"default", alice, CodeCreateArgs{}, time.Hour, ""},
		{"three days", alice, CodeCreateArgs{Validity: 72 * time.Hour}, 72 * time.Hour, ""},
		{"one week for a non-admin", bob, CodeCreateArgs{Validity: week}, week, ""},
		{"above one week for a non-admin", bob, CodeCreateArgs{Validity: week + time.Hour}, 0, proto.CodeInvalidArgument},
		{"unlimited for a non-admin", bob, CodeCreateArgs{Unlimited: true}, 0, proto.CodeInvalidArgument},
		{"two weeks for an admin", root, CodeCreateArgs{Validity: 2 * week}, 2 * week, ""},
		{"a year for an admin", root, CodeCreateArgs{Validity: 365 * 24 * time.Hour}, 365 * 24 * time.Hour, ""},
		{"unlimited for an admin", root, CodeCreateArgs{Unlimited: true}, 0, ""},
		{"negative", root, CodeCreateArgs{Validity: -time.Hour}, 0, proto.CodeInvalidArgument},
		{"unlimited and a time", root, CodeCreateArgs{Validity: time.Hour, Unlimited: true}, 0, proto.CodeInvalidArgument},
	} {
		res, err := r.inv.CreateCode(ctx, c.caller, c.args)
		if c.code != "" {
			if codeOf(err) != c.code {
				t.Errorf("%s: %v, want %s", c.name, err, c.code)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		row, err := r.st.InvitationCodeByID(ctx, res.ID)
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case c.want == 0 && (!res.ExpiresAt.IsZero() || row.ExpiresAt != 0):
			t.Errorf("%s: expires at %v (%d), want never", c.name, res.ExpiresAt, row.ExpiresAt)
		case c.want != 0 && (!res.ExpiresAt.Equal(created.Add(c.want)) || row.ExpiresAt != store.UnixMS(created.Add(c.want))):
			t.Errorf("%s: expires at %v, want %v", c.name, res.ExpiresAt, created.Add(c.want))
		}
	}
	// The non-admin limit is the limit of the invitation keys.
	if NonAdminMaxCodeValidity != mustTTL(ops.NonAdminMaxInvitationTTL) {
		t.Errorf("the non-admin limit is %v, the keys have %v", NonAdminMaxCodeValidity, mustTTL(ops.NonAdminMaxInvitationTTL))
	}
}

func TestInvitationCodeUnlimitedIsRedeemableAfterAYear(t *testing.T) {
	r := newCodeRig(t, nil)
	c, err := r.inv.CreateCode(context.Background(), root, CodeCreateArgs{Unlimited: true})
	if err != nil {
		t.Fatal(err)
	}
	r.clock.Advance(365 * 24 * time.Hour)
	if res, err := r.redeem(t, c, 1); err != nil || res.Existing || !res.Worker.Pending {
		t.Fatalf("after a year = %+v, %v", res, err)
	}
	// Its sealed value is erased 24 hours after its use.
	r.clock.Advance(store.CodeCommitLife - time.Millisecond)
	if n, err := r.inv.EraseSpentCodes(context.Background(), 0); err != nil || n != 0 {
		t.Errorf("erased %d, %v inside the 24 hours", n, err)
	}
	r.clock.Advance(time.Millisecond)
	if n, err := r.inv.EraseSpentCodes(context.Background(), 0); err != nil || n != 1 {
		t.Errorf("erased %d, %v after the 24 hours", n, err)
	}
}

func TestInvitationCodeApproveAtOnceByRole(t *testing.T) {
	r := newCodeRig(t, nil)
	ctx := context.Background()
	if _, err := r.inv.CreateCode(ctx, alice, CodeCreateArgs{ApproveAtOnce: true}); codeOf(err) != proto.CodeForbidden {
		t.Errorf("non-admin with approve at once: %v", err)
	}
	if list, _ := r.inv.ListCodes(ctx, alice, false); len(list) != 0 {
		t.Errorf("a refused code was stored: %+v", list)
	}
	// Off by default.
	plain, err := r.inv.CreateCode(ctx, root, CodeCreateArgs{})
	if err != nil || plain.ApproveAtOnce {
		t.Fatalf("default = %+v, %v", plain, err)
	}
	if res, err := r.redeem(t, plain, 1); err != nil || !res.Worker.Pending {
		t.Errorf("default redemption = %+v, %v", res, err)
	}
	at, err := r.inv.CreateCode(ctx, root, CodeCreateArgs{ApproveAtOnce: true})
	if err != nil || !at.ApproveAtOnce {
		t.Fatalf("admin with approve at once = %+v, %v", at, err)
	}
	if list, _ := r.inv.ListCodes(ctx, root, false); len(list) != 2 || !list[0].ApproveAtOnce {
		t.Errorf("list = %+v", list)
	}
	if res, err := r.redeem(t, at, 2); err != nil || res.Worker.Pending || res.Worker.ApprovedBy != "invitation:"+at.ID {
		t.Errorf("approve at once = %+v, %v", res, err)
	}
	// The creator is no longer an admin when the code is redeemed: pending.
	later, err := r.inv.CreateCode(ctx, root, CodeCreateArgs{ApproveAtOnce: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.DB().Exec(`DELETE FROM user_roles WHERE user_id = ? AND role = 'admin'`, root.UserID); err != nil {
		t.Fatal(err)
	}
	if res, err := r.redeem(t, later, 3); err != nil || !res.Worker.Pending {
		t.Errorf("creator no longer admin = %+v, %v", res, err)
	}
}

// The code is bound to the root read at its creation, and the insert is
// conditional on that root: a rotation in between makes the service bind the
// new root, once.
func TestInvitationCodeCreateBindsTheCurrentRoot(t *testing.T) {
	stale := newHubFingerprint(t)
	var calls atomic.Int32
	r := newCodeRig(t, func(real identity.Fingerprint) func(context.Context) (identity.Fingerprint, error) {
		return func(context.Context) (identity.Fingerprint, error) {
			if calls.Add(1) == 1 {
				return stale, nil // read before a rotation
			}
			return real, nil
		}
	})
	c, err := r.inv.CreateCode(context.Background(), alice, CodeCreateArgs{})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("the root was read %d times, want 2", calls.Load())
	}
	if row, _ := r.st.InvitationCodeByID(context.Background(), c.ID); row.RootID != r.fpr.String() {
		t.Errorf("root = %q, want %q", row.RootID, r.fpr)
	}

	// A root that keeps changing ends in a conflict, and no root at all too.
	always := newCodeRig(t, func(identity.Fingerprint) func(context.Context) (identity.Fingerprint, error) {
		return func(context.Context) (identity.Fingerprint, error) { return stale, nil }
	})
	if _, err := always.inv.CreateCode(context.Background(), alice, CodeCreateArgs{}); codeOf(err) != proto.CodeConflict {
		t.Errorf("a root that keeps changing: %v", err)
	}
	none := newCodeRig(t, func(identity.Fingerprint) func(context.Context) (identity.Fingerprint, error) {
		return func(context.Context) (identity.Fingerprint, error) { return "", nil }
	})
	if _, err := none.inv.CreateCode(context.Background(), alice, CodeCreateArgs{}); codeOf(err) != proto.CodeConflict {
		t.Errorf("no root: %v", err)
	}
	for _, rig := range []*codeRig{always, none} {
		if list, _ := rig.st.ListInvitationCodes(context.Background(), ""); len(list) != 0 {
			t.Errorf("a code was stored: %+v", list)
		}
	}
}

func TestInvitationCodeListRevokeAndStates(t *testing.T) {
	r := newCodeRig(t, nil)
	ctx := context.Background()
	mk := func(c InvitationCaller) CodeCreated {
		t.Helper()
		res, err := r.inv.CreateCode(ctx, c, CodeCreateArgs{})
		if err != nil {
			t.Fatal(err)
		}
		r.clock.Advance(time.Millisecond)
		return res
	}
	lapsed, revoked, used, retired, bobs := mk(alice), mk(alice), mk(alice), mk(alice), mk(bob)

	// Own list, all lists.
	if list, err := r.inv.ListCodes(ctx, alice, false); err != nil || len(list) != 4 || list[0].ID != retired.ID {
		t.Fatalf("alice = %+v, %v", list, err)
	}
	if _, err := r.inv.ListCodes(ctx, alice, true); codeOf(err) != proto.CodeForbidden {
		t.Errorf("non-admin all: %v", err)
	}
	if list, err := r.inv.ListCodes(ctx, root, true); err != nil || len(list) != 5 {
		t.Errorf("admin all = %d, %v", len(list), err)
	}
	scoped := InvitationCaller{UserID: "u-scoped", Actor: "u-scoped", Manages: func(_ context.Context, creator string) (bool, error) {
		return creator == bob.UserID, nil
	}}
	if list, err := r.inv.ListCodes(ctx, scoped, true); err != nil || len(list) != 1 || list[0].ID != bobs.ID {
		t.Errorf("scoped all = %+v, %v", list, err)
	}

	// Revocation: someone else's code and an unknown id are not_found.
	if err := r.inv.RevokeCode(ctx, bob, revoked.ID); codeOf(err) != proto.CodeNotFound {
		t.Errorf("bob revokes alice's code: %v", err)
	}
	if err := r.inv.RevokeCode(ctx, alice, "nope"); codeOf(err) != proto.CodeNotFound {
		t.Errorf("unknown id: %v", err)
	}
	for range 2 {
		if err := r.inv.RevokeCode(ctx, alice, revoked.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.st.InvitationCodeSecret(ctx, revoked.ID); !errors.Is(err, store.ErrInvitationCodeErased) {
		t.Errorf("a revoked code is still sealed: %v", err)
	}
	if err := r.inv.RevokeCode(ctx, scoped, bobs.ID); err != nil {
		t.Errorf("a caller who manages the creator: %v", err)
	}
	page, _ := r.audit.List(ctx, audit.Filter{Action: AuditInvitationRevoke})
	if len(page.Events) != 3 {
		t.Errorf("revoke audit events = %d, want 3", len(page.Events))
	}

	// The states.
	if _, err := r.redeem(t, used, 1); err != nil {
		t.Fatal(err)
	}
	if err := r.st.RetireInvitationCode(ctx, retired.ID, store.UnixMS(r.clock.Now())); err != nil {
		t.Fatal(err)
	}
	expiredBob := mk(bob)
	r.clock.Advance(time.Hour)
	want := map[string]string{
		lapsed.ID: CodeExpired, revoked.ID: CodeRevoked, used.ID: CodeUsed, retired.ID: CodeRetired,
		bobs.ID: CodeRevoked, expiredBob.ID: CodeExpired,
	}
	list, err := r.inv.ListCodes(ctx, root, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.State != want[c.ID] {
			t.Errorf("%s: state %q, want %q", c.ID, c.State, want[c.ID])
		}
		if c.ID == used.ID && c.UsedByWorkerID == "" {
			t.Error("the used code names no Worker")
		}
	}
	fresh := mk(alice)
	if list, _ := r.inv.ListCodes(ctx, alice, false); list[0].ID != fresh.ID || list[0].State != CodeActive {
		t.Errorf("fresh code = %+v", list[0])
	}
}

func TestInvitationCodeRejectsBadArguments(t *testing.T) {
	r := newCodeRig(t, nil)
	for name, a := range map[string]CodeCreateArgs{
		"label too long":       {Label: strings.Repeat("x", ops.MaxInvitationNameLen+1)},
		"control in the label": {Label: "a\nb"},
		"invalid utf-8":        {Label: "\xff"},
		"worker name":          {WorkerName: "a:b"},
	} {
		if _, err := r.inv.CreateCode(context.Background(), root, a); codeOf(err) != proto.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := r.inv.CreateCode(context.Background(), InvitationCaller{}, CodeCreateArgs{}); codeOf(err) != proto.CodeForbidden {
		t.Errorf("no caller: %v", err)
	}
}

// A code whose uses a restore took back from the withdrawal list has its count
// of uses but no time of use: it is listed as used, not as active.
func TestInvitationCodeUsedUpWithoutATimeOfUse(t *testing.T) {
	now := int64(10_000)
	for _, r := range []store.InvitationCodeRow{
		{ID: "a", MaxUses: 1, Uses: 1, ExpiresAt: now + 3_600_000},
		{ID: "b", MaxUses: 3, Uses: 3},
	} {
		if got := codeInfo(r, now).State; got != CodeUsed {
			t.Errorf("%s: state = %s, want %s", r.ID, got, CodeUsed)
		}
	}
	if got := codeInfo(store.InvitationCodeRow{ID: "c", MaxUses: 3, Uses: 2}, now).State; got != CodeActive {
		t.Errorf("a code with a use left: state = %s", got)
	}
}
