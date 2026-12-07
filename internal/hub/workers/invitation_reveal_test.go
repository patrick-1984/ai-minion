package workers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// revealEvents returns the invitation.reveal events, oldest first.
func revealEvents(t *testing.T, r *codeRig) []audit.Entry {
	t.Helper()
	page, err := r.audit.List(context.Background(), audit.Filter{Action: AuditInvitationReveal})
	if err != nil {
		t.Fatal(err)
	}
	out := page.Events
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func TestInvitationOpsRevealShowsAnUnusedCodeToItsCreatorOrAnAdmin(t *testing.T) {
	r := newCodeRig(t, nil)
	ctx := context.Background()
	c, err := r.inv.CreateCode(ctx, alice, CodeCreateArgs{Label: "lab"})
	if err != nil {
		t.Fatal(err)
	}
	for _, who := range []InvitationCaller{alice, root} {
		if err := r.inv.CheckReveal(ctx, who, c.ID); err != nil {
			t.Fatalf("check by %s: %v", who.UserID, err)
		}
		got, err := r.inv.RevealCode(ctx, who, c.ID)
		if err != nil || got.Canonical() != c.Code.Canonical() {
			t.Fatalf("reveal by %s = %v, %v", who.UserID, got, err)
		}
	}
	// Another user learns nothing, not even that the invitation exists.
	if err := r.inv.CheckReveal(ctx, bob, c.ID); proto.CodeOf(err) != proto.CodeNotFound {
		t.Errorf("check by another user: %v", err)
	}
	if _, err := r.inv.RevealCode(ctx, bob, c.ID); proto.CodeOf(err) != proto.CodeNotFound {
		t.Errorf("reveal by another user: %v", err)
	}
	if _, err := r.inv.RevealCode(ctx, alice, store.NewID()); proto.CodeOf(err) != proto.CodeNotFound {
		t.Errorf("unknown id: %v", err)
	}
	// Every reveal is audited, never with the code.
	evs := revealEvents(t, r)
	if len(evs) != 4 {
		t.Fatalf("reveal events = %+v", evs)
	}
	if e := evs[0]; e.Actor != alice.UserID || e.Target != c.ID || e.Outcome != auditSuccess {
		t.Errorf("first event = %+v", e)
	}
	if e := evs[1]; e.Actor != root.UserID || e.Outcome != auditSuccess {
		t.Errorf("admin event = %+v", e)
	}
	if e := evs[2]; e.Actor != bob.UserID || e.Outcome != "failed" || e.Detail != "reason=not_found" {
		t.Errorf("refused event = %+v", e)
	}
	raw, _ := json.Marshal(evs)
	if bytes.Contains(raw, []byte(c.Code.Canonical())) {
		t.Error("the code is in the audit log")
	}
	// A refusal of the credential check is audited with its reason.
	r.inv.AuditRevealRefused(ctx, alice, c.ID, RevealRefusedCredentials)
	evs = revealEvents(t, r)
	if e := evs[len(evs)-1]; e.Actor != alice.UserID || e.Target != c.ID || e.Outcome != "failed" || e.Detail != "reason=credentials" {
		t.Errorf("credential refusal = %+v", e)
	}
}

func TestInvitationOpsRevealNeverShowsAUsedExpiredRevokedOrRetiredCode(t *testing.T) {
	r := newCodeRig(t, nil)
	ctx := context.Background()
	used, _ := r.inv.CreateCode(ctx, alice, CodeCreateArgs{})
	if _, err := r.redeem(t, used, 1); err != nil {
		t.Fatal(err)
	}
	revoked, _ := r.inv.CreateCode(ctx, alice, CodeCreateArgs{})
	if err := r.inv.RevokeCode(ctx, alice, revoked.ID); err != nil {
		t.Fatal(err)
	}
	retired, _ := r.inv.CreateCode(ctx, alice, CodeCreateArgs{})
	if err := r.st.RetireInvitationCode(ctx, retired.ID, store.UnixMS(r.clock.Now())); err != nil {
		t.Fatal(err)
	}
	expired, _ := r.inv.CreateCode(ctx, alice, CodeCreateArgs{Validity: time.Hour})
	unlimited, _ := r.inv.CreateCode(ctx, root, CodeCreateArgs{Unlimited: true})
	r.clock.Advance(time.Hour)
	for name, c := range map[string]CodeCreated{"used": used, "revoked": revoked, "retired": retired, "expired": expired} {
		if err := r.inv.CheckReveal(ctx, root, c.ID); proto.CodeOf(err) != proto.CodeConflict {
			t.Errorf("check of a %s code: %v", name, err)
		}
		if got, err := r.inv.RevealCode(ctx, root, c.ID); proto.CodeOf(err) != proto.CodeConflict || got.Canonical() != "" {
			t.Errorf("reveal of a %s code = %v, %v", name, got, err)
		}
	}
	// An unlimited code is still unused after the hour.
	if got, err := r.inv.RevealCode(ctx, root, unlimited.ID); err != nil || got.Canonical() != unlimited.Code.Canonical() {
		t.Errorf("unlimited code = %v, %v", got, err)
	}
	// A code for several Workers is shown while it is unused, and not once
	// one of its uses is taken.
	fleet, err := r.inv.CreateCode(ctx, alice, CodeCreateArgs{MaxUses: 3})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := r.inv.RevealCode(ctx, alice, fleet.ID); err != nil || got.Canonical() != fleet.Code.Canonical() {
		t.Errorf("unused code for several Workers = %v, %v", got, err)
	}
	if _, err := r.redeem(t, fleet, 2); err != nil {
		t.Fatal(err)
	}
	if err := r.inv.CheckReveal(ctx, alice, fleet.ID); proto.CodeOf(err) != proto.CodeConflict {
		t.Errorf("check of a code with a use taken: %v", err)
	}
	// A code whose sealed value was erased is not shown either.
	erased, _ := r.inv.CreateCode(ctx, alice, CodeCreateArgs{})
	if _, err := r.st.DB().Exec(`UPDATE invitation_codes SET code_sealed = NULL WHERE id = ?`, erased.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.inv.RevealCode(ctx, alice, erased.ID); proto.CodeOf(err) != proto.CodeConflict {
		t.Errorf("erased code: %v", err)
	}
}

// fakeGate is an OfflineGate whose Worker is online or not.
type fakeGate struct {
	online bool
	calls  int
}

func (g *fakeGate) WhileOffline(_ string, fn func() error) (bool, error) {
	g.calls++
	if g.online {
		return true, nil
	}
	return false, fn()
}

// reissueRig is a code rig whose service has an offline gate.
func reissueRig(t *testing.T) (*codeRig, *fakeGate) {
	t.Helper()
	r := newCodeRig(t, nil)
	gate := &fakeGate{}
	inv, err := NewInvitations(InvitationsConfig{Store: r.st, HubFingerprint: r.fpr, Auditor: r.audit, Now: r.clock.Now, Online: gate})
	if err != nil {
		t.Fatal(err)
	}
	r.inv = inv
	return r, gate
}

func TestInvitationOpsReissueBindsTheNewCodeToTheWorkerKey(t *testing.T) {
	r, gate := reissueRig(t)
	ctx := context.Background()
	first, err := r.inv.CreateCode(ctx, alice, CodeCreateArgs{})
	if err != nil {
		t.Fatal(err)
	}
	enrolled, err := r.redeem(t, first, 5)
	if err != nil {
		t.Fatal(err)
	}
	w := enrolled.Worker
	for _, who := range []InvitationCaller{alice, root} {
		c, err := r.inv.ReissueEnrollment(ctx, who, w.ID)
		if err != nil {
			t.Fatalf("re-issue by %s: %v", who.UserID, err)
		}
		if !codeForm.MatchString(c.Code.String()) || !c.ExpiresAt.Equal(r.clock.Now().Add(DefaultCodeValidity)) || c.ApproveAtOnce {
			t.Errorf("repair code = %+v", c)
		}
		row, err := r.st.InvitationCodeByID(ctx, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		// The code belongs to the owner and is bound to the Worker's key.
		if !bytes.Equal(row.BoundWorkerPub, w.Pub) || row.CreatorID != alice.UserID || !row.Sealed {
			t.Errorf("repair row = %+v", row)
		}
		// Another key is refused; the Worker's key gets its row back.
		if _, err := r.redeem(t, c, 6); !errors.Is(err, store.ErrInvitationCodeBound) {
			t.Errorf("another key: %v", err)
		}
		res, err := r.redeem(t, c, 5)
		if err != nil || !res.Existing || res.Worker.ID != w.ID {
			t.Errorf("the Worker's key = %+v, %v", res, err)
		}
	}
	if gate.calls != 2 {
		t.Errorf("gate calls = %d", gate.calls)
	}
	page, _ := r.audit.List(ctx, audit.Filter{Action: AuditEnrollmentReissue})
	if len(page.Events) != 2 || page.Events[0].Target != w.ID || page.Events[0].Outcome != "code_issued" {
		t.Errorf("audit = %+v", page.Events)
	}
	// Another user sees no such Worker.
	if _, err := r.inv.ReissueEnrollment(ctx, bob, w.ID); proto.CodeOf(err) != proto.CodeNotFound {
		t.Errorf("another user: %v", err)
	}
	if _, err := r.inv.ReissueEnrollment(ctx, alice, store.NewID()); proto.CodeOf(err) != proto.CodeNotFound {
		t.Errorf("unknown Worker: %v", err)
	}
}

func TestInvitationOpsReissueRefusesAWorkerThatIsNotEligible(t *testing.T) {
	r, gate := reissueRig(t)
	ctx := context.Background()
	c, _ := r.inv.CreateCode(ctx, alice, CodeCreateArgs{})
	enrolled, err := r.redeem(t, c, 5)
	if err != nil {
		t.Fatal(err)
	}
	// Online: nothing is stored.
	gate.online = true
	if _, err := r.inv.ReissueEnrollment(ctx, alice, enrolled.Worker.ID); proto.CodeOf(err) != proto.CodeConflict {
		t.Errorf("online Worker: %v", err)
	}
	gate.online = false
	// Connected once.
	if _, err := r.st.MarkFirstConnected(ctx, enrolled.Worker.ID, store.UnixMS(r.clock.Now())); err != nil {
		t.Fatal(err)
	}
	if _, err := r.inv.ReissueEnrollment(ctx, alice, enrolled.Worker.ID); proto.CodeOf(err) != proto.CodeConflict {
		t.Errorf("connected Worker: %v", err)
	}
	// Not enrolled with a code.
	paired := store.WorkerRow{ID: store.NewID(), Pub: bytes.Repeat([]byte{7}, 32), Name: "paired", OwnerID: alice.UserID, Kind: store.WorkerKindPrivate, CreatedAt: 1, Pending: true}
	if err := r.st.InsertWorker(ctx, nil, paired); err != nil {
		t.Fatal(err)
	}
	if _, err := r.inv.ReissueEnrollment(ctx, alice, paired.ID); proto.CodeOf(err) != proto.CodeConflict {
		t.Errorf("Worker without a code: %v", err)
	}
	var n int
	if err := r.st.DB().QueryRow(`SELECT COUNT(*) FROM invitation_codes WHERE bound_worker_pub IS NOT NULL`).Scan(&n); err != nil || n != 0 {
		t.Errorf("repair codes = %d, %v", n, err)
	}
	// Without the gate the service refuses.
	plain, err := NewInvitations(InvitationsConfig{Store: r.st, HubFingerprint: r.fpr})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plain.ReissueEnrollment(ctx, alice, enrolled.Worker.ID); err == nil {
		t.Error("a re-issue without the registry")
	}
}

// A reveal for a session reads the code in the same store statement that
// checks the session is still live: a sign-out or revocation that committed
// before the read shows no code and audits a refusal, never a success (v027
// gate, OIDC reveal after session revocation).
func TestInvitationOpsRevealNeedsTheLiveSession(t *testing.T) {
	r := newCodeRig(t, nil)
	ctx := context.Background()
	c, err := r.inv.CreateCode(ctx, root, CodeCreateArgs{Label: "lab"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := r.st.UserByID(ctx, root.UserID)
	if err != nil {
		t.Fatal(err)
	}
	now := store.UnixMS(r.clock.Now())
	sess := store.SessionRow{ID: store.NewID(), TokenHash: "token-hash-of-root", UserID: root.UserID,
		CredentialVersion: u.CredentialVersion, CreatedAt: now, ExpiresAt: now + time.Hour.Milliseconds()}
	if err := r.st.CreateSession(ctx, sess, now); err != nil {
		t.Fatal(err)
	}
	who := root
	who.SessionID = sess.ID
	if got, err := r.inv.RevealCode(ctx, who, c.ID); err != nil || got.Canonical() != c.Code.Canonical() {
		t.Fatalf("reveal with the live session = %v, %v", got, err)
	}
	if _, err := r.st.DeleteSession(ctx, sess.TokenHash); err != nil {
		t.Fatal(err)
	}
	if got, err := r.inv.RevealCode(ctx, who, c.ID); proto.CodeOf(err) != proto.CodeForbidden || got.Canonical() != "" {
		t.Fatalf("reveal after the sign-out = %v, %v", got, err)
	}
	evs := revealEvents(t, r)
	if len(evs) != 2 || evs[0].Outcome != "success" || evs[1].Outcome != "failed" || evs[1].Detail != "reason=session" {
		t.Errorf("reveal events = %+v", evs)
	}
}
