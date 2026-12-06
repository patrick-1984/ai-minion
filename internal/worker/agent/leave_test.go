package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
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
	if !slices.Equal(rep.Leaving, []string{string(key.Fingerprint())}) || !rep.WasEnrolled {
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

	done, err := newRetirer(t, NewRetiredStore(r.dir), h.url()).RetireNow(context.Background(), rep.Leaving[0])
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
	if len(rep.Leaving) == 0 || !rep.KeyDeleted {
		t.Fatalf("report = %+v", rep)
	}
	ret := newRetirer(t, NewRetiredStore(r.dir), h.url(), func(c *RetirerConfig) { c.Dialer = hubDialerWithTimeout(time.Second) })
	if done, err := ret.RetireNow(context.Background(), rep.Leaving[0]); done || err == nil {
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
	done, err := newRetirer(t, NewRetiredStore(r.dir), h.url()).RetireNow(context.Background(), rep.Leaving[0])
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
	if rep, err := r.reset(); err != nil || len(rep.Leaving) != 0 {
		t.Fatalf("reset without a reason = %+v, %v", rep, err)
	}
	r = newResetRig(t)
	r.pair() // no Hub address recorded
	if rep := r.resetLeaving(); len(rep.Leaving) != 0 || !rep.WasEnrolled {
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
	if !slices.Equal(rep.Leaving, []string{string(key.Fingerprint())}) {
		t.Fatalf("report = %+v", rep)
	}
	p, _ := NewRetiredStore(r.dir).List()
	if len(p) != 1 || p[0].HubURL != res.HubURL || string(p[0].Pin.Pub) != string(hub.Public()) || p[0].MaxSerial != 3 || !p[0].EnrollPending {
		t.Fatalf("pending = %+v", p)
	}
}

// committedReset leaves r as an interrupted reset that committed: the
// identity staged, the pairing deleted, the Worker key still on disk.
func committedReset(t *testing.T, r *resetRig) string {
	t.Helper()
	ctx := context.Background()
	rec, ok, err := LeavingIdentity(ctx, r.st, r.dir, ops.RetireReasonReset)
	if err != nil || !ok {
		t.Fatalf("LeavingIdentity = %v, %v", ok, err)
	}
	if err := NewRetiredStore(r.dir).Stage(rec); err != nil {
		t.Fatal(err)
	}
	if _, err := r.st.ResetPairing(ctx); err != nil {
		t.Fatal(err)
	}
	return rec.Fingerprint()
}

// The staged record of a committed reset stays until the Worker key is gone:
// a key that cannot be deleted leaves it staged (not pending), and a later
// run finishes the job.
func TestWorkerLeaveStagedRecordStaysUntilTheKeyIsGone(t *testing.T) {
	if os.Geteuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("the directory mode does not stop the deletion here")
	}
	ctx := context.Background()
	r, _, _ := leaveRig(t, true)
	fp := committedReset(t, r)
	rs := NewRetiredStore(r.dir)
	// The lock file exists already; only the key cannot be deleted.
	release, err := lockEnrollment(ctx, filepath.Join(r.dir, enrollLockName))
	if err != nil {
		t.Fatal(err)
	}
	release()
	if err := os.Chmod(r.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(r.dir, 0o700) })
	if err := ReconcileStagedRevocations(ctx, r.st, r.dir); err == nil {
		t.Fatal("the key could not be deleted, but the settlement reports success")
	}
	if s, _ := rs.staged(); !slices.Equal(s, []string{fp}) {
		t.Fatalf("staged after the failed deletion = %q", s)
	}
	if p, _ := rs.List(); len(p) != 0 {
		t.Fatalf("pending while the key is still on disk = %d", len(p))
	}
	if err := os.Chmod(r.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := ReconcileStagedRevocations(ctx, r.st, r.dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.dir, WorkerKeyFile)); !os.IsNotExist(err) {
		t.Fatalf("the key stays: %v", err)
	}
	if p, _ := rs.List(); len(p) != 1 || p[0].Fingerprint() != fp {
		t.Fatalf("pending = %+v", p)
	}
	if s, _ := rs.staged(); len(s) != 0 {
		t.Fatalf("staged = %q", s)
	}
}

// Reset holds the enrollment lock (the one every enrollment takes before it
// loads or creates the key) until the key is deleted.
func TestWorkerLeaveResetHoldsTheEnrollmentLockUntilTheKeyIsGone(t *testing.T) {
	r, _, _ := leaveRig(t, true)
	release, err := lockEnrollment(context.Background(), filepath.Join(r.dir, enrollLockName))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := ResetWorker(context.Background(), ResetOptions{StateDir: r.dir, Store: r.st, RetireReason: ops.RetireReasonReset})
		done <- err
	}()
	select {
	case err := <-done:
		release()
		t.Fatalf("the reset ran while an enrollment held the lock: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if _, err := os.Stat(filepath.Join(r.dir, WorkerKeyFile)); err != nil {
		t.Fatalf("the key went while an enrollment held the lock: %v", err)
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r.dir, WorkerKeyFile)); !os.IsNotExist(err) {
		t.Fatalf("the key stays: %v", err)
	}
}

// An enrollment with an invitation code settles a committed reset before it
// loads the key: the old key is never enrolled again, and its revocation
// becomes pending.
func TestWorkerLeaveCodeEnrollmentSettlesACommittedResetFirst(t *testing.T) {
	r, _, old := leaveRig(t, true)
	fp := committedReset(t, r)
	c, err := NewCodeEnroller(CodeEnrollerConfig{Enrollment: r.enr, HubURL: "https://other-hub.example"})
	if err != nil {
		t.Fatal(err)
	}
	run, _, enrolled, err := c.begin(context.Background(), identity.NewPairingCode())
	if err != nil || enrolled {
		t.Fatalf("begin = %v, %v", enrolled, err)
	}
	if string(run.key.Public()) == string(old.Public()) {
		t.Fatal("the enrollment uses the key of the committed reset")
	}
	if p, _ := NewRetiredStore(r.dir).List(); len(p) != 1 || p[0].Fingerprint() != fp {
		t.Fatalf("pending = %+v", p)
	}
}

// A pairing settles a committed reset before it loads the key.
func TestWorkerLeavePairingSettlesACommittedResetFirst(t *testing.T) {
	r, h, old := leaveRig(t, true)
	fp := committedReset(t, r)
	p, err := NewPairer(PairerConfig{Enrollment: r.enr, HubURL: h.url(), Dialer: NewPairDialer()})
	if err != nil {
		t.Fatal(err)
	}
	_, _, key, err := p.begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if string(key.Public()) == string(old.Public()) {
		t.Fatal("the pairing uses the key of the committed reset")
	}
	if l, _ := NewRetiredStore(r.dir).List(); len(l) != 1 || l[0].Fingerprint() != fp {
		t.Fatalf("pending = %+v", l)
	}
}

// A revocation kept from the resume record of an enrollment that had not
// committed is not completed by not_enrolled while that enrollment may still
// be admitted at the Hub; afterwards it is.
func TestWorkerLeaveResumeOnlyRetirementWaitsForTheEarlierAdmission(t *testing.T) {
	ctx := context.Background()
	h := newRetireHub(t)
	key, _ := identity.GenerateKey()
	rs := NewRetiredStore(t.TempDir())
	rec := RetiredIdentity{Key: key, HubURL: h.url(), Pin: h.pin(), RatchetSeeded: true, RetiredAt: time.Now(),
		Reason: ops.RetireReasonReset, EnrollPending: true}
	if err := rs.Add(rec); err != nil {
		t.Fatal(err)
	}
	fp := rec.Fingerprint()
	if done, err := newRetirer(t, rs, h.url()).RetireNow(ctx, fp); done || err == nil {
		t.Fatalf("RetireNow while the enrollment may still be admitted = %v, %v", done, err)
	}
	if p, _ := rs.List(); len(p) != 1 || !p[0].EnrollPending {
		t.Fatalf("pending = %+v", p)
	}
	rec.RetiredAt = time.Now().Add(-enrollPendingSettle - time.Minute)
	if err := rs.Add(rec); err != nil {
		t.Fatal(err)
	}
	if done, err := newRetirer(t, rs, h.url()).RetireNow(ctx, fp); !done || err != nil {
		t.Fatalf("RetireNow once the admission cannot come any more = %v, %v", done, err)
	}
}

// A retried reset reports the revocation that an interrupted one left
// staged, so that the command tries it at once.
func TestWorkerLeaveRetriedResetReportsWhatTheInterruptedOneStaged(t *testing.T) {
	r, _, _ := leaveRig(t, true)
	fp := committedReset(t, r)
	rep := r.resetLeaving()
	if !slices.Equal(rep.Leaving, []string{fp}) {
		t.Fatalf("report = %+v", rep)
	}
}

// An enrollment Hub address that cannot be read stops the reset before
// anything is deleted.
func TestWorkerLeaveResetStopsWhenTheHubAddressCannotBeRead(t *testing.T) {
	if os.Geteuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("the file mode does not stop the read here")
	}
	r, _, _ := leaveRig(t, true)
	p := filepath.Join(r.dir, enrollmentHubFile)
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := ResetWorker(context.Background(), ResetOptions{StateDir: r.dir, Store: r.st, RetireReason: ops.RetireReasonReset}); err == nil {
		t.Fatal("the reset went on without the Hub address")
	}
	if _, err := os.Stat(filepath.Join(r.dir, WorkerKeyFile)); err != nil {
		t.Fatalf("the key went: %v", err)
	}
	if _, ok, err := r.enr.Load(context.Background()); err != nil || !ok {
		t.Fatalf("the enrollment went: %v, %v", ok, err)
	}
}
