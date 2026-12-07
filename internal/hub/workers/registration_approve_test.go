package workers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/ratelimit"
)

// The callers of the approval tests: the admin u-root, the Hub user u-alice,
// to whom alice's OIDC identity is linked, and the Hub user u-bob, to whom
// nothing is linked. Both Hub users hold the role "user".
var (
	regRoot  = RegistrationCaller{UserID: "u-root", Actor: "u-root", Admin: true, IP: netip.MustParseAddr("192.0.2.30")}
	regAlice = RegistrationCaller{UserID: "u-alice", Actor: "u-alice", IP: netip.MustParseAddr("192.0.2.31")}
	regBob   = RegistrationCaller{UserID: "u-bob", Actor: "u-bob", IP: netip.MustParseAddr("192.0.2.32")}
)

// newApprovalHub is a test Hub with self-registration on and the users of
// the approval tests. mutate changes the options of self-registration.
func newApprovalHub(t *testing.T, mutate func(*RegistrationOptions)) *regHub {
	t.Helper()
	h := newRegHub(t, mutate)
	for _, id := range []string{regRoot.UserID, regAlice.UserID, regBob.UserID} {
		ensureUser(t, h.st, id)
	}
	if _, err := h.st.DB().Exec(`INSERT INTO user_roles (user_id, role, source) VALUES (?, 'admin', 'local'), (?, 'user', 'idp'), (?, 'user', 'local')`,
		regRoot.UserID, regAlice.UserID, regBob.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.DB().Exec(`INSERT INTO external_identities (id, user_id, issuer, subject, provider_id, created_at, last_login_at)
		VALUES (?, ?, ?, ?, 'default', 1, 1)`, store.NewID(), regAlice.UserID, aliceIdP.Issuer, aliceIdP.Subject); err != nil {
		t.Fatal(err)
	}
	return h
}

// workerCode is the confirmation code the Worker of p computes and shows.
func workerCode(t *testing.T, w *regWorker, key *identity.Key, p proto.RegisterPending) string {
	t.Helper()
	nonce, err := base64.RawURLEncoding.DecodeString(p.RequestNonce)
	if err != nil {
		t.Fatal(err)
	}
	code, err := identity.ConfirmCode(w.res.Pin.Pub, key.Public(), nonce)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

// otherCode is a well-formed code that is not code.
func otherCode(code string) string {
	if code == "000-000" {
		return "000-001"
	}
	return "000-000"
}

func protoCode(err error) (proto.Code, map[string]any) {
	var pe *proto.Error
	if !errors.As(err, &pe) {
		return "", nil
	}
	var d map[string]any
	_ = json.Unmarshal(pe.Details, &d)
	return pe.Code, d
}

func fingerprintOf(key *identity.Key) string { return string(fingerprintOfPub(key.Public())) }

// An admin sees every request with its confirmation code and approves with
// a click; the Worker is welcomed, owned by the admin when the identity is
// linked to no Hub user. The users see only their own requests, without the
// code.
func TestRegistrationApprovalAdminClick(t *testing.T) {
	h := newApprovalHub(t, nil)
	ctx := context.Background()
	key := newKey(t)
	w, p := h.file(key, bobIdP)

	list, err := h.regs.ListRequests(ctx, regRoot, "")
	if err != nil || len(list) != 1 || list[0].ID != p.RequestID {
		t.Fatalf("admin list = %+v, %v", list, err)
	}
	if in := list[0]; in.ConfirmationCode != workerCode(t, w, key, p) || in.Nonce != nil || in.LinkedUserID != "" ||
		string(in.WorkerFingerprint) != fingerprintOf(key) || in.Email != bobIdP.Email {
		t.Fatalf("admin row = %+v", in)
	}
	for _, c := range []RegistrationCaller{regAlice, regBob} {
		if list, err := h.regs.ListRequests(ctx, c, ""); err != nil || len(list) != 0 {
			t.Errorf("%s list = %+v, %v", c.UserID, list, err)
		}
	}
	// A wrong fingerprint approves nothing.
	if _, err := h.regs.Approve(ctx, regRoot, RegistrationApproval{ID: p.RequestID, WorkerFingerprint: fingerprintOf(newKey(t))}); codeOf(err) != proto.CodeConflict {
		t.Fatalf("wrong fingerprint: %v", err)
	}

	wr, err := h.regs.Approve(ctx, regRoot, RegistrationApproval{ID: p.RequestID, WorkerFingerprint: fingerprintOf(key)})
	if err != nil {
		t.Fatal(err)
	}
	if wr.OwnerID != regRoot.UserID || wr.Pending || wr.ApprovedBy != regRoot.UserID {
		t.Fatalf("worker = %+v", wr)
	}
	if got := w.welcome(); got.WorkerID != wr.ID {
		t.Fatalf("welcome = %+v, want %s", got, wr.ID)
	}
	if row := h.request(p.RequestID); row.State != store.RegistrationApproved || row.DecidedBy != regRoot.UserID {
		t.Errorf("request = %+v", row)
	}
	ev := h.audited(AuditRegistrationApprove)
	if len(ev) != 1 || ev[0].Actor != regRoot.UserID || ev[0].Target != p.RequestID || ev[0].Outcome != store.RegistrationApproved ||
		ev[0].Detail != "worker="+wr.ID+" owner="+regRoot.UserID {
		t.Errorf("audit = %+v", ev)
	}
	// It is listed as approved, without a code, and no longer as waiting.
	if list, err := h.regs.ListRequests(ctx, regRoot, store.RegistrationApproved); err != nil || len(list) != 1 || list[0].ConfirmationCode != "" {
		t.Errorf("approved list = %+v, %v", list, err)
	}
	if list, err := h.regs.ListRequests(ctx, regRoot, ""); err != nil || len(list) != 0 {
		t.Errorf("waiting list = %+v, %v", list, err)
	}
	// A second approval changes nothing.
	if _, err := h.regs.Approve(ctx, regRoot, RegistrationApproval{ID: p.RequestID, WorkerFingerprint: fingerprintOf(key)}); codeOf(err) != proto.CodeConflict {
		t.Errorf("second approval: %v", err)
	}
}

// A Hub user approves their own request by typing the code the Worker
// shows; a wrong code is counted and answered with the attempts left. Other
// users see nothing of it.
func TestRegistrationApprovalTypedCode(t *testing.T) {
	h := newApprovalHub(t, nil)
	ctx := context.Background()
	key := newKey(t)
	w, p := h.file(key, aliceIdP)
	code := workerCode(t, w, key, p)

	list, err := h.regs.ListRequests(ctx, regAlice, "")
	if err != nil || len(list) != 1 || list[0].ID != p.RequestID || list[0].LinkedUserID != regAlice.UserID {
		t.Fatalf("own list = %+v, %v", list, err)
	}
	if list[0].ConfirmationCode != "" || list[0].Nonce != nil {
		t.Fatalf("a non-admin sees the code or the nonce: %+v", list[0])
	}
	if list, err := h.regs.ListRequests(ctx, regBob, ""); err != nil || len(list) != 0 {
		t.Errorf("another user's list = %+v, %v", list, err)
	}
	a := RegistrationApproval{ID: p.RequestID, WorkerFingerprint: fingerprintOf(key)}
	// Another user cannot see it, and cannot approve or reject it.
	bob := a
	bob.ConfirmationCode = code
	if _, err := h.regs.Approve(ctx, regBob, bob); codeOf(err) != proto.CodeNotFound {
		t.Errorf("another user approves: %v", err)
	}
	if err := h.regs.Reject(ctx, regBob, p.RequestID, ""); codeOf(err) != proto.CodeNotFound {
		t.Errorf("another user rejects: %v", err)
	}
	// Without a code; with an owner, which only an admin chooses.
	if c, d := protoCode(func() error { _, err := h.regs.Approve(ctx, regAlice, a); return err }()); c != proto.CodeInvalidArgument || d["field"] != "confirmation_code" {
		t.Errorf("without a code: %s %v", c, d)
	}
	owner := a
	owner.ConfirmationCode, owner.OwnerID = code, regBob.UserID
	if _, err := h.regs.Approve(ctx, regAlice, owner); codeOf(err) != proto.CodeForbidden {
		t.Errorf("a user chooses the owner: %v", err)
	}
	// A wrong code.
	wrong := a
	wrong.ConfirmationCode = otherCode(code)
	_, err = h.regs.Approve(ctx, regAlice, wrong)
	if c, d := protoCode(err); c != proto.CodeConfirmationCodeWrong || d["attempts_left"] != float64(store.MaxRegistrationWrongCodes-1) {
		t.Fatalf("wrong code: %s %v", c, d)
	}
	if row := h.request(p.RequestID); row.WrongCodes != 1 || row.State != store.RegistrationAwaitingApproval {
		t.Fatalf("after a wrong code: %+v", row)
	}
	// The right code, also without its dash.
	right := a
	right.ConfirmationCode = strings.ReplaceAll(code, "-", "")
	wr, err := h.regs.Approve(ctx, regAlice, right)
	if err != nil {
		t.Fatal(err)
	}
	if wr.OwnerID != regAlice.UserID || wr.Pending {
		t.Fatalf("worker = %+v", wr)
	}
	if got := w.welcome(); got.WorkerID != wr.ID {
		t.Fatalf("welcome = %+v", got)
	}
}

// After five wrong codes typed approval is closed for the request, also with
// the right code; an admin can still approve it, and the linked user owns
// the Worker.
func TestRegistrationApprovalFiveWrongCodes(t *testing.T) {
	h := newApprovalHub(t, func(o *RegistrationOptions) {
		lim, err := ratelimit.New(ratelimit.Config{Policies: map[ratelimit.Policy]ratelimit.Spec{
			ratelimit.PolicyRegisterConfirm: {IP: ratelimit.Bucket{Burst: 100, Interval: time.Second}, Target: ratelimit.Bucket{Burst: 100, Interval: time.Second}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		o.Limiter = lim
	})
	ctx := context.Background()
	key := newKey(t)
	w, p := h.file(key, aliceIdP)
	code := workerCode(t, w, key, p)
	a := RegistrationApproval{ID: p.RequestID, WorkerFingerprint: fingerprintOf(key), ConfirmationCode: otherCode(code)}
	for i := 1; i <= store.MaxRegistrationWrongCodes; i++ {
		_, err := h.regs.Approve(ctx, regAlice, a)
		if c, d := protoCode(err); c != proto.CodeConfirmationCodeWrong || d["attempts_left"] != float64(store.MaxRegistrationWrongCodes-i) {
			t.Fatalf("wrong code %d: %s %v", i, c, d)
		}
	}
	a.ConfirmationCode = code
	if _, err := h.regs.Approve(ctx, regAlice, a); codeOf(err) != proto.CodeForbidden || !strings.Contains(err.Error(), "admin") {
		t.Fatalf("the right code after five wrong ones: %v", err)
	}
	if row := h.request(p.RequestID); row.WrongCodes != store.MaxRegistrationWrongCodes || row.State != store.RegistrationAwaitingApproval {
		t.Fatalf("request = %+v", row)
	}
	wr, err := h.regs.Approve(ctx, regRoot, RegistrationApproval{ID: p.RequestID, WorkerFingerprint: fingerprintOf(key)})
	if err != nil || wr.OwnerID != regAlice.UserID {
		t.Fatalf("admin approval = %+v, %v", wr, err)
	}
	if got := w.welcome(); got.WorkerID != wr.ID {
		t.Fatalf("welcome = %+v", got)
	}
}

// The owner: the linked user, whom an admin cannot replace; without a linked
// user the approving admin, or the user the admin chooses in the same step.
func TestRegistrationApprovalOwner(t *testing.T) {
	h := newApprovalHub(t, nil)
	ctx := context.Background()

	linkedKey := newKey(t)
	lw, lp := h.file(linkedKey, aliceIdP)
	la := RegistrationApproval{ID: lp.RequestID, WorkerFingerprint: fingerprintOf(linkedKey), OwnerID: regBob.UserID}
	if c, d := protoCode(func() error { _, err := h.regs.Approve(ctx, regRoot, la); return err }()); c != proto.CodeInvalidArgument || d["field"] != "owner_id" {
		t.Errorf("another owner for a linked identity: %s %v", c, d)
	}
	la.OwnerID = ""
	if wr, err := h.regs.Approve(ctx, regRoot, la); err != nil || wr.OwnerID != regAlice.UserID {
		t.Fatalf("linked owner = %+v, %v", wr, err)
	}
	lw.welcome()

	key := newKey(t)
	w, p := h.file(key, bobIdP)
	a := RegistrationApproval{ID: p.RequestID, WorkerFingerprint: fingerprintOf(key), OwnerID: store.NewID()}
	if c, d := protoCode(func() error { _, err := h.regs.Approve(ctx, regRoot, a); return err }()); c != proto.CodeInvalidArgument || d["field"] != "owner_id" {
		t.Errorf("an unknown owner: %s %v", c, d)
	}
	a.OwnerID = regBob.UserID
	wr, err := h.regs.Approve(ctx, regRoot, a)
	if err != nil || wr.OwnerID != regBob.UserID || wr.ApprovedBy != regRoot.UserID {
		t.Fatalf("chosen owner = %+v, %v", wr, err)
	}
	if got := w.welcome(); got.WorkerID != wr.ID {
		t.Fatalf("welcome = %+v", got)
	}
}

// A rejection by the user of their own request closes it; the Worker is told,
// and the reason is in the audit row.
func TestRegistrationApprovalReject(t *testing.T) {
	h := newApprovalHub(t, nil)
	ctx := context.Background()
	key := newKey(t)
	w, p := h.file(key, aliceIdP)
	if err := h.regs.Reject(ctx, regAlice, p.RequestID, "not my machine"); err != nil {
		t.Fatal(err)
	}
	w.refused(proto.CodeRegistrationRejected)
	if row := h.request(p.RequestID); row.State != store.RegistrationRejected || row.DecidedBy != regAlice.UserID {
		t.Errorf("request = %+v", row)
	}
	ev := h.audited(AuditRegistrationReject)
	if len(ev) != 1 || ev[0].Actor != regAlice.UserID || ev[0].Target != p.RequestID || ev[0].Detail != `reason="not my machine"` {
		t.Errorf("audit = %+v", ev)
	}
	if err := h.regs.Reject(ctx, regRoot, p.RequestID, ""); codeOf(err) != proto.CodeConflict {
		t.Errorf("second rejection: %v", err)
	}
	if _, err := h.regs.Approve(ctx, regRoot, RegistrationApproval{ID: p.RequestID, WorkerFingerprint: fingerprintOf(key)}); codeOf(err) != proto.CodeConflict {
		t.Errorf("approval after the rejection: %v", err)
	}
	if list, err := h.regs.ListRequests(ctx, regAlice, store.RegistrationRejected); err != nil || len(list) != 1 {
		t.Errorf("rejected list = %+v, %v", list, err)
	}
	if err := h.regs.Reject(ctx, regRoot, store.NewID(), ""); codeOf(err) != proto.CodeNotFound {
		t.Errorf("unknown request: %v", err)
	}
}

// Typed codes are rate limited by client address and request; an admin's
// click is not.
func TestRegistrationApprovalRateLimit(t *testing.T) {
	h := newApprovalHub(t, func(o *RegistrationOptions) {
		lim, err := ratelimit.New(ratelimit.Config{Policies: map[ratelimit.Policy]ratelimit.Spec{
			ratelimit.PolicyRegisterConfirm: {IP: ratelimit.Bucket{Burst: 1, Interval: time.Hour}, Target: ratelimit.Bucket{Burst: 1, Interval: time.Hour}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		o.Limiter = lim
	})
	ctx := context.Background()
	key := newKey(t)
	w, p := h.file(key, aliceIdP)
	a := RegistrationApproval{ID: p.RequestID, WorkerFingerprint: fingerprintOf(key), ConfirmationCode: otherCode(workerCode(t, w, key, p))}
	if _, err := h.regs.Approve(ctx, regAlice, a); codeOf(err) != proto.CodeConfirmationCodeWrong {
		t.Fatalf("first code: %v", err)
	}
	_, err := h.regs.Approve(ctx, regAlice, a)
	var rl *RateLimitError
	if codeOf(err) != proto.CodeRateLimited || !errors.As(err, &rl) || rl.RetryAfter() <= 0 {
		t.Fatalf("second code: %v", err)
	}
	if row := h.request(p.RequestID); row.WrongCodes != 1 {
		t.Errorf("a limited attempt was counted: %+v", row)
	}
	if _, err := h.regs.Approve(ctx, regRoot, RegistrationApproval{ID: p.RequestID, WorkerFingerprint: fingerprintOf(key)}); err != nil {
		t.Fatalf("admin approval: %v", err)
	}
}

// Of two decisions that race, exactly one takes effect: an admin's approval
// against the user's typed approval or rejection.
func TestRegistrationApprovalRaces(t *testing.T) {
	h := newApprovalHub(t, nil)
	ctx := context.Background()
	for i := range 6 {
		key := newKey(t)
		w, p := h.file(key, aliceIdP)
		code := workerCode(t, w, key, p)
		var (
			wg         sync.WaitGroup
			errA, errB error
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, errA = h.regs.Approve(ctx, regRoot, RegistrationApproval{ID: p.RequestID, WorkerFingerprint: fingerprintOf(key)})
		}()
		go func() {
			defer wg.Done()
			if i%2 == 0 {
				_, errB = h.regs.Approve(ctx, regAlice, RegistrationApproval{ID: p.RequestID, WorkerFingerprint: fingerprintOf(key), ConfirmationCode: code})
				return
			}
			errB = h.regs.Reject(ctx, regAlice, p.RequestID, "")
		}()
		wg.Wait()
		if (errA == nil) == (errB == nil) {
			t.Fatalf("race %d: %v, %v", i, errA, errB)
		}
		for _, err := range []error{errA, errB} {
			if err != nil && codeOf(err) != proto.CodeConflict {
				t.Fatalf("race %d: %v", i, err)
			}
		}
		switch row := h.request(p.RequestID); row.State {
		case store.RegistrationApproved:
			w.welcome()
		case store.RegistrationRejected:
			w.refused(proto.CodeRegistrationRejected)
		default:
			t.Fatalf("race %d: %+v", i, row)
		}
		w.close()
	}
}
