package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/desktop"
	"github.com/patrick-1984/ai-minion/internal/desktop/rdpclient"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// Regressions of the review of the saved desktop Workers.

// Finding 1: a promoted live desktop keeps working through its child, which
// only knows its original private ID.
func TestRDPDesktopLiveSaveTalksToTheChildByItsOwnID(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	d := f.login(f.review("trust_required"))
	p := f.last
	res, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "save", DesktopID: d.id, SaveKey: ops.NewUUIDv7()})
	if err != nil || res.Desktop == nil {
		t.Fatalf("live save: %v", err)
	}
	n := f.lookup(res.Desktop.DesktopID)
	owner := rdpActor{owner: f.owner}
	if v, err := f.observe(ctx, owner, ops.RDPObserveArgs{DesktopID: n.id}); err != nil || v.DesktopID != n.id {
		t.Fatalf("observation after promotion: %v", err)
	}
	set := &ops.RDPClipboardSetArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, DesktopID: n.id, Text: "offered"}
	if r, err := f.write(ctx, owner, ops.OpRDPClipboardSet, n.id, set.RequestID, set); err != nil || r.Outcome != ops.OutcomeDelivered || p.clip != "offered" {
		t.Fatalf("clipboard offer after promotion: %v %+v", err, r)
	}
	down := &ops.RDPInputArgs{DesktopID: n.id, WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, Layout: 1, Kind: "down", Button: "left", X: 5, Y: 5}
	if r, err := f.write(ctx, owner, ops.OpRDPInput, n.id, down.RequestID, down); err != nil || r.Outcome != ops.OutcomeDelivered {
		t.Fatalf("input after promotion: %v %+v", err, r)
	}
	// Drag cleanup after the deadline reaches the child too.
	base := time.Now().Add(dragTimeout + time.Second)
	f.now = func() time.Time { return base }
	f.checkDrag(n)
	if f.lookup(n.id) != n || len(p.writes) != 2 || p.writes[1].Kind != "up" || p.writes[1].DesktopID != p.id {
		t.Fatalf("drag cleanup did not reach the child: %+v", p.writes)
	}
}

// Finding 2: a live save whose desktop stays busy commits nothing; the same
// key then finishes the save and the transfer.
func TestRDPDesktopLiveSaveIsAllOrNothing(t *testing.T) {
	f := newDeskFixture(t)
	f.promoteWait = 50 * time.Millisecond
	ctx := t.Context()
	d := f.login(f.review("trust_required"))
	w := f.sourceWorker()
	f.delegate(d, w, "view", false)
	key := ops.NewUUIDv7()
	d.lane <- struct{}{} // an effect in flight
	if _, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "save", DesktopID: d.id, SaveKey: key}); err == nil {
		t.Fatal("a save reported success while its desktop could not be transferred")
	}
	if rows, _ := f.db.RDPDesktops(ctx, f.owner.user); len(rows) != 0 || f.lookup(d.id) != d {
		t.Fatal("a failed transfer left a saved definition or lost the live desktop")
	}
	<-d.lane
	res, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "save", DesktopID: d.id, SaveKey: key})
	if err != nil || res.Desktop == nil || res.Saved.State != ops.RDPDesktopOnline || f.lookup(d.id) != nil {
		t.Fatalf("retry with the same key: %v %+v", err, res)
	}
	if _, err := f.observe(ctx, w, ops.RDPObserveArgs{DesktopID: res.Desktop.DesktopID}); err == nil {
		t.Fatal("the live share survived the transfer")
	}
	again, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "save", DesktopID: d.id, SaveKey: key})
	if err != nil || again.Saved.WorkerID != res.Saved.WorkerID || again.Desktop == nil || again.Desktop.DesktopID != res.Desktop.DesktopID {
		t.Fatalf("a repeated answer differs: %v %+v", err, again)
	}
	if rows, _ := f.db.RDPDesktops(ctx, f.owner.user); len(rows) != 1 {
		t.Fatalf("%d registrations", len(rows))
	}
}

// Finding 3: a pause that commits while an opening publishes its lease, or a
// certificate withdrawal while a live desktop is promoted, leaves no lease.
func TestRDPDesktopPublicationCannotOvertakeAWithdrawal(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	s := f.saveDesktop("127.0.0.1:3401")
	paused := make(chan error, 1)
	f.hookPublish = func() {
		go func() {
			_, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "pause", DesktopWorkerID: s.WorkerID})
			paused <- err
		}()
		time.Sleep(50 * time.Millisecond)
	}
	res, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "inspect", DesktopWorkerID: s.WorkerID})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "connect", DesktopWorkerID: s.WorkerID, Address: res.Peer.Address, Password: "fixture-password",
		Challenge: res.Peer.Challenge, Fingerprint: res.Peer.Fingerprint, Confirm: true})
	if err := <-paused; err != nil {
		t.Fatal(err)
	}
	f.hookPublish = nil
	if f.savedLease(s.WorkerID) != nil {
		t.Fatal("a lease was published after its desktop was paused")
	}
	// Promotion against a certificate withdrawal.
	d := f.login(f.review("trust_required"))
	forgot := make(chan error, 1)
	f.hookPromote = func() {
		go func() {
			_, err := f.forget(ctx, f.owner, ops.RDPManageArgs{Address: d.address, Fingerprint: f.peer.Fingerprint})
			forgot <- err
		}()
		time.Sleep(50 * time.Millisecond)
	}
	_, _ = f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "save", DesktopID: d.id, SaveKey: ops.NewUUIDv7()})
	if err := <-forgot; err != nil {
		t.Fatal(err)
	}
	for _, l := range f.entries() {
		if l.address == d.address {
			t.Fatal("a promoted lease outlived the withdrawal of its certificate")
		}
	}
}

// Finding 4: a Worker's drag on a saved desktop does not end the desktop
// after the browser that signed it in has signed out.
func TestRDPDesktopDragFollowsTheSavedAuthority(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	s := f.saveDesktop("127.0.0.1:3402")
	l := f.signIn(s.WorkerID)
	p := f.last
	w := f.sourceWorker()
	if err := f.grantTo(s.WorkerID, w, "control", false, false); err != nil {
		t.Fatal(err)
	}
	f.sql("DELETE FROM sessions WHERE id=?", f.owner.session)
	in := func(kind string, x int) ops.WriteResult {
		a := &ops.RDPInputArgs{DesktopID: l.id, WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, Layout: 1, Kind: kind, X: x, Y: 10}
		if kind != "move" {
			a.Button = "left"
		}
		r, err := f.write(ctx, w, ops.OpRDPInput, l.id, a.RequestID, a)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if in("down", 1).Outcome != ops.OutcomeDelivered || in("move", 2).Outcome != ops.OutcomeDelivered || in("up", 3).Outcome != ops.OutcomeDelivered {
		t.Fatal("a granted drag failed after the owner's browser signed out")
	}
	if f.lookup(l.id) != l || len(p.writes) != 3 {
		t.Fatal("drag cleanup closed a current saved desktop")
	}
	// A revoked grant still loses its drag.
	if in("down", 4).Outcome != ops.OutcomeDelivered {
		t.Fatal("second press failed")
	}
	// The owner revokes from a new browser session.
	f.owner.session = store.NewID()
	f.sql("INSERT INTO sessions(id,token_hash,user_id,credential_version,created_at,expires_at) VALUES (?,'again',?,1,?,?)", f.owner.session, f.owner.user, time.Now().UnixMilli(), time.Now().Add(time.Hour).UnixMilli())
	if err := f.grantTo(s.WorkerID, w, "remove", false, false); err != nil {
		t.Fatal(err)
	}
	if len(p.writes) != 5 || p.writes[4].Kind != "up" || d0(f, l) {
		t.Fatalf("the revoked drag was not released: %+v", p.writes)
	}
}

func d0(f *deskFixture, l *rdpLease) bool { return f.lookup(l.id) != l }

// Finding 5: clipboard text and pixels captured under a grant are not
// returned once its revocation has completed.
func TestRDPDesktopContentReleaseIsOrderedWithRevocation(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	s := f.saveDesktop("127.0.0.1:3403")
	l := f.signIn(s.WorkerID)
	w := f.sourceWorker()
	if err := f.grantTo(s.WorkerID, w, "view", true, false); err != nil {
		t.Fatal(err)
	}
	for _, read := range []func() error{
		func() error { _, err := f.clipboard(ctx, w, l.id); return err },
		func() error { _, err := f.observe(ctx, w, ops.RDPObserveArgs{DesktopID: l.id}); return err },
	} {
		revoked := make(chan struct{})
		f.hookRelease = func() {
			go func() {
				_ = f.grantTo(s.WorkerID, w, "remove", false, false)
				close(revoked)
			}()
			time.Sleep(50 * time.Millisecond)
			select {
			case <-revoked:
				t.Error("a revocation completed while admitted content was still being released")
			default:
			}
		}
		if err := read(); err != nil {
			t.Fatalf("content admitted before the revocation: %v", err)
		}
		f.hookRelease = nil
		<-revoked
		if err := read(); err == nil {
			t.Fatal("content released after the revocation completed")
		}
		if err := f.grantTo(s.WorkerID, w, "view", true, false); err != nil {
			t.Fatal(err)
		}
	}
}

// Finding 6: a queued copy keeps the source grant it was admitted with.
func TestRDPDesktopQueuedCopyKeepsItsSourceGrant(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	src, dst := f.saveDesktop("127.0.0.1:3404"), f.saveDesktop("127.0.0.1:3405")
	ls := f.signIn(src.WorkerID)
	ld := f.signIn(dst.WorkerID)
	pd := f.last
	pd.clip = "unchanged"
	w := f.sourceWorker()
	if err := f.grantTo(src.WorkerID, w, "view", true, false); err != nil {
		t.Fatal(err)
	}
	if err := f.grantTo(dst.WorkerID, w, "control", false, true); err != nil {
		t.Fatal(err)
	}
	ld.lane <- struct{}{}
	done := make(chan error, 1)
	a := &ops.RDPClipboardCopyArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, DesktopID: ls.id, ToDesktopID: ld.id}
	go func() {
		_, err := f.write(ctx, w, ops.OpRDPClipboardCopy, ld.id, a.RequestID, a)
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	if err := f.grantTo(src.WorkerID, w, "remove", false, false); err != nil {
		t.Fatal(err)
	}
	if err := f.grantTo(src.WorkerID, w, "view", true, false); err != nil {
		t.Fatal(err)
	}
	<-ld.lane
	if err := <-done; err == nil || pd.clip != "unchanged" {
		t.Fatal("a queued copy adopted the replacement source grant")
	}
}

// Finding 10: every desktop write is audited with the grants that admitted
// it, the source generation, the owner authority and the lease, without
// content.
func TestRDPDesktopWritesAuditTheirGrants(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	src, dst := f.saveDesktop("127.0.0.1:3406"), f.saveDesktop("127.0.0.1:3407")
	ls := f.signIn(src.WorkerID)
	ld := f.signIn(dst.WorkerID)
	w := f.sourceWorker()
	if err := f.grantTo(src.WorkerID, w, "view", true, false); err != nil {
		t.Fatal(err)
	}
	if err := f.grantTo(dst.WorkerID, w, "control", false, true); err != nil {
		t.Fatal(err)
	}
	srcGrant, _ := f.db.CurrentRDPDesktopGrant(ctx, src.WorkerID, w.worker)
	dstGrant, _ := f.db.CurrentRDPDesktopGrant(ctx, dst.WorkerID, w.worker)
	if r, err := f.input(w, ld, 3); err != nil || r.Outcome != ops.OutcomeDelivered {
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
	var input, copied bool
	for _, r := range rows {
		if r.GrantID != dstGrant.ID || r.Target != ld.id || !strings.Contains(r.Detail, "grant_rev="+dstGrant.Revision) || !strings.Contains(r.Detail, "epoch=") ||
			!strings.Contains(r.Detail, "desktop="+dst.WorkerID) || !strings.Contains(r.Detail, "authority=") {
			continue
		}
		switch r.Action {
		case ops.OpRDPInput:
			input = true
		case ops.OpRDPClipboardCopy:
			copied = strings.Contains(r.Detail, "from_grant="+srcGrant.ID) && strings.Contains(r.Detail, "from_rev="+srcGrant.Revision)
		}
	}
	raw, _ := json.Marshal(rows)
	if !input || !copied || strings.Contains(string(raw), "private-clipboard") {
		t.Fatalf("write audits lack their grants or carry content: input=%t copy=%t", input, copied)
	}
}

var _ = rdpclient.Config{}
var _ = desktop.Info{}
var _ context.Context
