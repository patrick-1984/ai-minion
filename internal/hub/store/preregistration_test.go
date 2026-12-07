package store

// Tests of the store part of the pre-registration (epic E3, flow 4.3, H15):
// a request that waits for its device is stored together with its
// invitation code, and the code moves the request to the Worker key.

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/identity"
)

// preRegRow is a request of the OIDC identity subject at acme made in the
// browser first at 1000, waiting for its device for one hour, and the
// invitation code linked to it.
func preRegRow(subject string) (RegistrationRequestRow, InvitationCodeRow, identity.PairingCode) {
	r := regRow(0, subject)
	r.WorkerPub, r.Name, r.OS, r.Arch, r.SourceAddr = nil, "", "", "", ""
	r.Origin, r.SignInMethod, r.State = RegistrationOriginBrowser, RegistrationSignInPage, RegistrationAwaitingDevice
	code := identity.NewPairingCode()
	c := InvitationCodeRow{ID: NewID(), PairingID: code.PairingID(), Kind: WorkerKindPrivate, MaxUses: 1, RootID: codeRoot,
		CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, RequestID: r.ID}
	return r, c, code
}

// TestPreRegistrationStore: the request and its code are stored in one
// transaction, a code that is not one of a pre-registration is refused, and
// the code moves its request to the Worker key that uses it.
func TestPreRegistrationStore(t *testing.T) {
	s := openRegistrationTest(t)
	ctx := context.Background()
	r, c, code := preRegRow("alice")
	if err := s.InsertRegistrationRequest(ctx, InsertRegistrationParams{Row: r, MaxOpenPerIdentity: 5, CodeRow: &c, Code: code}); err != nil {
		t.Fatal(err)
	}
	if got := invCodeRow(t, s, c.ID); got.RequestID != r.ID || got.CreatorID != "" || !got.Sealed {
		t.Fatalf("code = %+v", got)
	}
	if got, err := s.CheckInvitationCode(ctx, c.PairingID, pub(1), codeRoot, 2000); err != nil || got.ID != c.ID {
		t.Fatalf("check of a code without a creator = %+v, %v", got, err)
	}

	for name, edit := range map[string]func(*RegistrationRequestRow, *InvitationCodeRow){
		"request that waits for approval": func(r *RegistrationRequestRow, _ *InvitationCodeRow) {
			r.WorkerPub, r.Origin, r.State = pub(3), RegistrationOriginClient, RegistrationAwaitingApproval
		},
		"another request":    func(_ *RegistrationRequestRow, c *InvitationCodeRow) { c.RequestID = NewID() },
		"a creator":          func(_ *RegistrationRequestRow, c *InvitationCodeRow) { c.CreatorID = "owner" },
		"several uses":       func(_ *RegistrationRequestRow, c *InvitationCodeRow) { c.MaxUses = 2 },
		"approve at once":    func(_ *RegistrationRequestRow, c *InvitationCodeRow) { c.ApproveAtOnce = true },
		"another expiry":     func(_ *RegistrationRequestRow, c *InvitationCodeRow) { c.ExpiresAt++ },
		"infrastructure":     func(_ *RegistrationRequestRow, c *InvitationCodeRow) { c.Kind = WorkerKindInfrastructure },
		"another pairing id": func(_ *RegistrationRequestRow, c *InvitationCodeRow) { c.PairingID = "ZZZZ" },
	} {
		r, c, code := preRegRow("bob")
		edit(&r, &c)
		if err := s.InsertRegistrationRequest(ctx, InsertRegistrationParams{Row: r, MaxOpenPerIdentity: 5, CodeRow: &c, Code: code}); err == nil {
			t.Errorf("%s: stored", name)
		}
	}
	// A pairing id that another code has stores neither the request nor the
	// code.
	r2, c2, _ := preRegRow("bob")
	c2.PairingID = c.PairingID
	if err := s.InsertRegistrationRequest(ctx, InsertRegistrationParams{Row: r2, MaxOpenPerIdentity: 5, CodeRow: &c2, Code: code}); !errors.Is(err, ErrInvitationPairingIDTaken) {
		t.Fatalf("pairing id taken: %v", err)
	}
	if _, err := s.RegistrationRequestByID(ctx, r2.ID); !errors.Is(err, ErrRegistrationNotFound) {
		t.Fatalf("the request was stored: %v", err)
	}

	p := codeEnroll(c, 1, 2000)
	p.OS, p.Arch, p.RequestDeadline = "linux", "arm64", 2000+7*24*hourMS
	res, err := s.EnrollWithCode(ctx, p)
	if err != nil || res.Registration == nil || res.Existing || res.Registration.ID != r.ID {
		t.Fatalf("enroll = %+v, %v", res, err)
	}
	got := regByID(t, s, r.ID)
	if got.State != RegistrationAwaitingApproval || !bytes.Equal(got.WorkerPub, pub(1)) || got.Name != "pi" || got.OS != "linux" ||
		got.Arch != "arm64" || got.SourceAddr != "192.0.2.10" || got.ExpiresAt != p.RequestDeadline {
		t.Fatalf("request = %+v", got)
	}
	noWorker(t, s, 1)
	// The retry of the same key gives the request back and consumes nothing.
	again, err := s.EnrollWithCode(ctx, codeEnroll(c, 1, 3000))
	if err != nil || again.Registration == nil || !again.Existing || again.Registration.ID != r.ID {
		t.Fatalf("retry = %+v, %v", again, err)
	}
	if u := invCodeRow(t, s, c.ID); u.Uses != 1 || u.UsedAt != 2000 {
		t.Fatalf("code after the retry = %+v", u)
	}
	// A fresh code of another identity on the same key, whose request still
	// waits: refused, the other request is not returned, and the fresh code
	// and its request stay unused.
	rb, cb, codeB := preRegRow("bob")
	if err := s.InsertRegistrationRequest(ctx, InsertRegistrationParams{Row: rb, MaxOpenPerIdentity: 5, CodeRow: &cb, Code: codeB}); err != nil {
		t.Fatal(err)
	}
	pb := codeEnroll(cb, 1, 3000)
	pb.RequestDeadline = 3000 + 7*24*hourMS
	if res, err := s.EnrollWithCode(ctx, pb); !errors.Is(err, ErrKeyHasOtherRequest) || res.Registration != nil {
		t.Fatalf("fresh code on a key with another request = %+v, %v", res, err)
	}
	if u := invCodeRow(t, s, cb.ID); u.Uses != 0 {
		t.Fatalf("the fresh code was used: %+v", u)
	}
	if got := regByID(t, s, rb.ID); got.State != RegistrationAwaitingDevice || got.WorkerPub != nil {
		t.Fatalf("the fresh request moved: %+v", got)
	}
}

// The time of a code enrollment is read once the transaction holds the write
// lock: a code whose time ran out while the enrollment waited for the lock is
// refused and moves nothing, and the request's approval deadline counts from
// that time (v0.33.1, e4 followups 17).
func TestPreRegistrationStoreTimeUnderTheLock(t *testing.T) {
	s := openRegistrationTest(t)
	ctx := context.Background()
	r, c, code := preRegRow("alice")
	if err := s.InsertRegistrationRequest(ctx, InsertRegistrationParams{Row: r, MaxOpenPerIdentity: 5, CodeRow: &c, Code: code}); err != nil {
		t.Fatal(err)
	}
	const wait = 7 * 24 * hourMS
	p := codeEnroll(c, 1, 2000)
	p.RequestDeadline = 2000 + wait
	p.PendingDeadline = func(now int64) int64 { return now + wait }
	p.Clock = func() int64 { return c.ExpiresAt }
	if _, err := s.EnrollWithCode(ctx, p); !errors.Is(err, ErrInvitationExpired) {
		t.Fatalf("a code that expired while the enrollment waited: %v", err)
	}
	if got := regByID(t, s, r.ID); got.State != RegistrationAwaitingDevice || got.WorkerPub != nil {
		t.Fatalf("request = %+v", got)
	}
	late := c.ExpiresAt - 10
	p.Clock = func() int64 { return late }
	p.RequestAudit = &AuditRow{ID: NewID(), TS: 2000, Actor: "worker:x", Action: "registration.request", Outcome: RegistrationAwaitingApproval}
	if _, err := s.EnrollWithCode(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got := regByID(t, s, r.ID); got.State != RegistrationAwaitingApproval || got.ExpiresAt != late+wait {
		t.Fatalf("request = %+v, want the deadline %d", got, late+wait)
	}
	if u := invCodeRow(t, s, c.ID); u.UsedAt != late {
		t.Fatalf("used at %d, want %d", u.UsedAt, late)
	}
	if p.RequestAudit.TS != 2000 {
		t.Error("the caller's audit row was changed")
	}
}
