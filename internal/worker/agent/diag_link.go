package agent

// Diagnostics of the Hub connection and the device (Android hands-off plan,
// AND-08, AND-10 and contract C2).
//
// linkDiag is the [ConnDiag] of the connector: every connection attempt gets
// a generation (an id, the boot, the process start, the record sequence and
// the time) that the signed hello carries; the journal records the welcome,
// the planned closes, the ends with their observed transport cause, failed
// attempts and probes, and network changes. On a Hub whose welcome sets
// diag_report_v1 it sends a bounded close notice before a planned close, the
// journal tail of the previous connection once after a reconnect, and every
// change of the Android device status.

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/worker/diag"
)

// Timing of the diagnostics reports.
const (
	// diagReportTimeout bounds one report other than a close notice.
	diagReportTimeout = 10 * time.Second
	// closingStopWithin is the window of a close notice sent right before
	// the close; closingUpdateWithin the window of an update the app
	// installs, which ends the process later.
	closingStopWithin   = 30 * time.Second
	closingUpdateWithin = 10 * time.Minute
	// statusEvery is the shortest time between two device status reports:
	// changes in between are sent together (the app may rewrite the file
	// for every heartbeat).
	statusEvery = 5 * time.Second
	// fileModeEvery is how often the Worker's own file switch is read for a
	// change to report live (gate finding 24); the switch lives in the
	// config file, which another process writes.
	fileModeEvery = 2 * time.Second
)

// linkDiag implements [ConnDiag].
type linkDiag struct {
	j      *diag.Journal
	status *diag.Watcher
	log    *slog.Logger

	mu  sync.Mutex
	cur *Link
	// kick wakes the status sender.
	kick chan struct{}
	// sendFn replaces the call to the Hub (tests).
	sendFn func(ctx context.Context, l *Link, args proto.DiagReportArgs) error
	// fileMode reads the Worker's own file switch now ("" when it has no
	// file transfer end); nil reports none. fileEvery replaces
	// fileModeEvery (tests).
	fileMode  func() string
	fileEvery time.Duration
}

// newLinkDiag returns the diagnostics of a Worker. j may be nil (no journal:
// only the generations and close notices); status is nil off Android.
func newLinkDiag(j *diag.Journal, status *diag.Watcher, log *slog.Logger) *linkDiag {
	d := &linkDiag{j: j, status: status, log: log, kick: make(chan struct{}, 1)}
	if status != nil {
		status.OnChange(func(json.RawMessage) {
			select {
			case d.kick <- struct{}{}:
			default:
			}
		})
	}
	if j != nil {
		j.Append("process_start", "", "")
	}
	return d
}

func (d *linkDiag) note(kind, reason, detail string) {
	if d.j != nil {
		d.j.Append(kind, reason, detail)
	}
}

// Note implements [ConnDiag].
func (d *linkDiag) Note(kind, reason, detail string) { d.note(kind, reason, detail) }

// Attempt implements [ConnDiag].
func (d *linkDiag) Attempt() *proto.ConnGeneration {
	id := ops.NewUUIDv7()
	if d.j == nil {
		g := proto.ConnGeneration{ID: id, BootID: diag.BootID(), ProcStart: diag.ProcStart(), At: diag.Stamp(time.Now())}
		return &g
	}
	g := d.j.Generation(id)
	return &g
}

// Welcomed implements [ConnDiag].
func (d *linkDiag) Welcomed(l *Link) {
	if l.Conn == nil {
		return
	}
	d.mu.Lock()
	d.cur = l
	d.mu.Unlock()
	var pending []diag.PendingReplay
	if d.j != nil {
		d.j.SetConn(l.Conn.ID)
		// The tails of earlier connections stay pending until the Hub
		// acknowledged them: a reconnect that ends first loses nothing.
		pending = d.j.Begin(*l.Conn)
		d.j.Append("connected", l.Restricted, "")
	}
	if !l.Welcome.DiagReportV1 {
		return
	}
	// The first report states the device status and the restriction this
	// connection negotiated after its hello (AND-29).
	args := proto.DiagReportArgs{Conn: l.Conn.ID}
	if st := d.currentStatus(); st != nil {
		args.AndroidStatus = &st
	}
	if l.Restricted != "" {
		r := l.Restricted
		args.UsageRestricted = &r
	}
	// The hello stated the file switch; a change from now on is reported.
	if d.fileMode != nil {
		go d.serveFileMode(l, d.fileMode())
	}
	go func() {
		ctx, cancel := context.WithTimeout(l.Context(), diagReportTimeout)
		if args.AndroidStatus != nil || args.UsageRestricted != nil {
			_ = d.send(ctx, l, args)
		}
		for _, p := range pending {
			if len(p.Records) == 0 {
				if d.j != nil {
					d.j.Ack(p.Conn)
				}
				continue
			}
			if d.send(ctx, l, proto.DiagReportArgs{Conn: l.Conn.ID, ReplayConn: p.Conn, Replay: p.Records}) == nil && d.j != nil {
				d.j.Ack(p.Conn)
			}
		}
		cancel()
		d.serveStatus(l)
	}()
}

// serveFileMode reports every change of the Worker's own file switch on l
// until l ends (gate finding 24); last is the value the hello stated.
func (d *linkDiag) serveFileMode(l *Link, last string) {
	every := d.fileEvery
	if every <= 0 {
		every = fileModeEvery
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-l.Context().Done():
			return
		case <-t.C:
		}
		m := d.fileMode()
		if m == "" || m == last {
			continue
		}
		ctx, cancel := context.WithTimeout(l.Context(), diagReportTimeout)
		err := d.send(ctx, l, proto.DiagReportArgs{Conn: l.Conn.ID, FileTransfer: &m})
		cancel()
		if err == nil {
			last = m
		}
	}
}

// currentStatus is the device status to report, nil without one.
func (d *linkDiag) currentStatus() json.RawMessage {
	if d.status == nil {
		return nil
	}
	return d.status.Current()
}

// serveStatus sends every change of the device status on l until l ends.
func (d *linkDiag) serveStatus(l *Link) {
	if d.status == nil {
		return
	}
	for {
		select {
		case <-l.Context().Done():
			return
		case <-d.kick:
			st := d.currentStatus()
			if st == nil {
				continue
			}
			ctx, cancel := context.WithTimeout(l.Context(), diagReportTimeout)
			_ = d.send(ctx, l, proto.DiagReportArgs{Conn: l.Conn.ID, AndroidStatus: &st})
			cancel()
			select {
			case <-l.Context().Done():
				return
			case <-time.After(statusEvery):
			}
		}
	}
}

// send makes one report on l. It speaks as the Worker identity of the
// connection; a failure is logged at debug level only.
func (d *linkDiag) send(ctx context.Context, l *Link, args proto.DiagReportArgs) error {
	if d.sendFn != nil {
		return d.sendFn(ctx, l, args)
	}
	cc := NewCallClient(CallConfig{Timeout: diagReportTimeout})
	cc.cur = l
	err := cc.Do(withoutCallKey(ctx), proto.OpDiagReportV1, args, nil)
	if err != nil && d.log != nil {
		d.log.Debug("cannot send diagnostics to the Hub", "error", err.Error())
	}
	return err
}

// Closing implements [ConnDiag]: the planned close is journaled first, then
// the notice goes out within ctx.
func (d *linkDiag) Closing(ctx context.Context, l *Link, reason string) {
	d.note("planned_close", reason, "")
	if l.Conn == nil || !l.Welcome.DiagReportV1 {
		return
	}
	_ = d.send(ctx, l, proto.DiagReportArgs{Conn: l.Conn.ID, Closing: &proto.DiagClosing{Reason: reason, WithinSeconds: int(closingStopWithin / time.Second)}})
}

// Planned announces a close that follows later (an update the app installs,
// a restart): it is journaled and the Hub is told on the current link.
func (d *linkDiag) Planned(reason string, within time.Duration) {
	d.note("planned_close", reason, "")
	d.mu.Lock()
	l := d.cur
	d.mu.Unlock()
	if l == nil || l.Conn == nil || !l.Welcome.DiagReportV1 || l.Context().Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(l.Context(), closeNoticeTimeout)
	defer cancel()
	_ = d.send(ctx, l, proto.DiagReportArgs{Conn: l.Conn.ID, Closing: &proto.DiagClosing{Reason: reason, WithinSeconds: int(within / time.Second)}})
}

// Ended implements [ConnDiag].
func (d *linkDiag) Ended(l *Link, observed, planned string) {
	d.mu.Lock()
	if d.cur == l {
		d.cur = nil
	}
	d.mu.Unlock()
	if d.j == nil {
		return
	}
	reason := planned
	if reason == "" {
		reason = "transport"
	}
	d.j.Append("disconnected", reason, observed)
	d.j.SetConn("")
}
