package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// leaveRig is a Worker enrolled at the stand-in Hub h (pair_security_test.go),
// with the Hub address recorded with the enrollment.
func leaveRig(t *testing.T, enrolledAtHub bool) (*resetRig, *retireHub, *identity.Key) {
	t.Helper()
	h := newRetireHub(t)
	r := newResetRig(t)
	key, err := r.enr.LoadOrCreateKey()
	if err != nil {
		t.Fatal(err)
	}
	if enrolledAtHub {
		h.enrol(key.Public())
	}
	if err := r.enr.Commit(context.Background(), Enrollment{Pin: h.pin(), WorkerID: "w1", Name: "pi", HubURL: h.url()}); err != nil {
		t.Fatal(err)
	}
	return r, h, key
}

func (r *resetRig) resetLeaving() ResetReport {
	r.t.Helper()
	rep, err := ResetWorker(context.Background(), ResetOptions{StateDir: r.dir, Store: r.st, RetireReason: ops.RetireReasonReset})
	if err != nil {
		r.t.Fatal(err)
	}
	return rep
}

func (h *retireHub) reasonsSeen() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.reasons)
}

// Reset keeps the identity as a pending revocation before it deletes the key,
// and one attempt retires it at the reachable Hub, with the reason reset.
func TestWorkerLeaveResetRetiresTheIdentityAtTheReachableHub(t *testing.T) {
	r, h, key := leaveRig(t, true)
	rep := r.resetLeaving()
	if rep.Leaving != string(key.Fingerprint()) || !rep.WasEnrolled {
		t.Fatalf("report = %+v", rep)
	}
	if _, err := os.Stat(filepath.Join(r.dir, WorkerKeyFile)); !os.IsNotExist(err) {
		t.Fatalf("the key survived the reset: %v", err)
	}
	pending, err := NewRetiredStore(r.dir).List()
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending = %+v, %v", pending, err)
	}
	if p := pending[0]; string(p.Key.Public()) != string(key.Public()) || p.HubURL != h.url() || p.WorkerID != "w1" || p.Reason != ops.RetireReasonReset {
		t.Fatalf("pending record = %+v", p)
	}

	done, err := newRetirer(t, NewRetiredStore(r.dir), h.url()).RetireNow(context.Background(), rep.Leaving)
	if !done || err != nil {
		t.Fatalf("RetireNow = %v, %v", done, err)
	}
	if known, tomb := h.state(key.Public()); known || !tomb {
		t.Fatal("the Hub still knows the identity")
	}
	if got := h.reasonsSeen(); !slices.Equal(got, []string{ops.RetireReasonReset}) {
		t.Fatalf("reasons the Hub got = %q", got)
	}
	if p, _ := NewRetiredStore(r.dir).List(); len(p) != 0 {
		t.Fatalf("the completed revocation stays pending: %d", len(p))
	}
}

// With the Hub unreachable the reset still completes and the record stays; the
// Worker service tells the Hub once it is reachable again.
func TestWorkerLeaveUnreachableHubIsToldByTheServiceLater(t *testing.T) {
	r, h, key := leaveRig(t, true)
	h.mu.Lock()
	addr := h.addr
	h.mu.Unlock()
	h.stop()

	rep := r.resetLeaving()
	if rep.Leaving == "" || !rep.KeyDeleted {
		t.Fatalf("report = %+v", rep)
	}
	ret := newRetirer(t, NewRetiredStore(r.dir), h.url(), func(c *RetirerConfig) { c.Dialer = hubDialerWithTimeout(time.Second) })
	if done, err := ret.RetireNow(context.Background(), rep.Leaving); done || err == nil {
		t.Fatalf("RetireNow with the Hub away = %v, %v", done, err)
	}
	if p, _ := NewRetiredStore(r.dir).List(); len(p) != 1 {
		t.Fatalf("the record must stay while the Hub is away: %d", len(p))
	}

	h.start(addr)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { defer close(stopped); newRetirer(t, NewRetiredStore(r.dir), h.url()).Run(ctx) }()
	var once sync.Once
	stop := func() { once.Do(func() { cancel(); <-stopped }) }
	defer stop()
	eventually(t, func() bool { _, tomb := h.state(key.Public()); return tomb })
	eventually(t, func() bool { p, _ := NewRetiredStore(r.dir).List(); return len(p) == 0 })
	stop()
	if got := h.reasonsSeen(); !slices.Equal(got, []string{ops.RetireReasonReset}) {
		t.Fatalf("reasons the Hub got = %q", got)
	}
}

// A Hub that no longer knows the key (removed there already) completes the
// request: there is nothing left to retire.
func TestWorkerLeaveHubThatNoLongerKnowsTheKeyCompletesIt(t *testing.T) {
	r, h, _ := leaveRig(t, false)
	rep := r.resetLeaving()
	done, err := newRetirer(t, NewRetiredStore(r.dir), h.url()).RetireNow(context.Background(), rep.Leaving)
	if !done || err != nil {
		t.Fatalf("RetireNow = %v, %v", done, err)
	}
	if p, _ := NewRetiredStore(r.dir).List(); len(p) != 0 {
		t.Fatalf("the record stays: %d", len(p))
	}
	if got := h.reasonsSeen(); len(got) != 0 {
		t.Fatalf("the Hub got a retirement call: %q", got)
	}
}

// Without a reason, and for an enrollment that recorded no Hub address, the
// reset keeps no record (the replacement keeps it itself, later).
func TestWorkerLeaveResetKeepsNoRecordWithoutReasonOrHubAddress(t *testing.T) {
	r, _, _ := leaveRig(t, true)
	if rep, err := r.reset(); err != nil || rep.Leaving != "" {
		t.Fatalf("reset without a reason = %+v, %v", rep, err)
	}
	r = newResetRig(t)
	r.pair() // no Hub address recorded
	if rep := r.resetLeaving(); rep.Leaving != "" || !rep.WasEnrolled {
		t.Fatalf("report = %+v", rep)
	}
	if p, _ := NewRetiredStore(r.dir).List(); len(p) != 0 {
		t.Fatalf("records = %d", len(p))
	}
}

type failingResetStore struct{ ResetStore }

func (failingResetStore) ResetPairing(context.Context) (store.PairingReset, error) {
	return store.PairingReset{}, errors.New("disk full")
}

// A reset whose pairing deletion does not commit leaves nothing actionable:
// the record is staged until then and goes again on the failure.
func TestWorkerLeaveResetThatDoesNotCommitRevokesNothing(t *testing.T) {
	r, _, _ := leaveRig(t, true)
	if _, err := ResetWorker(context.Background(), ResetOptions{StateDir: r.dir, Store: failingResetStore{r.st}, RetireReason: ops.RetireReasonReset}); err == nil {
		t.Fatal("the reset succeeded")
	}
	rs := NewRetiredStore(r.dir)
	if p, _ := rs.List(); len(p) != 0 {
		t.Fatalf("pending = %d", len(p))
	}
	if s, _ := rs.staged(); len(s) != 0 {
		t.Fatalf("staged = %q", s)
	}
}

// A process exit between staging and the commit, or after the commit before
// the activation: on restart the staged record is reconciled against the
// active enrollment.
func TestWorkerLeaveInterruptedResetIsReconciledAgainstTheEnrollment(t *testing.T) {
	ctx := context.Background()
	r, _, key := leaveRig(t, true)
	rs := NewRetiredStore(r.dir)
	stage := func() {
		t.Helper()
		rec, ok, err := LeavingIdentity(ctx, r.st, r.dir, ops.RetireReasonReset)
		if err != nil || !ok {
			t.Fatalf("LeavingIdentity = %v, %v", ok, err)
		}
		if err := rs.Stage(rec); err != nil {
			t.Fatal(err)
		}
		if p, _ := rs.List(); len(p) != 0 {
			t.Fatalf("a staged record is actionable: %d", len(p))
		}
	}
	// Exit before the commit: still enrolled, so the record goes.
	stage()
	if err := ReconcileStagedRevocations(ctx, r.st, r.dir); err != nil {
		t.Fatal(err)
	}
	if p, _ := rs.List(); len(p) != 0 {
		t.Fatalf("the still enrolled identity became pending: %d", len(p))
	}
	if s, _ := rs.staged(); len(s) != 0 {
		t.Fatalf("staged = %q", s)
	}
	if _, err := os.Stat(filepath.Join(rs.dir, string(key.Fingerprint())+".key")); !os.IsNotExist(err) {
		t.Fatalf("the staged key copy stays: %v", err)
	}
	// Exit after the commit: no longer enrolled, so it becomes pending.
	stage()
	if _, err := r.st.ResetPairing(ctx); err != nil {
		t.Fatal(err)
	}
	if err := ReconcileStagedRevocations(ctx, r.st, r.dir); err != nil {
		t.Fatal(err)
	}
	if p, _ := rs.List(); len(p) != 1 || p[0].Fingerprint() != string(key.Fingerprint()) || p[0].Reason != ops.RetireReasonReset {
		t.Fatalf("pending = %+v", p)
	}
	// The key that the committed reset did not delete yet goes, so that no
	// enrollment can use it again.
	if _, err := os.Stat(filepath.Join(r.dir, WorkerKeyFile)); !os.IsNotExist(err) {
		t.Fatalf("the key of the committed reset stays: %v", err)
	}
}

// A pairing that started before the reset cannot commit afterwards: the reset
// advances the enrollment generation.
func TestWorkerLeaveResetEndsAPairingThatStartedBefore(t *testing.T) {
	r := newResetRig(t)
	gen, _ := r.enr.Watch()
	r.resetLeaving()
	hub, _ := identity.GenerateKey()
	err := r.enr.CommitIf(context.Background(), gen, Enrollment{Pin: identity.Pin{Pub: hub.Public()}, WorkerID: "w1", HubURL: "https://hub.example"})
	if !errors.Is(err, ErrEnrollmentChanged) {
		t.Fatalf("CommitIf after the reset = %v", err)
	}
}

// An enrollment whose welcome was lost (only its resume record is stored) is
// still told about: the Hub may already hold the Worker.
func TestWorkerLeaveResetCoversAnEnrollmentWhoseWelcomeWasLost(t *testing.T) {
	r := newResetRig(t)
	key, err := r.enr.LoadOrCreateKey()
	if err != nil {
		t.Fatal(err)
	}
	hub, _ := identity.GenerateKey()
	res := store.EnrollResume{HubURL: "https://hub.example:8443", PairingID: "7K3Q", RootPub: hub.Public(), Serial: 3, CertSHA256: make([]byte, 32)}
	if err := r.st.SaveEnrollResume(context.Background(), res); err != nil {
		t.Fatal(err)
	}
	rep := r.resetLeaving()
	if rep.Leaving != string(key.Fingerprint()) {
		t.Fatalf("report = %+v", rep)
	}
	p, _ := NewRetiredStore(r.dir).List()
	if len(p) != 1 || p[0].HubURL != res.HubURL || string(p[0].Pin.Pub) != string(hub.Public()) || p[0].MaxSerial != 3 {
		t.Fatalf("pending = %+v", p)
	}
}
