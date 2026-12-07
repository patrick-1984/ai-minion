package agent

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

func pendingTestKey(t *testing.T) *identity.Key {
	t.Helper()
	k, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func fillHash(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

// A registration at Hub B started with no resume record; meanwhile an
// invitation code exchange of another run authenticated Hub A and wrote its
// resume record. B's direct welcome must not be committed over it (the commit
// would delete A's record).
func TestCommitIfLiveRefusesAResumeRecordOfAnotherHubWrittenMeanwhile(t *testing.T) {
	ctx := context.Background()
	e, st, _ := newEnrollments(t)
	gen, _, _, _, err := e.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hubA, hubB := pendingTestKey(t), pendingTestKey(t)
	rec := store.EnrollResume{HubURL: "https://a.example", PairingID: identity.NewPairingCode().PairingID(), RootPub: hubA.Public(),
		Serial: 2, CertSHA256: fillHash(1)}
	if err := e.SaveEnrollResumeIfLive(ctx, gen, rec, nil); err != nil {
		t.Fatal(err)
	}
	enr := Enrollment{Pin: identity.Pin{Pub: hubB.Public()}, WorkerID: "w1", HubURL: "https://b.example",
		Ratchet: transport.Ratchet{Root: hubB.Public(), MaxSerial: 1, CertSHA256: fillHash(2)}}
	if err := e.CommitIfLive(ctx, gen, enr, nil, nil); !errors.Is(err, ErrPendingHubChanged) {
		t.Fatalf("commit = %v, want ErrPendingHubChanged", err)
	}
	if _, ok, _ := e.Load(ctx); ok {
		t.Fatal("the welcome of Hub B was committed")
	}
	if got, err := st.LoadEnrollResume(ctx); err != nil || !bytes.Equal(got.RootPub, hubA.Public()) {
		t.Fatalf("the resume record of Hub A is gone: %v", err)
	}
}

// A delayed welcome under the same root must not roll the certificate memory
// back below what another attempt stored meanwhile, and a different
// certificate at the same serial refuses the commit.
func TestCommitIfLiveNeverLowersTheCertificateMemory(t *testing.T) {
	ctx := context.Background()
	hub := pendingTestKey(t)
	save := func(t *testing.T, e *Enrollments, gen uint64, serial uint64, hash []byte) {
		t.Helper()
		rec := store.EnrollResume{HubURL: "https://a.example", PairingID: identity.NewPairingCode().PairingID(), RootPub: hub.Public(),
			Serial: serial, CertSHA256: hash}
		if err := e.SaveEnrollResumeIfLive(ctx, gen, rec, nil); err != nil {
			t.Fatal(err)
		}
	}
	older := Enrollment{Pin: identity.Pin{Pub: hub.Public()}, WorkerID: "w1", HubURL: "https://a.example",
		Ratchet: transport.Ratchet{Root: hub.Public(), MaxSerial: 4, CertSHA256: fillHash(4)}}

	t.Run("higher serial stored meanwhile", func(t *testing.T) {
		e, _, _ := newEnrollments(t)
		gen, _, _, _, _ := e.Snapshot(ctx)
		save(t, e, gen, 5, fillHash(5))
		if err := e.CommitIfLive(ctx, gen, older, nil, hub.Public()); err != nil {
			t.Fatal(err)
		}
		got, ok, err := e.Load(ctx)
		if err != nil || !ok || got.Ratchet.MaxSerial != 5 || !bytes.Equal(got.Ratchet.CertSHA256, fillHash(5)) {
			t.Fatalf("committed ratchet = %d %x (%v), want serial 5", got.Ratchet.MaxSerial, got.Ratchet.CertSHA256, err)
		}
	})
	t.Run("same serial, other certificate", func(t *testing.T) {
		e, _, _ := newEnrollments(t)
		gen, _, _, _, _ := e.Snapshot(ctx)
		save(t, e, gen, 4, fillHash(9))
		if err := e.CommitIfLive(ctx, gen, older, nil, hub.Public()); !errors.Is(err, ErrPendingHubChanged) {
			t.Fatalf("commit = %v, want ErrPendingHubChanged", err)
		}
		if _, ok, _ := e.Load(ctx); ok {
			t.Fatal("a conflicting certificate was committed")
		}
	})
	t.Run("own record, same certificate", func(t *testing.T) {
		e, _, _ := newEnrollments(t)
		gen, _, _, _, _ := e.Snapshot(ctx)
		save(t, e, gen, 4, fillHash(4))
		if err := e.CommitIfLive(ctx, gen, older, nil, hub.Public()); err != nil {
			t.Fatal(err)
		}
	})
}
