package agent

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// recDiag records the calls of the connector's diagnostics port.
type recDiag struct {
	mu     sync.Mutex
	n      int
	calls  []string
	closed func() bool
}

func (d *recDiag) add(s string) {
	d.mu.Lock()
	d.calls = append(d.calls, s)
	d.mu.Unlock()
}

func (d *recDiag) list() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.calls)
}

func (d *recDiag) Attempt() *proto.ConnGeneration {
	d.mu.Lock()
	d.n++
	n := d.n
	d.mu.Unlock()
	return &proto.ConnGeneration{ID: "conn-" + string(rune('0'+n)), At: "2026-12-01T10:00:00.000Z"}
}

func (d *recDiag) Welcomed(l *Link) { d.add("welcomed " + l.Conn.ID + " " + l.Restricted) }

func (d *recDiag) Closing(_ context.Context, l *Link, reason string) {
	state := "open"
	if d.closed != nil && d.closed() {
		state = "closed"
	}
	d.add("closing " + l.Conn.ID + " " + reason + " " + state)
}

func (d *recDiag) Ended(l *Link, _ string, planned string) {
	d.add("ended " + l.Conn.ID + " " + planned)
}

func (d *recDiag) Note(kind, _, _ string) { d.add("note " + kind) }

// AND-08: every attempt carries a connection generation in its hello; a
// planned pause is journaled and noticed while the link is still up, and the
// end is attributed to that same connection.
func TestConnectorPlannedPauseNoticeOnTheSameConnection(t *testing.T) {
	sess := newFakeSession()
	rd := &recDiag{closed: sess.closed.Load}
	gate := NewPauseGate(false)
	f := newConnFixture(t, func(c *ConnectorConfig) { c.Diag = rd; c.Pause = gate })
	f.dial.script(f.welcomeStep(sess, okWelcome()))
	f.run()
	f.waitState(ConnConnected)
	if p := f.dial.call(0); p.Facts.Conn == nil || p.Facts.Conn.ID != "conn-1" {
		t.Fatalf("the hello carries no connection generation: %+v", p.Facts.Conn)
	}
	gate.Set(true)
	f.waitIdle(ReasonPaused)
	eventually(t, func() bool { return len(rd.list()) >= 3 })
	want := []string{"welcomed conn-1 ", "closing conn-1 pause open", "ended conn-1 pause"}
	if got := rd.list(); !slices.Equal(got[:3], want) {
		t.Fatalf("calls = %q, want %q", got, want)
	}
}

// AND-08: an unplanned loss is never given a planned cause.
func TestConnectorUnplannedLossHasNoCause(t *testing.T) {
	rd := &recDiag{}
	f := newConnFixture(t, func(c *ConnectorConfig) { c.Diag = rd })
	sess := newFakeSession()
	f.dial.script(f.welcomeStep(sess, okWelcome()), failStep("refused"))
	f.run()
	f.waitState(ConnConnected)
	sess.drop(nil)
	eventually(t, func() bool { return slices.Contains(rd.list(), "ended conn-1 ") })
	for _, c := range rd.list() {
		if len(c) > 7 && c[:7] == "closing" {
			t.Fatalf("an unplanned loss sent a close notice: %q", rd.list())
		}
	}
}

// An unreadable usage registration keeps a modern Hub link restricted until
// the store can report the local choice again.
func TestUsageRestrictedKeepsTheLinkConnected(t *testing.T) {
	var restricted atomic.Value
	restricted.Store("unset")
	var unreadable atomic.Bool
	unreadable.Store(true)
	f := newConnFixture(t)
	f.conn = f.newConnector(func(c *ConnectorConfig) {
		c.UsageConnectionAllowed = func(context.Context, string) (bool, error) {
			if unreadable.Load() {
				return false, errors.New("test store unavailable")
			}
			return false, nil
		}
		c.UsageRestrict = func(r string) { restricted.Store(r) }
		c.UsagePoll = 5 * time.Millisecond
	})
	var ordinary, ops1 atomic.Int32
	for _, handler := range []string{"events", "turns", "hub-call", "master", "file-receipts"} {
		f.conn.OnLink(handler, func(*Link) { ordinary.Add(1) })
	}
	f.conn.OnLink("op-server", func(*Link) { ops1.Add(1) })
	w := okWelcome()
	w.UsagePolicy = ops.UsageVersion
	w.UsageRestrictedV1 = true
	first, second := newFakeSession(), newFakeSession()
	f.dial.script(f.welcomeStep(first, w), f.welcomeStep(second, w))
	f.run()
	f.waitState(ConnConnected)
	eventually(t, func() bool { return ops1.Load() == 1 })
	if first.closed.Load() || ordinary.Load() != 0 {
		t.Fatalf("restricted link: closed=%v ordinary handlers=%d", first.closed.Load(), ordinary.Load())
	}
	if r := restricted.Load().(string); r != RestrictedUsagePending {
		t.Fatalf("restricted = %q", r)
	}
	if st := f.conn.Status(); st.UsageRestricted != RestrictedUsagePending || f.conn.HubLink() != HubLinkRegistrationPending {
		t.Fatalf("status = %+v, link %s", st, f.conn.HubLink())
	}
	time.Sleep(50 * time.Millisecond)
	if first.closed.Load() || f.dial.count() != 1 {
		t.Fatal("the restricted link was dropped and redialled")
	}
	unreadable.Store(false)
	eventually(t, func() bool { return first.closed.Load() })
	// Other timers of the link (status and file-mode polls) can be the
	// pending ones when the redial is not scheduled yet: advance until the
	// second connection is up.
	eventually(t, func() bool {
		if f.dial.count() >= 2 && f.conn.Status().State == ConnConnected {
			return true
		}
		if f.clk.pending() > 0 {
			f.clk.Advance(time.Minute)
		}
		return false
	})
	eventually(t, func() bool { return ordinary.Load() == 5 })
	if r := restricted.Load().(string); r != "" {
		t.Fatalf("restriction not lifted: %q", r)
	}
}

// An unknown policy never gets a normal connection. An older Hub without
// restricted-link negotiation still gets a closed link in that case.
func TestUsageRestrictedUnknownPolicyWithoutNegotiationCloses(t *testing.T) {
	f := newConnFixture(t)
	f.conn = f.newConnector(func(c *ConnectorConfig) {
		c.UsageConnectionAllowed = f.st.UsageConnectionAllowed
		c.UsageRestrict = func(string) {}
	})
	w := okWelcome()
	w.UsagePolicy = ops.UsageVersion + 1
	sess := newFakeSession()
	f.dial.script(f.welcomeStep(sess, w))
	f.run()
	f.waitState(ConnBackoff)
	if !sess.closed.Load() {
		t.Fatal("an older Hub's link was kept")
	}
}

// AND-29: a Hub policy newer than this Worker knows keeps the link
// restricted with its own reason (a signed update is the remedy).
func TestUsageRestrictedNewerPolicy(t *testing.T) {
	var restricted atomic.Value
	f := newConnFixture(t)
	f.conn = f.newConnector(func(c *ConnectorConfig) {
		c.UsageConnectionAllowed = func(context.Context, string) (bool, error) { return true, nil }
		c.UsageRestrict = func(r string) { restricted.Store(r) }
	})
	w := okWelcome()
	w.UsagePolicy = ops.UsageVersion + 1
	w.UsageRestrictedV1 = true
	sess := newFakeSession()
	f.dial.script(f.welcomeStep(sess, w))
	f.run()
	f.waitState(ConnConnected)
	if sess.closed.Load() || restricted.Load() != RestrictedUsagePolicy || f.conn.Status().UsageRestricted != RestrictedUsagePolicy {
		t.Fatalf("restricted = %v, closed %v", restricted.Load(), sess.closed.Load())
	}
}
