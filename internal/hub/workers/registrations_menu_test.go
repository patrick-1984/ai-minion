package workers

// Tests of the notice of the registration requests (epic E2, H28): the
// service tells the Hub whenever the requests that wait for approval change,
// and the Hub publishes registration_request on its event bus.

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Changed is called after a request was filed, approved, rejected or
// expired, and not for a sign-in that files nothing.
func TestRegistrationsMenuChanged(t *testing.T) {
	var n atomic.Int32
	h := newApprovalHub(t, func(o *RegistrationOptions) { o.Changed = func() { n.Add(1) } })
	ctx := context.Background()
	want := func(step string, v int32) {
		t.Helper()
		if got := n.Load(); got != v {
			t.Fatalf("%s: Changed called %d times, want %d", step, got, v)
		}
	}

	// A refused sign-in and a sweep that closes nothing change nothing.
	w := h.connect(newKey(t))
	w.pending()
	h.signIn.signIn(t, fakeResult{err: &SignInRefusedError{Reason: proto.SignInRefusedDomain}})
	w.refused(proto.CodeSignInRefused)
	h.regs.Sweep(ctx)
	want("refused sign-in", 0)

	key := newKey(t)
	_, p := h.file(key, bobIdP)
	want("filed", 1)
	if _, err := h.regs.Approve(ctx, regRoot, RegistrationApproval{ID: p.RequestID, WorkerFingerprint: fingerprintOf(key)}); err != nil {
		t.Fatal(err)
	}
	want("approved", 2)

	_, p = h.file(newKey(t), aliceIdP)
	want("filed again", 3)
	if err := h.regs.Reject(ctx, regAlice, p.RequestID, ""); err != nil {
		t.Fatal(err)
	}
	want("rejected", 4)
	if err := h.regs.Reject(ctx, regRoot, p.RequestID, ""); err == nil {
		t.Fatal("a second rejection succeeded")
	}
	want("refused rejection", 4)

	h.file(newKey(t), aliceIdP)
	want("filed a third time", 5)
	h.clock.Advance(7 * 24 * time.Hour)
	if closed := h.regs.Sweep(ctx); closed != 1 {
		t.Fatalf("Sweep closed %d", closed)
	}
	want("expired", 6)
}

// The event bus publishes registration_request: it names no Worker,
// session or request.
func TestRegistrationsMenuEventOnTheBus(t *testing.T) {
	hub := NewEventHub(EventHubOptions{})
	sub := hub.Subscribe(4)
	defer sub.Close()
	hub.PublishRegistrationRequest()
	select {
	case ev := <-sub.C():
		if ev.Type != EventRegistrationRequest || ev.WorkerID != "" || ev.Worker != "" || ev.Session != "" || time.Time(ev.Time).IsZero() {
			t.Fatalf("event = %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
	}
}
