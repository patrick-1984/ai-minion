package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/desktop"
	"github.com/patrick-1984/ai-minion/internal/desktop/rdpclient"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

type deskFixture struct {
	*rdpBroker
	t     *testing.T
	owner rdpOwner
	peer  rdpclient.Peer
	last  *fakeDesktop
}

type fakeDesktop struct {
	id        string
	info      desktop.Info
	done      chan struct{}
	once      sync.Once
	reading   func()
	offering  func()
	writes    []ops.RDPInputArgs
	clip      string
	uncertain bool
}

func (p *fakeDesktop) Info() desktop.Info    { return p.info }
func (p *fakeDesktop) Done() <-chan struct{} { return p.done }
func (p *fakeDesktop) Close()                { p.once.Do(func() { close(p.done) }) }
func (p *fakeDesktop) Observe(_ context.Context, a ops.RDPObserveArgs) (ops.RDPObserveResult, error) {
	// The real child and canvas refuse any other desktop ID.
	if a.DesktopID != p.id {
		return ops.RDPObserveResult{}, desktop.Failure("disconnected")
	}
	if p.reading != nil {
		p.reading()
	}
	return ops.RDPObserveResult{DesktopID: p.id, Layout: p.info.Layout, Image: "private-pixels"}, nil
}
func (p *fakeDesktop) ReadClipboard(context.Context) (string, error) {
	if p.reading != nil {
		p.reading()
	}
	return p.clip, nil
}
func (p *fakeDesktop) WriteClipboard(_ context.Context, a ops.RDPClipboardSetArgs) ops.WriteResult {
	if a.DesktopID != p.id {
		return ops.WriteResult{Outcome: ops.OutcomeFailedNotSent, Reason: "input_invalid"}
	}
	if p.offering != nil {
		p.offering()
	}
	p.clip = a.Text
	return ops.WriteResult{Outcome: ops.OutcomeDelivered}
}
func (p *fakeDesktop) Input(_ context.Context, a ops.RDPInputArgs) ops.WriteResult {
	if a.DesktopID != p.id {
		return ops.WriteResult{Outcome: ops.OutcomeFailedNotSent, Reason: "input_invalid"}
	}
	p.writes = append(p.writes, a)
	if p.uncertain {
		return ops.WriteResult{Outcome: ops.OutcomeUnknown, Reason: "connection_lost"}
	}
	return ops.WriteResult{Outcome: ops.OutcomeDelivered}
}

func (f *deskFixture) sql(stmt string, args ...any) {
	f.t.Helper()
	if _, err := f.db.DB().Exec(stmt, args...); err != nil {
		f.t.Fatal(err)
	}
}

func newDeskFixture(t *testing.T) *deskFixture {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &deskFixture{rdpBroker: newRDPBroker(st, audit.New(st), slog.Default()), t: t,
		owner: rdpOwner{user: store.NewID(), session: store.NewID()},
		peer:  rdpclient.Peer{Fingerprint: strings.Repeat("a", 64), Security: "nla", Problem: "self_signed", SelfSigned: true}}
	f.sql("INSERT INTO users (id,username,created_at,updated_at) VALUES (?,'operator',1,1)", f.owner.user)
	f.sql("INSERT INTO user_roles(user_id,role,source) VALUES (?,'admin','local')", f.owner.user)
	f.sql("INSERT INTO sessions(id,token_hash,user_id,credential_version,created_at,expires_at) VALUES (?,'fixture',?,1,?,?)", f.owner.session, f.owner.user, time.Now().UnixMilli(), time.Now().Add(time.Hour).UnixMilli())
	f.inspect = func(_ context.Context, address, route string) (rdpclient.Peer, error) {
		if route != address {
			return rdpclient.Peer{}, errors.New("route changed")
		}
		return f.peer, nil
	}
	f.connect = func(_ context.Context, id string, cfg rdpclient.Config) (rdpProcess, error) {
		if cfg.Password != "" || cfg.PasswordPrompt == nil || cfg.Fingerprint != f.peer.Fingerprint || cfg.DialAddress != cfg.Address || !cfg.RequireNLA {
			return nil, errors.New("invalid bound credential request")
		}
		password, err := cfg.PasswordPrompt()
		if err != nil || password != "fixture-password" {
			return nil, errors.New("missing login")
		}
		if _, err = cfg.PasswordPrompt(); err == nil {
			return nil, errors.New("second credential release")
		}
		f.last = &fakeDesktop{id: id, done: make(chan struct{}), info: desktop.Info{Layout: 1, Width: 800, Height: 600, State: rdpclient.State{Security: "nla", Authenticated: true, Clipboard: true}}, clip: "private-clipboard"}
		return f.last, nil
	}
	t.Cleanup(func() {
		f.cancel()
		for _, d := range f.entries() {
			f.retire(d)
		}
		_ = st.Close()
	})
	return f
}

func (f *deskFixture) review(state string) ops.RDPManageArgs {
	f.t.Helper()
	res, err := f.manage(f.t.Context(), f.owner, ops.RDPManageArgs{Action: "inspect", Address: "127.0.0.1"})
	if err != nil || res.State != state || res.Peer == nil {
		f.t.Fatalf("inspect got %q, want %q: %v", res.State, state, err)
	}
	return ops.RDPManageArgs{Action: "connect", Address: res.Peer.Address, Username: "fixture", Password: "fixture-password", Challenge: res.Peer.Challenge, Fingerprint: res.Peer.Fingerprint, Confirm: state != "ready"}
}
func (f *deskFixture) login(a ops.RDPManageArgs) *rdpLease {
	f.t.Helper()
	res, err := f.perform(f.t.Context(), rdpActor{owner: f.owner}, ops.OpRDPManage, &a)
	if err != nil || a.Password != "" {
		f.t.Fatalf("opening a desktop: %v", err)
	}
	d := f.lookup(res.(ops.RDPManageResult).Desktop.DesktopID)
	if d == nil {
		f.t.Fatal("no live desktop")
	}
	return d
}

func (f *deskFixture) worker() rdpActor {
	f.t.Helper()
	owner := (&dashHub{t: f.t, st: f.db}).user("worker-owner")
	id := (&dashHub{t: f.t, st: f.db}).enrol("operator-worker", owner, store.WorkerKindPrivate)
	row, err := f.db.RDPWorker(f.t.Context(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return rdpActor{worker: id, enrollment: row}
}

func (f *deskFixture) delegate(d *rdpLease, a rdpActor, access string, clipboard bool) {
	f.t.Helper()
	_, err := f.manage(f.t.Context(), f.owner, ops.RDPManageArgs{Action: "share", DesktopID: d.id, WorkerID: a.worker, Access: access, Clipboard: clipboard})
	if err != nil {
		f.t.Fatal(err)
	}
}

func TestRDPEndpointAndLogin(t *testing.T) {
	for input, want := range map[string]string{
		"Desktop.Test.": "desktop.test:3389", " Example.Test:03389 ": "example.test:3389", "[::1]:3393": "[::1]:3393", "::1": "[::1]:3389", "::ffff:127.0.0.1": "127.0.0.1:3389",
	} {
		if got, err := rdpEndpoint(input); err != nil || got != want {
			t.Errorf("%q => %q, %v", input, got, err)
		}
	}
	for _, input := range []string{"", "host:0", "host:65536", "https://host", "user@host", "host/path", "[host]:123", "169.254.1.1", "0.0.0.0", "ff02::1", "[fe80::a%eth0]:3389", "bad..test", "-bad.test", "test\nname"} {
		if got, err := rdpEndpoint(input); err == nil {
			t.Errorf("accepted %q as %q", input, got)
		}
	}
	if d, u, err := rdpLogin(ops.RDPManageArgs{Username: "ACME\\fixture"}); err != nil || d != "ACME" || u != "fixture" {
		t.Error("domain was lost")
	}
	if _, _, err := rdpLogin(ops.RDPManageArgs{Username: "ACME\\fixture", Domain: "other"}); err == nil {
		t.Error("accepted competing domains")
	}
}

func TestRDPPinConfirmationRotationAndExpiry(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	a := f.review("trust_required")
	b := f.review("trust_required")
	a.Confirm = false
	if _, err := f.open(ctx, f.owner, a); err == nil || f.last != nil {
		t.Fatal("connected without explicit trust")
	}
	a.Confirm = true
	if _, err := f.open(ctx, rdpOwner{f.owner.user, store.NewID()}, a); err == nil {
		t.Fatal("challenge transferred between browser sessions")
	}
	d := f.login(a)
	for _, stale := range []ops.RDPManageArgs{a, b} {
		if _, err := f.open(ctx, f.owner, stale); err == nil {
			t.Error("reused a stale challenge")
		}
	}
	f.peer.Problem = "expired"
	next := f.login(f.review("ready"))
	if next.pinRevision != d.pinRevision {
		t.Fatal("exact trust unexpectedly rotated")
	}
	f.peer.Security = "tls"
	if _, err := f.preview(ctx, f.owner, a.Address); err == nil {
		t.Fatal("downgraded from NLA")
	}
	f.peer.Security = "nla"
	f.peer.Verified, f.peer.Fingerprint = true, strings.Repeat("b", 64)
	change := f.review("certificate_changed")
	change.Confirm = false
	if _, err := f.open(ctx, f.owner, change); err == nil {
		t.Fatal("PKI bypassed a changed fingerprint")
	}
	change.Confirm = true
	f.login(change)
	if f.lookup(d.id) != nil || f.lookup(next.id) != nil {
		t.Fatal("old connection survived replacement")
	}
	stale := f.review("ready")
	f.now = func() time.Time { return time.Now().Add(rdpReviewTime + time.Second) }
	if _, err := f.open(ctx, f.owner, stale); err == nil {
		t.Fatal("stale pin review")
	}
	if _, err := f.forget(ctx, f.owner, a); err == nil {
		t.Fatal("old fingerprint deleted new trust")
	}
	if _, err := f.forget(ctx, f.owner, change); err != nil || len(f.entries()) != 0 {
		t.Fatal("forget left access")
	}
	if pins, err := f.db.RDPPins(ctx, f.owner.user); err != nil || len(pins) != 0 {
		t.Fatal("trust retained after removal")
	}
}

func TestRDPRevokeBeforePasswordRelease(t *testing.T) {
	for _, mode := range []string{"trust", "sign-out"} {
		t.Run(mode, func(t *testing.T) {
			f := newDeskFixture(t)
			a := f.review("trust_required")
			started := make(chan struct{})
			resume := make(chan struct{})
			released := make(chan bool, 1)
			f.connect = func(ctx context.Context, _ string, cfg rdpclient.Config) (rdpProcess, error) {
				close(started)
				<-resume
				v, err := cfg.PasswordPrompt()
				released <- err == nil || v != "" || mode == "trust" && ctx.Err() == nil
				return nil, desktop.Failure("disconnected")
			}
			done := make(chan error, 1)
			go func() { _, err := f.open(t.Context(), f.owner, a); done <- err }()
			select {
			case <-started:
			case err := <-done:
				t.Fatalf("failed before handshake: %v", err)
			}
			if mode == "trust" {
				if _, err := f.forget(t.Context(), f.owner, a); err != nil {
					t.Error(err)
				}
			} else {
				f.sql("DELETE FROM sessions WHERE id=?", f.owner.session)
			}
			close(resume)
			if <-released || <-done == nil || len(f.entries()) > 0 {
				t.Fatal("revoked login released a password or opened a desktop")
			}
		})
	}
}

func TestRDPContentRechecksAuthority(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	d := f.login(f.review("trust_required"))
	p := f.last
	w := f.worker()
	obs := ops.RDPObserveArgs{DesktopID: d.id}
	if _, err := f.observe(ctx, w, obs); err == nil {
		t.Fatal("unshared observation")
	}
	f.delegate(d, w, "view", false)
	if _, err := f.clipboard(ctx, w, d.id); err == nil {
		t.Fatal("implicit clipboard grant")
	}
	p.reading = func() { f.delegate(d, w, "remove", false); f.delegate(d, w, "view", true) }
	if v, err := f.observe(ctx, w, obs); err == nil || v.Image != "" {
		t.Fatal("old reply released to a new grant")
	}
	p.reading = func() { f.sql("UPDATE users SET active=0 WHERE id=?", w.enrollment.Owner) }
	if text, err := f.clipboard(ctx, w, d.id); err == nil || text != "" {
		t.Fatal("disabled principal received data")
	}
	f.sql("UPDATE users SET active=1 WHERE id=?", w.enrollment.Owner)
	current, err := f.db.RDPWorker(ctx, w.worker)
	if err != nil || current.Epoch == w.enrollment.Epoch {
		t.Fatal("previous authorization returned")
	}
	w.enrollment = current
	if _, ok := f.allowed(ctx, d, w); ok {
		t.Fatal("reactivation revived an expired grant")
	}
	f.delegate(d, w, "view", true)
	f.sql("UPDATE workers SET owner_id=? WHERE id=?", f.owner.user, w.worker)
	f.sql("UPDATE workers SET owner_id=? WHERE id=?", w.enrollment.Owner, w.worker)
	w.enrollment, err = f.db.RDPWorker(ctx, w.worker)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.allowed(ctx, d, w); ok {
		t.Fatal("reassignment revived an old grant")
	}
	p.reading = func() { f.sql("UPDATE sessions SET expires_at=1 WHERE id=?", f.owner.session) }
	if v, err := f.observe(ctx, rdpActor{owner: f.owner}, obs); err == nil || v.Image != "" {
		t.Fatal("expired owner request returned private pixels")
	}
}

func TestRDPDirectClipboardAndReceiptBoundaries(t *testing.T) {
	f := newDeskFixture(t)
	ctx := t.Context()
	src := f.login(f.review("trust_required"))
	source := f.last
	dst := f.login(f.review("ready"))
	dest := f.last
	dest.clip = "unchanged"
	w := f.worker()
	f.delegate(src, w, "view", true)
	f.delegate(dst, w, "control", true)
	a := &ops.RDPClipboardCopyArgs{WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, DesktopID: src.id, ToDesktopID: dst.id}
	do := func() (ops.WriteResult, error) {
		return f.write(ctx, w, ops.OpRDPClipboardCopy, dst.id, a.RequestID, a)
	}
	source.reading = func() { f.delegate(src, w, "remove", false) }
	if _, err := do(); err == nil || dest.clip != "unchanged" {
		t.Fatal("transferred after source revocation")
	}
	source.reading = nil
	f.delegate(src, w, "view", true)
	sent := false
	dest.offering = func() {
		sent = true
		if src.offers.TryLock() {
			src.offers.Unlock()
			t.Fatal("source revocation could return during the destination offer")
		}
	}
	if res, err := do(); err != nil || res.Outcome != ops.OutcomeDelivered || dest.clip != source.clip {
		t.Fatal("authorized copy failed")
	}
	if !sent || !src.offers.TryLock() {
		t.Fatal("source transfer barrier did not drain")
	}
	src.offers.Unlock()
	dest.offering = nil
	source.clip = "different"
	if res, err := do(); err != nil || res.Outcome != ops.OutcomeDelivered || dest.clip == source.clip {
		t.Fatal("replayed completed copy")
	}
	a.DesktopID = ops.NewUUIDv7()
	if _, err := do(); err == nil {
		t.Fatal("same request ID accepted for different intent")
	}
	a.DesktopID = src.id
	if _, err := f.write(ctx, rdpActor{owner: f.owner}, ops.OpRDPClipboardCopy, dst.id, a.RequestID, a); err == nil {
		t.Fatal("replay crossed principals")
	}
	if _, err := f.clipboard(ctx, w, dst.id); err != nil {
		t.Fatal(err)
	}
	rows, err := f.db.ListAudit(ctx, store.AuditQuery{Limit: 100})
	events, _ := json.Marshal(rows)
	if err != nil || len(rows) == 0 || strings.Contains(string(events), "private-clipboard") || strings.Contains(string(events), "fixture-password") {
		t.Fatal("invalid audit boundary")
	}
}

func TestRDPDragReleaseAndWriterHandoff(t *testing.T) {
	f := newDeskFixture(t)
	base := time.Now()
	f.now = func() time.Time { return base }
	d := f.login(f.review("trust_required"))
	p := f.last
	w := f.worker()
	owner := rdpActor{owner: f.owner}
	f.delegate(d, w, "control", false)
	write := func(a rdpActor, kind string, x int) ops.WriteResult {
		in := &ops.RDPInputArgs{DesktopID: d.id, WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, Layout: 1, Kind: kind, X: x, Y: 30}
		if kind != "move" {
			in.Button = "left"
		}
		res, err := f.write(t.Context(), a, ops.OpRDPInput, d.id, in.RequestID, in)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if write(w, "down", 10).Outcome != ops.OutcomeDelivered {
		t.Fatal("first press failed")
	}
	base = base.Add(3 * time.Second)
	if write(owner, "move", 50).Reason != "writer_busy" || len(p.writes) != 1 {
		t.Fatal("other actor inherited a held pointer")
	}
	if write(w, "move", 20).Outcome != ops.OutcomeDelivered {
		t.Fatal("lost original writer")
	}
	f.delegate(d, w, "remove", false)
	if len(p.writes) != 3 || p.writes[2].Kind != "up" || p.writes[2].X != 20 || d.drag != nil {
		t.Fatal("revocation stranded a drag")
	}
	if write(owner, "down", 60).Outcome != ops.OutcomeDelivered {
		t.Fatal("could not take over a released pointer")
	}
	base = base.Add(dragTimeout + time.Second)
	f.checkDrag(d)
	if len(p.writes) != 5 || p.writes[4].Kind != "up" || p.writes[4].X != 60 {
		t.Fatal("expired drag lost its release")
	}
	if write(owner, "up", 65).Outcome != ops.OutcomeFailedNotSent || len(p.writes) != 5 {
		t.Fatal("late up affected another writer")
	}
	if write(owner, "down", 70).Outcome != ops.OutcomeDelivered {
		t.Fatal("second press failed")
	}
	p.info.Layout++
	f.checkDrag(d)
	if f.lookup(d.id) != nil || len(p.writes) != 6 {
		t.Fatal("uncertain drag crossed a resize")
	}
}

func TestRDPUnknownInputRetiresOnlyThatConnection(t *testing.T) {
	f := newDeskFixture(t)
	d := f.login(f.review("trust_required"))
	p := f.last
	other := f.login(f.review("ready"))
	p.uncertain = true
	a := rdpActor{owner: f.owner}
	x := ops.RDPInputArgs{DesktopID: d.id, Layout: 1, WriteArgs: ops.WriteArgs{RequestID: ops.NewUUIDv7()}, Kind: "down", Button: "left"}
	res, err := f.perform(t.Context(), a, ops.OpRDPInput, &x)
	if err != nil || res.(ops.WriteResult).Outcome != ops.OutcomeUnknown {
		t.Fatal("lost the original uncertainty")
	}
	if _, err = f.perform(t.Context(), a, ops.OpRDPInput, &x); err == nil || len(p.writes) != 1 {
		t.Fatal("uncertain press was repeated")
	}
	if _, err = f.observe(t.Context(), a, ops.RDPObserveArgs{DesktopID: other.id}); err != nil {
		t.Fatal("unrelated connection unavailable")
	}
}
