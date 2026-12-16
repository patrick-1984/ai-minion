package workers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

type memDiagStore struct {
	mu       sync.Mutex
	owner    string
	status   []byte
	statusAt time.Time
	last     []byte
	earlier  []byte
	lastSeen int64
}

func (m *memDiagStore) SaveWorkerEarlierDisconnects(_ context.Context, _, owner string, recs []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if owner == m.owner {
		m.earlier = recs
	}
	return nil
}

func (m *memDiagStore) SaveWorkerDeviceStatus(_ context.Context, _, owner string, st []byte, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if owner == m.owner {
		m.status, m.statusAt = st, at
	}
	return nil
}

func (m *memDiagStore) SaveWorkerDisconnect(_ context.Context, _, owner string, rec []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if owner == m.owner {
		m.last = rec
	}
	return nil
}

func (m *memDiagStore) WorkerDiag(_ context.Context, _, owner string) (store.WorkerDiagRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if owner != m.owner {
		return store.WorkerDiagRow{}, nil
	}
	return store.WorkerDiagRow{DeviceStatus: m.status, DeviceStatusAt: m.statusAt, LastDisconnect: m.last, EarlierDisconnects: m.earlier}, nil
}

func (m *memDiagStore) WorkerByID(_ context.Context, id string) (store.WorkerRow, error) {
	return store.WorkerRow{ID: id, OwnerID: m.owner}, nil
}

func (m *memDiagStore) WorkerLastSeen(context.Context, string) (int64, error) { return m.lastSeen, nil }

func (m *memDiagStore) lastDisconnect(t *testing.T) ops.WorkerDisconnect {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	var rec ops.WorkerDisconnect
	if err := json.Unmarshal(m.last, &rec); err != nil {
		t.Fatalf("no stored disconnect: %v", err)
	}
	return rec
}

func diagFixture(t *testing.T) (*Diag, *memDiagStore, store.WorkerRow, *time.Time) {
	t.Helper()
	st := &memDiagStore{owner: "alice"}
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	d := NewDiag(st, nil, nil, func() (int, error) { return 30, nil })
	d.now = func() time.Time { return now }
	return d, st, store.WorkerRow{ID: "w-1", OwnerID: "alice"}, &now
}

func helloFacts(conn string, status string) transport.WorkerFacts {
	f := transport.WorkerFacts{Conn: &proto.ConnGeneration{ID: conn, BootID: "b1", ProcStart: "2026-12-01T09:00:00.000Z"}}
	if status != "" {
		raw := json.RawMessage(status)
		f.AndroidStatus = &raw
	}
	return f
}

func report(t *testing.T, d *Diag, w store.WorkerRow, a proto.DiagReportArgs) {
	t.Helper()
	b, _ := json.Marshal(a)
	if perr := d.handle(context.Background(), w, b); perr != nil {
		t.Fatalf("report refused: %v", perr)
	}
}

var diagFeatures = []string{proto.FeatureDiagReportV1, proto.FeatureAndroidStatusV1, proto.FeatureDiagReadV1}

// AND-08: a plain EOF gets no invented cause; the observed reason is kept
// apart.
func TestDiagPlainEOFStaysUnknown(t *testing.T) {
	d, st, w, _ := diagFixture(t)
	c := d.Connected(w, helloFacts("c1", ""), diagFeatures)
	d.Disconnected(c, io.EOF, false)
	rec := st.lastDisconnect(t)
	if rec.Conn != "c1" || rec.Observed != ops.ObservedEOF || rec.Cause != ops.CauseUnknown || rec.CauseSource != "" {
		t.Fatalf("record = %+v", rec)
	}
	c = d.Connected(w, helloFacts("c2", ""), diagFeatures)
	d.Disconnected(c, transport.ErrKeepaliveTimeout, false)
	if rec := st.lastDisconnect(t); rec.Observed != ops.ObservedKeepalive || rec.Cause != ops.CauseUnknown {
		t.Fatalf("keepalive record = %+v", rec)
	}
}

// AND-08: a close notice on the same connection confirms the cause; one
// outside its window does not.
func TestDiagCloseNoticeConfirmsCause(t *testing.T) {
	d, st, w, now := diagFixture(t)
	c := d.Connected(w, helloFacts("c1", ""), diagFeatures)
	report(t, d, w, proto.DiagReportArgs{Conn: "c1", Closing: &proto.DiagClosing{Reason: proto.ClosingPause, WithinSeconds: 30}})
	*now = now.Add(time.Second)
	d.Disconnected(c, io.EOF, false)
	if rec := st.lastDisconnect(t); rec.Observed != ops.ObservedEOF || rec.Cause != proto.ClosingPause || rec.CauseSource != ops.CauseSourceNotice {
		t.Fatalf("record = %+v", rec)
	}
	c = d.Connected(w, helloFacts("c2", ""), diagFeatures)
	report(t, d, w, proto.DiagReportArgs{Conn: "c2", Closing: &proto.DiagClosing{Reason: proto.ClosingUpdate, WithinSeconds: 30}})
	*now = now.Add(time.Hour)
	d.Disconnected(c, io.EOF, false)
	if rec := st.lastDisconnect(t); rec.Cause != ops.CauseUnknown {
		t.Fatalf("an expired notice was taken: %+v", rec)
	}
}

// AND-08: a late notice or status of an old connection never lands on the
// connection that replaced it; a replay of the old one attaches to its end
// only.
func TestDiagNeverAttributesToTheReplacement(t *testing.T) {
	d, st, w, _ := diagFixture(t)
	old := d.Connected(w, helloFacts("c1", `{"schema":1,"pause":{"mode":"none"}}`), diagFeatures)
	cur := d.Connected(w, helloFacts("c2", ""), diagFeatures)
	// The old connection ends after the new one registered.
	d.Disconnected(old, nil, false)
	// A late notice and status of c1 change nothing of c2.
	report(t, d, w, proto.DiagReportArgs{Conn: "c1", Closing: &proto.DiagClosing{Reason: proto.ClosingStop, WithinSeconds: 30}})
	report(t, d, w, proto.DiagReportArgs{Conn: "c1", AndroidStatus: rawPtr(`{"schema":1,"pause":{"mode":"hard"}}`)})
	if cur.closing != nil || cur.status != nil {
		t.Fatalf("a late report landed on the replacement: %+v", cur)
	}
	// The replay of c1 attaches to c1's end and confirms its planned close.
	report(t, d, w, proto.DiagReportArgs{Conn: "c2", ReplayConn: "c1", Replay: []proto.DiagRecord{
		{TS: "2026-12-01T09:59:59.000Z", Src: "worker", Seq: 4, Conn: "c1", Kind: "planned_close", Reason: proto.ClosingRestart},
		{TS: "2026-12-01T10:00:00.000Z", Src: "app", Seq: 9, Kind: "process_exit", Reason: "signaled"},
	}})
	rec := st.lastDisconnect(t)
	if rec.Conn != "c1" || rec.Cause != proto.ClosingRestart || rec.CauseSource != ops.CauseSourceJournal || len(rec.Evidence) != 2 {
		t.Fatalf("record = %+v", rec)
	}
	// A replay that names the current connection is ignored.
	report(t, d, w, proto.DiagReportArgs{Conn: "c2", ReplayConn: "c2", Replay: []proto.DiagRecord{{TS: "x", Kind: "planned_close", Reason: "stop", Conn: "c2"}}})
	if rec := st.lastDisconnect(t); len(rec.Evidence) != 2 {
		t.Fatal("a replay of the current connection was attached")
	}
	d.Disconnected(cur, io.EOF, false)
	if rec := st.lastDisconnect(t); rec.Conn != "c2" || rec.Cause != ops.CauseUnknown {
		t.Fatalf("c2 = %+v", rec)
	}
}

// AND-08: a replay that arrives before the old connection's end was recorded
// waits for it.
func TestDiagReplayBeforeTheEndIsKept(t *testing.T) {
	d, st, w, _ := diagFixture(t)
	old := d.Connected(w, helloFacts("c1", ""), diagFeatures)
	d.Connected(w, helloFacts("c2", ""), diagFeatures)
	report(t, d, w, proto.DiagReportArgs{Conn: "c2", ReplayConn: "c1", Replay: []proto.DiagRecord{
		{TS: "2026-12-01T09:59:59.000Z", Src: "worker", Seq: 4, Conn: "c1", Kind: "planned_close", Reason: proto.ClosingUpdate},
	}})
	d.Disconnected(old, errors.New("read: connection reset by peer"), false)
	rec := st.lastDisconnect(t)
	if rec.Observed != ops.ObservedReset || rec.Cause != proto.ClosingUpdate || len(rec.Evidence) != 1 {
		t.Fatalf("record = %+v", rec)
	}
}

// C2, AND-32: the last-known device status shows offline with the blocking
// layer and next action, the last verified connection, whether the Worker
// reconnects by itself and the pending removal deadline.
func TestDiagStatusOfflineLastKnown(t *testing.T) {
	d, st, w, _ := diagFixture(t)
	st.lastSeen = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC).UnixMilli()
	c := d.Connected(w, helloFacts("c1", `{"schema":1,"power":{"exempt":false},"pause":{"mode":"hard"}}`), diagFeatures)
	report(t, d, w, proto.DiagReportArgs{Conn: "c1", Closing: &proto.DiagClosing{Reason: proto.ClosingPause, WithinSeconds: 30}})
	d.Disconnected(c, io.EOF, false)
	res, err := d.Status(context.Background(), w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Online || res.DeviceLive || res.DeviceStatus == nil || res.LastDisconnect == nil {
		t.Fatalf("result = %+v", res)
	}
	if res.Reconnect != ops.ReconnectLocalAction || res.LastVerified == nil || res.RemovalDeadline == nil {
		t.Fatalf("reconnect = %+v", res)
	}
	if got := time.Time(*res.RemovalDeadline); !got.Equal(time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("removal deadline = %v", got)
	}
	var battery *ops.DeviceStateRow
	for i := range res.Device {
		if res.Device[i].Name == "Battery use" {
			battery = &res.Device[i]
		}
	}
	if battery == nil || !battery.Blocked || battery.Layer == "" || battery.NextAction == "" {
		t.Fatalf("battery row = %+v (rows %+v)", battery, res.Device)
	}
	// A plain transport loss is reconnectable.
	c = d.Connected(w, helloFacts("c2", ""), diagFeatures)
	d.Disconnected(c, io.EOF, false)
	if res, _ := d.Status(context.Background(), w.ID); res.Reconnect != ops.ReconnectReconnectable {
		t.Fatalf("reconnect after EOF = %s", res.Reconnect)
	}
	// With the automatic removal off (the default) there is no deadline.
	d.removalDays = func() (int, error) { return 0, nil }
	if res, _ := d.Status(context.Background(), w.ID); res.RemovalDeadline != nil {
		t.Fatalf("a deadline with the removal off: %v", res.RemovalDeadline)
	}
}

func rawPtr(s string) *json.RawMessage {
	r := json.RawMessage(s)
	return &r
}

// Gate re-check 22: a replay of an older connection that arrives after a
// newer connection's end replaced the last record still attaches to the
// older connection's own end, never to the newer one.
func TestDiagLateReplayAttachesToItsOwnGeneration(t *testing.T) {
	d, st, w, _ := diagFixture(t)
	c1 := d.Connected(w, helloFacts("c1", ""), diagFeatures)
	d.Disconnected(c1, io.EOF, false)
	c2 := d.Connected(w, helloFacts("c2", ""), diagFeatures)
	d.Disconnected(c2, io.EOF, false)
	d.Connected(w, helloFacts("c3", ""), diagFeatures)
	report(t, d, w, proto.DiagReportArgs{Conn: "c3", ReplayConn: "c1", Replay: []proto.DiagRecord{
		{TS: "2026-12-01T09:59:59.000Z", Src: "worker", Seq: 4, Conn: "c1", Kind: "planned_close", Reason: proto.ClosingUpdate},
	}})
	if last := st.lastDisconnect(t); last.Conn != "c2" || len(last.Evidence) != 0 || last.Cause != ops.CauseUnknown {
		t.Fatalf("the older evidence landed on the newer end: %+v", last)
	}
	var earlier []ops.WorkerDisconnect
	st.mu.Lock()
	err := json.Unmarshal(st.earlier, &earlier)
	st.mu.Unlock()
	if err != nil || len(earlier) != 1 || earlier[0].Conn != "c1" || len(earlier[0].Evidence) != 1 || earlier[0].Cause != proto.ClosingUpdate {
		t.Fatalf("earlier ends = %+v (%v)", earlier, err)
	}
	// The earlier ends are bounded.
	for i := 0; i < diagEarlierMax+2; i++ {
		c := d.Connected(w, helloFacts("x"+string(rune('a'+i)), ""), diagFeatures)
		d.Disconnected(c, io.EOF, false)
	}
	st.mu.Lock()
	_ = json.Unmarshal(st.earlier, &earlier)
	st.mu.Unlock()
	if len(earlier) != diagEarlierMax {
		t.Fatalf("%d earlier ends kept", len(earlier))
	}
}

// Gate finding 24: the Hub keeps the Worker's own file switch from the hello
// and from live reports of the current connection; a report of an older
// connection or an unknown value changes nothing, and the Router lists the
// live value.
func TestDiagKeepsTheFileSwitchLive(t *testing.T) {
	d, _, w, _ := diagFixture(t)
	f := helloFacts("c1", "")
	f.FileTransfer = "on"
	d.Connected(w, f, diagFeatures)
	if m, ok := d.LiveFileTransfer(w.ID); !ok || m != "on" {
		t.Fatalf("after hello = %q %v", m, ok)
	}
	send := "send_only"
	report(t, d, w, proto.DiagReportArgs{Conn: "c1", FileTransfer: &send})
	if m, _ := d.LiveFileTransfer(w.ID); m != "send_only" {
		t.Fatalf("after report = %q", m)
	}
	bad, old := "bogus", "off"
	report(t, d, w, proto.DiagReportArgs{Conn: "c1", FileTransfer: &bad})
	report(t, d, w, proto.DiagReportArgs{Conn: "c0", FileTransfer: &old})
	if m, _ := d.LiveFileTransfer(w.ID); m != "send_only" {
		t.Fatalf("after bad and stale reports = %q", m)
	}

	r := newRig(t, nil)
	r.be.online[wAlicePi1.ID] = Online{Facts: transport.WorkerFacts{FileTransfer: "on"}}
	r.rt.SetLiveFileTransfer(func(id string) (string, bool) { return "send_only", id == wAlicePi1.ID })
	list, err := r.rt.ListWorkers(context.Background(), routeAlice(), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range list {
		if info.ID == wAlicePi1.ID && info.LocalFileTransfer != "send_only" {
			t.Fatalf("listed switch = %q", info.LocalFileTransfer)
		}
	}
}

// Gate B finding 17: the Worker page's install rows follow the negotiated
// controller: the device reports it ready and the Hub enrolled it.
func TestDiagStatusManagedInstallRows(t *testing.T) {
	d, _, w, _ := diagFixture(t)
	doc := `{"schema":1,"controller":{"state":"ready"},"install":{"source_permission":false,"capabilities":{"new_app":{"state":"needs_user_action"}}}}`
	d.Connected(w, helloFacts("c1", doc), diagFeatures)
	row := func() ops.DeviceStateRow {
		res, err := d.Status(context.Background(), w.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range res.Device {
			if r.Name == "Install new apps" {
				return r
			}
		}
		return ops.DeviceStateRow{}
	}
	if r := row(); !r.Blocked {
		t.Fatalf("without the Hub's enrollment = %+v", r)
	}
	enrolled := false
	d.SetControllerEnrolled(func(_ context.Context, id string) bool { return enrolled && id == w.ID })
	if r := row(); !r.Blocked {
		t.Fatalf("not enrolled = %+v", r)
	}
	enrolled = true
	if r := row(); r.Blocked || !strings.HasPrefix(r.State, "ready") {
		t.Fatalf("enrolled = %+v", r)
	}
}
