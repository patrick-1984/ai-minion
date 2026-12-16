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
	if _, err := s.ClaimControllerBinding(ctx, "h1", "usr-b", now, ctl(w3), nil); !errors.Is(err, ErrControllerBindingInvalid) {
		t.Fatalf("other owner: %v", err)
	}
	// An unknown secret.
	if _, err := s.ClaimControllerBinding(ctx, "nope", "usr-a", now, ctl(w1), nil); !errors.Is(err, ErrControllerBindingInvalid) {
		t.Fatalf("unknown: %v", err)
	}
	// Expired.
	if _, err := s.ClaimControllerBinding(ctx, "h1", "usr-a", now.Add(2*time.Hour), ctl(w1), nil); !errors.Is(err, ErrControllerBindingInvalid) {
		t.Fatalf("expired: %v", err)
	}
	got, err := s.ClaimControllerBinding(ctx, "h1", "usr-a", now, ctl(w1), nil)
	if err != nil || got.BindingID != "b1" {
		t.Fatalf("claim = %+v, %v", got, err)
	}
	// Used: a second Worker cannot take it.
	if _, err := s.ClaimControllerBinding(ctx, "h1", "usr-a", now, ctl(w2), nil); !errors.Is(err, ErrControllerBindingInvalid) {
		t.Fatalf("reused: %v", err)
	}
	// A second binding cannot replace the enrolled key of w1.
	_ = s.CreateControllerBinding(ctx, ControllerBindingRow{ID: "b2", SecretHash: "h2", OwnerID: "usr-a", CreatedBy: "usr-a",
		ExpiresAt: now.Add(time.Hour)})
	if _, err := s.ClaimControllerBinding(ctx, "h2", "usr-a", now, ctl(w1), nil); !errors.Is(err, ErrControllerEnrolled) {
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
