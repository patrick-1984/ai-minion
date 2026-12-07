package workers

import (
	"context"
	"database/sql"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// deviceAttempt returns the request in memory with the id and the device
// sign-in it uses now.
func (h *regHub) deviceAttempt(id string) (*regLogin, *DeviceSignIn) {
	h.t.Helper()
	h.regs.mu.Lock()
	defer h.regs.mu.Unlock()
	e := h.regs.byID[id]
	if e == nil || e.device == nil || e.method != store.RegistrationSignInDevice {
		h.t.Fatalf("request %s has no device sign-in", id)
	}
	return e, e.device
}

// loginState is the method, deadline and end of e.
func (h *regHub) loginState(e *regLogin) (method string, deadline time.Time, ended, filed bool) {
	h.regs.mu.Lock()
	defer h.regs.mu.Unlock()
	return e.method, e.deadline, e.ended, e.filed
}

// holdWriter holds the store's write lock in a competing transaction until
// the returned function is called.
func (h *regHub) holdWriter() (release func()) {
	h.t.Helper()
	held, rel, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- h.st.Tx(context.Background(), func(*sql.Tx) error {
			close(held)
			<-rel
			return nil
		})
	}()
	<-held
	return func() {
		close(rel)
		if err := <-done; err != nil {
			h.t.Fatalf("competing writer: %v", err)
		}
	}
}

// A device sign-in result belongs to its device attempt (follow-up A7): once
// the sweep changed the request to the Hub page, a late success files
// nothing and a late refusal changes nothing; the page keeps its own time.
// A device sign-in whose filing waited for the write lock past its time
// changes the request to the Hub page instead of ending it.
func TestRegistrationDeviceResultBelongsToItsAttempt(t *testing.T) {
	ctx := context.Background()
	who := aliceIdP
	who.ProviderID = "default"

	t.Run("stale result after the change to the page", func(t *testing.T) {
		h := newRegHub(t, nil)
		w := h.connect(newKey(t))
		p := w.pending()
		e, d := h.deviceAttempt(p.RequestID)
		h.clock.Advance(RegistrationLoginTTL)
		h.regs.Sweep(ctx)
		if pg := w.pending(); pg.SignIn == nil || pg.SignIn.Method != proto.SignInPage {
			t.Fatalf("after the device's time = %+v", pg)
		}
		_, pageDeadline, _, _ := h.loginState(e)

		h.clock.Advance(time.Minute)
		_ = h.regs.file(ctx, e, d, who, store.RegistrationSignInDevice)
		h.regs.refused(ctx, e, d, proto.SignInRefusedDomain)
		if rows := h.requests(); len(rows) != 0 {
			t.Errorf("a stale device result filed: %+v", rows)
		}
		if ev := h.audited(AuditRegistrationSignInRefused); len(ev) != 0 {
			t.Errorf("a stale device refusal was recorded: %+v", ev)
		}
		method, deadline, ended, _ := h.loginState(e)
		if method != store.RegistrationSignInPage || !deadline.Equal(pageDeadline) || ended {
			t.Fatalf("after the stale result: method %q, deadline %v (page %v), ended %v", method, deadline, pageDeadline, ended)
		}
		h.regs.mu.Lock()
		refusal := e.refusal
		h.regs.mu.Unlock()
		if refusal != nil {
			t.Errorf("refusal = %v", refusal)
		}
		// The page still files the request.
		if err := h.regs.SignedIn(ctx, p.RequestID, who); err != nil {
			t.Fatal(err)
		}
		if a := w.pending(); a.State != proto.RegisterAwaitingApproval {
			t.Fatalf("after the page sign-in = %+v", a)
		}
	})

	t.Run("refusal after the device's time, before the sweep", func(t *testing.T) {
		h := newRegHub(t, nil)
		w := h.connect(newKey(t))
		p := w.pending()
		e, d := h.deviceAttempt(p.RequestID)
		h.clock.Advance(RegistrationLoginTTL)
		h.regs.refused(ctx, e, d, proto.SignInRefusedDomain)
		if ev := h.audited(AuditRegistrationSignInRefused); len(ev) != 0 {
			t.Errorf("a late device refusal was recorded: %+v", ev)
		}
		h.regs.Sweep(ctx)
		method, _, ended, filed := h.loginState(e)
		if method != store.RegistrationSignInPage || ended || filed {
			t.Fatalf("after the late refusal and the sweep: method %q, ended %v, filed %v", method, ended, filed)
		}
		if pg := w.pending(); pg.RequestID != p.RequestID || pg.SignIn == nil || pg.SignIn.Method != proto.SignInPage {
			t.Fatalf("after the late refusal = %+v", pg)
		}
		if err := h.regs.SignedIn(ctx, p.RequestID, who); err != nil {
			t.Fatal(err)
		}
		if a := w.pending(); a.State != proto.RegisterAwaitingApproval {
			t.Fatalf("after the page sign-in = %+v", a)
		}
	})

	t.Run("filing waits past the device's time", func(t *testing.T) {
		h := newRegHub(t, nil)
		w := h.connect(newKey(t))
		p := w.pending()
		e, d := h.deviceAttempt(p.RequestID)
		release := h.holdWriter()
		res := make(chan *proto.Error, 1)
		go func() { res <- h.regs.file(ctx, e, d, who, store.RegistrationSignInDevice) }()
		time.Sleep(150 * time.Millisecond)
		h.clock.Advance(RegistrationLoginTTL)
		release()
		if perr := <-res; perr == nil {
			t.Fatal("a late device sign-in was filed")
		}
		method, _, ended, filed := h.loginState(e)
		if method != store.RegistrationSignInPage || ended || filed {
			t.Fatalf("after the late filing: method %q, ended %v, filed %v", method, ended, filed)
		}
		if pg := w.pending(); pg.RequestID != p.RequestID || pg.SignIn == nil || pg.SignIn.Method != proto.SignInPage {
			t.Fatalf("after the late filing = %+v", pg)
		}
		if rows := h.requests(); len(rows) != 0 {
			t.Errorf("stored: %+v", rows)
		}
		if err := h.regs.SignedIn(ctx, p.RequestID, who); err != nil {
			t.Fatal(err)
		}
		if a := w.pending(); a.State != proto.RegisterAwaitingApproval {
			t.Fatalf("after the page sign-in = %+v", a)
		}
	})
}

// The provider's policy is checked once the filing holds the write lock
// (follow-up A3): a policy change made while the filing waits for a
// competing writer refuses the sign-in, and nothing is filed.
func TestRegistrationFilingRechecksAfterTheWriter(t *testing.T) {
	ctx := context.Background()
	h := newRegHub(t, nil)
	w := h.connect(newKey(t))
	p := w.pending()
	e, d := h.deviceAttempt(p.RequestID)
	var refuse atomic.Bool
	who := aliceIdP
	who.ProviderID = "default"
	who.Recheck = func(context.Context) error {
		if refuse.Load() {
			return &SignInRefusedError{Reason: proto.SignInRefusedDomain}
		}
		return nil
	}
	release := h.holdWriter()
	res := make(chan *proto.Error, 1)
	go func() { res <- h.regs.file(ctx, e, d, who, store.RegistrationSignInDevice) }()
	time.Sleep(150 * time.Millisecond)
	refuse.Store(true)
	release()
	if perr := <-res; perr == nil || perr.Code != proto.CodeSignInRefused {
		t.Fatalf("filing = %v", perr)
	}
	w.refused(proto.CodeSignInRefused)
	if rows := h.requests(); len(rows) != 0 {
		t.Errorf("stored: %+v", rows)
	}
}
