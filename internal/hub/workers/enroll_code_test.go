package workers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/ratelimit"
	"github.com/patrick-1984/ai-minion/internal/testutil/hubcert"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// codeEnrollHub is a test Hub that serves the enroll_code mode (epic E1). Its
// store records the Hub root as a sealed identity, so that a test can commit
// a rotation; alice and bob are users and root is an admin.
type codeEnrollHub struct {
	*testHub
	inv   *Invitations
	enr   *Enroller
	clock *testClock
}

func newCodeEnrollHub(t *testing.T, mutate func(*EnrollConfig)) *codeEnrollHub {
	t.Helper()
	h := newTestHub(t, nil)
	ctx := context.Background()
	fpr := h.svc.Identity().Fingerprint()
	if err := h.st.CreateSealedIdentity(ctx, store.HubIdentityRow{Pub: h.hub.RootPub(), Fingerprint: fpr.String(), CreatedAt: 1},
		bytes.Repeat([]byte{1}, 32), 1, nil); err != nil {
		t.Fatal(err)
	}
	clock := &testClock{t: time.Now().Truncate(time.Millisecond)}
	inv, err := NewInvitations(InvitationsConfig{Store: h.st, HubFingerprint: fpr, Auditor: h.audit, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	cfg := EnrollConfig{Store: h.st, HubFingerprint: fpr, Auditor: h.audit, Now: clock.Now, Logger: textLogger(h.logs)}
	if mutate != nil {
		mutate(&cfg)
	}
	enr, err := NewEnroller(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := RegisterEnroller(h.svc.Handler(), enr); err != nil {
		t.Fatal(err)
	}
	if err := RegisterCodeEnroller(h.svc.Handler(), enr); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{alice.UserID, bob.UserID, root.UserID} {
		ensureUser(t, h.st, id)
	}
	if _, err := h.st.DB().Exec(`INSERT INTO user_roles (user_id, role, source) VALUES (?, 'admin', 'local')`, root.UserID); err != nil {
		t.Fatal(err)
	}
	return &codeEnrollHub{testHub: h, inv: inv, enr: enr, clock: clock}
}

// code makes an invitation code through the service.
func (h *codeEnrollHub) code(caller InvitationCaller, a CodeCreateArgs) CodeCreated {
	h.t.Helper()
	c, err := h.inv.CreateCode(context.Background(), caller, a)
	if err != nil {
		h.t.Fatal(err)
	}
	return c
}

func (h *codeEnrollHub) row(id string) store.InvitationCodeRow {
	h.t.Helper()
	r, err := h.st.InvitationCodeByID(context.Background(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	return r
}

// noWorker fails when key has a Worker row.
func (h *codeEnrollHub) noWorker(key *identity.Key) {
	h.t.Helper()
	if w, err := h.st.WorkerByPub(context.Background(), key.Public()); !errors.Is(err, store.ErrWorkerNotFound) {
		h.t.Errorf("the key has a Worker row: %+v, %v", w, err)
	}
}

// claimsHeld is the number of codes whose exchange runs.
func (h *codeEnrollHub) claimsHeld() int {
	h.enr.codeMu.Lock()
	defer h.enr.codeMu.Unlock()
	return len(h.enr.codes)
}

// wrongCodeAudited waits for the audit event of a wrong code: it is written
// after the claim ends.
func (h *codeEnrollHub) wrongCodeAudited(t *testing.T) {
	t.Helper()
	eventually(t, "the audit event of the wrong code", func() bool {
		page, err := h.audit.List(context.Background(), audit.Filter{Action: AuditWorkerEnroll})
		return err == nil && len(page.Events) > 0
	})
}

// readRec records what the Worker reads from the Hub.
type readRec struct {
	net.Conn
	mu  sync.Mutex
	buf bytes.Buffer
}

func (c *readRec) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.mu.Lock()
	c.buf.Write(p[:n])
	c.mu.Unlock()
	return n, err
}

// handshakeFrames returns the types of the handshake frames the Worker read.
func (c *readRec) handshakeFrames(t *testing.T) []string {
	t.Helper()
	c.mu.Lock()
	r := bytes.NewReader(bytes.Clone(c.buf.Bytes()))
	c.mu.Unlock()
	var types []string
	for r.Len() > 0 {
		body, err := proto.ReadFrame(r, proto.HandshakeFrameLimit)
		if err != nil {
			t.Fatalf("the Worker read something other than handshake frames: %v", err)
		}
		ty, _ := proto.FrameType(body)
		types = append(types, ty)
	}
	return types
}

// holdConn holds the Worker's n-th write (one handshake frame each) until
// release is closed, then ends the connection: the Worker stops in the middle
// of its handshake.
type holdConn struct {
	net.Conn
	at      int
	writes  int
	held    chan struct{}
	release chan struct{}
}

func newHoldConn(at int) *holdConn {
	return &holdConn{at: at, held: make(chan struct{}), release: make(chan struct{})}
}

func (c *holdConn) Write(p []byte) (int, error) {
	c.writes++
	if c.writes == c.at {
		close(c.held)
		<-c.release
		_ = c.Close()
		return 0, net.ErrClosed
	}
	return c.Conn.Write(p)
}

// codeAttempt is what a Worker saw of one enroll_code connection.
type codeAttempt struct {
	res *transport.WorkerResult
	err error // the handshake error
	rec *readRec
	// typ and body are the Hub's answer inside the channel after a
	// successful handshake.
	typ  string
	body []byte
}

// attempt runs the Worker side of an enroll_code connection with code, and
// reads the Hub's answer when the handshake succeeded. wrap, when set, wraps
// the connection below the recorder.
func (h *codeEnrollHub) attempt(key *identity.Key, code identity.PairingCode, wrap func(net.Conn) net.Conn) codeAttempt {
	h.t.Helper()
	return h.attemptAs(key, code, nil, wrap)
}

// attemptAs is attempt with the Worker's configuration changed by mutate
// (its features and facts, for example).
func (h *codeEnrollHub) attemptAs(key *identity.Key, code identity.PairingCode, mutate func(*transport.WorkerConfig),
	wrap func(net.Conn) net.Conn,
) codeAttempt {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := transport.Dial(ctx, h.srv.URL)
	if err != nil {
		h.t.Fatal(err)
	}
	if wrap != nil {
		conn = wrap(conn)
	}
	rec := &readRec{Conn: conn}
	cfg := transport.WorkerConfig{
		Key: key, Name: "build-box", Mode: transport.ModeEnrollCode, InvitationCode: code,
		Ops: []string{"send_text"}, Timeout: 10 * time.Second,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	res, err := transport.WorkerHandshake(rec, cfg)
	a := codeAttempt{res: res, err: err, rec: rec}
	if err != nil {
		return a
	}
	h.t.Cleanup(func() { _ = res.Channel.Close() })
	_ = res.Channel.SetReadDeadline(time.Now().Add(10 * time.Second))
	body, err := proto.ReadFrame(res.Channel, proto.StreamFrameLimit)
	if err != nil {
		h.t.Fatalf("reading the answer: %v", err)
	}
	_ = res.Channel.SetReadDeadline(time.Time{})
	a.typ, _ = proto.FrameType(body)
	a.body = body
	return a
}

func (a codeAttempt) welcome(t *testing.T) Welcome {
	t.Helper()
	var w Welcome
	if a.err != nil || a.typ != proto.TypeWelcome || json.Unmarshal(a.body, &w) != nil {
		t.Fatalf("not a welcome: err=%v answer=%s", a.err, a.body)
	}
	return w
}

// refusedBeforeKeyWork fails unless the Hub answered the hello with one error
// frame of the given code and sent nothing else: no hello, no key agreement,
// no signature.
func (a codeAttempt) refusedBeforeKeyWork(t *testing.T, want proto.Code) {
	t.Helper()
	if a.err == nil {
		t.Fatalf("the handshake succeeded, want %s before any key work (answer %s)", want, a.body)
	}
	if got := proto.CodeOf(a.err); got != want {
		t.Fatalf("handshake error %v (code %s), want %s", a.err, got, want)
	}
	if frames := a.rec.handshakeFrames(t); len(frames) != 1 || frames[0] != proto.TypeError {
		t.Fatalf("the Worker read %v, want only one error frame", frames)
	}
}

// refusedInside fails unless the handshake succeeded and the Hub answered
// inside the channel with an error of the given code.
func (a codeAttempt) refusedInside(t *testing.T, want proto.Code) {
	t.Helper()
	var f proto.ErrorFrame
	if a.err != nil || a.typ != proto.TypeError || json.Unmarshal(a.body, &f) != nil || f.Code != want {
		t.Fatalf("answer err=%v %s, want the error %s inside the channel", a.err, a.body, want)
	}
}

// mistypedCode is code with the same pairing id, the same length and another
// secret part.
func mistypedCode(t *testing.T, code identity.PairingCode) identity.PairingCode {
	t.Helper()
	n := len(code.Canonical()) - 4
	secret := strings.Repeat("Z", n)
	if code.Canonical()[4:] == secret {
		secret = strings.Repeat("Y", n)
	}
	wrong, err := identity.ParsePairingCode(code.PairingID() + secret)
	if err != nil {
		t.Fatal(err)
	}
	return wrong
}

func TestEnrollCodeHandlerEnrollsAPendingWorker(t *testing.T) {
	h := newCodeEnrollHub(t, nil)
	h.svc.SetOwnerNames(func(_ context.Context, id string) string { return "name-of-" + id })
	c := h.code(alice, CodeCreateArgs{Label: "lab"})
	key := newKey(t)

	a := h.attempt(key, c.Code, nil)
	w := a.welcome(t)
	if !w.Pending || w.Owner != "name-of-"+alice.UserID || w.Kind != "private" || w.WorkerID == "" {
		t.Fatalf("welcome = %+v", w)
	}
	row, err := h.st.WorkerByPub(context.Background(), key.Public())
	if err != nil || row.ID != w.WorkerID || row.OwnerID != alice.UserID || !row.Pending || row.EnrollAddr == "" {
		t.Fatalf("stored worker = %+v, %v", row, err)
	}
	if got := h.row(c.ID); got.UsedAt == 0 || !bytes.Equal(got.UsedByWorkerPub, key.Public()) || got.RetiredAt != 0 {
		t.Errorf("the code after the enrollment = %+v", got)
	}
	if n := h.claimsHeld(); n != 0 {
		t.Errorf("%d claims are still held after the enrollment", n)
	}
	// The enrollment is audited with the invitation, never the code.
	page, err := h.audit.List(context.Background(), audit.Filter{Action: AuditWorkerEnroll})
	if err != nil || len(page.Events) != 1 {
		t.Fatalf("audit = %+v, %v", page, err)
	}
	if e := page.Events[0]; e.Outcome != auditPending || e.Target != w.WorkerID || e.Detail != "invitation="+c.ID {
		t.Errorf("audit event = %+v", e)
	}
	raw, _ := json.Marshal(page.Events)
	if bytes.Contains(raw, []byte(c.Code.Canonical())) || bytes.Contains([]byte(h.logs.String()), []byte(c.Code.Canonical())) {
		t.Error("the code reached the audit log or the Hub log")
	}
	// The Worker goes online, pending.
	sess, err := transport.NewSession(a.res.Channel, transport.RoleWorker, transport.SessionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	eventually(t, "the enrolled Worker to be online", func() bool { return h.svc.Registry().IsOnline(w.WorkerID) })
}

func TestEnrollCodeHandlerApprovesAtOnceForAnAdminsInvitation(t *testing.T) {
	h := newCodeEnrollHub(t, nil)
	c := h.code(root, CodeCreateArgs{ApproveAtOnce: true})
	w := h.attempt(newKey(t), c.Code, nil).welcome(t)
	if w.Pending {
		t.Fatalf("welcome = %+v, want an approved Worker", w)
	}
	row, err := h.st.WorkerByID(context.Background(), w.WorkerID)
	if err != nil || row.Pending || row.ApprovedBy != "invitation:"+c.ID {
		t.Fatalf("stored worker = %+v, %v", row, err)
	}
	page, err := h.audit.List(context.Background(), audit.Filter{Action: AuditWorkerEnroll})
	if err != nil || len(page.Events) != 1 || page.Events[0].Outcome != auditApproved || page.Events[0].Detail != "invitation="+c.ID {
		t.Fatalf("audit = %+v, %v", page.Events, err)
	}
	// The Workers list says that the invitation approved it (W8), and which
	// invitation it enrolled with (the page that shows the code lists it).
	recs, err := StoreDirectory{Store: h.st}.AllWorkers(context.Background())
	if err != nil || len(recs) != 1 || !recs[0].ApprovedAtOnce || recs[0].InvitationID != c.ID {
		t.Fatalf("directory = %+v, %v", recs, err)
	}
}

// The enroll rate limit and the lookup of the code come before any key work:
// a refused hello gets one error frame and nothing else.
func TestEnrollCodeHandlerLimitsBeforeKeyWork(t *testing.T) {
	t.Run("rate limit", func(t *testing.T) {
		lim := &recordingLimiter{allow: 0, wait: time.Minute}
		h := newCodeEnrollHub(t, func(c *EnrollConfig) { c.Limiter = lim })
		c := h.code(alice, CodeCreateArgs{})
		key := newKey(t)
		h.attempt(key, c.Code, nil).refusedBeforeKeyWork(t, proto.CodeRateLimited)
		if len(lim.pol) != 1 || lim.pol[0] != ratelimit.PolicyEnroll {
			t.Errorf("policies = %v, want one enroll check", lim.pol)
		}
		if got := h.row(c.ID); got.UsedAt != 0 || got.RetiredAt != 0 || !got.Sealed {
			t.Errorf("a limited attempt changed the code: %+v", got)
		}
		h.noWorker(key)
	})

	h := newCodeEnrollHub(t, nil)
	key := newKey(t)
	// A code the Hub does not know.
	h.attempt(key, identity.NewPairingCode(), nil).refusedBeforeKeyWork(t, proto.CodePairingCodeInvalid)
	// A revoked code.
	revoked := h.code(alice, CodeCreateArgs{})
	if err := h.inv.RevokeCode(context.Background(), alice, revoked.ID); err != nil {
		t.Fatal(err)
	}
	h.attempt(key, revoked.Code, nil).refusedBeforeKeyWork(t, proto.CodePairingCodeInvalid)
	// A code of a creator who is no longer active.
	gone := h.code(bob, CodeCreateArgs{})
	if _, err := h.st.DB().Exec(`UPDATE users SET active = 0 WHERE id = ?`, bob.UserID); err != nil {
		t.Fatal(err)
	}
	h.attempt(key, gone.Code, nil).refusedBeforeKeyWork(t, proto.CodePairingCodeInvalid)
	// An expired code: the reason travels as the token "expired".
	expired := h.code(alice, CodeCreateArgs{})
	h.clock.Advance(DefaultCodeValidity)
	a := h.attempt(key, expired.Code, nil)
	a.refusedBeforeKeyWork(t, proto.CodePairingCodeInvalid)
	if reason := transport.PeerReason(a.err); reason != "expired" {
		t.Errorf("reason = %q, want expired", reason)
	}
	if got := h.row(expired.ID); got.UsedAt != 0 || got.RetiredAt != 0 {
		t.Errorf("a refused code changed: %+v", got)
	}
	h.noWorker(key)
	if n := h.claimsHeld(); n != 0 {
		t.Errorf("%d claims are held after refusals", n)
	}
}

// One handshake per code at a time: a second one gets busy as its only
// frame. A handshake that ends before the Worker's confirmation releases the
// claim and counts as nothing.
func TestEnrollCodeHandlerBusy(t *testing.T) {
	h := newCodeEnrollHub(t, nil)
	c := h.code(alice, CodeCreateArgs{})

	// The first Worker stops before its pake.msg: the Hub has claimed the
	// code and sent its hello.
	hold := newHoldConn(2)
	first := make(chan error, 1)
	firstKey := newKey(t)
	go func() {
		a := h.attempt(firstKey, c.Code, func(n net.Conn) net.Conn { hold.Conn = n; return hold })
		first <- a.err
	}()
	select {
	case <-hold.held:
	case <-time.After(10 * time.Second):
		t.Fatal("the first handshake did not get the Hub's hello")
	}
	second := newKey(t)
	h.attempt(second, c.Code, nil).refusedBeforeKeyWork(t, proto.CodeBusy)
	h.noWorker(second)

	close(hold.release)
	if err := <-first; err == nil {
		t.Fatal("the held handshake succeeded")
	}
	eventually(t, "the claim of the dropped handshake to end", func() bool { return h.claimsHeld() == 0 })
	if got := h.row(c.ID); got.UsedAt != 0 || got.RetiredAt != 0 || !got.Sealed {
		t.Fatalf("a dropped handshake changed the code: %+v", got)
	}
	h.noWorker(firstKey)
	// The code still enrolls.
	third := newKey(t)
	w := h.attempt(third, c.Code, nil).welcome(t)
	if row, err := h.st.WorkerByPub(context.Background(), third.Public()); err != nil || row.ID != w.WorkerID {
		t.Fatalf("enrollment after the drop = %+v, %v", row, err)
	}
}

// A wrong confirmation by the Worker retires the code for good.
func TestEnrollCodeHandlerWrongCodeRetiresTheCode(t *testing.T) {
	h := newCodeEnrollHub(t, nil)
	c := h.code(alice, CodeCreateArgs{})
	key := newKey(t)

	a := h.attempt(key, mistypedCode(t, c.Code), nil)
	if a.err == nil || proto.CodeOf(a.err) != proto.CodePairingCodeInvalid {
		t.Fatalf("wrong code: %v", a.err)
	}
	eventually(t, "the claim of the wrong code to end", func() bool { return h.claimsHeld() == 0 })
	h.wrongCodeAudited(t)
	got := h.row(c.ID)
	if got.RetiredAt == 0 || got.Sealed || got.UsedAt != 0 || got.WrongGuesses != 0 {
		t.Fatalf("the code after a wrong code = %+v, want retired and erased", got)
	}
	page, err := h.audit.List(context.Background(), audit.Filter{Action: AuditWorkerEnroll})
	if err != nil || len(page.Events) != 1 || page.Events[0].Outcome != auditWrongCode || page.Events[0].Target != c.ID {
		t.Fatalf("audit = %+v, %v", page.Events, err)
	}
	// The right code is refused now, before any key work.
	h.attempt(key, c.Code, nil).refusedBeforeKeyWork(t, proto.CodePairingCodeInvalid)
	h.noWorker(key)
}

// A wrong confirmation on a code with several uses (the long form) is
// counted and leaves the code usable; the wrong guess that makes
// store.MaxCodeWrongGuesses retires it.
func TestEnrollCodeHandlerWrongGuessOnALongCodeIsCounted(t *testing.T) {
	h := newCodeEnrollHub(t, nil)
	c := h.code(alice, CodeCreateArgs{MaxUses: 3})
	if len(c.Code.Canonical()) != 12 {
		t.Fatalf("a code with several uses is %v, want the long form", c.Code)
	}
	key := newKey(t)

	a := h.attempt(key, mistypedCode(t, c.Code), nil)
	if a.err == nil || proto.CodeOf(a.err) != proto.CodePairingCodeInvalid {
		t.Fatalf("wrong code: %v", a.err)
	}
	eventually(t, "the claim of the wrong code to end", func() bool { return h.claimsHeld() == 0 })
	h.wrongCodeAudited(t)
	if got := h.row(c.ID); got.WrongGuesses != 1 || got.RetiredAt != 0 || !got.Sealed || got.Uses != 0 {
		t.Fatalf("the code after a wrong guess = %+v, want one wrong guess counted", got)
	}
	page, err := h.audit.List(context.Background(), audit.Filter{Action: AuditWorkerEnroll})
	if err != nil || len(page.Events) != 1 || page.Events[0].Outcome != auditWrongCode || page.Events[0].Target != c.ID {
		t.Fatalf("audit = %+v, %v", page.Events, err)
	}
	// The right code still enrolls: the Hub takes the 12 characters as the
	// password of the exchange.
	w := h.attempt(key, c.Code, nil).welcome(t)
	if row, err := h.st.WorkerByPub(context.Background(), key.Public()); err != nil || row.ID != w.WorkerID {
		t.Fatalf("enrollment after a wrong guess = %+v, %v", row, err)
	}
	if got := h.row(c.ID); got.Uses != 1 || got.RetiredAt != 0 {
		t.Fatalf("the code after a use = %+v", got)
	}

	// The wrong guess that makes the limit retires the code.
	if _, err := h.st.DB().Exec(`UPDATE invitation_codes SET wrong_guesses = ? WHERE id = ?`, store.MaxCodeWrongGuesses-1, c.ID); err != nil {
		t.Fatal(err)
	}
	other := newKey(t)
	if a := h.attempt(other, mistypedCode(t, c.Code), nil); proto.CodeOf(a.err) != proto.CodePairingCodeInvalid {
		t.Fatalf("wrong code at the limit: %v", a.err)
	}
	eventually(t, "the claim of the last wrong guess to end", func() bool { return h.claimsHeld() == 0 })
	if got := h.row(c.ID); got.WrongGuesses != store.MaxCodeWrongGuesses || got.RetiredAt == 0 || got.Sealed {
		t.Fatalf("the code after the last wrong guess = %+v, want retired and erased", got)
	}
	// The right code is refused now, before any key work.
	h.attempt(other, c.Code, nil).refusedBeforeKeyWork(t, proto.CodePairingCodeInvalid)
	h.noWorker(other)
}

// A used code is accepted only from the Worker key that used it; a repair
// code is claimed only for the Worker key it was issued for.
func TestEnrollCodeHandlerUsedByOtherKey(t *testing.T) {
	h := newCodeEnrollHub(t, nil)
	c := h.code(alice, CodeCreateArgs{})
	owner := newKey(t)
	h.attempt(owner, c.Code, nil).welcome(t)
	used := h.row(c.ID)

	other := newKey(t)
	h.attempt(other, c.Code, nil).refusedBeforeKeyWork(t, proto.CodePairingCodeInvalid)
	h.noWorker(other)
	if got := h.row(c.ID); got.UsedAt != used.UsedAt || !bytes.Equal(got.UsedByWorkerPub, owner.Public()) || got.RetiredAt != 0 {
		t.Errorf("another key changed the used code: %+v", got)
	}

	// A repair code for the row of a Worker whose reply was lost.
	lost := newKey(t)
	row := h.enrolPending(lost, alice.UserID, "lost")
	var repair identity.PairingCode
	var repairID string
	for {
		repair = identity.NewPairingCode()
		repairID = store.NewID()
		err := h.st.InsertInvitationCode(context.Background(), store.InvitationCodeRow{
			ID: repairID, PairingID: repair.PairingID(), CreatorID: alice.UserID, RootID: h.svc.Identity().Fingerprint().String(),
			CreatedAt: store.UnixMS(h.clock.Now()), ExpiresAt: store.UnixMS(h.clock.Now().Add(time.Hour)), BoundWorkerPub: lost.Public(),
		}, repair)
		if errors.Is(err, store.ErrInvitationPairingIDTaken) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		break
	}
	h.attempt(other, repair, nil).refusedBeforeKeyWork(t, proto.CodePairingCodeInvalid)
	h.noWorker(other)
	if got := h.row(repairID); got.UsedAt != 0 || got.RetiredAt != 0 {
		t.Fatalf("another key changed the repair code: %+v", got)
	}
	w := h.attempt(lost, repair, nil).welcome(t)
	if w.WorkerID != row.ID {
		t.Fatalf("the repair code enrolled %s, want the row %s", w.WorkerID, row.ID)
	}
	if got := h.row(repairID); got.UsedAt == 0 || !bytes.Equal(got.UsedByWorkerPub, lost.Public()) {
		t.Errorf("the repair code after its use = %+v", got)
	}
}

// A removed Worker key gets the signed revoke and consumes nothing, also when
// it is removed between the handshake and the enrollment transaction.
func TestEnrollCodeHandlerRemovedKey(t *testing.T) {
	check := func(t *testing.T, h *codeEnrollHub, a codeAttempt, codeID string) {
		t.Helper()
		if a.err != nil || a.typ != proto.TypeRevoke {
			t.Fatalf("answer err=%v %s, want revoke", a.err, a.body)
		}
		var f RevokeFrame
		if err := json.Unmarshal(a.body, &f); err != nil {
			t.Fatal(err)
		}
		if err := VerifyRevoke(a.res.OpPub, a.res.TranscriptHash[:], f); err != nil {
			t.Errorf("the revoke does not verify: %v", err)
		}
		if got := h.row(codeID); got.UsedAt != 0 || got.RetiredAt != 0 || !got.Sealed {
			t.Errorf("a removed key consumed the code: %+v", got)
		}
	}

	t.Run("removed before", func(t *testing.T) {
		h := newCodeEnrollHub(t, nil)
		key := newKey(t)
		w := h.enrol(key, alice.UserID, "gone")
		if err := h.st.TombstoneWorker(context.Background(), w.ID, alice.UserID, time.Now().UnixMilli()); err != nil {
			t.Fatal(err)
		}
		c := h.code(alice, CodeCreateArgs{})
		check(t, h, h.attempt(key, c.Code, nil), c.ID)
	})

	t.Run("removed between handshake and commit", func(t *testing.T) {
		h := newCodeEnrollHub(t, nil)
		key := newKey(t)
		w := h.enrol(key, alice.UserID, "going")
		c := h.code(alice, CodeCreateArgs{})
		h.enr.beforeCodeCommit = func() {
			if err := h.st.TombstoneWorker(context.Background(), w.ID, alice.UserID, time.Now().UnixMilli()); err != nil {
				t.Error(err)
			}
		}
		check(t, h, h.attempt(key, c.Code, nil), c.ID)
	})
}

// When the reply is lost the same Worker key enrolls again with the same
// code and gets its row back; nothing is consumed twice. The commit record
// ends with the code's validity.
func TestEnrollCodeHandlerLostReply(t *testing.T) {
	h := newCodeEnrollHub(t, nil)
	c := h.code(alice, CodeCreateArgs{})
	key := newKey(t)

	first := h.attempt(key, c.Code, nil)
	w := first.welcome(t)
	_ = first.res.Channel.Close() // the Worker never recorded the welcome
	used := h.row(c.ID)

	h.clock.Advance(10 * time.Minute)
	again := h.attempt(key, c.Code, nil).welcome(t)
	if again.WorkerID != w.WorkerID || again.Name != w.Name || !again.Pending {
		t.Fatalf("retry welcome = %+v, want the row %s", again, w.WorkerID)
	}
	if got := h.row(c.ID); got.UsedAt != used.UsedAt || !bytes.Equal(got.UsedByWorkerPub, key.Public()) {
		t.Errorf("the retry changed the use of the code: %+v", got)
	}
	page, err := h.audit.List(context.Background(), audit.Filter{Action: AuditWorkerEnroll})
	if err != nil || len(page.Events) != 1 {
		t.Errorf("audit rows of the enrollment = %+v, %v, want one", page.Events, err)
	}
	// After the code's validity the retry is refused before any key work.
	h.clock.Advance(DefaultCodeValidity)
	a := h.attempt(key, c.Code, nil)
	a.refusedBeforeKeyWork(t, proto.CodePairingCodeInvalid)
	if reason := transport.PeerReason(a.err); reason != "expired" {
		t.Errorf("reason = %q, want expired", reason)
	}
}

// A rotation that commits while a code is redeemed enrolls nothing and
// consumes nothing; a claim whose identity generation is no longer admitted
// ends without an enrollment; a certificate reissue leaves the code usable,
// and a code made before a rotation is refused after it.
func TestEnrollCodeHandlerRotationDuringRedemption(t *testing.T) {
	t.Run("rotation committed", func(t *testing.T) {
		h := newCodeEnrollHub(t, nil)
		c := h.code(alice, CodeCreateArgs{})
		other := h.code(alice, CodeCreateArgs{ApproveAtOnce: false})
		next := hubcert.New(t)
		key := newKey(t)
		h.enr.beforeCodeCommit = func() { h.rotateInStore(next) }
		h.attempt(key, c.Code, nil).refusedInside(t, proto.CodePairingCodeInvalid)
		h.noWorker(key)
		if got := h.row(c.ID); got.UsedAt != 0 || got.RetiredAt == 0 || got.Sealed {
			t.Errorf("the code after the rotation = %+v, want retired, unused and erased", got)
		}
		// Once the new root serves, a code made before the rotation is
		// refused before any key work.
		h.enr.beforeCodeCommit = nil
		h.id.Activate(next)
		h.attempt(newKey(t), other.Code, nil).refusedBeforeKeyWork(t, proto.CodePairingCodeInvalid)
	})

	t.Run("activation during the handshake", func(t *testing.T) {
		h := newCodeEnrollHub(t, nil)
		c := h.code(alice, CodeCreateArgs{})
		key := newKey(t)
		h.enr.beforeCodeCommit = func() { h.id.Activate(h.hub.Next(t, 2)) }
		h.attempt(key, c.Code, nil).refusedInside(t, proto.CodeBusy)
		h.noWorker(key)
		if got := h.row(c.ID); got.UsedAt != 0 || got.RetiredAt != 0 || !got.Sealed {
			t.Fatalf("an ended claim changed the code: %+v", got)
		}
		// The reissue kept the root: the code enrolls on a new connection.
		h.enr.beforeCodeCommit = nil
		h.attempt(key, c.Code, nil).welcome(t)
		if got := h.row(c.ID); got.UsedAt == 0 {
			t.Errorf("the code after the reissue = %+v", got)
		}
	})
}

// rotateInStore commits a rotation of the Hub root to next in the store, as
// the rotation's transaction does, without activating it.
func (h *testHub) rotateInStore(next *hubcert.Hub) {
	h.t.Helper()
	ctx := context.Background()
	row, ok, err := h.st.HubIdentityV2(ctx)
	if err != nil || !ok {
		h.t.Fatalf("identity row: %v %v", ok, err)
	}
	fp, err := identity.FingerprintOf(next.RootPub())
	if err != nil {
		h.t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	if err := h.st.CommitIssuance(ctx, store.IssuanceParams{
		ExpectPub: row.Pub, ExpectRootSH: row.RootFileSHA256, Serial: row.LastIssued + 1, Cert: next.Cert.Bytes(), NowMS: now, Op: "rotate",
		Rotation: &store.RotationParams{
			Transition:    store.TransitionRow{Seq: 1, OldPub: row.Pub, NewPub: next.RootPub(), CreatedAt: now, SigByOld: bytes.Repeat([]byte{4}, 64)},
			Identity:      store.HubIdentityRow{Pub: next.RootPub(), Fingerprint: fp.String(), CreatedAt: now},
			NewRootSHA256: bytes.Repeat([]byte{2}, 32),
		},
	}); err != nil {
		h.t.Fatal(err)
	}
}
