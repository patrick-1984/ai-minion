package agent

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// RC1 release-gate reproducers (Worker side). Each test pins one guarded write
// site: the expiry check and the state reload must happen inside the lock that
// guards the write, immediately before it.

// holdStateLock takes the cross-process enrollment state lock of dir the way a
// second process would, and returns its release.
func holdStateLock(t *testing.T, dir string) func() {
	t.Helper()
	unlock, err := lockFile(context.Background(), filepath.Join(dir, enrollmentLockFile))
	if err != nil {
		t.Fatal(err)
	}
	return unlock
}

// --- Finding 2: identity replacement reads, saves and wipes under one lock --

func TestIdentityReplacementHoldsTheStateLockSoAConcurrentRatchetCommitIsNotLost(t *testing.T) {
	e, _, _ := newEnrollments(t)
	if _, err := e.LoadOrCreateKey(); err != nil {
		t.Fatal(err)
	}
	root := bytes.Repeat([]byte{3}, 32)
	enr := Enrollment{Pin: identity.Pin{Pub: root}, WorkerID: "w", HubURL: "https://old-hub.example",
		Ratchet: transport.Ratchet{Root: root, MaxSerial: 10, CertSHA256: bytes.Repeat([]byte{1}, 32)}}
	if err := e.Commit(context.Background(), enr); err != nil {
		t.Fatal(err)
	}
	gen, _, _, _, err := e.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// The running connector commits serial 20 right after the replacement read
	// serial 10.
	var commitErr error
	committed := make(chan struct{})
	renewAfterLoad = func() {
		go func() {
			defer close(committed)
			commitErr = e.CommitRatchetIf(context.Background(), gen, identity.Pin{Pub: root},
				transport.Ratchet{Root: root, MaxSerial: 20, CertSHA256: bytes.Repeat([]byte{2}, 32)})
		}()
		select {
		case <-committed:
		case <-time.After(300 * time.Millisecond): // blocked by the lock: the fixed behaviour
		}
	}
	t.Cleanup(func() { renewAfterLoad = nil })
	if _, err := RenewWorkerIdentity(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	<-committed
	pending := loadRetired(t, e.RetiredStore())
	floor := uint64(10)
	if commitErr == nil {
		floor = 20 // the connector's commit landed: the retired record must carry it
	}
	if pending.MaxSerial < floor {
		t.Fatalf("the retired record carries max_serial %d, but %d was committed (commit err %v): the higher floor was lost",
			pending.MaxSerial, floor, commitErr)
	}
}

// --- Finding 3: two retirers of one identity never regress the ratchet -----

func TestTwoRetirersOfOneIdentityNeverLowerTheRatchet(t *testing.T) {
	dir := t.TempDir()
	old, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	root := bytes.Repeat([]byte{5}, 32)
	rec := RetiredIdentity{Key: old, HubURL: "https://hub.example", Pin: identity.Pin{Pub: root}, WorkerID: "w-old",
		RetiredAt: time.Now(), MaxSerial: 10, CertSHA256: bytes.Repeat([]byte{1}, 32), RatchetSeeded: true}
	if err := NewRetiredStore(dir).Add(rec); err != nil {
		t.Fatal(err)
	}
	attempt := func(p ConnectParams, serial uint64) *Attempt {
		return &Attempt{Pin: p.Pin, Version: proto.Current, RatchetChanged: true,
			Ratchet: transport.Ratchet{Root: p.Pin.Pub, MaxSerial: serial, CertSHA256: bytes.Repeat([]byte{byte(serial)}, 32)},
			Reply:   Reply{Type: "not_a_disposition"}}
	}
	aDone := make(chan struct{})
	bDialing := make(chan struct{})
	// B (the service) validated against the stale floor 10 and saw serial 15.
	b := newRetirer(t, NewRetiredStore(dir), rec.HubURL, func(c *RetirerConfig) {
		c.Dialer = stubDialer{fn: func(p ConnectParams) (*Attempt, error) {
			close(bDialing)
			select {
			case <-aDone:
			case <-time.After(300 * time.Millisecond): // A waits for B's lock: the fixed behaviour
			}
			return attempt(p, 15), nil
		}}
	})
	// A (the CLI) saw serial 20.
	a := newRetirer(t, NewRetiredStore(dir), rec.HubURL, func(c *RetirerConfig) {
		c.Dialer = stubDialer{fn: func(p ConnectParams) (*Attempt, error) { return attempt(p, 20), nil }}
	})
	bRan := make(chan struct{})
	go func() { defer close(bRan); _, _ = b.RunOnce(context.Background()) }()
	<-bDialing
	if _, err := a.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(aDone)
	<-bRan
	got := loadRetired(t, NewRetiredStore(dir))
	if got.MaxSerial != 20 {
		t.Fatalf("max_serial = %d after retirers saw 20 and 15, want 20", got.MaxSerial)
	}
}

func TestRetiredAdvanceIsMonotonic(t *testing.T) {
	dir := t.TempDir()
	old, _ := identity.GenerateKey()
	root := bytes.Repeat([]byte{5}, 32)
	rec := RetiredIdentity{Key: old, HubURL: "https://hub.example", Pin: identity.Pin{Pub: root}, RetiredAt: time.Now(),
		MaxSerial: 20, CertSHA256: bytes.Repeat([]byte{2}, 32), RatchetSeeded: true}
	rs := NewRetiredStore(dir)
	if err := rs.Add(rec); err != nil {
		t.Fatal(err)
	}
	stale := rec
	stale.MaxSerial = 10
	if err := rs.Advance(stale, rec.Pin, transport.Ratchet{Root: root, MaxSerial: 15, CertSHA256: bytes.Repeat([]byte{9}, 32)}, nil); err != nil {
		t.Fatal(err)
	}
	if got := loadRetired(t, rs); got.MaxSerial != 20 || !bytes.Equal(got.CertSHA256, rec.CertSHA256) {
		t.Fatalf("Advance lowered the ratchet: %+v", got)
	}
	// Adding the same identity again (a repeated --new-code after a crash) keeps
	// the higher floor too.
	if err := rs.Add(stale); err != nil {
		t.Fatal(err)
	}
	if got := loadRetired(t, rs); got.MaxSerial != 20 {
		t.Fatalf("Add lowered the ratchet: %+v", got)
	}
}

// --- Finding 4: the invitation commit rechecks both clocks inside the guard -

type steppedInviteDialer func(context.Context, InviteParams) (*InviteOutcome, error)

func (f steppedInviteDialer) Enroll(ctx context.Context, p InviteParams) (*InviteOutcome, error) {
	return f(ctx, p)
}

func TestInviteCommitRechecksTheDeadlineAfterWaitingForTheLock(t *testing.T) {
	enrs, _, _ := newEnrollments(t)
	wm := newFakeWM()
	exp := wm.expiryAfter(time.Hour)
	release := holdStateLock(t, enrs.stateDir)
	d := steppedInviteDialer(func(context.Context, InviteParams) (*InviteOutcome, error) {
		// The welcome is live when it is returned; the deadline passes while the
		// commit waits for the lock another process holds.
		go func() {
			time.Sleep(100 * time.Millisecond)
			wm.set(time.UnixMilli(exp.WallMs).UTC(), wm.Mono())
			release()
		}()
		e := exp
		return &InviteOutcome{Pin: identity.Pin{Pub: make([]byte, 32)}, Welcome: HubWelcome{WorkerID: "w-1", Name: "pi"}, Expiry: &e}, nil
	})
	e, err := NewInviteEnroller(InviteEnrollerConfig{State: enrs, Dialer: d, HubURL: "https://hub.example", Name: "pi", WallMono: wm, Attempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	invite, err := identity.NewInviteKey(mustFingerprint(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Enroll(context.Background(), invite); !errors.Is(err, errEnrollExpired) {
		t.Fatalf("err = %v, want errEnrollExpired", err)
	}
	if _, ok, _ := enrs.Load(context.Background()); ok {
		t.Fatal("an enrollment was committed after not_after")
	}
}

// --- Finding 5: a welcome after the deadline commits nothing ----------------

func TestConnectWelcomeAfterTheDeadlineCommitsNothing(t *testing.T) {
	for _, lockWait := range []bool{false, true} {
		name := "welcome arrived after not_after"
		if lockWait {
			name = "deadline passes while the commit waits for the lock"
		}
		t.Run(name, func(t *testing.T) {
			wm := newFakeWM()
			exp := wm.expiryAfter(time.Hour)
			past := func() { wm.set(time.UnixMilli(exp.WallMs).UTC(), wm.Mono()) }
			f := newConnFixture(t, func(cfg *ConnectorConfig) { cfg.WallMono = wm })
			f.dial.script(func(p ConnectParams) (*Attempt, error) {
				if lockWait {
					release := holdStateLock(t, f.dir)
					go func() {
						time.Sleep(100 * time.Millisecond)
						past()
						release()
					}()
				} else {
					past()
				}
				e := exp
				w := okWelcome()
				w.Policy.PreviewOnly = true
				return &Attempt{
					Pin: p.Pin, OpPub: p.Pin.Pub, TranscriptHash: randomHash(), Version: proto.Current, Expiry: &e,
					Ratchet:        transport.Ratchet{Root: p.Pin.Pub, MaxSerial: 20, CertSHA256: bytes.Repeat([]byte{4}, 32)},
					RatchetChanged: true,
					Reply:          Reply{Type: proto.TypeWelcome, Welcome: w}, Session: newFakeSession(),
				}, nil
			})
			f.run()
			eventually(t, func() bool {
				st := f.conn.Status()
				return f.dial.count() >= 1 && (st.LastError != "" || st.State == ConnConnected || f.storedEnrollment().Ratchet.MaxSerial != 0)
			})
			got := f.storedEnrollment()
			if got.Ratchet.MaxSerial != 0 || got.WorkerID != "" || got.Owner != "" {
				t.Fatalf("an expired welcome was committed: %+v", got)
			}
			if f.policy.HubPreviewOnly() || f.policy.WorkerID() != "" {
				t.Fatal("an expired welcome changed the policy")
			}
			if f.conn.Status().State == ConnConnected {
				t.Fatal("an expired welcome was served")
			}
		})
	}
}

func TestHubDialerRefusesAControlFrameReadAfterTheDeadline(t *testing.T) {
	h := newStubHub(t)
	k, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	h.enrol(k.Public())
	wm := realClockWM()
	d := hubDialer{dialTimeout: 5 * time.Second, handshakeTimeout: 10 * time.Second,
		afterReply: func() { wm.set(time.UnixMilli(h.hub.Cert.NotAfterMs), wm.Mono()) }}
	att, err := d.Connect(context.Background(), ConnectParams{HubURL: h.url(), Key: k, Name: "pi",
		Pin: identity.Pin{Pub: h.key.Public()}, Clock: wm})
	if att != nil && att.Session != nil {
		_ = att.Session.Close()
	}
	if !errors.Is(err, ErrHubCertExpired) || att != nil {
		t.Fatalf("attempt %v err %v, want ErrHubCertExpired", att, err)
	}
}
