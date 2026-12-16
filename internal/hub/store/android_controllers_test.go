package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// The controller binding of a provisioning QR code is single use, bound to
// the owner of the code, expires, and binds one key to one Worker.
func TestControllerBindingIsSingleUse(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	cvUser(t, s, "usr-a", "user", true)
	cvUser(t, s, "usr-b", "user", true)
	w1 := "0190a0a0-0000-7000-8000-0000000000c1"
	w2 := "0190a0a0-0000-7000-8000-0000000000c2"
	w3 := "0190a0a0-0000-7000-8000-0000000000c3"
	cvWorker(t, s, 1, w1, "usr-a", true)
	cvWorker(t, s, 2, w2, "usr-a", true)
	cvWorker(t, s, 3, w3, "usr-b", true)
	now := time.Now()
	if err := s.CreateControllerBinding(ctx, ControllerBindingRow{ID: "b1", SecretHash: "h1", OwnerID: "usr-a", CreatedBy: "usr-a",
		ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	ctl := func(w string) AndroidControllerRow {
		return AndroidControllerRow{WorkerID: w, KeySPKI: []byte("spki-" + w), KeyID: "kid-" + w, VersionCode: 1, HubRoot: make([]byte, 32)}
	}
	// Another owner's Worker cannot claim it.
	if _, _, err := s.ClaimControllerBinding(ctx, "h1", "usr-b", now, ctl(w3), ControllerPreset{}, nil); !errors.Is(err, ErrControllerBindingInvalid) {
		t.Fatalf("other owner: %v", err)
	}
	// An unknown secret.
	if _, _, err := s.ClaimControllerBinding(ctx, "nope", "usr-a", now, ctl(w1), ControllerPreset{}, nil); !errors.Is(err, ErrControllerBindingInvalid) {
		t.Fatalf("unknown: %v", err)
	}
	// Expired.
	if _, _, err := s.ClaimControllerBinding(ctx, "h1", "usr-a", now.Add(2*time.Hour), ctl(w1), ControllerPreset{}, nil); !errors.Is(err, ErrControllerBindingInvalid) {
		t.Fatalf("expired: %v", err)
	}
	got, _, err := s.ClaimControllerBinding(ctx, "h1", "usr-a", now, ctl(w1), ControllerPreset{}, nil)
	if err != nil || got.BindingID != "b1" {
		t.Fatalf("claim = %+v, %v", got, err)
	}
	// Used: a second Worker cannot take it.
	if _, _, err := s.ClaimControllerBinding(ctx, "h1", "usr-a", now, ctl(w2), ControllerPreset{}, nil); !errors.Is(err, ErrControllerBindingInvalid) {
		t.Fatalf("reused: %v", err)
	}
	// A second binding cannot replace the enrolled key of w1.
	_ = s.CreateControllerBinding(ctx, ControllerBindingRow{ID: "b2", SecretHash: "h2", OwnerID: "usr-a", CreatedBy: "usr-a",
		ExpiresAt: now.Add(time.Hour)})
	if _, _, err := s.ClaimControllerBinding(ctx, "h2", "usr-a", now, ctl(w1), ControllerPreset{}, nil); !errors.Is(err, ErrControllerEnrolled) {
		t.Fatalf("second key: %v", err)
	}
	c, ok, err := s.AndroidController(ctx, w1)
	if err != nil || !ok || c.KeyID != "kid-"+w1 || c.BindingID != "b1" || string(c.KeySPKI) != "spki-"+w1 {
		t.Fatalf("controller = %+v, %v, %v", c, ok, err)
	}
	// Removed: no controller any more.
	if gone, err := s.DeleteAndroidController(ctx, w1); err != nil || !gone {
		t.Fatalf("delete = %v, %v", gone, err)
	}
	if _, ok, _ := s.AndroidController(ctx, w1); ok {
		t.Fatal("the controller is still there")
	}
}

// Gate B finding 2: the enrollment assigns the Unattended preset in the same
// transaction, under the authority of the administrator who made the QR
// code, and keeps explicit choices (a Hidden sessions refusal, a Manual
// update mode).
func TestControllerEnrollmentAssignsThePreset(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	cvUser(t, s, "usr-admin", "admin", true)
	cvUser(t, s, "usr-a", "user", true)
	w1 := "0190a0a0-0000-7000-8000-0000000000d1"
	w2 := "0190a0a0-0000-7000-8000-0000000000d2"
	cvWorker(t, s, 1, w1, "usr-a", true)
	cvWorker(t, s, 2, w2, "usr-a", true)
	now := time.Now()
	for _, b := range []string{"p1", "p2"} {
		if err := s.CreateControllerBinding(ctx, ControllerBindingRow{ID: b, SecretHash: "h" + b, OwnerID: "usr-a", CreatedBy: "usr-admin",
			ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	ctl := func(w string) AndroidControllerRow {
		return AndroidControllerRow{WorkerID: w, KeySPKI: []byte("spki-" + w), KeyID: "kid-" + w, VersionCode: 1, HubRoot: make([]byte, 32)}
	}
	_, changed, err := s.ClaimControllerBinding(ctx, "hp1", "usr-a", now, ctl(w1), ControllerPreset{Apply: true, HiddenUserControlled: true}, nil)
	if err != nil || !changed {
		t.Fatalf("claim = %v, %v", changed, err)
	}
	all, err := s.ListWorkerUnattended(ctx)
	if err != nil || len(all) != 1 {
		t.Fatalf("unattended = %+v, %v", all, err)
	}
	if e, _ := s.EffectiveWorkerAppUpdate(ctx, w1); e.Policy != WorkerAppUpdateAuto || e.Source != AppUpdateSourceUnattended || e.UpdatedBy != "usr-admin" {
		t.Fatalf("update mode = %+v", e)
	}
	if h, _ := s.WorkerHiddenSessions(ctx, w1); h == nil || !*h {
		t.Fatalf("hidden sessions = %v", h)
	}

	// Explicit choices of w2 survive the enrollment.
	refuse := false
	if err := s.SetWorkerHiddenSessions(ctx, w2, &refuse, "usr-a"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetWorkerAppUpdate(ctx, w2, WorkerAppUpdateManual, "usr-a"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ClaimControllerBinding(ctx, "hp2", "usr-a", now, ctl(w2), ControllerPreset{Apply: true, HiddenUserControlled: true}, nil); err != nil {
		t.Fatal(err)
	}
	if h, _ := s.WorkerHiddenSessions(ctx, w2); h == nil || *h {
		t.Fatalf("explicit refusal lost: %v", h)
	}
	if e, _ := s.EffectiveWorkerAppUpdate(ctx, w2); e.Policy != WorkerAppUpdateManual {
		t.Fatalf("explicit Manual lost: %+v", e)
	}
}

// Make this device hands-off (DESIGN-15 revision 7): a code the Worker asked
// for itself is claimed only by that Worker and never assigns the Unattended
// preset (no administrator made it).
func TestControllerWorkerCodeIsBoundToItsWorker(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	cvUser(t, s, "usr-a", "user", true)
	w1 := "0190a0a0-0000-7000-8000-0000000000e1"
	w2 := "0190a0a0-0000-7000-8000-0000000000e2"
	cvWorker(t, s, 1, w1, "usr-a", true)
	cvWorker(t, s, 2, w2, "usr-a", true)
	now := time.Now()
	if err := s.CreateControllerBinding(ctx, ControllerBindingRow{ID: "wb1", SecretHash: "hw1", OwnerID: "usr-a",
		CreatedBy: ControllerBindingByWorker + w1, ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	ctl := func(w string) AndroidControllerRow {
		return AndroidControllerRow{WorkerID: w, KeySPKI: []byte("spki-" + w), KeyID: "kid-" + w, VersionCode: 1, HubRoot: make([]byte, 32)}
	}
	if _, _, err := s.ClaimControllerBinding(ctx, "hw1", "usr-a", now, ctl(w2), ControllerPreset{Apply: true}, nil); !errors.Is(err, ErrControllerBindingInvalid) {
		t.Fatalf("another Worker claimed it: %v", err)
	}
	got, changed, err := s.ClaimControllerBinding(ctx, "hw1", "usr-a", now, ctl(w1), ControllerPreset{Apply: true, HiddenUserControlled: true}, nil)
	if err != nil || got.BindingID != "wb1" || changed {
		t.Fatalf("claim = %+v, changed %v, %v", got, changed, err)
	}
	if all, err := s.ListWorkerUnattended(ctx); err != nil || len(all) != 0 {
		t.Fatalf("the Worker's own code assigned the preset: %+v, %v", all, err)
	}
}
