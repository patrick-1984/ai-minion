package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/desktop"
	"github.com/patrick-1984/ai-minion/internal/desktop/rdpclient"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Saved desktops (desktop Workers) on the broker with fake desktop children:
// save, sign-in, durable grants, parallel use, revocation and lifecycle.

func (f *deskFixture) saveDesktop(address string) ops.RDPSavedDesktop {
	f.t.Helper()
	res, err := f.manage(f.t.Context(), f.owner, ops.RDPManageArgs{Action: "save", Address: address, Username: "fixture", SaveKey: ops.NewUUIDv7()})
	if err != nil || res.Saved == nil {
		f.t.Fatalf("save %s: %v", address, err)
	}
	return *res.Saved
}

func (f *deskFixture) signIn(id string) *rdpLease {
	f.t.Helper()
	ctx := f.t.Context()
	res, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "inspect", DesktopWorkerID: id})
	if err != nil || res.Peer == nil {
		f.t.Fatalf("inspect saved desktop: %v", err)
	}
	a := ops.RDPManageArgs{Action: "connect", DesktopWorkerID: id, Address: res.Peer.Address, Password: "fixture-password",
		Challenge: res.Peer.Challenge, Fingerprint: res.Peer.Fingerprint, Confirm: res.State != "ready"}
	out, err := f.perform(ctx, rdpActor{owner: f.owner}, ops.OpRDPManage, &a)
	if err != nil {
		f.t.Fatalf("sign in saved desktop: %v", err)
	}
	d := f.lookup(out.(ops.RDPManageResult).Desktop.DesktopID)
	if d == nil || d.saved == nil || d.saved.id != id {
		f.t.Fatal("the sign-in did not give the saved desktop a lease")
	}
	return d
}

func (f *deskFixture) grantTo(id string, w rdpActor, access string, read, write bool) error {
	f.t.Helper()
	// The Access form sends the enrollment generation it shows.
	var epoch *int64
	if row, err := f.db.RDPWorker(f.t.Context(), w.worker); err == nil {
		epoch = &row.Epoch
	}
	_, err := f.manage(f.t.Context(), f.owner, ops.RDPManageArgs{Action: "grant", DesktopWorkerID: id, WorkerID: w.worker, Access: access, ClipboardRead: read, ClipboardWrite: write, WorkerEpoch: epoch})
	return err
}

var deskWorkers atomic.Int64

// sourceWorker enrolls an approved Worker of a new plain user.
func (f *deskFixture) sourceWorker() rdpActor {
	f.t.Helper()
	n := deskWorkers.Add(1)
	owner := store.NewID()
	f.sql("INSERT INTO users (id,username,created_at,updated_at) VALUES (?,?,1,1)", owner, "source-owner-"+string(rune('a'+n)))
	f.sql("INSERT INTO user_roles(user_id,role,source) VALUES (?,'user','local')", owner)
	id := (&dashHub{t: f.t, st: f.db}).enrol("source-"+string(rune('a'+n)), owner, store.WorkerKindPrivate)
	f.sql("UPDATE workers SET approval='approved' WHERE id=?", id)
	row, err := f.db.RDPWorker(f.t.Context(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return rdpActor{worker: id, enrollment: row}
}

func (f *deskFixture) input(a rdpActor, d *rdpLease, x int) (ops.WriteResult, error) {
	in := &ops.RDPInputArgs{DesktopID: d.id, WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, Layout: 1, Kind: "click", Button: "left", X: x, Y: 10}
	return f.write(f.t.Context(), a, ops.OpRDPInput, d.id, in.RequestID, in)
}

func (f *deskFixture) savedState(id string) string {
	f.t.Helper()
	list, err := f.savedList(f.t.Context(), f.owner)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, v := range list {
		if v.WorkerID == id {
			return v.State
		}
	}
	return "missing"
}

func TestRDPDesktopWorkerSaveWhileUnreachable(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	var connects atomic.Int32
	connect := f.connect
	f.connect = func(ctx context.Context, id string, cfg rdpclient.Config) (rdpProcess, error) {
		connects.Add(1)
		return connect(ctx, id, cfg)
	}
	f.inspect = func(context.Context, string, string) (rdpclient.Peer, error) {
		return rdpclient.Peer{}, desktop.Failure("unavailable")
	}
	key := ops.NewUUIDv7()
	save := ops.RDPManageArgs{Action: "save", Address: "[2001:db8::7]", Username: "ACME\\fixture", SaveKey: key}
	res, err := f.perform(ctx, rdpActor{owner: f.owner}, ops.OpRDPManage, &save)
	if err != nil {
		t.Fatal(err)
	}
	saved := res.(ops.RDPManageResult).Saved
	if saved == nil || saved.State != ops.RDPDesktopSignInNeeded || saved.Domain != "ACME" || saved.Username != "fixture" || saved.Address != "[2001:db8::7]:3389" || !ops.ValidWorkerName(saved.WorkerName) {
		t.Fatalf("saved %+v", saved)
	}
	again, err := f.manage(ctx, f.owner, save)
	if err != nil || again.Saved.WorkerID != saved.WorkerID {
		t.Fatal("a retried save registered another Worker")
	}
	if list, _ := f.db.RDPDesktops(ctx, f.owner.user); len(list) != 1 {
		t.Fatalf("%d registrations after a retry", len(list))
	}
	if _, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "inspect", DesktopWorkerID: saved.WorkerID}); err == nil {
		t.Fatal("an unreachable desktop answered")
	}
	if got := f.savedState(saved.WorkerID); got != ops.RDPDesktopUnreachable {
		t.Fatalf("state %q", got)
	}
	if connects.Load() != 0 || len(f.entries()) != 0 {
		t.Fatal("a save or an unreachable review attempted a connection with a credential")
	}
	// First contact with a reachable server needs the certificate review.
	f.inspect = func(context.Context, string, string) (rdpclient.Peer, error) { return f.peer, nil }
	if _, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "inspect", DesktopWorkerID: saved.WorkerID}); err != nil {
		t.Fatal(err)
	}
	if got := f.savedState(saved.WorkerID); got != ops.RDPDesktopReviewCertificate || connects.Load() != 0 {
		t.Fatalf("first contact state %q", got)
	}
	audits, err := f.db.ListAudit(ctx, store.AuditQuery{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	saves := 0
	for _, a := range audits {
		if a.Action == "rdp.save" && a.Target == saved.WorkerID {
			saves++
		}
	}
	if saves != 1 {
		t.Fatalf("%d save audit rows", saves)
	}
}

func TestRDPDesktopWorkerLiveSaveIsOneAction(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	d := f.login(f.review("trust_required"))
	p := f.last
	w := f.sourceWorker()
	f.delegate(d, w, "control", true)
	key := ops.NewUUIDv7()
	res, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "save", DesktopID: d.id, SaveKey: key})
	if err != nil || res.Saved == nil || res.Desktop == nil {
		t.Fatalf("live save: %v", err)
	}
	if f.last != p {
		t.Fatal("live save opened another connection")
	}
	if res.Saved.Username != "fixture" || res.Saved.State != ops.RDPDesktopOnline || res.Saved.DesktopID != res.Desktop.DesktopID || res.Desktop.WorkerID != res.Saved.WorkerID {
		t.Fatalf("saved %+v desktop %+v", res.Saved, res.Desktop)
	}
	n := f.lookup(res.Desktop.DesktopID)
	if n == nil || n.id == d.id || f.lookup(d.id) != nil || n.process != d.process {
		t.Fatal("the live desktop was not promoted under a fresh lease ID")
	}
	// The ad-hoc share did not carry over; the owner keeps the desktop.
	if _, err := f.observe(ctx, w, ops.RDPObserveArgs{DesktopID: n.id}); err == nil {
		t.Fatal("a live share carried over to the saved desktop")
	}
	if v, err := f.observe(ctx, rdpActor{owner: f.owner}, ops.RDPObserveArgs{DesktopID: n.id}); err != nil || v.DesktopID != n.id {
		t.Fatalf("owner observation after promotion: %v", err)
	}
	// A retried save with the same key after a lost answer returns the same Worker.
	again, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "save", DesktopID: d.id, SaveKey: key})
	if err != nil || again.Saved.WorkerID != res.Saved.WorkerID {
		t.Fatalf("retried live save: %v", err)
	}
	// The lease belongs to the saved desktop: the browser sign-in may end.
	if err := f.grantTo(res.Saved.WorkerID, w, "view", false, false); err != nil {
		t.Fatal(err)
	}
	f.sql("DELETE FROM sessions WHERE id=?", f.owner.session)
	if !f.current(ctx, n) {
		t.Fatal("the saved desktop ended with the browser sign-in")
	}
	if _, err := f.observe(ctx, w, ops.RDPObserveArgs{DesktopID: n.id}); err != nil {
		t.Fatalf("granted Worker lost the desktop with the owner's browser: %v", err)
	}
	if _, err := f.observe(ctx, rdpActor{owner: f.owner}, ops.RDPObserveArgs{DesktopID: n.id}); err == nil {
		t.Fatal("an ended browser session still used the desktop")
	}
}

func TestRDPDesktopWorkersRunInParallel(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	d1 := f.saveDesktop("127.0.0.1:3391")
	d2 := f.saveDesktop("127.0.0.1:3392")
	l1 := f.signIn(d1.WorkerID)
	p1 := f.last
	l2 := f.signIn(d2.WorkerID)
	p2 := f.last
	w1, w2 := f.sourceWorker(), f.sourceWorker()
	for _, g := range []struct {
		id string
		w  rdpActor
	}{{d1.WorkerID, w1}, {d2.WorkerID, w2}} {
		if err := f.grantTo(g.id, g.w, "control", false, false); err != nil {
			t.Fatal(err)
		}
	}
	// Each source Worker discovers only its own desktop, with the Worker it belongs to.
	for _, c := range []struct {
		w    rdpActor
		want string
	}{{w1, d1.WorkerName}, {w2, d2.WorkerName}} {
		list, err := f.list(ctx, c.w)
		if err != nil || len(list.Desktops) != 1 || list.Desktops[0].WorkerName != c.want || list.Saved != nil {
			t.Fatalf("worker list %+v: %v", list, err)
		}
	}
	var wg sync.WaitGroup
	errs := make(chan error, 40)
	for i := range 10 {
		for _, c := range []struct {
			w rdpActor
			d *rdpLease
		}{{w1, l1}, {w2, l2}} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := f.observe(ctx, c.w, ops.RDPObserveArgs{DesktopID: c.d.id}); err != nil {
					errs <- err
					return
				}
				// One writer per desktop: no other principal holds its lane.
				res, err := f.input(c.w, c.d, 100+i)
				if err != nil || res.Outcome != ops.OutcomeDelivered {
					errs <- errors.Join(err, errors.New("input "+res.Reason))
				}
			}()
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if len(p1.writes) != 10 || len(p2.writes) != 10 {
		t.Fatalf("writes crossed desktops: %d and %d", len(p1.writes), len(p2.writes))
	}
	// Neither Worker can reach the other's desktop.
	if _, err := f.observe(ctx, w1, ops.RDPObserveArgs{DesktopID: l2.id}); err == nil {
		t.Fatal("a Worker observed a desktop it has no grant for")
	}
	// One source Worker drives two desktops at once.
	if err := f.grantTo(d2.WorkerID, w1, "control", false, false); err != nil {
		t.Fatal(err)
	}
	// After the writer hold of the concurrent round.
	base := time.Now().Add(3 * time.Second)
	f.now = func() time.Time { return base }
	var both sync.WaitGroup
	for _, d := range []*rdpLease{l1, l2} {
		both.Add(1)
		go func() {
			defer both.Done()
			if res, err := f.input(w1, d, 7); err != nil || res.Outcome != ops.OutcomeDelivered {
				t.Errorf("one source on two desktops: %v %s", err, res.Reason)
			}
		}()
	}
	both.Wait()
	// Two distinct source Workers on one desktop take turns.
	if res, _ := f.input(w2, l2, 9); res.Reason != "writer_busy" {
		t.Fatalf("second writer was not held off: %+v", res)
	}
	base = base.Add(3 * time.Second)
	if res, err := f.input(w2, l2, 9); err != nil || res.Outcome != ops.OutcomeDelivered {
		t.Fatalf("second writer did not get its turn: %v", err)
	}
}

func TestRDPDesktopGrantRevocationDrainsPendingWork(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	src := f.saveDesktop("127.0.0.1:3393")
	dst := f.saveDesktop("127.0.0.1:3394")
	other := f.saveDesktop("127.0.0.1:3395")
	ls := f.signIn(src.WorkerID)
	ps := f.last
	ld := f.signIn(dst.WorkerID)
	pd := f.last
	lo := f.signIn(other.WorkerID)
	w := f.sourceWorker()
	grant := func(id, access string, read, write bool) {
		t.Helper()
		if err := f.grantTo(id, w, access, read, write); err != nil {
			t.Fatal(err)
		}
	}
	grant(src.WorkerID, "view", true, false)
	grant(dst.WorkerID, "control", false, true)
	grant(other.WorkerID, "control", false, false)
	// A long poll admitted under the grant does not return pixels after a
	// revoke and regrant.
	ps.reading = func() { grant(src.WorkerID, "view", true, false) }
	if v, err := f.observe(ctx, w, ops.RDPObserveArgs{DesktopID: ls.id}); err == nil || v.Image != "" {
		t.Fatal("an observation admitted under the old grant was released")
	}
	ps.reading = nil
	// A pending clipboard copy: the source grant changes during the read.
	pd.clip = "unchanged"
	ps.reading = func() { grant(src.WorkerID, "view", true, false) }
	copyArgs := func() *ops.RDPClipboardCopyArgs {
		return &ops.RDPClipboardCopyArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, DesktopID: ls.id, ToDesktopID: ld.id}
	}
	a := copyArgs()
	if _, err := f.write(ctx, w, ops.OpRDPClipboardCopy, ld.id, a.RequestID, a); err == nil || pd.clip != "unchanged" {
		t.Fatal("a copy crossed a change of its source grant")
	}
	// The destination grant is revoked while the source is read. The
	// revocation runs beside the copy: it commits, then waits for the
	// copy's effect lane.
	revoking := make(chan error, 1)
	ps.reading = func() {
		go func() { revoking <- f.grantTo(dst.WorkerID, w, "remove", false, false) }()
		for range 200 {
			if _, err := f.db.CurrentRDPDesktopGrant(ctx, dst.WorkerID, w.worker); err != nil {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Error("the revocation did not commit")
	}
	a = copyArgs()
	if _, err := f.write(ctx, w, ops.OpRDPClipboardCopy, ld.id, a.RequestID, a); err == nil || pd.clip != "unchanged" {
		t.Fatal("a copy reached a destination whose grant was revoked")
	}
	if err := <-revoking; err != nil {
		t.Fatal(err)
	}
	ps.reading = nil
	grant(dst.WorkerID, "control", false, true)
	// An admitted copy holds the source barrier: a revocation returns only
	// after it finished.
	pd.offering = func() {
		if ls.offers.TryLock() {
			ls.offers.Unlock()
			t.Error("a revocation could pass an admitted transfer")
		}
	}
	a = copyArgs()
	if res, err := f.write(ctx, w, ops.OpRDPClipboardCopy, ld.id, a.RequestID, a); err != nil || res.Outcome != ops.OutcomeDelivered || pd.clip != ps.clip {
		t.Fatalf("authorized copy: %v", err)
	}
	pd.offering = nil
	// A queued write waits for the lane; it is refused after the revoke.
	ld.lane <- struct{}{}
	queued := make(chan error, 1)
	go func() {
		in := &ops.RDPInputArgs{DesktopID: ld.id, WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, Layout: 1, Kind: "key", Key: "KeyA"}
		_, err := f.write(ctx, w, ops.OpRDPInput, ld.id, in.RequestID, in)
		queued <- err
	}()
	time.Sleep(50 * time.Millisecond)
	revoked := make(chan error, 1)
	go func() { revoked <- f.grantTo(dst.WorkerID, w, "remove", false, false) }()
	time.Sleep(50 * time.Millisecond)
	before := len(pd.writes)
	<-ld.lane
	if err := <-revoked; err != nil {
		t.Fatal(err)
	}
	if err := <-queued; err == nil || len(pd.writes) != before {
		t.Fatal("a write queued under a revoked grant was delivered")
	}
	// The next call is refused; the other desktop keeps working, no reconnect.
	if _, err := f.observe(ctx, w, ops.RDPObserveArgs{DesktopID: ld.id}); err == nil {
		t.Fatal("revoked grant still observes")
	}
	if res, err := f.input(w, lo, 5); err != nil || res.Outcome != ops.OutcomeDelivered || f.lookup(lo.id) != lo {
		t.Fatalf("an unrelated desktop was affected: %v", err)
	}
	// A grant survives a reconnect of its desktop.
	grant(dst.WorkerID, "view", false, false)
	again := f.signIn(dst.WorkerID)
	if f.lookup(ld.id) != nil || again.id == ld.id {
		t.Fatal("a new sign-in kept the old lease")
	}
	if _, err := f.observe(ctx, w, ops.RDPObserveArgs{DesktopID: again.id}); err != nil {
		t.Fatalf("grant lost on reconnect: %v", err)
	}
	rows, err := f.db.ListAudit(ctx, store.AuditQuery{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(rows)
	if strings.Contains(string(raw), "private-clipboard") || strings.Contains(string(raw), "fixture-password") || !strings.Contains(string(raw), "rdp.revoke") {
		t.Fatal("desktop audit carries content or lacks revocations")
	}
}

func TestRDPDesktopClipboardNeedsItsOwnGrant(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	s := f.saveDesktop("127.0.0.1:3396")
	l := f.signIn(s.WorkerID)
	w := f.sourceWorker()
	set := func() error {
		a := &ops.RDPClipboardSetArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, DesktopID: l.id, Text: "agent text"}
		_, err := f.write(ctx, w, ops.OpRDPClipboardSet, l.id, a.RequestID, a)
		return err
	}
	if err := f.grantTo(s.WorkerID, w, "view", false, true); err == nil {
		t.Fatal("clipboard write without control")
	}
	if err := f.grantTo(s.WorkerID, w, "control", false, false); err != nil {
		t.Fatal(err)
	}
	if res, err := f.input(w, l, 1); err != nil || res.Outcome != ops.OutcomeDelivered {
		t.Fatal("control without clipboard cannot type")
	}
	if text, err := f.clipboard(ctx, w, l.id); err == nil || text != "" {
		t.Fatal("control disclosed the clipboard")
	}
	if set() == nil {
		t.Fatal("control offered clipboard text")
	}
	if err := f.grantTo(s.WorkerID, w, "view", true, false); err != nil {
		t.Fatal(err)
	}
	if text, err := f.clipboard(ctx, w, l.id); err != nil || text != "private-clipboard" {
		t.Fatal("clipboard read grant failed")
	}
	if set() == nil {
		t.Fatal("read-only clipboard grant wrote")
	}
	if err := f.grantTo(s.WorkerID, w, "control", false, true); err != nil {
		t.Fatal(err)
	}
	if set() != nil {
		t.Fatal("clipboard write grant failed")
	}
	if _, err := f.clipboard(ctx, w, l.id); err == nil {
		t.Fatal("write-only grant read the clipboard")
	}
}

func TestRDPDesktopLifecycleAndAuthorityFences(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	s := f.saveDesktop("127.0.0.1:3397")
	// Delete during an opening attempt leaves no lease and releases no password.
	res, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "inspect", DesktopWorkerID: s.WorkerID})
	if err != nil {
		t.Fatal(err)
	}
	started, resume := make(chan struct{}), make(chan struct{})
	released := make(chan bool, 1)
	connect := f.connect
	f.connect = func(ctx context.Context, id string, cfg rdpclient.Config) (rdpProcess, error) {
		close(started)
		<-resume
		v, err := cfg.PasswordPrompt()
		released <- err == nil && v != ""
		return nil, desktop.Failure("disconnected")
	}
	opened := make(chan error, 1)
	go func() {
		_, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "connect", DesktopWorkerID: s.WorkerID, Address: res.Peer.Address, Password: "fixture-password",
			Challenge: res.Peer.Challenge, Fingerprint: res.Peer.Fingerprint, Confirm: true})
		opened <- err
	}()
	<-started
	if _, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "delete", DesktopWorkerID: s.WorkerID}); err != nil {
		t.Fatal(err)
	}
	close(resume)
	if <-released || <-opened == nil || len(f.entries()) != 0 {
		t.Fatal("a deleted desktop released a password or got a lease")
	}
	if f.savedState(s.WorkerID) != "missing" {
		t.Fatal("deleted desktop still listed")
	}
	f.connect = connect
	// Pause retires the lease; a second sign-in attempt at the same time is busy.
	s = f.saveDesktop("127.0.0.1:3398")
	l := f.signIn(s.WorkerID)
	if _, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "pause", DesktopWorkerID: s.WorkerID}); err != nil {
		t.Fatal(err)
	}
	if f.lookup(l.id) != nil || f.savedState(s.WorkerID) != ops.RDPDesktopOffline {
		t.Fatal("pause left the lease")
	}
	// A demoted owner (admin role removed, user role kept) loses the lease.
	l = f.signIn(s.WorkerID)
	w := f.sourceWorker()
	if err := f.grantTo(s.WorkerID, w, "view", false, false); err != nil {
		t.Fatal(err)
	}
	f.sql("INSERT INTO user_roles(user_id,role,source) VALUES (?,'user','local')", f.owner.user)
	f.sql("DELETE FROM user_roles WHERE user_id=? AND role='admin'", f.owner.user)
	if _, err := f.observe(ctx, w, ops.RDPObserveArgs{DesktopID: l.id}); err == nil {
		t.Fatal("a demoted owner's desktop still served a Worker")
	}
	if f.current(ctx, l) {
		t.Fatal("the lease outlived its owner's administrator role")
	}
	f.sql("INSERT INTO user_roles(user_id,role,source) VALUES (?,'admin','local')", f.owner.user)
	if f.current(ctx, l) {
		t.Fatal("re-promotion revived the old lease")
	}
	if _, err := f.manage(ctx, rdpOwner{user: store.NewID(), session: store.NewID()}, ops.RDPManageArgs{Action: "delete", DesktopWorkerID: s.WorkerID}); err == nil {
		t.Fatal("a foreign caller deleted the desktop")
	}
	// Hub restart: nothing reopens, the desktop needs a sign-in.
	f.signIn(s.WorkerID)
	var connects atomic.Int32
	restarted := newRDPBroker(f.db, audit.New(f.db), slog.Default())
	restarted.connect = func(context.Context, string, rdpclient.Config) (rdpProcess, error) {
		connects.Add(1)
		return nil, errors.New("no reconnect expected")
	}
	restarted.start()
	defer restarted.stop()
	list, err := restarted.savedList(ctx, f.owner)
	if err != nil || len(list) != 1 || list[0].State != ops.RDPDesktopSignInNeeded || list[0].DesktopID != "" {
		t.Fatalf("after restart %+v: %v", list, err)
	}
	if len(restarted.entries()) != 0 || connects.Load() != 0 {
		t.Fatal("a restart reopened a desktop")
	}
}

func TestRDPDesktopManagementRefusesOtherAuthorities(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	s := f.saveDesktop("127.0.0.1:3399")
	w := f.sourceWorker()
	// A desktop is never a grant source, and a Worker never manages.
	if _, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "grant", DesktopWorkerID: s.WorkerID, WorkerID: s.WorkerID, Access: "view"}); err == nil {
		t.Fatal("a desktop became a grant source")
	}
	if _, err := f.perform(ctx, w, ops.OpRDPManage, &ops.RDPManageArgs{Action: "grant", DesktopWorkerID: s.WorkerID, WorkerID: w.worker, Access: "view"}); err == nil {
		t.Fatal("a Worker managed a saved desktop")
	}
	// A foreign administrator with a current session.
	other := rdpOwner{user: store.NewID(), session: store.NewID()}
	f.sql("INSERT INTO users (id,username,created_at,updated_at) VALUES (?,'second-admin',1,1)", other.user)
	f.sql("INSERT INTO user_roles(user_id,role,source) VALUES (?,'admin','local')", other.user)
	f.sql("INSERT INTO sessions(id,token_hash,user_id,credential_version,created_at,expires_at) VALUES (?,'second',?,1,?,?)", other.session, other.user, time.Now().UnixMilli(), time.Now().Add(time.Hour).UnixMilli())
	for _, a := range []ops.RDPManageArgs{
		{Action: "grant", DesktopWorkerID: s.WorkerID, WorkerID: w.worker, Access: "control"},
		{Action: "pause", DesktopWorkerID: s.WorkerID},
		{Action: "delete", DesktopWorkerID: s.WorkerID},
		{Action: "inspect", DesktopWorkerID: s.WorkerID},
	} {
		if _, err := f.manage(ctx, other, a); err == nil {
			t.Fatalf("a foreign administrator ran %s", a.Action)
		} else if e, ok := err.(*proto.Error); !ok || e.Code != proto.CodeNotFound && e.Code != proto.CodeForbidden {
			t.Fatalf("%s refused with %v", a.Action, err)
		}
	}
	if list, err := f.list(ctx, rdpActor{owner: other}); err != nil || len(list.Saved) != 0 {
		t.Fatal("another administrator sees the desktop")
	}
	// An act-as browser session of the owner manages nothing.
	f.sql("INSERT INTO act_as_sessions(session_id,actor_id,target_id,started_at,expires_at) VALUES (?,?,?,?,?)", f.owner.session, f.owner.user, other.user, time.Now().UnixMilli(), time.Now().Add(time.Hour).UnixMilli())
	if _, err := f.manage(ctx, f.owner, ops.RDPManageArgs{Action: "grant", DesktopWorkerID: s.WorkerID, WorkerID: w.worker, Access: "control"}); err == nil {
		t.Fatal("an act-as session widened desktop access")
	}
}
