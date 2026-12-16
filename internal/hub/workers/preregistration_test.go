package workers

// Tests of the pre-registration (epic E3, flow 4.3; H15, H23, G7): a person
// signs in in the browser first and gets an invitation code, and the
// machine that uses the code lands in the registration requests under that
// identity.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/testutil/hubcert"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// preRegHub is a test Hub with self-registration on, the users of the
// approval tests, and the enroll_code mode that the code of a
// pre-registration uses.
type preRegHub struct {
	*regHub
	codes   *codeEnrollHub
	changed atomic.Int32
}

func newPreRegHub(t *testing.T) *preRegHub {
	t.Helper()
	h := &preRegHub{}
	h.regHub = newApprovalHub(t, func(o *RegistrationOptions) { o.Changed = func() { h.changed.Add(1) } })
	enr, err := NewEnroller(EnrollConfig{Store: h.st, HubFingerprint: h.fpr, Auditor: h.audit, Now: h.clock.Now, Logger: textLogger(h.logs)})
	if err != nil {
		t.Fatal(err)
	}
	if err := RegisterCodeEnroller(h.svc.Handler(), enr); err != nil {
		t.Fatal(err)
	}
	h.codes = &codeEnrollHub{testHub: h.testHub, enr: enr, clock: h.clock}
	return h
}

// preRegister files a pre-registration for who at the provider "default".
func (h *preRegHub) preRegister(who SignInIdentity, name string) PreRegistered {
	h.t.Helper()
	who.ProviderID = "default"
	pre, err := h.regs.PreRegister(context.Background(), who, name)
	if err != nil {
		h.t.Fatal(err)
	}
	return pre
}

// codeRow is the invitation code of a pre-registration.
func (h *preRegHub) codeRow(pre PreRegistered) store.InvitationCodeRow {
	h.t.Helper()
	c, err := h.st.InvitationCodeByPairingID(context.Background(), pre.Code.PairingID())
	if err != nil {
		h.t.Fatal(err)
	}
	return c
}

// use runs the code exchange of an updated Worker, which announces the
// feature register.
func (h *preRegHub) use(key *identity.Key, code identity.PairingCode) codeAttempt {
	h.t.Helper()
	return h.codes.attemptAs(key, code, func(c *transport.WorkerConfig) {
		c.Features = []string{proto.FeatureEnrollCode, proto.FeatureRegister}
		c.Facts = transport.WorkerFacts{OS: "linux", Arch: "amd64"}
	}, nil)
}

// pending fails unless the Hub answered the code exchange with a valid
// register.pending.
func (a codeAttempt) pending(t *testing.T) proto.RegisterPending {
	t.Helper()
	var f proto.RegisterPending
	if a.err != nil || a.typ != proto.TypeRegisterPending || json.Unmarshal(a.body, &f) != nil {
		t.Fatalf("not a register.pending: err=%v answer=%s", a.err, a.body)
	}
	if perr := f.Check(); perr != nil {
		t.Fatalf("register.pending %s does not check: %v", a.body, perr)
	}
	return f
}

// requestAudits are the audit events registration.request with the outcome.
func (h *preRegHub) requestAudits(outcome string) []audit.Entry {
	h.t.Helper()
	var out []audit.Entry
	for _, e := range h.audited(AuditRegistrationRequest) {
		if e.Outcome == outcome {
			out = append(out, e)
		}
	}
	return out
}

// The sign-in in the browser files a request under the identity that waits
// for its device, with a code linked to it; the machine that uses the code
// lands in the registration requests under that identity, with the deadline
// of the settings, waits in the mode register and is approved as any
// request. The person has no Hub account: the approving admin owns it.
func TestPreRegistrationCodeFilesTheRequest(t *testing.T) {
	h := newPreRegHub(t)
	ctx := context.Background()
	h.settings(func(s *config.HubRegistration) { s.PendingDays = 3 })
	created := h.clock.Now()
	pre := h.preRegister(bobIdP, "lab-box")
	if !pre.ExpiresAt.Equal(created.Add(DefaultCodeValidity)) || len(pre.Code.Canonical()) != 8 {
		t.Fatalf("pre-registration = %+v", pre)
	}
	r := h.request(pre.RequestID)
	if r.State != store.RegistrationAwaitingDevice || r.WorkerPub != nil || r.Origin != store.RegistrationOriginBrowser ||
		r.SignInMethod != store.RegistrationSignInPage || r.ProviderID != "default" || r.Issuer != bobIdP.Issuer ||
		r.Subject != bobIdP.Subject || r.Email != bobIdP.Email || r.Name != "lab-box" ||
		r.ExpiresAt != store.UnixMS(pre.ExpiresAt) || r.RootID != h.fpr.String() {
		t.Fatalf("request = %+v", r)
	}
	c := h.codeRow(pre)
	if c.RequestID != r.ID || c.CreatorID != "" || c.MaxUses != 1 || c.Kind != store.WorkerKindPrivate || c.ApproveAtOnce ||
		c.ExpiresAt != r.ExpiresAt || c.RootID != r.RootID || c.WorkerName != "lab-box" || !c.Sealed || c.UsedAt != 0 {
		t.Fatalf("code = %+v", c)
	}
	if secret, err := h.st.InvitationCodeSecret(ctx, c.ID); err != nil || secret.Canonical() != pre.Code.Canonical() {
		t.Fatalf("the stored code is not the one shown: %v", err)
	}
	// Until a machine used the code the request is not listed.
	if list, err := h.regs.Requests(ctx); err != nil || len(list) != 0 {
		t.Fatalf("listed before the machine: %+v, %v", list, err)
	}
	if ev := h.requestAudits(store.RegistrationAwaitingDevice); len(ev) != 1 || ev[0].Target != r.ID {
		t.Fatalf("audit of the pre-registration = %+v", ev)
	}

	key := newKey(t)
	h.clock.Advance(10 * time.Minute)
	moved := store.UnixMS(h.clock.Now())
	p := h.use(key, pre.Code).pending(t)
	if p.RequestID != r.ID || p.RequestNonce != base64.RawURLEncoding.EncodeToString(r.Nonce) || p.State != proto.RegisterAwaitingApproval ||
		p.Identity != bobIdP.Email || p.ApproveURL != "https://hub.example"+RegisterPagePath(r.ID) {
		t.Fatalf("answer = %+v", p)
	}
	r = h.request(r.ID)
	if r.State != store.RegistrationAwaitingApproval || !bytes.Equal(r.WorkerPub, key.Public()) || r.Name != "lab-box" ||
		r.OS != "linux" || r.Arch != "amd64" || r.SourceAddr == "" || r.ExpiresAt != moved+3*24*time.Hour.Milliseconds() {
		t.Fatalf("request after the code = %+v", r)
	}
	if p.RequestExpiresAt != requestDeadline(time.UnixMilli(r.ExpiresAt)) {
		t.Errorf("pre-registration deadline = %q", p.RequestExpiresAt)
	}
	if got := h.codes.row(c.ID); got.UsedAt != moved || !bytes.Equal(got.UsedByWorkerPub, key.Public()) {
		t.Fatalf("code after the use = %+v", got)
	}
	h.codes.noWorker(key)
	if list, err := h.regs.Requests(ctx); err != nil || len(list) != 1 || list[0].ID != r.ID {
		t.Fatalf("listed = %+v, %v", list, err)
	}
	if h.changed.Load() == 0 {
		t.Error("the change of the requests that wait for approval was not published")
	}
	if ev := h.requestAudits(store.RegistrationAwaitingApproval); len(ev) != 1 || ev[0].Target != r.ID ||
		ev[0].Actor != "worker:"+fingerprintOf(key) || ev[0].Detail != "invitation="+c.ID {
		t.Fatalf("audit of the code = %+v", ev)
	}

	// The machine waits in the mode register; an admin approves it.
	w := h.connect(key)
	if q := w.pending(); q.RequestID != r.ID || q.State != proto.RegisterAwaitingApproval {
		t.Fatalf("waiting = %+v", q)
	}
	wr, err := h.regs.Approve(ctx, regRoot, RegistrationApproval{ID: r.ID, WorkerFingerprint: fingerprintOf(key)})
	if err != nil || wr.OwnerID != regRoot.UserID || wr.Name != store.StandardWorkerName(regRoot.UserID, "lab-box") || wr.Pending {
		t.Fatalf("approval = %+v, %v", wr, err)
	}
	if got := w.welcome(); got.WorkerID != wr.ID {
		t.Fatalf("welcome = %+v, want %s", got, wr.ID)
	}
}

// A pre-registration counts against the limit of open requests of its
// identity, as a request filed from the machine does.
func TestPreRegistrationLimitPerIdentity(t *testing.T) {
	h := newPreRegHub(t)
	h.settings(func(s *config.HubRegistration) { s.MaxOpenPerIdentity = 2 })
	h.preRegister(aliceIdP, "")
	h.file(newKey(t), aliceIdP)
	who := aliceIdP
	who.ProviderID = "default"
	if _, err := h.regs.PreRegister(context.Background(), who, ""); codeOf(err) != proto.CodeTooManyOpenRequests {
		t.Fatalf("third open request: %v", err)
	}
	if n := len(h.requests()); n != 2 {
		t.Fatalf("%d requests, want 2", n)
	}
	// Another identity has its own limit; a name must be a Worker name.
	h.preRegister(bobIdP, "")
	bob := bobIdP
	bob.ProviderID = "default"
	if _, err := h.regs.PreRegister(context.Background(), bob, "lab box"); codeOf(err) != proto.CodeInvalidArgument {
		t.Fatalf("a name with a space: %v", err)
	}
}

// A Worker that does not announce register (a Worker of E1) is told to update
// itself before the code is claimed, and the code stays usable.
func TestPreRegistrationNeedsRegisterFeature(t *testing.T) {
	h := newPreRegHub(t)
	pre := h.preRegister(aliceIdP, "")
	key := newKey(t)
	h.codes.attemptAs(key, pre.Code, func(c *transport.WorkerConfig) { c.Features = []string{proto.FeatureEnrollCode} }, nil).
		refusedBeforeKeyWork(t, proto.CodeClientUpdateRequired)
	if c := h.codeRow(pre); c.UsedAt != 0 || c.RetiredAt != 0 || !c.Sealed {
		t.Fatalf("code after the refusal = %+v", c)
	}
	if n := h.codes.claimsHeld(); n != 0 {
		t.Fatalf("%d codes stay claimed", n)
	}
	if r := h.request(pre.RequestID); r.State != store.RegistrationAwaitingDevice || r.WorkerPub != nil {
		t.Fatalf("request after the refusal = %+v", r)
	}
	if p := h.use(key, pre.Code).pending(t); p.RequestID != pre.RequestID {
		t.Fatalf("answer of the updated Worker = %+v", p)
	}
}

// The code and its request must both be within their time when the
// enrollment transaction runs, not only when the code was claimed; nothing is
// consumed otherwise.
func TestPreRegistrationDeadlinesInsideTheTransaction(t *testing.T) {
	check := func(t *testing.T, h *preRegHub, pre PreRegistered, key *identity.Key) {
		t.Helper()
		if c := h.codeRow(pre); c.UsedAt != 0 {
			t.Errorf("the code was used: %+v", c)
		}
		if r := h.request(pre.RequestID); r.WorkerPub != nil || r.State != store.RegistrationAwaitingDevice {
			t.Errorf("the request moved: %+v", r)
		}
		h.codes.noWorker(key)
	}
	t.Run("the code expires", func(t *testing.T) {
		h := newPreRegHub(t)
		pre := h.preRegister(aliceIdP, "")
		key := newKey(t)
		h.codes.enr.beforeCodeCommit = func() { h.clock.Advance(DefaultCodeValidity) }
		h.use(key, pre.Code).refusedInside(t, proto.CodePairingCodeInvalid)
		check(t, h, pre, key)
	})
	t.Run("the request no longer waits", func(t *testing.T) {
		h := newPreRegHub(t)
		pre := h.preRegister(aliceIdP, "")
		key := newKey(t)
		h.codes.enr.beforeCodeCommit = func() {
			if _, err := h.st.DB().Exec(`UPDATE registration_requests SET expires_at = ? WHERE id = ?`,
				store.UnixMS(h.clock.Now()), pre.RequestID); err != nil {
				t.Error(err)
			}
		}
		h.use(key, pre.Code).refusedInside(t, proto.CodePairingCodeInvalid)
		check(t, h, pre, key)
	})
}

// When the first answer is lost, the same Worker key gets its request back:
// by the exchange with the same code (no restart), and in the mode register
// (after a restart). Nothing is consumed again; another key cannot use the
// code, and once the key is a Worker the code answers with its welcome.
func TestPreRegistrationLostReply(t *testing.T) {
	h := newPreRegHub(t)
	ctx := context.Background()
	pre := h.preRegister(aliceIdP, "")
	key := newKey(t)
	first := h.use(key, pre.Code)
	p := first.pending(t)
	_ = first.res.Channel.Close() // the Worker never recorded the answer
	used := h.codeRow(pre)

	h.clock.Advance(5 * time.Minute)
	again := h.use(key, pre.Code).pending(t)
	if again.RequestID != p.RequestID || again.RequestNonce != p.RequestNonce || again.State != proto.RegisterAwaitingApproval {
		t.Fatalf("retry = %+v, want %+v", again, p)
	}
	if got := h.codeRow(pre); got.UsedAt != used.UsedAt || got.Uses != 1 {
		t.Fatalf("the retry used the code again: %+v", got)
	}
	if ev := h.requestAudits(store.RegistrationAwaitingApproval); len(ev) != 1 {
		t.Fatalf("audit rows of the move = %+v", ev)
	}

	w := h.connect(key)
	q := w.pending()
	if q.RequestID != p.RequestID || q.State != proto.RegisterAwaitingApproval || q.Identity != aliceIdP.Email {
		t.Fatalf("after a restart = %+v", q)
	}
	h.use(newKey(t), pre.Code).refusedBeforeKeyWork(t, proto.CodePairingCodeInvalid)

	// alice's identity is linked to the Hub user u-alice: she approves her
	// own request with the code the machine shows.
	wr, err := h.regs.Approve(ctx, regAlice, RegistrationApproval{ID: p.RequestID, WorkerFingerprint: fingerprintOf(key),
		ConfirmationCode: workerCode(t, w, key, q)})
	if err != nil || wr.OwnerID != regAlice.UserID {
		t.Fatalf("approval = %+v, %v", wr, err)
	}
	w.welcome()
	if got := h.use(key, pre.Code).welcome(t); got.WorkerID != wr.ID {
		t.Fatalf("retry of a Worker = %+v, want %s", got, wr.ID)
	}

	t.Run("rejected", func(t *testing.T) {
		h := newPreRegHub(t)
		pre := h.preRegister(bobIdP, "")
		key := newKey(t)
		p := h.use(key, pre.Code).pending(t)
		if err := h.regs.Reject(ctx, regRoot, p.RequestID, ""); err != nil {
			t.Fatal(err)
		}
		h.use(key, pre.Code).refusedInside(t, proto.CodeRegistrationRejected)
	})
}

// The code of a pre-registration is shown once, at its sign-in: not even an
// admin can show it again on the invitations page or by invitation_reveal.
func TestPreRegistrationCodeNotShownAgain(t *testing.T) {
	h := newPreRegHub(t)
	pre := h.preRegister(aliceIdP, "")
	inv, err := NewInvitations(InvitationsConfig{Store: h.st, HubFingerprint: h.fpr, Auditor: h.audit, Now: h.clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id := h.codeRow(pre).ID
	if err := inv.CheckReveal(ctx, root, id); proto.CodeOf(err) != proto.CodeConflict {
		t.Fatalf("check = %v", err)
	}
	if code, err := inv.RevealCode(ctx, root, id); proto.CodeOf(err) != proto.CodeConflict || code.PairingID() != "" {
		t.Fatalf("reveal = %v, %v", code, err)
	}
}

// A rotation of the Hub root closes the requests that wait for their device
// as expired, as those that wait for approval, and retires their codes.
func TestPreRegistrationRotation(t *testing.T) {
	h := newPreRegHub(t)
	waiting := h.preRegister(aliceIdP, "")
	moved := h.preRegister(bobIdP, "")
	h.use(newKey(t), moved.Code).pending(t)
	h.rotateInStore(hubcert.New(t))
	for _, pre := range []PreRegistered{waiting, moved} {
		if r := h.request(pre.RequestID); r.State != store.RegistrationExpired || r.DecidedAt == 0 {
			t.Errorf("request after the rotation = %+v", r)
		}
	}
	if c := h.codeRow(waiting); c.RetiredAt == 0 || c.Sealed {
		t.Errorf("code after the rotation = %+v", c)
	}
}

// A fresh pre-registration code on a Worker key that already has another
// request waiting is answered with a conflict that says why; the code stays
// unused (store.ErrKeyHasOtherRequest).
func TestPreRegistrationOtherOpenRequest(t *testing.T) {
	pe, _ := codeError(fmt.Errorf("enroll: %w", store.ErrKeyHasOtherRequest))
	if pe.Code != proto.CodeConflict || !strings.Contains(pe.Message, "was not used") {
		t.Fatalf("answer = %+v", pe)
	}
}
