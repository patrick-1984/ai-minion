package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// The check before a key renewal: the Hub proves its root (and, for a code,
// the code) and accepts the admission; the handshake ends before the Worker
// signs, so the Hub admits nothing.
func TestProbeAdmission(t *testing.T) {
	ctx := context.Background()
	code := identity.NewPairingCode()

	ch := newStubCodeHub(t, code)
	if err := ProbeAdmission(ctx, ch.url(), ch.hub.RootPub(), transport.Ratchet{}, &code); err != nil {
		t.Fatalf("code: %v", err)
	}
	if ch.welcomed.Load() != 0 {
		t.Fatal("the probe was admitted")
	}
	for _, f := range ch.workerFrames(0) {
		if f == "sig_worker" {
			t.Fatal("the probe signed")
		}
	}
	other, _ := identity.GenerateKey()
	if err := ProbeAdmission(ctx, ch.url(), other.Public(), transport.Ratchet{}, &code); !errors.Is(err, ErrProbeOtherRoot) {
		t.Fatalf("another root: %v", err)
	}
	wrong := identity.NewPairingCode()
	ch.set(func(h *stubCodeHub) { h.password = wrong.Password() })
	if err := ProbeAdmission(ctx, ch.url(), ch.hub.RootPub(), transport.Ratchet{}, &code); err == nil {
		t.Fatal("a code the Hub does not know passed")
	}
	ch.set(func(h *stubCodeHub) { h.password = nil })
	if err := ProbeAdmission(ctx, ch.url(), ch.hub.RootPub(), transport.Ratchet{}, &code); !errors.Is(err, ErrHubWithoutCodes) {
		t.Fatalf("a Hub without codes: %v", err)
	}

	rh := newStubRegHub(t)
	if err := ProbeAdmission(ctx, rh.url(), rh.root().RootPub(), transport.Ratchet{}, nil); err != nil {
		t.Fatalf("register: %v", err)
	}
	select {
	case <-rh.conns:
		t.Fatal("the register probe completed a handshake")
	default:
	}
	if err := ProbeAdmission(ctx, rh.url(), other.Public(), transport.Ratchet{}, nil); !errors.Is(err, ErrProbeOtherRoot) {
		t.Fatalf("register, another root: %v", err)
	}
}
