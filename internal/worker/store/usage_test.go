package store

import (
	"context"
	"errors"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func storeApprovedUsageWelcome(t *testing.T, s *Store, e Enrollment) {
	t.Helper()
	if err := s.UpdateWelcome(t.Context(), WelcomeInfo{WorkerID: e.WorkerID, Owner: e.Owner, OwnerID: e.OwnerID, UsagePolicy: ops.UsageVersion}); err != nil {
		t.Fatal(err)
	}
}

func TestUsageBaselineRequiresApprovedSupportedWelcome(t *testing.T) {
	ctx := t.Context()
	s := openStore(t, t.TempDir())
	e := Enrollment{HubPub: pubKey(1), WorkerID: "worker", Owner: "name", OwnerID: "owner-1"}
	if err := s.SaveEnrollment(ctx, e); err != nil {
		t.Fatal(err)
	}
	check := func(want string, accepted bool) string {
		t.Helper()
		enabled, err := s.UsageEnabled(ctx, e.WorkerID)
		if err != nil || enabled != (want != "") {
			t.Fatalf("enabled = %t, %v; want source %q", enabled, err, want)
		}
		source, err := s.UsageSource(ctx, e.WorkerID)
		if err != nil || source != want {
			t.Fatalf("source = %q, %v; want %q", source, err, want)
		}
		if explicit, err := s.UsageRegistration(ctx, e.WorkerID); err != nil || explicit != accepted {
			t.Fatalf("explicit acceptance = %t, %v; want %t", explicit, err, accepted)
		}
		grant, err := s.UsageGrantID(ctx, e.WorkerID)
		if err != nil || (grant != "") != enabled {
			t.Fatalf("grant present = %t, %v; want %t", grant != "", err, enabled)
		}
		return grant
	}
	check("", false)
	w := WelcomeInfo{WorkerID: e.WorkerID, Owner: e.Owner, OwnerID: e.OwnerID, UsagePolicy: ops.UsageVersion, Pending: true}
	if err := s.UpdateWelcome(ctx, w); err != nil {
		t.Fatal(err)
	}
	check("", false)
	storeApprovedUsageWelcome(t, s, e)
	first := check("default_on", false)
	if err := s.AcceptUsageRegistration(ctx, e.HubPub, e.WorkerID, e.Owner); err != nil {
		t.Fatal(err)
	}
	check("accepted", true)
	for _, policy := range []int{0, ops.UsageVersion + 1} {
		w.Pending, w.UsagePolicy = false, policy
		if err := s.UpdateWelcome(ctx, w); err != nil {
			t.Fatal(err)
		}
		check("", true)
	}
	w.OwnerID, w.UsagePolicy = "owner-2", ops.UsageVersion
	if err := s.UpdateWelcome(ctx, w); err != nil {
		t.Fatal(err)
	}
	if grant := check("default_on", false); grant == first {
		t.Fatal("an owner-id change reused the old owner's usage grant")
	}
	if err := s.UpdatePin(ctx, pubKey(2), 1); err != nil {
		t.Fatal(err)
	}
	check("", false)
}

func TestUsageGrantBoundToEnrollment(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	grant := func(e Enrollment) {
		t.Helper()
		if err := s.AcceptUsageRegistration(ctx, e.HubPub, e.WorkerID, e.Owner); err != nil {
			t.Fatal(err)
		}
	}
	check := func(id string, want bool) {
		t.Helper()
		ok, err := s.UsageRegistration(ctx, id)
		if err != nil || ok != want {
			t.Fatalf("usage registration = %t, %v; want %t", ok, err, want)
		}
	}
	e := Enrollment{HubPub: pubKey(1), WorkerID: "worker-1", Owner: "alice"}
	if err := s.SaveEnrollment(ctx, e); err != nil {
		t.Fatal(err)
	}
	check(e.WorkerID, false)
	grant(e)
	check(e.WorkerID, true)
	if err := s.SaveEnrollment(ctx, e); err != nil {
		t.Fatal(err)
	}
	check(e.WorkerID, true)
	old := e
	e.Owner = "bob"
	if err := s.SaveEnrollment(ctx, e); err != nil {
		t.Fatal(err)
	}
	check(e.WorkerID, false)
	if err := s.AcceptUsageRegistration(ctx, old.HubPub, old.WorkerID, old.Owner); !errors.Is(err, ErrNotEnrolled) {
		t.Fatalf("old approval: %v", err)
	}
	grant(e)
	e.HubPub = pubKey(2)
	if err := s.SaveEnrollment(ctx, e); err != nil {
		t.Fatal(err)
	}
	check(e.WorkerID, false)
}
