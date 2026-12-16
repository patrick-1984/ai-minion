package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/policymap"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// mapRig is a connector with the op server and the policy log, scripted to be
// welcomed on one live session pair per connection.
type mapRig struct {
	t    *testing.T
	f    *connFixture
	ex   *fakeExec
	hubs []*liveHub
	link atomic.Pointer[Link] // the link of the current connection
}

// mapCertSerial is the certificate serial the maps of the tests name.
const mapCertSerial = 3

// newMapRig returns a rig with conns connections, each welcomed with what
// welcome sets; mut changes the configuration of the op server (for example
// its executor).
func newMapRig(t *testing.T, conns int, welcome func(*HubWelcome), mut ...func(*OpServerConfig)) *mapRig {
	t.Helper()
	f := newConnFixture(t)
	f.conn = f.newConnector(func(c *ConnectorConfig) { c.PolicyLog = f.st })
	r := &mapRig{t: t, f: f, ex: &fakeExec{}}
	steps := make([]dialStep, 0, conns)
	for range conns {
		live := newLiveHub(t)
		r.hubs = append(r.hubs, live)
		steps = append(steps, func(p ConnectParams) (*Attempt, error) {
			w := okWelcome()
			welcome(&w)
			return &Attempt{Pin: p.Pin, OpPub: p.Pin.Pub, CertSerial: mapCertSerial, TranscriptHash: live.hash, Version: proto.Current,
				Reply: Reply{Type: proto.TypeWelcome, Welcome: w}, Session: live.workerSess}, nil
		})
	}
	f.dial.script(steps...)
	srv := newOpServer(t, r.ex, append([]func(*OpServerConfig){func(c *OpServerConfig) { c.Maps = f.conn }}, mut...)...)
	f.conn.OnLink("op-server", srv.Serve)
	f.conn.OnLink("capture", func(l *Link) { r.link.Store(l) })
	f.run()
	f.waitState(ConnConnected)
	eventually(t, func() bool { return r.link.Load() != nil })
	return r
}

func mapEnforcement(w *HubWelcome) { w.Enforcement = json.RawMessage(`"` + proto.EnforcementMap + `"`) }

// mapOf is a map of the rig's Worker with the users given.
func mapOf(serial uint64, users ...policymap.User) policymap.Map {
	return policymap.Map{Serial: serial, WorkerID: "w-1", IssuedAt: 1700000000000,
		Self: policymap.Self{WorkerActions: []ops.Action{ops.ActionMessage, ops.ActionRead}}, Users: users}
}

// reader is the user of opRequest, with read.
func reader(actions ...ops.Action) policymap.User {
	if len(actions) == 0 {
		actions = []ops.Action{ops.ActionRead}
	}
	return policymap.User{UserID: "user-1", Name: "alice", Actions: actions, Keys: []policymap.Key{}}
}

func (r *mapRig) seal(m policymap.Map) proto.PolicyMapFrame {
	r.t.Helper()
	f, err := policymap.Seal(r.f.hub, mapCertSerial, m)
	if err != nil {
		r.t.Fatal(err)
	}
	return f
}

// sendMap sends a map on connection i and returns the serial of the answer;
// it fails the test on any other answer.
func (r *mapRig) sendMap(i int, m policymap.Map) uint64 {
	r.t.Helper()
	body := r.hubs[i].sendFrame(r.t, r.seal(m))
	var a proto.PolicyAck
	if err := proto.DecodeFrame(body, &a); err != nil || a.Validate() != nil {
		r.t.Fatalf("answer to the map %d = %s", m.Serial, body)
	}
	return a.Serial
}

// request sends sessions_list (user-1, read) on connection i and returns the
// type of the answer and, for an error, its code.
func (r *mapRig) request(i int) (string, proto.Code) {
	r.t.Helper()
	body := r.hubs[i].sendFrame(r.t, opRequest(ops.OpSessionsList, []ops.Action{ops.ActionRead}, nil))
	typ, _ := proto.FrameType(body)
	if typ != proto.TypeError {
		return typ, ""
	}
	var e proto.ErrorFrame
	if err := json.Unmarshal(body, &e); err != nil {
		r.t.Fatal(err)
	}
	return typ, e.Code
}

func (r *mapRig) logRows() []store.PolicyLogRow {
	r.t.Helper()
	rows, err := r.f.st.ListPolicyLog(context.Background(), 0)
	if err != nil {
		r.t.Fatal(err)
	}
	return rows
}

// TestWorkerMapLegacy: a welcome without enforcement is the legacy model: the
// requests of the Hub are served as today, and a map is refused and not
// applied.
func TestWorkerMapLegacy(t *testing.T) {
	r := newMapRig(t, 1, func(*HubWelcome) {})
	if typ, code := r.request(0); typ != proto.TypeOpResult {
		t.Fatalf("request in the legacy model = %s %s", typ, code)
	}
	body := r.hubs[0].sendFrame(t, r.seal(mapOf(5, reader())))
	var e proto.ErrorFrame
	if err := json.Unmarshal(body, &e); err != nil || e.Code != proto.CodeUnsupportedOp {
		t.Fatalf("answer to a map in the legacy model = %s", body)
	}
	if r.link.Load().accessMap() != nil || r.link.Load().awaitsMap() {
		t.Fatal("a connection in the legacy model holds or awaits a map")
	}
	if rows := r.logRows(); len(rows) != 0 {
		t.Fatalf("log rows = %+v", rows)
	}
	if r.f.conn.Status().State != ConnConnected {
		t.Fatal("the connection ended")
	}
}

// TestWorkerMapUnknownEnforcement: an enforcement model the Worker cannot
// apply ends the connection with an error that names it; nothing of the
// welcome is applied and no handler serves the connection.
func TestWorkerMapUnknownEnforcement(t *testing.T) {
	f := newConnFixture(t)
	var served atomic.Bool
	f.conn.OnLink("capture", func(*Link) { served.Store(true) })
	sess := newFakeSession()
	w := okWelcome()
	w.Enforcement = json.RawMessage(`"per-request"`)
	f.dial.script(f.welcomeStep(sess, w))
	f.run()
	f.waitState(ConnBackoff)
	if !sess.closed.Load() {
		t.Fatal("the session of an unknown enforcement model must be closed")
	}
	if st := f.conn.Status(); !strings.Contains(st.LastError, `"per-request"`) {
		t.Fatalf("last error = %q, want the value named", st.LastError)
	}
	if served.Load() {
		t.Fatal("a handler served a connection with an unknown enforcement model")
	}
	if e := f.storedEnrollment(); e.WorkerID != "" {
		t.Fatalf("the welcome was applied: %+v", e)
	}
}

// TestWorkerMapNotReadyThenApplied: in map enforcement the Worker refuses
// every request of the Hub with not_ready until the first map; a valid map is
// verified, applied, logged and acknowledged with its serial. A pending
// Worker never gets a map and refuses everything.
func TestWorkerMapNotReadyThenApplied(t *testing.T) {
	r := newMapRig(t, 1, mapEnforcement)
	if typ, code := r.request(0); typ != proto.TypeError || code != proto.CodeNotReady {
		t.Fatalf("request before the first map = %s %s, want not_ready", typ, code)
	}
	if len(r.ex.requests()) != 0 {
		t.Fatal("a request before the first map reached the executor")
	}
	m := mapOf(5, reader())
	f := r.seal(m)
	if got := r.sendMap(0, m); got != 5 {
		t.Fatalf("acknowledged %d, want 5", got)
	}
	if held := r.link.Load().accessMap(); held == nil || held.Serial != 5 || len(held.Users) != 1 {
		t.Fatalf("held map = %+v", held)
	}
	if typ, code := r.request(0); typ != proto.TypeOpResult {
		t.Fatalf("request with a map = %s %s", typ, code)
	}
	doc, sig, err := f.Decode()
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(doc)
	rows := r.logRows()
	if len(rows) != 1 {
		t.Fatalf("log rows = %+v", rows)
	}
	if row := rows[0]; row.Verdict != store.PolicyApplied || row.Serial != 5 || !bytes.Equal(row.MapSHA256, digest[:]) ||
		!bytes.Equal(row.Sig, sig) || row.CertSerial != mapCertSerial ||
		row.Summary != "first map since the Worker started: 0 peers, 1 users, 0 API keys" {
		t.Fatalf("log row = %+v", row)
	}
	// The row carries what verifies the state it records.
	if err := identity.Verify(r.f.hub.Public(), identity.PurposePolicyMap, rows[0].MapSHA256, rows[0].Sig); err != nil {
		t.Fatalf("the logged signature does not verify over the logged hash: %v", err)
	}

	t.Run("pending", func(t *testing.T) {
		r := newMapRig(t, 1, func(w *HubWelcome) { mapEnforcement(w); w.Pending = true })
		if typ, code := r.request(0); typ != proto.TypeError || code != proto.CodeNotReady {
			t.Fatalf("request to a pending Worker = %s %s, want not_ready", typ, code)
		}
	})
}

// TestWorkerMapEmptyMapIsAMap: an empty map is applied as a map (it names
// nobody), never taken as "no map yet".
func TestWorkerMapEmptyMapIsAMap(t *testing.T) {
	r := newMapRig(t, 1, mapEnforcement)
	empty := policymap.Map{Serial: 2, WorkerID: "w-1"}
	if got := r.sendMap(0, empty); got != 2 {
		t.Fatalf("acknowledged %d, want 2", got)
	}
	l := r.link.Load()
	if held := l.accessMap(); held == nil || len(held.Peers) != 0 || len(held.Users) != 0 || len(held.Self.WorkerActions) != 0 || l.awaitsMap() {
		t.Fatalf("held map = %+v, awaits %v", held, l.awaitsMap())
	}
}

// TestWorkerMapSerials: a map replaces the one before as a whole; an older
// serial is ignored and answered with the serial in force. A map that differs
// from the one before only in its serial and time adds no log row; a changed
// one adds a row that says what changed.
func TestWorkerMapSerials(t *testing.T) {
	r := newMapRig(t, 1, mapEnforcement)
	if got := r.sendMap(0, mapOf(5, reader())); got != 5 {
		t.Fatalf("acknowledged %d", got)
	}
	if got := r.sendMap(0, mapOf(4)); got != 5 {
		t.Fatalf("an older map was acknowledged as %d, want the serial in force 5", got)
	}
	if held := r.link.Load().accessMap(); held.Serial != 5 || len(held.Users) != 1 {
		t.Fatalf("an older map was applied: %+v", held)
	}
	same := mapOf(6, reader())
	same.IssuedAt++
	if got := r.sendMap(0, same); got != 6 {
		t.Fatalf("acknowledged %d", got)
	}
	if rows := r.logRows(); len(rows) != 1 {
		t.Fatalf("an unchanged map added a row: %+v", rows)
	}
	changed := reader(ops.ActionOperate, ops.ActionRead)
	changed.Keys = []policymap.Key{{KeyID: "key-1", Name: "ci", Actions: []ops.Action{ops.ActionRead}}}
	next := mapOf(7, changed)
	next.Self.PreviewOnly = true
	if got := r.sendMap(0, next); got != 7 {
		t.Fatalf("acknowledged %d", got)
	}
	if held := r.link.Load().accessMap(); held.Serial != 7 || len(held.Users[0].Keys) != 1 {
		t.Fatalf("held map = %+v", held)
	}
	rows := r.logRows()
	if len(rows) != 2 || rows[0].Serial != 7 || rows[0].Verdict != store.PolicyApplied {
		t.Fatalf("log rows = %+v", rows)
	}
	if want := "preview-only on; user changed: alice (user-1): read -> operate,read; API key added: ci (key-1): read"; rows[0].Summary != want {
		t.Fatalf("summary = %q, want %q", rows[0].Summary, want)
	}
	if got := r.sendMap(0, mapOf(8)); got != 8 {
		t.Fatalf("acknowledged %d", got)
	}
	if rows := r.logRows(); len(rows) != 3 || rows[0].Summary != "preview-only off; user removed: alice (user-1); API key removed: ci (key-1)" {
		t.Fatalf("log rows = %+v", rows)
	}
	if r.f.conn.Status().State != ConnConnected {
		t.Fatal("the Worker ended the connection")
	}
}

// TestWorkerMapRefused: a map whose signature does not verify with the
// operational key of this connection and the purpose policy-map, and a map
// for another Worker, are not applied, are logged as refused and end the
// connection.
func TestWorkerMapRefused(t *testing.T) {
	other, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		frame  func(r *mapRig) proto.PolicyMapFrame
		serial uint64
		why    string
	}{
		"another key": {frame: func(r *mapRig) proto.PolicyMapFrame {
			f, err := policymap.Seal(other, mapCertSerial, mapOf(5, reader()))
			if err != nil {
				t.Fatal(err)
			}
			return f
		}, why: "the signature does not verify"},
		"another purpose": {frame: func(r *mapRig) proto.PolicyMapFrame {
			doc, err := policymap.Encode(mapOf(5, reader()))
			if err != nil {
				t.Fatal(err)
			}
			d := sha256.Sum256(doc)
			sig, err := r.f.hub.Sign(identity.PurposeRevoke, d[:])
			if err != nil {
				t.Fatal(err)
			}
			f, err := proto.NewPolicyMapFrame(doc, sig, mapCertSerial)
			if err != nil {
				t.Fatal(err)
			}
			return f
		}, why: "the signature does not verify"},
		"other bytes": {frame: func(r *mapRig) proto.PolicyMapFrame {
			f := r.seal(mapOf(5, reader()))
			doc, sig, err := f.Decode()
			if err != nil {
				t.Fatal(err)
			}
			doc = bytes.Replace(doc, []byte(`"read"`), []byte(`"manage"`), 1)
			if f, err = proto.NewPolicyMapFrame(doc, sig, mapCertSerial); err != nil {
				t.Fatal(err)
			}
			return f
		}, why: "the signature does not verify"},
		"another Worker": {frame: func(r *mapRig) proto.PolicyMapFrame {
			m := mapOf(5, reader())
			m.WorkerID = "w-2"
			return r.seal(m)
		}, serial: 5, why: "the map is for another Worker"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newMapRig(t, 1, mapEnforcement)
			f := tc.frame(r)
			body := r.hubs[0].sendFrame(t, f)
			if body != nil {
				// The answer may be lost with the connection; when it
				// arrives it is a refusal.
				var e proto.ErrorFrame
				if err := json.Unmarshal(body, &e); err != nil || e.Code != proto.CodeForbidden {
					t.Fatalf("answer = %s", body)
				}
			}
			select {
			case <-r.hubs[0].workerSess.Done():
			case <-time.After(5 * time.Second):
				t.Fatal("the connection was not ended")
			}
			if r.link.Load().accessMap() != nil {
				t.Fatal("a refused map was applied")
			}
			doc, sig, err := f.Decode()
			if err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256(doc)
			rows := r.logRows()
			if len(rows) != 1 {
				t.Fatalf("log rows = %+v", rows)
			}
			if row := rows[0]; row.Verdict != store.PolicyRefused || row.Serial != tc.serial || !bytes.Equal(row.MapSHA256, digest[:]) ||
				!bytes.Equal(row.Sig, sig) || row.CertSerial != mapCertSerial || !strings.HasPrefix(row.Summary, tc.why) {
				t.Fatalf("log row = %+v", row)
			}
		})
	}
}

// TestWorkerMapDroppedOnReconnect: the map ends with its connection; the next
// connection refuses with not_ready until its own first map. The log compares
// with the last map this process logged, so the same map on the new
// connection adds no row.
func TestWorkerMapDroppedOnReconnect(t *testing.T) {
	r := newMapRig(t, 2, mapEnforcement)
	first := r.link.Load()
	if got := r.sendMap(0, mapOf(5, reader())); got != 5 {
		t.Fatalf("acknowledged %d", got)
	}
	_ = r.hubs[0].hubSess.Close()
	eventually(t, func() bool {
		r.f.clk.Advance(time.Minute)
		return r.f.dial.count() == 2 && r.f.conn.Status().State == ConnConnected && r.link.Load() != first
	})
	if r.link.Load().accessMap() != nil {
		t.Fatal("the new connection holds a map before the Hub sent one")
	}
	if typ, code := r.request(1); typ != proto.TypeError || code != proto.CodeNotReady {
		t.Fatalf("request on the new connection = %s %s, want not_ready", typ, code)
	}
	if got := r.sendMap(1, mapOf(6, reader())); got != 6 {
		t.Fatalf("acknowledged %d", got)
	}
	if typ, code := r.request(1); typ != proto.TypeOpResult {
		t.Fatalf("request with the new map = %s %s", typ, code)
	}
	if rows := r.logRows(); len(rows) != 1 {
		t.Fatalf("the same map on a new connection added a row: %+v", rows)
	}
}

// TestWorkerMapAppliedWhileEveryOpSlotIsBusy: a Worker whose op slots are all
// taken still applies and acknowledges a new access map (v031 gate #2); an
// ordinary request is still refused as rate limited.
func TestWorkerMapAppliedWhileEveryOpSlotIsBusy(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	ex := &fakeExec{run: func(ctx context.Context, rq Request) (json.RawMessage, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return json.RawMessage(`{}`), nil
	}}
	r := newMapRig(t, 1, mapEnforcement, func(c *OpServerConfig) { c.Executor = ex; c.MaxOps = 1 })
	if got := r.sendMap(0, mapOf(5, reader())); got != 5 {
		t.Fatalf("acknowledged %d, want 5", got)
	}
	// Take the one slot (the stream of the map may still hold it for a
	// moment: a request refused then is sent again).
	deadline := time.Now().Add(10 * time.Second)
	for len(ex.requests()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no request took the op slot")
		}
		go func() { _ = r.hubs[0].sendFrame(t, opRequest(ops.OpSessionsList, []ops.Action{ops.ActionRead}, nil)) }()
		for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end) && len(ex.requests()) == 0; {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if typ, code := r.request(0); typ != proto.TypeError || code != proto.CodeRateLimited {
		t.Fatalf("a request with every slot busy = %s %s, want rate_limited", typ, code)
	}
	if got := r.sendMap(0, mapOf(6, reader())); got != 6 {
		t.Fatalf("acknowledged %d, want 6", got)
	}
}

// TestWorkerMapPreviewOnlyEnforcedBeforeTheAck: a signed map that restricts
// the Worker to preview is enforced before it is acknowledged, even when the
// welcome did not say so (e4 followups 5).
func TestWorkerMapPreviewOnlyEnforcedBeforeTheAck(t *testing.T) {
	r := newMapRig(t, 1, mapEnforcement)
	if r.f.policy.PreviewOnly() {
		t.Fatal("preview-only before the map")
	}
	m := mapOf(5, reader())
	m.Self.PreviewOnly = true
	if got := r.sendMap(0, m); got != 5 {
		t.Fatalf("acknowledged %d, want 5", got)
	}
	if !r.f.policy.PreviewOnly() {
		t.Fatal("the acknowledged map restricts the Worker to preview, but the Worker does not enforce it")
	}
}

// TestWorkerMapRefusedDropsTheHeldMap: a refused map ends the connection, and
// until it has ended nothing is decided by the map held before (e4 followups
// 12, rejected map window during shutdown).
func TestWorkerMapRefusedDropsTheHeldMap(t *testing.T) {
	r := newMapRig(t, 1, mapEnforcement)
	r.sendMap(0, mapOf(5, reader()))
	l := r.link.Load()
	m := mapOf(6, reader())
	m.WorkerID = "w-other"
	_ = r.hubs[0].sendFrame(t, r.seal(m))
	if held := l.accessMap(); held != nil {
		t.Fatalf("the connection still decides by the map %d after a refused map", held.Serial)
	}
}

// TestWorkerMapRevokedKeyReplacesALiveMap: a key that a live map lists runs;
// the next map on the same connection, without that key (it was revoked),
// refuses it (e4 followups 13, revoked-key test strength).
func TestWorkerMapRevokedKeyReplacesALiveMap(t *testing.T) {
	r := newMapRig(t, 1, mapEnforcement)
	keyRequest := func() (string, proto.Code) {
		rq := opRequest(ops.OpSessionsList, []ops.Action{ops.ActionRead}, nil)
		rq["origin"] = proto.Origin{Kind: proto.OriginAPIKey, UserID: "user-1", KeyID: "key-1"}
		body := r.hubs[0].sendFrame(t, rq)
		typ, _ := proto.FrameType(body)
		var e proto.ErrorFrame
		_ = json.Unmarshal(body, &e)
		return typ, e.Code
	}
	withKey := reader()
	withKey.Keys = []policymap.Key{{KeyID: "key-1", Name: "ci", Actions: []ops.Action{ops.ActionRead}}}
	r.sendMap(0, mapOf(5, withKey))
	if typ, code := keyRequest(); typ != proto.TypeOpResult {
		t.Fatalf("the listed key: %s %s, want a result", typ, code)
	}
	r.sendMap(0, mapOf(6, reader()))
	if typ, code := keyRequest(); typ != proto.TypeError || code != proto.CodeForbidden {
		t.Fatalf("the key after the map without it: %s %s, want forbidden", typ, code)
	}
}

// failingMapLog is a policy log whose writes fail while fail is set. A write
// that fails first calls entered and waits for hold when they are set.
type failingMapLog struct {
	st      *store.Store
	fail    atomic.Bool
	entered func()
	hold    <-chan struct{}
}

func (f *failingMapLog) AppendPolicyLog(ctx context.Context, row store.PolicyLogRow) error {
	if f.fail.Load() {
		if f.entered != nil {
			f.entered()
			<-f.hold
		}
		return errors.New("disk full")
	}
	return f.st.AppendPolicyLog(ctx, row)
}

// TestWorkerMapNotAcknowledgedWithoutItsLogRow: a changed map whose log row
// cannot be written is not acknowledged (C19, P2: one row per applied
// change); the connection keeps the new map in force (what it withdrew stays
// withdrawn) and ends, and the next connection gets the map again and logs
// it.
func TestWorkerMapNotAcknowledgedWithoutItsLogRow(t *testing.T) {
	r := newMapRig(t, 2, mapEnforcement)
	log := &failingMapLog{st: r.f.st}
	r.f.conn.cfg.PolicyLog = log
	first := r.link.Load()
	if got := r.sendMap(0, mapOf(5, reader())); got != 5 {
		t.Fatalf("acknowledged %d", got)
	}
	log.fail.Store(true)
	body := r.hubs[0].sendFrame(t, r.seal(mapOf(6, reader(ops.ActionRead, ops.ActionMessage))))
	if typ, _ := proto.FrameType(body); typ != proto.TypeError {
		t.Fatalf("answer to a changed map without its log row = %s, want an error", body)
	}
	if held := first.accessMap(); held == nil || held.Serial != 6 {
		t.Fatalf("the connection holds %+v, want the new map 6 in force", held)
	}
	if rows := r.logRows(); len(rows) != 1 {
		t.Fatalf("rows = %+v, want only the first map", rows)
	}
	log.fail.Store(false)
	eventually(t, func() bool {
		r.f.clk.Advance(time.Minute)
		return r.f.dial.count() == 2 && r.f.conn.Status().State == ConnConnected && r.link.Load() != first
	})
	if got := r.sendMap(1, mapOf(7, reader(ops.ActionRead, ops.ActionMessage))); got != 7 {
		t.Fatalf("acknowledged %d", got)
	}
	if rows := r.logRows(); len(rows) != 2 || rows[0].Serial != 7 {
		t.Fatalf("rows = %+v, want the re-sent map logged", rows)
	}
}

// TestWorkerMapLogFailureKeepsTheWithdrawal: a map that withdraws Message and
// whose log row cannot be written stays in force while its connection ends.
// A write queued before it and a write that arrives during the failing log
// write are refused; neither falls back to the legacy model.
func TestWorkerMapLogFailureKeepsTheWithdrawal(t *testing.T) {
	all := []ops.Action{ops.ActionMessage, ops.ActionOperate, ops.ActionRead}
	e := writeEnv(t)
	r := newMapRig(t, 1, mapEnforcement, func(c *OpServerConfig) { c.Executor, c.Policy = e.ex, e.policy })
	entered, enter := onceSignal()
	hold, release := onceSignal()
	t.Cleanup(release)
	log := &failingMapLog{st: r.f.st, entered: enter, hold: hold}
	r.f.conn.cfg.PolicyLog = log
	first := r.link.Load()
	r.sendMap(0, mapOf(5, reader(all...)))

	// A write that passed the map and waits for the lock of its request id.
	queuedArgs := sendText("work", "queued", false)
	key := requestKey(queuedArgs.RequestID)
	unlock, err := e.ex.locks.Lock(context.Background(), key, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	queued := r.startOp(0, opRequest(ops.OpSendText, all, queuedArgs))
	eventually(t, func() bool { return lockRefs(e.ex.locks, key) == 2 })

	log.fail.Store(true)
	answer := r.startOp(0, r.seal(mapOf(6, reader())))
	awaitSignal(t, entered, "the log write of the map")
	during := streamFrames(t, r.startOp(0, opRequest(ops.OpSendText, all, sendText("work", "during", false))))
	var de proto.ErrorFrame
	if err := json.Unmarshal(during[len(during)-1], &de); err != nil || de.Type != proto.TypeError || de.Code != proto.CodeForbidden {
		t.Fatalf("a write during the failing log write = %s, want forbidden", during)
	}
	release()
	if got := streamFrames(t, answer); len(got) != 1 || !bytes.Contains(got[0], []byte(proto.TypeError)) {
		t.Fatalf("answer to the map = %s, want an error", got)
	}
	if held := first.accessMap(); held == nil || held.Serial != 6 {
		t.Fatalf("the connection holds %+v, want the withdrawing map 6", held)
	}
	// The queued write is refused at its second policy check; its stream
	// ends with the connection, so the Hub may see no frame of it.
	unlock()
	for f := range queued {
		wantWithdrawn(t, f)
	}
	eventually(t, func() bool { return lockRefs(e.ex.locks, key) == 0 })
	if n := len(e.host.pastes()); n != 0 {
		t.Fatalf("a refused write pasted %d times", n)
	}
	if _, hit, err := e.st.GetResult(context.Background(), queuedArgs.RequestID); err != nil || hit {
		t.Fatalf("the request id of the refused write was reserved: hit %v, err %v", hit, err)
	}
}
