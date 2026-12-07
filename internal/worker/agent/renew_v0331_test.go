package agent

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// failingResumeRepo is a Worker state whose deletion of the registration
// resume record fails.
type failingResumeRepo struct{ *store.Store }

func (failingResumeRepo) DeleteRegisterResume(context.Context) (bool, error) {
	return false, errors.New("injected: cannot delete the registration resume record")
}

// A key renewal that fails after it kept the old identity (here: the
// registration resume record cannot be deleted) leaves the enrollment in
// place and nothing that the Worker service would revoke it by.
func TestRenewWorkerIdentityFailureLeavesNoPendingRevocationOfTheActiveEnrollment(t *testing.T) {
	_, st, dir := newEnrollments(t)
	e := NewEnrollments(failingResumeRepo{st}, dir)
	if _, err := e.LoadOrCreateKey(); err != nil {
		t.Fatal(err)
	}
	root := bytes.Repeat([]byte{3}, 32)
	if err := e.Commit(context.Background(), Enrollment{Pin: identity.Pin{Pub: root}, HubURL: "https://hub.example",
		Ratchet: transport.Ratchet{Root: root, MaxSerial: 4}}); err != nil {
		t.Fatal(err)
	}
	if _, err := RenewWorkerIdentity(context.Background(), e); err == nil {
		t.Fatal("the renewal succeeded although the resume record could not be deleted")
	}
	if _, ok, _ := e.Load(context.Background()); !ok {
		t.Fatal("the enrollment was wiped")
	}
	if p, err := e.RetiredStore().List(); err != nil || len(p) != 0 {
		t.Fatalf("pending revocations of the active enrollment = %d, %v", len(p), err)
	}
	if s, _ := e.RetiredStore().staged(); len(s) != 0 {
		t.Fatalf("staged revocations left = %v", s)
	}
	// The renewal itself still works once the state can be written.
	if _, err := RenewWorkerIdentity(context.Background(), NewEnrollments(st, dir)); err != nil {
		t.Fatal(err)
	}
	if r := loadRetired(t, e.RetiredStore()); r.HubURL != "https://hub.example" || r.MaxSerial != 4 {
		t.Fatalf("retired = %+v", r)
	}
}

// A registration settles an interrupted reset or key renewal before it loads
// the key: the old key is never registered again.
func TestRegistrationSettlesAStagedRevocationFirst(t *testing.T) {
	r, _, old := leaveRig(t, true)
	fp := committedReset(t, r)
	reg, err := NewRegisterer(RegisterConfig{Enrollment: r.enr, HubURL: "https://other-hub.example"})
	if err != nil {
		t.Fatal(err)
	}
	run, _, enrolled, err := reg.begin(context.Background())
	if err != nil || enrolled {
		t.Fatalf("begin = %v, %v", enrolled, err)
	}
	if string(run.key.Public()) == string(old.Public()) {
		t.Fatal("the registration uses the key of the interrupted reset")
	}
	if p, _ := NewRetiredStore(r.dir).List(); len(p) != 1 || p[0].Fingerprint() != fp {
		t.Fatalf("pending = %+v", p)
	}
}

func saveBothResumes(t *testing.T, st *store.Store, enrollHub, registerHub string) {
	t.Helper()
	ctx := context.Background()
	if err := st.SaveEnrollResume(ctx, store.EnrollResume{HubURL: enrollHub, PairingID: identity.NewPairingCode().PairingID(),
		RootPub: bytes.Repeat([]byte{7}, 32), Serial: 3, CertSHA256: bytes.Repeat([]byte{1}, 32)}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRegisterResume(ctx, store.RegisterResume{HubURL: registerHub, RootPub: bytes.Repeat([]byte{8}, 32), Serial: 5,
		CertSHA256: bytes.Repeat([]byte{1}, 32), Basis: store.RegisterBasisTLS, RequestID: "req-1", Nonce: bytes.Repeat([]byte{2}, 32),
		State: store.RegisterAwaitingApproval}); err != nil {
		t.Fatal(err)
	}
}

// Reset and replace keep the Hub of a registration under way (its welcome may
// have been lost after the Hub approved it) for the revocation.
func TestLeavingIdentityKeepsTheHubOfARegistrationUnderWay(t *testing.T) {
	e, st, dir := newEnrollments(t)
	old, err := e.LoadOrCreateKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRegisterResume(context.Background(), store.RegisterResume{HubURL: "https://hub-b.example",
		RootPub: bytes.Repeat([]byte{8}, 32), Serial: 5, CertSHA256: bytes.Repeat([]byte{1}, 32), Basis: store.RegisterBasisTLS, RequestID: "req-1",
		Nonce: bytes.Repeat([]byte{2}, 32), State: store.RegisterAwaitingApproval}); err != nil {
		t.Fatal(err)
	}
	rec, ok, err := LeavingIdentity(context.Background(), st, dir, ops.RetireReasonReset)
	if err != nil || !ok {
		t.Fatalf("LeavingIdentity = %v, %v", ok, err)
	}
	if rec.HubURL != "https://hub-b.example" || !bytes.Equal(rec.Pin.Pub, bytes.Repeat([]byte{8}, 32)) || rec.MaxSerial != 5 ||
		!rec.EnrollPending || rec.Fingerprint() != string(old.Fingerprint()) {
		t.Fatalf("leaving = %+v", rec)
	}
	// The reset makes it pending and deletes the key.
	if _, err := ResetWorker(context.Background(), ResetOptions{StateDir: dir, Store: st, RetireReason: ops.RetireReasonReset}); err != nil {
		t.Fatal(err)
	}
	if r := loadRetired(t, NewRetiredStore(dir)); r.HubURL != "https://hub-b.example" {
		t.Fatalf("pending = %+v", r)
	}
}

// Both an invitation code exchange and a registration of the key under way
// with different Hubs: neither the reset nor the key renewal can keep a
// revocation for both, so both refuse and change nothing.
func TestAdmissionsAtTwoHubsStopResetAndRenewal(t *testing.T) {
	e, st, dir := newEnrollments(t)
	if _, err := e.LoadOrCreateKey(); err != nil {
		t.Fatal(err)
	}
	saveBothResumes(t, st, "https://hub-a.example", "https://hub-b.example")
	if _, err := RenewWorkerIdentity(context.Background(), e); !errors.Is(err, ErrAdmissionsAtTwoHubs) {
		t.Fatalf("renewal = %v, want ErrAdmissionsAtTwoHubs", err)
	}
	if _, err := ResetWorker(context.Background(), ResetOptions{StateDir: dir, Store: st, RetireReason: ops.RetireReasonReset}); !errors.Is(err, ErrAdmissionsAtTwoHubs) {
		t.Fatalf("reset = %v, want ErrAdmissionsAtTwoHubs", err)
	}
	if _, ok, _ := e.LoadEnrollResume(context.Background()); !ok {
		t.Error("the enrollment resume record went")
	}
	if _, ok, _ := e.LoadRegisterResume(context.Background()); !ok {
		t.Error("the registration resume record went")
	}
	if _, err := os.Stat(filepath.Join(dir, WorkerKeyFile)); err != nil {
		t.Errorf("the key went: %v", err)
	}
	if p, _ := e.RetiredStore().List(); len(p) != 0 {
		t.Errorf("pending = %d", len(p))
	}
}

// An admission under way whose key is missing on this machine (a partial
// restore): the renewal refuses and keeps the record that names the Hub.
func TestRenewWorkerIdentityRefusesAnAdmissionWithoutItsKey(t *testing.T) {
	e, st, _ := newEnrollments(t)
	saveBothResumes(t, st, "https://hub-a.example", "https://hub-a.example")
	if _, err := st.DeleteRegisterResume(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := RenewWorkerIdentity(context.Background(), e); !errors.Is(err, ErrAdmissionKeyMissing) {
		t.Fatalf("renewal = %v, want ErrAdmissionKeyMissing", err)
	}
	if _, ok, _ := e.LoadEnrollResume(context.Background()); !ok {
		t.Error("the enrollment resume record went")
	}
}

// The Hub check before a key renewal, and the enrollment of the new key with
// an invitation code or a registration, refuse a Hub certificate below the
// highest serial that the ended enrollment saw under the same root, as the
// retirement of the old key would.
func TestRenewalAdmissionsRefuseACertificateTheIncumbentWouldRefuse(t *testing.T) {
	ctx := context.Background()
	tooLow := func(t *testing.T, err error) {
		t.Helper()
		if !errors.Is(err, transport.ErrCertSerialTooLow) {
			t.Fatalf("err = %v, want a serial refusal", err)
		}
	}
	code := identity.NewPairingCode()
	ch := newStubCodeHub(t, code)
	incumbent := transport.Ratchet{Root: ch.hub.RootPub(), MaxSerial: 5}
	tooLow(t, ProbeAdmission(ctx, ch.url(), ch.hub.RootPub(), incumbent, &code))
	// Another root starts a new scope: nothing is refused for it here.
	if err := ProbeAdmission(ctx, ch.url(), ch.hub.RootPub(), transport.Ratchet{Root: bytes.Repeat([]byte{1}, 32), MaxSerial: 5}, &code); err != nil {
		t.Fatalf("another scope: %v", err)
	}

	w := newCodeWorker(t, "")
	_, err := w.enroller(t, ch.url(), oneAttempt, func(c *CodeEnrollerConfig) { c.Incumbent = incumbent }).Enroll(ctx, code)
	tooLow(t, err)
	if _, ok, _ := w.enr.Load(ctx); ok {
		t.Fatal("enrolled with a certificate the incumbent refuses")
	}
	if ch.welcomed.Load() != 0 {
		t.Fatal("the Hub admitted the key")
	}

	rh := newStubRegHub(t)
	rw := newCodeWorker(t, "")
	r := rw.registerer(t, rh.url(), expecting(rh.expect()), func(c *RegisterConfig) {
		c.Incumbent = transport.Ratchet{Root: rh.root().RootPub(), MaxSerial: 5}
	})
	rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, _ = r.Run(rctx)
	select {
	case <-rh.conns:
		t.Fatal("the registration signed a handshake with a certificate the incumbent refuses")
	default:
	}
	if _, ok, _ := rw.enr.LoadRegisterResume(ctx); ok {
		t.Fatal("a registration record was saved")
	}
}

// The key renewal replaces only the identity the person confirmed at the
// question: an enrollment that changed in between (another Hub root, another
// key, or a Worker that was enrolled meanwhile) is kept.
func TestRenewConfirmedIdentityKeepsAnIdentityThatChangedSinceTheQuestion(t *testing.T) {
	ctx := context.Background()
	commit := func(t *testing.T, e *Enrollments, root byte) {
		t.Helper()
		pub := bytes.Repeat([]byte{root}, 32)
		if err := e.Commit(ctx, Enrollment{Pin: identity.Pin{Pub: pub}, HubURL: "https://hub.example",
			Ratchet: transport.Ratchet{Root: pub}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name   string
		before func(t *testing.T, e *Enrollments)
		change func(t *testing.T, e *Enrollments)
	}{
		{"another Hub root", func(t *testing.T, e *Enrollments) { commit(t, e, 3) }, func(t *testing.T, e *Enrollments) {
			if _, err := e.Wipe(ctx); err != nil {
				t.Fatal(err)
			}
			commit(t, e, 4)
		}},
		{"another key", func(t *testing.T, e *Enrollments) { commit(t, e, 3) }, func(t *testing.T, e *Enrollments) {
			k, _ := identity.GenerateKey()
			if err := identity.SaveKey(e.KeyPath(), k); err != nil {
				t.Fatal(err)
			}
		}},
		{"enrolled meanwhile", func(*testing.T, *Enrollments) {}, func(t *testing.T, e *Enrollments) { commit(t, e, 4) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _, _ := newEnrollments(t)
			if _, err := e.LoadOrCreateKey(); err != nil {
				t.Fatal(err)
			}
			tc.before(t, e)
			confirmed, err := ConfirmIdentity(ctx, e)
			if err != nil {
				t.Fatal(err)
			}
			tc.change(t, e)
			key, _ := e.LoadKey()
			if _, err := RenewConfirmedIdentity(ctx, e, &confirmed); !errors.Is(err, ErrIdentityChangedSinceConfirmed) {
				t.Fatalf("renewal = %v, want ErrIdentityChangedSinceConfirmed", err)
			}
			if _, ok, _ := e.Load(ctx); !ok {
				t.Fatal("the enrollment was wiped")
			}
			if now, _ := e.LoadKey(); now.Fingerprint() != key.Fingerprint() {
				t.Fatal("the key was replaced")
			}
			if p, _ := e.RetiredStore().List(); len(p) != 0 {
				t.Fatalf("pending = %d", len(p))
			}
		})
	}
	// Unchanged, it renews.
	e, _, _ := newEnrollments(t)
	if _, err := e.LoadOrCreateKey(); err != nil {
		t.Fatal(err)
	}
	commit(t, e, 3)
	confirmed, err := ConfirmIdentity(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RenewConfirmedIdentity(ctx, e, &confirmed); err != nil {
		t.Fatal(err)
	}
}

// A retirement whose Hub admits the old key as another Worker than the one
// the old enrollment recorded removes nothing and stays pending; without a
// recorded Worker id (an admission under way) the retirement goes ahead.
func TestRetirementComparesTheWorkerIDOnlyWhenKnown(t *testing.T) {
	ctx := context.Background()
	h := newRetireHub(t)
	rec, old := retiredFor(t, h, h.url())
	rec.WorkerID = "w-another"
	h.enrol(old.Public())
	rs := NewRetiredStore(t.TempDir())
	if err := rs.Add(rec); err != nil {
		t.Fatal(err)
	}
	if done, err := newRetirer(t, rs, h.url()).RetireNow(ctx, rec.Fingerprint()); done || err == nil ||
		!strings.Contains(err.Error(), "not as Worker") {
		t.Fatalf("RetireNow = %v, %v", done, err)
	}
	if known, tomb := h.state(old.Public()); !known || tomb {
		t.Fatal("the Hub removed a Worker the old enrollment did not record")
	}
	rec.WorkerID = ""
	if err := rs.Add(rec); err != nil {
		t.Fatal(err)
	}
	if done, err := newRetirer(t, rs, h.url()).RetireNow(ctx, rec.Fingerprint()); !done || err != nil {
		t.Fatalf("RetireNow without a recorded id = %v, %v", done, err)
	}
	if _, tomb := h.state(old.Public()); !tomb {
		t.Fatal("the old key was not removed")
	}
}

// A revocation that ends because the Hub does not know the key is reported
// and logged as such, not as a revocation.
func TestRetirementReportsAnUnknownKeyAsUnknown(t *testing.T) {
	h := newRetireHub(t)
	rec, _ := retiredFor(t, h, h.url())
	rec.RatchetSeeded = true
	rs := NewRetiredStore(t.TempDir())
	if err := rs.Add(rec); err != nil {
		t.Fatal(err)
	}
	logs := &logBuf{}
	r := newRetirer(t, rs, h.url(), func(c *RetirerConfig) { c.Logger = slogTo(logs) })
	if result, err := r.RetireNowResult(context.Background(), rec.Fingerprint()); err != nil || result != "not_enrolled" {
		t.Fatalf("RetireNowResult = %q, %v", result, err)
	}
	if l := logs.String(); strings.Contains(l, "revoked the old Worker identity") || !strings.Contains(l, "does not know the old Worker identity") {
		t.Fatalf("log: %s", l)
	}
}
