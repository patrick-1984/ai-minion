package workers

// Diagnostics of a Worker's connection and device (Android hands-off plan,
// AND-08, AND-29, AND-32 and contract C2).
//
// Diag keeps, per Worker, the connection that is current (its generation
// from the signed hello), the device status the Worker sent last and a close
// notice it sent before a planned close. When a connection ends it records
// the end: the transport reason the Hub observed, kept apart from the
// confirmed cause (a close notice on that very connection within its window,
// or a planned close record the Worker replays after it reconnected) or
// "unknown". A report is applied only to the connection it names: a late
// close notice, status or replay never lands on the connection that replaced
// it. The device status and the last end are stored for the Worker page,
// which shows them offline too.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
)

// Limits of the diagnostics reports.
const (
	diagReportMaxBytes = 256 << 10
	// diagEvidenceMax bounds the replayed records kept with one disconnect.
	diagEvidenceMax = 60
	// diagStashTTL is how long a replay that arrived before the end of its
	// connection was recorded waits for it.
	diagStashTTL     = time.Minute
	diagWriteTimeout = 5 * time.Second
	// diagEarlierMax bounds the ends kept before the last one, so a late
	// replay still finds its own connection.
	diagEarlierMax = 4
)

// DiagStore is the persistence port of [Diag]; *store.Store implements it.
type DiagStore interface {
	SaveWorkerDeviceStatus(ctx context.Context, workerID, ownerID string, status []byte, at time.Time) error
	SaveWorkerDisconnect(ctx context.Context, workerID, ownerID string, rec []byte) error
	SaveWorkerEarlierDisconnects(ctx context.Context, workerID, ownerID string, recs []byte) error
	WorkerDiag(ctx context.Context, workerID, ownerID string) (store.WorkerDiagRow, error)
	WorkerByID(ctx context.Context, id string) (store.WorkerRow, error)
	WorkerLastSeen(ctx context.Context, id string) (int64, error)
}

var _ DiagStore = (*store.Store)(nil)

// Diag is the diagnostics service of the connect handler.
type Diag struct {
	st  DiagStore
	reg *Registry
	log *slog.Logger
	now func() time.Time
	// removalDays returns worker_auto_remove_offline_days (0 is off).
	removalDays func() (int, error)

	// saveMu orders the read-modify-write of the stored ends.
	saveMu sync.Mutex

	mu    sync.Mutex
	conns map[string]*DiagConn
	stash map[string]diagStash

	// enrolled reports whether the Hub enrolled and serves the Worker's
	// controller (SetControllerEnrolled; gate B finding 17).
	enrolled atomic.Pointer[func(ctx context.Context, workerID string) bool]
}

// SetControllerEnrolled gives the device rows the Hub's side of the
// controller: with it a ready controller makes app installs effectively
// ready (ops.DeviceRowsManaged).
func (d *Diag) SetControllerEnrolled(f func(ctx context.Context, workerID string) bool) {
	d.enrolled.Store(&f)
}

// DiagConn is the diagnostics state of one connection.
type DiagConn struct {
	workerID    string
	owner       string
	gen         proto.ConnGeneration
	connectedAt time.Time
	restricted  string
	diagRead    bool

	closing   *proto.DiagClosing
	closingAt time.Time
	status    json.RawMessage
	statusAt  time.Time
	// fileTransfer is the Worker's own file switch as last reported on this
	// connection (hello, then live reports); "" when unknown.
	fileTransfer string
}

type diagStash struct {
	conn string
	recs []proto.DiagRecord
	at   time.Time
}

// NewDiag returns the service. removalDays may be nil (no automatic
// removal).
func NewDiag(st DiagStore, reg *Registry, log *slog.Logger, removalDays func() (int, error)) *Diag {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Diag{st: st, reg: reg, log: log, now: time.Now, removalDays: removalDays,
		conns: map[string]*DiagConn{}, stash: map[string]diagStash{}}
}

// Bind registers proto.OpDiagReportV1 on service and makes its connect
// handler report connections to d.
func (d *Diag) Bind(service *Service) error {
	if !service.HandleCallOp(proto.OpDiagReportV1, d.serve) {
		return errors.New("workers: the diagnostics report is already registered")
	}
	service.handler.diag.Store(d)
	return nil
}

// Connected records the start of a connection of w with the facts and
// features of its signed hello; it returns the handle Disconnected takes.
func (d *Diag) Connected(w store.WorkerRow, facts transport.WorkerFacts, features []string) *DiagConn {
	c := &DiagConn{workerID: w.ID, owner: w.OwnerID, connectedAt: d.now(), restricted: facts.UsageRestricted,
		diagRead: slices.Contains(features, proto.FeatureDiagReadV1)}
	if validFileSwitch(facts.FileTransfer) {
		c.fileTransfer = facts.FileTransfer
	}
	if facts.Conn != nil {
		c.gen = cleanGeneration(*facts.Conn)
	}
	if facts.AndroidStatus != nil && slices.Contains(features, proto.FeatureAndroidStatusV1) {
		if st, ok := cleanStatus(*facts.AndroidStatus); ok {
			c.status, c.statusAt = st, c.connectedAt
		}
	}
	d.mu.Lock()
	d.conns[w.ID] = c
	d.mu.Unlock()
	if c.status != nil {
		d.saveStatus(c, c.status, c.statusAt)
	}
	return c
}

// Disconnected records the end of the connection c: err is the session's
// cause, hubStopping says the Hub itself is shutting down.
func (d *Diag) Disconnected(c *DiagConn, err error, hubStopping bool) {
	if c == nil {
		return
	}
	now := d.now()
	d.mu.Lock()
	if d.conns[c.workerID] == c {
		delete(d.conns, c.workerID)
	}
	rec := ops.WorkerDisconnect{Conn: c.gen.ID, BootID: c.gen.BootID, ProcStart: c.gen.ProcStart, EndedAt: ops.Timestamp(now), Cause: ops.CauseUnknown}
	at := ops.Timestamp(c.connectedAt)
	rec.ConnectedAt = &at
	rec.Observed, rec.ObservedDetail = observedReason(err, hubStopping)
	if c.closing != nil && now.Sub(c.closingAt) <= time.Duration(c.closing.WithinSeconds)*time.Second {
		rec.Cause, rec.CauseSource = c.closing.Reason, ops.CauseSourceNotice
	}
	if s, ok := d.stash[c.workerID]; ok && s.conn != "" && s.conn == c.gen.ID {
		delete(d.stash, c.workerID)
		attachEvidence(&rec, s.recs)
	}
	d.mu.Unlock()
	d.recordEnd(c.workerID, c.owner, rec)
}

// observedReason classifies the end of a session: what the Hub saw, never a
// cause.
func observedReason(err error, hubStopping bool) (code, detail string) {
	if hubStopping {
		return ops.ObservedHubStop, "the Hub stopped"
	}
	if err != nil {
		detail = proto.SafeText(err.Error(), 160)
	}
	switch {
	case err == nil, errors.Is(err, net.ErrClosed), errors.Is(err, transport.ErrSessionClosed):
		return ops.ObservedClosed, orDetail(detail, "the connection was closed")
	case errors.Is(err, transport.ErrKeepaliveTimeout):
		return ops.ObservedKeepalive, detail
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), strings.Contains(detail, "EOF"):
		return ops.ObservedEOF, detail
	case strings.Contains(detail, "reset"):
		return ops.ObservedReset, detail
	}
	return ops.ObservedError, detail
}

func orDetail(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// serve answers one diag_report_v1 of a Worker.
func (d *Diag) serve(ctx context.Context, c Call) {
	perr := d.handle(ctx, c.Worker, c.Args)
	_ = c.Stream.SetWriteDeadline(time.Now().Add(controlTimeout))
	if perr != nil {
		_ = c.Stream.WriteFrame(perr.Frame())
		return
	}
	_ = c.Stream.WriteFrame(OpResult{Type: proto.TypeOpResult, Result: json.RawMessage(`{}`)})
}

func (d *Diag) handle(ctx context.Context, w store.WorkerRow, raw json.RawMessage) *proto.Error {
	if len(raw) > diagReportMaxBytes {
		return proto.NewError(proto.CodeInvalidArgument, "the diagnostics report is too large")
	}
	var a proto.DiagReportArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return proto.NewError(proto.CodeInvalidArgument, "invalid diagnostics report")
	}
	now := d.now()
	d.mu.Lock()
	cur := d.conns[w.ID]
	current := cur != nil && a.Conn != "" && cur.gen.ID == a.Conn
	if current && a.Closing != nil && proto.ValidClosingReason(a.Closing.Reason) {
		cl := *a.Closing
		cl.WithinSeconds = min(max(cl.WithinSeconds, 1), proto.MaxClosingWithin)
		cur.closing, cur.closingAt = &cl, now
	}
	if current && a.UsageRestricted != nil && (*a.UsageRestricted == "" || reasonCodeRE.MatchString(*a.UsageRestricted)) {
		cur.restricted = *a.UsageRestricted
	}
	if current && a.FileTransfer != nil && validFileSwitch(*a.FileTransfer) {
		cur.fileTransfer = *a.FileTransfer
	}
	var status json.RawMessage
	if current && a.AndroidStatus != nil {
		if st, ok := cleanStatus(*a.AndroidStatus); ok {
			cur.status, cur.statusAt = st, now
			status = st
		}
	}
	d.mu.Unlock()
	if status != nil {
		d.saveStatus(cur, status, now)
		d.applyUpdateReadiness(w.ID, status)
	}
	if a.ReplayConn != "" && len(a.Replay) > 0 && (cur == nil || a.ReplayConn != cur.gen.ID) {
		d.replay(ctx, w, a.ReplayConn, cleanRecords(a.Replay))
	}
	return nil
}

// validFileSwitch reports whether s is a value of a Worker's file switch.
func validFileSwitch(s string) bool {
	switch s {
	case ops.FileModeOn, ops.FileModeSendOnly, ops.FileModeReceiveOnly, ops.FileModeOff:
		return true
	}
	return false
}

// LiveFileTransfer is the connected Worker's own file switch as it last
// reported it on its current connection (gate finding 24); ok is false when
// it is not connected or never said.
func (d *Diag) LiveFileTransfer(workerID string) (string, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c := d.conns[workerID]; c != nil && c.fileTransfer != "" {
		return c.fileTransfer, true
	}
	return "", false
}

// replay attaches the records of the ended connection conn to its stored
// end; an end not recorded yet (the old connection is still winding down)
// gets them when it is.
func (d *Diag) replay(ctx context.Context, w store.WorkerRow, conn string, recs []proto.DiagRecord) {
	d.saveMu.Lock()
	row, err := d.st.WorkerDiag(ctx, w.ID, w.OwnerID)
	if err == nil && row.LastDisconnect != nil {
		var rec ops.WorkerDisconnect
		if json.Unmarshal(row.LastDisconnect, &rec) == nil && rec.Conn == conn {
			attachEvidence(&rec, recs)
			d.saveDisconnect(w.ID, w.OwnerID, rec)
			d.saveMu.Unlock()
			return
		}
	}
	// An older connection whose end a newer one already replaced keeps its
	// own record: the evidence attaches there (gate re-check 22).
	if err == nil && conn != "" {
		earlier := decodeEnds(row.EarlierDisconnects)
		for i := range earlier {
			if earlier[i].Conn == conn {
				attachEvidence(&earlier[i], recs)
				d.saveEarlier(w.ID, w.OwnerID, earlier)
				d.saveMu.Unlock()
				return
			}
		}
	}
	d.saveMu.Unlock()
	d.mu.Lock()
	for id, s := range d.stash {
		if d.now().Sub(s.at) > diagStashTTL {
			delete(d.stash, id)
		}
	}
	d.stash[w.ID] = diagStash{conn: conn, recs: recs, at: d.now()}
	d.mu.Unlock()
}

// attachEvidence keeps the replayed records with an end and takes a planned
// close record of that same connection as its confirmed cause when nothing
// confirmed one yet.
func attachEvidence(rec *ops.WorkerDisconnect, recs []proto.DiagRecord) {
	rec.Evidence = append(rec.Evidence, recs...)
	if n := len(rec.Evidence); n > diagEvidenceMax {
		rec.Evidence = rec.Evidence[n-diagEvidenceMax:]
	}
	if rec.Cause != ops.CauseUnknown {
		return
	}
	for _, r := range recs {
		if r.Src == proto.DiagSrcWorker && r.Kind == "planned_close" && r.Conn == rec.Conn && rec.Conn != "" && proto.ValidClosingReason(r.Reason) {
			rec.Cause, rec.CauseSource = r.Reason, ops.CauseSourceJournal
		}
	}
}

func (d *Diag) saveStatus(c *DiagConn, status json.RawMessage, at time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), diagWriteTimeout)
	defer cancel()
	if err := d.st.SaveWorkerDeviceStatus(ctx, c.workerID, c.owner, status, at); err != nil {
		d.log.Warn("cannot store the device status of a worker", "worker_id", c.workerID, "error", err.Error())
	}
}

// recordEnd stores rec as the last end and moves the end it replaces to the
// earlier ones (bounded), so a late replay of that connection still attaches.
func (d *Diag) recordEnd(workerID, owner string, rec ops.WorkerDisconnect) {
	d.saveMu.Lock()
	defer d.saveMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), diagWriteTimeout)
	row, err := d.st.WorkerDiag(ctx, workerID, owner)
	cancel()
	if err == nil && row.LastDisconnect != nil {
		var prev ops.WorkerDisconnect
		if json.Unmarshal(row.LastDisconnect, &prev) == nil && prev.Conn != "" && prev.Conn != rec.Conn {
			earlier := slices.DeleteFunc(decodeEnds(row.EarlierDisconnects), func(e ops.WorkerDisconnect) bool { return e.Conn == prev.Conn })
			earlier = append(earlier, prev)
			if n := len(earlier); n > diagEarlierMax {
				earlier = earlier[n-diagEarlierMax:]
			}
			d.saveEarlier(workerID, owner, earlier)
		}
	}
	d.saveDisconnect(workerID, owner, rec)
}

func decodeEnds(b []byte) []ops.WorkerDisconnect {
	var out []ops.WorkerDisconnect
	if len(b) > 0 {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func (d *Diag) saveEarlier(workerID, owner string, recs []ops.WorkerDisconnect) {
	b, err := json.Marshal(recs)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), diagWriteTimeout)
	defer cancel()
	if err := d.st.SaveWorkerEarlierDisconnects(ctx, workerID, owner, b); err != nil {
		d.log.Warn("cannot store the earlier ends of a worker connection", "worker_id", workerID, "error", err.Error())
	}
}

func (d *Diag) saveDisconnect(workerID, owner string, rec ops.WorkerDisconnect) {
	b, err := json.Marshal(rec)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), diagWriteTimeout)
	defer cancel()
	if err := d.st.SaveWorkerDisconnect(ctx, workerID, owner, b); err != nil {
		d.log.Warn("cannot store the end of a worker connection", "worker_id", workerID, "error", err.Error())
	}
}

// Status is the result of worker_diag_status for one Worker.
func (d *Diag) Status(ctx context.Context, workerID string) (ops.WorkerDiagStatusResult, error) {
	w, err := d.st.WorkerByID(ctx, workerID)
	if err != nil {
		return ops.WorkerDiagStatusResult{}, err
	}
	res := ops.WorkerDiagStatusResult{WorkerID: w.ID, Reconnect: ops.ReconnectReconnectable}
	row, err := d.st.WorkerDiag(ctx, w.ID, w.OwnerID)
	if err != nil {
		return ops.WorkerDiagStatusResult{}, err
	}
	online := d.reg != nil && d.reg.IsOnline(w.ID)
	d.mu.Lock()
	cur := d.conns[w.ID]
	if cur != nil && cur.owner == w.OwnerID && online {
		res.CurrentConn = cur.gen.ID
		res.UsageRestricted = cur.restricted
		res.DiagRead = cur.diagRead
		if cur.status != nil {
			res.DeviceStatus, res.DeviceLive = slices.Clone(cur.status), true
			at := ops.Timestamp(cur.statusAt)
			res.DeviceStatusAt = &at
		}
	}
	d.mu.Unlock()
	res.Online = online
	if res.DeviceStatus == nil && row.DeviceStatus != nil {
		res.DeviceStatus = row.DeviceStatus
		at := ops.Timestamp(row.DeviceStatusAt)
		res.DeviceStatusAt = &at
	}
	enrolled := false
	if f := d.enrolled.Load(); f != nil && res.DeviceStatus != nil {
		enrolled = (*f)(ctx, w.ID)
	}
	res.Device = ops.DeviceRowsManaged(res.DeviceStatus, enrolled)
	if res.UsageRestricted != "" {
		res.UsageRestrictedText = restrictedText(res.UsageRestricted)
		res.Device = append([]ops.DeviceStateRow{{Name: "Usage registration", State: "not accepted: connected for diagnosis and signed updates only",
			Blocked: true, Layer: "usage registration of this device", Reason: res.UsageRestricted, NextAction: res.UsageRestrictedText}}, res.Device...)
	}
	if row.LastDisconnect != nil {
		var rec ops.WorkerDisconnect
		if json.Unmarshal(row.LastDisconnect, &rec) == nil {
			res.LastDisconnect = &rec
		}
	}
	if online {
		res.Reconnect = ops.ReconnectConnected
		now := ops.Timestamp(d.now())
		res.LastVerified = &now
	} else {
		if ms, err := d.st.WorkerLastSeen(ctx, w.ID); err == nil && ms > 0 {
			t := ops.Timestamp(time.UnixMilli(ms))
			res.LastVerified = &t
			if d.removalDays != nil {
				if days, err := d.removalDays(); err == nil && days > 0 {
					dl := ops.Timestamp(time.UnixMilli(ms).Add(time.Duration(days) * 24 * time.Hour))
					res.RemovalDeadline = &dl
				}
			}
		}
		res.Reconnect, res.ReconnectReason = reconnectOf(res.LastDisconnect)
	}
	return res, nil
}

// reconnectOf says whether an offline Worker reconnects by itself, from its
// last end. A transport loss always reconnects by itself; only a pause or a
// stop on the device waits for a person there.
func reconnectOf(rec *ops.WorkerDisconnect) (string, string) {
	if rec == nil {
		return ops.ReconnectReconnectable, "it reconnects by itself when it can reach the Hub"
	}
	switch rec.Cause {
	case proto.ClosingPause:
		return ops.ReconnectLocalAction, "it was paused on the device: Resume there to reconnect"
	case proto.ClosingStop:
		return ops.ReconnectLocalAction, "it was stopped on the device: it reconnects when it is started again there (or at its next automatic start)"
	case proto.ClosingRestart, proto.ClosingUpdate:
		return ops.ReconnectReconnectable, "it is restarting (" + rec.Cause + ") and reconnects by itself"
	}
	return ops.ReconnectReconnectable, "it reconnects by itself when it can reach the Hub"
}

// restrictedText is the person's text of a restricted state.
func restrictedText(code string) string {
	switch code {
	case "usage_registration_pending":
		return "Accept the usage registration on the device (Minion app, or minion worker config usage); until then only diagnosis and signed updates reach it."
	case "usage_policy_newer":
		return "Update the Worker: it does not know the Hub's usage registration policy; until then only diagnosis and signed updates reach it."
	}
	return "Only diagnosis and signed updates reach this Worker."
}

// cleanGeneration bounds the members of a connection generation.
func cleanGeneration(g proto.ConnGeneration) proto.ConnGeneration {
	return proto.ConnGeneration{ID: proto.SafeText(g.ID, 64), BootID: proto.SafeText(g.BootID, 64),
		ProcStart: proto.SafeText(g.ProcStart, 40), Seq: g.Seq, At: proto.SafeText(g.At, 40)}
}

// cleanStatus keeps a device status that is a JSON object within the bound.
func cleanStatus(raw json.RawMessage) (json.RawMessage, bool) {
	if len(raw) > proto.MaxAndroidStatus {
		return nil, false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		return nil, false
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return nil, false
	}
	return b, true
}

// cleanRecords bounds replayed records: their count, codes and texts.
func cleanRecords(in []proto.DiagRecord) []proto.DiagRecord {
	if len(in) > proto.MaxDiagReplay {
		in = in[len(in)-proto.MaxDiagReplay:]
	}
	out := make([]proto.DiagRecord, 0, len(in))
	for _, r := range in {
		if !proto.ValidDiagCode(r.Kind) {
			continue
		}
		c := proto.DiagRecord{TS: proto.SafeText(r.TS, 40), Src: r.Src, BootID: proto.SafeText(r.BootID, 64), Proc: proto.SafeText(r.Proc, 40),
			Seq: r.Seq, Conn: proto.SafeText(r.Conn, 64), Kind: r.Kind, Detail: proto.SafeText(r.Detail, proto.MaxDiagDetail)}
		if c.Src != proto.DiagSrcApp {
			c.Src = proto.DiagSrcWorker
		}
		if proto.ValidDiagCode(r.Reason) {
			c.Reason = r.Reason
		}
		out = append(out, c)
	}
	return out
}

// applyUpdateReadiness carries the app's Updates setting of a live device
// status to the Worker's online record (Gate A #11): Off blocks self-update
// at once, turning it on again lifts that block, without a reconnect.
func (d *Diag) applyUpdateReadiness(workerID string, status json.RawMessage) {
	var doc struct {
		Install *struct {
			UpdatePolicy string `json:"update_policy"`
		} `json:"install"`
	}
	if d.reg == nil || json.Unmarshal(status, &doc) != nil || doc.Install == nil || doc.Install.UpdatePolicy == "" {
		return
	}
	on, ok := d.reg.Get(workerID)
	if !ok {
		return
	}
	d.reg.SetAndroidUpdatesOff(workerID, on.TranscriptHash, doc.Install.UpdatePolicy == "off")
}
