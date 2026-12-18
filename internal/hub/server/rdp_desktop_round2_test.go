package server

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// Regressions of the second review of the saved desktop Workers.

// Finding 1 (broker side): a held read is released only while its exact
// grant is current, and a revocation waits for a reply being written.
func TestRDPDesktopReplyHoldFollowsTheGrant(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	s := f.saveDesktop("127.0.0.1:3411")
	l := f.signIn(s.WorkerID)
	w := f.sourceWorker()
	if err := f.grantTo(s.WorkerID, w, "view", true, false); err != nil {
		t.Fatal(err)
	}
	read := func() rdpHeld {
		t.Helper()
		res, err := f.perform(ctx, w, ops.OpRDPClipboardGet, &ops.RDPClipboardGetArgs{DesktopID: l.id})
		if err != nil {
			t.Fatal(err)
		}
		return res.(rdpHeld)
	}
	captured := read()
	if err := f.grantTo(s.WorkerID, w, "remove", false, false); err != nil {
		t.Fatal(err)
	}
	if release, err := captured.HoldReply(); err == nil {
		release()
		t.Fatal("text captured before a completed revocation was released")
	}
	if err := f.grantTo(s.WorkerID, w, "view", true, false); err != nil {
		t.Fatal(err)
	}
	release, err := read().HoldReply()
	if err != nil {
		t.Fatal(err)
	}
	revoked := make(chan struct{})
	go func() { _ = f.grantTo(s.WorkerID, w, "remove", false, false); close(revoked) }()
	select {
	case <-revoked:
		t.Fatal("a revocation completed while a reply was being written")
	case <-time.After(100 * time.Millisecond):
	}
	release()
	<-revoked
}

// Finding 2: a live save key names the live desktop it was taken from.
func TestRDPDesktopSaveKeyNamesItsLiveDesktop(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	d1 := f.login(f.review("trust_required"))
	d2 := f.login(f.review("ready"))
	key := ops.NewUUIDv7()
	first, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "save", DesktopID: d1.id, SaveKey: key})
	if err != nil || first.Desktop == nil {
		t.Fatal(err)
	}
	if res, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "save", DesktopID: d2.id, SaveKey: key}); err == nil {
		t.Fatalf("the key of one live desktop acknowledged another: %+v", res)
	}
	if f.lookup(d2.id) != d2 || d2.saved != nil {
		t.Fatal("the second live desktop changed")
	}
	again, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "save", DesktopID: d1.id, SaveKey: key})
	if err != nil || again.Saved.WorkerID != first.Saved.WorkerID || again.Desktop == nil || again.Desktop.DesktopID != first.Desktop.DesktopID {
		t.Fatalf("the repeat of the first save: %v %+v", err, again)
	}
	if n := len(f.leasesOf(first.Saved.WorkerID)); n != 1 {
		t.Fatalf("%d leases for one desktop Worker", n)
	}
}

// Finding 3: a new sign-in switches the current lease in one step; the old
// lease admits nothing while its admitted work drains, and a disconnect of
// the old lease cannot pause the successor.
func TestRDPDesktopReconnectSwitchesTheLeaseAtOnce(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	s := f.saveDesktop("127.0.0.1:3412")
	old := f.signIn(s.WorkerID)
	w := f.sourceWorker()
	if err := f.grantTo(s.WorkerID, w, "view", false, false); err != nil {
		t.Fatal(err)
	}
	old.offers.RLock() // an admitted transfer from the old lease
	var once sync.Once
	unlock := func() { once.Do(old.offers.RUnlock) }
	t.Cleanup(unlock)
	next := make(chan *rdpLease, 1)
	go func() { next <- f.signIn(s.WorkerID) }()
	deadline := time.Now().Add(5 * time.Second)
	for f.savedLease(s.WorkerID) == old || f.savedLease(s.WorkerID) == nil {
		if time.Now().After(deadline) {
			t.Fatal("the new lease was not published or the old one stayed current")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, ok := f.allowed(ctx, old, w); ok {
		t.Error("the replaced lease still admitted the grant")
	}
	if _, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "disconnect", DesktopID: old.id}); err == nil {
		t.Error("a disconnect of the replaced lease was accepted")
	}
	unlock()
	l := <-next
	if f.savedLease(s.WorkerID) != l || f.savedState(s.WorkerID) != ops.RDPDesktopOnline {
		t.Fatal("the disconnect of the old lease paused its successor")
	}
	if _, err := f.observe(ctx, w, ops.RDPObserveArgs{DesktopID: l.id}); err != nil {
		t.Fatal(err)
	}
}

// Finding 5: a review taken before a pause signs nothing in and changes no
// trust.
func TestRDPDesktopStaleOpeningChangesNoTrust(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	s := f.saveDesktop("127.0.0.1:3413")
	res, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "inspect", DesktopWorkerID: s.WorkerID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "pause", DesktopWorkerID: s.WorkerID}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "connect", DesktopWorkerID: s.WorkerID, Address: res.Peer.Address, Password: "fixture-password",
		Challenge: res.Peer.Challenge, Fingerprint: res.Peer.Fingerprint, Confirm: true}); err == nil {
		t.Fatal("a review from before the pause signed in")
	}
	if pins, err := f.db.RDPPins(ctx, f.owner.user); err != nil || len(pins) != 0 {
		t.Fatalf("a withdrawn opening changed certificate trust: %+v", pins)
	}
	if f.last != nil {
		t.Fatal("a withdrawn opening connected")
	}
}

// Finding 8: a clipboard read and both ends of a copy are audited with the
// authorization they were admitted under, without content.
func TestRDPDesktopAuditsReadsAndBothCopyEnds(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	src, dst := f.saveDesktop("127.0.0.1:3414"), f.saveDesktop("127.0.0.1:3415")
	ls := f.signIn(src.WorkerID)
	ld := f.signIn(dst.WorkerID)
	w := f.sourceWorker()
	if err := f.grantTo(src.WorkerID, w, "view", true, false); err != nil {
		t.Fatal(err)
	}
	if err := f.grantTo(dst.WorkerID, w, "control", false, true); err != nil {
		t.Fatal(err)
	}
	sg, _ := f.db.CurrentRDPDesktopGrant(ctx, src.WorkerID, w.worker)
	if _, err := f.clipboard(ctx, w, ls.id); err != nil {
		t.Fatal(err)
	}
	a := &ops.RDPClipboardCopyArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, DesktopID: ls.id, ToDesktopID: ld.id}
	if r, err := f.write(ctx, w, ops.OpRDPClipboardCopy, ld.id, a.RequestID, a); err != nil || r.Outcome != ops.OutcomeDelivered {
		t.Fatal(err)
	}
	rows, err := f.db.ListAudit(ctx, store.AuditQuery{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	full := func(d string) bool {
		return strings.Contains(d, "grant_rev="+sg.Revision) && strings.Contains(d, "epoch=") && strings.Contains(d, "desktop="+src.WorkerID) && strings.Contains(d, "authority=")
	}
	var read, sourceEnd bool
	for _, r := range rows {
		if r.GrantID != sg.ID || r.Target != ls.id || !full(r.Detail) {
			continue
		}
		switch r.Action {
		case ops.OpRDPClipboardGet:
			read = true
		case ops.OpRDPClipboardCopy:
			sourceEnd = strings.Contains(r.Detail, "end=source") && strings.Contains(r.Detail, "to_lease="+ld.id)
		}
		if strings.Contains(r.Detail, "private-clipboard") {
			t.Fatal("content in the audit")
		}
	}
	if !read || !sourceEnd {
		t.Fatalf("audits lack the admitted authorization: read=%t source end=%t", read, sourceEnd)
	}
}
